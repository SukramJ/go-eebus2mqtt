// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package trace

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

var t0 = time.Date(2026, 12, 22, 10, 15, 30, 1, time.UTC)

// fakeClock stands still until the test moves it.
type fakeClock struct{ offset atomic.Int64 }

func (c *fakeClock) now() time.Time          { return t0.Add(time.Duration(c.offset.Load())) }
func (c *fakeClock) advance(d time.Duration) { c.offset.Add(int64(d)) }

func flush(t *testing.T, r *Recorder) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := r.Flush(ctx); err != nil {
		t.Fatal(err)
	}
}

func closeRecorder(t *testing.T, r *Recorder) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := r.Close(ctx); err != nil {
		t.Fatal(err)
	}
}

func current(dir string) string { return filepath.Join(dir, "trace", "trace.jsonl") }

func readFile(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func records(t *testing.T, path string) []Record {
	t.Helper()
	recs, err := ReadAll(bytes.NewReader(readFile(t, path)))
	if err != nil {
		t.Fatal(err)
	}
	return recs
}

func ofKind(recs []Record, kind string) []Record {
	var out []Record
	for i := range recs {
		if recs[i].K == kind {
			out = append(out, recs[i])
		}
	}
	return out
}

// blockedFile holds every write until release is closed.
type blockedFile struct {
	File
	release <-chan struct{}
}

func (f blockedFile) Write(b []byte) (int, error) {
	<-f.release
	return f.File.Write(b)
}

// openBlocked starts a recorder, switched on, whose disk hangs until release
// is called.
func openBlocked(t *testing.T, dir string, clock *fakeClock) (r *Recorder, release func()) {
	t.Helper()
	gate := make(chan struct{})
	var released atomic.Bool
	release = func() {
		if released.CompareAndSwap(false, true) {
			close(gate)
		}
	}
	r = Open(Options{Dir: dir, Always: true, Now: clock.now, Open: func(path string) (File, error) {
		f, err := openFile(path)
		return blockedFile{File: f, release: gate}, err
	}})
	t.Cleanup(release)
	return r, release
}

// within fails the test if f does not return within d.
func within(t *testing.T, d time.Duration, f func()) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		f()
	}()
	select {
	case <-done:
	case <-time.After(d):
		t.Fatalf("the callers did not return within %s on a blocked disk", d)
	}
}

func TestNeverBlocks(t *testing.T) {
	dir := t.TempDir()
	r, release := openBlocked(t, dir, &fakeClock{})
	const messages = 100_000
	within(t, time.Second, func() {
		for range messages {
			r.Message(KindRecv, "ski", "text")
		}
	})
	release()
	flush(t, r)
	closeRecorder(t, r)

	recs := records(t, current(dir))
	kept, lost := len(ofKind(recs, KindRecv)), 0
	for _, g := range ofKind(recs, KindGap) {
		lost += g.Lost
	}
	if lost == 0 || kept+lost != messages || r.State().Dropped != lost {
		t.Fatalf("kept %d, gap records name %d, dropped %d, of %d", kept, lost, r.State().Dropped, messages)
	}
}

// After a loss a record that fits is kept again, and the gap record stands
// between it and what was queued before the loss.
func TestGap_AheadOfTheNextRecord(t *testing.T) {
	dir := t.TempDir()
	clock := &fakeClock{}
	r, release := openBlocked(t, dir, clock)
	big := strings.Repeat("x", 1_000_000)
	for range 8 { // 8 MB of the queue's 8 MiB
		r.Message(KindRecv, "ski", big)
	}
	clock.advance(time.Second)
	r.Message(KindRecv, "ski", big) // does not fit
	clock.advance(time.Second)
	r.Message(KindRecv, "ski", "small")
	release()
	flush(t, r)
	closeRecorder(t, r)

	recs := records(t, current(dir))
	// header, start, 8 messages, gap, the small one, stop
	if len(recs) != 13 {
		t.Fatalf("%d records, want 13", len(recs))
	}
	last, gap, small := recs[9], recs[10], recs[11]
	if gap.K != KindGap || gap.Lost != 1 || !gap.From.Equal(t0.Add(time.Second)) {
		t.Fatalf("record 11 is %s lost %d from %v, want the gap of the one lost message", gap.K, gap.Lost, gap.From)
	}
	if small.K != KindRecv || *small.Text != "small" {
		t.Fatalf("record 12 is %s, want the small message", small.K)
	}
	// The number of the lost record is the only one missing.
	if gap.N != last.N+2 || small.N != gap.N+1 {
		t.Fatalf("numbers %d, %d, %d", last.N, gap.N, small.N)
	}
}

// The hook below stands in for the daemon's, which is guarded where it lives;
// this holds the recorder to asking it and to writing no content then.
func TestPIN_Withheld(t *testing.T) {
	const (
		pin    = `{"connectionPinInput":[{"pin":"12345678"}]}`
		inside = `{"data":[{"note":"connectionPinInput"}]}`
	)
	dir := t.TempDir()
	r := Open(Options{Dir: dir, Always: true, Withhold: func(text string) string {
		if text == pin {
			return "pin"
		}
		return ""
	}})
	r.Message(KindRecv, "ski", pin)
	r.Message(KindRecv, "ski", inside)
	closeRecorder(t, r)

	if bytes.Contains(readFile(t, current(dir)), []byte("12345678")) {
		t.Error("the PIN is in the file")
	}
	got := ofKind(records(t, current(dir)), KindRecv)
	if len(got) != 2 || got[0].Redacted != "pin" || got[0].Len != len(pin) || got[0].Text != nil {
		t.Fatalf("records %+v, want the first withheld", got)
	}
	if got[1].Redacted != "" || got[1].Text == nil || *got[1].Text != inside {
		t.Fatalf("second record %+v, want the text byte-exact", got[1])
	}
}

// Stand-ins for the daemon's two hooks: the redactor for log lines, the
// withholding check for wire text.
func TestSecret_Withheld(t *testing.T) {
	const secret = "0a1b2c3d4e5f60718293a4b5c6d7e8f9"
	upper := strings.ToUpper(secret)
	dir := t.TempDir()
	r := Open(Options{
		Dir: dir, Always: true,
		Withhold: func(text string) string {
			if strings.Contains(strings.ToLower(text), secret) {
				return "secret"
			}
			return ""
		},
		Scrub: func(s string) string { return strings.ReplaceAll(s, secret, "[redacted]") },
	})
	r.Line("debug", "pairing with "+secret)
	r.Message(KindRecv, "ski", `{"s":"`+upper+`"}`)
	closeRecorder(t, r)

	file := readFile(t, current(dir))
	if bytes.Contains(file, []byte(secret)) || bytes.Contains(file, []byte(upper)) {
		t.Errorf("the secret is in the file: %s", file)
	}
	recs := records(t, current(dir))
	if recv := ofKind(recs, KindRecv); len(recv) != 1 || recv[0].Redacted != "secret" {
		t.Fatalf("recv records %+v, want one withheld", recv)
	}
}

// Scrub is for log messages; a redactor's patterns must not reach wire text.
func TestWireTextNotPatternRedacted(t *testing.T) {
	const wire = `{"datagram":{"token":"abc123456"}}`
	dir := t.TempDir()
	r := Open(Options{Dir: dir, Always: true, Scrub: func(s string) string {
		return strings.ReplaceAll(s, "abc123456", "[redacted]")
	}})
	r.Message(KindRecv, "ski", wire)
	r.Message(KindSend, "ski", wire)
	closeRecorder(t, r)

	recs := records(t, current(dir))
	got := append(ofKind(recs, KindRecv), ofKind(recs, KindSend)...)
	if len(got) != 2 {
		t.Fatalf("%d message records, want 2", len(got))
	}
	for _, rec := range got {
		if rec.Text == nil || *rec.Text != wire {
			t.Errorf("%s text altered: %+v", rec.K, rec.Text)
		}
	}
}

func TestState(t *testing.T) {
	dir := t.TempDir()
	clock := &fakeClock{}
	opts := Options{Dir: dir, Now: clock.now}
	lastNote := func() Record {
		t.Helper()
		notes := ofKind(records(t, current(dir)), KindNote)
		return notes[len(notes)-1]
	}

	r := Open(opts)
	if r.Enabled() {
		t.Fatal("on without a state")
	}
	if err := r.Set(true, SourceWeb); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "trace", "state.json")); err != nil {
		t.Fatalf("no state file: %v", err)
	}
	closeRecorder(t, r)
	before := len(records(t, current(dir)))

	r = Open(opts)
	if st := r.State(); !st.On || !st.Until.Equal(t0.Add(24*time.Hour)) || st.Source != SourceWeb {
		t.Fatalf("after the restart: %+v, want on until +24h by web", st)
	}
	flush(t, r)
	added := records(t, current(dir))[before:]
	if len(added) != 2 || added[0].K != KindHeader || added[1].K != KindNote || added[1].Source != SourceWeb {
		t.Fatalf("after the restart written: %+v, want a header and a note", added)
	}

	clock.advance(25 * time.Hour)
	flush(t, r)
	if st := r.State(); st.On || !st.Until.IsZero() {
		t.Fatalf("past until: %+v, want off", st)
	}
	if n := lastNote(); n.Event != EventOff || n.Source != SourceTimer {
		t.Fatalf("last note %s by %s, want trace_off by timer", n.Event, n.Source)
	}
	closeRecorder(t, r)

	opts.Always = true
	r = Open(opts)
	defer closeRecorder(t, r)
	if st := r.State(); !st.On || !st.Until.IsZero() {
		t.Fatalf("with TRACE_ENABLE: %+v, want on without until", st)
	}
}

func TestFileModes(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no Unix file modes")
	}
	dir := t.TempDir()
	r := Open(Options{Dir: dir})
	if err := r.Set(true, SourceWeb); err != nil {
		t.Fatal(err)
	}
	closeRecorder(t, r)
	for path, want := range map[string]os.FileMode{
		filepath.Join(dir, "trace"):               0o700,
		current(dir):                              0o600,
		filepath.Join(dir, "trace", "state.json"): 0o600,
	} {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if got := info.Mode().Perm(); got != want {
			t.Errorf("%s: mode %o, want %o", path, got, want)
		}
	}
}

// The switch takes effect although its state cannot be written, and the
// error says so.
// Bite: return the error of saveState bare.
func TestSet_StateNotWritable(t *testing.T) {
	dir := t.TempDir()
	r := Open(Options{Dir: dir})
	t.Cleanup(func() { _ = r.Close(context.Background()) })
	if err := os.MkdirAll(filepath.Join(r.dir, stateFile, "in the way"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := r.Set(true, SourceWeb); !errors.Is(err, ErrNotSaved) {
		t.Fatalf("error %v, want ErrNotSaved", err)
	}
	if !r.Enabled() {
		t.Fatal("the trace is off")
	}
}
