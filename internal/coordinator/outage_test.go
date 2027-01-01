// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package coordinator

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"sukramj.dev/go-mqtt"

	"github.com/SukramJ/go-eebus2mqtt/internal/cs"
	"github.com/SukramJ/go-eebus2mqtt/internal/eebus"
	"github.com/SukramJ/go-eebus2mqtt/internal/evcc"
	"github.com/SukramJ/go-eebus2mqtt/internal/hass"
)

var errRefused = errors.New("not authorized")

func noBroker(string) error { return mqtt.ErrNotConnected }

func (f *fakeLimitLog) len() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.records)
}

// An answer to the box is evidence: it is in the limitation log although the
// broker has never answered.
// Bite: subscribe before the receivers are registered.
func TestVerdictsAreLoggedWithoutABroker(t *testing.T) {
	t.Parallel()
	f := newFixture(t, hassYAML)
	f.broker.setRefuse(noBroker)
	f.run(t)
	eventually(t, "the receiver of the verdicts", func() bool {
		f.src.mu.Lock()
		defer f.src.mu.Unlock()
		return f.src.onVerdict != nil && f.src.onLimit != nil
	})
	f.src.onVerdict(eebus.VerdictRecord{Kind: cs.LPC, At: t0, Verdict: cs.Verdict{Accept: true}, SKI: boxSKI})
	if n := f.limits.len(); n != 1 {
		t.Fatalf("%d rows, want 1", n)
	}
}

// A broker that refuses one filter still gets every value, and the commands
// work.
// Bite: subscribe the filters one after the other, or before the snapshot.
func TestARefusedSubscriptionHoldsNothingUp(t *testing.T) {
	t.Parallel()
	for _, refused := range []string{"homeassistant/status", "meter/power", "eebus/set/+/+/+"} {
		t.Run(refused, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t, hassYAML+"GRID_POWER_TOPIC: meter/power\nGRID_ENERGY_TOPIC: meter/energy\nGRID_RETURN_ENERGY_TOPIC: meter/return\n")
			f.broker.setRefuse(func(topic string) error {
				if topic == refused {
					return errRefused
				}
				return nil
			})
			f.c.PublishOnline(t.Context())
			f.run(t)
			eventually(t, "evcc's limit", func() bool {
				_, ok := f.broker.val(f.topic(hass.GroupEVCCHEMS, evcc.KeyMaxConsumptionPower))
				return ok
			})
			for _, filter := range []string{"homeassistant/status", "meter/power", "meter/energy", "eebus/set/+/+/+"} {
				if filter != refused {
					eventually(t, "subscription "+filter, func() bool {
						return strings.Contains(strings.Join(f.broker.subscriptions(), " "), filter)
					})
				}
			}
			f.broker.setRefuse(nil)
			eventually(t, "the refused subscription", func() bool {
				return strings.Contains(strings.Join(f.broker.subscriptions(), " "), refused)
			})
		})
	}
}

// A grid value that ends while the broker does not take the clearing is
// cleared with the next snapshot.
// Bite: forget the topic although Evict has failed.
func TestAGridValueIsClearedAfterAFailure(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "")
	ctx := context.Background()
	f.src.set(initStatus(cs.LPC), initStatus(cs.LPP), linkedBox(boxSKI))
	f.src.setGrid(fullGrid())
	f.c.publishAll(ctx)

	f.broker.setRefuse(func(string) error { return errRefused })
	f.src.setGrid(eebus.Grid{})
	f.c.publishAll(ctx)
	f.broker.setRefuse(nil)
	f.c.publishAll(ctx)
	for k := range fullGrid() {
		if v, ok := f.broker.val(f.rawGrid(boxSKI, k)); ok {
			t.Errorf("raw %s still retained: %v", k, v)
		}
	}

	// The same for a box that is replaced.
	f.src.setGrid(fullGrid())
	f.c.publishAll(ctx)
	f.broker.setRefuse(func(string) error { return errRefused })
	f.src.set(initStatus(cs.LPC), initStatus(cs.LPP), linkedBox(otherBoxSKI))
	f.src.setGrid(eebus.Grid{})
	f.c.publishAll(ctx)
	f.broker.setRefuse(nil)
	f.c.publishAll(ctx)
	for k := range fullGrid() {
		if v, ok := f.broker.val(f.rawGrid(boxSKI, k)); ok {
			t.Errorf("replaced box: raw %s still retained: %v", k, v)
		}
	}
	for _, k := range evcc.GridKeys() {
		if v, ok := f.broker.val(f.evccGrid(k)); ok {
			t.Errorf("replaced box: evcc/grid/%s still retained: %v", k, v)
		}
	}
}

// The box is removed while the broker does not take the retraction: its
// document and topics go as soon as it does.
// Bite: forget the old box although Retract has failed.
func TestARemovedBoxIsClearedAfterAFailure(t *testing.T) {
	t.Parallel()
	f := newFixture(t, hassYAML)
	f.c.PublishOnline(t.Context())
	f.run(t)
	limitedBox(f, boxSKI)
	waitDocument(t, f, boxSKI)
	connected := hass.StateTopic(f.cfg.MQTTTopic, boxSKI, hass.GroupDevice, hass.KeyConnected)
	eventually(t, "the box's topics", func() bool { _, ok := f.broker.val(connected); return ok })

	gone := configTopic(f, boxSKI)
	tried := make(chan struct{}, 100)
	f.broker.setRefuse(func(topic string) error {
		if topic == gone || strings.Contains(topic, boxSKI) {
			select {
			case tried <- struct{}{}:
			default:
			}
			return errRefused
		}
		return nil
	})
	limitedBox(f, otherBoxSKI)
	<-tried
	waitDocument(t, f, otherBoxSKI)
	f.broker.setRefuse(nil)
	eventually(t, "the retraction", func() bool {
		_, doc := f.broker.retainedPayload(gone)
		_, state := f.broker.val(connected)
		return !doc && !state
	})
}

// A connection that comes up during the stop must not take `connected` 0 back.
// Bite: no look at stopped in PublishOnline.
func TestNothingIsSaidAfterTheStop(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "")
	f.c.PublishOnline(t.Context())
	if err := f.c.PublishOffline(t.Context()); err != nil {
		t.Fatal(err)
	}
	f.broker.take()
	f.c.PublishOnline(t.Context())
	if got := f.broker.take(); len(got) != 0 {
		t.Errorf("published after the stop: %v", got)
	}
}

// A device that went while the bridge was stopped — the old SKI after a
// certificate import, a removed box — reads offline; its other topics, the
// trusted box and other instances stay as they are.
// Bite: leave foreign empty.
func TestAForeignDeviceReadsOffline(t *testing.T) {
	t.Parallel()
	const oldSKI = "ffffffffffffffffffffffffffffffffffffffff"
	f := newFixture(t, "")
	f.c.deps.TrustedBoxes = func() []string { return []string{boxSKI} }
	online := func(ski string) string { return hass.OnlineTopic(f.cfg.MQTTTopic, ski) }
	// The broker refuses the first answer; it is given again.
	refused := make(chan struct{})
	var once sync.Once
	f.broker.setRefuse(func(topic string) error {
		err := error(nil)
		if topic == online(oldSKI) {
			once.Do(func() { err = errRefused; close(refused) })
		}
		return err
	})
	f.c.PublishOnline(t.Context())
	f.run(t)
	filter := hass.OnlineFilter(f.cfg.MQTTTopic)
	eventually(t, "the subscription", func() bool { return strings.Contains(strings.Join(f.broker.subscriptions(), " "), filter) })
	eventually(t, "the trusted box online before it connects", func() bool { v, ok := f.broker.val(online(boxSKI)); return ok && v == true })
	for _, ski := range []string{oldSKI, boxSKI, ownSKI} {
		f.broker.deliverRetained(online(ski), `{"val":true,"ts":1,"lc":1}`)
	}
	<-refused
	f.c.Wake()
	eventually(t, "the old SKI offline", func() bool { v, ok := f.broker.val(online(oldSKI)); return ok && v == false })
	for _, ski := range []string{boxSKI, ownSKI} {
		if v, _ := f.broker.val(online(ski)); v != true {
			t.Errorf("%s online = %v", ski, v)
		}
	}
}
