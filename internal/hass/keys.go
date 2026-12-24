// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package hass

// Item keys of plan §6 (notes/2026-12-21-plan.md, "MQTT topics and Home
// Assistant entities"), spelled as that table spells them. The evcc keys
// live in internal/evcc.

// Keys under [GroupCS] of the bridge's own SKI.
const (
	KeyPaired                  = "paired"                    // bool, at least one trusted identity
	KeyHeartbeatOK             = "heartbeat_ok"              // bool, heartbeat seen within 120 s
	KeyHeartbeatLast           = "heartbeat_last"            // timestamp of the last heartbeat
	KeyFailsafeDurationMinimum = "failsafe_duration_minimum" // s
	KeyTestLimitActive         = "test_limit_active"         // bool, D8
	KeyTestLimit               = "test_limit"                // W, the LPC test limit in force, 0 = none (S7 D2)
	KeyTestLimitLPP            = "test_limit_lpp"            // W, the LPP test limit in force, 0 = none (S7 D2)
	KeyTrace                   = "trace"                     // bool, trace file on/off
	KeyLimitLogOK              = "limit_log_ok"              // bool, the limitation log can be written (S10 F4)
)

// Keys under [GroupLPC] and [GroupLPP] ("the same eight keys").
const (
	KeyState          = "state"           // enum of plan §4
	KeyEffectiveLimit = "effective_limit" // W, 0 = none
	KeyLimit          = "limit"           // W, as stored from the box
	KeyLimitActive    = "limit_active"    // bool
	KeyLimitUntil     = "limit_until"     // timestamp or empty
	KeyFailsafeLimit  = "failsafe_limit"  // W
	KeyNominalMax     = "nominal_max"     // W
	KeyLastVerdict    = "last_verdict"    // "ack" / "nack: <reason>"
)

// KeyReader is the second key under [GroupGCP] of the bridge's own SKI, next
// to [KeyState]: the grid meter the bridge serves to the box, only while
// serving is configured (S9b E10).
const KeyReader = "reader" // bool, the box announces that it reads MGCP

// KeyCurtailedPercent is the one key only [GroupLPP] carries (%).
const KeyCurtailedPercent = "curtailed_percent"

// Keys under [GroupDevice] of the box's SKI.
const (
	KeyConnected = "connected" // bool, SHIP connection up
	KeyBrand     = "brand"
	KeyModel     = "model"
	KeySerial    = "serial"
	KeyShipID    = "ship_id"
)

// Command keys under [GroupCS] ("<name>/set/<own>/cs/<key>").
const (
	CmdTrace        = "trace"          // true / false
	CmdTestLimit    = "test_limit"     // LPC, W, 0 clears; expires after TEST_LIMIT_TTL
	CmdTestLimitLPP = "test_limit_lpp" // LPP, positive feed-in W, 0 clears; same TTL
)

// UseCaseKeys are the eight keys of each use-case group, in publish order.
func UseCaseKeys() []string {
	return []string{
		KeyState, KeyEffectiveLimit, KeyLimit, KeyLimitActive,
		KeyLimitUntil, KeyFailsafeLimit, KeyNominalMax, KeyLastVerdict,
	}
}
