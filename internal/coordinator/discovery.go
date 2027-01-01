// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package coordinator

import (
	"context"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"time"

	"sukramj.dev/go-hamqtt/discovery"
	"sukramj.dev/go-hamqtt/publisher"
	"sukramj.dev/go-mqtt"

	"github.com/SukramJ/go-eebus2mqtt/internal/hass"
	"github.com/SukramJ/go-eebus2mqtt/internal/version"
)

// Home Assistant discovery is published as in go-keba2mqtt's
// internal/coordinator/coordinator.go: the birth subscription, the grace wait,
// the documents built and published through Runtime.PublishBundle, and a
// republisher that sends them again whenever discoverySent was cleared. All of
// it runs on one goroutine (discoveryLoop), so the document state below needs
// no lock.

// discoveryTick is the republisher's period. A var so tests can shorten it.
var discoveryTick = 5 * time.Second

// boxDocument is the box's retained document as last built.
type boxDocument struct {
	info   hass.BoxInfo
	topic  string
	bundle *discovery.Bundle
}

// bridgeInfo is the bridge as the hass package wants it.
func (c *Coordinator) bridgeInfo() hass.BridgeInfo {
	cfg := c.deps.Cfg
	// The eeBUS service states DEVICE_SERIAL, else the SHIP id
	// (cmd/eebus2mqtt/source.go).
	serial := cfg.DeviceSerial
	if serial == "" {
		serial = c.deps.ShipID
	}
	if serial == "" {
		serial = cfg.ShipID
	}
	return hass.BridgeInfo{
		SKI: c.own, Vendor: cfg.DeviceVendor, Brand: cfg.DeviceBrand, Model: cfg.DeviceModel,
		Serial: serial, SW: version.Version,
		ConsumptionNominalMax: cfg.ContractualConsumptionNominalMax,
		ProductionNominalMax:  cfg.ProductionNominalMax,
		GridServing:           cfg.GridServing(),
	}
}

// wantBox is the box the document should describe: the linked box, else the
// first trusted SKI. The box's Home Assistant device appears once a box SKI is
// trusted, configured or paired. Brand, model and serial are only the linked
// box's.
func (c *Coordinator) wantBox() hass.BoxInfo {
	box := c.knownBox()
	if box.SKI != "" {
		var offered []string
		// A disconnect empties the offer and a reconnect rebuilds it piece
		// by piece; what the same box offered before stays, so its entities
		// do not come and go.
		if c.box != nil && c.box.info.SKI == box.SKI && c.box.info.Grid != "" {
			offered = strings.Split(c.box.info.Grid, ",")
		}
		for k, v := range c.deps.Source.Grid() {
			if v.Offered && !slices.Contains(offered, k) {
				offered = append(offered, k)
			}
		}
		slices.Sort(offered)
		return hass.BoxInfo{SKI: box.SKI, Brand: box.Brand, Model: box.Model, Serial: box.Serial, Grid: strings.Join(offered, ",")}
	}
	return hass.BoxInfo{SKI: c.shownBox("")}
}

// shownBox is the SKI of the box the topics and the document are about: the
// linked one, else the first trusted one, "" without any.
func (c *Coordinator) shownBox(linked string) string {
	if linked != "" || c.deps.TrustedBoxes == nil {
		return linked
	}
	for _, ski := range c.deps.TrustedBoxes() {
		if ski != "" {
			return ski
		}
	}
	return ""
}

// discoveryLoop waits HASS_BIRTH_GRACETIME so a Home Assistant starting
// alongside sees the documents, builds the bridge document, and then keeps
// both documents current: on every change signal and every tick it follows the
// box, and it republishes whenever discoverySent was cleared.
func (c *Coordinator) discoveryLoop(ctx context.Context) error {
	grace := c.deps.Cfg.HASSBirthGracetimeDuration()
	c.log.Info("coordinator.hass_birth_wait", slog.Duration("for", grace))
	select {
	case <-ctx.Done():
		return nil
	case <-time.After(grace):
	}
	c.buildBridge()
	for {
		c.syncBox(ctx)
		if c.birthSeen.Swap(false) {
			// A birth: Runtime.Republish re-sends the declared documents
			// past the dedup gate, which PublishBundle of an unchanged
			// document keeps closed (go-hamqtt v0.45.0:
			// publisher/publisher.go:874-883, :1833-1845 at v0.45.0).
			if n, err := c.ha().Republish(ctx); err != nil {
				c.log.Log(ctx, c.sendLevel(), "coordinator.discovery_republish", slog.Int("sent", n), slog.String("err", err.Error()))
			}
		}
		if !c.discoverySent.Load() {
			c.publishDiscovery(ctx)
		}
		select {
		case <-ctx.Done():
			return nil
		case <-c.discWake:
		case <-time.After(discoveryTick):
		}
	}
}

// wakeDiscovery signals the discovery loop; it never blocks.
func (c *Coordinator) wakeDiscovery() {
	select {
	case c.discWake <- struct{}{}:
	default:
	}
}

// buildBridge renders the bridge document. A document that does not
// render is withheld and logged; the failure is deterministic.
func (c *Coordinator) buildBridge() {
	cfg := c.deps.Cfg
	b, err := hass.RenderBridge(c.root, cfg.Language, c.bridgeInfo(), hass.Origin(version.Version))
	if err != nil {
		c.log.Error("coordinator.discovery_bundle_render", slog.String("device", c.own), slog.String("err", err.Error()))
		return
	}
	if !c.contained(b) {
		return
	}
	c.bridgeBundle = b
	c.discoverySent.Store(false)
	c.log.Info("coordinator.discovery_bundle_built",
		slog.String("topic", hass.BundleConfigTopic(cfg.HASSBaseTopic, hass.BridgeDevice(c.bridgeInfo()))),
		slog.Int("components", len(b.Components)))
}

// contained logs what discovery.Contain withholds and reports whether the
// document can be published at all.
func (c *Coordinator) contained(b *discovery.Bundle) bool {
	res := discovery.Contain(b, discovery.ContainOptions{})
	if err := res.Err(); err != nil {
		c.log.Error("coordinator.discovery_bundle_invalid", slog.String("node", b.NodeID), slog.String("err", err.Error()))
		return false
	}
	for _, key := range slices.Sorted(maps.Keys(res.Withheld)) {
		c.log.Error("coordinator.discovery_component_withheld", slog.String("node", b.NodeID), slog.String("component", key))
	}
	return true
}

// syncBox follows the box: a new or changed box gets its document, a box
// that went away or was replaced has its document retracted and its
// status items evicted (Runtime.Retract, go-hamqtt v0.45.0
// publisher/publisher.go:1682; StatePublisher.EvictPrefix,
// publisher/state.go:799). A disconnect retracts nothing: `connected`
// goes false.
func (c *Coordinator) syncBox(ctx context.Context) {
	want := c.wantBox()
	if c.box != nil && c.box.info.SKI != want.SKI {
		c.retracting[c.box.info.SKI] = c.box.topic
		c.box = nil
	}
	delete(c.retracting, want.SKI) // it is back, and is published again below
	c.retractBoxes(ctx)
	if c.box != nil && c.box.info == want {
		return
	}
	if want.SKI == "" {
		return
	}
	cfg := c.deps.Cfg
	b, err := hass.RenderBox(c.root, cfg.Language, c.bridgeInfo(), want, hass.Origin(version.Version))
	if err != nil {
		c.log.Error("coordinator.discovery_bundle_render", slog.String("device", want.SKI), slog.String("err", err.Error()))
		return
	}
	if !c.contained(b) {
		return
	}
	topic := hass.BundleConfigTopic(cfg.HASSBaseTopic, hass.BoxDevice(hass.BridgeDevice(c.bridgeInfo()), want))
	c.box = &boxDocument{info: want, topic: topic, bundle: b}
	c.discoverySent.Store(false)
	c.log.Info("coordinator.discovery_bundle_built", slog.String("topic", topic), slog.Int("components", len(b.Components)))
}

// retractBoxes clears the document and the topics of the boxes that are gone.
// What the broker does not take is tried again on every round.
func (c *Coordinator) retractBoxes(ctx context.Context) {
	for _, ski := range slices.Sorted(maps.Keys(c.retracting)) {
		topic, prefix := c.retracting[ski], hass.StatusPrefix(c.root, ski)
		n, err := c.deps.StatePlane.EvictPrefix(ctx, prefix)
		if err != nil {
			c.log.Log(ctx, c.sendLevel(), "coordinator.state_evict", slog.String("prefix", prefix), slog.Int("cleared", n), slog.String("err", err.Error()))
		}
		if rerr := c.ha().Retract(ctx, topic); rerr != nil {
			c.log.Log(ctx, c.sendLevel(), "coordinator.discovery_retract", slog.String("topic", topic), slog.String("err", rerr.Error()))
			continue
		}
		if err != nil {
			continue
		}
		delete(c.retracting, ski)
		c.log.Info("coordinator.discovery_box_retracted", slog.String("ski", ski))
	}
}

// publishDiscovery writes the retained documents. A birth or reconnect
// that arrives mid-publish leaves discoverySent false, so the next round
// sends them again.
func (c *Coordinator) publishDiscovery(ctx context.Context) {
	gen := c.discoveryGen.Load()
	ok := true
	for _, b := range []*discovery.Bundle{c.bridgeBundle, c.boxBundle()} {
		if b == nil {
			continue
		}
		written, err := c.ha().PublishBundle(ctx, b)
		if err != nil {
			c.log.Log(ctx, c.sendLevel(), "coordinator.discovery_publish", slog.String("node", b.NodeID), slog.String("err", err.Error()))
			ok = false
			continue
		}
		c.log.Info("coordinator.discovery_sent", slog.String("node", b.NodeID),
			slog.Int("entities", len(b.Components)), slog.Bool("written", written))
	}
	c.discoverySent.Store(ok && c.discoveryGen.Load() == gen)
}

func (c *Coordinator) boxBundle() *discovery.Bundle {
	if c.box == nil {
		return nil
	}
	return c.box.bundle
}

// onBirth handles Home Assistant's birth message: send the documents
// again.
func (c *Coordinator) onBirth(msg *mqtt.Message) {
	if msg.Topic != c.hassStatus || string(msg.Payload) != publisher.BirthPayload {
		return
	}
	c.log.Info("coordinator.hass_birth_seen")
	// Not discoverySent: PublishBundle of an unchanged document is
	// deduplicated, so the loop replays through Runtime.Republish.
	c.birthSeen.Store(true)
	c.wakeDiscovery()
}
