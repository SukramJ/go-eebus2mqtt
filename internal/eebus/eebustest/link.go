// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors. Portions derived from evcc, Copyright evcc.io (andig, naltatis, premultiply), MIT.

package eebustest

import (
	"context"
	"fmt"
	"net"
	"sync"
	"testing"
	"time"

	shipapi "github.com/enbility/ship-go/api"
	spineapi "github.com/enbility/spine-go/api"

	"github.com/SukramJ/go-eebus2mqtt/internal/eebus"
	"github.com/SukramJ/go-eebus2mqtt/internal/trace"
)

// latency is how long a message takes. A network's is never zero, and the
// library relies on it: it notes a read as unanswered, and its caller
// registers for the answer, only after sending (spine-go v0.8.0:
// spine/send.go:188-193). An answer that is faster leaves the note behind,
// and every later identical read is dropped as a repetition.
const latency = 5 * time.Millisecond

type queued struct {
	text []byte
	due  time.Time
}

// pipe carries the SPINE messages one device writes to the other device's
// reader, in order, on its own goroutine. The queue is unbounded so a
// writer never blocks while it holds library locks.
type pipe struct {
	mu     sync.Mutex
	queue  []queued
	target shipapi.ShipConnectionDataReaderInterface
	signal chan struct{}
	done   chan struct{}
	exited chan struct{}

	written, delivered func([]byte) // see Record; nil: none
}

var _ shipapi.ShipConnectionDataWriterInterface = (*pipe)(nil)

func newPipe() *pipe {
	p := &pipe{signal: make(chan struct{}, 1), done: make(chan struct{}), exited: make(chan struct{})}
	go p.run()
	return p
}

func (p *pipe) WriteShipMessageWithPayload(msg []byte) {
	b := append([]byte(nil), msg...)
	p.mu.Lock()
	if p.written != nil {
		p.written(b)
	}
	p.queue = append(p.queue, queued{b, time.Now().Add(latency)})
	p.mu.Unlock()
	p.wake()
}

func (p *pipe) setTarget(r shipapi.ShipConnectionDataReaderInterface) {
	p.mu.Lock()
	p.target = r
	p.mu.Unlock()
	p.wake()
}

func (p *pipe) wake() {
	select {
	case p.signal <- struct{}{}:
	default:
	}
}

func (p *pipe) run() {
	defer close(p.exited)
	for {
		select {
		case <-p.done:
			return
		case <-p.signal:
		}
		for {
			p.mu.Lock()
			if p.target == nil || len(p.queue) == 0 {
				p.mu.Unlock()
				break
			}
			msg, target := p.queue[0], p.target
			p.queue = p.queue[1:]
			p.mu.Unlock()
			select {
			case <-p.done:
				return
			case <-time.After(time.Until(msg.due)):
			}
			if p.delivered != nil {
				p.delivered(msg.text)
			}
			target.HandleShipPayloadMessage(msg.text)
		}
	}
}

func (p *pipe) close() {
	select {
	case <-p.done:
	default:
		close(p.done)
	}
	<-p.exited
}

// Link is a SHIP-less connection between two local SPINE devices.
type Link struct {
	once       sync.Once
	a, b       spineapi.DeviceLocalInterface
	skiA, skiB string
	aToB, bToA *pipe
}

// LinkOption changes a link before it carries messages.
type LinkOption func(*Link)

// Record writes the link's messages to r, seen from a, the bridge: a sent
// message when a writes it, a received one before a gets it, so an answer
// never precedes its request.
func Record(r *Recorder) LinkOption {
	return func(l *Link) {
		l.aToB.written = func(b []byte) { r.add(trace.KindSend, b) }
		l.bToA.delivered = func(b []byte) { r.add(trace.KindRecv, b) }
	}
}

// LinkPipe connects two devices without SHIP: each device sets up the other as
// a remote device (spine-go: api/device.go:27) and its writer feeds the other
// side's reader, the pattern of internal/eebus/spinefix_test.go and eebus-go
// v0.8.0 integration_tests/helper_test.go:28. skiA and skiB are the SKIs of a
// and b.
func LinkPipe(a spineapi.DeviceLocalInterface, skiA string, b spineapi.DeviceLocalInterface, skiB string, opts ...LinkOption) *Link {
	l := &Link{a: a, b: b, skiA: skiA, skiB: skiB, aToB: newPipe(), bToA: newPipe()}
	for _, o := range opts {
		o(l)
	}
	readerOfA := a.SetupRemoteDevice(skiB, l.aToB) // a's view of b
	readerOfB := b.SetupRemoteDevice(skiA, l.bToA) // b's view of a
	l.aToB.setTarget(readerOfB)
	l.bToA.setTarget(readerOfA)
	return l
}

// Unlink removes both remote devices (spine-go: api/device.go:35) and stops
// the pipes. It is idempotent.
func (l *Link) Unlink() {
	l.once.Do(func() {
		l.aToB.close()
		l.bToA.close()
		l.a.RemoveRemoteDeviceConnection(l.skiB)
		l.b.RemoveRemoteDeviceConnection(l.skiA)
	})
}

// FreePort is a TCP port that was free a moment ago, probed on the
// wildcard address the hub binds (evcc f8b532c8a:
// server/eebus/test/pairing_test.go:23-31) and on 127.0.0.1, which the peers
// dial. macOS hands out a wildcard port another program serves on 127.0.0.1;
// the peer would then reach that program.
func FreePort(tb testing.TB) int {
	tb.Helper()
	const attempts = 100
	for range attempts {
		port, err := probePort(":0")
		if err != nil {
			tb.Fatal(err)
		}
		if _, err := probePort(fmt.Sprintf("127.0.0.1:%d", port)); err == nil {
			return port
		}
	}
	tb.Fatalf("no port in %d attempts is free on 127.0.0.1", attempts)
	return 0
}

// probePort listens on a TCP address for a moment and returns the port.
func probePort(address string) (int, error) {
	var lc net.ListenConfig
	l, err := lc.Listen(context.Background(), "tcp", address)
	if err != nil {
		return 0, err
	}
	defer func() { _ = l.Close() }()
	addr, ok := l.Addr().(*net.TCPAddr)
	if !ok {
		return 0, fmt.Errorf("listener address %v is not TCP", l.Addr())
	}
	return addr.Port, nil
}

// LinkSHIP connects the bridge and the box over real SHIP: both services
// start, each trusts the other's SKI and the hub dials from mDNS (evcc
// f8b532c8a: server/eebus/test/controlbox.go:37-47). It needs working
// multicast; real SHIP without mDNS is not performable — missing: a public
// way to inject an mDNS provider or dial an address.
func LinkSHIP(tb testing.TB, bridge *eebus.Service, box *Box) {
	tb.Helper()
	if err := bridge.Start(); err != nil {
		tb.Fatal(err)
	}
	tb.Cleanup(bridge.Shutdown)
	if err := box.svc.Start(); err != nil {
		tb.Fatal(err)
	}
	tb.Cleanup(box.svc.Shutdown)
	bridge.RegisterRemote(box.SKI(), "")
	box.svc.RegisterRemoteService(shipapi.NewServiceIdentity(bridge.SKI(), "", ""))
}
