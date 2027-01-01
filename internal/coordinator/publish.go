// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package coordinator

import (
	"context"
	"log/slog"
	"slices"
	"time"

	"sukramj.dev/go-hamqtt/discovery"
	"sukramj.dev/go-hamqtt/publisher"

	"github.com/SukramJ/go-eebus2mqtt/internal/cs"
	"github.com/SukramJ/go-eebus2mqtt/internal/evcc"
	"github.com/SukramJ/go-eebus2mqtt/internal/hass"
)

// publishAll publishes one snapshot of every status item. The state plane
// deduplicates on the value, so an unchanged item costs nothing on the wire
// (go-keba2mqtt: internal/coordinator/poll.go).
func (c *Coordinator) publishAll(ctx context.Context) {
	c.pubMu.Lock()
	defer c.pubMu.Unlock()
	if c.stopped {
		return
	}
	now := c.deps.Now()
	src := c.deps.Source
	lpc, lpp, box := src.Status(cs.LPC), src.Status(cs.LPP), c.knownBox()

	level := discovery.ConnectedBroker
	if box.Connected {
		level = discovery.ConnectedOperational
	}
	if _, err := c.ha().SetConnected(ctx, level); err != nil {
		c.log.Log(ctx, c.sendLevel(), "coordinator.connected_failed", slog.Int("level", level), slog.String("err", err.Error()))
	}

	paired := box.SKI != ""
	if c.deps.Paired != nil {
		paired = c.deps.Paired()
	}
	_ = c.status(ctx, now, hass.OnlineTopic(c.root, c.own), true)
	if ski := c.shownBox(box.SKI); ski != "" {
		_ = c.status(ctx, now, hass.OnlineTopic(c.root, ski), true)
	}
	c.publishForeign(ctx, now)
	for _, it := range c.csItems(now, lpc, lpp, paired) {
		_ = c.status(ctx, now, hass.StateTopic(c.root, c.own, hass.GroupCS, it.key), it.val)
	}
	for _, st := range []*cs.Status{&lpc, &lpp} {
		group := hass.GroupLPC
		if st.Kind == cs.LPP {
			group = hass.GroupLPP
		}
		for _, it := range c.useCaseItems(st, &lpc, &lpp) {
			_ = c.status(ctx, now, hass.StateTopic(c.root, c.own, group, it.key), it.val)
		}
	}
	if box.SKI != "" {
		for _, it := range []item{
			{hass.KeyConnected, box.Connected},
			{hass.KeyBrand, box.Brand},
			{hass.KeyModel, box.Model},
			{hass.KeySerial, box.Serial},
			{hass.KeyShipID, box.ShipID},
		} {
			// "as announced by the box, if it does": an empty string is not
			// announced.
			if s, ok := it.val.(string); ok && s == "" {
				continue
			}
			_ = c.status(ctx, now, hass.StateTopic(c.root, box.SKI, hass.GroupDevice, it.key), it.val)
		}
	}
	c.publishGrid(ctx, now, box, src.Grid())
	if c.deps.Cfg.GridServing() {
		s := src.GridServe()
		_ = c.status(ctx, now, hass.StateTopic(c.root, c.own, hass.GroupGCP, hass.KeyState), string(s.State))
		_ = c.status(ctx, now, hass.StateTopic(c.root, c.own, hass.GroupGCP, hass.KeyReader), s.Reader)
	}
	// The evcc profile is always on: its topics exist from the first start.
	row := evcc.Derive(lpc.Effective, lpp.Effective, c.deps.Cfg.ProductionNominalMax)
	for _, k := range hemsOrder(row) {
		_ = c.status(ctx, now, hass.StateTopic(c.root, c.own, hass.GroupEVCCHEMS, k), row[k])
	}
	if c.deps.Guards != nil {
		fs := c.failsafeRow(lpc, lpp)
		wills := make(map[string]any, len(fs))
		for k, v := range fs {
			wills[hass.StateTopic(c.root, c.own, hass.GroupEVCCHEMS, k)] = v
		}
		c.deps.Guards.Hold(wills)
	}
}

type item struct {
	key string
	val any
}

// csItems are the items of the cs group.
func (c *Coordinator) csItems(now time.Time, lpc, lpp cs.Status, paired bool) []item {
	// Both use cases share the one heartbeat and the failsafe duration
	// minimum (cs.Status of either carries the machine's values).
	hb := lpc.Heartbeat
	out := []item{
		// eebus.BoxState.SKI is "empty until a box is paired" (source.go).
		{hass.KeyPaired, paired},
		{hass.KeyHeartbeatOK, !hb.IsZero() && now.Sub(hb) < cs.HeartbeatTimeout},
		{hass.KeyHeartbeatLast, timestamp(hb)},
		{hass.KeyFailsafeDurationMinimum, lpc.Duration.Seconds()},
		{hass.KeyTestLimitActive, lpc.TestLimit != nil || lpp.TestLimit != nil},
		// The state of the two HA number entities: W, 0 = none.
		{hass.KeyTestLimit, testLimit(lpc)},
		{hass.KeyTestLimitLPP, testLimit(lpp)},
		{hass.KeyTrace, c.deps.Trace != nil && c.deps.Trace.Enabled()},
	}
	if c.deps.LimitLog != nil {
		out = append(out, item{hass.KeyLimitLogOK, c.deps.LimitLog.Health().OK})
	}
	return out
}

// testLimit is the test limit in force, 0 without one.
func testLimit(st cs.Status) float64 {
	if st.TestLimit == nil {
		return 0
	}
	return *st.TestLimit
}

// useCaseItems are the eight items of one use case, plus curtailed_percent
// for LPP. Feed-in values are positive watts, as cs keeps them.
func (c *Coordinator) useCaseItems(st, lpc, lpp *cs.Status) []item {
	effective := 0.0
	if st.Effective.Active {
		effective = st.Effective.Value
	}
	nominal := c.deps.Cfg.ContractualConsumptionNominalMax
	if st.Kind == cs.LPP {
		nominal = c.deps.Cfg.ProductionNominalMax
	}
	out := []item{
		{hass.KeyState, string(st.State)},
		{hass.KeyEffectiveLimit, effective},
		{hass.KeyLimit, st.Stored.Value},
		{hass.KeyLimitActive, st.Stored.Active},
		{hass.KeyLimitUntil, timestamp(st.Until)},
	}
	if st.Failsafe != nil {
		out = append(out, item{hass.KeyFailsafeLimit, *st.Failsafe})
	}
	out = append(out, item{hass.KeyNominalMax, nominal})
	if v := st.LastVerdict; v != nil {
		verdict := "ack"
		if !v.Accept {
			verdict = "nack: " + v.Reason
		}
		out = append(out, item{hass.KeyLastVerdict, verdict})
	}
	if st.Kind == cs.LPP {
		// The same figure evcc reads as curtailedpercent; without a
		// nominal max there is none (evcc.Derive).
		if p, ok := evcc.Derive(lpc.Effective, lpp.Effective, c.deps.Cfg.ProductionNominalMax)[evcc.KeyCurtailedPercent]; ok {
			out = append(out, item{hass.KeyCurtailedPercent, p})
		}
	}
	return out
}

// failsafeRow is what evcc must read when the bridge is gone: the
// failsafe values in force (configured or written by the box).
func (c *Coordinator) failsafeRow(lpc, lpp cs.Status) map[string]any {
	consumption := c.deps.Cfg.FailsafeConsumptionActivePowerLimit
	if lpc.Failsafe != nil {
		consumption = *lpc.Failsafe
	}
	return evcc.Failsafe(consumption, lpp.Failsafe, c.deps.Cfg.ProductionNominalMax)
}

// hemsOrder is the publish order of a derived row.
func hemsOrder(row map[string]any) []string {
	return slices.DeleteFunc(evcc.HEMSKeys(), func(k string) bool {
		_, ok := row[k]
		return !ok
	})
}

// status publishes one item; failures are logged and the next snapshot
// or republish sends it again.
func (c *Coordinator) status(ctx context.Context, now time.Time, topic string, val any) error {
	_, err := c.deps.StatePlane.PublishStatus(ctx, topic, publisher.Observation{Value: val, At: now})
	if err != nil {
		c.log.Log(ctx, c.sendLevel(), "coordinator.publish_failed", slog.String("topic", topic), slog.String("err", err.Error()))
	}
	return err
}

// timestamp renders an instant as RFC 3339 in UTC, the zero time as "".
func timestamp(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

// ownTopics lists every status topic under the bridge's own SKI this
// daemon can publish, for the command-overlap check.
func (c *Coordinator) ownTopics() []string {
	out := make([]string, 0, 32)
	out = append(out, hass.OnlineTopic(c.root, c.own))
	for _, k := range []string{
		hass.KeyPaired, hass.KeyHeartbeatOK, hass.KeyHeartbeatLast,
		hass.KeyFailsafeDurationMinimum, hass.KeyTestLimitActive,
		hass.KeyTestLimit, hass.KeyTestLimitLPP, hass.KeyTrace, hass.KeyLimitLogOK,
	} {
		out = append(out, hass.StateTopic(c.root, c.own, hass.GroupCS, k))
	}
	for _, g := range [][]string{hass.GroupLPC, hass.GroupLPP} {
		for _, k := range hass.UseCaseKeys() {
			out = append(out, hass.StateTopic(c.root, c.own, g, k))
		}
	}
	out = append(out, hass.StateTopic(c.root, c.own, hass.GroupLPP, hass.KeyCurtailedPercent))
	for _, k := range evcc.HEMSKeys() {
		out = append(out, hass.StateTopic(c.root, c.own, hass.GroupEVCCHEMS, k))
	}
	for _, k := range evcc.GridKeys() {
		out = append(out, hass.StateTopic(c.root, c.own, hass.GroupEVCCGrid, k))
	}
	for _, k := range []string{hass.KeyState, hass.KeyReader} {
		out = append(out, hass.StateTopic(c.root, c.own, hass.GroupGCP, k))
	}
	return out
}
