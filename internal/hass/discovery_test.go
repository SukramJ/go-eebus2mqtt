// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package hass

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"sukramj.dev/go-hamqtt/discovery"
	hamodel "sukramj.dev/go-hamqtt/model"

	"github.com/SukramJ/go-eebus2mqtt/internal/cs"
	"github.com/SukramJ/go-eebus2mqtt/internal/eebus"
)

var update = flag.Bool("update", false, "rewrite testdata/discovery.golden")

const (
	testOwn = "0123456789abcdef0123456789abcdef01234567"
	testBox = "fedcba9876543210fedcba9876543210fedcba98"
)

// testBridge is our test data; the numbers have no source beyond being
// plausible.
var testBridge = BridgeInfo{
	SKI: testOwn, Vendor: "SukramJ", Brand: "go-eebus2mqtt", Model: "HEMS",
	Serial: "ship-own", SW: "test",
	ConsumptionNominalMax: 11000, ProductionNominalMax: 10000,
}

var testBoxInfo = BoxInfo{SKI: testBox, Brand: "Brand", Model: "Box", Serial: "S1"}

// gridKeys are the raw grid keys with the phase-to-phase voltages, sorted as
// the coordinator joins them into BoxInfo.Grid.
var gridKeys = []string{
	"current_l1", "current_l2", "current_l3",
	"energy_consumed", "energy_feed_in", "frequency",
	"power", "power_limitation_factor",
	"voltage_l1", "voltage_l1_l2", "voltage_l2", "voltage_l2_l3", "voltage_l3", "voltage_l3_l1",
}

// testBoxGridInfo is the box of a control box that offers every grid key.
var testBoxGridInfo = BoxInfo{
	SKI: testBox, Brand: "Brand", Model: "Box", Serial: "S1",
	Grid: strings.Join(gridKeys, ","),
}

func bundles(t *testing.T, lang string) (bridge, box *discovery.Bundle) {
	t.Helper()
	bridge, err := RenderBridge("eebus", lang, testBridge, Origin("test"))
	if err != nil {
		t.Fatal(err)
	}
	box, err = RenderBox("eebus", lang, testBridge, testBoxInfo, Origin("test"))
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range []*discovery.Bundle{bridge, box} {
		if err := discovery.Contain(b, discovery.ContainOptions{}).Err(); err != nil {
			t.Fatalf("document would be refused: %v", err)
		}
	}
	return bridge, box
}

type doc struct {
	Device     map[string]any            `json:"device"`
	Components map[string]map[string]any `json:"components"`
}

func decode(t *testing.T, b *discovery.Bundle) doc {
	t.Helper()
	bs, err := json.Marshal(b)
	if err != nil {
		t.Fatal(err)
	}
	var d doc
	if err := json.Unmarshal(bs, &d); err != nil {
		t.Fatal(err)
	}
	return d
}

// TestDiscoveryGolden: both documents, fixed SKIs, `en`, against
// testdata/discovery.golden.
func TestDiscoveryGolden(t *testing.T) {
	t.Parallel()
	bridge, box := bundles(t, "en")
	var out bytes.Buffer
	withGrid, err := RenderBox("eebus", "en", testBridge, testBoxGridInfo, Origin("test"))
	if err != nil {
		t.Fatal(err)
	}
	serving := testBridge
	serving.GridServing = true
	withGCP, err := RenderBridge("eebus", "en", serving, Origin("test"))
	if err != nil {
		t.Fatal(err)
	}
	for i, b := range []*discovery.Bundle{bridge, box, withGrid, withGCP} {
		bs, err := json.MarshalIndent(b, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		out.WriteString("== " + BundleConfigTopic("homeassistant", deviceOf(b)))
		switch i {
		case 2:
			out.WriteString(" (box with grid entities)")
		case 3:
			out.WriteString(" (bridge serving the grid meter)")
		}
		out.WriteString("\n")
		out.Write(bs)
		out.WriteString("\n")
	}
	path := filepath.Join("testdata", "discovery.golden")
	if *update {
		if err := os.MkdirAll("testdata", 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, out.Bytes(), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	want = bytes.ReplaceAll(want, []byte("\r\n"), []byte("\n"))
	if got := out.String(); got != string(want) {
		t.Errorf("documents differ from %s (run with -update to inspect):\n--- got\n%s", path, got)
	}
	// The one property the golden carries that no other test names: the box
	// sits behind the bridge.
	if v := decode(t, box).Device["via_device"]; v != testOwn {
		t.Errorf("box via_device = %v, want %s", v, testOwn)
	}
}

func deviceOf(b *discovery.Bundle) *hamodel.Device {
	return &hamodel.Device{Identity: hamodel.Identity{IDs: []hamodel.Identifier{{Value: b.NodeID}}}}
}

// command is the command topic of the writable entities, keyed by entity key.
var commands = map[string]string{
	EntityKey(GroupCS, KeyTrace):        CommandTopic("eebus", testOwn, GroupCS, CmdTrace),
	EntityKey(GroupCS, KeyTestLimit):    CommandTopic("eebus", testOwn, GroupCS, CmdTestLimit),
	EntityKey(GroupCS, KeyTestLimitLPP): CommandTopic("eebus", testOwn, GroupCS, CmdTestLimitLPP),
}

// TestIdentityStrings: every component's unique_id, default_entity_id
// and state/command topic equal what the topic functions render
// (go-keba2mqtt: internal/hass/hass_test.go).
func TestIdentityStrings(t *testing.T) {
	t.Parallel()
	bridge, box := bundles(t, "en")
	for _, tc := range []struct {
		b    *discovery.Bundle
		ski  string
		slug string
	}{
		{bridge, testOwn, "eebus"},
		{box, testBox, "eebus_box"},
	} {
		ents := BridgeEntities(testBridge)
		if tc.ski == testBox {
			ents = BoxEntities(testBox, nil)
		}
		comps := decode(t, tc.b).Components
		if len(comps) != len(ents) {
			t.Errorf("%d components for %d entities", len(comps), len(ents))
		}
		for _, e := range ents {
			c, ok := comps[e.Key()]
			if !ok {
				t.Errorf("no component for %s", e.Key())
				continue
			}
			if want := "eebus_" + tc.ski + "_" + e.Key(); c["unique_id"] != want {
				t.Errorf("%s unique_id %v, want %s", e.Key(), c["unique_id"], want)
			}
			if want := string(e.Platform()) + "." + tc.slug + "_" + e.Key(); c["default_entity_id"] != want {
				t.Errorf("%s default_entity_id %v, want %s", e.Key(), c["default_entity_id"], want)
			}
			s := e.Bindings()[0].Slot
			group, key := s.Path[:len(s.Path)-1], s.Path[len(s.Path)-1]
			if want := StateTopic("eebus", tc.ski, group, key); c["state_topic"] != want {
				t.Errorf("%s state_topic %v, want %s", e.Key(), c["state_topic"], want)
			}
			if want, writable := commands[e.Key()]; writable && tc.ski == testOwn {
				if c["command_topic"] != want {
					t.Errorf("%s command_topic %v, want %s", e.Key(), c["command_topic"], want)
				}
			} else if _, has := c["command_topic"]; has {
				t.Errorf("read-only %s has a command topic", e.Key())
			}
		}
	}
}

// TestBundleAvailabilityIsPublished: rendering refuses an entity whose
// availability names a topic the daemon does not write
// (go-hamqtt v0.45.0: discovery/availability_check.go:126).
func TestBundleAvailabilityIsPublished(t *testing.T) {
	t.Parallel()
	bundles(t, "en") // every shipped entity passes
	// The box's entity in a document rendered for another device names an
	// `online` topic that is not this device's.
	e := BoxEntities("ffffffffffffffffffffffffffffffffffffffff", nil)[0].(*Entity)
	_, err := render("eebus", newRenderContext("eebus", "en", testBox, boxSlug),
		BoxDevice(BridgeDevice(testBridge), testBoxInfo), []hamodel.Entity{e}, Origin("test"))
	if !errors.Is(err, discovery.ErrAvailabilityUnpublished) {
		t.Errorf("a foreign availability rendered: err = %v", err)
	}
}

// TestAvailableWithoutBox: every component of both documents is available
// with `<name>/connected` from 1 (go-hamqtt v0.45.0:
// discovery/context.go:392-415) and its device's `online`.
func TestAvailableWithoutBox(t *testing.T) {
	t.Parallel()
	bridge, box := bundles(t, "en")
	for ski, b := range map[string]*discovery.Bundle{testBridge.SKI: bridge, testBox: box} {
		for key, c := range decode(t, b).Components {
			if c["availability_mode"] != "all" {
				t.Errorf("%s: mode %v", key, c["availability_mode"])
			}
			av, _ := c["availability"].([]any)
			if len(av) != 2 {
				t.Errorf("%s: %d availability entries, want 2: %v", key, len(av), c["availability"])
				continue
			}
			entry, _ := av[0].(map[string]any)
			if entry["topic"] != ConnectedTopic("eebus") ||
				entry["value_template"] != discovery.ConnectedTemplate(discovery.ConnectedBroker) {
				t.Errorf("%s availability %v", key, entry)
			}
			if device, _ := av[1].(map[string]any); device["topic"] != OnlineTopic("eebus", ski) {
				t.Errorf("%s availability %v, want the device's", key, device)
			}
		}
	}
}

// TestEnumOptionsAreTheStates: the options of both `state` sensors are the
// five states of docs/state-machine.md, and the value template maps each of
// them.
func TestEnumOptionsAreTheStates(t *testing.T) {
	t.Parallel()
	// Written out: cs exports no list of its states.
	want := []string{
		string(cs.Init), string(cs.Limited), string(cs.UnlimitedControlled),
		string(cs.Failsafe), string(cs.UnlimitedAutonomous),
	}
	bridge, _ := bundles(t, "en")
	comps := decode(t, bridge).Components
	for _, g := range [][]string{GroupLPC, GroupLPP} {
		c := comps[EntityKey(g, KeyState)]
		var got []string
		for _, o := range c["options"].([]any) {
			got = append(got, o.(string))
		}
		if !slices.Equal(got, want) {
			t.Errorf("%v options %v, want %v", g, got, want)
		}
		tmpl, _ := c["value_template"].(string)
		for _, s := range want {
			if !strings.Contains(tmpl, "'"+s+"': '"+s+"'") {
				t.Errorf("%v value_template does not map %q: %s", g, s, tmpl)
			}
		}
	}
}

// TestTimestampTemplate: the three timestamp sensors render the empty
// string as None (core homeassistant/components/mqtt/sensor.py:320-352).
// What Jinja makes of it is not performable in Go — missing: a Jinja
// engine; the template is asserted textually.
func TestTimestampTemplate(t *testing.T) {
	t.Parallel()
	bridge, _ := bundles(t, "en")
	comps := decode(t, bridge).Components
	n := 0
	for key, c := range comps {
		if c["device_class"] != "timestamp" {
			continue
		}
		n++
		if c["value_template"] != TimestampValueTemplate {
			t.Errorf("%s value_template %v", key, c["value_template"])
		}
	}
	for _, key := range []string{
		EntityKey(GroupLPC, KeyLimitUntil), EntityKey(GroupLPP, KeyLimitUntil), EntityKey(GroupCS, KeyHeartbeatLast),
	} {
		if comps[key]["value_template"] != TimestampValueTemplate {
			t.Errorf("%s value_template %v", key, comps[key]["value_template"])
		}
	}
	if n != 3 {
		t.Errorf("%d timestamp sensors, want 3", n)
	}
}

// Without a production nominal max there is no curtailed_percent topic
// (coordinator/publish.go: evcc.Derive), so no entity either.
func TestCurtailedPercentNeedsNominalMax(t *testing.T) {
	t.Parallel()
	info := testBridge
	info.ProductionNominalMax = 0
	b, err := RenderBridge("eebus", "en", info, Origin("test"))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := decode(t, b).Components[EntityKey(GroupLPP, KeyCurtailedPercent)]; ok {
		t.Error("lpp_curtailed_percent declared without PRODUCTION_NOMINAL_MAX")
	}
}

// The box device is named "EEBus control box" until it announces brand
// or model.
func TestBoxNameFallback(t *testing.T) {
	t.Parallel()
	dev := BoxDevice(BridgeDevice(testBridge), BoxInfo{SKI: testBox})
	if got := dev.Name.Default; got != DefaultBoxName {
		t.Errorf("box name %q", got)
	}
}

// TestBoxGridEntities: every offered grid key is a sensor with the class, unit
// and state class; the grid entities keep availability threshold 2 (the box is
// connected) while `connected` stays at 1; a box with no offer has
// `connected` only.
func TestBoxGridEntities(t *testing.T) {
	t.Parallel()
	type want struct{ class, unit, state string }
	meas := "measurement"
	wants := map[string]want{
		"power":                   {"power", "W", meas},
		"power_limitation_factor": {"", "%", meas},
		"frequency":               {"frequency", "Hz", meas},
		"energy_consumed":         {"energy", "Wh", "total_increasing"},
		// negative on the wire, falls as feed-in grows: not total_increasing
		"energy_feed_in": {"energy", "Wh", "total"},
	}
	for _, p := range []string{"_l1", "_l2", "_l3"} {
		wants["current"+p] = want{"current", "A", meas}
		wants["voltage"+p] = want{"voltage", "V", meas}
	}
	for _, p := range []string{"_l1_l2", "_l2_l3", "_l3_l1"} {
		wants["voltage"+p] = want{"voltage", "V", meas}
	}
	if len(wants) != len(gridKeys) {
		t.Fatalf("test lists %d keys, the fixture offers %d", len(wants), len(gridKeys))
	}

	box, err := RenderBox("eebus", "en", testBridge, testBoxGridInfo, Origin("test"))
	if err != nil {
		t.Fatal(err)
	}
	comps := decode(t, box).Components
	if len(comps) != len(gridKeys)+1 {
		t.Errorf("%d components, want %d grid sensors and connected", len(comps), len(gridKeys))
	}
	for _, k := range gridKeys {
		c, ok := comps["grid_"+k]
		if !ok {
			t.Errorf("no entity for grid key %s", k)
			continue
		}
		w := wants[k]
		got := want{str(c["device_class"]), str(c["unit_of_measurement"]), str(c["state_class"])}
		if got != w {
			t.Errorf("%s: class/unit/state_class = %+v, want %+v", k, got, w)
		}
		if c["platform"] != "sensor" {
			t.Errorf("%s platform = %v, want sensor", k, c["platform"])
		}
		if st := StateTopic("eebus", testBox, GroupGrid, k); c["state_topic"] != st {
			t.Errorf("%s state_topic = %v, want %s", k, c["state_topic"], st)
		}
		if got, want := availability(t, c), discovery.ConnectedTemplate(discovery.ConnectedOperational); got != want {
			t.Errorf("%s availability template %q, want threshold 2 %q", k, got, want)
		}
	}
	if got, want := availability(t, comps["device_connected"]), discovery.ConnectedTemplate(discovery.ConnectedBroker); got != want {
		t.Errorf("connected availability template %q, want threshold 1 %q", got, want)
	}

	none, err := RenderBox("eebus", "en", testBridge, testBoxInfo, Origin("test"))
	if err != nil {
		t.Fatal(err)
	}
	if comps := decode(t, none).Components; len(comps) != 1 || comps["device_connected"] == nil {
		t.Errorf("a box with no offer has %d components, want connected only", len(comps))
	}
}

func str(v any) string {
	s, _ := v.(string)
	return s
}

// availability is the value template of the one availability entry.
func availability(t *testing.T, c map[string]any) string {
	t.Helper()
	av, _ := c["availability"].([]any)
	if len(av) != 2 {
		t.Fatalf("%d availability entries, want 2: %v", len(av), c["availability"])
	}
	entry, _ := av[0].(map[string]any)
	if entry["topic"] != ConnectedTopic("eebus") {
		t.Errorf("availability topic %v, want %s", entry["topic"], ConnectedTopic("eebus"))
	}
	return str(entry["value_template"])
}

// TestBridgeGCPEntities: serving the grid meter adds the state sensor (enum,
// diagnostic, options the states the controller reports) and the reader
// binary sensor (diagnostic) to the bridge's own device and nothing else;
// off adds none.
func TestBridgeGCPEntities(t *testing.T) {
	t.Parallel()
	render := func(serving bool) map[string]map[string]any {
		info := testBridge
		info.GridServing = serving
		b, err := RenderBridge("eebus", "en", info, Origin("test"))
		if err != nil {
			t.Fatal(err)
		}
		return decode(t, b).Components
	}
	off, on := render(false), render(true)
	for _, k := range []string{KeyState, KeyReader} {
		if _, ok := off[EntityKey(GroupGCP, k)]; ok {
			t.Errorf("serving off declares gcp_%s", k)
		}
	}
	if len(on) != len(off)+2 {
		t.Errorf("serving adds %d entities, want 2", len(on)-len(off))
	}
	state, reader := on[EntityKey(GroupGCP, KeyState)], on[EntityKey(GroupGCP, KeyReader)]
	if state == nil || reader == nil {
		t.Fatalf("serving declares state %v and reader %v", state != nil, reader != nil)
	}
	if state["platform"] != "sensor" || state["device_class"] != "enum" || state["entity_category"] != "diagnostic" {
		t.Errorf("state entity = %v, want a diagnostic enum sensor", state)
	}
	if reader["platform"] != "binary_sensor" || reader["entity_category"] != "diagnostic" {
		t.Errorf("reader entity = %v, want a diagnostic binary sensor", reader)
	}
	for k, c := range map[string]map[string]any{KeyState: state, KeyReader: reader} {
		if want := StateTopic("eebus", testOwn, GroupGCP, k); c["state_topic"] != want {
			t.Errorf("%s state_topic = %v, want %s", k, c["state_topic"], want)
		}
	}
	var options []string
	if raw, ok := state["options"].([]any); ok {
		for _, o := range raw {
			options = append(options, str(o))
		}
	}
	want := make([]string, 0, len(eebus.GridServeStates()))
	for _, s := range eebus.GridServeStates() {
		want = append(want, string(s))
	}
	if !slices.Equal(options, want) {
		t.Errorf("state options %v, want the controller's states %v", options, want)
	}
	if got := gridServeStates(); !slices.Equal(got, want) {
		t.Errorf("gridServeStates() = %v, want %v", got, want)
	}
}
