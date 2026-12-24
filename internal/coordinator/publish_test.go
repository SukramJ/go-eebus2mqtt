// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package coordinator

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/SukramJ/go-eebus2mqtt/internal/cs"
	"github.com/SukramJ/go-eebus2mqtt/internal/eebus"
	"github.com/SukramJ/go-eebus2mqtt/internal/hass"
	"github.com/SukramJ/go-eebus2mqtt/internal/limitlog"
)

// The served grid meter's status topics (notes/s9b-guard-spec.md §7, E10):
// `gcp/state` and `gcp/reader` under the bridge's own SKI, only while
// serving is configured.

// gcpLines are the publishes since the last call that name a gcp topic.
func gcpLines(f *fixture) string {
	var out strings.Builder
	for _, l := range f.broker.take() {
		if strings.Contains(l, "/gcp/") {
			out.WriteString(l + "\n")
		}
	}
	return out.String()
}

// TestGCPGolden steps the status of the served grid meter through "gcp off"
// (no GRID_POWER_TOPIC), "gcp waiting", "gcp live" and "gcp stale" and
// compares the gcp publishes with the gcp sections of testdata/topics.golden.
func TestGCPGolden(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	var out strings.Builder

	off := newFixture(t, "")
	off.src.set(initStatus(cs.LPC), initStatus(cs.LPP), eebus.BoxState{})
	off.src.setServe(eebus.GridServeStatus{State: eebus.GridServeLive, Reader: true}) // ignored while off
	off.c.PublishOnline(ctx)
	off.c.publishAll(ctx)
	out.WriteString("== gcp off\n" + gcpLines(off))

	f := newFixture(t, gridYAML)
	f.c.PublishOnline(ctx)
	f.broker.take()
	step := func(name string, st eebus.GridServeStatus) {
		f.src.setServe(st)
		f.c.publishAll(ctx)
		out.WriteString("== " + name + "\n" + gcpLines(f))
	}
	step("gcp waiting", eebus.GridServeStatus{State: eebus.GridServeWaiting})
	step("gcp live", eebus.GridServeStatus{State: eebus.GridServeLive, Reader: true})
	step("gcp stale", eebus.GridServeStatus{State: eebus.GridServeStale, Reader: true})

	checkGolden(t, goldenGCP, out.String())
	if strings.Contains(strings.SplitN(out.String(), "== gcp waiting", 2)[0], "/gcp/") {
		t.Error("serving off published a gcp topic")
	}
}

// TestOwnTopicsIncludeGCP: the command-overlap list names the two gcp
// topics.
func TestOwnTopicsIncludeGCP(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "")
	own := f.c.ownTopics()
	for _, k := range []string{hass.KeyState, hass.KeyReader} {
		if topic := f.topic(hass.GroupGCP, k); !slices.Contains(own, topic) {
			t.Errorf("ownTopics lacks %s", topic)
		}
	}
}

// cs/limit_log_ok follows the health of the limitation log (owner,
// 2026-12-22, F4) and is not published without one.
func TestLimitLogOKTopic(t *testing.T) {
	t.Parallel()
	t.Run("follows the health", func(t *testing.T) {
		t.Parallel()
		f := newFixture(t, "")
		f.run(t)
		topic := f.topic(hass.GroupCS, hass.KeyLimitLogOK)
		is := func(want bool) func() bool {
			return func() bool {
				v, ok := f.broker.val(topic)
				return ok && v == want
			}
		}
		eventually(t, "limit_log_ok true", is(true))
		f.limits.setHealth(limitlog.Health{Error: "disk full"})
		eventually(t, "limit_log_ok false", is(false))
		f.limits.setHealth(limitlog.Health{OK: true})
		eventually(t, "limit_log_ok true again", is(true))
	})
	t.Run("without a log", func(t *testing.T) {
		t.Parallel()
		f := newFixture(t, "")
		f.c.deps.LimitLog = nil
		f.c.publishAll(context.Background())
		if _, ok := f.broker.val(f.topic(hass.GroupCS, hass.KeyTrace)); !ok {
			t.Fatal("no snapshot published")
		}
		if v, ok := f.broker.val(f.topic(hass.GroupCS, hass.KeyLimitLogOK)); ok {
			t.Errorf("limit_log_ok = %v, want not published", v)
		}
	})
}
