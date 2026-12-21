// SPDX-License-Identifier: MIT
// Copyright (C) 2026 SukramJ

package cs

import (
	"testing"
	"time"
)

// Tests are named after the rows of notes/2026-12-21-plan.md §4; the
// specification test ids beside them are the ones facts §5 pairs with the
// row (notes/conformance-catalog.md maps them).

// The specification's timings, written out so a changed constant in cs.go
// turns the tests red: heartbeat timeout and release timeout 120 s
// ([LPC-911], [LPC-906], [LPC-921]; facts §5).
const (
	specHeartbeatTimeout = 120 * time.Second
	specReleaseTimeout   = 120 * time.Second
)

var t0 = time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)

func at(d time.Duration) time.Time { return t0.Add(d) }

func ptr[T any](v T) *T { return &v }

func cfg() Config {
	return Config{
		FailsafeConsumption:  4200,
		FailsafeProduction:   ptr(0.0),
		FailsafeDuration:     2 * time.Hour,
		ProductionNominalMax: 10000,
	}
}

type harness struct {
	t *testing.T
	m *Machine
}

func start(t *testing.T, c Config) *harness {
	t.Helper()
	return &harness{t: t, m: New(c, t0)}
}

func (h *harness) state(k Kind, now time.Time) State {
	h.t.Helper()
	return h.m.Status(k, now).State
}

func (h *harness) want(k Kind, now time.Time, s State, eff Effective) {
	h.t.Helper()
	st := h.m.Status(k, now)
	if st.State != s || st.Effective != eff {
		h.t.Fatalf("%s at +%s: state %s effective %+v, want %s %+v", k, now.Sub(t0), st.State, st.Effective, s, eff)
	}
}

// write approves and, on ACK, delivers a limit as the adapter does.
func (h *harness) write(k Kind, l Limit, now time.Time) Verdict {
	h.t.Helper()
	v := h.m.ApproveLimit(k, l, now)
	if v.Accept {
		h.m.LimitReceived(k, l, now)
	}
	return v
}

func active(v float64) Limit { return Limit{Value: v, Active: true} }

var (
	none   = Effective{}
	fs4200 = Effective{Active: true, Value: 4200}
)

// T1, CSInit_001/_002: start in init with the failsafe limit in force.
func TestT1StartsInInitWithTheFailsafeLimit(t *testing.T) {
	h := start(t, cfg())
	h.want(LPC, t0, Init, fs4200)
	h.want(LPP, t0, Init, Effective{Active: true, Value: 0})

	c := cfg()
	c.FailsafeProduction = nil
	h = start(t, c)
	h.want(LPP, t0, Init, none)
}

// T2: heartbeat and a following limit leave init; active → limited,
// inactive → unlimited_controlled.
func TestT2HeartbeatAndFollowingLimitLeaveInit(t *testing.T) {
	h := start(t, cfg())
	h.m.Heartbeat(at(10 * time.Second))
	if v := h.write(LPC, active(5000), at(15*time.Second)); !v.Accept {
		t.Fatalf("verdict %+v", v)
	}
	h.want(LPC, at(15*time.Second), Limited, Effective{Active: true, Value: 5000})

	h = start(t, cfg())
	h.m.Heartbeat(at(10 * time.Second))
	h.write(LPC, Limit{Value: 5000}, at(15*time.Second))
	h.want(LPC, at(15*time.Second), UnlimitedControlled, none)
}

// T2: each use case is left only by its own limit (evcc types.go:14-15).
func TestT2LPCLimitDoesNotReleaseLPP(t *testing.T) {
	h := start(t, cfg())
	h.m.Heartbeat(at(time.Second))
	h.write(LPC, active(5000), at(2*time.Second))
	h.want(LPP, at(2*time.Second), Init, Effective{Active: true, Value: 0})
}

// Verdict "otherwise": a limit before any heartbeat is denied and leaves init untouched.
func TestLimitWithoutPrecedingHeartbeatIsDenied(t *testing.T) {
	h := start(t, cfg())
	v := h.write(LPC, active(5000), at(time.Second))
	if v.Accept || v.Reason != ReasonNoPrecedingHeartbeat {
		t.Fatalf("verdict %+v", v)
	}
	h.want(LPC, at(time.Second), Init, fs4200)
}

// T3, CSTransition3_001: 120 s in init without a limit → unlimited_autonomous.
func TestT3InitReleasesAfter120s(t *testing.T) {
	h := start(t, cfg())
	h.want(LPC, at(specReleaseTimeout-time.Millisecond), Init, fs4200)
	if d, ok := h.m.NextDeadline(t0); !ok || !d.Equal(at(specReleaseTimeout)) {
		t.Fatalf("NextDeadline %v %v, want +120s", d, ok)
	}
	h.want(LPC, at(specReleaseTimeout), UnlimitedAutonomous, none)
}

func limited(t *testing.T, c Config) *harness {
	t.Helper()
	h := start(t, c)
	h.m.Heartbeat(at(time.Second))
	h.write(LPC, active(5000), at(2*time.Second))
	h.want(LPC, at(2*time.Second), Limited, Effective{Active: true, Value: 5000})
	return h
}

// T4, CSTransition5_001, C4: heartbeat missing for 120 s → failsafe, at
// last heartbeat + 120 s exactly; the stored limit is deactivated and stated.
func TestT4MissingHeartbeatEntersFailsafeAtTheDeadline(t *testing.T) {
	h := limited(t, cfg())
	last := at(time.Second)
	// LPP is still in init; its release at +120s comes first.
	h.m.Tick(at(specReleaseTimeout))
	if d, _ := h.m.NextDeadline(at(specReleaseTimeout)); !d.Equal(last.Add(specHeartbeatTimeout)) {
		t.Fatalf("NextDeadline %v, want last heartbeat + 120s", d)
	}
	h.want(LPC, last.Add(specHeartbeatTimeout-time.Millisecond), Limited, Effective{Active: true, Value: 5000})
	h.want(LPC, last.Add(specHeartbeatTimeout), Failsafe, fs4200)
	if got := h.m.TakeDeactivations(); got[LPC] != 5000 {
		t.Fatalf("deactivations %v, want LPC 5000", got)
	}
	if h.m.Status(LPC, last.Add(HeartbeatTimeout)).Stored.Active {
		t.Fatal("stored limit still active in failsafe")
	}
}

func failsafe(t *testing.T, c Config) (*harness, time.Time) {
	t.Helper()
	h := limited(t, c)
	entered := at(time.Second).Add(HeartbeatTimeout)
	h.m.Tick(entered)
	if s := h.state(LPC, entered); s != Failsafe {
		t.Fatalf("state %s, want failsafe", s)
	}
	return h, entered
}

// T5 with T6c: heartbeat back without a limit releases after 120 s, but
// never before the failsafe duration minimum has elapsed.
func TestT5HeartbeatBackReleasesOnlyAfterTheDurationMinimum(t *testing.T) {
	h, entered := failsafe(t, cfg())
	h.m.Heartbeat(entered.Add(time.Minute))
	h.want(LPC, entered.Add(3*time.Minute), Failsafe, fs4200) // 120 s back, minimum not elapsed
	keepAlive(h, entered.Add(time.Minute), entered.Add(2*time.Hour))
	h.want(LPC, entered.Add(2*time.Hour), UnlimitedAutonomous, none)
}

// keepAlive sends heartbeats every 60 s in [from, to].
func keepAlive(h *harness, from, to time.Time) {
	for t := from; !t.After(to); t = t.Add(time.Minute) {
		h.m.Heartbeat(t)
	}
}

// T6, CSFS_002, D4 default: without heartbeat failsafe has no upper bound.
func TestT6FailsafeStaysWithoutHeartbeat(t *testing.T) {
	h, entered := failsafe(t, cfg())
	h.want(LPC, entered.Add(72*time.Hour), Failsafe, fs4200)
	if _, ok := h.m.NextDeadline(entered.Add(time.Hour)); ok {
		t.Fatal("a deadline in failsafe without heartbeat and without the switch")
	}
}

// T6b, CSTransition10_001, D4 switch: leave after the duration minimum.
func TestT6bExitAfterDurationSwitch(t *testing.T) {
	c := cfg()
	c.ExitAfterDuration = true
	h, entered := failsafe(t, c)
	if d, _ := h.m.NextDeadline(entered); !d.Equal(entered.Add(2 * time.Hour)) {
		t.Fatalf("NextDeadline %v, want entered + 2h", d)
	}
	h.want(LPC, entered.Add(2*time.Hour-time.Second), Failsafe, fs4200) // T6c
	h.want(LPC, entered.Add(2*time.Hour), UnlimitedAutonomous, none)
}

// T2 from failsafe: heartbeat and a following limit leave it before the minimum.
func TestT2LimitLeavesFailsafe(t *testing.T) {
	h, entered := failsafe(t, cfg())
	h.m.Heartbeat(entered.Add(time.Minute))
	h.write(LPC, active(6000), entered.Add(time.Minute+time.Second))
	h.want(LPC, entered.Add(time.Minute+time.Second), Limited, Effective{Active: true, Value: 6000})
}

func autonomous(t *testing.T) *harness {
	t.Helper()
	h := start(t, cfg())
	h.m.Tick(at(ReleaseTimeout))
	if s := h.state(LPC, at(ReleaseTimeout)); s != UnlimitedAutonomous {
		t.Fatalf("state %s", s)
	}
	return h
}

// T7: heartbeat and a following limit leave unlimited_autonomous.
func TestT7AutonomousToLimited(t *testing.T) {
	h := autonomous(t)
	h.m.Heartbeat(at(3 * time.Minute))
	h.write(LPC, active(5000), at(3*time.Minute+time.Second))
	h.want(LPC, at(3*time.Minute+time.Second), Limited, Effective{Active: true, Value: 5000})
}

// T8: a missing heartbeat is no failsafe cause in unlimited_autonomous.
func TestT8AutonomousIgnoresMissingHeartbeat(t *testing.T) {
	h := autonomous(t)
	h.m.Heartbeat(at(3 * time.Minute))
	h.want(LPC, at(time.Hour), UnlimitedAutonomous, none)
}

// T9/T10: an inactive limit releases, an active one limits again.
func TestT9T10ActivationAndRelease(t *testing.T) {
	h := limited(t, cfg())
	h.m.Heartbeat(at(30 * time.Second))
	h.write(LPC, Limit{Value: 5000}, at(31*time.Second))
	h.want(LPC, at(31*time.Second), UnlimitedControlled, none)
	h.write(LPC, active(4500), at(32*time.Second))
	h.want(LPC, at(32*time.Second), Limited, Effective{Active: true, Value: 4500})
}

// T11, CSTransition4_001: an elapsed duration releases and is stated
// deactivated; every received limit restarts the clock.
func TestT11DurationExpiry(t *testing.T) {
	h := start(t, cfg())
	h.m.Heartbeat(at(time.Second))
	l := Limit{Value: 5000, Active: true, Duration: time.Minute, HasDuration: true}
	h.write(LPC, l, at(2*time.Second))
	h.m.Heartbeat(at(50 * time.Second))
	h.write(LPC, l, at(51*time.Second)) // restart: now ends at +111s
	h.want(LPC, at(110*time.Second), Limited, Effective{Active: true, Value: 5000})
	if d, _ := h.m.NextDeadline(at(52 * time.Second)); !d.Equal(at(111 * time.Second)) {
		t.Fatalf("NextDeadline %v, want +111s", d)
	}
	h.want(LPC, at(111*time.Second), UnlimitedControlled, none)
	if got := h.m.TakeDeactivations(); got[LPC] != 5000 {
		t.Fatalf("deactivations %v", got)
	}
}

// Verdict "active with duration 0": ACK, stored deactivated (facts §2).
func TestActiveLimitWithZeroDurationIsAcceptedDeactivated(t *testing.T) {
	h := start(t, cfg())
	h.m.Heartbeat(at(time.Second))
	v := h.write(LPC, Limit{Value: 5000, Active: true, HasDuration: true}, at(2*time.Second))
	if !v.Accept {
		t.Fatalf("verdict %+v", v)
	}
	h.want(LPC, at(2*time.Second), UnlimitedControlled, none)
}

// Verdict "invalid": NACK; following a heartbeat it still counts as written
// and leaves init to unlimited_controlled (CSTransition1_001); the stored
// limit is unchanged.
func TestInvalidLimitIsDeniedButCountsAsWritten(t *testing.T) {
	h := start(t, cfg())
	h.m.Heartbeat(at(time.Second))
	before := h.m.Status(LPC, at(time.Second)).Stored
	v := h.m.ApproveLimit(LPC, active(-1), at(2*time.Second))
	if v.Accept || v.Reason != ReasonInvalidLimit {
		t.Fatalf("verdict %+v", v)
	}
	st := h.m.Status(LPC, at(2*time.Second))
	if st.State != UnlimitedControlled || st.Stored != before {
		t.Fatalf("state %s stored %+v", st.State, st.Stored)
	}
}

// Verdict C6: an active LPP limit without nominal max is denied.
func TestActiveLPPLimitWithoutNominalMaxIsDenied(t *testing.T) {
	c := cfg()
	c.ProductionNominalMax = 0
	h := start(t, c)
	h.m.Heartbeat(at(time.Second))
	if v := h.write(LPP, active(3000), at(2*time.Second)); v.Accept || v.Reason != ReasonNoNominalMax {
		t.Fatalf("verdict %+v", v)
	}
	if v := h.write(LPP, Limit{Value: 3000}, at(3*time.Second)); !v.Accept {
		t.Fatalf("deactivating write: %+v", v)
	}
}

// Verdicts "while controlled" (CSLimited_002) and the 65 s window (CSFS_001, C1).
func TestLimitWriteWindow(t *testing.T) {
	h := limited(t, cfg())
	if v := h.m.ApproveLimit(LPC, active(4000), at(91*time.Second)); !v.Accept {
		t.Fatalf("controlled, 90 s after heartbeat: %+v", v)
	}

	h = autonomous(t)
	hb := at(3 * time.Minute)
	h.m.Heartbeat(hb)
	if v := h.m.ApproveLimit(LPC, active(4000), hb.Add(LimitWriteWindow)); !v.Accept {
		t.Fatalf("not controlled, at the window's end: %+v", v)
	}
	h = autonomous(t)
	h.m.Heartbeat(hb)
	if v := h.m.ApproveLimit(LPC, active(4000), hb.Add(90*time.Second)); v.Accept {
		t.Fatalf("not controlled, 90 s after heartbeat: %+v", v)
	}
}

// Config verdicts.
func TestApproveConfig(t *testing.T) {
	h := start(t, cfg())
	h.m.Heartbeat(at(time.Second))
	if v := h.m.ApproveConfig(ConfigWrite{Consumption: ptr(3000.0)}, at(2*time.Second)); v.Accept {
		t.Fatal("accepted while not controlled")
	}
	h.write(LPC, active(5000), at(3*time.Second))

	cases := []struct {
		name  string
		w     ConfigWrite
		ok    bool
		clamp bool
	}{
		{"consumption", ConfigWrite{Consumption: ptr(3000.0)}, true, false},
		{"negative", ConfigWrite{Consumption: ptr(-1.0)}, false, false},
		{"duration 6h", ConfigWrite{Duration: ptr(6 * time.Hour)}, true, false},
		{"duration 1h", ConfigWrite{Duration: ptr(time.Hour)}, false, false},
		{"duration 25h", ConfigWrite{Duration: ptr(25 * time.Hour)}, false, true},
		{"production, LPP not controlled", ConfigWrite{Production: ptr(0.0)}, false, false},
	}
	for _, tc := range cases {
		v := h.m.ApproveConfig(tc.w, at(4*time.Second))
		if v.Accept != tc.ok || v.ClampDuration != tc.clamp {
			t.Errorf("%s: %+v", tc.name, v)
		}
	}
}

// SetFailsafe: a value written by the box applies at once in failsafe (C3).
func TestSetFailsafeAppliesInFailsafe(t *testing.T) {
	h := start(t, cfg())
	h.m.SetFailsafe(3800, nil, 3*time.Hour, at(time.Second))
	h.want(LPC, at(time.Second), Init, Effective{Active: true, Value: 3800})
	h.want(LPP, at(time.Second), Init, none)
}

// D8: the test limit only tightens and ends by itself.
func TestTestLimitOnlyTightens(t *testing.T) {
	h := limited(t, cfg())
	h.m.SetTestLimit(LPC, 6000, at(time.Minute), at(3*time.Second))
	h.want(LPC, at(4*time.Second), Limited, Effective{Active: true, Value: 5000})
	h.m.SetTestLimit(LPC, 3000, at(time.Minute), at(5*time.Second))
	h.want(LPC, at(6*time.Second), Limited, Effective{Active: true, Value: 3000})
	h.want(LPC, at(time.Minute), Limited, Effective{Active: true, Value: 5000})

	h = autonomous(t)
	h.m.SetTestLimit(LPC, 2000, at(10*time.Minute), at(3*time.Minute))
	h.want(LPC, at(4*time.Minute), UnlimitedAutonomous, Effective{Active: true, Value: 2000})
}
