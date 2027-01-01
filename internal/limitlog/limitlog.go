// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

// Package limitlog keeps the limitation log: one CSV row per change of the
// limit in force and per verdict on a write of the control box, in one file
// per month.
//
// The log is append-only. No row is ever rewritten; retention deletes whole
// files. A single goroutine writes, so [Log.Append] never waits for the disk.
package limitlog

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"
)

// Kinds of a [Record].
const (
	KindInit       = "init"
	KindLimit      = "limit"
	KindRelease    = "release"
	KindExpired    = "expired"
	KindFailsafe   = "failsafe"
	KindTest       = "test"
	KindAck        = "ack"
	KindNack       = "nack"
	KindConfigAck  = "config_ack"
	KindConfigNack = "config_nack"
	// KindConfigReset is the return to the configured failsafe values.
	KindConfigReset = "config_reset"
	KindGap         = "gap" // rows that could not be written
)

// The basis of a limit the bridge accepted.
const (
	// BasisMQTT: it is published on MQTT.
	BasisMQTT = "mqtt"
	// BasisNoBroker: it is in force here and is published as soon as the MQTT
	// broker, which was not connected, is back.
	BasisNoBroker = "mqtt_unreachable"
)

// ReasonUser is the reason of a row somebody at the page caused.
const ReasonUser = "user"

// MinRetention is the floor of [Options.Retention]. It repeats the bound of
// internal/config on purpose: the log must not depend on the validation.
const MinRetention = 17520 * time.Hour

const (
	queueSize   = 1024
	backlogSize = 1024
	recentSize  = 50

	retryAfter    = 30 * time.Second
	pruneEvery    = 24 * time.Hour
	pruneCheck    = time.Hour
	logRepeat     = time.Hour
	maxErrorTexts = 64
)

var errQueueFull = errors.New("limitlog: the disk does not keep up, the queue is full")

// Record is one row. An empty string or a nil pointer is an empty column.
type Record struct {
	Time                    time.Time
	UseCase                 string // "lpc", "lpp"; empty for a gap
	Kind                    string // one of the Kind constants
	Value                   *float64
	Active                  *bool
	Duration                *time.Duration // column duration_s, in seconds
	StateBefore, StateAfter string
	Effective               *float64
	BoxSKI, Reason, Basis   string
}

func (r *Record) verdict() bool {
	switch r.Kind {
	case KindAck, KindNack, KindConfigAck, KindConfigNack:
		return true
	}
	return false
}

// clone detaches r from the caller's variables.
func (r Record) clone() Record {
	r.Value = clonePtr(r.Value)
	r.Active = clonePtr(r.Active)
	r.Duration = clonePtr(r.Duration)
	r.Effective = clonePtr(r.Effective)
	return r
}

func clonePtr[T any](p *T) *T {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

// File is an open month file.
type File interface {
	io.WriteCloser
	Sync() error
}

// OpenFunc opens path for appending and creates it with mode 0600.
type OpenFunc func(path string) (File, error)

// Options configure [Open].
type Options struct {
	Dir       string           // the data directory; the files go to <Dir>/limitlog
	Retention time.Duration    // at least MinRetention is kept
	Now       func() time.Time // nil: time.Now
	Open      OpenFunc         // nil: os.OpenFile
	Log       *slog.Logger     // nil: discard
}

// Health says whether rows reach the disk.
type Health struct {
	OK    bool
	Error string    // empty while OK
	Lost  int       // rows lost since the start
	Since time.Time // since when OK has its value
}

// loss are lost rows no gap row names yet.
type loss struct {
	rows  int
	first time.Time
	err   string
}

func (l *loss) add(o loss) {
	if o.rows == 0 {
		return
	}
	if l.rows == 0 {
		*l = o
		return
	}
	l.rows += o.rows
	if o.first.Before(l.first) {
		l.first = o.first
	}
}

// Log is the limitation log. Its methods are safe for concurrent use.
type Log struct {
	dir   string
	now   func() time.Time
	log   *slog.Logger
	queue chan Record
	flush chan chan error
	stop  chan struct{}
	done  chan struct{} // closed when the writer has ended

	mu       sync.Mutex // never held during file access or a callback
	recent   []Record   // oldest first
	verdicts []Record   // oldest first
	health   Health
	unnamed  loss
	logged   map[string]time.Time // error text -> last logged
	onHealth []func()
	closed   bool
	closeErr error // set before done is closed
}

// Open starts the log in <Dir>/limitlog. It never fails: with an unusable
// directory it returns a log whose [Log.Health] is failing and which keeps
// trying.
func Open(o Options) *Log {
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Log == nil {
		o.Log = slog.New(slog.DiscardHandler)
	}
	if o.Open == nil {
		o.Open = openFile
	}
	l := &Log{
		dir:    filepath.Join(o.Dir, "limitlog"),
		now:    o.Now,
		log:    o.Log,
		queue:  make(chan Record, queueSize),
		flush:  make(chan chan error),
		stop:   make(chan struct{}),
		done:   make(chan struct{}),
		logged: map[string]time.Time{},
	}
	now := l.now()
	l.health = Health{OK: true, Since: now}
	w := &writer{l: l, opener: o.Open, retention: max(o.Retention, MinRetention)}
	w.guardClock(now)
	w.prune(now)
	l.preload(now)
	if err := w.open(l.path(now)); err != nil {
		w.err = err
		l.fail(err)
	}
	go w.run()
	return l
}

func openFile(path string) (File, error) {
	return os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600) //nolint:gosec // a month file of the log directory
}

// Append queues r. It never blocks; a row that finds the queue full, or the
// log closed, is counted as lost.
func (l *Log) Append(r Record) {
	r = r.clone()
	if y := r.Time.UTC().Year(); r.Time.IsZero() || y < 1 || y > 9999 {
		r.Time = l.now() // no file name for it
	}
	now := l.now()

	l.mu.Lock()
	l.remember(r)
	if l.closed {
		l.health.Lost++
		l.mu.Unlock()
		return
	}
	select {
	case l.queue <- r:
		l.mu.Unlock()
		return
	default:
	}
	l.lose(loss{rows: 1, first: r.Time, err: errQueueFull.Error()})
	if !l.health.OK {
		l.mu.Unlock()
		return
	}
	report := l.failing(errQueueFull, now)
	l.mu.Unlock()
	// The writer is stuck and the caller must not wait for a log handler
	// or a callback.
	go report()
}

// remember keeps r for Recent and RecentVerdicts. Caller holds mu.
func (l *Log) remember(r Record) {
	l.recent = push(l.recent, r)
	if r.verdict() {
		l.verdicts = push(l.verdicts, r)
	}
}

func push(rows []Record, r Record) []Record {
	if len(rows) >= recentSize {
		rows = rows[:copy(rows, rows[1:])]
	}
	return append(rows, r)
}

// lose counts lost rows. Caller holds mu.
func (l *Log) lose(o loss) {
	l.health.Lost += o.rows
	l.unnamed.add(o)
}

// Recent returns up to n of the last 50 rows, newest first, whether or not
// they reached the disk.
func (l *Log) Recent(n int) []Record {
	l.mu.Lock()
	defer l.mu.Unlock()
	return newest(l.recent, n)
}

// RecentVerdicts returns up to n of the last 50 verdicts, newest first.
func (l *Log) RecentVerdicts(n int) []Record {
	l.mu.Lock()
	defer l.mu.Unlock()
	return newest(l.verdicts, n)
}

func newest(rows []Record, n int) []Record {
	n = max(0, min(n, len(rows)))
	out := slices.Clone(rows[len(rows)-n:])
	slices.Reverse(out)
	return out
}

// Lost is the number of rows lost since the start.
func (l *Log) Lost() int { return l.Health().Lost }

// Health returns the current state.
func (l *Log) Health() Health {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.health
}

// OnHealth registers f to be called when Health().OK changes. No lock is
// held during the call, but the writer may wait for it: f must not call
// Flush or Close.
func (l *Log) OnHealth(f func()) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.onHealth = append(l.onHealth, f)
}

// fail records a file error.
func (l *Log) fail(err error) {
	now := l.now()
	l.mu.Lock()
	report := l.failing(err, now)
	l.mu.Unlock()
	report()
}

// failing sets the state and returns what is to be done without the lock:
// the log line, if one is due, and the callbacks, if OK changed. Caller
// holds mu.
func (l *Log) failing(err error, now time.Time) (report func()) {
	text := err.Error()
	due := l.logDue(text, now)
	var calls []func()
	if l.health.OK {
		l.health.OK, l.health.Since = false, now
		calls = slices.Clone(l.onHealth)
	}
	l.health.Error = text
	lost := l.health.Lost
	return func() {
		if due {
			l.log.Error("limitation log not written", slog.String("error", text), slog.Int("lost", lost))
		}
		for _, f := range calls {
			f()
		}
	}
}

// logDue says whether text is to be logged: once, then hourly. Caller
// holds mu.
func (l *Log) logDue(text string, now time.Time) bool {
	if last, ok := l.logged[text]; ok {
		if d := now.Sub(last); d >= 0 && d < logRepeat {
			return false
		}
	} else if len(l.logged) >= maxErrorTexts {
		clear(l.logged)
	}
	l.logged[text] = now
	return true
}

// recovered records that everything handed to the writer is on the disk.
func (l *Log) recovered() {
	now := l.now()
	l.mu.Lock()
	// Rows lost in the meantime: the queue is not empty then, so the
	// writer comes back here after naming them.
	if l.health.OK || l.unnamed.rows > 0 {
		l.mu.Unlock()
		return
	}
	l.health.OK, l.health.Error, l.health.Since = true, "", now
	calls := slices.Clone(l.onHealth)
	lost := l.health.Lost
	l.mu.Unlock()
	l.log.Info("limitation log written again", slog.Int("lost", lost))
	for _, f := range calls {
		f()
	}
}

// Flush writes what was appended before the call, retrying after an earlier
// error. It returns the write error if rows are still not on the disk, or
// the error of ctx.
func (l *Log) Flush(ctx context.Context) error {
	reply := make(chan error, 1)
	select {
	case l.flush <- reply:
	case <-l.done:
		return l.closeErr
	case <-ctx.Done():
		return ctx.Err()
	}
	select {
	case err := <-reply:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Close writes what is queued, syncs and closes the file. It returns at the
// latest when ctx ends. Closing again waits for the same end.
func (l *Log) Close(ctx context.Context) error {
	l.mu.Lock()
	if !l.closed {
		l.closed = true
		close(l.stop)
	}
	l.mu.Unlock()
	select {
	case <-l.done:
		return l.closeErr
	default:
	}
	select {
	case <-l.done:
		return l.closeErr
	case <-ctx.Done():
		return ctx.Err()
	}
}
