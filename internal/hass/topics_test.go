// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package hass

import "testing"

// The topic golden of plan §6: the strings evcc.yaml and Home Assistant
// are configured with, written out so a change in go-hamqtt or here turns
// red.
func TestTopicGolden(t *testing.T) {
	t.Parallel()
	const own = "0123456789abcdef0123456789abcdef01234567"
	for _, tc := range []struct{ got, want string }{
		{StateTopic("eebus", own, GroupEVCCHEMS, "maxconsumptionpower"), "eebus/status/" + own + "/evcc/hems/maxconsumptionpower"},
		{StateTopic("eebus", own, GroupEVCCGrid, "power"), "eebus/status/" + own + "/evcc/grid/power"},
		{StateTopic("eebus", own, GroupLPC, "effective_limit"), "eebus/status/" + own + "/lpc/effective_limit"},
		{StateTopic("home/eebus", own, GroupCS, "heartbeat_ok"), "home/eebus/status/" + own + "/cs/heartbeat_ok"},
		{CommandTopic("eebus", own, GroupCS, "test_limit"), "eebus/set/" + own + "/cs/test_limit"},
		{CommandTopic("eebus", own, GroupCS, CmdTestLimitLPP), "eebus/set/" + own + "/cs/test_limit_lpp"},
		{StateTopic("eebus", own, GroupCS, KeyTestLimit), "eebus/status/" + own + "/cs/test_limit"},
		{StateTopic("eebus", own, GroupCS, KeyTestLimitLPP), "eebus/status/" + own + "/cs/test_limit_lpp"},
		{StatusPrefix("eebus", own), "eebus/status/" + own},
		{CommandFilter("eebus"), "eebus/set/+/+/+"},
		{ConnectedTopic("eebus"), "eebus/connected"},
	} {
		if tc.got != tc.want {
			t.Errorf("got %q, want %q", tc.got, tc.want)
		}
	}
}

// A segment that is not topic-safe is sanitised, never passed through.
func TestTopicSegmentsAreSafe(t *testing.T) {
	t.Parallel()
	if got := StateTopic("eebus", "a/b+#", GroupCS, "x"); got != "eebus/status/a_b__/cs/x" {
		t.Errorf("got %q", got)
	}
}
