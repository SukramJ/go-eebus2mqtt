// SPDX-License-Identifier: MIT
// Copyright (C) 2026 SukramJ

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
// testdata/discovery.golden (plan §6; spec §1).
func TestDiscoveryGolden(t *testing.T) {
	t.Parallel()
	bridge, box := bundles(t, "en")
	var out bytes.Buffer
	for _, b := range []*discovery.Bundle{bridge, box} {
		bs, err := json.MarshalIndent(b, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		out.WriteString("== " + BundleConfigTopic("homeassistant", deviceOf(b)) + "\n")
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
	// The one property the golden carries that the bite of spec §4 names:
	// the box sits behind the bridge.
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
// (go-keba2mqtt: internal/hass/hass_test.go:59-92).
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
// availability names a topic other than `<name>/connected`
// (go-hamqtt v0.45.0: discovery/availability_check.go:126).
func TestBundleAvailabilityIsPublished(t *testing.T) {
	t.Parallel()
	bundles(t, "en") // every shipped entity passes
	// The check is what refuses the zero Availability: it names the
	// device's `online` topic, which this daemon never writes.
	e := BoxEntities(testBox, nil)[0].(*Entity)
	e.Description.Availability = hamodel.Availability{}
	_, err := render("eebus", newRenderContext("eebus", "en", testBox, boxSlug),
		BoxDevice(BridgeDevice(testBridge), testBoxInfo), []hamodel.Entity{e}, Origin("test"))
	if !errors.Is(err, discovery.ErrAvailabilityUnpublished) {
		t.Errorf("zero availability rendered: err = %v", err)
	}
}

// TestAvailableWithoutBox: every component of both documents has exactly
// one availability entry, `<name>/connected` from 1 (owner decision D1;
// go-hamqtt v0.45.0: discovery/context.go:392-415).
func TestAvailableWithoutBox(t *testing.T) {
	t.Parallel()
	bridge, box := bundles(t, "en")
	for _, b := range []*discovery.Bundle{bridge, box} {
		for key, c := range decode(t, b).Components {
			av, _ := c["availability"].([]any)
			if len(av) != 1 {
				t.Errorf("%s: %d availability entries, want 1: %v", key, len(av), c["availability"])
				continue
			}
			entry, _ := av[0].(map[string]any)
			if entry["topic"] != ConnectedTopic("eebus") ||
				entry["value_template"] != discovery.ConnectedTemplate(discovery.ConnectedBroker) {
				t.Errorf("%s availability %v", key, entry)
			}
		}
	}
}

// TestEnumOptionsAreTheStates: the options of both `state` sensors are
// the five states of plan §4 (internal/cs/cs.go:63-67), and the value
// template maps each of them.
func TestEnumOptionsAreTheStates(t *testing.T) {
	t.Parallel()
	// Written out from cs.go:63-67: cs exports no list of its states.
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
// engine; the template is asserted textually (spec §4).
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
// or model (spec §1).
func TestBoxNameFallback(t *testing.T) {
	t.Parallel()
	dev := BoxDevice(BridgeDevice(testBridge), BoxInfo{SKI: testBox})
	if got := dev.Name.Default; got != DefaultBoxName {
		t.Errorf("box name %q", got)
	}
}
