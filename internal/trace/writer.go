// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package trace

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"time"
)

const (
	currentFile = "trace.jsonl"
	stampLayout = "20060102T150405Z"
	repeatWarn  = time.Hour
)

// rotatedName matches the renamed files. The suffix tells files of the same
// second apart; '_' sorts after '.', so the names sort by age.
var rotatedName = regexp.MustCompile(`^trace-(\d{8}T\d{6}Z)(?:_(\d{6}))?\.jsonl$`)

// writer owns the current file. Only the recorder's writer goroutine uses it.
type writer struct {
	r    *Recorder
	path string

	file File // nil: closed, or given up after an error
	size int64
	// fresh: the file holds nothing but the writer's own header and note, so
	// renaming it would gain no room.
	fresh bool
	// torn: the last write ended inside a line.
	torn bool
	// shift is the number of records the writer itself added; the numbers
	// given out at the logger call move up by it.
	shift       uint64
	rotatedFrom string // the note about it is still to be written
	failed      bool
	warned      map[string]time.Time
}

func newWriter(r *Recorder) writer {
	return writer{r: r, path: filepath.Join(r.dir, currentFile), warned: map[string]time.Time{}}
}

// open opens the current file unless it is open, and ends a torn line.
func (w *writer) open() error {
	if w.file != nil {
		return nil
	}
	if err := os.MkdirAll(w.r.dir, 0o700); err != nil {
		return err
	}
	w.size = 0
	if fi, err := os.Stat(w.path); err == nil && fi.Mode().IsRegular() {
		w.size = fi.Size()
		if w.torn, err = endsTorn(w.path, w.size); err != nil {
			return err
		}
	}
	f, err := w.r.o.Open(w.path)
	if err != nil {
		return err
	}
	w.file = f
	if w.size == 0 {
		w.fresh = true
	}
	w.r.bytes.Store(w.size)
	if w.torn {
		if _, err := w.put([]byte("\n")); err != nil {
			w.torn = true
			return err
		}
	}
	w.torn = false
	return nil
}

func endsTorn(path string, size int64) (bool, error) {
	if size == 0 {
		return false, nil
	}
	f, err := os.Open(path) //nolint:gosec // a fixed name in the data directory
	if err != nil {
		return false, err
	}
	defer func() { _ = f.Close() }()
	var last [1]byte
	if _, err := f.ReadAt(last[:], size-1); err != nil {
		return false, err
	}
	return last[0] != '\n', nil
}

// put writes one line. ok is true when the record is in the file, which it is
// even if only its newline is missing. After an error the file is given up;
// the next open looks at what is there.
func (w *writer) put(line []byte) (ok bool, err error) {
	n, err := w.file.Write(line)
	if err == nil && n < len(line) {
		err = io.ErrShortWrite
	}
	w.size += int64(n)
	w.r.bytes.Store(w.size)
	if err != nil {
		w.torn = n > 0 && n < len(line)
		_ = w.file.Close()
		w.file = nil
	}
	return n >= len(line)-1 && n > 0, err
}

// write appends one record, into a new file if it would not fit. ok is true
// when the record is in the file, whatever err says.
func (w *writer) write(rec *Record) (ok bool, err error) {
	if err := w.open(); err != nil {
		return false, err
	}
	before := w.shift
	line, replaced := w.encode(rec)
	if !w.fresh && w.size+int64(len(line)) > w.r.o.MaxSize {
		if err := w.rotate(); err != nil {
			return false, err
		}
		if err := w.open(); err != nil {
			return false, err
		}
	}
	if w.size == 0 && (rec.K != KindHeader || w.rotatedFrom != "") {
		if _, err := w.own(rec, w.r.o.Header); err != nil {
			return false, err
		}
	}
	if w.rotatedFrom != "" {
		ok, err := w.own(rec, w.r.note(EventRotated, "", "continues "+w.rotatedFrom))
		if ok {
			w.rotatedFrom = ""
		}
		if err != nil {
			return false, err
		}
	}
	if w.shift != before {
		line, replaced = w.encode(rec)
	}
	ok, err = w.put(line)
	if ok {
		w.fresh = false
		if replaced {
			w.r.mu.Lock()
			w.r.dropped++
			w.r.mu.Unlock()
		}
	}
	return ok, err
}

// own writes a record of the writer itself, ahead of next: it takes next's
// time and number, and next and all after it move up by one.
func (w *writer) own(next *Record, rec Record) (ok bool, err error) {
	rec.T, rec.N = next.T, next.N+w.shift
	line, err := Encode(rec)
	if err != nil { // a retry would not help
		w.warn("trace: record left out", err)
		return true, nil
	}
	if ok, err = w.put(line); ok {
		w.shift++
	}
	return ok, err
}

// encode returns the line of a record. A gap record replaces one that cannot
// be written, which is one over MaxLine.
func (w *writer) encode(rec *Record) (line []byte, replaced bool) {
	out := *rec
	out.N += w.shift
	line, err := Encode(out)
	if err == nil {
		return line, false
	}
	w.warn("trace: record replaced by a gap", err)
	line, err = Encode(Record{T: out.T, N: out.N, K: KindGap, Lost: 1, From: out.T, Msg: "record too long"})
	if err != nil {
		w.warn("trace: gap record", err)
		line = []byte("\n")
	}
	return line, true
}

// rotate closes and renames the current file and deletes the oldest ones.
func (w *writer) rotate() error {
	w.close()
	stamp := w.firstTime().UTC().Format(stampLayout)
	names, err := rotated(w.r.dir)
	if err != nil {
		return err
	}
	target, seq := "trace-"+stamp+".jsonl", 0
	for _, name := range names {
		m := rotatedName.FindStringSubmatch(name)
		if m[1] != stamp {
			continue
		}
		// After the highest number in use, not in a gap: names sort by age.
		if n, err := strconv.Atoi(m[2]); err == nil && n > seq {
			seq = n
		}
		target = fmt.Sprintf("trace-%s_%06d.jsonl", stamp, seq+1)
	}
	if err := os.Rename(w.path, filepath.Join(w.r.dir, target)); err != nil {
		return err
	}
	w.size, w.torn, w.rotatedFrom = 0, false, target
	w.r.bytes.Store(0)

	// The new file stays even if the clock went back and its name sorts first.
	for excess := len(names) + 1 - w.r.o.MaxFiles; excess > 0 && len(names) > 0; excess-- {
		if err := os.Remove(filepath.Join(w.r.dir, names[0])); err != nil && !errors.Is(err, fs.ErrNotExist) {
			w.warn("trace: old file not deleted", err)
		}
		names = names[1:]
	}
	return nil
}

// firstTime is the time of the current file's first record, or of its last
// change if that line is damaged.
func (w *writer) firstTime() time.Time {
	f, err := os.Open(w.path)
	if err != nil {
		return w.r.o.Now()
	}
	defer func() { _ = f.Close() }()
	if line, err := readLine(bufio.NewReader(f)); err == nil {
		if rec, err := Parse(line); err == nil {
			return rec.T
		}
	}
	if fi, err := f.Stat(); err == nil {
		return fi.ModTime()
	}
	return w.r.o.Now()
}

func (w *writer) sync() error {
	if w.file == nil {
		return nil
	}
	if err := w.file.Sync(); err != nil {
		_ = w.file.Close()
		w.file = nil
		return err
	}
	return nil
}

// close syncs and closes the file. An error is logged only: what was written
// cannot be written again.
func (w *writer) close() {
	if w.file == nil {
		return
	}
	err := errors.Join(w.file.Sync(), w.file.Close())
	w.file = nil
	if err != nil {
		w.warn("trace: file not closed cleanly", err)
	}
}

// warn logs an error once per text and then hourly.
func (w *writer) warn(msg string, err error) {
	key, now := msg+err.Error(), w.r.o.Now()
	if last, ok := w.warned[key]; ok && now.Sub(last) < repeatWarn {
		return
	}
	if len(w.warned) >= 64 {
		clear(w.warned)
	}
	w.warned[key] = now
	w.r.log.Warn(msg, "error", err)
}

// rotated lists the renamed files, the oldest first.
func rotated(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir) // sorted by name
	if err != nil {
		return nil, err
	}
	var names []string
	for _, e := range entries {
		if rotatedName.MatchString(e.Name()) {
			names = append(names, e.Name())
		}
	}
	return names, nil
}

// Last opens the last trace file: the current one if it holds a record, else
// the newest renamed one. The reader ends at the last line that is complete
// now, size bytes from the start, and stays valid if the file is renamed or
// deleted. ok is false when there is no trace.
func (r *Recorder) Last() (rc io.ReadCloser, size int64, name string, ok bool) {
	if rc, size, ok = openCut(filepath.Join(r.dir, currentFile)); ok {
		return rc, size, currentFile, true
	}
	names, err := rotated(r.dir)
	if err != nil {
		return nil, 0, "", false
	}
	for i := len(names) - 1; i >= 0; i-- {
		if rc, size, ok = openCut(filepath.Join(r.dir, names[i])); ok {
			return rc, size, names[i], true
		}
	}
	return nil, 0, "", false
}

type cutFile struct {
	io.Reader
	io.Closer
}

func openCut(path string) (rc io.ReadCloser, size int64, ok bool) {
	f, err := os.Open(path) //nolint:gosec // a name of ours in the data directory
	if err != nil {
		return nil, 0, false
	}
	size, err = completeSize(f)
	if err != nil || size == 0 {
		_ = f.Close()
		return nil, 0, false
	}
	return cutFile{io.NewSectionReader(f, 0, size), f}, size, true
}

// completeSize is the length of f up to and including its last newline.
func completeSize(f *os.File) (int64, error) {
	fi, err := f.Stat()
	if err != nil {
		return 0, err
	}
	if !fi.Mode().IsRegular() {
		return 0, nil
	}
	buf := make([]byte, 64<<10)
	for end := fi.Size(); end > 0; {
		start := max(end-int64(len(buf)), 0)
		part := buf[:end-start]
		if _, err := f.ReadAt(part, start); err != nil {
			return 0, err
		}
		if i := bytes.LastIndexByte(part, '\n'); i >= 0 {
			return start + int64(i) + 1, nil
		}
		end = start
	}
	return 0, nil
}
