// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package coordinator

import (
	"context"
	"fmt"
	"math"
	"strings"
	"testing"

	mqtt "sukramj.dev/go-mqtt"

	"sukramj.dev/go-hamqtt/publisher"

	"github.com/SukramJ/go-eebus2mqtt/internal/eebus"
	"github.com/SukramJ/go-eebus2mqtt/internal/hass"
)

// FuzzSetPayload: whatever arrives on a command topic calls at most what
// the topic is for: a test limit only with a finite power above 0, its
// clearing only for a 0, the trace switch only for a boolean.
func FuzzSetPayload(f *testing.F) {
	for _, s := range []string{
		"4200", "0", "-1", "1e400", "NaN", "Inf", `{"val":null}`, `{"val":"4200"}`, `{"val":4200}`, `{"val":-0}`,
		"[1]", "", "0x10", "1_000", "true", "off", `{"val":true}`, "1e-400",
	} {
		for cmd := range byte(3) {
			f.Add(cmd, []byte(s))
		}
	}
	f.Fuzz(func(t *testing.T, cmd byte, payload []byte) {
		fx := newFixture(t, "")
		key := []string{hass.CmdTrace, hass.CmdTestLimit, hass.CmdTestLimitLPP}[cmd%3]
		v, err := publisher.ParseSet(payload)
		if err != nil {
			return // the runtime hands no such payload over
		}
		fx.c.onSet(context.Background(), publisher.Command{
			Topic: "eebus/set/" + ownSKI + "/cs/" + key, Payload: payload,
			Wildcards: []string{ownSKI, hass.GroupCS[0], key},
		}, v)
		calls := fx.src.takeCalls()
		fx.trace.mu.Lock()
		switched := len(fx.trace.sources)
		fx.trace.mu.Unlock()

		if key == hass.CmdTrace {
			_, err := v.Bool()
			if len(calls) != 0 || switched > 1 || (switched == 1) != (err == nil) {
				t.Fatalf("%q on %s: calls %v, %d switches, boolean: %v", payload, key, calls, switched, err)
			}
			return
		}
		kind := "lpc"
		if key == hass.CmdTestLimitLPP {
			kind = "lpp"
		}
		if switched != 0 || len(calls) > 1 {
			t.Fatalf("%q on %s: calls %v, %d switches", payload, key, calls, switched)
		}
		if len(calls) == 0 {
			return
		}
		w, err := v.Number(-math.MaxFloat64, math.MaxFloat64, 0)
		if err != nil {
			t.Fatalf("%q is no number (%v) and called %v", payload, err, calls)
		}
		if calls[0] == "clear "+kind {
			if w != 0 {
				t.Fatalf("%q cleared the test limit", payload)
			}
			return
		}
		var got float64
		if _, err := fmt.Sscanf(calls[0], "set "+kind+" %g", &got); err != nil {
			t.Fatalf("%q on %s called %q", payload, key, calls[0])
		}
		if !(got > 0) || math.IsInf(got, 0) {
			t.Fatalf("%q set a test limit of %v W", payload, got)
		}
	})
}

// FuzzGridMeterPayload: whatever a meter topic delivers feeds at most one
// value, and only one that can be stated to the box; the feed-in energy is
// never positive.
func FuzzGridMeterPayload(f *testing.F) {
	for _, s := range []string{
		"1234.5", "-1234.5", "0", "-0", "", "unavailable", "NaN", "Inf", "1e306", "1e17", "9.3e14", "true",
		`{"val":12}`, `{"val":null}`, "[1]", " 7 ",
	} {
		f.Add([]byte(s), false, byte(0))
		f.Add([]byte(s), true, byte(2))
	}
	f.Fuzz(func(t *testing.T, payload []byte, retain bool, input byte) {
		fx := newFixture(t, gridYAML)
		inputs := gridInputs(fx.cfg)
		in := inputs[int(input)%len(inputs)]
		fx.c.gridMeterHandler(in)(&mqtt.Message{Topic: in.topic, Payload: payload, Retain: retain})
		fed := fx.src.takeFed()
		if len(fed) == 0 {
			return
		}
		if len(fed) > 1 || !strings.HasPrefix(fed[0], in.key+" ") {
			t.Fatalf("%q on %s fed %v", payload, in.key, fed)
		}
		var v float64
		var live bool
		if _, err := fmt.Sscanf(strings.TrimPrefix(fed[0], in.key+" "), "%g live=%t", &v, &live); err != nil {
			t.Fatalf("%q: %v", fed[0], err)
		}
		// 2^63/10^4, above which the wire's scaled number overflows
		// (spine-go v0.8.0: model/commondatatypes_additions.go:357-383)
		if !(math.Abs(v) < math.Ldexp(1, 63)/1e4) {
			t.Fatalf("%q fed %v", payload, v)
		}
		if in.key == eebus.MeterEnergyFeedIn && v > 0 {
			t.Fatalf("%q fed a feed-in energy of %v Wh", payload, v)
		}
		if live == retain {
			t.Fatalf("retain %t fed live %t", retain, live)
		}
	})
}
