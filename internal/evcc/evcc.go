// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

// Package evcc derives the values evcc's `hems: type: custom` (and the
// `relay` alternative) reads from this bridge (plan §5):
//
//	<name>/status/<own ski>/evcc/hems/<key>   {"val": …}  (evcc: `jq: .val`)
//
// The package is pure: it maps the effective limits of internal/cs onto
// evcc's keys. The coordinator owns the I/O, including the guard
// connections whose Last Will carries [Failsafe].
package evcc

import (
	"math"

	"github.com/SukramJ/go-eebus2mqtt/internal/cs"
)

// Status keys under evcc/hems (plan §5).
const (
	KeyMaxConsumptionPower = "maxconsumptionpower" // W, 0 = no limit
	KeyCurtailedPercent    = "curtailedpercent"    // 0…100, only with a nominal max
	KeyLimit               = "limit"               // bool, the relay alternative
)

// HEMSKeys lists the keys Derive can return, in publish order.
func HEMSKeys() []string {
	return []string{KeyMaxConsumptionPower, KeyCurtailedPercent, KeyLimit}
}

// NotAvailable is the payload of an evcc/grid key whose value turned
// invalid or whose box went away (notes/s9-guard-spec.md §6 D2). evcc maps
// it to api.ErrNotAvailable before its jq pipeline runs (evcc f8b532c8a:
// plugin/mqtt_handler.go:28-30, plugin/helper.go:23-33).
const NotAvailable = "ErrNotAvailable"

// GridKeys are the keys under evcc/grid that evcc's custom grid meter
// reads (plan §6), in publish order. There is no power per phase: MGCP has
// none, and MPC measures a monitored unit, not the grid (D3).
func GridKeys() []string {
	return []string{
		"power", "energy", "returnenergy",
		"current_l1", "current_l2", "current_l3",
		"voltage_l1", "voltage_l2", "voltage_l3",
	}
}

// Grid maps the valid raw MGCP values (key → value as sent, see
// internal/eebus grid keys) onto evcc's grid meter keys:
//
//   - power: W as sent, positive = import ([MGCP-001], MGCP TS V1.0.0 §2.6.1,
//     our reading);
//   - energy: consumed energy, Wh ÷ 1000 → kWh (plan §10);
//   - returnenergy: the magnitude of the feed-in energy, Wh ÷ 1000; the wire
//     value is negative, a positive one is taken by magnitude too (D7);
//   - currents and voltages per phase as sent.
//
// A key without a valid raw value is absent.
func Grid(raw map[string]float64) map[string]float64 {
	out := make(map[string]float64, len(raw))
	for _, k := range []string{"power", "current_l1", "current_l2", "current_l3", "voltage_l1", "voltage_l2", "voltage_l3"} {
		if v, ok := raw[k]; ok {
			out[k] = v
		}
	}
	if v, ok := raw["energy_consumed"]; ok {
		out["energy"] = v / 1000
	}
	if v, ok := raw["energy_feed_in"]; ok {
		out["returnenergy"] = math.Abs(v) / 1000
	}
	return out
}

// Derive computes the evcc values from the effective LPC and LPP limits
// (cs.Status.Effective: the failsafe limit in init and failsafe, the box's
// limit when limited, none when unlimited, a stricter test limit on top —
// cs owns all of it). productionNominalMax is PRODUCTION_NOMINAL_MAX in W;
// without it curtailedpercent is left out (evcc makes no statement either,
// hems/eebus/eebus.go:592-595 at f8b532c8a).
func Derive(lpc, lpp cs.Effective, productionNominalMax float64) map[string]any {
	out := map[string]any{
		KeyMaxConsumptionPower: 0.0,
		KeyLimit:               lpc.Active,
	}
	if lpc.Active {
		out[KeyMaxConsumptionPower] = lpc.Value
	}
	if productionNominalMax > 0 {
		percent := 100
		if lpp.Active {
			// evcc's formula, eebus.go:597-601: truncated, capped at 100
			// (the box may state a limit above the nominal power).
			percent = min(int(lpp.Value/productionNominalMax*100), 100)
		}
		out[KeyCurtailedPercent] = percent
	}
	return out
}

// Failsafe is what evcc must read when the bridge is gone: Derive over the
// failsafe limits (plan §5, "bridge killed": as failsafe). It is the
// payload of the guard connections' Last Wills and of the graceful stop.
// production nil means no failsafe feed-in limit is configured.
func Failsafe(consumption float64, production *float64, productionNominalMax float64) map[string]any {
	lpp := cs.Effective{}
	if production != nil {
		lpp = cs.Effective{Active: true, Value: *production}
	}
	return Derive(cs.Effective{Active: true, Value: consumption}, lpp, productionNominalMax)
}
