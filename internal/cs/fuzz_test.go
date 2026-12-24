// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package cs

import (
	"math"
	"testing"
	"time"
)

// allowed are the transitions of docs/state-machine.md as one input can show them (T2
// passes through unlimited_controlled to limited within one evaluation).
var allowed = map[State]map[State]bool{
	Init:                {Limited: true, UnlimitedControlled: true, UnlimitedAutonomous: true},
	Failsafe:            {Limited: true, UnlimitedControlled: true, UnlimitedAutonomous: true},
	Limited:             {UnlimitedControlled: true, Failsafe: true},
	UnlimitedControlled: {Limited: true, Failsafe: true},
	UnlimitedAutonomous: {Limited: true, UnlimitedControlled: true},
}

// FuzzInvariants drives the machine with random inputs and checks the
// invariants of docs/state-machine.md after every one: the effective limit is
// never negative; in init and failsafe it is the failsafe limit, or a stricter
// test limit; a NACK never changes the stored limit; states change only along
// the table; without a heartbeat, failsafe is never left for
// unlimited_autonomous before the failsafe duration minimum; after a tick no deadline lies in the past; the
// journal is a chain per use case and ends at what Status says; a refused
// failsafe value changes nothing, and what is in force is a valid power and
// lies within 2 h … 24 h.
func FuzzInvariants(f *testing.F) {
	f.Add([]byte{0, 1, 2, 10, 3, 200, 1, 5, 4, 0})
	f.Add([]byte{7, 22, 8, 0})                                   // a test limit set and cleared
	f.Add([]byte{0, 0, 9, 40, 9, 253, 10, 90, 10, 253, 10, 254}) // failsafe values, good and odd
	f.Add([]byte{11, 1, 6, 0, 0, 0, 1, 255, 1, 253})             // a restored deactivation, odd limits
	f.Add([]byte{1, 0, 2, 50, 0, 255, 6, 1, 3, 3, 5, 9})
	f.Fuzz(func(t *testing.T, ops []byte) {
		c := cfg()
		c.ExitAfterDuration = len(ops)%2 == 1
		m := New(c, t0)
		now := t0
		prev := [2]State{Init, Init}
		failsafeSince := [2]time.Time{}
		var chain [2]Change // the last change of each use case
		follow(t, m, &chain)

		for i := 0; i+1 < len(ops); i += 2 {
			op, arg := ops[i]%12, ops[i+1]
			k := Kind(arg & 1)
			now = now.Add(time.Duration(arg) * 7 * time.Second)
			value := fuzzPower(arg)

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
			case 8:
				m.ClearTestLimit(k, now)
			case 9:
				w := ConfigWrite{Consumption: &value}
				if k == LPP {
					w = ConfigWrite{Production: &value}
				}
				was := failsafeValues(m, now)
				if v := m.ApproveConfig(w, now); v.Accept && !usable(value) {
					t.Fatalf("%s failsafe limit %v accepted", k, value)
				}
				if got := failsafeValues(m, now); got != was {
					t.Fatalf("ApproveConfig changed the failsafe values: %+v → %+v", was, got)
				}
			case 10:
				consumption, production := value, (*float64)(nil)
				if k == LPP {
					consumption, production = c.FailsafeConsumption, &value
				}
				was := failsafeValues(m, now)
				// %200, so that the odd powers meet durations in range
				if !m.SetFailsafe(consumption, production, time.Duration(arg%200)*10*time.Minute, now) {
					if got := failsafeValues(m, now); got != was {
						t.Fatalf("a refused SetFailsafe changed %+v → %+v", was, got)
					}
				}
			case 11:
				m.RestoreDeactivation(k)
			}

			// Taken before Status evaluates again, so an input that did
			// not record its change is seen.
			follow(t, m, &chain)
			for _, kk := range []Kind{LPC, LPP} {
				st := m.Status(kk, now)
				if chain[kk].To != st.State || chain[kk].After != st.Effective {
					t.Fatalf("%s: journal ends in %s %+v, status %s %+v",
						kk, chain[kk].To, chain[kk].After, st.State, st.Effective)
				}
			}

			check(t, m, now, &prev, &failsafeSince)
		}
	})
}

// fuzzPower is a power by argument: −2 kW … 23.2 kW, and for 253 … 255
// NaN, +Inf and −Inf.
func fuzzPower(arg byte) float64 {
	switch arg {
	case 253:
		return math.NaN()
	case 254:
		return math.Inf(1)
	case 255:
		return math.Inf(-1)
	}
	return float64(int(arg)-20) * 100
}

func usable(w float64) bool { return w >= 0 && !math.IsInf(w, 1) }

// inForce are the failsafe values as Status states them, −1 for none.
type inForce struct {
	lpc, lpp float64
	duration time.Duration
}

func failsafeValues(m *Machine, now time.Time) inForce {
	value := func(k Kind) float64 {
		if fs := m.Status(k, now).Failsafe; fs != nil {
			return *fs
		}
		return -1
	}
	return inForce{value(LPC), value(LPP), m.Status(LPC, now).Duration}
}

func check(t *testing.T, m *Machine, now time.Time, prev *[2]State, failsafeSince *[2]time.Time) {
	t.Helper()
	for _, kk := range []Kind{LPC, LPP} {
		st := m.Status(kk, now)
		if st.Effective.Value < 0 {
			t.Fatalf("%s effective %v < 0", kk, st.Effective.Value)
		}
		if st.Failsafe != nil && !usable(*st.Failsafe) {
			t.Fatalf("%s failsafe limit %v", kk, *st.Failsafe)
		}
		if st.Duration < MinFailsafeDuration || st.Duration > MaxFailsafeDuration {
			t.Fatalf("%s failsafe duration %s", kk, st.Duration)
		}
		if st.State.failsafe() {
			fs, ok := m.failsafeLimit(kk)
			want := Effective{}
			if ok {
				want = Effective{Active: true, Value: fs}
			}
			// never looser than the failsafe limit; only a test limit
			// may tighten it
			if st.TestLimit == nil && st.Effective != want ||
				st.TestLimit != nil && ok && (!st.Effective.Active || st.Effective.Value > fs) {
				t.Fatalf("%s in %s: effective %+v, failsafe %+v, test %v", kk, st.State, st.Effective, want, st.TestLimit)
			}
		}
		if p := prev[kk]; p != st.State {
			if !allowed[p][st.State] {
				t.Fatalf("%s: %s → %s not in the table", kk, p, st.State)
			}
			// T6c: without heartbeat, never before the minimum (T5 may)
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

// follow takes the journal and requires each change to start where the
// previous one of its use case ended.
func follow(t *testing.T, m *Machine, chain *[2]Change) {
	t.Helper()
	changes, dropped := m.TakeChanges()
	if dropped != 0 {
		t.Fatalf("%d changes dropped", dropped)
	}
	for i := range changes {
		c := &changes[i]
		last := chain[c.Kind]
		if c.From != last.To || c.Before != last.After {
			t.Fatalf("%s: change from %s %+v, previous ended in %s %+v",
				c.Kind, c.From, c.Before, last.To, last.After)
		}
		chain[c.Kind] = *c
	}
}
