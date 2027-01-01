// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package coordinator

import (
	"context"
	"log/slog"
	"slices"
	"sync"
	"time"
)

// link is the state of the main broker connection and who wants to hear of it.
type link struct {
	mu       sync.Mutex
	online   bool
	next     chan struct{} // closed with the next connection
	onChange []func()
}

func (l *link) up() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.online
}

// connects is closed with the next connection.
func (l *link) connects() <-chan struct{} {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.next == nil {
		l.next = make(chan struct{})
	}
	return l.next
}

func (l *link) set(online bool) {
	l.mu.Lock()
	changed := l.online != online
	l.online = online
	if online && l.next != nil {
		close(l.next)
		l.next = nil
	}
	fs := slices.Clone(l.onChange)
	l.mu.Unlock()
	if changed {
		for _, f := range fs {
			f()
		}
	}
}

// BrokerConnected reports whether the main connection to the broker stands.
func (c *Coordinator) BrokerConnected() bool { return c.link.up() }

// OnBrokerChange registers a callback for every change of BrokerConnected.
func (c *Coordinator) OnBrokerChange(f func()) {
	c.link.mu.Lock()
	defer c.link.mu.Unlock()
	c.link.onChange = append(c.link.onChange, f)
}

// OnDisconnect notes that the main connection is lost. Wired to its
// OnDisconnect hook; go-mqtt connects again by itself.
func (c *Coordinator) OnDisconnect(context.Context) { c.link.set(false) }

// sendLevel is the log level of a message that did not go out: without a
// connection that is no news for every topic, the lifecycle has logged the
// loss, and everything is sent again with the next connection.
func (c *Coordinator) sendLevel() slog.Level {
	if c.link.up() {
		return slog.LevelWarn
	}
	return slog.LevelDebug
}

// subscription is one filter and how it is subscribed.
type subscription struct {
	filter string
	start  func(context.Context) error
}

// startupBackoff and startupMaxBackoff bound the pauses of subscribe. Vars so
// tests can shorten them.
var (
	startupBackoff    = time.Second
	startupMaxBackoff = 30 * time.Second
)

// subscribe subscribes one filter, again and again until the broker takes it
// or ctx ends, and at once with a new connection. After that go-mqtt renews it
// with every connection.
func (c *Coordinator) subscribe(ctx context.Context, s subscription) {
	backoff := startupBackoff
	for {
		connects := c.link.connects()
		err := s.start(ctx)
		if err == nil || ctx.Err() != nil {
			return
		}
		c.log.Log(ctx, c.sendLevel(), "coordinator.subscribe_retry", slog.String("filter", s.filter),
			slog.String("err", err.Error()), slog.Duration("retry_in", backoff))
		select {
		case <-ctx.Done():
			return
		case <-connects:
			backoff = startupBackoff
			continue
		case <-time.After(backoff):
		}
		backoff = min(2*backoff, startupMaxBackoff)
	}
}
