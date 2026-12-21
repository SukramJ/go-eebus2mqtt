// SPDX-License-Identifier: MIT
// Copyright (C) 2026 SukramJ

package coordinator

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/SukramJ/go-eebus2mqtt/internal/cs"
	"github.com/SukramJ/go-eebus2mqtt/internal/eebus"
	"github.com/SukramJ/go-eebus2mqtt/internal/hass"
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
