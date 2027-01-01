// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package coordinator

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"sync"
	"time"

	"sukramj.dev/go-hamqtt/publisher"
	"sukramj.dev/go-mqtt"
)

// GuardConfig parameterises the guard connections.
type GuardConfig struct {
	// Base is the main connection's client configuration (broker,
	// credentials, TLS, keep-alive, logger). ClientID and Will are set per
	// guard.
	Base mqtt.TCPConfig
	// ClientIDPrefix is prepended to the topic's last level. Each guard
	// keeps its client ID across reconnects, so a reconnect takes over its
	// own session.
	ClientIDPrefix string
	// OnConnect runs after every (re)connect of any guard: the broker
	// published that guard's Will when its previous connection dropped, so
	// the current values must be published again. Optional.
	OnConnect func(ctx context.Context)
	// Clock stamps the Will's status object; nil → time.Now.
	Clock func() time.Time
	// Backoff bounds the connect retries; zero → 1 s … 30 s.
	Backoff, MaxBackoff time.Duration
	Logger              *slog.Logger
}

// Guards is the go-mqtt [GuardSet]: per evcc topic one connection that
// publishes nothing and holds a retained Last Will carrying the failsafe
// value, one connection per evcc topic. A changed value is a new Will, and a
// Will is part of CONNECT (go-mqtt: options.go:261, TCPConfig.Will), so the
// guard disconnects cleanly — no Will fires — and connects again with the new
// one.
//
// The Will is a full status object, {"val","ts","lc"} rendered by
// publisher.StatusObject, so a reader of the family's status objects sees
// the same shape whether the bridge or its Will wrote the topic; evcc reads
// it with `jq: .val`. ts and lc are the instant the Will was built — the
// broker publishes the bytes as given, so they cannot be the instant it
// fires.
//
// The guards outlive the run: on a stop they hold their Wills until evcc's row
// is out, and only Stop ends them.
type Guards struct {
	cfg GuardConfig
	ctx context.Context

	mu      sync.Mutex
	slots   map[string]*guardSlot
	stopped bool
	wg      sync.WaitGroup
}

// NewGuards returns an empty set; Hold starts the connections. ctx bounds
// their life; one that ends with the run would withdraw the Wills too early.
func NewGuards(ctx context.Context, cfg GuardConfig) *Guards {
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	if cfg.Clock == nil {
		cfg.Clock = time.Now
	}
	if cfg.Backoff <= 0 {
		cfg.Backoff = time.Second
	}
	if cfg.MaxBackoff < cfg.Backoff {
		cfg.MaxBackoff = max(30*time.Second, cfg.Backoff)
	}
	return &Guards{cfg: cfg, ctx: ctx, slots: map[string]*guardSlot{}}
}

// guardSlot owns the connection of one topic. want carries the latest
// value to hold (capacity 1, latest wins).
type guardSlot struct {
	topic  string
	val    []byte // last value handed to want, JSON
	want   chan []byte
	cancel context.CancelFunc
}

// Hold implements [GuardSet].
func (g *Guards) Hold(values map[string]any) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.stopped {
		return
	}
	for topic, v := range values {
		val, err := json.Marshal(v)
		if err != nil {
			g.cfg.Logger.Error("coordinator.guard_value", slog.String("topic", topic), slog.String("err", err.Error()))
			continue
		}
		s, ok := g.slots[topic]
		if !ok {
			ctx, cancel := context.WithCancel(g.ctx)
			s = &guardSlot{topic: topic, want: make(chan []byte, 1), cancel: cancel}
			g.slots[topic] = s
			g.wg.Add(1)
			go func() {
				defer g.wg.Done()
				g.run(ctx, s)
			}()
		}
		if bytes.Equal(s.val, val) {
			continue
		}
		s.val = val
		select {
		case <-s.want:
		default:
		}
		s.want <- val
	}
	for topic, s := range g.slots {
		if _, ok := values[topic]; !ok {
			s.cancel()
			delete(g.slots, topic)
		}
	}
}

// Stop implements [GuardSet]: every guard sends DISCONNECT, which
// suppresses its Will, and Stop returns once all are down or ctx ends.
func (g *Guards) Stop(ctx context.Context) {
	g.mu.Lock()
	g.stopped = true
	for _, s := range g.slots {
		s.cancel()
	}
	g.mu.Unlock()
	done := make(chan struct{})
	go func() {
		g.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-ctx.Done():
	}
}

// guardStopTimeout bounds one guard's clean disconnect.
const guardStopTimeout = 3 * time.Second

func (g *Guards) run(ctx context.Context, s *guardSlot) {
	var lc *mqtt.Lifecycle
	stop := func() {
		if lc == nil {
			return
		}
		sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), guardStopTimeout)
		defer cancel()
		_ = lc.Stop(sctx)
		lc = nil
	}
	defer stop()
	var val []byte
	for {
		select {
		case <-ctx.Done():
			return
		case val = <-s.want:
		}
		// The old Will is withdrawn first: a takeover of the session by
		// the new connection would publish it.
		stop()
		backoff := g.cfg.Backoff
		level := slog.LevelWarn
		for lc == nil {
			next, err := g.connect(ctx, s.topic, val)
			if err == nil {
				lc = next
				break
			}
			if ctx.Err() != nil {
				return
			}
			g.cfg.Logger.Log(ctx, level, "coordinator.guard_connect_retry", slog.String("topic", s.topic), slog.String("err", err.Error()))
			level = slog.LevelDebug // the main connection goes on reporting a missing broker
			select {
			case <-ctx.Done():
				return
			case val = <-s.want:
				// a newer value arrived meanwhile: connect with that one
			case <-time.After(backoff):
			}
			backoff = min(2*backoff, g.cfg.MaxBackoff)
		}
	}
}

// connect builds one guard client with its Will and starts its reconnect loop
// (go-keba2mqtt: cmd/keba2mqtt/main.go for the client, OnConnect
// and the lifecycle).
func (g *Guards) connect(ctx context.Context, topic string, val []byte) (*mqtt.Lifecycle, error) {
	now := g.cfg.Clock().UnixMilli()
	payload, err := publisher.StatusObject{Val: json.RawMessage(val), TS: now, LC: now}.JSON()
	if err != nil {
		return nil, err
	}
	qos, _ := StateQoS.Wire()
	cfg := g.cfg.Base
	cfg.ClientID = g.cfg.ClientIDPrefix + topic[strings.LastIndex(topic, "/")+1:]
	cfg.CleanStart = true
	cfg.Will = &mqtt.Will{Topic: topic, Payload: payload, QoS: mqtt.QoS(qos), Retain: true}
	client := mqtt.NewTCPClient(cfg)
	lcCfg := mqtt.DefaultLifecycle()
	lcCfg.Logger = g.cfg.Logger
	lc := mqtt.NewLifecycle(lcCfg, client)
	if g.cfg.OnConnect != nil {
		lc.OnConnect(g.cfg.OnConnect)
	}
	if err := lc.Start(ctx); err != nil {
		return nil, err
	}
	g.cfg.Logger.Info("coordinator.guard_held", slog.String("topic", topic), slog.String("will", string(val)))
	return lc, nil
}
