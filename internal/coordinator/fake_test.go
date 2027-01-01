// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package coordinator

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"sukramj.dev/go-hamqtt/publisher"
	hagomqtt "sukramj.dev/go-hamqtt/publisher/gomqtt"
	"sukramj.dev/go-mqtt"

	"github.com/SukramJ/go-eebus2mqtt/internal/config"
	"github.com/SukramJ/go-eebus2mqtt/internal/cs"
	"github.com/SukramJ/go-eebus2mqtt/internal/eebus"
	"github.com/SukramJ/go-eebus2mqtt/internal/hass"
	"github.com/SukramJ/go-eebus2mqtt/internal/limitlog"
)

const (
	ownSKI = "0123456789abcdef0123456789abcdef01234567"
	boxSKI = "fedcba9876543210fedcba9876543210fedcba98"
)

func init() {
	startupBackoff = 10 * time.Millisecond
}

// --- a broker stub (pattern go-keba2mqtt: internal/coordinator/coordinator_test.go)

type stubMQTT struct {
	mu       sync.Mutex
	retained map[string][]byte
	log      []string
	handlers map[string]mqtt.MessageHandler
	subs     []string // every Subscribe call, in order
	// refuse says why the broker does not take a publish or a subscription.
	refuse func(topic string) error
}

func newStubMQTT() *stubMQTT {
	return &stubMQTT{retained: map[string][]byte{}, handlers: map[string]mqtt.MessageHandler{}}
}

func (s *stubMQTT) Publish(_ context.Context, topic string, payload []byte, qos mqtt.QoS, retain bool, _ ...mqtt.PublishOption) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.refuse != nil {
		if err := s.refuse(topic); err != nil {
			return err
		}
	}
	s.log = append(s.log, fmt.Sprintf("%s q%d r=%t %s", topic, qos, retain, payload))
	if retain {
		if len(payload) == 0 {
			delete(s.retained, topic)
		} else {
			s.retained[topic] = slices.Clone(payload)
		}
	}
	return nil
}

func (s *stubMQTT) Subscribe(_ context.Context, filter string, _ mqtt.QoS, h mqtt.MessageHandler, _ ...mqtt.SubscribeOption) (mqtt.SubscribeResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.refuse != nil {
		if err := s.refuse(filter); err != nil {
			return mqtt.SubscribeResult{}, err
		}
	}
	s.handlers[filter] = h
	s.subs = append(s.subs, filter)
	return mqtt.SubscribeResult{}, nil
}

func (s *stubMQTT) Unsubscribe(_ context.Context, filter string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.handlers, filter)
	return nil
}

// setRefuse replaces refuse, nil for a broker that takes everything.
func (s *stubMQTT) setRefuse(f func(topic string) error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.refuse = f
}

func (s *stubMQTT) deliver(topic, payload string) { s.deliverMsg(topic, payload, false) }

// deliverRetained is deliver for a message the broker replays on subscribe.
func (s *stubMQTT) deliverRetained(topic, payload string) { s.deliverMsg(topic, payload, true) }

// subscriptions are the filters subscribed so far.
func (s *stubMQTT) subscriptions() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.subs)
}

func (s *stubMQTT) deliverMsg(topic, payload string, retain bool) {
	s.mu.Lock()
	var hs []mqtt.MessageHandler
	for f, h := range s.handlers {
		if publisher.MatchFilter(f, topic) {
			hs = append(hs, h)
		}
	}
	s.mu.Unlock()
	for _, h := range hs {
		h(&mqtt.Message{Topic: topic, Payload: []byte(payload), Retain: retain})
	}
}

// take returns the publishes since the last call.
func (s *stubMQTT) take() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := s.log
	s.log = nil
	return out
}

// val returns the `val` of a retained status object.
func (s *stubMQTT) val(topic string) (any, bool) {
	s.mu.Lock()
	b, ok := s.retained[topic]
	s.mu.Unlock()
	if !ok {
		return nil, false
	}
	var obj struct {
		Val any `json:"val"`
	}
	if json.Unmarshal(b, &obj) != nil {
		return string(b), true
	}
	return obj.Val, true
}

// --- a fake Source --------------------------------------------------------------

type fakeSource struct {
	mu        sync.Mutex
	st        [2]cs.Status
	box       eebus.BoxState
	grid      eebus.Grid
	fed       []string // FeedGridMeter calls
	serve     eebus.GridServeStatus
	onChange  func()
	onVerdict func(eebus.VerdictRecord)
	onLimit   func(eebus.LimitChange)
	calls     []string
}

var _ Source = (*fakeSource)(nil)

func (f *fakeSource) SKI() string { return ownSKI }

func (f *fakeSource) Status(k cs.Kind) cs.Status {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.st[k]
}

func (f *fakeSource) Box() eebus.BoxState {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.box
}

func (f *fakeSource) OnChange(fn func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.onChange = fn
}

func (f *fakeSource) OnVerdict(fn func(eebus.VerdictRecord)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.onVerdict = fn
}

func (f *fakeSource) OnLimitChange(fn func(eebus.LimitChange)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.onLimit = fn
}

func (f *fakeSource) SetTestLimit(k cs.Kind, w float64, ttl time.Duration) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, fmt.Sprintf("set %s %g %s", k, w, ttl))
	f.st[k].TestLimit = &w
	return true
}

func (f *fakeSource) ClearTestLimit(k cs.Kind) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, "clear "+k.String())
	f.st[k].TestLimit = nil
}

func (f *fakeSource) Grid() eebus.Grid {
	f.mu.Lock()
	defer f.mu.Unlock()
	return maps.Clone(f.grid)
}

// takeFed returns the FeedGridMeter calls since the last call.
func (f *fakeSource) takeFed() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := f.fed
	f.fed = nil
	return out
}

func (f *fakeSource) FeedGridMeter(key string, v float64, live bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.fed = append(f.fed, fmt.Sprintf("%s %g live=%t", key, v, live))
}

// setServe replaces the state of the served grid meter and signals the
// change.
func (f *fakeSource) setServe(s eebus.GridServeStatus) {
	f.mu.Lock()
	f.serve = s
	fn := f.onChange
	f.mu.Unlock()
	if fn != nil {
		fn()
	}
}

func (f *fakeSource) GridServe() eebus.GridServeStatus {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.serve
}

func (f *fakeSource) Run(ctx context.Context) error {
	<-ctx.Done()
	return nil
}

// set replaces the state and signals the change, as the controller does
// after every event.
func (f *fakeSource) set(lpc, lpp cs.Status, box eebus.BoxState) {
	f.mu.Lock()
	lpc.Kind, lpp.Kind = cs.LPC, cs.LPP
	f.st[cs.LPC], f.st[cs.LPP], f.box = lpc, lpp, box
	fn := f.onChange
	f.mu.Unlock()
	if fn != nil {
		fn()
	}
}

func (f *fakeSource) takeCalls() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := f.calls
	f.calls = nil
	return out
}

// --- fixtures -------------------------------------------------------------------

// testYAML is our test data; the numbers have no source beyond being
// plausible.
const testYAML = `
MQTT_SERVER: broker
CONTRACTUAL_CONSUMPTION_NOMINAL_MAX: 11000
FAILSAFE_CONSUMPTION_ACTIVE_POWER_LIMIT: 4200
PRODUCTION_NOMINAL_MAX: 10000
FAILSAFE_PRODUCTION_ACTIVE_POWER_LIMIT: 3000
`

var t0 = time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)

type clock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *clock) set(t time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = t
}

type fixture struct {
	c      *Coordinator
	broker *stubMQTT
	src    *fakeSource
	clock  *clock
	cfg    *config.Config
	guards *fakeGuards
	limits *fakeLimitLog
	trace  *fakeTrace
}

func loadConfig(t *testing.T, extra string) *config.Config {
	t.Helper()
	cfg, err := config.Load(strings.NewReader(testYAML+extra), nil)
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func newFixture(t *testing.T, extra string) *fixture {
	t.Helper()
	return newFixtureLogged(t, extra, slog.New(slog.DiscardHandler))
}

// fakeLimitLog collects the records; health is what the test sets.
type fakeLimitLog struct {
	mu       sync.Mutex
	records  []limitlog.Record
	health   limitlog.Health
	onHealth func()
}

func (f *fakeLimitLog) Append(r limitlog.Record) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.records = append(f.records, r)
}

func (f *fakeLimitLog) Health() limitlog.Health {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.health
}

func (f *fakeLimitLog) OnHealth(fn func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.onHealth = fn
}

func (f *fakeLimitLog) setHealth(h limitlog.Health) {
	f.mu.Lock()
	f.health = h
	fn := f.onHealth
	f.mu.Unlock()
	if fn != nil {
		fn()
	}
}

// fakeTrace is a trace switch that remembers who switched it.
type fakeTrace struct {
	mu       sync.Mutex
	on       bool
	sources  []string
	onChange func()
	err      error // of Set, which switches all the same
}

func (f *fakeTrace) Enabled() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.on
}

func (f *fakeTrace) Set(on bool, source string) error {
	f.mu.Lock()
	f.on = on
	f.sources = append(f.sources, source)
	fn, err := f.onChange, f.err
	f.mu.Unlock()
	if fn != nil {
		fn()
	}
	return err
}

func (f *fakeTrace) OnChange(fn func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.onChange = fn
}

// newFixtureLogged is newFixture with the coordinator's log going to log.
func newFixtureLogged(t *testing.T, extra string, log *slog.Logger) *fixture {
	t.Helper()
	cfg := loadConfig(t, extra)
	broker := newStubMQTT()
	clk := &clock{now: t0}
	haCfg := HARuntimeConfig(cfg, log)
	newRT := func() *publisher.Runtime { return publisher.New(hagomqtt.Split(broker, broker), haCfg) }
	rt := newRT()
	stCfg := StateConfig(cfg, log)
	stCfg.Clock = clk.Now
	src := &fakeSource{}
	src.set(initStatus(cs.LPC), initStatus(cs.LPP), eebus.BoxState{})
	guards := &fakeGuards{}
	limits := &fakeLimitLog{health: limitlog.Health{OK: true}}
	trc := &fakeTrace{}
	c := New(Deps{
		Cfg:          cfg,
		Source:       src,
		MQTT:         broker,
		Logger:       log,
		Now:          clk.Now,
		NewHARuntime: newRT,
		StatePlane:   publisher.StateFor(rt, stCfg),
		Guards:       guards,
		LimitLog:     limits,
		Trace:        trc,
	})
	return &fixture{c: c, broker: broker, src: src, clock: clk, cfg: cfg, guards: guards, limits: limits, trace: trc}
}

// run starts Run and stops it at cleanup.
func (f *fixture) run(t *testing.T) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- f.c.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("Run: %v", err)
		}
	})
}

func (f *fixture) topic(group []string, key string) string {
	return hass.StateTopic(f.cfg.MQTTTopic, ownSKI, group, key)
}

func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func ptr(v float64) *float64 { return &v }

// initStatus is the state of docs/state-machine.md at process start: init, the
// failsafe limit in force.
func initStatus(k cs.Kind) cs.Status {
	fs := 4200.0
	if k == cs.LPP {
		fs = 3000
	}
	return cs.Status{
		Kind: k, State: cs.Init, Since: t0,
		Effective: cs.Effective{Active: true, Value: fs},
		Failsafe:  ptr(fs), Duration: 2 * time.Hour,
	}
}

// fakeGuards records what the coordinator asks the guards to hold.
type fakeGuards struct {
	mu    sync.Mutex
	holds []map[string]any
}

func (g *fakeGuards) Hold(values map[string]any) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.holds = append(g.holds, values)
}

func (g *fakeGuards) Stop(context.Context) {}

func (g *fakeGuards) last() map[string]any {
	g.mu.Lock()
	defer g.mu.Unlock()
	if len(g.holds) == 0 {
		return nil
	}
	return g.holds[len(g.holds)-1]
}
