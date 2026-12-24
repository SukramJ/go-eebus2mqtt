// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

// Package e2e runs the whole chain in containers: andig/controlbox, a
// control box simulator on the unpatched upstream eeBUS libraries, the
// bridge's own image, mosquitto and evcc (plan §8 c, slice S12).
//
// It needs Docker and several minutes and is not part of `make check`:
// `make e2e` runs the check, `make e2e-up` leaves the paired set-up running
// for a rehearsal (docs/rehearsal.md).
package e2e

import (
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/SukramJ/go-eebus2mqtt/internal/hass"
)

// envE2E selects what runs: "run" (the check) or "up" (set up and leave).
const envE2E = "EEBUS_E2E_COMPOSE"

// The limits written here. failsafe is compose.yaml's failsafe limit and
// the relay block's maxpower in docs/evcc.md.
const (
	failsafe = 4200.0
	limitA   = 3000.0
	limitB   = 5000.0
)

// evccWithin covers evcc's 10 s HEMS interval (hems/custom/custom.go:52)
// and a slow host.
const evccWithin = 40 * time.Second

func TestUp(t *testing.T) {
	if os.Getenv(envE2E) != "up" {
		t.Skip("make e2e-up")
	}
	t.Cleanup(func() { dump(t) })
	up(t).pair(t)
}

func TestChain(t *testing.T) {
	if os.Getenv(envE2E) != "run" {
		t.Skip("make e2e")
	}
	t.Cleanup(func() {
		dump(t)
		if _, err := compose("down", "--volumes"); err != nil {
			t.Error(err)
		}
	})
	s := up(t)
	// Every step builds on the one before, so the first failure ends the run.
	_ = t.Run("evcc limits before any box is paired", func(t *testing.T) { s.evcc(t, failsafe, 100) }) &&
		t.Run("pairing", s.pair) &&
		t.Run("a limit of the box reaches evcc", func(t *testing.T) {
			s.limit(t, limitA, true)
			s.evcc(t, limitA, 100)
		}) &&
		t.Run("the release reaches evcc", func(t *testing.T) {
			s.limit(t, limitA, false)
			s.evcc(t, 0, 100)
		}) &&
		t.Run("a feed-in limit reaches evcc", func(t *testing.T) {
			// 4 kW of docs/evcc.md's 10 kW; feed-in is negative on the wire.
			s.box.send(t, boxMessage{Type: boxSetProductionLimit, Limit: &boxLimit{Value: -4000, IsActive: true}})
			s.evcc(t, 0, 40)
			s.box.send(t, boxMessage{Type: boxSetProductionLimit, Limit: &boxLimit{Value: -4000}})
			s.evcc(t, 0, 100)
		}) &&
		t.Run("the box reads the grid meter", s.gridMeter) &&
		t.Run("a stopped bridge makes evcc limit", func(t *testing.T) {
			mustCompose(t, "stop", "bridge")
			s.evcc(t, failsafe, 100)
			since := time.Now()
			mustCompose(t, "start", "bridge")
			s.connected(t, since) // no second pairing
			s.limit(t, limitB, true)
			s.evcc(t, limitB, 100)
			s.limit(t, limitB, false)
			s.evcc(t, 0, 100)
		}) &&
		t.Run("bridge and box lose power", func(t *testing.T) {
			mustCompose(t, "kill", "bridge", "controlbox")
			s.evcc(t, failsafe, 100) // the broker's Last Wills
			since := time.Now()
			mustCompose(t, "start", "bridge", "controlbox")
			s.box.dial(t)
			s.connected(t, since)
			s.limit(t, limitA, true)
			s.box.send(t, boxMessage{Type: boxSetProductionLimit, Limit: &boxLimit{Value: -4000, IsActive: true}})
			s.evcc(t, limitA, 40)
			s.limit(t, limitA, false)
			s.box.send(t, boxMessage{Type: boxSetProductionLimit, Limit: &boxLimit{Value: -4000}})
			s.evcc(t, 0, 100)
		}) &&
		t.Run("a silent box makes evcc limit after 120 s", s.silentBox)
}

// limit writes a consumption limit as the box's web page does and waits
// until the bridge has it and the box reads the same values back.
func (s *stack) limit(t *testing.T, watts float64, active bool) {
	t.Helper()
	want := boxLimit{Value: watts, IsActive: active}
	s.box.send(t, boxMessage{Type: boxSetConsumptionLimit, Limit: &want})
	state := "unlimited_controlled"
	if active {
		state = "limited"
	}
	eventually(t, 15*time.Second, fmt.Sprintf("limit %v W active=%t in the bridge and the box", watts, active), func() error {
		if err := s.mqtt.want(s.topic(hass.GroupLPC, "limit"), watts)(); err != nil {
			return err
		}
		if err := s.mqtt.want(s.topic(hass.GroupLPC, "state"), state)(); err != nil {
			return err
		}
		m, ok := s.box.got(boxGetConsumptionLimit, "LPC")
		if !ok || m.Limit == nil || *m.Limit != want {
			return fmt.Errorf("the box reads %+v, want %+v", m.Limit, want)
		}
		return nil
	})
}

// evcc waits until both evcc state the limit: the custom HEMS in watts and
// percent, the relay HEMS as its own maxpower.
func (s *stack) evcc(t *testing.T, watts float64, percent int) {
	t.Helper()
	eventually(t, evccWithin, fmt.Sprintf("evcc at %v W, %d %%", watts, percent), func() error {
		h, err := evccHEMS(evccURL)
		if err != nil {
			return err
		}
		if *h.MaxConsumptionPower != watts || h.Dimmed == nil || *h.Dimmed != (watts > 0) || h.Curtailed == nil || *h.Curtailed != percent {
			return fmt.Errorf("custom: %v W, dimmed %v, curtailed %v", *h.MaxConsumptionPower, deref(h.Dimmed), deref(h.Curtailed))
		}
		relay := 0.0
		if watts > 0 {
			relay = failsafe
		}
		h, err = evccHEMS(evccRelayURL)
		if err != nil {
			return err
		}
		if *h.MaxConsumptionPower != relay {
			return fmt.Errorf("relay: %v W, want %v", *h.MaxConsumptionPower, relay)
		}
		return nil
	})
}

func deref[T any](p *T) any {
	if p == nil {
		return nil
	}
	return *p
}

// gridMeter: MQTT meter → bridge → the box's own MGCP reader.
func (s *stack) gridMeter(t *testing.T) {
	t.Helper()
	eventually(t, 60*time.Second, "1234 W in the box", func() error {
		s.mqtt.publish(t, "meter/energy_import", "100.5")
		s.mqtt.publish(t, "meter/energy_export", "7")
		s.mqtt.publish(t, "meter/power", "1234")
		if m, ok := s.box.got(boxGetPower, "MGCP"); !ok || m.Value != 1234 {
			return fmt.Errorf("the box shows %v (received: %t)", m.Value, ok)
		}
		return nil
	})
}

// silentBox stops the box. Its last heartbeat is at most 10 s old (heartbeat
// timeout of controlbox.go: run), so failsafe comes 110 s to 120 s later.
func (s *stack) silentBox(t *testing.T) {
	t.Helper()
	stopped := time.Now()
	mustCompose(t, "stop", "controlbox")
	eventually(t, 150*time.Second, "failsafe", s.mqtt.want(s.topic(hass.GroupLPC, "state"), "failsafe"))
	if after := time.Since(stopped); after < 105*time.Second {
		t.Fatalf("failsafe %s after the box stopped, want 120 s after its last heartbeat", after)
	}
	s.evcc(t, failsafe, 100)
	since := time.Now()
	mustCompose(t, "start", "controlbox")
	s.box.dial(t)
	s.connected(t, since)
	s.limit(t, limitB, true)
	s.evcc(t, limitB, 100)
}
