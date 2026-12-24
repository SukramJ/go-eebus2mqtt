// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package eebustest

import (
	"sync"
	"testing"

	shipapi "github.com/enbility/ship-go/api"
)

// ShipBox is a [Box] that reaches the bridge over real SHIP without
// multicast: the hub of [ShipPeer] with the box's SPINE device behind it,
// connected as eebus-go's service does (eebus-go: service/service_hub.go:31-33).
type ShipBox struct {
	*ShipPeer
	Box *Box

	mu       sync.Mutex
	sent     [][]byte
	received [][]byte
}

// NewShipBox creates the box and starts its hub; Dial connects it.
func NewShipBox(tb testing.TB, opts Options) *ShipBox {
	tb.Helper()
	s := &ShipBox{Box: New(tb, opts)}
	s.ShipPeer = newShipPeer(tb, func(id shipapi.ServiceIdentity, w shipapi.ShipConnectionDataWriterInterface) shipapi.ShipConnectionDataReaderInterface {
		r := s.Box.Device().SetupRemoteDevice(id.SKI, tapWriter{s, w})
		return tapReader{s, r}
	})
	return s
}

// SKI is the SKI of the SHIP connection, the one the bridge sees.
func (s *ShipBox) SKI() string { return s.ShipPeer.SKI() }

// Sent are the SPINE payloads the box handed to SHIP, in order.
func (s *ShipBox) Sent() [][]byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([][]byte(nil), s.sent...)
}

// Received are the SPINE payloads SHIP handed to the box, in order.
func (s *ShipBox) Received() [][]byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([][]byte(nil), s.received...)
}

type tapWriter struct {
	s *ShipBox
	w shipapi.ShipConnectionDataWriterInterface
}

func (t tapWriter) WriteShipMessageWithPayload(msg []byte) {
	// one lock over both, so the record has the order on the wire
	t.s.mu.Lock()
	defer t.s.mu.Unlock()
	t.s.sent = append(t.s.sent, append([]byte(nil), msg...))
	t.w.WriteShipMessageWithPayload(msg)
}

type tapReader struct {
	s *ShipBox
	r shipapi.ShipConnectionDataReaderInterface
}

func (t tapReader) HandleShipPayloadMessage(msg []byte) {
	t.s.mu.Lock()
	t.s.received = append(t.s.received, append([]byte(nil), msg...))
	t.s.mu.Unlock()
	t.r.HandleShipPayloadMessage(msg)
}
