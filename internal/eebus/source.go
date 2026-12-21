// SPDX-License-Identifier: MIT
// Copyright (C) 2026 SukramJ

package eebus

import (
	"time"

	"github.com/SukramJ/go-eebus2mqtt/internal/cs"
)

// BoxState is what the coordinator learns about the connected control box
// (notes/s5-s6-guard-spec.md §4).
type BoxState struct {
	Connected bool
	SKI       string   // 40 hex, lower case; empty until a box is paired
	UseCases  []string // use cases the box announced, e.g. "limitationOfPowerConsumption"
	Brand     string   // as announced, if it does
	Model     string
	Serial    string
	ShipID    string
}

// VerdictRecord is one answer to a limit write, for the limitation log.
type VerdictRecord struct {
	Kind    cs.Kind
	At      time.Time
	Verdict cs.Verdict
	Limit   cs.Limit // as written by the box, positive watts for LPP
}
