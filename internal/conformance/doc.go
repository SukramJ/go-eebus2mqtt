// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

// Package conformance holds the catalog of the EEBus test ids for the roles
// the bridge takes and the gate that binds every id to a test that ran
// (notes/s11-guard-spec.md §2, §3; notes/s11-transport-ids.md §8, §9). It has
// tests only. The gate proves coverage of the ids, not conformance: that
// takes a run of an official tester.
package conformance
