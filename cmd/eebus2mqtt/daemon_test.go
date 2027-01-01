// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"sukramj.dev/go-mqtt/protocol"
)

// These tests run the whole daemon. eeBUS announces itself on the loopback
// interface only.

// logBuffer is the daemon's log.
type logBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *logBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *logBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// freeAddr is an address nobody listens on.
func freeAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	return ln.Addr().String()
}

func port(t *testing.T, addr string) string {
	t.Helper()
	_, p, err := net.SplitHostPort(addr)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func loopback(t *testing.T) string {
	t.Helper()
	all, err := net.Interfaces()
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(all, func(i net.Interface) bool { return i.Flags&net.FlagLoopback != 0 })
	if i < 0 {
		t.Skip("no loopback interface")
	}
	return all[i].Name
}

// startDaemon runs the daemon; stop ends it and waits.
func startDaemon(t *testing.T, webBind, broker string) (logged *logBuffer, stop func()) {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(path, fmt.Appendf(nil, "MQTT_SERVER: 127.0.0.1\nMQTT_PORT: %s\n"+
		"CONTRACTUAL_CONSUMPTION_NOMINAL_MAX: 11000\nFAILSAFE_CONSUMPTION_ACTIVE_POWER_LIMIT: 4200\nDATA_DIR: %s\n"+
		"SHIP_PORT: %s\nSHIP_INTERFACES: [%s]\nMDNS_PROVIDER: zeroconf\nWEB_ENABLE: true\nWEB_BIND: %s\n",
		port(t, broker), dir, port(t, freeAddr(t)), loopback(t), webBind), 0o600); err != nil {
		t.Fatal(err)
	}
	logged = &logBuffer{}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- run(ctx, []string{"--config", path}, io.Discard, logged) }()
	var once sync.Once
	stop = func() {
		once.Do(func() {
			cancel()
			select {
			case err := <-done:
				if fatalErr(err) {
					t.Errorf("run: %v", err)
				}
			case <-time.After(9 * time.Second):
				t.Errorf("the daemon takes longer to stop than docker waits; log:\n%s", logged)
			}
		})
	}
	t.Cleanup(stop)
	return logged, stop
}

func waitUntil(t *testing.T, what string, logged *logBuffer, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(15 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("timed out waiting for %s; log:\n%s", what, logged)
}

// fetch is a GET of the page, or 0 when it does not answer.
func fetch(t *testing.T, url string) (code int, body string) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, url, http.NoBody)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, ""
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

// Without a broker the page is there and says so, and the limitation log is
// written. The health check stays green: starting the bridge again would not
// bring the broker back. Bite: start the page after the first connect.
func TestThePageRunsWithoutABroker(t *testing.T) {
	t.Parallel()
	bind := freeAddr(t)
	logged, _ := startDaemon(t, bind, freeAddr(t))
	var code int
	var body string
	waitUntil(t, "the page", logged, func() bool {
		code, body = fetch(t, "http://"+bind+"/api/health")
		return code != 0
	})
	if code != http.StatusOK || !strings.Contains(body, `"health.mqtt"`) || strings.Contains(body, `"val.connected"`) {
		t.Errorf("health = %d %s, want 200 and the missing broker", code, body)
	}
	waitUntil(t, "the coordinator", logged, func() bool { return strings.Contains(logged.String(), "coordinator.starting") })
}

// Another program holds the page's port: the bridge works without the page.
// Bite: return the web server's error.
func TestATakenWebPortDoesNotEndTheBridge(t *testing.T) {
	t.Parallel()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	b := startBroker(t)
	logged, _ := startDaemon(t, ln.Addr().String(), b.addr)
	waitUntil(t, "evcc's limit", logged, func() bool { return b.index("publish", "/maxconsumptionpower") >= 0 })
	_ = ln.Close()
	waitUntil(t, "the page", logged, func() bool {
		code, _ := fetch(t, "http://"+ln.Addr().String()+"/api/health")
		return code == http.StatusOK
	})
}

// broker is as much of one as the daemon needs, and notes what arrives.
type broker struct {
	addr string
	mu   sync.Mutex
	got  []string
	main net.Conn
	// refuseMain drops the daemon's main connection and every new one.
	refuseMain bool
}

func startBroker(t *testing.T) *broker {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	b := &broker{addr: ln.Addr().String()}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go b.serve(conn)
		}
	}()
	return b
}

func (b *broker) note(kind, what string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.got = append(b.got, kind+" "+what)
}

// index is the place of the first note of this kind with this end, or -1.
func (b *broker) index(kind, end string) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return slices.IndexFunc(b.got, func(s string) bool { return strings.HasPrefix(s, kind+" ") && strings.HasSuffix(s, end) })
}

// guards counts the notes of this kind from guard connections.
func (b *broker) guards(kind string) (n int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, s := range b.got {
		if strings.HasPrefix(s, kind+" ") && strings.Contains(s, "-guard-") {
			n++
		}
	}
	return n
}

func (b *broker) dropMain() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.refuseMain = true
	_ = b.main.Close()
}

func (b *broker) serve(conn net.Conn) {
	defer func() { _ = conn.Close() }()
	id := ""
	for {
		f, err := protocol.ReadFrame(conn, 1<<20)
		if err != nil {
			return
		}
		var answer []byte
		switch f.PacketType() {
		case protocol.Connect:
			// protocol name (6), version, flags, keep-alive (2), properties
			rest := f.Body[10:]
			rest = rest[1+int(rest[0]):]
			id = string(rest[2 : 2+binary.BigEndian.Uint16(rest)])
			b.mu.Lock()
			guard := strings.Contains(id, "-guard-")
			if !guard {
				b.main = conn
			}
			refused := !guard && b.refuseMain
			b.mu.Unlock()
			if refused {
				return
			}
			b.note("connect", id)
			answer = []byte{0x20, 3, 0, 0, 0}
		case protocol.Publish:
			n := int(binary.BigEndian.Uint16(f.Body))
			b.note("publish", string(f.Body[2:2+n]))
			if f.Header&0x06 != 0 {
				answer = []byte{0x40, 2, f.Body[2+n], f.Body[3+n]}
			}
		case protocol.Subscribe:
			answer = []byte{0x90, 4, f.Body[0], f.Body[1], 0, 1}
		case protocol.Unsubscribe:
			answer = []byte{0xB0, 4, f.Body[0], f.Body[1], 0, 0}
		case protocol.Pingreq:
			answer = []byte{0xD0, 0}
		case protocol.Disconnect:
			b.note("disconnect", id)
			return
		default:
		}
		if _, err := conn.Write(answer); err != nil {
			return
		}
	}
}

// On a stop the failsafe row goes out while the guards still hold their
// Wills: a stop cut short before it must leave the Wills to speak.
// Bite: end the guards with the run.
func TestTheGuardsOutliveTheRow(t *testing.T) {
	t.Parallel()
	b := startBroker(t)
	logged, stop := startDaemon(t, freeAddr(t), b.addr)
	waitUntil(t, "the guards", logged, func() bool { return b.guards("connect") > 0 && b.index("publish", "/info") >= 0 })
	time.Sleep(200 * time.Millisecond) // the first snapshot is out
	b.mu.Lock()
	b.got = nil
	b.mu.Unlock()
	stop()
	b.mu.Lock()
	defer b.mu.Unlock()
	guard := slices.IndexFunc(b.got, func(s string) bool { return strings.HasPrefix(s, "disconnect ") && strings.Contains(s, "-guard-") })
	offline := slices.IndexFunc(b.got, func(s string) bool { return strings.HasSuffix(s, "/connected") })
	if offline < 0 || guard < offline {
		t.Errorf("order on the stop: %v; want the row and `connected`, then the guards", b.got)
	}
}

// The main connection is gone when the bridge stops, so the row cannot go
// out: no guard may withdraw its Will.
// Bite: stop the guards whatever PublishOffline says.
func TestTheWillsSpeakWhenTheRowCannot(t *testing.T) {
	t.Parallel()
	b := startBroker(t)
	bind := freeAddr(t)
	logged, stop := startDaemon(t, bind, b.addr)
	connected := func() bool {
		code, body := fetch(t, "http://"+bind+"/api/health")
		return code == http.StatusOK && strings.Contains(body, `"val.connected"`) // no box: only the broker
	}
	waitUntil(t, "the guards", logged, func() bool { return b.guards("connect") > 0 && connected() })
	b.dropMain()
	waitUntil(t, "the loss on the page", logged, func() bool { return !connected() })
	stop()
	if n := b.guards("disconnect"); n != 0 {
		t.Errorf("%d guards withdrew their Will", n)
	}
	if !strings.Contains(logged.String(), "offline_not_sent") {
		t.Errorf("nothing in the log:\n%s", logged)
	}
}
