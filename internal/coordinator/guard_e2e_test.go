// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package coordinator

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"sukramj.dev/go-hamqtt/publisher"
	hagomqtt "sukramj.dev/go-hamqtt/publisher/gomqtt"
	"sukramj.dev/go-mqtt"

	"github.com/SukramJ/go-eebus2mqtt/internal/config"
	"github.com/SukramJ/go-eebus2mqtt/internal/cs"
	"github.com/SukramJ/go-eebus2mqtt/internal/eebus"
	"github.com/SukramJ/go-eebus2mqtt/internal/evcc"
	"github.com/SukramJ/go-eebus2mqtt/internal/hass"
)

// The broker scheme of go-mqtt: e2e/e2e_test.go:36-51 and :124-141 — the
// broker address comes from the environment, a missing or unreachable
// broker skips, and under the REQUIRE variable it fails instead. The
// mosquitto image of go-mqtt's Makefile:160-164
// (eclipse-mosquitto:2@sha256:fa12172a…) is the one to run it against.
const (
	envE2EMosquitto = "EEBUS_E2E_MOSQUITTO" // tcp://host:1883, anonymous
	envE2ERequire   = "EEBUS_E2E_REQUIRE"
	envGuardChild   = "EEBUS_E2E_GUARD_CHILD" // the topic root, set for the child process only
)

// guardKeepAlive is the keep-alive of every connection of the child: the
// broker publishes a Will at the latest 1.5 × keep-alive after the
// connection went silent (MQTT 5.0 §3.1.2.10); a SIGKILL closes the socket
// at once, so normally it is published immediately.
const guardKeepAlive = 30 * time.Second

func e2eBroker(t *testing.T) string {
	t.Helper()
	skip := func(format string, args ...any) {
		t.Helper()
		if os.Getenv(envE2ERequire) == "1" {
			t.Fatalf(format+" (%s=1: a broker is required)", append(args, envE2ERequire)...)
		}
		t.Skipf(format, args...)
	}
	raw := os.Getenv(envE2EMosquitto)
	if raw == "" {
		skip("%s not set, skipping", envE2EMosquitto)
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		skip("%s=%q is not a broker URL: %v", envE2EMosquitto, raw, err)
	}
	conn, err := net.DialTimeout("tcp", u.Host, 2*time.Second)
	if err != nil {
		skip("%s: broker not reachable at %s: %v", envE2EMosquitto, u.Host, err)
	}
	_ = conn.Close()
	return raw
}

// TestGuardWill_RealBroker (guard spec §4): a child process runs the main
// connection, the coordinator and the guard connections, publishes the
// unlimited row and prints "ready"; the parent kills it with SIGKILL and
// then reads the retained evcc topics — the broker must have written the
// failsafe row from the guards' Wills.
func TestGuardWill_RealBroker(t *testing.T) {
	if root := os.Getenv(envGuardChild); root != "" {
		guardChild(root)
		return
	}
	broker := e2eBroker(t)
	root := fmt.Sprintf("eebusguard%d", os.Getpid())
	mcp := hass.StateTopic(root, ownSKI, hass.GroupEVCCHEMS, evcc.KeyMaxConsumptionPower)
	limit := hass.StateTopic(root, ownSKI, hass.GroupEVCCHEMS, evcc.KeyLimit)
	t.Cleanup(func() { clearRetained(broker, root) })

	cmd := exec.Command(os.Args[0], "-test.run=^TestGuardWill_RealBroker$", "-test.count=1")
	cmd.Env = append(os.Environ(), envGuardChild+"="+root)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	ready := make(chan struct{})
	go func() {
		sc := bufio.NewScanner(stdout)
		for sc.Scan() {
			if sc.Text() == "ready" {
				close(ready)
			}
		}
	}()
	select {
	case <-ready:
	case <-time.After(20 * time.Second):
		_ = cmd.Process.Kill()
		t.Fatal("child never became ready")
	}
	if got := retainedVals(t, broker, mcp, limit); got[mcp] != 0.0 || got[limit] != false {
		_ = cmd.Process.Kill()
		t.Fatalf("before the kill: %v, want the unlimited row", got)
	}

	if err := cmd.Process.Signal(syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	_ = cmd.Wait()

	deadline := time.Now().Add(guardKeepAlive*3/2 + 5*time.Second)
	for {
		got := retainedVals(t, broker, mcp, limit)
		if got[mcp] == 4200.0 && got[limit] == true {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("after SIGKILL the broker holds %v, want maxconsumptionpower 4200 and limit true", got)
		}
		time.Sleep(500 * time.Millisecond)
	}
}

// guardChild is the bridge side, wired as cmd/eebus2mqtt wires it, over a
// fake Source in unlimited_controlled. It never returns: the parent kills it.
func guardChild(root string) {
	broker := os.Getenv(envE2EMosquitto)
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
	cfg := loadConfigOrDie("MQTT_TOPIC: " + root + "\n")
	ctx := context.Background()

	// The composition order of cmd/eebus2mqtt: the runtime (and its
	// Will) before the client that carries it.
	link := &DeferredTransport{}
	haCfg := HARuntimeConfig(cfg, log)
	newRT := func() *publisher.Runtime { return publisher.New(link, haCfg) }
	rt := newRT()
	will, err := rt.Will()
	if err != nil {
		panic(err)
	}
	client := mqtt.NewTCPClient(mqtt.TCPConfig{
		BrokerURL: broker, ClientID: root + "-main", KeepAlive: guardKeepAlive, CleanStart: true,
		Will:   &mqtt.Will{Topic: will.Topic, Payload: will.Payload, QoS: mqtt.QoS(will.QoS), Retain: will.Retain},
		Logger: log,
	})
	link.Wire(hagomqtt.Split(client, client))

	src := &fakeSource{}
	unl := func(k cs.Kind) cs.Status {
		s := initStatus(k)
		s.State, s.Effective = cs.UnlimitedControlled, cs.Effective{}
		return s
	}
	src.set(unl(cs.LPC), unl(cs.LPP), eebus.BoxState{Connected: true, SKI: boxSKI})

	var c *Coordinator
	var guardConnects atomic.Int32
	guards := NewGuards(ctx, GuardConfig{
		Base:           mqtt.TCPConfig{BrokerURL: broker, KeepAlive: guardKeepAlive, Logger: log},
		ClientIDPrefix: root + "-guard-",
		OnConnect: func(ctx context.Context) {
			guardConnects.Add(1)
			c.Republish(ctx)
		},
		Logger: log,
	})
	c = New(Deps{
		Cfg: cfg, Source: src, MQTT: client, Logger: log,
		NewHARuntime: newRT,
		StatePlane:   publisher.StateFor(rt, StateConfig(cfg, log)),
		Guards:       guards,
	})
	lc := mqtt.NewLifecycle(mqtt.DefaultLifecycle(), client)
	lc.OnConnect(c.PublishOnline)
	if err := lc.Start(ctx); err != nil {
		panic(err)
	}
	go func() { _ = c.Run(ctx) }()
	for guardConnects.Load() < int32(len(evcc.HEMSKeys())) {
		time.Sleep(20 * time.Millisecond)
	}
	// The last guard's republish is QoS 0; give it a moment on the wire.
	time.Sleep(300 * time.Millisecond)
	fmt.Println("ready")
	select {}
}

func loadConfigOrDie(extra string) *config.Config {
	cfg, err := config.Load(strings.NewReader(testYAML+extra), nil)
	if err != nil {
		panic(err)
	}
	return cfg
}

// retainedVals reads the `val` of each topic's retained message.
func retainedVals(t *testing.T, broker string, topics ...string) map[string]any {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cl := mqtt.NewTCPClient(mqtt.TCPConfig{BrokerURL: broker, CleanStart: true, Logger: slog.New(slog.DiscardHandler)})
	if err := cl.Connect(ctx); err != nil {
		t.Fatalf("reader connect: %v", err)
	}
	defer func() { _ = cl.Disconnect(context.Background()) }()
	got := make(chan *mqtt.Message, 16)
	for _, topic := range topics {
		if _, err := cl.Subscribe(ctx, topic, mqtt.QoS1, func(m *mqtt.Message) { got <- m }); err != nil {
			t.Fatalf("subscribe %s: %v", topic, err)
		}
	}
	out := map[string]any{}
	timeout := time.After(time.Second)
	for len(out) < len(topics) {
		select {
		case m := <-got:
			var obj struct {
				Val any `json:"val"`
			}
			if json.Unmarshal(m.Payload, &obj) == nil {
				out[m.Topic] = obj.Val
			} else {
				out[m.Topic] = string(m.Payload)
			}
		case <-timeout:
			return out
		}
	}
	return out
}

// clearRetained removes what the test left on the broker.
func clearRetained(broker, root string) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cl := mqtt.NewTCPClient(mqtt.TCPConfig{BrokerURL: broker, CleanStart: true, Logger: slog.New(slog.DiscardHandler)})
	if cl.Connect(ctx) != nil {
		return
	}
	defer func() { _ = cl.Disconnect(context.Background()) }()
	var (
		mu     sync.Mutex
		topics []string
	)
	_, _ = cl.Subscribe(ctx, root+"/#", mqtt.QoS1, func(m *mqtt.Message) {
		if m.Retain && len(m.Payload) > 0 {
			mu.Lock()
			topics = append(topics, m.Topic)
			mu.Unlock()
		}
	})
	time.Sleep(500 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	for _, topic := range topics {
		_ = cl.Publish(ctx, topic, nil, mqtt.QoS1, true)
	}
}
