// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

// Package coordinator wires the controllable-system adapter to MQTT: it reads
// the state of the two use cases from a [Source], publishes it as
// mqtt-smarthome 2.0 status objects, derives the evcc values and holds them
// guarded by the Last Wills of [Guards], and routes the bridge's commands
// (cs/trace, cs/test_limit, cs/test_limit_lpp).
//
// The structure mirrors go-keba2mqtt's internal/coordinator (Deps, the
// Home Assistant runtime factory, the state plane, PublishOnline on every
// connect, PublishOffline on a clean stop).
// All I/O lives in the wired-in collaborators.
package coordinator

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/sync/errgroup"

	"sukramj.dev/go-hamqtt/discovery"
	"sukramj.dev/go-hamqtt/publisher"
	hagomqtt "sukramj.dev/go-hamqtt/publisher/gomqtt"
	"sukramj.dev/go-mqtt"

	"github.com/SukramJ/go-eebus2mqtt/internal/config"
	"github.com/SukramJ/go-eebus2mqtt/internal/cs"
	"github.com/SukramJ/go-eebus2mqtt/internal/eebus"
	"github.com/SukramJ/go-eebus2mqtt/internal/hass"
)

// Source is everything the coordinator consumes of internal/eebus;
// eebus.Controller implements it.
type Source interface {
	// SKI is the bridge's own SKI, the device segment of every bridge topic.
	SKI() string
	// Status is the observable state of one use case at the controller's clock.
	Status(cs.Kind) cs.Status
	// Box is what is known about the control box.
	Box() eebus.BoxState
	// Grid is the snapshot of the box's grid connection point (MGCP).
	Grid() eebus.Grid
	// FeedGridMeter hands one grid meter value on to the box, in wire unit
	// and sign; live is false for a retained message.
	FeedGridMeter(key string, v float64, live bool)
	// GridServe is the state of the served grid meter.
	GridServe() eebus.GridServeStatus
	// OnChange registers the change signal; it is coalesced, the receiver
	// re-reads Status.
	OnChange(func())
	// OnVerdict registers the receiver of every answer to a write of a
	// limit or of failsafe values.
	OnVerdict(func(eebus.VerdictRecord))
	// OnLimitChange registers the receiver of every change of the state or
	// the limit in force.
	OnLimitChange(func(eebus.LimitChange))
	// SetTestLimit sets the simulated limit for ttl.
	SetTestLimit(k cs.Kind, w float64, ttl time.Duration) bool
	// ClearTestLimit removes it.
	ClearTestLimit(cs.Kind)
	// Run drives the controller until ctx ends.
	Run(ctx context.Context) error
}

// MQTTPublisher is the publish half of *mqtt.TCPClient.
type MQTTPublisher interface {
	Publish(ctx context.Context, topic string, payload []byte, qos mqtt.QoS, retain bool, opts ...mqtt.PublishOption) error
}

// MQTTSubscriber is the subscribe half of *mqtt.TCPClient.
type MQTTSubscriber interface {
	Subscribe(ctx context.Context, filter string, qos mqtt.QoS, handler mqtt.MessageHandler, opts ...mqtt.SubscribeOption) (mqtt.SubscribeResult, error)
	Unsubscribe(ctx context.Context, filter string) error
}

// GuardSet holds the Last Wills of the evcc topics, one connection each;
// [*Guards] is the go-mqtt implementation.
type GuardSet interface {
	// Hold makes the guard of every topic carry its value as Will. A topic
	// whose value is unchanged keeps its connection.
	Hold(values map[string]any)
	// Stop disconnects every guard cleanly, so no Will fires.
	Stop(ctx context.Context)
}

// Deps bundles the wired-in collaborators.
type Deps struct {
	Cfg    *config.Config
	Source Source
	MQTT   interface {
		MQTTPublisher
		MQTTSubscriber
	}
	Logger *slog.Logger // nil → slog.Default()
	// Now is the clock; nil → time.Now. It must be the Source's clock:
	// heartbeat_ok compares it with the last heartbeat.
	Now func() time.Time

	// NewHARuntime builds the Home Assistant plane for one broker
	// connection. Required. A factory, because the runtime remembers what
	// it published per connection; built at the composition root, because
	// its Will is part of CONNECT.
	NewHARuntime func() *publisher.Runtime
	// StatePlane writes every retained status object. Required.
	StatePlane *publisher.StatePublisher
	// Instance publishes `<name>/info` and serves the maintenance
	// commands. Optional.
	Instance *publisher.Instance
	// Guards holds the evcc Last Wills. Optional; without it the evcc
	// topics are published but not guarded.
	Guards GuardSet
	// TrustedBoxes lists the SKIs of the trusted boxes, for the box's
	// Home Assistant document while no box is linked. Optional; read-only: the
	// coordinator changes no trust.
	TrustedBoxes func() []string
	// Paired reports whether a box is trusted (cs/paired: at least one trusted
	// identity). Optional; nil falls back to a known box SKI.
	Paired func() bool
	// LimitLog takes a row per change of the limit in force and per answer
	// to the box. Optional; without it cs/limit_log_ok is not published.
	LimitLog LimitLog
	// Trace is the trace switch behind cs/trace. Optional; without it the
	// command is refused and the topic states false.
	Trace TraceSwitch
	// ShipID is the bridge's SHIP id, the serial number of its Home
	// Assistant device when DEVICE_SERIAL is empty.
	ShipID string
}

// StateQoS is the delivery guarantee of every state publish (mqtt-smarthome
// §4: QoS 0), stated because publisher.QoS's zero value resolves to QoS 1.
const StateQoS = publisher.QoSAtMostOnce

// CommandQoS is the command subscription's QoS.
const CommandQoS = publisher.QoSAtLeastOnce

// DiscoveryQoS is the QoS of the retained discovery document and of the
// bridge availability marker.
const DiscoveryQoS = publisher.QoSAtMostOnce

// HARuntimeConfig is the publisher.Config the Home Assistant plane runs
// on, as go-keba2mqtt: internal/coordinator/coordinator.go.
func HARuntimeConfig(cfg *config.Config, logger *slog.Logger) publisher.Config {
	return publisher.Config{
		Prefix:     cfg.HASSBaseTopic,
		BirthTopic: cfg.HASSBirthTopic,
		// mqtt-smarthome 2.0: the Last Will writes 0 on `<name>/connected`.
		Layout:            hass.NewLayout(cfg.MQTTTopic),
		QoS:               DiscoveryQoS,
		SupersedeObserved: true,
		Contain:           &discovery.ContainOptions{},
		Logger:            logger,
	}
}

// StateConfig is the publisher.StateConfig of the state plane, as
// go-keba2mqtt: cmd/keba2mqtt/main.go.
func StateConfig(cfg *config.Config, logger *slog.Logger) publisher.StateConfig {
	return publisher.StateConfig{
		QoS:            StateQoS,
		PulseQoS:       StateQoS,
		Encoding:       discovery.StatusObjectEncoding,
		CommandFilters: []string{hass.CommandFilter(cfg.MQTTTopic)},
		Logger:         logger,
	}
}

// Coordinator is the Source → MQTT data-flow root.
type Coordinator struct {
	deps Deps
	log  *slog.Logger
	root string
	own  string

	haRuntime atomic.Pointer[publisher.Runtime]
	commands  *publisher.CommandRouter

	// Home Assistant discovery (discovery.go). hassStatus is the birth
	// topic the runtime watches; the flags are shared with onBirth and
	// PublishOnline, the documents belong to discoveryLoop alone.
	hassStatus    string
	discoveryGen  atomic.Uint64
	discoverySent atomic.Bool
	birthSeen     atomic.Bool
	discWake      chan struct{}
	bridgeBundle  *discovery.Bundle
	box           *boxDocument
	// retracting is the boxes that are gone and the broker may still have,
	// each with its document's topic.
	retracting map[string]string

	// wake is the coalesced change signal (capacity 1).
	wake chan struct{}

	// The broker connection (link.go).
	link link

	// foreign is the SKIs the broker holds as online and the bridge neither
	// has nor trusts (foreign.go).
	foreignMu sync.Mutex
	foreign   map[string]bool

	// pubMu serialises snapshots, so two of them cannot interleave their
	// writes of one topic, and orders the graceful stop after the last one
	// and after the last PublishOnline.
	pubMu   sync.Mutex
	stopped bool
	grid    gridState // under pubMu
}

// New constructs a Coordinator. It does not touch the network.
func New(d Deps) *Coordinator {
	if d.Logger == nil {
		d.Logger = slog.Default()
	}
	if d.Now == nil {
		d.Now = time.Now
	}
	if d.Source == nil {
		panic("coordinator: Deps.Source is required")
	}
	if d.NewHARuntime == nil {
		panic("coordinator: Deps.NewHARuntime is required")
	}
	if d.StatePlane == nil {
		panic("coordinator: Deps.StatePlane is required")
	}
	rt := d.NewHARuntime()
	if rt == nil {
		panic("coordinator: Deps.NewHARuntime returned nil")
	}
	c := &Coordinator{
		deps: d,
		log:  d.Logger,
		root: d.Cfg.MQTTTopic,
		own:  d.Source.SKI(),
		wake: make(chan struct{}, 1),

		hassStatus: rt.BirthTopic(),
		discWake:   make(chan struct{}, 1),
		retracting: map[string]string{},
		foreign:    map[string]bool{},
	}
	c.haRuntime.Store(rt)
	// The router subscribes and dispatches, never publishes.
	c.commands = publisher.NewCommandRouter(hagomqtt.Split(d.MQTT, d.MQTT), publisher.CommandConfig{
		QoS:     CommandQoS,
		Workers: 1,
		// A retained command is the broker replaying a past one on
		// (re)subscribe, not a live request.
		DeliverRetained: false,
		Logger:          d.Logger,
	})
	return c
}

// Run executes the daemon loop until ctx is cancelled: it takes what the Source
// reports, publishes the first snapshot — before any box is linked, so evcc
// finds its topics on its first read — and then runs the Source and
// republishes on every change signal. None of it waits for the broker: without
// one the answers to the box still go into the limitation log, and a filter
// the broker refuses is subscribed again beside the rest.
func (c *Coordinator) Run(ctx context.Context) error {
	c.log.Info("coordinator.starting",
		slog.String("ski", c.own),
		slog.Bool("hass", c.deps.Cfg.HASSEnable))
	if err := c.routeCommands(); err != nil {
		return err
	}
	if err := c.checkCommandDisjoint(); err != nil {
		return err
	}
	c.deps.Source.OnChange(c.Wake)
	c.deps.Source.OnVerdict(c.onVerdict)
	c.deps.Source.OnLimitChange(c.onLimitChange)
	if c.deps.LimitLog != nil {
		c.deps.LimitLog.OnHealth(c.Wake)
	}
	if c.deps.Trace != nil {
		c.deps.Trace.OnChange(c.Wake)
	}
	c.publishAll(ctx)

	g, runCtx := errgroup.WithContext(ctx)
	g.Go(func() error { return c.deps.Source.Run(runCtx) })
	g.Go(func() error { return c.loop(runCtx) })
	for _, in := range c.inbound() {
		g.Go(func() error { c.subscribe(runCtx, in); return nil })
	}
	if c.deps.Cfg.HASSEnable {
		g.Go(func() error { return c.discoveryLoop(runCtx) })
	}
	err := g.Wait()

	// Stop the command plane before `connected` goes to 0.
	stopCtx, stopCancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	if serr := c.commands.Stop(stopCtx); serr != nil {
		c.log.Warn("coordinator.command_stop_failed", slog.String("err", serr.Error()))
	}
	stopCancel()

	if err != nil && !errors.Is(err, context.Canceled) && ctx.Err() == nil {
		return err
	}
	c.log.Info("coordinator.stopped")
	return nil
}

// Wake signals a change; it never blocks. The discovery loop hears it
// too: a change of the box is a change of its document.
func (c *Coordinator) Wake() {
	select {
	case c.wake <- struct{}{}:
	default:
	}
	c.wakeDiscovery()
}

func (c *Coordinator) loop(ctx context.Context) error {
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-c.wake:
			c.publishAll(ctx)
		}
	}
}

// routeCommands routes `<name>/set/+/+/+` and the maintenance commands through
// the library's command router.
func (c *Coordinator) routeCommands() error {
	filter := hass.CommandFilter(c.root)
	if err := c.commands.HandleSet(filter, c.onSet); err != nil {
		return fmt.Errorf("coordinator: route %s: %w", filter, err)
	}
	if c.deps.Instance != nil {
		if err := c.deps.Instance.Register(c.commands); err != nil {
			return fmt.Errorf("coordinator: route maintenance: %w", err)
		}
	}
	return nil
}

// inbound is everything the daemon subscribes.
func (c *Coordinator) inbound() []subscription {
	direct := func(filter string, h mqtt.MessageHandler) subscription {
		return subscription{filter, func(ctx context.Context) error {
			_, err := c.deps.MQTT.Subscribe(ctx, filter, mqtt.QoS1, h)
			return err
		}}
	}
	out := []subscription{{hass.CommandFilter(c.root), c.commands.Start}}
	if c.deps.Cfg.HASSEnable {
		out = append(out, direct(c.hassStatus, c.onBirth))
	}
	if c.deps.Cfg.GridServing() {
		for _, in := range gridInputs(c.deps.Cfg) {
			out = append(out, direct(in.topic, c.gridMeterHandler(in)))
		}
	}
	if c.deps.TrustedBoxes != nil {
		out = append(out, direct(hass.OnlineFilter(c.root), c.onOnline))
	}
	return out
}

// checkCommandDisjoint refuses a boot in which anything this daemon
// publishes would land inside its own command subscription.
func (c *Coordinator) checkCommandDisjoint() error {
	topics := append([]string{hass.ConnectedTopic(c.root)}, c.ownTopics()...)
	if err := c.commands.CheckDisjoint(topics...); err != nil {
		return fmt.Errorf("coordinator: command routes overlap what this daemon publishes: %w", err)
	}
	return nil
}

// ha returns the Home Assistant plane of the current broker connection.
func (c *Coordinator) ha() *publisher.Runtime { return c.haRuntime.Load() }

// PublishOnline (re)announces this daemon on a broker connection. Wired to the
// main connection's OnConnect hook: a fresh Home Assistant plane and the
// discovery documents re-sent, `<name>/connected` at 2 (box connected) or 1,
// `<name>/info`, every cached status object re-sent, then a snapshot. After
// PublishOffline it does nothing.
func (c *Coordinator) PublishOnline(ctx context.Context) {
	c.link.set(true)
	c.pubMu.Lock()
	defer c.pubMu.Unlock()
	if c.stopped {
		return
	}
	fresh := c.deps.NewHARuntime()
	if fresh != nil {
		if old := c.haRuntime.Swap(fresh); old != nil {
			old.Close()
		}
	}
	// The fresh runtime has published nothing: the documents go out
	// again.
	c.discoveryGen.Add(1)
	c.discoverySent.Store(false)
	var err error
	if c.deps.Source.Box().Connected {
		_, err = c.ha().SetConnected(ctx, discovery.ConnectedOperational)
	} else {
		err = c.ha().AnnounceOnline(ctx)
	}
	if err != nil {
		c.log.Warn("coordinator.online_failed", slog.String("err", err.Error()))
	}
	if c.deps.Instance != nil {
		if err := c.deps.Instance.AnnounceInfo(ctx); err != nil {
			c.log.Warn("coordinator.info_failed", slog.String("err", err.Error()))
		}
	}
	c.Republish(ctx)
	c.Wake()
}

// Republish re-sends every cached status object. Besides the main
// connection's reconnect it runs on every guard reconnect: a guard whose
// connection dropped had its Will published by the broker, which
// overwrote the current evcc value.
func (c *Coordinator) Republish(ctx context.Context) {
	if n, err := c.deps.StatePlane.Republish(ctx); err != nil {
		c.log.Warn("coordinator.state_republish_failed", slog.Int("sent", n), slog.String("err", err.Error()))
	}
}

// PublishOffline is the clean stop: the evcc failsafe row first — a clean
// DISCONNECT suppresses every Will, so evcc would otherwise keep the last
// values ("graceful stop") — then `<name>/connected` 0. No snapshot runs after
// it. An error means that evcc's row did not go out: then the guards must not
// disconnect cleanly, their Wills are what is left to say it.
func (c *Coordinator) PublishOffline(ctx context.Context) error {
	c.pubMu.Lock()
	defer c.pubMu.Unlock()
	c.stopped = true
	lpc := c.deps.Source.Status(cs.LPC)
	lpp := c.deps.Source.Status(cs.LPP)
	now := c.deps.Now()
	row := c.failsafeRow(lpc, lpp)
	var errs []error
	if !c.link.up() {
		errs = append(errs, mqtt.ErrNotConnected)
	}
	for _, k := range hemsOrder(row) {
		errs = append(errs, c.status(ctx, now, hass.StateTopic(c.root, c.own, hass.GroupEVCCHEMS, k), row[k]))
	}
	c.gridOffline(ctx)
	if err := c.ha().AnnounceOffline(ctx); err != nil {
		c.log.Log(ctx, c.sendLevel(), "coordinator.offline_failed", slog.String("err", err.Error()))
	}
	return errors.Join(errs...)
}

// onVerdict records every answer to a write of the box: in the limitation
// log and in the daemon's log.
func (c *Coordinator) onVerdict(v eebus.VerdictRecord) {
	r := verdictRecord(v, c.link.up())
	if c.deps.LimitLog != nil {
		c.deps.LimitLog.Append(r)
	}
	if v.Reset {
		return // no answer to the box; the controller has logged it
	}
	attrs := []slog.Attr{
		slog.String("kind", v.Kind.String()),
		slog.Bool("config", v.Config),
		slog.Bool("accept", v.Verdict.Accept),
	}
	if r.Value != nil {
		attrs = append(attrs, slog.Float64("value", *r.Value))
	}
	if r.Active != nil {
		attrs = append(attrs, slog.Bool("active", *r.Active))
	}
	if r.Duration != nil {
		attrs = append(attrs, slog.Duration("duration", *r.Duration))
	}
	if !v.Verdict.Accept {
		attrs = append(attrs, slog.String("reason", v.Verdict.Reason))
	}
	c.log.LogAttrs(context.Background(), slog.LevelInfo, "coordinator.verdict", attrs...)
	c.Wake()
}
