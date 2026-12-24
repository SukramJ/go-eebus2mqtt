// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package cs

import (
	"fmt"
	"testing"
	"time"
)

// The step sequences of the High-Level Test Specifications LPC and LPP
// V1.0.2 for the Controllable System, on the state machine. Sequences,
// values and expectations are our reading, in notes/s11-guard-spec.md §4.2,
// §4.3 and §5.1; read the test itself in the specification
// (© EEBus Initiative e.V., eebus.org). internal/conformance binds each
// subtest to its id.
//
// Times are written out in seconds after t0 and not derived from the
// constants of cs.go, so that a changed constant turns the tests red.

// atcData are the data sets of HL-LPC and HL-LPP §6.11.2 over the declared
// ranges 0 … 11000 W (LPC) and 0 … 10000 W (LPP): 0, 5 %, a free choice,
// 95 %, 105 %. LPP values are magnitudes, as the adapter hands them over.
// The failsafe limits use the range of the limit (s11-guard-spec.md, G1).
type atcData struct {
	v1, v2, v3, v4, v5 float64
	preset             float64 // failsafe limit of cfg()
}

const (
	atcInvalid      = -1000.0
	atcDur01        = 60 * time.Second
	atcFailsafeLow  = time.Hour + 54*time.Minute    // below the minimum of 2 h
	atcFailsafeFree = 3 * time.Hour                 // free choice
	atcFailsafeHigh = 25*time.Hour + 12*time.Minute // 1.05 × 24 h
	atcHour         = 3600
)

func atcDataOf(k Kind) atcData {
	if k == LPP {
		return atcData{v1: 0, v2: 500, v3: 5000, v4: 9500, v5: 10500, preset: 0}
	}
	return atcData{v1: 0, v2: 550, v3: 5500, v4: 10450, v5: 11550, preset: 4200}
}

// atcRun is one sequence on one use case.
type atcRun struct {
	*harness
	k Kind
	d atcData
}

func (r *atcRun) hb(secs ...int) {
	for _, s := range secs {
		r.m.Heartbeat(atcAt(s))
	}
}

func atcAt(sec int) time.Time { return t0.Add(time.Duration(sec) * time.Second) }

func on(v float64) Limit  { return Limit{Value: v, Active: true} }
func off(v float64) Limit { return Limit{Value: v} }

func timed(l Limit) Limit {
	l.Duration, l.HasDuration = atcDur01, true
	return l
}

// ack writes a limit that must be accepted and lead to want.
func (r *atcRun) ack(sec int, l Limit, want State) {
	r.t.Helper()
	if v := r.write(r.k, l, atcAt(sec)); !v.Accept {
		r.t.Fatalf("+%d s: limit %+v refused: %s", sec, l, v.Reason)
	}
	eff := none
	if want == Limited {
		eff = Effective{Active: true, Value: l.Value}
	}
	r.is(sec, want, eff)
}

// nack writes a limit that must be refused for reason, leave the stored one
// alone and lead to want.
func (r *atcRun) nack(sec int, l Limit, reason string, want State) {
	r.t.Helper()
	stored := r.m.Status(r.k, atcAt(sec)).Stored
	if v := r.write(r.k, l, atcAt(sec)); v.Accept || v.Reason != reason {
		r.t.Fatalf("+%d s: limit %+v answered %+v, want NACK %q", sec, l, v, reason)
	}
	st := r.m.Status(r.k, atcAt(sec))
	if st.State != want || st.Stored != stored {
		r.t.Fatalf("+%d s: after the NACK state %s, stored %+v; want %s, %+v", sec, st.State, st.Stored, want, stored)
	}
}

func (r *atcRun) is(sec int, want State, eff Effective) {
	r.t.Helper()
	r.want(r.k, atcAt(sec), want, eff)
}

func (r *atcRun) inFailsafe(sec int) {
	r.t.Helper()
	r.is(sec, Failsafe, Effective{Active: true, Value: r.d.preset})
}

func (r *atcRun) status(sec int) Status { return r.m.Status(r.k, atcAt(sec)) }

func (r *atcRun) limitOf(v float64) ConfigWrite {
	if r.k == LPP {
		return ConfigWrite{Production: &v}
	}
	return ConfigWrite{Consumption: &v}
}

func durationOf(d time.Duration) ConfigWrite { return ConfigWrite{Duration: &d} }

// config approves and, on ACK, takes the values over as the adapter does.
func (r *atcRun) config(sec int, w ConfigWrite) ConfigVerdict {
	r.t.Helper()
	now := atcAt(sec)
	v := r.m.ApproveConfig(w, now)
	if !v.Accept {
		return v
	}
	consumption, production := *r.m.Status(LPC, now).Failsafe, r.m.Status(LPP, now).Failsafe
	duration := r.m.Status(LPC, now).Duration
	if w.Consumption != nil {
		consumption = *w.Consumption
	}
	if w.Production != nil {
		production = w.Production
	}
	if w.Duration != nil {
		duration = *w.Duration
	}
	if !r.m.SetFailsafe(consumption, production, duration, now) {
		r.t.Fatalf("+%d s: accepted failsafe values %+v were not taken over", sec, w)
	}
	return v
}

func (r *atcRun) configAck(sec int, w ConfigWrite) {
	r.t.Helper()
	if v := r.config(sec, w); !v.Accept {
		r.t.Fatalf("+%d s: failsafe write refused: %s", sec, v.Reason)
	}
}

func (r *atcRun) configNack(sec int, w ConfigWrite, reason string) {
	r.t.Helper()
	before := r.status(sec)
	if v := r.config(sec, w); v.Accept || v.Reason != reason {
		r.t.Fatalf("+%d s: failsafe write answered %+v, want NACK %q", sec, v, reason)
	}
	after := r.status(sec)
	if *after.Failsafe != *before.Failsafe || after.Duration != before.Duration || after.State != before.State {
		r.t.Fatalf("+%d s: a refused failsafe write changed %+v to %+v", sec, before, after)
	}
}

func (r *atcRun) failsafeValues(sec int, limit float64, d time.Duration) {
	r.t.Helper()
	if st := r.status(sec); *st.Failsafe != limit || st.Duration != d {
		r.t.Fatalf("+%d s: failsafe %g W for %s, want %g W for %s", sec, *st.Failsafe, st.Duration, limit, d)
	}
}

func (r *atcRun) storedInactive(sec int) {
	r.t.Helper()
	if st := r.status(sec); st.Stored.Active {
		r.t.Fatalf("+%d s: stored limit %+v, want inactive", sec, st.Stored)
	}
}

// The preconditions: a state and how it is reached.

func (r *atcRun) preUC() {
	r.t.Helper()
	r.hb(10)
	r.ack(20, off(r.d.v3), UnlimitedControlled)
}

func (r *atcRun) preL() {
	r.t.Helper()
	r.hb(10)
	r.ack(20, on(r.d.v3), Limited)
}

func (r *atcRun) preFS() {
	r.t.Helper()
	r.preUC()
	r.inFailsafe(130)
}

func (r *atcRun) preUA() {
	r.t.Helper()
	r.is(120, UnlimitedAutonomous, none)
}

// atcVariant is one run of a case; name is empty for the only one.
type atcVariant struct {
	name string
	cfg  func(*Config)
	run  func(*atcRun)
}

type atcCase struct {
	id       string // without ATC_LPC_ / ATC_LPP_
	variants []atcVariant
}

func single(run func(*atcRun)) []atcVariant { return []atcVariant{{run: run}} }

// perValue repeats a sequence for each value.
func perValue(run func(*atcRun, float64), values ...float64) []atcVariant {
	out := make([]atcVariant, 0, len(values))
	for _, v := range values {
		out = append(out, atcVariant{name: fmt.Sprintf("v=%g", v), run: func(r *atcRun) { r.t.Helper(); run(r, v) }})
	}
	return out
}

// perLimit repeats a sequence for message shapes, given as the merged limit
// they reach the machine as; the merge itself is internal/eebus's.
func perLimit(run func(*atcRun, Limit), limits ...Limit) []atcVariant {
	out := make([]atcVariant, 0, len(limits))
	for _, l := range limits {
		name := "inactive"
		if l.Active {
			name = "active"
		}
		if l.HasDuration {
			name += "_with_duration"
		}
		out = append(out, atcVariant{name: name, run: func(r *atcRun) { r.t.Helper(); run(r, l) }})
	}
	return out
}

func exitAfterDuration(c *Config) { c.ExitAfterDuration = true }

func atcCases(k Kind) []atcCase {
	d := atcDataOf(k)
	invalidBoth := []Limit{on(atcInvalid), off(atcInvalid)}
	limits234 := []float64{d.v2, d.v3, d.v4}
	connection007 := []float64{d.v2, d.v3, d.v4, d.v5}
	if k == LPP {
		// HL-LPP §8.2.2 lists the first data set too, HL-LPC does not.
		connection007 = append([]float64{d.v1}, connection007...)
	}
	return []atcCase{
		{"COM_NT_CSConnection_001", single(func(r *atcRun) {
			r.nack(10, off(d.v3), ReasonNoPrecedingHeartbeat, Init)
			r.is(10, Init, Effective{Active: true, Value: d.preset})
			r.hb(20)
			r.ack(30, off(d.v3), UnlimitedControlled)
		})},
		{"COM_PT_CSConnection_002", single(func(r *atcRun) {
			r.hb(10)
			r.configNack(20, r.limitOf(d.v3), ReasonNotControlled)
			r.ack(30, off(d.v3), UnlimitedControlled)
			r.configAck(40, r.limitOf(d.v3))
			r.failsafeValues(40, d.v3, 2*time.Hour)
		})},
		{"COM_PT_CSConnection_003", perLimit(func(r *atcRun, l Limit) {
			r.hb(10)
			r.nack(20, l, ReasonInvalidLimit, UnlimitedControlled)
			r.configNack(30, r.limitOf(atcInvalid), ReasonInvalidConfig)
			r.configAck(40, r.limitOf(d.v3))
		}, invalidBoth...)},
		{"COM_PT_CSConnection_004", single(func(r *atcRun) {
			r.hb(10)
			r.configNack(20, durationOf(atcFailsafeFree), ReasonNotControlled)
			r.ack(30, off(d.v3), UnlimitedControlled)
		})},
		{"COM_PT_CSConnection_005", single(func(r *atcRun) {
			r.preUC()
			v := r.config(30, durationOf(atcFailsafeHigh))
			if v.Accept || v.Reason != ReasonInvalidConfig || !v.ClampDuration {
				r.t.Fatalf("a duration above 24 h: %+v, want a NACK that clamps", v)
			}
		})},
		{"COM_PT_CSConnection_006", single(func(r *atcRun) {
			r.hb(10)
			r.ack(20, on(d.v5), Limited)
			if st := r.status(20); st.Stored != on(d.v5) || !st.Until.IsZero() {
				r.t.Fatalf("stored %+v until %s, want the value as written without an end", st.Stored, st.Until)
			}
		})},
		{"COM_PT_CSConnection_007", perValue(func(r *atcRun, v float64) {
			r.preUC()
			r.ack(30, on(v), Limited)
			if st := r.status(30); st.Stored != on(v) {
				r.t.Fatalf("stored %+v, want %g W as written", st.Stored, v)
			}
		}, connection007...)},
		{"COM_PT_CSConnection_008", append(perValue(func(r *atcRun, v float64) {
			r.preUC()
			r.configAck(30, r.limitOf(v))
			r.failsafeValues(30, v, 2*time.Hour)
		}, d.v1, d.v2, d.v3, d.v4, d.v5), atcVariant{name: "duration", run: func(r *atcRun) {
			r.preUC()
			if v := r.config(30, durationOf(atcFailsafeLow)); v.Accept || v.Reason != ReasonInvalidConfig || v.ClampDuration {
				r.t.Fatalf("a duration below 2 h: %+v, want a NACK that does not clamp", v)
			}
			r.failsafeValues(30, d.preset, 2*time.Hour)
			r.configAck(31, durationOf(atcFailsafeFree))
			r.failsafeValues(31, d.preset, atcFailsafeFree)
			if v := r.config(32, durationOf(atcFailsafeHigh)); v.Accept || v.Reason != ReasonInvalidConfig || !v.ClampDuration {
				r.t.Fatalf("a duration above 24 h: %+v, want a NACK that clamps", v)
			}
		}})},
		{"COM_PT_CSInit_001", single(func(r *atcRun) {
			for _, sec := range []int{0, 119} {
				r.is(sec, Init, Effective{Active: true, Value: d.preset})
				r.storedInactive(sec)
			}
		})},
		{"COM_PT_CSInit_002", single(func(r *atcRun) {
			r.hb(10)
			r.is(10, Init, Effective{Active: true, Value: d.preset})
			r.storedInactive(10)
			r.failsafeValues(10, d.preset, 2*time.Hour)
		})},
		{"COM_NT_CSLimited_001", perLimit(func(r *atcRun, l Limit) {
			r.preL()
			r.nack(30, l, ReasonInvalidLimit, Limited)
			if st := r.status(30); st.Stored != on(d.v3) {
				r.t.Fatalf("stored %+v, want the limit before the NACK", st.Stored)
			}
		}, invalidBoth...)},
		{"COM_PT_CSLimited_002", single(func(r *atcRun) {
			r.preL()
			r.hb(30)
			r.ack(120, on(d.v3), Limited)
			r.hb(125)
			r.is(125, Limited, Effective{Active: true, Value: d.v3})
		})},
		{"COM_NT_CSUnlCntrl_001", single(func(r *atcRun) {
			r.preUC()
			r.storedInactive(20)
			r.nack(30, on(atcInvalid), ReasonInvalidLimit, UnlimitedControlled)
		})},
		{"COM_PT_CSFS_001", single(func(r *atcRun) {
			r.preFS()
			r.hb(200)
			r.nack(290, off(d.v3), ReasonNoPrecedingHeartbeat, Failsafe)
			r.configNack(291, r.limitOf(d.v3), ReasonNotControlled)
			r.configNack(291, durationOf(atcFailsafeFree), ReasonNotControlled)
			r.hb(292)
			r.ack(293, off(d.v3), UnlimitedControlled)
			r.hb(350)
			r.configAck(460, r.limitOf(d.v3))
		})},
		{"COM_PT_CSFS_002", []atcVariant{
			{name: "stays", run: func(r *atcRun) {
				r.preFS()
				r.inFailsafe(130 + 2*atcHour + 1)
			}},
			{name: "exit_after_duration", cfg: exitAfterDuration, run: func(r *atcRun) {
				r.preFS()
				r.inFailsafe(130 + 2*atcHour - 1)
				r.is(130+2*atcHour, UnlimitedAutonomous, none)
			}},
		}},
		{"COM_PT_CSFS_003", single(func(r *atcRun) {
			r.preFS()
			r.storedInactive(130)
			r.hb(200)
			r.configNack(230, durationOf(atcFailsafeFree), ReasonNotControlled)
			r.inFailsafe(230)
		})},
		{"COM_NT_CSUnlAuto_001", single(func(r *atcRun) {
			r.preUA()
			r.hb(130)
			r.nack(220, off(d.v3), ReasonNoPrecedingHeartbeat, UnlimitedAutonomous)
			r.configNack(221, r.limitOf(d.v3), ReasonNotControlled)
			r.hb(222)
			r.ack(223, off(d.v3), UnlimitedControlled)
			r.hb(280)
			r.configAck(390, r.limitOf(d.v3))
		})},
		// Step 2 only; step 1 needs a device that enforces the limit.
		{"COM_PT_CSUnlAuto_002", single(func(r *atcRun) {
			r.preUA()
			r.storedInactive(120)
		})},
		{"COM_PT_CSTransition1_001", single(func(r *atcRun) {
			r.hb(10)
			r.nack(20, on(atcInvalid), ReasonInvalidLimit, UnlimitedControlled)
		})},
		{"COM_PT_CSTransition1_002", perLimit(func(r *atcRun, l Limit) {
			r.hb(10)
			r.ack(20, l, UnlimitedControlled)
		}, off(d.v3), timed(off(d.v3)))},
		{"COM_PT_CSTransition2_001", perValue(func(r *atcRun, v float64) {
			r.hb(10)
			r.ack(20, timed(on(v)), Limited)
			if st := r.status(20); !st.Until.Equal(atcAt(80)) {
				r.t.Fatalf("limited until %s, want +80 s", st.Until)
			}
		}, limits234...)},
		{"COM_PT_CSTransition3_001", single(func(r *atcRun) {
			r.is(119, Init, Effective{Active: true, Value: d.preset})
			r.is(120, UnlimitedAutonomous, none)
			r.is(130, UnlimitedAutonomous, none)
		})},
		{"COM_PT_CSTransition3_002", single(func(r *atcRun) {
			r.hb(10)
			r.is(119, Init, Effective{Active: true, Value: d.preset})
			r.is(130, UnlimitedAutonomous, none)
		})},
		{"COM_PT_CSTransition4_001", perValue(func(r *atcRun, v float64) {
			r.preUC()
			r.ack(30, timed(on(v)), Limited)
		}, limits234...)},
		{"COM_PT_CSTransition5_001", single(func(r *atcRun) {
			r.preUC()
			r.is(129, UnlimitedControlled, none)
			if next, ok := r.m.NextDeadline(atcAt(129)); !ok || !next.Equal(atcAt(130)) {
				r.t.Fatalf("next deadline %s (%t), want +130 s", next, ok)
			}
			r.inFailsafe(130)
			if st := r.status(130); !st.Since.Equal(atcAt(130)) {
				r.t.Fatalf("failsafe since %s, want +130 s", st.Since)
			}
		})},
		{"COM_PT_CSTransition6_001", single(func(r *atcRun) {
			r.preL()
			r.ack(30, timed(on(d.v3)), Limited)
			r.hb(60)
			if st := r.status(60); !st.Until.Equal(atcAt(90)) {
				r.t.Fatalf("limited until %s, want +90 s", st.Until)
			}
			r.is(89, Limited, Effective{Active: true, Value: d.v3})
			r.is(90, UnlimitedControlled, none)
			if st := r.status(90); st.Stored != off(d.v3) {
				r.t.Fatalf("stored %+v, want the limit inactive without a duration", st.Stored)
			}
			if v, ok := r.m.TakeDeactivations()[r.k]; !ok || v != d.v3 {
				r.t.Fatalf("deactivation to state: %g (%t), want %g", v, ok, d.v3)
			}
		})},
		{"COM_PT_CSTransition6_002", perLimit(func(r *atcRun, l Limit) {
			r.preL()
			r.ack(30, l, UnlimitedControlled)
		}, off(d.v3), timed(off(d.v3)))},
		{"COM_PT_CSTransition7_001", perValue(func(r *atcRun, v float64) {
			r.preL()
			r.configAck(30, r.limitOf(v))
			r.is(129, Limited, Effective{Active: true, Value: d.v3})
			r.is(130, Failsafe, Effective{Active: true, Value: v})
		}, limits234...)},
		{"COM_PT_CSTransition8_001", perLimit(func(r *atcRun, l Limit) {
			r.preFS()
			r.hb(200)
			r.nack(210, l, ReasonInvalidLimit, UnlimitedControlled)
		}, invalidBoth...)},
		{"COM_PT_CSTransition8_002", perValue(func(r *atcRun, v float64) {
			r.preFS()
			r.hb(200)
			r.ack(210, off(v), UnlimitedControlled)
		}, limits234...)},
		{"COM_PT_CSTransition9_001", perValue(func(r *atcRun, v float64) {
			r.preFS()
			r.hb(200)
			r.ack(210, on(v), Limited)
		}, limits234...)},
		{"COM_PT_CSTransition10_001", []atcVariant{
			{name: "stays", run: func(r *atcRun) {
				r.preUC()
				r.configAck(30, durationOf(atcFailsafeFree))
				r.inFailsafe(130)
				r.inFailsafe(130 + 3*atcHour + 130)
			}},
			{name: "exit_after_duration", cfg: exitAfterDuration, run: func(r *atcRun) {
				r.preUC()
				r.configAck(30, durationOf(atcFailsafeFree))
				r.inFailsafe(130)
				r.inFailsafe(130 + 3*atcHour - 1)
				r.is(130+3*atcHour, UnlimitedAutonomous, none)
			}},
		}},
		{"COM_PT_CSTransition10_002", []atcVariant{
			{name: "one_heartbeat", run: func(r *atcRun) {
				r.preFS()
				r.hb(200)
				r.inFailsafe(330)
			}},
			{name: "heartbeats_continue", run: func(r *atcRun) {
				r.preFS()
				r.hb(200, 250, 300)
				r.inFailsafe(319)
				r.is(320, UnlimitedAutonomous, none)
			}},
		}},
		{"COM_PT_CSTransition11_001", perLimit(func(r *atcRun, l Limit) {
			r.preUA()
			r.hb(130)
			r.nack(140, l, ReasonInvalidLimit, UnlimitedControlled)
		}, invalidBoth...)},
		{"COM_PT_CSTransition11_002", single(func(r *atcRun) {
			r.preUA()
			r.hb(130)
			r.ack(140, off(d.v3), UnlimitedControlled)
		})},
		{"COM_PT_CSTransition12_001", perValue(func(r *atcRun, v float64) {
			r.preUA()
			r.hb(130)
			r.ack(140, on(v), Limited)
		}, limits234...)},
	}
}

func runATC(t *testing.T, k Kind, prefix string) {
	t.Helper()
	for _, c := range atcCases(k) {
		t.Run(prefix+c.id, func(t *testing.T) {
			for _, v := range c.variants {
				run := func(t *testing.T) {
					t.Helper()
					conf := cfg()
					if v.cfg != nil {
						v.cfg(&conf)
					}
					v.run(&atcRun{harness: start(t, conf), k: k, d: atcDataOf(k)})
				}
				if v.name == "" {
					run(t)
					continue
				}
				t.Run(v.name, run)
			}
		})
	}
}

func TestATC_LPC(t *testing.T) { runATC(t, LPC, "ATC_LPC_") }
func TestATC_LPP(t *testing.T) { runATC(t, LPP, "ATC_LPP_") }
