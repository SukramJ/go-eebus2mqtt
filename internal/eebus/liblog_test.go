// SPDX-License-Identifier: MIT
// Copyright (C) 2026 SukramJ

package eebus_test

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/enbility/ship-go/logging"
	shipmodel "github.com/enbility/ship-go/model"
	"github.com/enbility/ship-go/ship"

	"github.com/SukramJ/go-eebus2mqtt/internal/cs"
	"github.com/SukramJ/go-eebus2mqtt/internal/eebus"
	"github.com/SukramJ/go-eebus2mqtt/internal/eebus/eebustest"
	"github.com/SukramJ/go-eebus2mqtt/internal/trace"
)

// The tests here install the package-global logger of ship-go: none of them
// runs in parallel and each puts the discarding logger back.

// slogRecords collects what the daemon's log gets.
type slogRecords struct {
	mu   sync.Mutex
	recs []slog.Record
}

func (s *slogRecords) Enabled(context.Context, slog.Level) bool { return true }
func (s *slogRecords) Handle(_ context.Context, r slog.Record) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.recs = append(s.recs, r.Clone())
	return nil
}
func (s *slogRecords) WithAttrs([]slog.Attr) slog.Handler { return s }
func (s *slogRecords) WithGroup(string) slog.Handler      { return s }

// lines are the records as "LEVEL message text".
func (s *slogRecords) lines() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]string, 0, len(s.recs))
	for i := range s.recs {
		line := s.recs[i].Level.String() + " " + s.recs[i].Message
		s.recs[i].Attrs(func(a slog.Attr) bool {
			line += " " + a.Value.String()
			return true
		})
		out = append(out, line)
	}
	return out
}

// installTrace installs the bridge's logger with a real recorder, on or off.
// Call it before anything that logs, so that its cleanup runs last.
func installTrace(t *testing.T, on bool, log *slog.Logger) (rec *trace.Recorder, path string) {
	t.Helper()
	dir := t.TempDir()
	rec = trace.Open(trace.Options{Dir: dir})
	if on {
		if err := rec.Set(true, trace.SourceWeb); err != nil {
			t.Fatal(err)
		}
	}
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	eebus.InstallLogging(rec, log)
	t.Cleanup(func() {
		logging.SetLogging(&logging.NoLogging{})
		_ = rec.Close(context.Background())
	})
	return rec, filepath.Join(dir, "trace", "trace.jsonl")
}

// traceRecords flushes and reads the current trace file.
func traceRecords(t *testing.T, rec *trace.Recorder, path string) []trace.Record {
	t.Helper()
	if err := rec.Flush(context.Background()); err != nil && !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	f, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	var out []trace.Record
	sc := bufio.NewScanner(f)
	sc.Buffer(nil, trace.MaxLine+1)
	for sc.Scan() {
		r, err := trace.Parse(sc.Bytes())
		if err != nil {
			t.Fatalf("line %q: %v", sc.Text(), err)
		}
		out = append(out, r)
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// eebusJSON is the message of a recv or send record turned into JSON by the
// library's own step, nil if the record has none.
func eebusJSON(r trace.Record) []byte {
	b, spine, ok := r.Payload()
	if !ok || spine {
		return nil
	}
	return ship.JsonFromEEBUSJson(slices.Clone(b))
}

// spinePayloads are the datagrams of the records of one direction and SKI,
// recovered by the steps of notes/s10-guard-spec.md §5.
func spinePayloads(recs []trace.Record, kind, ski string) [][]byte {
	var out [][]byte
	for i := range recs {
		r := &recs[i]
		if r.K != kind || r.SKI != ski {
			continue
		}
		var d shipmodel.ShipData
		if json.Unmarshal(eebusJSON(*r), &d) == nil && len(d.Data.Payload) > 0 {
			out = append(out, d.Data.Payload)
		}
	}
	return out
}

// With the trace on, what the bridge and a SHIP peer exchange is recorded
// with the peer's SKI; with it off, nothing is.
func TestLibLog_Shape(t *testing.T) {
	for _, on := range []bool{true, false} {
		t.Run(map[bool]string{true: "on", false: "off"}[on], func(t *testing.T) {
			rec, path := installTrace(t, on, nil)
			peer := eebustest.NewShipPeer(t)
			b := startShipBridge(t, bridgeOpts{remoteSKI: peer.SKI()})
			peer.Dial(b.svc.SKI(), b.port)
			eventually(t, shipWithin, "peer connected", func() bool { return peer.Connected(b.svc.SKI()) })

			if !on {
				time.Sleep(200 * time.Millisecond)
				if got := traceRecords(t, rec, path); len(got) != 0 {
					t.Fatalf("trace off: %d records, first %+v", len(got), got[0])
				}
				return
			}
			has := func(recs []trace.Record, kind string) bool {
				for _, r := range recs {
					var obj map[string]any
					if r.K == kind && r.SKI == peer.SKI() && json.Unmarshal(eebusJSON(r), &obj) == nil && obj != nil {
						return true
					}
				}
				return false
			}
			var recs []trace.Record
			deadline := time.Now().Add(5 * time.Second)
			for recs = traceRecords(t, rec, path); !has(recs, trace.KindRecv) || !has(recs, trace.KindSend); recs = traceRecords(t, rec, path) {
				if time.Now().After(deadline) {
					t.Fatalf("no recv and send record with the peer's SKI and a JSON object among %d records", len(recs))
				}
				time.Sleep(50 * time.Millisecond)
			}
		})
	}
}

// Whether the box of the next tests reaches a SPINE connection over SHIP
// without multicast, and how long it takes (logged by startShipSession).
func TestLibLog_ShipBoxLinks(t *testing.T) {
	ctl, box := startShipSession(t, eebustest.Options{})
	if got := ctl.Box(); !got.Connected || got.SKI != box.SKI() {
		t.Fatalf("box = %+v, want connected with SKI %s", got, box.SKI())
	}
}

// writeOverSHIP writes an LPC limit, retrying until the box's binding is
// there, and requires the error number.
func writeOverSHIP(t *testing.T, box *eebustest.ShipBox, watts float64, want uint) {
	t.Helper()
	var res eebustest.Result
	deadline := time.Now().Add(5 * time.Second)
	for {
		res = box.Box.WriteLimit(cs.LPC, limitWrite(cs.LPC, watts, true, nil))
		if uint(res.ErrorNumber) == want && !res.TimedOut {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("write %v W over SHIP: %s, want error %d", watts, res, want)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// Every datagram either side sent is recovered from the trace, byte-exact
// enough to be the same JSON, in order.
func TestTrace_RecvIsLossless(t *testing.T) {
	rec, path := installTrace(t, true, nil)
	ctl, box := startShipSession(t, eebustest.Options{})
	box.Box.Heartbeat(true)
	eventually(t, 5*time.Second, "heartbeat over SHIP", func() bool { return !ctl.Status(cs.LPC).Heartbeat.IsZero() })
	writeOverSHIP(t, box, 6000, 0)
	// the refusal carries a description with spaces
	writeOverSHIP(t, box, -1000, 7)

	var sent, received, recv, send [][]byte
	quiet := func() bool {
		sent, received = box.Sent(), box.Received()
		recs := traceRecords(t, rec, path)
		recv = spinePayloads(recs, trace.KindRecv, box.SKI())
		send = spinePayloads(recs, trace.KindSend, box.SKI())
		return len(box.Sent()) == len(sent) && len(box.Received()) == len(received) &&
			len(recv) == len(sent) && len(send) == len(received)
	}
	deadline := time.Now().Add(10 * time.Second)
	for !quiet() {
		if time.Now().After(deadline) {
			t.Fatalf("counts do not match: box sent %d, trace recv %d; box received %d, trace send %d",
				len(sent), len(recv), len(received), len(send))
		}
		time.Sleep(50 * time.Millisecond)
	}
	if len(sent) == 0 || len(received) == 0 {
		t.Fatalf("nothing exchanged: sent %d, received %d", len(sent), len(received))
	}

	same := func(what string, want, got [][]byte) {
		for i := range want {
			var w, g any
			if err := json.Unmarshal(want[i], &w); err != nil {
				t.Fatalf("%s %d: %v", what, i, err)
			}
			if err := json.Unmarshal(got[i], &g); err != nil || !reflect.DeepEqual(w, g) {
				t.Fatalf("%s %d differs (%v)\nbox   %s\ntrace %s", what, i, err, want[i], got[i])
			}
		}
	}
	same("received by the bridge", sent, recv)
	same("sent by the bridge", received, send)
	t.Logf("%d datagrams received and %d sent by the bridge recovered", len(recv), len(send))
}

// Not a guard: the size of the trace of an idle session, for the docs.
func TestTrace_BytesPerMinute(t *testing.T) {
	if os.Getenv("EEBUS_TEST_MEASURE") != "1" {
		t.Skip("a measurement; set EEBUS_TEST_MEASURE=1")
	}
	rec, path := installTrace(t, true, nil)
	ctl, box := startShipSession(t, eebustest.Options{})
	box.Box.Heartbeat(true)
	eventually(t, 5*time.Second, "heartbeat over SHIP", func() bool { return !ctl.Status(cs.LPC).Heartbeat.IsZero() })
	time.Sleep(3 * time.Second) // let discovery and subscriptions end

	size := func() int64 {
		if err := rec.Flush(context.Background()); err != nil {
			t.Fatal(err)
		}
		fi, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		return fi.Size()
	}
	const span = 20 * time.Second
	before := size()
	time.Sleep(span)
	n := size() - before
	t.Logf("trace of an idle fake-box session: %d bytes in %s = %d bytes per minute (both ends of the session log into one file)",
		n, span, n*int64(time.Minute/span))
}

// Switching the trace while the libraries log is race-free and leaves a
// well-formed file.
func TestLibLog_ToggleRace(t *testing.T) {
	rec, path := installTrace(t, true, nil)
	var loggers, togglers sync.WaitGroup
	done := make(chan struct{})
	for range 4 {
		togglers.Go(func() {
			for on := false; ; on = !on {
				select {
				case <-done:
					return
				default:
				}
				if err := rec.Set(on, trace.SourceWeb); err != nil {
					t.Error(err)
					return
				}
			}
		})
		loggers.Go(func() {
			for i := range 10000 {
				logging.Log().Debug("line", i)
			}
		})
	}
	loggers.Wait()
	close(done)
	togglers.Wait()
	// the togglers may have left it off all the time the others logged
	if err := rec.Set(true, trace.SourceWeb); err != nil {
		t.Fatal(err)
	}
	// a full queue drops; make room before the line that must arrive
	if err := rec.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	logging.Log().Debug("last line")

	recs := traceRecords(t, rec, path) // fails on a line that does not parse
	last := ""
	for i := range recs {
		if recs[i].K == trace.KindLog {
			last = recs[i].Msg
		}
		if i > 0 && recs[i].N <= recs[i-1].N {
			t.Fatalf("record %d: n = %d after %d", i, recs[i].N, recs[i-1].N)
		}
	}
	if last != "last line" {
		t.Fatalf("last log record %q, want the last line", last)
	}
}

// With the trace off, a library error still reaches the daemon's log, the
// same text once a minute; info lines at debug; nothing else does.
func TestLibLog_ErrorsReachSlog(t *testing.T) {
	out := &slogRecords{}
	installTrace(t, false, slog.New(out))
	clock := eebustest.NewClock(t0)
	eebus.SetLibClock(clock.Now)

	expect := func(what string, want ...string) {
		t.Helper()
		if got := out.lines(); !slices.Equal(got, want) {
			t.Fatalf("%s: daemon log %q, want %q", what, got, want)
		}
	}
	logging.Log().Trace("Recv:", "ski", "text")
	logging.Log().Tracef("t %d", 1)
	logging.Log().Debug("d")
	logging.Log().Debugf("d %d", 1)
	expect("trace and debug")

	logging.Log().Error("boom", 1)
	logging.Log().Error("boom", 1)
	logging.Log().Errorf("boom %d", 1) // the same text
	want := make([]string, 0, 5)
	want = append(want, "WARN eebus.lib boom 1")
	expect("one text three times", want...)

	logging.Log().Errorf("other %s", "fault")
	want = append(want, "WARN eebus.lib other fault")
	expect("another text", want...)

	clock.Advance(time.Minute - time.Second)
	logging.Log().Error("boom", 1)
	expect("within the minute", want...)
	clock.Advance(time.Second)
	logging.Log().Error("boom", 1)
	want = append(want, "WARN eebus.lib boom 1")
	expect("after a minute", want...)

	logging.Log().Info("hello", 2)
	logging.Log().Infof("hello %d", 3)
	want = append(want, "DEBUG eebus.lib hello 2", "DEBUG eebus.lib hello 3")
	expect("info", want...)
}
