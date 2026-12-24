// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package eebus_test

import (
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SukramJ/go-eebus2mqtt/internal/cs"
	"github.com/SukramJ/go-eebus2mqtt/internal/eebus"
)

// A verdict is delivered before the change it caused, also when both wait
// for the dispatcher at once (Controller.OnLimitChange).
func TestLimitChange_AfterItsVerdict(t *testing.T) {
	r := newRig(t, rigOptions{})

	var (
		mu      sync.Mutex
		order   []string
		changes []eebus.LimitChange
		armed   atomic.Bool
		release = make(chan struct{})
		held    = make(chan struct{})
		once    sync.Once
	)
	open := sync.OnceFunc(func() { close(release) })
	t.Cleanup(open) // runs before the controller's Close
	r.ctl.OnVerdict(func(v eebus.VerdictRecord) {
		mu.Lock()
		defer mu.Unlock()
		if v.Kind == cs.LPC && v.Verdict.Accept {
			order = append(order, "ack")
		}
	})
	r.ctl.OnLimitChange(func(ch eebus.LimitChange) {
		mu.Lock()
		defer mu.Unlock()
		if ch.Kind == cs.LPC && ch.Cause == cs.CauseLimit {
			order = append(order, "limit")
			changes = append(changes, ch)
		}
	})
	// hold the dispatcher, so that the verdict and the change of one write
	// are handed out together
	r.ctl.OnChange(func() {
		if armed.Load() {
			once.Do(func() { close(held) })
			<-release
		}
	})
	armed.Store(true)
	if !r.ctl.SetTestLimit(cs.LPP, 1000, time.Hour) {
		t.Fatal("SetTestLimit refused")
	}
	select {
	case <-held:
	case <-time.After(3 * time.Second):
		t.Fatal("dispatcher not held")
	}

	r.write(cs.LPC, limitWrite(cs.LPC, 6000, true, nil))
	r.waitState(cs.LPC, cs.Limited)
	// the change is queued by the data event that follows the answer
	time.Sleep(200 * time.Millisecond)
	open()

	eventually(t, 3*time.Second, "verdict and change delivered", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(order) >= 2
	})
	mu.Lock()
	defer mu.Unlock()
	if !slices.Equal(order, []string{"ack", "limit"}) {
		t.Errorf("delivery order %v, want [ack limit]", order)
	}
	if got := changes[0].SKI; got != r.box.SKI() {
		t.Errorf("change SKI %q, want the box's %q", got, r.box.SKI())
	}
}

// deliveries collects what the receivers of the limitation log get, as
// "ack@ski" and "cause@ski" of LPC.
type deliveries struct {
	mu  sync.Mutex
	got []string
}

func (d *deliveries) register(c *eebus.Controller) {
	add := func(k cs.Kind, what, ski string) {
		if k != cs.LPC {
			return
		}
		d.mu.Lock()
		defer d.mu.Unlock()
		d.got = append(d.got, what+"@"+ski)
	}
	c.OnVerdict(func(v eebus.VerdictRecord) {
		what := "nack"
		if v.Verdict.Accept {
			what = "ack"
		}
		add(v.Kind, what, v.SKI)
	})
	c.OnLimitChange(func(ch eebus.LimitChange) { add(ch.Kind, string(ch.Cause), ch.SKI) })
}

func (d *deliveries) all() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return slices.Clone(d.got)
}

// The box may connect before the broker does, and with it the coordinator:
// an answer from before the first receiver is kept for it, and the start is
// no box's.
// Bite: clear c.verdicts in deliver without a receiver; stamp the init change.
func TestVerdict_BeforeTheFirstReceiver(t *testing.T) {
	r := newRig(t, rigOptions{noRecv: true})
	r.write(cs.LPC, limitWrite(cs.LPC, 6000, true, nil))
	r.waitState(cs.LPC, cs.Limited)
	time.Sleep(50 * time.Millisecond) // the dispatcher has run without a receiver

	var d deliveries
	d.register(r.ctl)
	want := []string{"ack@" + r.box.SKI(), "init@", "limit@" + r.box.SKI()}
	eventually(t, 3*time.Second, "three deliveries", func() bool { return len(d.all()) >= len(want) })
	if got := d.all(); !slices.Equal(got, want) {
		t.Fatalf("delivered %v, want %v", got, want)
	}
}

// A change that only a Status call brought about is delivered on Close.
// Bite: drop the notify in Close.
func TestClose_DeliversTheLastChange(t *testing.T) {
	r := newRig(t, rigOptions{})
	var d deliveries
	d.register(r.ctl)
	hour := time.Hour
	r.write(cs.LPC, limitWrite(cs.LPC, 6000, true, &hour))
	r.waitState(cs.LPC, cs.Limited)
	eventually(t, 3*time.Second, "limit delivered", func() bool { return slices.Contains(d.all(), "limit@"+r.box.SKI()) })
	r.link.Unlink()
	time.Sleep(50 * time.Millisecond)
	before := len(d.all())
	r.clock.Advance(3 * time.Minute) // no heartbeat: failsafe
	if st := r.ctl.Status(cs.LPC).State; st != cs.Failsafe {
		t.Fatalf("state %s, want %s", st, cs.Failsafe)
	}
	r.ctl.Close()
	if got := d.all()[before:]; len(got) != 1 || got[0][:len("failsafe@")] != "failsafe@" {
		t.Fatalf("delivered on Close: %v, want the failsafe change", got)
	}
}
