// SPDX-License-Identifier: MIT
// Copyright (C) 2026 SukramJ

package evcc

import (
	"reflect"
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
