// SPDX-License-Identifier: MIT
// Copyright (C) 2026 SukramJ

package cs

import (
	"testing"
	"time"
)

// allowed are the transitions of plan §4 as one input can show them (T2
// passes through unlimited_controlled to limited within one evaluation).
var allowed = map[State]map[State]bool{
	Init:                {Limited: true, UnlimitedControlled: true, UnlimitedAutonomous: true},
	Failsafe:            {Limited: true, UnlimitedControlled: true, UnlimitedAutonomous: true},
	Limited:             {UnlimitedControlled: true, Failsafe: true},
	UnlimitedControlled: {Limited: true, Failsafe: true},
	UnlimitedAutonomous: {Limited: true, UnlimitedControlled: true},
}

// FuzzInvariants drives the machine with random inputs and checks the
// invariants of plan §4 after every one: the effective limit is never
// negative; in init and failsafe it is the failsafe limit, or a stricter
// test limit; a NACK never
// changes the stored limit; states change only along the table; failsafe
// is never left for unlimited_autonomous before the failsafe duration
// minimum; after a tick no deadline lies in the past (C4).
func FuzzInvariants(f *testing.F) {
	f.Add([]byte{0, 1, 2, 10, 3, 200, 1, 5, 4, 0})
	f.Add([]byte{1, 0, 2, 50, 0, 255, 6, 1, 3, 3, 5, 9})
	f.Fuzz(func(t *testing.T, ops []byte) {
		c := cfg()
		c.ExitAfterDuration = len(ops)%2 == 1
		m := New(c, t0)
		now := t0
		prev := [2]State{Init, Init}
		failsafeSince := [2]time.Time{}

		for i := 0; i+1 < len(ops); i += 2 {
			op, arg := ops[i]%8, ops[i+1]
			k := Kind(arg & 1)
			now = now.Add(time.Duration(arg) * 7 * time.Second)
			value := float64(int(arg)-20) * 100 // includes negatives

			check(t, m, now, &prev, &failsafeSince)
			before := m.Status(k, now).Stored
			switch op {
			case 0:
				m.Heartbeat(now)
			case 1, 2:
				l := Limit{Value: value, Active: op == 1}
				if arg&2 != 0 {
					l.Duration, l.HasDuration = time.Duration(arg)*time.Second, true
				}
				v := m.ApproveLimit(k, l, now)
				if !v.Accept {
					if got := m.Status(k, now).Stored; got != before {
						t.Fatalf("NACK changed the stored limit: %+v → %+v", before, got)
					}
				} else {
					m.LimitReceived(k, l, now)
				}
			case 3:
				m.Tick(now)
				if d, ok := m.NextDeadline(now); ok && !d.After(now) {
					t.Fatalf("deadline %v not after now %v", d, now)
				}
			case 4:
				now = now.Add(time.Duration(arg) * time.Minute)
				m.Tick(now)
			case 5:
				d := time.Duration(arg) * 10 * time.Minute
				if v := m.ApproveConfig(ConfigWrite{Duration: &d}, now); v.Accept {
					m.SetFailsafe(c.FailsafeConsumption, c.FailsafeProduction, d, now)
				}
			case 6:
				m.TakeDeactivations()
			case 7:
				m.SetTestLimit(k, value, now.Add(time.Duration(arg)*time.Minute), now)
			}

			check(t, m, now, &prev, &failsafeSince)
		}
	})
}

func check(t *testing.T, m *Machine, now time.Time, prev *[2]State, failsafeSince *[2]time.Time) {
	t.Helper()
	for _, kk := range []Kind{LPC, LPP} {
		st := m.Status(kk, now)
		if st.Effective.Value < 0 {
			t.Fatalf("%s effective %v < 0", kk, st.Effective.Value)
		}
		if st.State.failsafe() {
			fs, ok := m.failsafeLimit(kk)
			want := Effective{}
			if ok {
				want = Effective{Active: true, Value: fs}
			}
			// never looser than the failsafe limit; only a test limit
			// may tighten it (F6)
			if st.TestLimit == nil && st.Effective != want ||
				st.TestLimit != nil && ok && (!st.Effective.Active || st.Effective.Value > fs) {
				t.Fatalf("%s in %s: effective %+v, failsafe %+v, test %v", kk, st.State, st.Effective, want, st.TestLimit)
			}
		}
		if p := prev[kk]; p != st.State {
			if !allowed[p][st.State] {
				t.Fatalf("%s: %s → %s not in the table", kk, p, st.State)
			}
			// T6c: without heartbeat, never before the minimum (T5 may, F1)
			if p == Failsafe && st.State == UnlimitedAutonomous && !m.heartbeatOK(now) &&
				st.Since.Sub(failsafeSince[kk]) < m.cfg.FailsafeDuration {
				t.Fatalf("%s left failsafe after %s < minimum %s", kk, st.Since.Sub(failsafeSince[kk]), m.cfg.FailsafeDuration)
			}
			if st.State == Failsafe {
				failsafeSince[kk] = st.Since
			}
		}
		prev[kk] = st.State
	}
}
