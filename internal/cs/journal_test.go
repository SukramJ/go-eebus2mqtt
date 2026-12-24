// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package cs

import (
	"slices"
	"testing"
	"time"
)

// wantChanges takes the journal and requires exactly want, in order.
func wantChanges(t *testing.T, m *Machine, want ...Change) {
	t.Helper()
	got, dropped := m.TakeChanges()
	if dropped != 0 || !slices.Equal(got, want) {
		t.Fatalf("changes (dropped %d):\n got %+v\nwant %+v", dropped, got, want)
	}
}

func drain(h *harness) *harness {
	h.m.TakeChanges()
	return h
}

var (
	zeroFS  = Effective{Active: true} // the LPP failsafe limit of cfg()
	lim5000 = Effective{Active: true, Value: 5000}
	lim3000 = Effective{Active: true, Value: 3000}
)

// expired is the box's limit after the machine deactivated it.
var expired = Limit{Value: 5000}

func TestJournal_Rules(t *testing.T) {
	// lpc is a change of the limit written by limited() at +2s.
	lpc := func(c Change) Change {
		c.Kind = LPC
		if c.Stored == (Limit{}) {
			c.Stored = active(5000)
		}
		if c.StoredAt.IsZero() {
			c.StoredAt = at(2 * time.Second)
		}
		return c
	}
	entered := at(time.Second).Add(specHeartbeatTimeout)

	t.Run("T1", func(t *testing.T) {
		h := start(t, cfg())
		wantChanges(t, h.m,
			Change{Kind: LPC, At: t0, To: Init, After: fs4200, Cause: CauseInit, Rule: "T1"},
			Change{Kind: LPP, At: t0, To: Init, After: zeroFS, Cause: CauseInit, Rule: "T1"})
	})

	t.Run("T2 active limit", func(t *testing.T) {
		h := drain(start(t, cfg()))
		h.m.Heartbeat(at(time.Second))
		h.write(LPC, active(5000), at(2*time.Second))
		wantChanges(t, h.m, lpc(Change{
			At: at(2 * time.Second), From: Init, To: Limited, Before: fs4200, After: lim5000,
			Cause: CauseLimit, Rule: "T2",
		}))
	})

	t.Run("T2 inactive limit", func(t *testing.T) {
		h := drain(start(t, cfg()))
		h.m.Heartbeat(at(time.Second))
		h.write(LPC, Limit{Value: 5000}, at(2*time.Second))
		wantChanges(t, h.m, lpc(Change{
			At: at(2 * time.Second), From: Init, To: UnlimitedControlled, Before: fs4200,
			Stored: Limit{Value: 5000}, Cause: CauseRelease, Rule: "T2",
		}))
	})

	t.Run("T3", func(t *testing.T) {
		h := drain(start(t, cfg()))
		h.m.Tick(at(specReleaseTimeout))
		wantChanges(t, h.m,
			Change{
				Kind: LPC, At: at(specReleaseTimeout), From: Init, To: UnlimitedAutonomous,
				Before: fs4200, Cause: CauseRelease, Rule: "T3",
			},
			Change{
				Kind: LPP, At: at(specReleaseTimeout), From: Init, To: UnlimitedAutonomous,
				Before: zeroFS, Cause: CauseRelease, Rule: "T3",
			})
	})

	t.Run("T4", func(t *testing.T) {
		c := cfg()
		h := limited(t, c)
		h.m.Tick(at(specReleaseTimeout)) // LPP leaves init
		drain(h)
		h.m.Tick(entered)
		wantChanges(t, h.m, lpc(Change{
			At: entered, From: Limited, To: Failsafe, Before: lim5000, After: fs4200,
			Stored: expired, Cause: CauseFailsafe, Rule: "T4",
		}))
	})

	t.Run("T5", func(t *testing.T) {
		h, in := failsafe(t, cfg())
		drain(h)
		back := in.Add(time.Minute)
		keepAlive(h, back, back.Add(time.Minute))
		h.m.Tick(back.Add(specReleaseTimeout))
		wantChanges(t, h.m, lpc(Change{
			At: back.Add(specReleaseTimeout), From: Failsafe, To: UnlimitedAutonomous,
			Before: fs4200, Stored: expired, Cause: CauseRelease, Rule: "T5",
		}))
	})

	t.Run("T6b", func(t *testing.T) {
		c := cfg()
		c.ExitAfterDuration = true
		h, in := failsafe(t, c)
		drain(h)
		h.m.Tick(in.Add(2 * time.Hour))
		wantChanges(t, h.m, lpc(Change{
			At: in.Add(2 * time.Hour), From: Failsafe, To: UnlimitedAutonomous,
			Before: fs4200, Stored: expired, Cause: CauseRelease, Rule: "T6b",
		}))
	})

	t.Run("T7", func(t *testing.T) {
		h := drain(autonomous(t))
		now := at(3*time.Minute + time.Second)
		h.m.Heartbeat(at(3 * time.Minute))
		h.write(LPC, active(5000), now)
		wantChanges(t, h.m, lpc(Change{
			At: now, StoredAt: now, From: UnlimitedAutonomous, To: Limited, After: lim5000,
			Cause: CauseLimit, Rule: "T7",
		}))
	})

	t.Run("T10 then T9", func(t *testing.T) {
		h := drain(limited(t, cfg()))
		h.write(LPC, Limit{Value: 5000}, at(31*time.Second))
		wantChanges(t, h.m, lpc(Change{
			At: at(31 * time.Second), StoredAt: at(31 * time.Second),
			From: Limited, To: UnlimitedControlled, Before: lim5000,
			Stored: Limit{Value: 5000}, Cause: CauseRelease, Rule: "T10",
		}))
		h.write(LPC, active(3000), at(32*time.Second))
		wantChanges(t, h.m, lpc(Change{
			At: at(32 * time.Second), StoredAt: at(32 * time.Second),
			From: UnlimitedControlled, To: Limited, After: lim3000,
			Stored: active(3000), Cause: CauseLimit, Rule: "T9",
		}))
	})

	t.Run("T11", func(t *testing.T) {
		h := drain(start(t, cfg()))
		h.m.Heartbeat(at(time.Second))
		h.write(LPC, Limit{Value: 5000, Active: true, Duration: time.Minute, HasDuration: true}, at(2*time.Second))
		drain(h)
		h.m.Tick(at(62 * time.Second))
		wantChanges(t, h.m, lpc(Change{
			At: at(62 * time.Second), From: Limited, To: UnlimitedControlled, Before: lim5000,
			Stored: expired, Cause: CauseExpired, Rule: "T11",
		}))
	})

	t.Run("changed value while limited", func(t *testing.T) {
		h := drain(limited(t, cfg()))
		h.write(LPC, active(3000), at(30*time.Second))
		wantChanges(t, h.m, lpc(Change{
			At: at(30 * time.Second), StoredAt: at(30 * time.Second),
			From: Limited, To: Limited, Before: lim5000, After: lim3000,
			Stored: active(3000), Cause: CauseLimit, Rule: RuleValue,
		}))
	})

	t.Run("failsafe value changed in failsafe", func(t *testing.T) {
		h, in := failsafe(t, cfg())
		drain(h)
		now := in.Add(time.Minute)
		if !h.m.SetFailsafe(3000, ptr(0.0), 2*time.Hour, now) {
			t.Fatal("SetFailsafe refused")
		}
		wantChanges(t, h.m, lpc(Change{
			At: now, From: Failsafe, To: Failsafe, Before: fs4200, After: lim3000,
			Stored: expired, Cause: CauseFailsafe, Rule: RuleFailsafeValue,
		}))
	})

	test := func(at time.Time, before, after Effective) Change {
		return lpc(Change{
			At: at, From: Limited, To: Limited, Before: before, After: after,
			Cause: CauseTest, Rule: RuleTest,
		})
	}

	t.Run("test limit set and cleared", func(t *testing.T) {
		h := drain(limited(t, cfg()))
		h.m.SetTestLimit(LPC, 3000, at(time.Minute), at(10*time.Second))
		wantChanges(t, h.m, test(at(10*time.Second), lim5000, lim3000))
		h.m.ClearTestLimit(LPC, at(20*time.Second))
		wantChanges(t, h.m, test(at(20*time.Second), lim3000, lim5000))
	})

	t.Run("test limit run out", func(t *testing.T) {
		h := drain(limited(t, cfg()))
		h.m.SetTestLimit(LPC, 3000, at(30*time.Second), at(10*time.Second))
		drain(h)
		h.m.Tick(at(45 * time.Second))
		wantChanges(t, h.m, test(at(30*time.Second), lim3000, lim5000))
	})
}

// A heartbeat that went missing unobserved dates the failsafe at its
// deadline, not at the evaluation that noticed it.
func TestJournal_T4Time(t *testing.T) {
	h := start(t, cfg())
	h.m.Heartbeat(t0)
	h.write(LPC, active(5000), t0)
	drain(h)
	h.m.Tick(at(300 * time.Second))
	got, _ := h.m.TakeChanges()
	for _, c := range got {
		if c.Kind == LPC && c.Rule == "T4" {
			if want := at(specHeartbeatTimeout); !c.At.Equal(want) {
				t.Fatalf("At %v, want %v", c.At, want)
			}
			return
		}
	}
	t.Fatalf("no T4 change: %+v", got)
}

// A limit written inactive and a limit run out end in the same state; the
// journal tells them apart.
func TestJournal_T10VersusT11(t *testing.T) {
	run := func(end func(h *harness)) Change {
		h := start(t, cfg())
		h.m.Heartbeat(at(time.Second))
		h.write(LPC, Limit{Value: 5000, Active: true, Duration: time.Minute, HasDuration: true}, at(2*time.Second))
		drain(h)
		end(h)
		got, _ := h.m.TakeChanges()
		if len(got) != 1 || got[0].To != UnlimitedControlled {
			t.Fatalf("changes %+v", got)
		}
		return got[0]
	}
	written := run(func(h *harness) { h.write(LPC, Limit{Value: 5000}, at(30*time.Second)) })
	ranOut := run(func(h *harness) { h.m.Tick(at(62 * time.Second)) })
	if written.Cause != CauseRelease || written.Rule != "T10" {
		t.Errorf("written inactive: %s/%s, want release/T10", written.Cause, written.Rule)
	}
	if ranOut.Cause != CauseExpired || ranOut.Rule != "T11" {
		t.Errorf("run out: %s/%s, want expired/T11", ranOut.Cause, ranOut.Rule)
	}
}

// A machine nobody drains keeps the newest changes and counts the others.
func TestJournal_Bounded(t *testing.T) {
	h := drain(start(t, cfg()))
	const changes = 10_000
	for i := range changes {
		now := at(time.Duration(i) * time.Millisecond)
		if i%2 == 0 {
			h.m.SetTestLimit(LPC, 100, at(time.Minute), now)
		} else {
			h.m.ClearTestLimit(LPC, now)
		}
	}
	got, dropped := h.m.TakeChanges()
	if len(got) > 256 || dropped == 0 || len(got)+dropped != changes {
		t.Fatalf("kept %d, dropped %d of %d", len(got), dropped, changes)
	}
	if last := got[len(got)-1].At; !last.Equal(at((changes - 1) * time.Millisecond)) {
		t.Fatalf("newest change dropped, last kept is at %v", last)
	}
	if got, dropped = h.m.TakeChanges(); len(got) != 0 || dropped != 0 {
		t.Fatalf("second take: %d changes, %d dropped", len(got), dropped)
	}
}
