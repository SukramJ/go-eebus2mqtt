// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package trace

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"
)

// AutoOff is how long a trace switched on at run time stays on.
const AutoOff = 24 * time.Hour

// The sources of a switch.
const (
	SourceConfig = "config"
	SourceWeb    = "web"
	SourceMQTT   = "mqtt"
	SourceTimer  = "timer"
)

const (
	dirName = "trace"

	// Bounds of the queue, which is also the backlog while the disk fails.
	maxQueue      = 4096
	maxQueueBytes = 8 << 20
	// controlReserve is the room beyond maxQueue for headers and notes, so a
	// full queue does not hide that the trace was switched.
	controlReserve = 256

	writeBatch = 64
	retryAfter = 30 * time.Second
	// checkEvery bounds the sleep of the switch-off timer: the clock may jump.
	checkEvery = time.Minute

	defaultMaxSize  = 50 << 20
	defaultMaxFiles = 5
)

var errClosed = errors.New("trace: recorder is closed")

// ErrNotSaved is [Recorder.Set]'s error when the trace was switched but the
// state could not be written: it holds until the next start only.
var ErrNotSaved = errors.New("the switch holds until the next start only")

// File is what the recorder needs of an open trace file.
type File interface {
	io.WriteCloser
	Sync() error
}

// OpenFunc opens a trace file for appending and creates it if need be.
type OpenFunc func(path string) (File, error)

// Options configure a Recorder.
type Options struct {
	Dir      string // the data directory; the files go to <Dir>/trace
	MaxSize  int64  // bytes per file; 0 means 50 MiB
	MaxFiles int    // renamed files kept; 0 means 5
	Always   bool   // TRACE_ENABLE: on from start, never switched off by the timer
	Now      func() time.Time
	Open     OpenFunc // nil: os.OpenFile, append, 0600
	Header   Record   // app, version, commit, SKI and libs of every header

	// Withhold decides about the text of a recv or send record: "" keeps it,
	// anything else is written as the reason in place of the content. It runs
	// on the caller's goroutine, before the record is queued.
	Withhold func(text string) (reason string)
	// Scrub is applied to every log and note message, never to wire text.
	Scrub func(string) string
	Log   *slog.Logger
}

// State is what the recorder shows of itself.
type State struct {
	On      bool
	Until   time.Time // zero when off, or on without a timer
	Source  string    // who switched last
	Bytes   int64     // size of the current file
	Failing string    // the write error in force, "" when writing works
	Dropped int       // records lost since the start
}

// Recorder is the trace. Its methods are safe for concurrent use, and none
// but Flush and Close waits for a trace file.
type Recorder struct {
	o   Options
	log *slog.Logger
	dir string

	enabled atomic.Bool // stored under mu only
	bytes   atomic.Int64

	setMu sync.Mutex // orders switches together with their state file

	mu         sync.Mutex // guards the fields below; no file work under it
	queue      []Record   // the head stays queued until it is written
	queueBytes int
	n          uint64 // last sequence number given out
	pushed     int    // records ever queued
	popped     int    // records ever taken off the queue
	lost       int    // dropped since the last gap record
	lostFrom   time.Time
	dropped    int
	until      time.Time
	source     string
	failing    string
	closed     bool
	onChange   []func()
	flushes    []chan error

	wake     chan struct{}
	quit     chan struct{}
	done     chan struct{} // closed after closeErr is set
	closeErr error
	w        writer // the writer goroutine's
}

// Open starts the recorder. It never fails: an unusable directory shows in
// State as Failing once there is something to write.
func Open(o Options) *Recorder {
	if o.MaxSize <= 0 {
		o.MaxSize = defaultMaxSize
	}
	if o.MaxFiles <= 0 {
		o.MaxFiles = defaultMaxFiles
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Open == nil {
		o.Open = openFile
	}
	if o.Withhold == nil {
		o.Withhold = func(string) string { return "" }
	}
	if o.Scrub == nil {
		o.Scrub = func(s string) string { return s }
	}
	if o.Log == nil {
		o.Log = slog.New(slog.DiscardHandler)
	}
	o.Header.K, o.Header.V = KindHeader, FormatVersion

	r := &Recorder{
		o:    o,
		log:  o.Log,
		dir:  filepath.Join(o.Dir, dirName),
		wake: make(chan struct{}, 1),
		quit: make(chan struct{}),
		done: make(chan struct{}),
	}
	r.w = newWriter(r)
	if fi, err := os.Stat(r.w.path); err == nil {
		r.bytes.Store(fi.Size())
	}
	r.restore()
	go r.run()
	go r.timer()
	return r
}

func openFile(path string) (File, error) {
	return os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600) //nolint:gosec // a fixed name in the data directory
}

// restore sets the switch at start: TRACE_ENABLE, else the kept state.
func (r *Recorder) restore() {
	if r.o.Always {
		r.start(SourceConfig, time.Time{})
		return
	}
	st, err := loadState(r.dir)
	if err != nil {
		r.log.Warn("trace: state not readable, trace is off", "error", err)
		return
	}
	r.source = st.Source
	switch {
	case !st.On:
	case r.o.Now().Before(st.Until):
		r.start(st.Source, st.Until)
	default:
		// Without a time it was TRACE_ENABLE that held it on, and that is gone.
		r.source = SourceTimer
		if st.Until.IsZero() {
			r.source = SourceConfig
		}
		r.mu.Lock()
		r.control(r.o.Header)
		r.control(r.note(EventOff, r.source, "switched off at start: the trace had run out"))
		r.mu.Unlock()
		r.signal()
		if err := saveState(r.dir, savedState{Source: r.source}); err != nil {
			r.log.Warn("trace: state not saved", "error", err)
		}
	}
}

func (r *Recorder) start(source string, until time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.source, r.until = source, until
	r.enabled.Store(true)
	r.control(r.o.Header)
	r.control(r.note(EventStart, source, ""))
	r.signal()
}

func (r *Recorder) note(event, source, msg string) Record {
	return Record{K: KindNote, Event: event, Source: source, Msg: r.o.Scrub(msg)}
}

// Enabled reports whether the trace is on.
func (r *Recorder) Enabled() bool { return r.enabled.Load() }

// Set switches the trace and keeps the state for the next start. Switching on
// while on starts the time to AutoOff again. The switch takes effect even if
// the state cannot be written; that is [ErrNotSaved].
func (r *Recorder) Set(on bool, source string) error {
	r.setMu.Lock()
	flipped, err := r.set(on, source)
	r.setMu.Unlock()
	if flipped {
		r.notify()
	}
	return err
}

// set runs under setMu.
func (r *Recorder) set(on bool, source string) (flipped bool, err error) {
	event := EventOff
	if on {
		event = EventOn
	}
	note := r.note(event, source, "")

	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return false, errClosed
	}
	was := r.enabled.Load()
	flipped = was != on
	if flipped {
		if on {
			r.control(r.o.Header)
		}
		r.control(note)
		r.enabled.Store(on)
	}
	if flipped || (on && !r.o.Always) {
		r.source = source
	}
	r.until = time.Time{}
	if on && !r.o.Always {
		r.until = r.o.Now().UTC().Add(AutoOff)
	}
	st := savedState{On: on, Until: r.until, Source: r.source}
	r.mu.Unlock()
	r.signal()
	if err := saveState(r.dir, st); err != nil {
		return flipped, fmt.Errorf("%w: %w", ErrNotSaved, err)
	}
	return flipped, nil
}

// timer switches the trace off when its time is up.
func (r *Recorder) timer() {
	for {
		wait := checkEvery
		r.mu.Lock()
		if r.enabled.Load() && !r.until.IsZero() {
			wait = min(max(r.until.Sub(r.o.Now()), 10*time.Millisecond), checkEvery)
		}
		r.mu.Unlock()
		t := time.NewTimer(wait)
		select {
		case <-r.quit:
			t.Stop()
			return
		case <-t.C:
		}
		r.setMu.Lock()
		flipped := r.expire()
		r.setMu.Unlock()
		if flipped {
			r.notify()
		}
	}
}

// expire runs under setMu.
func (r *Recorder) expire() (flipped bool) {
	r.mu.Lock()
	due := r.enabled.Load() && !r.until.IsZero() && !r.o.Now().Before(r.until)
	r.mu.Unlock()
	if !due {
		return false
	}
	flipped, err := r.set(false, SourceTimer)
	if err != nil {
		r.log.Warn("trace: switched off by the timer, state not saved", "error", err)
	}
	return flipped
}

// OnChange adds a function to call after the trace went on or off, or began
// or ceased to fail. It is called without a lock, possibly on the writer's
// goroutine: it must not block or wait for Flush or Close.
func (r *Recorder) OnChange(f func()) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.onChange = append(r.onChange, f)
}

func (r *Recorder) notify() {
	r.mu.Lock()
	fs := r.onChange[:len(r.onChange):len(r.onChange)]
	r.mu.Unlock()
	for _, f := range fs {
		f()
	}
}

// Message records a SHIP message; dir is "recv" or "send", any other value is
// ignored. It never waits for the disk.
func (r *Recorder) Message(dir, ski, text string) {
	if !r.enabled.Load() || (dir != KindRecv && dir != KindSend) {
		return
	}
	rec := Record{K: dir, SKI: ski}
	if reason := r.o.Withhold(text); reason != "" {
		rec.Redacted, rec.Len = reason, len(text)
	} else {
		rec.Text = &text
	}
	r.push(rec)
}

// Line records another line the libraries logged. It never waits for the disk.
func (r *Recorder) Line(level, msg string) {
	if !r.enabled.Load() {
		return
	}
	r.push(Record{K: KindLog, Lvl: level, Msg: r.o.Scrub(msg)})
}

// push queues a recv, send or log record, or counts it as lost.
func (r *Recorder) push(rec Record) {
	r.mu.Lock()
	if !r.enabled.Load() { // switched off since the caller looked
		r.mu.Unlock()
		return
	}
	fits := len(r.queue) < maxQueue && r.queueBytes+cost(&rec) <= maxQueueBytes
	if fits && r.lost > 0 {
		r.gap() // directly after the lost run, ahead of rec
	}
	r.stamp(&rec)
	if fits {
		r.append(&rec)
	} else {
		r.lose(&rec)
	}
	r.mu.Unlock()
	r.signal()
}

// control queues a header or note. Runs under mu.
func (r *Recorder) control(rec Record) {
	full := len(r.queue) >= maxQueue+controlReserve
	if !full && r.lost > 0 {
		r.gap()
	}
	r.stamp(&rec)
	if full {
		r.lose(&rec)
		return
	}
	r.append(&rec)
}

// stamp gives the record its time and number. Runs under mu, so both rise in
// queue order. A lost record keeps its number: that is the jump in the file.
func (r *Recorder) stamp(rec *Record) {
	r.n++
	rec.N, rec.T = r.n, r.o.Now().UTC().Round(0)
}

func (r *Recorder) append(rec *Record) {
	r.queue = append(r.queue, *rec)
	r.queueBytes += cost(rec)
	r.pushed++
}

func (r *Recorder) lose(rec *Record) {
	if r.lost == 0 {
		r.lostFrom = rec.T
	}
	r.lost++
	r.dropped++
	if len(r.queue) == 0 { // larger than the whole queue; no pop will follow
		r.gap()
	}
}

// gap queues the gap record of the lost run. Runs under mu.
func (r *Recorder) gap() {
	rec := Record{K: KindGap, Lost: r.lost, From: r.lostFrom, Msg: "queue full"}
	r.stamp(&rec)
	r.append(&rec)
	r.lost = 0
}

// pop takes the k written records off the queue.
func (r *Recorder) pop(k int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := range k {
		r.queueBytes -= cost(&r.queue[i])
		r.queue[i] = Record{}
	}
	r.queue = r.queue[k:]
	r.popped += k
	if k > 0 && r.lost > 0 {
		r.gap()
	}
	if len(r.queue) == 0 {
		r.queue = nil
	}
}

func cost(rec *Record) int {
	c := len(rec.SKI) + len(rec.Msg)
	if rec.Text != nil {
		c += len(*rec.Text)
	}
	return c
}

func (r *Recorder) signal() {
	select {
	case r.wake <- struct{}{}:
	default:
	}
}

// State returns the current state; it never waits for the disk.
func (r *Recorder) State() State {
	r.mu.Lock()
	defer r.mu.Unlock()
	return State{
		On:      r.enabled.Load(),
		Until:   r.until,
		Source:  r.source,
		Bytes:   r.bytes.Load(),
		Failing: r.failing,
		Dropped: r.dropped,
	}
}

// Flush waits until everything recorded before the call is written and
// synced. It returns the write error if that fails, without waiting for the
// next attempt.
func (r *Recorder) Flush(ctx context.Context) error {
	if r.setMu.TryLock() { // a switch in progress needs no expiry check
		flipped := r.expire()
		r.setMu.Unlock()
		if flipped {
			r.notify()
		}
	}
	reply := make(chan error, 1)
	r.mu.Lock()
	if !r.closed {
		r.flushes = append(r.flushes, reply)
	}
	r.mu.Unlock()
	r.signal()
	select {
	case err := <-reply:
		return err
	case <-r.done:
		return r.closeErr
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Close writes what is queued and a last note, syncs, and returns at the
// latest when ctx ends. The kept state stays as it is, so a trace that is on
// continues at the next start. A second call waits for the same end.
func (r *Recorder) Close(ctx context.Context) error {
	stop := r.note(EventStop, "", "")
	r.mu.Lock()
	if !r.closed {
		r.closed = true
		if r.enabled.Load() {
			r.control(stop)
			r.enabled.Store(false)
		}
		close(r.quit)
	}
	r.mu.Unlock()
	select {
	case <-r.done:
		return r.closeErr
	default:
	}
	select {
	case <-r.done:
		return r.closeErr
	case <-ctx.Done():
		return ctx.Err()
	}
}

// run is the writer goroutine.
func (r *Recorder) run() {
	defer close(r.done)
	var retry <-chan time.Time
	for {
		closing := false
		select {
		case <-r.wake:
		case <-retry:
		case <-r.quit:
			closing = true
		}
		err := r.round(closing)
		for closing && err == nil && r.pending() {
			err = r.round(closing)
		}
		if closing {
			r.w.close()
			r.closeErr = err
			return
		}
		retry = nil
		if err != nil {
			retry = time.After(retryAfter)
		} else if r.pending() {
			r.signal()
		}
	}
}

func (r *Recorder) pending() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.queue) > 0
}

// round writes what was recorded when it began and answers the flushes that
// were waiting then.
func (r *Recorder) round(final bool) error {
	r.mu.Lock()
	flushes := r.flushes
	r.flushes = nil
	target := r.pushed
	if r.lost > 0 {
		target++ // the gap record is the next one queued
	}
	r.mu.Unlock()

	err := r.drain(target)
	if err == nil && (final || len(flushes) > 0) {
		err = r.w.sync()
	}
	if err == nil && !r.enabled.Load() && !r.pending() {
		r.w.close()
	}
	r.report(err)
	for _, reply := range flushes {
		reply <- err
	}
	return err
}

func (r *Recorder) drain(target int) error {
	if r.w.failed { // prove that writing works before failing is cleared
		if err := r.w.open(); err != nil {
			return err
		}
	}
	batch := make([]Record, 0, writeBatch)
	for {
		r.mu.Lock()
		k := min(len(r.queue), writeBatch)
		if r.popped >= target {
			k = 0
		}
		batch = append(batch[:0], r.queue[:k]...)
		r.mu.Unlock()
		if k == 0 {
			return nil
		}
		var (
			written int
			err     error
		)
		for i := range batch {
			var ok bool
			if ok, err = r.w.write(&batch[i]); ok {
				written++
			}
			if err != nil {
				break
			}
		}
		clear(batch)
		r.pop(written)
		if err != nil {
			return err
		}
	}
}

// report keeps the failing state and tells of its changes.
func (r *Recorder) report(err error) {
	text := ""
	if err != nil {
		text = err.Error()
	}
	r.w.failed = err != nil
	r.mu.Lock()
	flipped := (r.failing == "") != (text == "")
	r.failing = text
	r.mu.Unlock()
	if err != nil {
		r.w.warn("trace: not written, will be retried", err)
	} else if flipped {
		r.log.Info("trace: writing works again")
	}
	if flipped {
		r.notify()
	}
}
