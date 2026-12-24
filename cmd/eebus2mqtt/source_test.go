// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package main

import (
	"strings"
	"testing"
	"time"

	"github.com/SukramJ/go-eebus2mqtt/internal/config"
)

const gridBase = `
MQTT_SERVER: broker
CONTRACTUAL_CONSUMPTION_NOMINAL_MAX: 11000
FAILSAFE_CONSUMPTION_ACTIVE_POWER_LIMIT: 4200
`

// TestGridServe: what the bridge serves follows the configured topics: off
// without GRID_POWER_TOPIC, and only the phases that have a topic.
func TestGridServe(t *testing.T) {
	t.Parallel()
	load := func(extra string) *config.Config {
		t.Helper()
		cfg, err := config.Load(strings.NewReader(gridBase+extra), nil)
		if err != nil {
			t.Fatal(err)
		}
		return cfg
	}
	if got := gridServe(load("")); got != nil {
		t.Errorf("gridServe without GRID_POWER_TOPIC = %+v, want nil", got)
	}
	got := gridServe(load(`
GRID_POWER_TOPIC: meter/power
GRID_ENERGY_TOPIC: meter/energy
GRID_RETURN_ENERGY_TOPIC: meter/returnenergy
GRID_CURRENT_L1_TOPIC: meter/i1
GRID_CURRENT_L3_TOPIC: meter/i3
GRID_VOLTAGE_L2_TOPIC: meter/u2
GRID_TIMEOUT: 2m
GRID_UPDATE_INTERVAL: 5s
`))
	if got == nil {
		t.Fatal("gridServe with GRID_POWER_TOPIC = nil")
	}
	if want := [3]bool{true, false, true}; got.Currents != want {
		t.Errorf("Currents = %v, want %v", got.Currents, want)
	}
	if want := [3]bool{false, true, false}; got.Voltages != want {
		t.Errorf("Voltages = %v, want %v", got.Voltages, want)
	}
	if got.Timeout != 2*time.Minute || got.UpdateInterval != 5*time.Second {
		t.Errorf("Timeout = %s, UpdateInterval = %s, want 2m and 5s", got.Timeout, got.UpdateInterval)
	}
}
