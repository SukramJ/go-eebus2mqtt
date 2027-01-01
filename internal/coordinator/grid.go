// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package coordinator

import (
	"context"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/SukramJ/go-eebus2mqtt/internal/eebus"
	"github.com/SukramJ/go-eebus2mqtt/internal/evcc"
	"github.com/SukramJ/go-eebus2mqtt/internal/hass"
)

// gridState is what the grid publisher has put on the broker; it is
// guarded by pubMu.
type gridState struct {
	ski  string          // the box the raw topics were published under
	raw  map[string]bool // raw keys with a retained value
	evcc map[string]bool // evcc/grid keys published at least once
}

// publishGrid publishes the box's grid connection point:
//
//   - a valid value: `<box>/grid/<key>` as sent and the derived
//     `<own>/evcc/grid/<key>`;
//   - a value that turns invalid, or goes away with its box: the raw topic
//     is cleared, and an evcc key that was published carries
//     evcc.NotAvailable;
//   - a key never received has no topic.
//
// Another box, or the removal of the trust (knownBox), evicts what was
// published for the old one, the evcc keys included (they are not under the
// box prefix).
func (c *Coordinator) publishGrid(ctx context.Context, now time.Time, box eebus.BoxState, g eebus.Grid) {
	st := &c.grid
	if st.ski != "" && st.ski != box.SKI && !c.evictGrid(ctx) {
		return // the old box's values first; tried again with the next snapshot
	}
	if box.SKI == "" {
		return
	}
	st.ski = box.SKI
	if st.raw == nil {
		st.raw, st.evcc = map[string]bool{}, map[string]bool{}
	}

	valid := make(map[string]float64, len(g))
	for _, k := range slices.Sorted(mapsKeys(g)) {
		v := g[k]
		topic := hass.StateTopic(c.root, box.SKI, hass.GroupGrid, k)
		switch {
		case v.Valid:
			valid[k] = v.Value
			_ = c.status(ctx, now, topic, v.Value)
			st.raw[k] = true
		case st.raw[k] && c.evict(ctx, topic):
			delete(st.raw, k)
		}
	}
	// keys gone from the snapshot: disconnect, or no longer offered
	for _, k := range slices.Sorted(mapsKeys(st.raw)) {
		if _, ok := g[k]; !ok && c.evict(ctx, hass.StateTopic(c.root, box.SKI, hass.GroupGrid, k)) {
			delete(st.raw, k)
		}
	}

	derived := evcc.Grid(valid)
	for _, k := range evcc.GridKeys() {
		topic := hass.StateTopic(c.root, c.own, hass.GroupEVCCGrid, k)
		if v, ok := derived[k]; ok {
			_ = c.status(ctx, now, topic, v)
			st.evcc[k] = true
			continue
		}
		if st.evcc[k] {
			c.notAvailable(ctx, topic)
		}
	}
}

// knownBox is the source's box. The source keeps a disconnected box; one
// whose trust was removed is gone.
func (c *Coordinator) knownBox() eebus.BoxState {
	box := c.deps.Source.Box()
	if box.Connected || c.deps.TrustedBoxes == nil {
		return box
	}
	if slices.ContainsFunc(c.deps.TrustedBoxes(), func(ski string) bool { return strings.EqualFold(ski, box.SKI) }) {
		return box
	}
	return eebus.BoxState{}
}

// gridOffline marks every published evcc/grid key not available; the
// graceful stop calls it, so evcc does not keep the last grid values.
func (c *Coordinator) gridOffline(ctx context.Context) {
	for _, k := range evcc.GridKeys() {
		if c.grid.evcc[k] {
			c.notAvailable(ctx, hass.StateTopic(c.root, c.own, hass.GroupEVCCGrid, k))
		}
	}
}

// evictGrid clears every grid topic of the current box and the evcc keys, and
// reports whether all are cleared; the rest stays in the state.
func (c *Coordinator) evictGrid(ctx context.Context) bool {
	st := &c.grid
	for _, k := range slices.Sorted(mapsKeys(st.raw)) {
		if c.evict(ctx, hass.StateTopic(c.root, st.ski, hass.GroupGrid, k)) {
			delete(st.raw, k)
		}
	}
	for _, k := range evcc.GridKeys() {
		if st.evcc[k] && c.evict(ctx, hass.StateTopic(c.root, c.own, hass.GroupEVCCGrid, k)) {
			delete(st.evcc, k)
		}
	}
	if len(st.raw)+len(st.evcc) > 0 {
		return false
	}
	*st = gridState{}
	return true
}

// evict clears one topic and reports whether the broker took it.
func (c *Coordinator) evict(ctx context.Context, topic string) bool {
	err := c.deps.StatePlane.Evict(ctx, topic)
	if err != nil {
		c.log.Log(ctx, c.sendLevel(), "coordinator.state_evict", slog.String("topic", topic), slog.String("err", err.Error()))
	}
	return err == nil
}

func (c *Coordinator) notAvailable(ctx context.Context, topic string) {
	if _, err := c.deps.StatePlane.Publish(ctx, topic, []byte(evcc.NotAvailable)); err != nil {
		c.log.Log(ctx, c.sendLevel(), "coordinator.publish_failed", slog.String("topic", topic), slog.String("err", err.Error()))
	}
}

func mapsKeys[V any](m map[string]V) func(func(string) bool) {
	return func(yield func(string) bool) {
		for k := range m {
			if !yield(k) {
				return
			}
		}
	}
}
