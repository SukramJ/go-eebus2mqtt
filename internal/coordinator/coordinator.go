// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

// Package coordinator wires the controllable-system adapter to MQTT: it
// reads the state of the two use cases from a [Source], publishes it as
// mqtt-smarthome 2.0 status objects (plan §6), derives the evcc values
// (plan §5) and holds them guarded by the Last Wills of [Guards], and
// routes the bridge's two commands (cs/trace, cs/test_limit).
//
// The structure mirrors go-keba2mqtt's internal/coordinator (Deps, the
// Home Assistant runtime factory, the state plane, PublishOnline on every
// connect, PublishOffline on a clean stop); the citations name that file.
// All I/O lives in the wired-in collaborators.
package coordinator

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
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

// Source is everything the coordinator consumes of internal/eebus
// (notes/s5-s6-guard-spec.md §4); eebus.Controller implements it.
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
	// SetTestLimit sets the simulated limit of D8 for ttl.
	SetTestLimit(k cs.Kind, w float64, ttl time.Duration) bool
	// ClearTestLimit removes it.
	ClearTestLimit(cs.Kind)
	// Run drives the controller until ctx ends.
	Run(ctx context.Context) error
}

// MQTTPublisher is the publish half of *mqtt.TCPClient
// (go-keba2mqtt: internal/coordinator/coordinator.go:57-60).
type MQTTPublisher interface {
	Publish(ctx context.Context, topic string, payload []byte, qos mqtt.QoS, retain bool, opts ...mqtt.PublishOption) error
}

// MQTTSubscriber is the subscribe half of *mqtt.TCPClient
// (go-keba2mqtt: internal/coordinator/coordinator.go:62-66).
type MQTTSubscriber interface {
	Subscribe(ctx context.Context, filter string, qos mqtt.QoS, handler mqtt.MessageHandler, opts ...mqtt.SubscribeOption) (mqtt.SubscribeResult, error)
	Unsubscribe(ctx context.Context, filter string) error
}

// GuardSet holds the Last Wills of the evcc topics (plan §5, D2a);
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
	// its Will is part of CONNECT (go-keba2mqtt: coordinator.go:83-87).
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
	// Home Assistant document while no box is linked. Optional; read-only
	// (spec D9: the coordinator changes no trust).
	TrustedBoxes func() []string
	// Paired reports whether a box is trusted (plan §6 cs/paired: at least
	// one trusted identity). Optional; nil falls back to a known box SKI.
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
// §4: QoS 0), stated because publisher.QoS's zero value resolves to QoS 1
// (go-keba2mqtt: coordinator.go:123-126).
const StateQoS = publisher.QoSAtMostOnce

// CommandQoS is the command subscription's QoS (go-keba2mqtt:
// coordinator.go:128-130).
const CommandQoS = publisher.QoSAtLeastOnce

// DiscoveryQoS is the QoS of the retained discovery document and of the
// bridge availability marker (go-keba2mqtt: coordinator.go:132-134).
const DiscoveryQoS = publisher.QoSAtMostOnce

// HARuntimeConfig is the publisher.Config the Home Assistant plane runs
// on, as go-keba2mqtt: coordinator.go:136-155.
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
// go-keba2mqtt: cmd/keba2mqtt/main.go:241-248.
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

	// wake is the coalesced change signal (capacity 1).
	wake chan struct{}

	// pubMu serialises snapshots, so two of them cannot interleave their
	// writes of one topic, and orders the graceful stop after the last one.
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
	}
	c.haRuntime.Store(rt)
	// The router subscribes and dispatches, never publishes
	// (go-keba2mqtt: coordinator.go:246-256).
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

// Run executes the daemon loop until ctx is cancelled: it routes the
// commands, publishes the first snapshot — before any box is linked, so
// evcc finds its topics on its first read (plan §5) — and then runs the
// Source and republishes on every change signal.
func (c *Coordinator) Run(ctx context.Context) error {
	c.log.Info("coordinator.starting",
		slog.String("ski", c.own),
		slog.Bool("hass", c.deps.Cfg.HASSEnable))
	if err := c.installInbound(ctx); err != nil {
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
	if c.deps.Cfg.HASSEnable {
		g.Go(func() error { return c.discoveryLoop(runCtx) })
	}
	err := g.Wait()

	// Stop the command plane before `connected` goes to 0
	// (go-keba2mqtt: coordinator.go:336-343).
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

// installInbound subscribes the Home Assistant birth topic and routes
// `<name>/set/+/+/+` and the maintenance commands through the library's
// command router (go-keba2mqtt: coordinator.go:352-378).
func (c *Coordinator) installInbound(ctx context.Context) error {
	if c.deps.Cfg.HASSEnable {
		if err := c.retryWithBackoff(ctx, "coordinator.subscribe_retry", func(ctx context.Context) error {
			_, err := c.deps.MQTT.Subscribe(ctx, c.hassStatus, mqtt.QoS1, c.onBirth)
			return err
		}, slog.String("filter", c.hassStatus)); err != nil {
			return fmt.Errorf("coordinator: subscribe %s: %w", c.hassStatus, err)
		}
	}
	if err := c.subscribeGridMeter(ctx); err != nil {
		return err
	}
	filter := hass.CommandFilter(c.root)
	if err := c.commands.HandleSet(filter, c.onSet); err != nil {
		return fmt.Errorf("coordinator: route %s: %w", filter, err)
	}
	if c.deps.Instance != nil {
		if err := c.deps.Instance.Register(c.commands); err != nil {
			return fmt.Errorf("coordinator: route maintenance: %w", err)
		}
	}
	if err := c.retryWithBackoff(ctx, "coordinator.subscribe_retry", c.commands.Start,
		slog.String("filter", filter)); err != nil {
		return fmt.Errorf("coordinator: subscribe %s: %w", filter, err)
	}
	return nil
}

// checkCommandDisjoint refuses a boot in which anything this daemon
// publishes would land inside its own command subscription
// (go-keba2mqtt: coordinator.go:380-399).
func (c *Coordinator) checkCommandDisjoint() error {
	topics := append([]string{hass.ConnectedTopic(c.root)}, c.ownTopics()...)
	if err := c.commands.CheckDisjoint(topics...); err != nil {
		return fmt.Errorf("coordinator: command routes overlap what this daemon publishes: %w", err)
	}
	return nil
}

// startupBackoff / startupMaxBackoff bound retryWithBackoff. Vars so
// tests can shorten them.
var (
	startupBackoff    = time.Second
	startupMaxBackoff = 30 * time.Second
)

// retryWithBackoff runs fn until it succeeds or ctx is cancelled
// (go-keba2mqtt: coordinator.go:401-431).
func (c *Coordinator) retryWithBackoff(ctx context.Context, event string, fn func(context.Context) error, attrs ...slog.Attr) error {
	backoff := startupBackoff
	for {
		err := fn(ctx)
		if err == nil {
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		c.log.LogAttrs(ctx, slog.LevelWarn, event, slices.Concat(attrs, []slog.Attr{
			slog.String("err", err.Error()),
			slog.Duration("retry_in", backoff),
		})...)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(backoff):
		}
		backoff = min(2*backoff, startupMaxBackoff)
	}
}

// ha returns the Home Assistant plane of the current broker connection.
func (c *Coordinator) ha() *publisher.Runtime { return c.haRuntime.Load() }

// PublishOnline (re)announces this daemon on a broker connection. Wired to
// the main connection's OnConnect hook (go-keba2mqtt: coordinator.go:678-716):
// a fresh Home Assistant plane and the discovery documents re-sent,
// `<name>/connected` at 2 (box connected) or 1, `<name>/info`, every
// cached status object re-sent, then a snapshot.
func (c *Coordinator) PublishOnline(ctx context.Context) {
	fresh := c.deps.NewHARuntime()
	if fresh != nil {
		if old := c.haRuntime.Swap(fresh); old != nil {
			old.Close()
		}
	}
	// The fresh runtime has published nothing: the documents go out
	// again (go-keba2mqtt: coordinator.go:694-695).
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
// overwrote the current evcc value (plan §5).
func (c *Coordinator) Republish(ctx context.Context) {
	if n, err := c.deps.StatePlane.Republish(ctx); err != nil {
		c.log.Warn("coordinator.state_republish_failed", slog.Int("sent", n), slog.String("err", err.Error()))
	}
}

// PublishOffline is the clean stop: the evcc failsafe row first — a clean
// DISCONNECT suppresses every Will, so evcc would otherwise keep the last
// values (plan §5, "graceful stop") — then `<name>/connected` 0. No
// snapshot runs after it.
func (c *Coordinator) PublishOffline(ctx context.Context) {
	c.pubMu.Lock()
	defer c.pubMu.Unlock()
	c.stopped = true
	lpc := c.deps.Source.Status(cs.LPC)
	lpp := c.deps.Source.Status(cs.LPP)
	now := c.deps.Now()
	row := c.failsafeRow(lpc, lpp)
	for _, k := range hemsOrder(row) {
		c.status(ctx, now, hass.StateTopic(c.root, c.own, hass.GroupEVCCHEMS, k), row[k])
	}
	c.gridOffline(ctx)
	if err := c.ha().AnnounceOffline(ctx); err != nil {
		c.log.Warn("coordinator.offline_failed", slog.String("err", err.Error()))
	}
}

// onVerdict records every answer to a write of the box: in the limitation
// log and in the daemon's log.
func (c *Coordinator) onVerdict(v eebus.VerdictRecord) {
	r := verdictRecord(v)
	if c.deps.LimitLog != nil {
		c.deps.LimitLog.Append(r)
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
