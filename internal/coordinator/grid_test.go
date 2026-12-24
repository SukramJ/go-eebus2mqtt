// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package coordinator

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/SukramJ/go-eebus2mqtt/internal/cs"
	"github.com/SukramJ/go-eebus2mqtt/internal/eebus"
	"github.com/SukramJ/go-eebus2mqtt/internal/evcc"
	"github.com/SukramJ/go-eebus2mqtt/internal/hass"
)

// The grid publisher of notes/s9-guard-spec.md §6 on a fake Source: a valid
// value is published raw under the box and derived under evcc/grid; an
// invalid value or a disconnect clears the raw topic (D1) and turns a
// published evcc key into the literal ErrNotAvailable (D2); a key never
// valid has no topic. Every value is one we chose.

// valid is a snapshot entry that carries v.
func valid(v float64) eebus.GridValue { return eebus.GridValue{Offered: true, Valid: true, Value: v} }

// invalid is an offered entry whose value is not valid.
var invalid = eebus.GridValue{Offered: true}

// fullGrid offers every raw key with a valid value.
func fullGrid() eebus.Grid {
	return eebus.Grid{
		"power": valid(4200), "power_limitation_factor": valid(70), "frequency": valid(50.02),
		"energy_consumed": valid(12500), "energy_feed_in": valid(-3250),
		"current_l1": valid(6.1), "current_l2": valid(6.2), "current_l3": valid(6.3),
		"voltage_l1": valid(231), "voltage_l2": valid(232), "voltage_l3": valid(233),
		"voltage_l1_l2": valid(401), "voltage_l2_l3": valid(402), "voltage_l3_l1": valid(403),
	}
}

func (f *fakeSource) setGrid(g eebus.Grid) {
	f.mu.Lock()
	f.grid = g
	fn := f.onChange
	f.mu.Unlock()
	if fn != nil {
		fn()
	}
}

// linkedBox is the box of the grid tests: connected, announced SKI.
func linkedBox(ski string) eebus.BoxState {
	return eebus.BoxState{Connected: true, SKI: ski, Brand: "Brand", Model: "Box", Serial: "S1", ShipID: "ship-box"}
}

func (f *fixture) rawGrid(ski, key string) string {
	return hass.StateTopic(f.cfg.MQTTTopic, ski, hass.GroupGrid, key)
}

func (f *fixture) evccGrid(key string) string { return f.topic(hass.GroupEVCCGrid, key) }

// TestGridGolden steps the grid through "grid" (every key valid), "grid
// invalid" (two keys turn invalid) and "grid disconnected" (the box and
// with it the snapshot are gone) and compares every publish with the grid
// sections of testdata/topics.golden (plan §6; D1, D2).
func TestGridGolden(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "")
	ctx := context.Background()
	box := linkedBox(boxSKI)
	f.src.set(initStatus(cs.LPC), initStatus(cs.LPP), box)
	f.c.PublishOnline(ctx)
	f.c.publishAll(ctx)
	f.broker.take()

	var out strings.Builder
	step := func(name string) {
		f.c.publishAll(ctx)
		out.WriteString("== " + name + "\n")
		for _, l := range f.broker.take() {
			out.WriteString(l + "\n")
		}
	}

	f.src.setGrid(fullGrid())
	step("grid")

	g := fullGrid()
	g["power"], g["current_l2"] = invalid, invalid
	f.src.setGrid(g)
	step("grid invalid")

	box.Connected = false
	f.src.set(initStatus(cs.LPC), initStatus(cs.LPP), box)
	f.src.setGrid(eebus.Grid{})
	step("grid disconnected")

	checkGolden(t, goldenGrid, out.String())
}

// publishedTopics returns the topics published since the last call.
func publishedTopics(f *fixture) []string {
	log := f.broker.take()
	out := make([]string, 0, len(log))
	for _, l := range log {
		out = append(out, l[:strings.IndexByte(l, ' ')])
	}
	return out
}

// TestGridTopicsOnlyOnceReceived: a snapshot that holds the power as its
// only valid value, and a frequency that is offered but never received,
// publishes exactly grid/power and evcc/grid/power.
func TestGridTopicsOnlyOnceReceived(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "")
	ctx := context.Background()
	f.src.set(initStatus(cs.LPC), initStatus(cs.LPP), linkedBox(boxSKI))
	f.src.setGrid(eebus.Grid{"power": valid(4200), "frequency": invalid})
	f.c.publishAll(ctx)

	var got []string
	for _, topic := range publishedTopics(f) {
		if strings.Contains(topic, "/grid/") {
			got = append(got, topic)
		}
	}
	slices.Sort(got)
	want := []string{f.evccGrid("power"), f.rawGrid(boxSKI, "power")}
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("grid topics published %v, want %v", got, want)
	}
}

// TestGridEvictedWithTheBox: when the box is replaced, the old box's raw
// grid topics and the evcc/grid topics are cleared.
func TestGridEvictedWithTheBox(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "")
	ctx := context.Background()
	f.src.set(initStatus(cs.LPC), initStatus(cs.LPP), linkedBox(boxSKI))
	f.src.setGrid(fullGrid())
	f.c.publishAll(ctx)
	for k := range fullGrid() {
		if _, ok := f.broker.val(f.rawGrid(boxSKI, k)); !ok {
			t.Fatalf("raw %s not published before the swap", k)
		}
	}
	if _, ok := f.broker.val(f.evccGrid("power")); !ok {
		t.Fatal("evcc power not published before the swap")
	}

	f.src.set(initStatus(cs.LPC), initStatus(cs.LPP), linkedBox(otherBoxSKI))
	f.src.setGrid(eebus.Grid{})
	f.c.publishAll(ctx)
	for k := range fullGrid() {
		if v, ok := f.broker.val(f.rawGrid(boxSKI, k)); ok {
			t.Errorf("old box's raw %s still retained: %v", k, v)
		}
	}
	for _, k := range evcc.GridKeys() {
		if v, ok := f.broker.val(f.evccGrid(k)); ok {
			t.Errorf("evcc/grid/%s still retained after the swap: %v", k, v)
		}
	}
}

// TestOwnTopicsIncludeGrid: the command-overlap list names every evcc/grid
// topic.
func TestOwnTopicsIncludeGrid(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "")
	own := f.c.ownTopics()
	for _, k := range evcc.GridKeys() {
		if topic := f.evccGrid(k); !slices.Contains(own, topic) {
			t.Errorf("ownTopics lacks %s", topic)
		}
	}
}

// TestGridOffline: the graceful stop turns every evcc/grid key that was
// published into ErrNotAvailable, so evcc does not keep the last grid
// values; a key never published stays without a topic, and the raw topics
// are left alone.
func TestGridOffline(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "")
	ctx := context.Background()
	f.src.set(initStatus(cs.LPC), initStatus(cs.LPP), linkedBox(boxSKI))
	f.src.setGrid(eebus.Grid{"power": valid(4200), "energy_consumed": valid(12500), "frequency": valid(50.02)})
	f.c.publishAll(ctx)
	if v, _ := f.broker.val(f.evccGrid("power")); v != 4200.0 {
		t.Fatalf("evcc power before the stop = %v, want 4200", v)
	}

	f.c.PublishOffline(ctx)
	f.c.publishAll(ctx) // must not publish after the stop
	for _, k := range []string{"power", "energy"} {
		if v, ok := f.broker.val(f.evccGrid(k)); !ok || v != evcc.NotAvailable {
			t.Errorf("evcc/grid/%s after the stop = %v, %v; want the literal %s", k, v, ok, evcc.NotAvailable)
		}
	}
	for _, k := range []string{"returnenergy", "current_l1", "voltage_l1"} {
		if v, ok := f.broker.val(f.evccGrid(k)); ok {
			t.Errorf("never-published evcc/grid/%s has a payload after the stop: %v", k, v)
		}
	}
	if v, ok := f.broker.val(f.rawGrid(boxSKI, "frequency")); !ok || v != 50.02 {
		t.Errorf("raw frequency after the stop = %v, %v; want it untouched", v, ok)
	}
}

// TestGridNotAvailableIsTheBarePayload: evcc reads the payload as a whole
// before its jq runs, so the topic carries the literal and no JSON object
// (evcc f8b532c8a: plugin/mqtt_handler.go:28-30).
func TestGridNotAvailableIsTheBarePayload(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "")
	ctx := context.Background()
	f.src.set(initStatus(cs.LPC), initStatus(cs.LPP), linkedBox(boxSKI))
	f.src.setGrid(eebus.Grid{"power": valid(4200)})
	f.c.publishAll(ctx)
	f.src.setGrid(eebus.Grid{"power": invalid})
	f.c.publishAll(ctx)

	raw, ok := f.broker.retainedPayload(f.evccGrid("power"))
	if !ok || string(raw) != evcc.NotAvailable {
		t.Errorf("evcc/grid/power = %q, %v; want the bare %q", raw, ok, evcc.NotAvailable)
	}
	if _, ok := f.broker.retainedPayload(f.rawGrid(boxSKI, "power")); ok {
		t.Error("raw grid/power still retained after the value turned invalid")
	}
}

// TestBoxDocumentGrowsWithTheOffer: the box's document is rebuilt when the
// box starts to offer grid keys, and it carries one entity per key.
func TestBoxDocumentGrowsWithTheOffer(t *testing.T) {
	t.Parallel()
	f := newFixture(t, hassYAML)
	limitedBox(f, boxSKI)
	f.run(t)
	d := waitDocument(t, f, boxSKI)
	if len(d.Components) != 1 {
		t.Fatalf("box document before the offer has %d components, want connected only", len(d.Components))
	}

	f.src.setGrid(eebus.Grid{"power": valid(4200), "frequency": invalid})
	eventually(t, "grid entities in the box document", func() bool {
		raw, ok := f.broker.retainedPayload(configTopic(f, boxSKI))
		return ok && strings.Contains(string(raw), `"grid_power"`) && strings.Contains(string(raw), `"grid_frequency"`)
	})
}

// TestGridBoxDisconnect: a box that disconnects states connected=false, its
// raw values are cleared, evcc reads ErrNotAvailable and its document keeps
// the grid entities.
func TestGridBoxDisconnect(t *testing.T) {
	t.Parallel()
	f := newFixture(t, hassYAML)
	ctx := context.Background()
	trusted := []string{boxSKI}
	f.c.deps.TrustedBoxes = func() []string { return trusted }
	box := linkedBox(boxSKI)
	f.src.set(initStatus(cs.LPC), initStatus(cs.LPP), box)
	f.src.setGrid(fullGrid())
	f.c.publishAll(ctx)
	f.c.syncBox(ctx)
	offered := f.c.box.info

	box.Connected = false
	f.src.set(initStatus(cs.LPC), initStatus(cs.LPP), box)
	f.src.setGrid(eebus.Grid{})
	f.c.publishAll(ctx)
	f.c.syncBox(ctx)
	if v, _ := f.broker.val(hass.StateTopic(f.c.root, boxSKI, hass.GroupDevice, hass.KeyConnected)); v != false {
		t.Errorf("device/connected = %v, want false", v)
	}
	if v, ok := f.broker.val(f.rawGrid(boxSKI, "power")); ok {
		t.Errorf("raw power still retained: %v", v)
	}
	if p, _ := f.broker.retainedPayload(f.evccGrid("power")); string(p) != evcc.NotAvailable {
		t.Errorf("evcc power = %q, want %q", p, evcc.NotAvailable)
	}
	if f.c.box == nil || f.c.box.info != offered {
		t.Errorf("document changed on a disconnect: %+v, want %+v", f.c.box, offered)
	}

	// the trust is removed: everything of the box goes
	trusted = nil
	f.c.publishAll(ctx)
	f.c.syncBox(ctx)
	if p, ok := f.broker.retainedPayload(f.evccGrid("power")); ok {
		t.Errorf("evcc power after the trust was removed: %q", p)
	}
	if f.c.box != nil {
		t.Errorf("document of an untrusted box: %+v", f.c.box.info)
	}
}
