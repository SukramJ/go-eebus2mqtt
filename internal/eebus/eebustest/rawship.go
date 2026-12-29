// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package eebustest

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"sync"
	"testing"
	"time"

	shipapi "github.com/enbility/ship-go/api"
	"github.com/enbility/ship-go/cert"
	shipmodel "github.com/enbility/ship-go/model"
	"github.com/enbility/ship-go/ship"
	"github.com/gorilla/websocket"

	"github.com/SukramJ/go-eebus2mqtt/internal/eebus"
)

// RawIdentity is the certificate of a raw SHIP peer.
type RawIdentity struct {
	certificate tls.Certificate
	ski         string
}

// NewRawIdentity creates a certificate as ship-go does.
func NewRawIdentity(tb testing.TB) RawIdentity {
	tb.Helper()
	c, err := cert.CreateCertificate("", "Demo", "DE", "RAWPEER")
	if err != nil {
		tb.Fatal(err)
	}
	ski, err := eebus.SKI(c)
	if err != nil {
		tb.Fatal(err)
	}
	return RawIdentity{certificate: c, ski: ski}
}

// SKI is the SKI of the certificate.
func (i RawIdentity) SKI() string { return i.ski }

// tls is the configuration for both roles; the values are those of
// ship-go's server and dialer (hub/hub_connections_server.go:93-105,
// hub/hub_connections_client.go:58-68).
func (i RawIdentity) tls() *tls.Config {
	return &tls.Config{
		Certificates:       []tls.Certificate{i.certificate},
		ClientAuth:         tls.RequireAnyClientCert,
		CipherSuites:       cert.CipherSuites, //nolint:gosec // the suites SHIP names
		MinVersion:         tls.VersionTLS12,
		InsecureSkipVerify: true, //nolint:gosec // the peer is the test tool; SHIP certificates are self-signed
	}
}

// RawFrame is one binary websocket message: the SHIP type byte and value.
type RawFrame struct {
	At   time.Time
	Data []byte
}

// Type is the SHIP message type; only valid on a non-empty frame.
func (f RawFrame) Type() byte { return f.Data[0] }

// Decode reads the value, EEBUS-JSON, into v.
func (f RawFrame) Decode(v any) error {
	return json.Unmarshal(ship.JsonFromEEBUSJson(f.Data[1:]), v)
}

// Root is the root tag of a frame with a JSON value, "" for any other.
func (f RawFrame) Root() string {
	var m map[string]json.RawMessage
	if len(f.Data) < 2 || f.Decode(&m) != nil || len(m) != 1 {
		return ""
	}
	for k := range m {
		return k
	}
	return ""
}

func (f RawFrame) String() string {
	if len(f.Data) > 2 {
		return fmt.Sprintf("type %d %s", f.Data[0], f.Data[1:])
	}
	return fmt.Sprintf("% x", f.Data)
}

// RawPeer is one SHIP connection without any SHIP logic: it records what the
// other side sends, with times, and sends only what the test tells it to.
// Websocket ping, pong and close are answered by gorilla/websocket.
type RawPeer struct {
	// Began is before the TLS handshake (client) or the upgrade's answer
	// (server), so no timer of the other side started earlier.
	Began time.Time
	// Opened is when the websocket was up.
	Opened time.Time

	conn *websocket.Conn

	mu       sync.Mutex
	log      []RawFrame
	next     int // the first frame of log not yet handed out
	closedAt time.Time
}

func newRawPeer(tb testing.TB, conn *websocket.Conn, began time.Time) *RawPeer {
	tb.Helper()
	p := &RawPeer{Began: began, Opened: time.Now(), conn: conn}
	done := make(chan struct{})
	go func() {
		defer close(done)
		p.receive()
	}()
	tb.Cleanup(func() {
		_ = conn.Close()
		<-done
	})
	return p
}

// receive records until TCP/TLS is closed; a websocket close frame alone
// is not that.
func (p *RawPeer) receive() {
	for {
		typ, b, err := p.conn.ReadMessage()
		if err != nil {
			break
		}
		if typ == websocket.BinaryMessage {
			p.mu.Lock()
			p.log = append(p.log, RawFrame{At: time.Now(), Data: b})
			p.mu.Unlock()
		}
	}
	_, _ = io.Copy(io.Discard, p.conn.NetConn())
	p.mu.Lock()
	p.closedAt = time.Now()
	p.mu.Unlock()
}

// DialRaw connects as SHIP client to the hub at 127.0.0.1:port, retrying
// for 10 s while it does not listen yet.
func DialRaw(tb testing.TB, id RawIdentity, port int) *RawPeer {
	tb.Helper()
	dialer := websocket.Dialer{
		TLSClientConfig:  id.tls(),
		Subprotocols:     []string{shipapi.ShipWebsocketSubProtocol},
		HandshakeTimeout: 10 * time.Second,
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		began := time.Now()
		conn, resp, err := dialer.DialContext(context.Background(), fmt.Sprintf("wss://127.0.0.1:%d/ship/", port), nil)
		if resp != nil {
			_ = resp.Body.Close()
		}
		if err == nil {
			return newRawPeer(tb, conn, began)
		}
		if time.Now().After(deadline) {
			tb.Fatalf("raw SHIP dial: %v", err)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// RawServer is a SHIP server that hands out its first connection as a
// RawPeer and refuses every further one.
type RawServer struct {
	port  int
	first chan *RawPeer
}

// ListenRaw starts the server on a free port of 127.0.0.1.
func ListenRaw(tb testing.TB, id RawIdentity) *RawServer {
	tb.Helper()
	var lc net.ListenConfig
	l, err := lc.Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		tb.Fatal(err)
	}
	addr, ok := l.Addr().(*net.TCPAddr)
	if !ok {
		tb.Fatalf("listener address %v is not TCP", l.Addr())
	}
	s := &RawServer{port: addr.Port, first: make(chan *RawPeer, 1)}
	var once sync.Once
	upgrader := websocket.Upgrader{Subprotocols: []string{shipapi.ShipWebsocketSubProtocol}}
	srv := &http.Server{
		ReadHeaderTimeout: 10 * time.Second,
		TLSConfig:         id.tls(),
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			taken := true
			once.Do(func() { taken = false })
			if taken {
				http.Error(w, "one connection only", http.StatusServiceUnavailable)
				return
			}
			began := time.Now()
			conn, err := upgrader.Upgrade(w, r, nil)
			if err != nil {
				tb.Errorf("raw SHIP upgrade: %v", err)
				return
			}
			s.first <- newRawPeer(tb, conn, began)
		}),
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		if err := srv.ServeTLS(l, "", ""); err != nil && !errors.Is(err, http.ErrServerClosed) {
			tb.Errorf("raw SHIP server: %v", err)
		}
	}()
	tb.Cleanup(func() {
		_ = srv.Close()
		<-done
	})
	return s
}

// Port is the port the server listens on.
func (s *RawServer) Port() int { return s.port }

// Accept waits for the first connection.
func (s *RawServer) Accept(tb testing.TB, within time.Duration) *RawPeer {
	tb.Helper()
	select {
	case p := <-s.first:
		return p
	case <-time.After(within):
		tb.Fatalf("no SHIP connection within %s", within)
		return nil
	}
}

// Send writes one binary websocket message.
func (p *RawPeer) Send(tb testing.TB, b []byte) {
	tb.Helper()
	if err := p.conn.WriteMessage(websocket.BinaryMessage, b); err != nil {
		tb.Fatalf("raw SHIP send: %v", err)
	}
}

// SendControl writes a control message, as EEBUS-JSON.
func (p *RawPeer) SendControl(tb testing.TB, v any) {
	tb.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		tb.Fatal(err)
	}
	p.Send(tb, append([]byte{shipmodel.MsgTypeControl}, eebusJSON(tb, b)...))
}

// SendSpine writes a data message around a SPINE datagram in plain JSON.
func (p *RawPeer) SendSpine(tb testing.TB, datagram []byte) {
	tb.Helper()
	value := fmt.Sprintf(`{"data":[{"header":[{"protocolId":%q}]},{"payload":%s}]}`, shipmodel.ShipProtocolId, eebusJSON(tb, datagram))
	p.Send(tb, append([]byte{shipmodel.MsgTypeData}, value...))
}

func eebusJSON(tb testing.TB, b []byte) string {
	tb.Helper()
	s, err := ship.JsonIntoEEBUSJson(b)
	if err != nil {
		tb.Fatal(err)
	}
	return s
}

// Next is the next frame, false if none came within that time or before
// the connection was closed.
func (p *RawPeer) Next(within time.Duration) (RawFrame, bool) {
	return p.Find(within, func(RawFrame) bool { return true })
}

// Find is the next frame that matches; it drops those before it.
func (p *RawPeer) Find(within time.Duration, match func(RawFrame) bool) (RawFrame, bool) {
	deadline := time.Now().Add(within)
	for {
		p.mu.Lock()
		for p.next < len(p.log) {
			f := p.log[p.next]
			p.next++
			if match(f) {
				p.mu.Unlock()
				return f, true
			}
		}
		closed := !p.closedAt.IsZero()
		p.mu.Unlock()
		if closed || time.Now().After(deadline) {
			return RawFrame{}, false
		}
		time.Sleep(2 * time.Millisecond)
	}
}

// ClosedBy reports whether the other side closed TCP/TLS by then, and when;
// it waits no longer than needed.
func (p *RawPeer) ClosedBy(then time.Time) (time.Time, bool) {
	for {
		p.mu.Lock()
		at := p.closedAt
		p.mu.Unlock()
		if !at.IsZero() {
			return at, !at.After(then)
		}
		if time.Now().After(then) {
			return time.Time{}, false
		}
		time.Sleep(2 * time.Millisecond)
	}
}
