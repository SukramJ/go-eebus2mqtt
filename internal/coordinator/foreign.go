// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package coordinator

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"time"

	"sukramj.dev/go-mqtt"

	"github.com/SukramJ/go-eebus2mqtt/internal/hass"
)

// Every device has an item `<name>/status/<ski>/online`: true while the bridge
// publishes it. Its Home Assistant entities are available only then. A device
// that goes while the bridge runs is cleared with it while HASS_ENABLE is on
// (retractBoxes). One that
// went while it was stopped has left topics that say true: the bridge's own
// old SKI after the import of a certificate, a box removed from the files.
// Those get `online` false, and nothing else of them is touched.

// onOnline takes the `online` items the broker holds.
func (c *Coordinator) onOnline(msg *mqtt.Message) {
	var st struct {
		Val bool `json:"val"`
	}
	if !msg.Retain || json.Unmarshal(msg.Payload, &st) != nil || !st.Val {
		return
	}
	ski, ok := hass.OnlineSKI(c.root, msg.Topic)
	if !ok || c.mine(ski) {
		return
	}
	c.foreignMu.Lock()
	c.foreign[ski] = true
	c.foreignMu.Unlock()
	c.Wake()
}

// mine reports whether ski is the bridge's own, the known box's or a trusted
// one's.
func (c *Coordinator) mine(ski string) bool {
	return strings.EqualFold(ski, c.own) || strings.EqualFold(ski, c.knownBox().SKI) ||
		slices.ContainsFunc(c.deps.TrustedBoxes(), func(s string) bool { return strings.EqualFold(s, ski) })
}

// publishForeign says that the foreign devices are not online; one the broker
// did not take is said again with the next snapshot.
func (c *Coordinator) publishForeign(ctx context.Context, now time.Time) {
	c.foreignMu.Lock()
	skis := slices.Sorted(maps.Keys(c.foreign))
	c.foreignMu.Unlock()
	for _, ski := range skis {
		if !c.mine(ski) && c.status(ctx, now, hass.OnlineTopic(c.root, ski), false) != nil {
			continue
		}
		c.foreignMu.Lock()
		delete(c.foreign, ski)
		c.foreignMu.Unlock()
	}
}
