// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package eebus_test

import (
	"slices"
	"testing"
	"time"

	"github.com/SukramJ/go-eebus2mqtt/internal/cs"
	"github.com/SukramJ/go-eebus2mqtt/internal/eebus"
)

// records are the verdicts delivered so far.
func (r *rig) records() []eebus.VerdictRecord {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.verdicts)
}

// The record of a verdict names the writer and what was in force when the
// write was answered.
func TestVerdictRecord_SKIAndState(t *testing.T) {
	r := newRig(t, rigOptions{})
	r.write(cs.LPC, limitWrite(cs.LPC, 6000, true, nil))
	r.waitState(cs.LPC, cs.Limited)
	if res := r.box.WriteLimit(cs.LPC, limitWrite(cs.LPC, -1000, true, nil)); res.ErrorNumber != 7 {
		t.Fatalf("negative limit: %s, want error 7", res)
	}
	eventually(t, 3*time.Second, "two verdicts", func() bool { return r.verdictCount() == 2 })
	got := r.records()

	want := []struct {
		name      string
		accept    bool
		value     float64
		state     cs.State
		effective cs.Effective
	}{
		{"accepted", true, 6000, cs.Init, cs.Effective{Active: true, Value: failsafeConsumption}},
		{"refused", false, -1000, cs.Limited, cs.Effective{Active: true, Value: 6000}},
	}
	for i, w := range want {
		v := got[i]
		if v.Kind != cs.LPC || v.Config || v.Verdict.Accept != w.accept || v.Limit.Value != w.value {
			t.Errorf("%s: %+v", w.name, v)
		}
		if v.SKI != r.box.SKI() {
			t.Errorf("%s: SKI %q, want the box's %q", w.name, v.SKI, r.box.SKI())
		}
		if v.State != w.state || v.Effective != w.effective {
			t.Errorf("%s: state %s effective %+v, want %s %+v", w.name, v.State, v.Effective, w.state, w.effective)
		}
		if !v.At.Equal(t0) {
			t.Errorf("%s: At %s, want the controller's clock %s", w.name, v.At, t0)
		}
	}
}

// A write of failsafe values is recorded like a limit write; a duration
// write is answered on both use cases and recorded on both.
func TestConfigVerdict_Recorded(t *testing.T) {
	r := newRig(t, rigOptions{})
	r.write(cs.LPC, limitWrite(cs.LPC, 6000, true, nil))
	r.waitState(cs.LPC, cs.Limited)

	if res := r.box.WriteFailsafeLimit(cs.LPC, 3000); res.ErrorNumber != 0 {
		t.Fatalf("failsafe limit: %s, want error 0", res)
	}
	if res := r.box.WriteFailsafeDuration(time.Hour); res.ErrorNumber != 7 {
		t.Fatalf("duration 1 h: %s, want error 7", res)
	}

	configs := func() (limit, duration []eebus.VerdictRecord) {
		for _, v := range r.records() {
			switch {
			case !v.Config:
			case v.Write.Duration != nil:
				duration = append(duration, v)
			default:
				limit = append(limit, v)
			}
		}
		return limit, duration
	}
	eventually(t, 3*time.Second, "records of both configuration writes", func() bool {
		l, d := configs()
		return len(l) >= 1 && len(d) >= 2
	})
	limit, duration := configs()

	if v := limit[0]; !v.Verdict.Accept || v.Verdict.Reason != "" || v.Write.Consumption == nil ||
		*v.Write.Consumption != 3000 || v.SKI != r.box.SKI() || v.State != cs.Limited {
		t.Errorf("failsafe limit record %+v", v)
	}
	seen := map[cs.Kind]int{}
	for _, v := range duration {
		seen[v.Kind]++
		if v.Verdict.Accept || v.Verdict.Reason != cs.ReasonInvalidConfig || *v.Write.Duration != time.Hour || v.SKI != r.box.SKI() {
			t.Errorf("duration record %+v, want refused %q for 1h", v, cs.ReasonInvalidConfig)
		}
	}
	if seen[cs.LPC] != 1 || seen[cs.LPP] != 1 {
		t.Errorf("duration records per use case %v, want one each", seen)
	}
}

// A write the library delivers before the heartbeat, or the limit, it follows is
// not refused. The order is forced here: the box sends the write first. Bite:
// drop settle in approveLimits or approveConfigs.
func TestRawPeer_WriteOvertakesItsCondition(t *testing.T) {
	t.Parallel()
	// inside the 200 ms the bridge waits
	const late = 20 * time.Millisecond
	t.Run("limit before the heartbeat", func(t *testing.T) {
		t.Parallel()
		r, p := rawRig(t, rawOptions{})
		p.connect(r)
		id := p.consumptionLimit(r)
		write := p.writeLimit(r, nil, obj{"limitId": id, "isLimitActive": true, "value": obj{"number": 5000, "scale": 0}}, nil)
		time.Sleep(late)
		p.result("heartbeat", p.heartbeat(nil), 0)
		p.result("limit write", write, 0)
		r.waitState(cs.LPC, cs.Limited)
	})
	t.Run("failsafe duration before the limit", func(t *testing.T) {
		t.Parallel()
		r, p := rawRig(t, rawOptions{})
		p.connect(r)
		p.result("heartbeat", p.heartbeat(nil), 0)
		id := p.consumptionLimit(r)
		write := p.writeDuration(r, "PT3H")
		time.Sleep(late)
		p.result("limit write", p.writeLimit(r, nil, obj{"limitId": id, "isLimitActive": false}, nil), 0)
		p.result("failsafe duration", write, 0)
	})
}
