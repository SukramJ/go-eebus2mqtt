// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package coordinator

import (
	"context"
	"errors"
	"sync"

	"sukramj.dev/go-hamqtt/publisher"
)

var errTransportNotWired = errors.New("coordinator: transport used before the client was wired")

// DeferredTransport is a [publisher.Transport] whose client is supplied
// after construction: the Will has to be read from the Home Assistant
// runtime before the MQTT client that carries it exists
// (go-keba2mqtt: cmd/keba2mqtt/main.go:450-500).
type DeferredTransport struct {
	mu sync.RWMutex
	tr publisher.Transport
}

// Wire supplies the client.
func (d *DeferredTransport) Wire(tr publisher.Transport) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.tr = tr
}

func (d *DeferredTransport) target() (publisher.Transport, error) {
	d.mu.RLock()
	defer d.mu.RUnlock()
	if d.tr == nil {
		return nil, errTransportNotWired
	}
	return d.tr, nil
}

// Publish implements [publisher.Transport].
func (d *DeferredTransport) Publish(ctx context.Context, topic string, payload []byte, qos byte, retain bool) error {
	tr, err := d.target()
	if err != nil {
		return err
	}
	return tr.Publish(ctx, topic, payload, qos, retain)
}

// Subscribe implements [publisher.Transport].
func (d *DeferredTransport) Subscribe(ctx context.Context, filter string, qos byte, h publisher.Handler) error {
	tr, err := d.target()
	if err != nil {
		return err
	}
	return tr.Subscribe(ctx, filter, qos, h)
}

// Unsubscribe implements [publisher.Transport].
func (d *DeferredTransport) Unsubscribe(ctx context.Context, filter string) error {
	tr, err := d.target()
	if err != nil {
		return err
	}
	return tr.Unsubscribe(ctx, filter)
}
