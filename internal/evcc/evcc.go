// SPDX-License-Identifier: MIT
// Copyright (C) 2026 SukramJ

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

// GridKeys are the keys under evcc/grid that evcc's custom grid meter
// reads (plan §6). They carry MGCP data and are published from S9 on;
// until then docs/evcc.md names them and nothing publishes them.
func GridKeys() []string {
	return []string{
		"power", "energy", "returnenergy",
		"current_l1", "current_l2", "current_l3",
		"voltage_l1", "voltage_l2", "voltage_l3",
		"power_l1", "power_l2", "power_l3",
	}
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
