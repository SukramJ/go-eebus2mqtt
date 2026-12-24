// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package evcc

import (
	"reflect"
	"slices"
	"testing"

	"github.com/SukramJ/go-eebus2mqtt/internal/cs"
)

func ptr(v float64) *float64 { return &v }

// The table of plan §5, row by row, on cs's effective limits.
func TestDerive(t *testing.T) {
	t.Parallel()
	on := func(v float64) cs.Effective { return cs.Effective{Active: true, Value: v} }
	none := cs.Effective{}
	for _, tc := range []struct {
		name     string
		lpc, lpp cs.Effective
		nominal  float64
		want     map[string]any
	}{
		{"limited", on(4200), on(6000), 10000, map[string]any{KeyMaxConsumptionPower: 4200.0, KeyCurtailedPercent: 60, KeyLimit: true}},
		{"unlimited", none, none, 10000, map[string]any{KeyMaxConsumptionPower: 0.0, KeyCurtailedPercent: 100, KeyLimit: false}},
		{"truncated", none, on(6669), 10000, map[string]any{KeyMaxConsumptionPower: 0.0, KeyCurtailedPercent: 66, KeyLimit: false}},
		{"above nominal is capped", none, on(12000), 10000, map[string]any{KeyMaxConsumptionPower: 0.0, KeyCurtailedPercent: 100, KeyLimit: false}},
		{"zero feed-in", none, on(0), 10000, map[string]any{KeyMaxConsumptionPower: 0.0, KeyCurtailedPercent: 0, KeyLimit: false}},
		{"no nominal max: no percent", on(4200), on(6000), 0, map[string]any{KeyMaxConsumptionPower: 4200.0, KeyLimit: true}},
	} {
		if got := Derive(tc.lpc, tc.lpp, tc.nominal); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
}

// The Will payload: the failsafe row of plan §5.
func TestFailsafe(t *testing.T) {
	t.Parallel()
	if got, want := Failsafe(4200, nil, 10000), (map[string]any{KeyMaxConsumptionPower: 4200.0, KeyCurtailedPercent: 100, KeyLimit: true}); !reflect.DeepEqual(got, want) {
		t.Errorf("without failsafe feed-in: got %v, want %v", got, want)
	}
	if got, want := Failsafe(4200, ptr(3000), 10000), (map[string]any{KeyMaxConsumptionPower: 4200.0, KeyCurtailedPercent: 30, KeyLimit: true}); !reflect.DeepEqual(got, want) {
		t.Errorf("with failsafe feed-in: got %v, want %v", got, want)
	}
}

// The load convention is kept on the way to evcc: power is passed on as
// sent, positive for import, and the feed-in energy becomes a positive
// returnenergy in kWh ([MGCP-001], MGCP TS V1.0.0 §2.6.1, our reading; plan
// §6). A feed-in energy that arrives positive is taken by magnitude too
// (notes/s9-guard-spec.md D7).
func TestGrid_Sign(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		raw  map[string]float64
		want map[string]float64
	}{
		{"power import", map[string]float64{"power": 1500}, map[string]float64{"power": 1500}},
		{"power export", map[string]float64{"power": -1500}, map[string]float64{"power": -1500}},
		{"feed-in energy as sent", map[string]float64{"energy_feed_in": -3250}, map[string]float64{"returnenergy": 3.25}},
		{"feed-in energy positive on the wire", map[string]float64{"energy_feed_in": 3250}, map[string]float64{"returnenergy": 3.25}},
		{"consumed energy", map[string]float64{"energy_consumed": 12500}, map[string]float64{"energy": 12.5}},
		{"currents as sent", map[string]float64{"current_l1": 6.1, "current_l2": -6.2}, map[string]float64{"current_l1": 6.1, "current_l2": -6.2}},
	} {
		if got := Grid(tc.raw); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
}

// Only the keys evcc's grid meter reads are derived; a key without a raw
// value is absent, nothing is padded with 0, and the raw keys evcc does not
// read (frequency, the limitation factor, the phase-to-phase voltages) are
// dropped.
func TestGrid(t *testing.T) {
	t.Parallel()
	raw := map[string]float64{
		"power": 4200, "energy_consumed": 12500, "energy_feed_in": -3250,
		"current_l1": 6.1, "voltage_l1": 231, "voltage_l3": 233,
		"frequency": 50.02, "power_limitation_factor": 70, "voltage_l1_l2": 401,
	}
	want := map[string]float64{
		"power": 4200, "energy": 12.5, "returnenergy": 3.25,
		"current_l1": 6.1, "voltage_l1": 231, "voltage_l3": 233,
	}
	if got := Grid(raw); !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
	if got := Grid(nil); len(got) != 0 {
		t.Errorf("Grid(nil) = %v, want empty", got)
	}
	keys := GridKeys()
	for k := range Grid(raw) {
		if !slices.Contains(keys, k) {
			t.Errorf("derived key %s is not in GridKeys", k)
		}
	}
}
