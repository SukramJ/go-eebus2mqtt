// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package coordinator

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/enbility/ship-go/mdns"
	"sukramj.dev/go-hamqtt/publisher"
	hagomqtt "sukramj.dev/go-hamqtt/publisher/gomqtt"

	"github.com/SukramJ/go-eebus2mqtt/internal/cs"
	"github.com/SukramJ/go-eebus2mqtt/internal/eebus"
	"github.com/SukramJ/go-eebus2mqtt/internal/eebus/eebustest"
	"github.com/SukramJ/go-eebus2mqtt/internal/failsafe"
	"github.com/SukramJ/go-eebus2mqtt/internal/trace"
)

// replayRig is the bridge of a replay: the real service, controller and
// coordinator on the stub broker, with a manual clock. Neither Run is
// started: the replay steps the timer rules and the test publishes.
type replayRig struct {
	t      *testing.T
	clock  *eebustest.Clock
	svc    *eebus.Service
	ctrl   *eebus.Controller
	c      *Coordinator
	broker *stubMQTT
	cur    map[string]string // the last publish per topic
	done   map[string]string // cur at the last section
}

func newReplayRig(t *testing.T, start time.Time) *replayRig {
	t.Helper()
	cfg := loadConfig(t, "")
	cert, err := eebus.NewCertificate("go-eebus2mqtt", "EEBUS2MQTT_TEST")
	if err != nil {
		t.Fatal(err)
	}
	svc, err := eebus.New(eebus.Options{
		Identity:    eebus.Identity{Vendor: "SukramJ", Brand: "go-eebus2mqtt", Model: "Bridge", Serial: "0001"},
		Certificate: cert,
		Mdns:        mdns.MdnsProviderSelectionTestSetup,
	}, eebustest.NopReader{})
	if err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.DiscardHandler)
	clk := eebustest.NewClock(start)
	ctrl, err := eebus.NewController(eebus.ControllerOptions{
		Service: svc,
		Store:   failsafe.NewStore(t.TempDir()),
		Preset: failsafe.Values{
			ConsumptionLimit: cfg.FailsafeConsumptionActivePowerLimit,
			ProductionLimit:  cfg.FailsafeProductionActivePowerLimit,
			DurationMinimum:  cfg.FailsafeDurationMinimum,
		},
		ConsumptionNominalMax: cfg.ContractualConsumptionNominalMax,
		ProductionNominalMax:  cfg.ProductionNominalMax,
		Now:                   clk.Now,
		Log:                   log,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(ctrl.Close)
	broker := newStubMQTT()
	haCfg := HARuntimeConfig(cfg, log)
	newRT := func() *publisher.Runtime { return publisher.New(hagomqtt.Split(broker, broker), haCfg) }
	stCfg := StateConfig(cfg, log)
	stCfg.Clock = clk.Now
	return &replayRig{
		t: t, clock: clk, svc: svc, ctrl: ctrl, broker: broker,
		c: New(Deps{
			Cfg: cfg, Source: ctrl, MQTT: broker, Logger: log, Now: clk.Now,
			NewHARuntime: newRT, StatePlane: publisher.StateFor(newRT(), stCfg),
		}),
		cur: map[string]string{}, done: map[string]string{},
	}
}

// publishTime is when a status was published; it follows the clock, not the
// value (lc is when the value last changed, and stays).
var publishTime = regexp.MustCompile(`"ts":\d+,`)

// limitUntil is a stated end of a limit. The library keeps it on the wall
// clock and hands out the whole seconds left, so the replay may see one or
// two less than were written; it is compared to ten seconds.
var limitUntil = regexp.MustCompile(`(/limit_until .*"val":")([^"]+)"`)

func roundLimitUntil(line string) string {
	m := limitUntil.FindStringSubmatch(line)
	if m == nil {
		return line
	}
	at, err := time.Parse(time.RFC3339, m[2])
	if err != nil {
		return line
	}
	return strings.Replace(line, m[0], m[1]+timestamp(at.Round(10*time.Second))+`"`, 1)
}

// changes publishes everything and returns, sorted, what differs from the
// last section, with the bridge's own SKI as <own>.
func (r *replayRig) changes() string {
	r.c.publishAll(context.Background())
	for _, l := range r.broker.take() {
		l = publishTime.ReplaceAllString(strings.ReplaceAll(l, r.svc.SKI(), "<own>"), "")
		l = roundLimitUntil(l)
		topic, _, _ := strings.Cut(l, " ")
		r.cur[topic] = l
	}
	var out []string
	for topic, l := range r.cur {
		if r.done[topic] != l {
			out = append(out, l+"\n")
		}
	}
	slices.Sort(out)
	return strings.Join(out, "")
}

// section takes the current state as the last section's.
func (r *replayRig) section() {
	for topic, l := range r.cur {
		r.done[topic] = l
	}
}

// replay runs records through the rig.
func (r *replayRig) replay(records []trace.Record, afterDeadline func(time.Time) error, afterRecord func(int) error) error {
	return eebustest.Replay(eebustest.ReplayOptions{
		Local: r.svc.LocalDevice(), Clock: r.clock, Records: records,
		NextDeadline: r.ctrl.Machine().NextDeadline, Step: r.ctrl.Step,
		AfterDeadline: afterDeadline, AfterRecord: afterRecord,
	})
}

func lineName(n int) string            { return fmt.Sprintf("line %d", n) }
func deadlineName(at time.Time) string { return "deadline " + at.UTC().Format(time.RFC3339) }

type goldenSection struct{ name, body string }

func splitSections(s string) []goldenSection {
	var out []goldenSection
	for part := range strings.SplitSeq(strings.ReplaceAll(s, "\r\n", "\n"), "== ") {
		if name, body, ok := strings.Cut(part, "\n"); ok {
			out = append(out, goldenSection{name, body})
		}
	}
	return out
}

// verify replays records and holds every section of the golden against the
// publishes, waiting for each: the library calls the controller on
// goroutines of its own.
func (r *replayRig) verify(records []trace.Record, golden string) {
	r.t.Helper()
	sections := splitSections(golden)
	if len(sections) == 0 {
		r.t.Fatal("the golden has no section")
	}
	check := func(name string) error {
		if len(sections) == 0 || sections[0].name != name {
			return nil // nothing changed here in the recording
		}
		want := sections[0].body
		sections = sections[1:]
		var got string
		for deadline := time.Now().Add(eebustest.ReplayWait); time.Now().Before(deadline); time.Sleep(2 * time.Millisecond) {
			if got = r.changes(); got == want {
				r.section()
				return nil
			}
		}
		return fmt.Errorf("== %s: publishes differ\n--- got\n%s--- want\n%s", name, got, want)
	}
	if err := r.replay(records,
		func(at time.Time) error { return check(deadlineName(at)) },
		func(n int) error { return check(lineName(n)) },
	); err != nil {
		r.t.Fatal(err)
	}
	if len(sections) != 0 {
		r.t.Fatalf("the replay never reached == %s", sections[0].name)
	}
}

// record replays records with a quiet period after each and returns the
// golden.
func (r *replayRig) record(records []trace.Record) string {
	r.t.Helper()
	var out strings.Builder
	note := func(name string) error {
		last, quiet := r.changes(), time.Now()
		for time.Since(quiet) < 250*time.Millisecond {
			time.Sleep(10 * time.Millisecond)
			if got := r.changes(); got != last {
				last, quiet = got, time.Now()
			}
		}
		if last != "" {
			out.WriteString("== " + name + "\n" + last)
			r.section()
		}
		return nil
	}
	if err := r.replay(records,
		func(at time.Time) error { return note(deadlineName(at)) },
		func(n int) error { return note(lineName(n)) },
	); err != nil {
		r.t.Fatal(err)
	}
	return out.String()
}

// session is a live fake-box session on a rig, recorded in the pipe.
type session struct {
	*replayRig
	box *eebustest.Box
	rec *eebustest.Recorder
}

func newSession(t *testing.T) *session {
	t.Helper()
	r := newReplayRig(t, t0)
	box := eebustest.New(t, eebustest.Options{NoHeartbeat: true})
	s := &session{replayRig: r, box: box, rec: eebustest.NewRecorder(r.clock.Now, box.SKI())}
	link := eebustest.LinkPipe(r.svc.LocalDevice(), r.svc.SKI(), box.Device(), box.SKI(), eebustest.Record(s.rec))
	t.Cleanup(link.Unlink)
	eventually(t, "box ready and bound", func() bool {
		remote := r.svc.LocalDevice().RemoteDeviceForSki(box.SKI())
		return box.Ready() && remote != nil &&
			len(r.svc.LocalDevice().BindingManager().BindingsForRemoteDevice(remote)) == 2
	})
	return s
}

// at moves the clock to t0 + d, stepping the timer rules on the way.
func (s *session) at(d time.Duration) {
	for {
		next, ok := s.ctrl.Machine().NextDeadline(s.clock.Now())
		if !ok || next.After(t0.Add(d)) {
			break
		}
		s.clock.Set(next)
		s.ctrl.Step(next)
	}
	s.clock.Set(t0.Add(d))
}

// heartbeat sends one heartbeat; starting the box's heartbeat sends it.
func (s *session) heartbeat() {
	s.t.Helper()
	eventually(s.t, "heartbeat seen", func() bool {
		if s.ctrl.Status(cs.LPC).Heartbeat.Equal(s.clock.Now()) {
			return true
		}
		s.box.Heartbeat(true)
		time.Sleep(50 * time.Millisecond)
		return false
	})
	s.box.Heartbeat(false)
}

func (s *session) limit(k cs.Kind, wire float64, active bool, d *time.Duration, want cs.State) {
	s.t.Helper()
	w := eebustest.Write{Value: &wire, Active: &active, Duration: d}
	if d == nil {
		// a duration left stored counts down on the wall clock, which a
		// replay does not reproduce
		w.DeleteDuration = eebustest.DeleteEndTime
	}
	if res := s.box.WriteLimit(k, w); res.TimedOut || res.ErrorNumber != 0 {
		s.t.Fatalf("%s limit %v: %s", k, wire, res)
	}
	eventually(s.t, k.String()+" "+string(want), func() bool { return s.ctrl.Status(k).State == want })
}

// fakeBoxSession is the recorded session of testdata/replay/fakebox: every
// number is ours.
func fakeBoxSession(t *testing.T) []trace.Record {
	t.Helper()
	s := newSession(t)
	s.at(10 * time.Second)
	s.heartbeat()
	s.at(20 * time.Second)
	hour := time.Hour
	s.limit(cs.LPC, 6000, true, &hour, cs.Limited)
	s.at(30 * time.Second)
	if res := s.box.WriteFailsafeLimit(cs.LPC, 3000); res.ErrorNumber != 0 {
		t.Fatalf("failsafe limit: %s", res)
	}
	s.at(40 * time.Second)
	if res := s.box.WriteFailsafeDuration(3 * time.Hour); res.ErrorNumber != 0 {
		t.Fatalf("failsafe duration: %s", res)
	}
	s.at(50 * time.Second)
	s.limit(cs.LPP, -5000, true, nil, cs.Limited)
	s.at(60 * time.Second)
	s.heartbeat()
	s.at(70 * time.Second)
	s.limit(cs.LPC, 6000, false, nil, cs.UnlimitedControlled)
	s.at(60*time.Second + 130*time.Second) // failsafe at +120 s
	s.heartbeat()
	s.at(200 * time.Second)
	s.limit(cs.LPC, 4500, true, nil, cs.Limited)
	return s.rec.Records()
}

func replayFiles(name string) (tracePath, goldenPath string) {
	base := filepath.Join("testdata", "replay", name)
	return base + ".trace.jsonl", base + ".golden"
}

func readTrace(t *testing.T, path string) []trace.Record {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	records, err := trace.ReadAll(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	return records
}

// The recorded fake-box session gives the recorded publishes, section by
// section. -update records it again. A regression net for what a peer
// sends, no conformance evidence; what comes and goes between two sections
// is not caught.
// Bite: drop the Heartbeat call in events.go.
func TestReplay_FakeBoxSession(t *testing.T) {
	t.Parallel()
	eebustest.SkipLibraryRace(t)
	tracePath, goldenPath := replayFiles("fakebox")
	if *update {
		var b bytes.Buffer
		for _, rec := range fakeBoxSession(t) {
			line, err := trace.Encode(rec)
			if err != nil {
				t.Fatal(err)
			}
			b.Write(line)
		}
		if err := os.MkdirAll(filepath.Dir(tracePath), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(tracePath, b.Bytes(), 0o600); err != nil {
			t.Fatal(err)
		}
		golden := newReplayRig(t, t0).record(readTrace(t, tracePath))
		if err := os.WriteFile(goldenPath, []byte(golden), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	golden, err := os.ReadFile(goldenPath)
	if err != nil {
		t.Fatal(err)
	}
	newReplayRig(t, t0).verify(readTrace(t, tracePath), string(golden))
}

// A timer rule that fires between two records is stepped at its own time.
// Bite: step only at record times in Replay.
func TestReplay_DeadlineBetweenRecords(t *testing.T) {
	t.Parallel()
	eebustest.SkipLibraryRace(t)
	s := newSession(t)
	s.at(10 * time.Second)
	s.heartbeat()
	s.limit(cs.LPC, 6000, false, nil, cs.UnlimitedControlled)
	s.at(140 * time.Second)
	s.heartbeat()

	r := newReplayRig(t, t0)
	var at []time.Time
	if err := r.replay(s.rec.Records(), func(d time.Time) error {
		if st := r.ctrl.Status(cs.LPC); st.State == cs.Failsafe {
			at = append(at, d)
		}
		return nil
	}, nil); err != nil {
		t.Fatal(err)
	}
	if want := t0.Add(130 * time.Second); len(at) == 0 || !at[0].Equal(want) {
		t.Fatalf("failsafe stepped at %v, want first at %s", at, want)
	}
}

// Every trace with a golden in EEBUS_REPLAY_DIR; a real box's trace stays
// there and is never committed (notes/s11-guard-spec.md §11, G6).
func TestReplay_LocalTraces(t *testing.T) {
	t.Parallel()
	dir := os.Getenv("EEBUS_REPLAY_DIR")
	if dir == "" {
		t.Skip("EEBUS_REPLAY_DIR is not set")
	}
	eebustest.SkipLibraryRace(t)
	traces, err := filepath.Glob(filepath.Join(dir, "*.trace.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range traces {
		golden := strings.TrimSuffix(path, ".trace.jsonl") + ".golden"
		t.Run(filepath.Base(path), func(t *testing.T) {
			t.Parallel()
			records := readTrace(t, path)
			r := newReplayRig(t, records[0].T)
			if *update {
				if err := os.WriteFile(golden, []byte(r.record(records)), 0o600); err != nil {
					t.Fatal(err)
				}
				r = newReplayRig(t, records[0].T)
			}
			b, err := os.ReadFile(golden)
			if err != nil {
				t.Skipf("no golden: %v", err)
			}
			r.verify(records, string(b))
		})
	}
}
