// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package coordinator

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"sukramj.dev/go-hamqtt/publisher"

	"github.com/SukramJ/go-eebus2mqtt/internal/trace"

	"github.com/SukramJ/go-eebus2mqtt/internal/cs"
	"github.com/SukramJ/go-eebus2mqtt/internal/eebus"
	"github.com/SukramJ/go-eebus2mqtt/internal/evcc"
	"github.com/SukramJ/go-eebus2mqtt/internal/hass"
)

var update = flag.Bool("update", false, "rewrite testdata/topics.golden")

// goldenMu orders the tests that share testdata/topics.golden.
var goldenMu sync.Mutex

// goldenPart is one of the three parts of testdata/topics.golden, each owned
// by one test: TestTopicGolden the five states, TestGridGolden the sections
// from gridMarker on and TestGCPGolden the sections from gcpMarker on.
type goldenPart int

const (
	goldenStates goldenPart = iota
	goldenGrid
	goldenGCP
)

const (
	gridMarker = "== grid\n"
	gcpMarker  = "== gcp off\n"
)

// splitGolden cuts the file at the two markers; a missing marker leaves the
// later parts empty.
func splitGolden(file string) [3]string {
	var parts [3]string
	rest := file
	for i, marker := range []string{gridMarker, gcpMarker} {
		if at := strings.Index(rest, marker); at >= 0 {
			parts[i], rest = rest[:at], rest[at:]
			continue
		}
		parts[i], rest = rest, ""
	}
	parts[2] = rest
	return parts
}

// checkGolden compares got with one part of testdata/topics.golden and with
// -update rewrites that part only.
func checkGolden(t *testing.T, part goldenPart, got string) {
	t.Helper()
	goldenMu.Lock()
	defer goldenMu.Unlock()
	path := filepath.Join("testdata", "topics.golden")
	raw, err := os.ReadFile(path)
	if err != nil && !*update {
		t.Fatal(err)
	}
	// A Windows checkout may carry CRLF line endings (as in
	// internal/evcc/docs_test.go).
	parts := splitGolden(string(bytes.ReplaceAll(raw, []byte("\r\n"), []byte("\n"))))
	if *update {
		parts[part] = got
		if err := os.WriteFile(path, []byte(parts[0]+parts[1]+parts[2]), 0o600); err != nil {
			t.Fatal(err)
		}
		return
	}
	if got != parts[part] {
		t.Errorf("publishes differ from %s (run with -update to inspect):\n--- got\n%s", path, got)
	}
}

// TestTopicGolden steps a fake Source through the five states of the machine
// and compares every publish — topic, QoS, retain, payload — with
// testdata/topics.golden.
func TestTopicGolden(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "")
	ctx := context.Background()
	var out strings.Builder
	step := func(name string) {
		f.c.publishAll(ctx)
		out.WriteString("== " + name + "\n")
		for _, l := range f.broker.take() {
			out.WriteString(l + "\n")
		}
	}

	f.c.PublishOnline(ctx)
	step(string(cs.Init))

	hb := t0.Add(10 * time.Second)
	f.clock.set(hb.Add(time.Second))
	box := eebus.BoxState{
		Connected: true, SKI: boxSKI, UseCases: []string{"limitationOfPowerConsumption"},
		Brand: "Brand", Model: "Box", Serial: "S1", ShipID: "ship-box",
	}
	lpc := cs.Status{
		State: cs.Limited, Since: hb,
		Effective: cs.Effective{Active: true, Value: 6000},
		Stored:    cs.Limit{Value: 6000, Active: true, Duration: time.Hour, HasDuration: true},
		StoredAt:  hb, Until: hb.Add(time.Hour), Applied: true,
		Failsafe: ptr(4200), Duration: 2 * time.Hour, Heartbeat: hb,
		LastVerdict: &cs.Verdict{Accept: true},
	}
	lpp := cs.Status{
		State: cs.UnlimitedControlled, Since: hb,
		Failsafe: ptr(3000), Duration: 2 * time.Hour, Heartbeat: hb,
		LastVerdict: &cs.Verdict{Accept: false, Reason: cs.ReasonInvalidLimit},
	}
	f.src.set(lpc, lpp, box)
	step(string(cs.Limited))

	lpc.State, lpc.Effective = cs.UnlimitedControlled, cs.Effective{}
	lpc.Stored = cs.Limit{Value: 6000}
	lpc.Until, lpc.Applied = time.Time{}, false
	f.src.set(lpc, lpp, box)
	step(string(cs.UnlimitedControlled))

	f.clock.set(hb.Add(cs.HeartbeatTimeout))
	box.Connected = false
	lpc.State, lpc.Effective = cs.Failsafe, cs.Effective{Active: true, Value: 4200}
	lpp.State, lpp.Effective = cs.Failsafe, cs.Effective{Active: true, Value: 3000}
	f.src.set(lpc, lpp, box)
	step(string(cs.Failsafe))

	lpc.State, lpc.Effective = cs.UnlimitedAutonomous, cs.Effective{}
	lpp.State, lpp.Effective = cs.UnlimitedAutonomous, cs.Effective{}
	f.src.set(lpc, lpp, box)
	step(string(cs.UnlimitedAutonomous))

	checkGolden(t, goldenStates, out.String())
}

// TestEvccTopicsExistBeforePairing: with no box linked, the three
// evcc/hems topics are retained with the init row of docs/evcc.md — evcc's
// custom HEMS fails its construction on a missing value (notes/lpc-lpp-facts.md §7).
func TestEvccTopicsExistBeforePairing(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "")
	f.run(t)
	want := map[string]any{
		evcc.KeyMaxConsumptionPower: 4200.0, // failsafe consumption limit
		evcc.KeyCurtailedPercent:    30.0,   // int(3000 / 10000 · 100)
		evcc.KeyLimit:               true,
	}
	for _, k := range evcc.HEMSKeys() {
		topic := f.topic(hass.GroupEVCCHEMS, k)
		eventually(t, topic, func() bool {
			v, ok := f.broker.val(topic)
			return ok && v == want[k]
		})
	}
	if f.src.Box().Connected {
		t.Fatal("fixture links no box")
	}
}

// The graceful stop writes the failsafe row before `connected` 0.
func TestPublishOfflineWritesTheFailsafeRow(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "")
	ctx := context.Background()
	unl := func(k cs.Kind) cs.Status {
		s := initStatus(k)
		s.State, s.Effective = cs.UnlimitedControlled, cs.Effective{}
		return s
	}
	f.src.set(unl(cs.LPC), unl(cs.LPP), eebus.BoxState{Connected: true, SKI: boxSKI})
	f.c.publishAll(ctx)
	if v, _ := f.broker.val(f.topic(hass.GroupEVCCHEMS, evcc.KeyMaxConsumptionPower)); v != 0.0 {
		t.Fatalf("unlimited maxconsumptionpower = %v, want 0", v)
	}
	f.broker.take()
	if err := f.c.PublishOffline(ctx); err == nil {
		t.Error("without a connection the row counts as sent")
	}
	f.c.publishAll(ctx) // must not overwrite the row any more
	log := f.broker.take()
	topics := make([]string, 0, len(log))
	for _, l := range log {
		topics = append(topics, l[:strings.IndexByte(l, ' ')])
	}
	want := []string{
		f.topic(hass.GroupEVCCHEMS, evcc.KeyMaxConsumptionPower),
		f.topic(hass.GroupEVCCHEMS, evcc.KeyCurtailedPercent),
		f.topic(hass.GroupEVCCHEMS, evcc.KeyLimit),
		hass.ConnectedTopic(f.cfg.MQTTTopic),
	}
	if !slices.Equal(topics, want) {
		t.Fatalf("stop published %v, want %v", log, want)
	}
	if v, _ := f.broker.val(want[0]); v != 4200.0 {
		t.Errorf("maxconsumptionpower after stop = %v, want 4200", v)
	}
	if v, _ := f.broker.val(want[3]); v != "0" {
		t.Errorf("connected after stop = %v, want 0", v)
	}
}

// The guards hold the failsafe row in force, and a failsafe value the box
// rewrote becomes the new Will.
func TestGuardsHoldTheFailsafeRow(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "")
	ctx := context.Background()
	f.c.publishAll(ctx)
	mcp := f.topic(hass.GroupEVCCHEMS, evcc.KeyMaxConsumptionPower)
	if got := f.guards.last(); got[mcp] != 4200.0 || len(got) != 3 {
		t.Fatalf("held %v", got)
	}
	lpc := initStatus(cs.LPC)
	lpc.Failsafe = ptr(3500)
	f.src.set(lpc, initStatus(cs.LPP), eebus.BoxState{})
	f.c.publishAll(ctx)
	if got := f.guards.last(); got[mcp] != 3500.0 {
		t.Fatalf("after the box rewrote it, held %v", got)
	}
}

func TestCommands(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "")
	f.run(t)
	set := func(key, payload string) {
		f.broker.deliver(hass.CommandTopic(f.cfg.MQTTTopic, ownSKI, hass.GroupCS, key), payload)
	}
	wait := func(want ...string) {
		t.Helper()
		var got []string
		eventually(t, strings.Join(want, ","), func() bool {
			got = append(got, f.src.takeCalls()...)
			return slices.Equal(got, want)
		})
	}
	// Commands are routed only once Run subscribed.
	eventually(t, "subscription", func() bool {
		_, ok := f.broker.val(f.topic(hass.GroupCS, hass.KeyTrace))
		return ok
	})

	set(hass.CmdTestLimit, "5000")
	wait("set lpc 5000 15m0s")
	eventually(t, "test_limit_active", func() bool {
		v, _ := f.broker.val(f.topic(hass.GroupCS, hass.KeyTestLimitActive))
		return v == true
	})
	set(hass.CmdTestLimit, `{"val": 0}`)
	wait("clear lpc")
	eventually(t, "test_limit_active false", func() bool {
		v, _ := f.broker.val(f.topic(hass.GroupCS, hass.KeyTestLimitActive))
		return v == false
	})
	set(hass.CmdTestLimitLPP, "2500")
	wait("set lpp 2500 15m0s")
	eventually(t, "test_limit_active by LPP", func() bool {
		v, _ := f.broker.val(f.topic(hass.GroupCS, hass.KeyTestLimitActive))
		return v == true
	})
	set(hass.CmdTestLimitLPP, "0")
	wait("clear lpp")
	set(hass.CmdTestLimitLPP, "-1")
	set(hass.CmdTestLimit, "-1")
	set(hass.CmdTestLimit, "abc")
	set(hass.CmdTrace, "on")
	eventually(t, "trace", func() bool {
		v, _ := f.broker.val(f.topic(hass.GroupCS, hass.KeyTrace))
		return v == true
	})
	if calls := f.src.takeCalls(); len(calls) != 0 {
		t.Errorf("refused test limits reached the source: %v", calls)
	}
	// cs/trace switches the trace behind it, and the topic states the switch.
	for _, on := range []bool{false, true, false} {
		set(hass.CmdTrace, strconv.FormatBool(on))
		eventually(t, "trace "+strconv.FormatBool(on), func() bool {
			v, _ := f.broker.val(f.topic(hass.GroupCS, hass.KeyTrace))
			return v == on && f.trace.Enabled() == on
		})
	}
	f.trace.mu.Lock()
	sources := slices.Clone(f.trace.sources)
	f.trace.mu.Unlock()
	if want := []string{"mqtt", "mqtt", "mqtt", "mqtt"}; !slices.Equal(sources, want) {
		t.Errorf("trace switched by %v, want %v", sources, want)
	}
	// Another SKI is not ours.
	f.broker.deliver(hass.CommandTopic(f.cfg.MQTTTopic, boxSKI, hass.GroupCS, hass.CmdTestLimit), "100")
	time.Sleep(50 * time.Millisecond)
	if calls := f.src.takeCalls(); len(calls) != 0 {
		t.Errorf("a command for another SKI reached the source: %v", calls)
	}
}

// A trace switch that took effect but could not be saved is no refusal.
// Bite: return the error as it comes.
func TestSetTrace_NotSaved(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "")
	v, err := publisher.ParseSet([]byte("true"))
	if err != nil {
		t.Fatal(err)
	}
	f.trace.err = fmt.Errorf("%w: disk full", trace.ErrNotSaved)
	if err := f.c.setTrace(v); err != nil {
		t.Errorf("not saved: %v, want no error", err)
	}
	f.trace.err = errors.New("closed")
	if err := f.c.setTrace(v); err == nil {
		t.Error("another error is swallowed")
	}
}
