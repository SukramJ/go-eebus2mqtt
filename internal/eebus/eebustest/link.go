// SPDX-License-Identifier: MIT
// Copyright (C) 2026 SukramJ

package eebustest

import (
	"sync"

	shipapi "github.com/enbility/ship-go/api"
	spineapi "github.com/enbility/spine-go/api"
)

// pipe carries the SPINE messages one device writes to the other device's
// reader, in order, on its own goroutine. The queue is unbounded so a
// writer never blocks while it holds library locks.
type pipe struct {
	mu     sync.Mutex
	queue  [][]byte
	target shipapi.ShipConnectionDataReaderInterface
	signal chan struct{}
	done   chan struct{}
	exited chan struct{}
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
	p.queue = append(p.queue, b)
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
			default:
			}
			target.HandleShipPayloadMessage(msg)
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

// LinkPipe connects two devices without SHIP: each device sets up the other
// as a remote device (spine-go: api/device.go:27) and its writer feeds the
// other side's reader, the pattern of internal/eebus/spinefix_test.go and
// eebus-go v0.8.0 integration_tests/helper_test.go:28 (notes/s5-s6-guard-spec.md §2).
// skiA and skiB are the SKIs of a and b.
func LinkPipe(a spineapi.DeviceLocalInterface, skiA string, b spineapi.DeviceLocalInterface, skiB string) *Link {
	l := &Link{a: a, b: b, skiA: skiA, skiB: skiB, aToB: newPipe(), bToA: newPipe()}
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
