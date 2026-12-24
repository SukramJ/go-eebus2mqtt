// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"gopkg.in/yaml.v3"
	"sukramj.dev/go-mqtt"

	"github.com/SukramJ/go-eebus2mqtt/internal/hass"
)

// The published ports of compose.yaml.
const (
	brokerURL    = "tcp://127.0.0.1:11883"
	boxURL       = "ws://127.0.0.1:7080/ws"
	evccURL      = "http://127.0.0.1:17070"
	evccRelayURL = "http://127.0.0.1:17071"

	root = "eebus" // MQTT_TOPIC's default, as docs/evcc.md uses it
)

// bridgeURL is compose.yaml's; TestAddon goes through Ingress instead.
var bridgeURL = "http://127.0.0.1:18080"

func compose(args ...string) (string, error) {
	cmd := exec.Command("docker", append([]string{"compose", "--ansi=never", "--progress=quiet", "--profile=ui"}, args...)...)
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if err := cmd.Run(); err != nil {
		return out.String(), fmt.Errorf("docker compose %s: %w\n%s", strings.Join(args, " "), err, errOut.String())
	}
	return out.String(), nil
}

func mustCompose(t *testing.T, args ...string) {
	t.Helper()
	if _, err := compose(args...); err != nil {
		t.Fatal(err)
	}
}

// eventually polls check until it returns nil.
func eventually(t *testing.T, within time.Duration, what string, check func() error) {
	t.Helper()
	start := time.Now()
	for {
		err := check()
		if err == nil {
			t.Logf("%s: after %s", what, time.Since(start).Round(100*time.Millisecond))
			return
		}
		if time.Since(start) > within {
			t.Fatalf("%s: not within %s: %v", what, within, err)
		}
		time.Sleep(300 * time.Millisecond)
	}
}

// --- broker ---

// topics keeps the last payload of every topic under the bridge's name.
type topics struct {
	client *mqtt.TCPClient
	mu     sync.Mutex
	last   map[string][]byte
}

func watch(t *testing.T) *topics {
	t.Helper()
	w := &topics{last: map[string][]byte{}}
	eventually(t, 30*time.Second, "broker", func() error {
		w.client = mqtt.NewTCPClient(mqtt.TCPConfig{BrokerURL: brokerURL, CleanStart: true, KeepAlive: 30 * time.Second, Logger: slog.New(slog.DiscardHandler)})
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return w.client.Connect(ctx)
	})
	t.Cleanup(func() { _ = w.client.Disconnect(context.Background()) })
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := w.client.Subscribe(ctx, root+"/#", mqtt.QoS1, func(m *mqtt.Message) {
		w.mu.Lock()
		defer w.mu.Unlock()
		w.last[m.Topic] = bytes.Clone(m.Payload)
	}); err != nil {
		t.Fatal(err)
	}
	return w
}

// val is the topic's value: `.val` of a status object, else the payload.
func (w *topics) val(topic string) any {
	w.mu.Lock()
	defer w.mu.Unlock()
	p, ok := w.last[topic]
	if !ok {
		return nil
	}
	var obj struct {
		Val any `json:"val"`
	}
	if json.Unmarshal(p, &obj) == nil {
		return obj.Val
	}
	return string(p)
}

func (w *topics) want(topic string, want any) func() error {
	return func() error {
		if got := w.val(topic); got != want {
			return fmt.Errorf("%s is %v, want %v", topic, got, want)
		}
		return nil
	}
}

func (w *topics) publish(t *testing.T, topic, payload string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := w.client.Publish(ctx, topic, []byte(payload), mqtt.QoS1, false); err != nil {
		t.Fatal(err)
	}
}

// --- control box ---

// Message types of the box's web socket (controlbox at the commit of
// controlbox/Dockerfile: frontend.go:25-63). Its web page sends the same
// ones (frontend/src/components/ControlBoxPanel.vue).
const (
	boxQRCode              = 1
	boxGetServiceList      = 4
	boxSelectService       = 5
	boxSetConsumptionLimit = 9
	boxGetConsumptionLimit = 10
	boxSetProductionLimit  = 11
	boxGetPower            = 30
)

type boxLimit struct {
	Value    float64
	Duration int64 // seconds
	IsActive bool
}

// boxMessage is the part of the box's Message (frontend.go:89-101) read here.
type boxMessage struct {
	SKI         string `json:",omitempty"`
	Type        int
	Text        string    `json:",omitempty"`
	Limit       *boxLimit `json:",omitempty"`
	Value       float64   `json:",omitempty"`
	UseCase     string    `json:",omitempty"`
	ServiceList []struct {
		SKI string `json:"ski"`
	} `json:",omitempty"`
}

// box is the control box simulator, driven like its web page drives it.
type box struct {
	ski  string
	mu   sync.Mutex
	conn *websocket.Conn
	last map[string]boxMessage // by type and use case
}

func boxKey(typ int, useCase string) string { return fmt.Sprintf("%d %s", typ, useCase) }

// dial opens the web socket; what an earlier one delivered is forgotten.
func (b *box) dial(t *testing.T) {
	t.Helper()
	b.close()
	eventually(t, 30*time.Second, "control box", func() error {
		conn, resp, err := websocket.DefaultDialer.Dial(boxURL, nil)
		if err != nil {
			return err
		}
		_ = resp.Body.Close()
		b.mu.Lock()
		b.conn, b.last = conn, map[string]boxMessage{}
		b.mu.Unlock()
		go b.read(conn)
		return nil
	})
}

func (b *box) read(conn *websocket.Conn) {
	for {
		var m boxMessage
		if err := conn.ReadJSON(&m); err != nil {
			return
		}
		b.mu.Lock()
		if b.conn == conn {
			b.last[boxKey(m.Type, m.UseCase)] = m
		}
		b.mu.Unlock()
	}
}

func (b *box) close() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.conn != nil {
		_ = b.conn.Close()
		b.conn = nil
	}
}

func (b *box) got(typ int, useCase string) (boxMessage, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	m, ok := b.last[boxKey(typ, useCase)]
	return m, ok
}

func (b *box) send(t *testing.T, m boxMessage) {
	t.Helper()
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.conn.WriteJSON(m); err != nil {
		t.Fatalf("control box: %v", err)
	}
}

var skiField = regexp.MustCompile(`SKI:([0-9A-Fa-f ]+);`)

// readSKI takes the box's SKI from the QR text it sends on every new socket
// (frontend.go: serveWs, sendData).
func (b *box) readSKI(t *testing.T) {
	t.Helper()
	eventually(t, 10*time.Second, "SKI of the control box", func() error {
		m, _ := b.got(boxQRCode, "")
		f := skiField.FindStringSubmatch(m.Text)
		if f == nil {
			return fmt.Errorf("QR text %q", m.Text)
		}
		b.ski = strings.ToLower(strings.ReplaceAll(f[1], " ", ""))
		return nil
	})
}

// --- bridge ---

func bridgeCall(method, path string, body, into any) error {
	var r io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		r = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, bridgeURL+path, r)
	if err != nil {
		return err
	}
	req.SetBasicAuth("e2e", "e2e") // compose.yaml
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", strings.TrimSuffix(bridgeURL, "/ingress"))
	}
	return call(req, into)
}

func call(req *http.Request, into any) error {
	c := http.Client{Timeout: 5 * time.Second}
	resp, err := c.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s: %s: %s", req.URL.Path, resp.Status, bytes.TrimSpace(b))
	}
	if into == nil {
		return nil
	}
	return json.Unmarshal(b, into)
}

type pairingState struct {
	SKI     string `json:"ski"`
	Pending []struct {
		SKI string `json:"ski"`
	} `json:"pending"`
	Trusted []struct {
		SKI       string `json:"ski"`
		Connected bool   `json:"connected"`
	} `json:"trusted"`
}

// --- evcc ---

// hemsStatus is evcc's own HEMS state (evcc 0.321.1: cmd/root.go:398-414),
// which it publishes with every pass of the HEMS.
type hemsStatus struct {
	Dimmed              *bool    `json:"dimmed"`
	Curtailed           *int     `json:"curtailed"`
	MaxConsumptionPower *float64 `json:"maxConsumptionPower"`
}

func evccHEMS(base string) (hemsStatus, error) {
	req, err := http.NewRequest(http.MethodGet, base+"/api/state", http.NoBody)
	if err != nil {
		return hemsStatus{}, err
	}
	var state struct {
		HEMS struct {
			Status hemsStatus `json:"status"`
		} `json:"hems"`
	}
	if err := call(req, &state); err != nil {
		return hemsStatus{}, err
	}
	if state.HEMS.Status.MaxConsumptionPower == nil {
		return hemsStatus{}, errors.New("evcc states no HEMS limit yet")
	}
	return state.HEMS.Status, nil
}

// evccConfig is a hems block of docs/evcc.md with the two values the page
// asks to replace, the bridge's SKI and the broker. The grid meter is left
// out: the page keeps it for a box that offers MGCP data, this one does not.
func evccConfig(page []byte, hemsType, ski string) ([]byte, error) {
	for _, m := range regexp.MustCompile("(?s)```yaml\n(.*?)```").FindAllSubmatch(bytes.ReplaceAll(page, []byte("\r\n"), []byte("\n")), -1) {
		text := strings.ReplaceAll(string(m[1]), "0123456789abcdef0123456789abcdef01234567", ski)
		var doc map[string]any
		if err := yaml.Unmarshal([]byte(text), &doc); err != nil {
			return nil, err
		}
		if h, _ := doc["hems"].(map[string]any); h["type"] != hemsType {
			continue
		}
		delete(doc, "meters")
		doc["mqtt"] = map[string]any{"broker": "mosquitto:1883", "topic": "evcc-" + hemsType}
		doc["site"] = map[string]any{"title": "E2E"}
		return yaml.Marshal(doc)
	}
	return nil, fmt.Errorf("docs/evcc.md has no hems block of type %s", hemsType)
}

func startEVCC(t *testing.T, service, hemsType, ski string) {
	t.Helper()
	page, err := os.ReadFile("../../docs/evcc.md")
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := evccConfig(page, hemsType, ski)
	if err != nil {
		t.Fatal(err)
	}
	// Copied, not mounted, and from here: Docker as a snap sees neither /tmp
	// nor hidden directories.
	f, err := os.CreateTemp(".", "evcc-*.yaml")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Remove(f.Name()) }()
	_, werr := f.Write(cfg)
	if err := errors.Join(werr, f.Chmod(0o644), f.Close()); err != nil {
		t.Fatal(err)
	}
	mustCompose(t, "create", service)
	mustCompose(t, "cp", f.Name(), service+":/etc/evcc.yaml")
	mustCompose(t, "start", service)
}

// --- the chain ---

type stack struct {
	mqtt *topics
	box  box
	own  string // the bridge's SKI
}

func (s *stack) topic(group []string, key string) string {
	return hass.StateTopic(root, s.own, group, key)
}

// up starts everything from nothing: broker, box, bridge, then both evcc
// while the bridge has no box yet (docs/evcc.md: the topics exist from the
// first start, and evcc's custom HEMS does not start without them).
func up(t *testing.T) *stack {
	t.Helper()
	mustCompose(t, "down", "--volumes")
	mustCompose(t, "up", "--detach", "mosquitto", "controlbox", "bridge")
	s := &stack{mqtt: watch(t)}
	t.Cleanup(s.box.close)
	s.box.dial(t)
	s.box.readSKI(t)
	eventually(t, 30*time.Second, "bridge", func() error {
		var p pairingState
		err := bridgeCall(http.MethodGet, "/api/pairing", nil, &p)
		s.own = p.SKI
		return err
	})
	eventually(t, 10*time.Second, "evcc topics before any pairing", s.mqtt.want(s.topic(hass.GroupEVCCHEMS, "maxconsumptionpower"), 4200.0))
	startEVCC(t, "evcc", "custom", s.own)
	startEVCC(t, "evcc-relay", "relay", s.own)
	return s
}

// pair goes the way of the two web pages: the box finds the bridge by mDNS,
// its user selects it, the bridge shows the request, its user accepts.
func (s *stack) pair(t *testing.T) {
	t.Helper()
	eventually(t, 60*time.Second, "the box sees the bridge by mDNS", func() error {
		s.box.send(t, boxMessage{Type: boxGetServiceList})
		m, _ := s.box.got(boxGetServiceList, "")
		for _, svc := range m.ServiceList {
			if strings.EqualFold(svc.SKI, s.own) {
				return nil
			}
		}
		return fmt.Errorf("the box lists %d other services", len(m.ServiceList))
	})
	s.box.send(t, boxMessage{Type: boxSelectService, Text: s.own})
	eventually(t, 60*time.Second, "the bridge shows the request", func() error {
		var p pairingState
		if err := bridgeCall(http.MethodGet, "/api/pairing", nil, &p); err != nil {
			return err
		}
		if len(p.Trusted) != 0 {
			t.Fatalf("the bridge trusts %v without anyone accepting", p.Trusted)
		}
		for _, q := range p.Pending {
			if strings.EqualFold(q.SKI, s.box.ski) {
				return nil
			}
		}
		return errors.New("no pending request of the box")
	})
	if err := bridgeCall(http.MethodPost, "/api/pairing/accept", map[string]string{"ski": s.box.ski}, nil); err != nil {
		t.Fatal(err)
	}
	s.connected(t, time.Time{})
}

// connected waits for the box's link and for a heartbeat after since: only
// then does the bridge take a limit (plan §4).
func (s *stack) connected(t *testing.T, since time.Time) {
	t.Helper()
	eventually(t, 90*time.Second, "box connected, heartbeat", func() error {
		if err := s.mqtt.want(hass.StateTopic(root, s.box.ski, hass.GroupDevice, "connected"), true)(); err != nil {
			return err
		}
		last, _ := s.mqtt.val(s.topic(hass.GroupCS, "heartbeat_last")).(string)
		at, err := time.Parse(time.RFC3339, last)
		if err != nil || !at.After(since) {
			return fmt.Errorf("last heartbeat %q", last)
		}
		return nil
	})
}

// dump prints the end of every container's log after a failure.
func dump(t *testing.T) {
	t.Helper()
	if !t.Failed() {
		return
	}
	out, err := compose("logs", "--no-color", "--tail=60")
	t.Logf("container logs (%v):\n%s", err, out)
}
