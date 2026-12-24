// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package coordinator

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"sukramj.dev/go-hamqtt/publisher"

	"github.com/SukramJ/go-eebus2mqtt/internal/cs"
	"github.com/SukramJ/go-eebus2mqtt/internal/eebus"
	"github.com/SukramJ/go-eebus2mqtt/internal/hass"
)

func init() {
	discoveryTick = 20 * time.Millisecond
}

// hassYAML switches discovery on without the grace wait.
const hassYAML = "HASS_ENABLE: true\nHASS_BIRTH_GRACETIME: 0\n"

const otherBoxSKI = "00112233445566778899aabbccddeeff00112233"

func configTopic(f *fixture, ski string) string {
	return hass.BundleConfigTopic(f.cfg.HASSBaseTopic, hass.BridgeDevice(hass.BridgeInfo{SKI: ski}))
}

// retained returns the retained payload of topic.
func (s *stubMQTT) retainedPayload(topic string) ([]byte, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, ok := s.retained[topic]
	return b, ok
}

type document struct {
	Device     map[string]any            `json:"device"`
	Components map[string]map[string]any `json:"components"`
}

// waitDocument waits for the retained document of ski and decodes it.
func waitDocument(t *testing.T, f *fixture, ski string) document {
	t.Helper()
	topic := configTopic(f, ski)
	var raw []byte
	eventually(t, "document "+topic, func() bool {
		b, ok := f.broker.retainedPayload(topic)
		raw = b
		return ok
	})
	var d document
	if err := json.Unmarshal(raw, &d); err != nil {
		t.Fatal(err)
	}
	return d
}

// limitedBox is a linked box with a limit, a verdict, an LPP failsafe
// value and a nominal max: every status topic the documents name exists.
func limitedBox(f *fixture, ski string) {
	hb := t0.Add(10 * time.Second)
	f.clock.set(hb.Add(time.Second))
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
	f.src.set(lpc, lpp, eebus.BoxState{Connected: true, SKI: ski, Brand: "Brand", Model: "Box", Serial: "S1"})
}

// TestDiscoveryTopicsArePublished: every state_topic of both documents is
// published, and every command_topic is routed — its command shows up on
// the entity's own state_topic (spec §4; publish.go, command.go).
func TestDiscoveryTopicsArePublished(t *testing.T) {
	t.Parallel()
	f := newFixture(t, hassYAML)
	limitedBox(f, boxSKI)
	f.src.setGrid(fullGrid()) // every grid key offered, so the box document has every grid entity
	f.run(t)
	docs := []document{waitDocument(t, f, ownSKI), waitDocument(t, f, boxSKI)}
	if got := len(docs[1].Components); got != 1+len(fullGrid()) {
		t.Errorf("box document has %d components, want connected and %d grid sensors", got, len(fullGrid()))
	}
	for _, d := range docs {
		for key, c := range d.Components {
			st, _ := c["state_topic"].(string)
			if st == "" {
				t.Errorf("%s has no state_topic", key)
				continue
			}
			eventually(t, key+" state "+st, func() bool {
				_, ok := f.broker.retainedPayload(st)
				return ok
			})
		}
	}
	for key, c := range docs[0].Components {
		ct, _ := c["command_topic"].(string)
		if ct == "" {
			continue
		}
		st := c["state_topic"].(string)
		var payload string
		var want any
		switch c["platform"] {
		case "switch":
			payload, want = "true", true
		case "number":
			payload, want = "100", 100.0
		default:
			t.Fatalf("%s: command on platform %v", key, c["platform"])
		}
		f.broker.deliver(ct, payload)
		eventually(t, key+" routed via "+ct, func() bool {
			v, _ := f.broker.val(st)
			return v == want
		})
	}
}

// TestDiscoveryBeforePairing: with no box the bridge document is retained
// and no box document exists (plan §6).
func TestDiscoveryBeforePairing(t *testing.T) {
	t.Parallel()
	f := newFixture(t, hassYAML)
	f.run(t)
	d := waitDocument(t, f, ownSKI)
	if len(d.Components) == 0 {
		t.Fatal("bridge document without components")
	}
	// A few ticks of the republisher: still no other document.
	time.Sleep(5 * discoveryTick)
	f.broker.mu.Lock()
	defer f.broker.mu.Unlock()
	for topic := range f.broker.retained {
		if strings.HasPrefix(topic, f.cfg.HASSBaseTopic+"/") && topic != configTopic(f, ownSKI) {
			t.Errorf("document %s before pairing", topic)
		}
	}
}

// TestDiscoveryRepublishOnBirth: Home Assistant's birth sends the document
// again (go-keba2mqtt: coordinator.go:650-674).
func TestDiscoveryRepublishOnBirth(t *testing.T) {
	t.Parallel()
	f := newFixture(t, hassYAML)
	f.run(t)
	waitDocument(t, f, ownSKI)
	topic := configTopic(f, ownSKI)
	time.Sleep(3 * discoveryTick)
	f.broker.take()
	f.broker.deliver(publisher.DefaultBirthTopic, publisher.BirthPayload)
	eventually(t, "document re-sent", func() bool {
		for _, l := range f.broker.take() {
			if strings.HasPrefix(l, topic+" ") && !strings.HasSuffix(l, "r=true ") {
				return true
			}
		}
		return false
	})
}

// TestBoxDocumentFollowsTheBox: box A, then box B → A's document is
// retracted (empty retained payload) and its status items evicted; B's
// document names the bridge as via_device (spec §1).
func TestBoxDocumentFollowsTheBox(t *testing.T) {
	t.Parallel()
	f := newFixture(t, hassYAML)
	limitedBox(f, boxSKI)
	f.run(t)
	waitDocument(t, f, boxSKI)
	aConnected := hass.StateTopic(f.cfg.MQTTTopic, boxSKI, hass.GroupDevice, hass.KeyConnected)
	eventually(t, "box A connected", func() bool { _, ok := f.broker.retainedPayload(aConnected); return ok })

	limitedBox(f, otherBoxSKI)
	d := waitDocument(t, f, otherBoxSKI)
	if v := d.Device["via_device"]; v != ownSKI {
		t.Errorf("box B via_device = %v, want %s", v, ownSKI)
	}
	aTopic := configTopic(f, boxSKI)
	eventually(t, "box A retracted", func() bool { _, ok := f.broker.retainedPayload(aTopic); return !ok })
	eventually(t, "box A status evicted", func() bool { _, ok := f.broker.retainedPayload(aConnected); return !ok })
}

// TestBoxDocumentFromTrustedSKI: a trusted SKI without a linked box gets
// the box document, named "EEBus control box" (owner, 2026-12-21).
func TestBoxDocumentFromTrustedSKI(t *testing.T) {
	t.Parallel()
	f := newFixture(t, hassYAML)
	f.c.deps.TrustedBoxes = func() []string { return []string{boxSKI} }
	f.run(t)
	d := waitDocument(t, f, boxSKI)
	if d.Device["name"] != hass.DefaultBoxName {
		t.Errorf("box name %v", d.Device["name"])
	}
}

// Without HASS_ENABLE no document is published.
func TestNoDiscoveryWhenDisabled(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "")
	limitedBox(f, boxSKI)
	f.run(t)
	eventually(t, "first snapshot", func() bool { _, ok := f.broker.val(f.topic(hass.GroupLPC, hass.KeyState)); return ok })
	time.Sleep(5 * discoveryTick)
	for _, ski := range []string{ownSKI, boxSKI} {
		if _, ok := f.broker.retainedPayload(configTopic(f, ski)); ok {
			t.Errorf("document for %s with HASS_ENABLE false", ski)
		}
	}
}
