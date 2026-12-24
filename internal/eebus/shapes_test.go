// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package eebus_test

import (
	"fmt"
	"testing"
	"time"

	"github.com/SukramJ/go-eebus2mqtt/internal/cs"
	"github.com/SukramJ/go-eebus2mqtt/internal/eebus/eebustest"
)

// predicted is a stored limit as the partial-write rule predicts it.
type predicted struct {
	value    float64
	active   bool
	duration *time.Duration // nil: none; else the duration as stated
}

func (p predicted) String() string {
	d := "none"
	if p.duration != nil {
		d = p.duration.String()
	}
	return fmt.Sprintf("(%v, %v, %s)", p.value, p.active, d)
}

// matches compares a limit with the prediction; a duration may be up to 2 s
// below the stated one (remaining wall-clock time, notes/s5-s6-guard-spec.md §3).
func (p predicted) matches(l cs.Limit) bool {
	if l.Value != p.value || l.Active != p.active || l.HasDuration != (p.duration != nil) {
		return false
	}
	return p.duration == nil || l.Duration <= *p.duration && l.Duration > *p.duration-2*time.Second
}

// The 17 message shapes of HL-LPC V1.0.2 §6.11.4 (Table 11), duration 60 s
// and "delete" of §6.11.3; HL-LPP taken as identical (catalog §2). The
// specification states no per-shape result: the prediction is the partial
// rule — only the elements present are overwritten (LPC TS §3.4.1.4) —
// applied to the baselines B1 = (4200, true, 300 s), B2 = (4200, false, none)
// of notes/s5-s6-guard-spec.md §3, V1 = 6000. Every delete shape runs in
// both DeleteForms. Asserted: result 0; the tolerant reader, Status.Stored
// and the verdict's limit equal the prediction; limited iff predicted active.
// Bite: make pendingLimit ignore stored; skip HasDuration.
func TestBox_LimitShapes_LPC(t *testing.T) { testShapes(t, cs.LPC) }

// LPP namesake of TestBox_LimitShapes_LPC.
func TestBox_LimitShapes_LPP(t *testing.T) { testShapes(t, cs.LPP) }

func testShapes(t *testing.T, k cs.Kind) {
	t.Helper()
	const v0, v1 = 4200.0, 6000.0
	b1d := 300 * time.Second
	baselines := []struct {
		name string
		p    predicted
		w    eebustest.Write
	}{
		{"B1", predicted{v0, true, &b1d}, limitWrite(k, v0, true, &b1d)},
		{"B2", predicted{v0, false, nil}, func() eebustest.Write {
			w := limitWrite(k, v0, false, nil)
			w.DeleteDuration = eebustest.DeleteTimePeriod
			return w
		}()},
	}
	wireV1 := v1
	if k == cs.LPP {
		wireV1 = -v1
	}

	r := newRig(t, rigOptions{})
	for _, b := range baselines {
		for _, s := range &eebustest.Shapes {
			forms := []eebustest.DeleteForm{eebustest.NoDelete}
			if s.Delete {
				forms = []eebustest.DeleteForm{eebustest.DeleteEndTime, eebustest.DeleteTimePeriod}
			}
			for _, form := range forms {
				name := b.name + "/" + s.Name
				if s.Delete {
					name += "/" + form.String()
				}
				t.Run(name, func(t *testing.T) {
					r.t = t
					r.write(k, b.w)
					r.waitStored(k, b.p, "baseline "+b.name)

					want := b.p
					if s.Value {
						want.value = v1
					}
					if s.Active != nil {
						want.active = *s.Active
					}
					switch {
					case s.Delete:
						want.duration = nil
					case s.Duration:
						d := eebustest.ShapeDuration
						want.duration = &d
					}

					verdicts := r.verdictCount()
					r.write(k, s.Write(wireV1, form))
					r.waitStored(k, want, s.Name)
					eventually(t, time.Second, "verdict recorded", func() bool { return r.verdictCount() > verdicts })
					if v := r.lastVerdict(); !want.matches(v.Limit) {
						t.Errorf("verdict limit %+v, want %s", v.Limit, want)
					}
					state := cs.UnlimitedControlled
					if want.active {
						state = cs.Limited
					}
					if st := r.ctl.Status(k); st.State != state {
						t.Errorf("state %s, want %s", st.State, state)
					}
				})
			}
		}
	}
}

// waitStored waits until the tolerant reader and Status.Stored match p.
func (r *rig) waitStored(k cs.Kind, p predicted, what string) {
	r.t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		l, err := r.ctl.ReadLimit(k)
		st := r.ctl.Status(k).Stored
		if err == nil && p.matches(l) && p.matches(st) {
			return
		}
		if time.Now().After(deadline) {
			r.t.Fatalf("%s: reader %+v (%v), Status.Stored %+v; want %s", what, l, err, st, p)
		}
		time.Sleep(5 * time.Millisecond)
	}
}
