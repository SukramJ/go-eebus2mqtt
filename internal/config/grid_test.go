// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package config

import (
	"errors"
	"os"
	"strings"
	"testing"
	"time"
)

// The grid meter served to the control box (notes/s9b-guard-spec.md §4).

// gridMinimum is the smallest set that serves: the power and both energies.
const gridMinimum = minimumYAML + `
GRID_POWER_TOPIC: meter/power
GRID_ENERGY_TOPIC: meter/energy
GRID_RETURN_ENERGY_TOPIC: meter/returnenergy
`

func TestValidate_Grid(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		base string
		yaml string
		want string
	}{
		{"topic without the power topic", minimumYAML, "GRID_ENERGY_TOPIC: meter/energy\n", "GRID_ENERGY_TOPIC needs GRID_POWER_TOPIC"},
		{"current topic without the power topic", minimumYAML, "GRID_CURRENT_L1_TOPIC: meter/i1\n", "GRID_CURRENT_L1_TOPIC needs GRID_POWER_TOPIC"},
		{"energy topic required", minimumYAML + "GRID_POWER_TOPIC: meter/power\nGRID_RETURN_ENERGY_TOPIC: meter/returnenergy\n", "", "GRID_ENERGY_TOPIC is required with GRID_POWER_TOPIC"},
		{"return energy topic required", minimumYAML + "GRID_POWER_TOPIC: meter/power\nGRID_ENERGY_TOPIC: meter/energy\n", "", "GRID_RETURN_ENERGY_TOPIC is required with GRID_POWER_TOPIC"},
		{"plus wildcard", gridMinimum, "GRID_CURRENT_L1_TOPIC: meter/+/i1\n", "GRID_CURRENT_L1_TOPIC"},
		{"hash wildcard", gridMinimum, "GRID_VOLTAGE_L2_TOPIC: meter/#\n", "GRID_VOLTAGE_L2_TOPIC"},
		{"same topic twice", gridMinimum, "GRID_CURRENT_L1_TOPIC: meter/power\n", "GRID_POWER_TOPIC and GRID_CURRENT_L1_TOPIC must not name the same topic"},
		{"below the bridge's topic", gridMinimum, "GRID_CURRENT_L1_TOPIC: eebus/status/x/evcc/grid/power\n", "GRID_CURRENT_L1_TOPIC \"eebus/status/x/evcc/grid/power\" must not be one of this bridge's own topics"},
		{"the bridge's root topic", gridMinimum, "GRID_VOLTAGE_L1_TOPIC: eebus\n", "GRID_VOLTAGE_L1_TOPIC \"eebus\" must not be one of this bridge's own topics"},
		{"energy unit", gridMinimum, "GRID_ENERGY_UNIT: MWh\n", "GRID_ENERGY_UNIT must be kWh or Wh"},
		{"timeout positive", gridMinimum, "GRID_TIMEOUT: 0s\n", "GRID_TIMEOUT must be > 0"},
		{"update interval positive", gridMinimum, "GRID_UPDATE_INTERVAL: 0s\n", "GRID_UPDATE_INTERVAL must be > 0"},
		{"update interval below the timeout", gridMinimum, "GRID_TIMEOUT: 30s\nGRID_UPDATE_INTERVAL: 30s\n", "GRID_UPDATE_INTERVAL must be < GRID_TIMEOUT"},
		{"duration unit", gridMinimum, "GRID_TIMEOUT: 90\n", "GRID_TIMEOUT must be a duration with a unit"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, err := Load(strings.NewReader(tc.base+tc.yaml), nil)
			v, ok := errors.AsType[*ValidationError](err)
			if !ok {
				t.Fatalf("err = %v (%T), want *ValidationError", err, err)
			}
			if len(v.Issues) != 1 {
				t.Errorf("want exactly one issue, got %q", v.Issues)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error %q does not contain %q", err, tc.want)
			}
		})
	}

	t.Run("a complete set passes", func(t *testing.T) {
		t.Parallel()
		c := mustLoad(t, gridMinimum+`
GRID_CURRENT_L1_TOPIC: meter/i1
GRID_CURRENT_L2_TOPIC: meter/i2
GRID_CURRENT_L3_TOPIC: meter/i3
GRID_VOLTAGE_L1_TOPIC: meter/u1
GRID_VOLTAGE_L2_TOPIC: meter/u2
GRID_VOLTAGE_L3_TOPIC: meter/u3
GRID_ENERGY_UNIT: Wh
GRID_POWER_INVERT: true
GRID_TIMEOUT: 2m
GRID_UPDATE_INTERVAL: 5s
`, nil)
		if !c.GridServing() || c.GridEnergyUnit != "Wh" || !c.GridPowerInvert ||
			c.GridTimeout != 2*time.Minute || c.GridUpdateInterval != 5*time.Second {
			t.Errorf("loaded %+v", c)
		}
		for _, g := range c.GridTopics() {
			if g.Topic == "" {
				t.Errorf("%s not loaded", g.Key)
			}
		}
	})
	t.Run("defaults", func(t *testing.T) {
		t.Parallel()
		c := mustLoad(t, gridMinimum, nil)
		if c.GridEnergyUnit != "kWh" || c.GridPowerInvert || c.GridTimeout != 90*time.Second || c.GridUpdateInterval != 10*time.Second {
			t.Errorf("defaults: unit %q invert %t timeout %s interval %s", c.GridEnergyUnit, c.GridPowerInvert, c.GridTimeout, c.GridUpdateInterval)
		}
	})
	t.Run("off by default", func(t *testing.T) {
		t.Parallel()
		if c := mustLoad(t, minimumYAML, nil); c.GridServing() {
			t.Error("serving without GRID_POWER_TOPIC")
		}
	})
}

// TestTemplate_GridKeys: the shipped template lists every GRID_* key, each
// with its default, so a key cannot ship undocumented.
func TestTemplate_GridKeys(t *testing.T) {
	t.Parallel()
	bs, err := os.ReadFile("../../config-template.yaml")
	if err != nil {
		t.Fatal(err)
	}
	text := string(bs)
	c, err := Load(strings.NewReader(text), nil)
	if err != nil {
		t.Fatalf("template does not load: %v", err)
	}
	for _, g := range c.GridTopics() {
		line := g.Key + `: ""`
		if !strings.Contains(text, line) {
			t.Errorf("config-template.yaml lacks %s", line)
		}
		if g.Topic != "" {
			t.Errorf("%s defaults to %q, want empty (serving off)", g.Key, g.Topic)
		}
	}
	for key, def := range map[string]string{
		"GRID_ENERGY_UNIT":     "kWh",
		"GRID_POWER_INVERT":    "false",
		"GRID_TIMEOUT":         "90s",
		"GRID_UPDATE_INTERVAL": "10s",
	} {
		if !strings.Contains(text, "\n"+key+": "+def+" ") && !strings.Contains(text, "\n"+key+": "+def+"\n") {
			t.Errorf("config-template.yaml does not list %s with its default %s", key, def)
		}
	}
	if c.GridEnergyUnit != DefaultGridEnergyUnit || c.GridTimeout != DefaultGridTimeout || c.GridUpdateInterval != DefaultGridUpdateInterval {
		t.Errorf("template values drifted from the defaults: %q %s %s", c.GridEnergyUnit, c.GridTimeout, c.GridUpdateInterval)
	}
}
