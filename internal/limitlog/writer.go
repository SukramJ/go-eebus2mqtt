// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package limitlog

import (
	"fmt"
	"io"
	"log/slog"
	"os"
	"time"
)

// writer owns the open file. Its fields belong to the goroutine of run.
type writer struct {
	l         *Log
	opener    OpenFunc
	retention time.Duration

	file  File // nil: none open
	path  string
	dirty bool // written since the last Sync

	needNewline bool   // the open file ends, or may end, within a line
	needHeader  bool   // the open file has no header line
	ownTorn     string // the file a failed write of this process may have torn
	tornGap     bool   // an unclean stop was found and no gap row says so yet
	unsynced    string // the file whose Sync failed

	err     error    // the last step failed
	backlog []Record // rows of failed steps, oldest first

	keepAll   bool // the clock guard: nothing is pruned
	lastPrune time.Time
}

func (w *writer) run() {
	defer close(w.l.done)
	retry := time.NewTimer(retryAfter)
	defer retry.Stop()
	daily := time.NewTicker(pruneCheck)
	defer daily.Stop()

	if w.err == nil {
		w.step(nil, true) // repair a torn tail now, not with the next row
	}
	for {
		if w.err != nil {
			retry.Reset(retryAfter)
		} else {
			retry.Stop()
		}
		select {
		case r := <-w.l.queue:
			w.step(w.take(r), false)
		case reply := <-w.l.flush:
			w.step(w.take(), false)
			reply <- w.err
		case <-retry.C:
			w.step(nil, false)
		case <-daily.C:
			if now := w.l.now(); now.Sub(w.lastPrune) >= pruneEvery || now.Before(w.lastPrune) {
				w.prune(now)
			}
		case <-w.l.stop:
			w.finish()
			return
		}
	}
}

// take returns first and what is queued behind it.
func (w *writer) take(first ...Record) []Record {
	batch := first
	for range len(w.l.queue) {
		batch = append(batch, <-w.l.queue)
	}
	return batch
}

// finish writes what is left after Close.
func (w *writer) finish() {
	w.step(w.take(), false)
	if err := w.closeFile(); err != nil && w.err == nil {
		w.err = err
		w.l.fail(err)
	}
	if n := len(w.backlog); n > 0 {
		w.lose(w.backlog)
		w.backlog = nil
		w.l.log.Error("limitation log closed with unwritten rows",
			slog.Int("rows", n), slog.String("error", w.err.Error()))
	}
	w.l.closeErr = w.err
}

// step writes the backlog, then batch, then syncs once. What cannot be
// written goes to the backlog. With probe the current file is prepared even
// if there is nothing to write.
func (w *writer) step(batch []Record, probe bool) {
	rest, err := w.write(batch, probe || w.err != nil)
	if err == nil {
		w.err = nil
		w.l.recovered()
		return
	}
	w.err = err
	// Reopened with the next step, which also looks at how the file ends.
	if cerr := w.closeFile(); cerr != nil {
		w.l.log.Debug("limitation log file closed after an error", slog.String("error", cerr.Error()))
	}
	n := min(len(rest), backlogSize-len(w.backlog))
	w.backlog = append(w.backlog, rest[:n]...)
	w.lose(rest[n:])
	w.l.fail(err)
}

// write returns the rows of batch that are not written.
func (w *writer) write(batch []Record, probe bool) (rest []Record, err error) {
	if w.unsynced != "" {
		if err := w.open(w.unsynced); err != nil {
			return batch, err
		}
		w.dirty, w.unsynced = true, ""
	}
	if probe {
		if err := w.ready(w.l.now()); err != nil {
			return batch, err
		}
	}
	recovering := w.err != nil
	for len(w.backlog) > 0 {
		if err := w.writeRow(&w.backlog[0]); err != nil {
			return batch, err
		}
		w.backlog = w.backlog[1:]
	}
	w.backlog = nil
	if recovering {
		if err := w.writeLoss(); err != nil {
			return batch, err
		}
	}
	for i := range batch {
		if err := w.writeRow(&batch[i]); err != nil {
			return batch[i:], err
		}
	}
	// Rows are lost behind a full queue, so the gap row follows what is
	// still queued: with the next step.
	if len(w.l.queue) == 0 {
		if err := w.writeLoss(); err != nil {
			return nil, err
		}
	}
	return nil, w.sync()
}

// writeRow writes r to the file of its month.
func (w *writer) writeRow(r *Record) error {
	if err := w.ready(r.Time); err != nil {
		return err
	}
	return w.put(r.line())
}

// ready opens the file of t's month and brings it to the start of a line
// below a header. After an unclean stop it also writes the gap row, which
// belongs to the current month like every gap row.
func (w *writer) ready(t time.Time) error {
	if err := w.prepare(w.l.path(t)); err != nil {
		return err
	}
	if !w.tornGap {
		return nil
	}
	w.tornGap = false
	if err := w.writeGap("unclean stop; the line above is torn and rows after it may be lost"); err != nil {
		w.tornGap = true
		return err
	}
	return w.prepare(w.l.path(t))
}

func (w *writer) prepare(path string) error {
	if err := w.open(path); err != nil {
		return err
	}
	if w.needNewline {
		if err := w.put([]byte("\n")); err != nil {
			return err
		}
		w.needNewline = false
	}
	if w.needHeader {
		if err := w.put([]byte(Header + "\n")); err != nil {
			return err
		}
		w.needHeader = false
	}
	return nil
}

// writeGap writes a gap row and shows it among the recent rows.
func (w *writer) writeGap(reason string) error {
	r := Record{Time: w.l.now(), Kind: KindGap, Reason: reason}
	if err := w.writeRow(&r); err != nil {
		return err
	}
	w.l.mu.Lock()
	defer w.l.mu.Unlock()
	w.l.remember(r)
	return nil
}

// writeLoss writes one gap row for the lost rows no gap row names yet.
func (w *writer) writeLoss() error {
	w.l.mu.Lock()
	lost := w.l.unnamed
	w.l.unnamed = loss{}
	w.l.mu.Unlock()
	if lost.rows == 0 {
		return nil
	}
	err := w.writeGap(fmt.Sprintf("%d rows lost; first %s; %s", lost.rows, formatTime(lost.first), lost.err))
	if err != nil {
		w.l.mu.Lock()
		lost.add(w.l.unnamed)
		w.l.unnamed = lost
		w.l.mu.Unlock()
	}
	return err
}

// lose counts rows the backlog has no room for.
func (w *writer) lose(rows []Record) {
	if len(rows) == 0 {
		return
	}
	w.l.mu.Lock()
	defer w.l.mu.Unlock()
	w.l.lose(loss{rows: len(rows), first: rows[0].Time, err: w.err.Error()})
}

// open makes path the open file. It writes nothing.
func (w *writer) open(path string) error {
	if w.file != nil && w.path == path {
		return nil
	}
	if err := w.closeFile(); err != nil {
		return err
	}
	if err := os.MkdirAll(w.l.dir, 0o700); err != nil {
		return err
	}
	end := inspect(path)
	f, err := w.opener(path)
	if err != nil {
		return err
	}
	w.file, w.path = f, path
	w.needNewline = end == endTorn || end == endTornHeader || end == endUnknown
	w.needHeader = end == endEmpty || end == endTornHeader
	if (end == endTorn || end == endTornHeader) && w.ownTorn != path {
		w.tornGap = true
	}
	return nil
}

// put writes b with one Write.
func (w *writer) put(b []byte) error {
	n, err := w.file.Write(b)
	if n > 0 {
		w.dirty = true
	}
	if err == nil && n < len(b) {
		err = io.ErrShortWrite
	}
	if err != nil {
		w.ownTorn = w.path
		return err
	}
	w.ownTorn = ""
	return nil
}

// sync syncs the open file. Rows whose Sync failed are in the file; they are
// synced again after reopening it, not written twice.
func (w *writer) sync() error {
	if w.file == nil || !w.dirty {
		return nil
	}
	w.dirty = false
	if err := w.file.Sync(); err != nil {
		w.unsynced = w.path
		return err
	}
	return nil
}

func (w *writer) closeFile() error {
	if w.file == nil {
		return nil
	}
	err := w.sync()
	if cerr := w.file.Close(); err == nil {
		err = cerr
	}
	w.file, w.path = nil, ""
	return err
}
