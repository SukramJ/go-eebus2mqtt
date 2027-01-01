// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package limitlog

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"time"
)

const (
	monthLayout = "2006-01"

	// clockJump is how far the clock may be ahead of the newest file before
	// pruning is off: a host without a battery-backed clock that starts
	// decades ahead would otherwise delete the whole log.
	clockJump = 400 * 24 * time.Hour

	// preloadBytes bounds what is read of a file's tail for the recent rows.
	preloadBytes = 1 << 20
	inspectBytes = 64 << 10
)

var fileName = regexp.MustCompile(`^limits-(\d{4}-\d{2})\.csv$`)

func (l *Log) monthPath(month string) string {
	return filepath.Join(l.dir, "limits-"+month+".csv")
}

// path is the file of t's month in UTC.
func (l *Log) path(t time.Time) string { return l.monthPath(t.UTC().Format(monthLayout)) }

// months lists the months with a file, ascending. A missing directory has
// none.
func (l *Log) months() ([]string, error) {
	entries, err := os.ReadDir(l.dir) // sorted by name
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	var months []string
	for _, e := range entries {
		m := fileName.FindStringSubmatch(e.Name())
		if m == nil || !e.Type().IsRegular() {
			continue
		}
		if _, err := time.Parse(monthLayout, m[1]); err == nil {
			months = append(months, m[1])
		}
	}
	return months, nil
}

// Months lists the months with a file as "YYYY-MM", ascending.
func (l *Log) Months() []string {
	months, err := l.months()
	if err != nil {
		l.log.Debug("limitation log not listed", slog.String("error", err.Error()))
	}
	return months
}

// WriteCSV writes the header once and then the data lines of the files from
// month from to month to, both inclusive and "" for an open end, byte for
// byte as stored. A last line without a line break is left out: it is torn
// or being written. A file that cannot be read is skipped and reported after
// the others. It does not flush.
func (l *Log) WriteCSV(w io.Writer, from, to string) error {
	for _, m := range []string{from, to} {
		if _, err := time.Parse(monthLayout, m); m != "" && err != nil {
			return fmt.Errorf("limitlog: %q is not a month (YYYY-MM)", m)
		}
	}
	bw := bufio.NewWriterSize(w, 64<<10)
	if _, err := bw.WriteString(Header + "\n"); err != nil {
		return err
	}
	months, err := l.months()
	unread := []error{err}
	for _, m := range months {
		if (from != "" && m < from) || (to != "" && m > to) {
			continue
		}
		readErr, writeErr := copyRows(bw, l.monthPath(m))
		if writeErr != nil {
			return writeErr
		}
		if !errors.Is(readErr, fs.ErrNotExist) { // pruned in the meantime
			unread = append(unread, readErr)
		}
	}
	if err := bw.Flush(); err != nil {
		return err
	}
	return errors.Join(unread...)
}

// copyRows copies the complete lines of path except headers. There is a
// second one if the first was torn.
func copyRows(w io.Writer, path string) (readErr, writeErr error) {
	f, err := os.Open(path) //nolint:gosec // a month file of the log directory
	if err != nil {
		return err, nil
	}
	defer func() { _ = f.Close() }()
	r := bufio.NewReaderSize(f, 64<<10)
	for {
		line, err := r.ReadBytes('\n')
		if errors.Is(err, io.EOF) {
			return nil, nil
		}
		if err != nil {
			return err, nil
		}
		if string(line) == Header+"\n" {
			continue
		}
		if _, err := w.Write(line); err != nil {
			return nil, err
		}
	}
}

// fileEnd says how a file ends.
type fileEnd int

const (
	endClean      fileEnd = iota // with a line break
	endEmpty                     // missing or empty
	endTorn                      // within a line
	endTornHeader                // within its first line
	endUnknown                   // not readable
)

func inspect(path string) fileEnd {
	tail, whole, err := readTail(path, inspectBytes)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return endEmpty
	case err != nil:
		return endUnknown
	case len(tail) == 0:
		return endEmpty
	case tail[len(tail)-1] == '\n':
		return endClean
	case whole && !bytes.ContainsRune(tail, '\n') && string(tail) != Header:
		return endTornHeader
	}
	return endTorn
}

// readTail reads up to limit bytes from the end of path; whole says that
// this is the whole file.
func readTail(path string, limit int64) (tail []byte, whole bool, err error) {
	f, err := os.Open(path) //nolint:gosec // a month file of the log directory
	if err != nil {
		return nil, false, err
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return nil, false, err
	}
	start := max(0, info.Size()-limit)
	tail, err = io.ReadAll(io.NewSectionReader(f, start, limit))
	return tail, start == 0, err
}

// preload fills the recent rows from the tails of the current file and the
// one before it, so that they are not empty at the start of a month.
func (l *Log) preload(now time.Time) {
	months, err := l.months()
	if err != nil {
		return // opening the file reports it
	}
	current := now.UTC().Format(monthLayout)
	for len(months) > 0 && months[len(months)-1] > current {
		months = months[:len(months)-1]
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, m := range months[max(0, len(months)-2):] {
		tail, whole, err := readTail(l.monthPath(m), preloadBytes)
		if err != nil {
			continue
		}
		if !whole {
			_, tail, _ = bytes.Cut(tail, []byte("\n"))
		}
		for {
			line, rest, complete := bytes.Cut(tail, []byte("\n"))
			if !complete {
				break
			}
			if r, err := parseLine(line); err == nil {
				l.remember(r)
			}
			tail = rest
		}
	}
}

// guardClock turns pruning off for this run if the clock is implausibly far
// ahead of the newest file, now or at an earlier start.
func (w *writer) guardClock(now time.Time) {
	months, err := w.l.months()
	if err != nil {
		return
	}
	var newest time.Time
	for _, m := range months {
		if info, err := os.Stat(w.l.monthPath(m)); err == nil && info.ModTime().After(newest) {
			newest = info.ModTime()
		}
	}
	if (!newest.IsZero() && now.Sub(newest) > clockJump) || jumped(months) {
		w.keepAll = true
		w.l.log.Warn("limitation log: the clock is far ahead of the newest file, no old file is deleted in this run",
			slog.Time("clock", now), slog.Time("newest", newest))
	}
}

// jumped reports whether the newest file is that far from the one before it:
// an earlier start with such a clock left it, and its modification time would
// make the same clock look right on the next start.
func jumped(months []string) bool {
	if len(months) < 2 {
		return false
	}
	before, err1 := time.Parse(monthLayout, months[len(months)-2])
	last, err2 := time.Parse(monthLayout, months[len(months)-1])
	return err1 == nil && err2 == nil && last.Sub(before) > clockJump
}

// firstMonth is the month of the first release. No row is older.
var firstMonth = time.Date(2026, time.December, 1, 0, 0, 0, 0, time.UTC)

// prune deletes the files whose month ended longer ago than the retention.
func (w *writer) prune(now time.Time) {
	w.lastPrune = now
	if w.keepAll {
		return
	}
	months, err := w.l.months()
	if err != nil {
		return // writing reports it
	}
	for _, m := range months {
		start, err := time.Parse(monthLayout, m)
		if err != nil || now.Sub(start.AddDate(0, 1, 0)) <= w.retention {
			continue
		}
		if start.Before(firstMonth) {
			continue // written before the clock was set: the rows' age is unknown
		}
		path := w.l.monthPath(m)
		if w.path == path {
			continue // in use for rows with an old time; the next run takes it
		}
		if err := os.Remove(path); err != nil {
			w.l.log.Warn("limitation log: old file not deleted", slog.String("error", err.Error()))
			continue
		}
		w.l.log.Info("limitation log: old file deleted", slog.String("month", m))
	}
}
