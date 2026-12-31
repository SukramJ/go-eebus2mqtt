// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors. Portions derived from evcc, Copyright evcc.io (andig, naltatis, premultiply), MIT.

// Package cs is the §14a state machine of the Controllable System: one
// instance per use case (LPC, LPP) sharing one heartbeat. It is pure: no
// eeBUS library, no clock — every input carries the time it happened at,
// and the caller wakes the machine at [Machine.NextDeadline].
//
// The rules are the table of docs/state-machine.md (rows T1–T11 and the
// verdict table); each mirrors evcc at f8b532c8a (hems/eebus) unless the row
// says otherwise, and notes/lpc-lpp-facts.md §5 and §9 hold the sources and
// the specification's reading. Comments name the row.
//
// Values are watts as magnitudes: the LPP feed-in limit, negative on the
// wire, is positive here; the adapter converts.
package cs

import (
	"math"
	"sync"
	"time"
)

// Structure: parallel to hems/eebus/eebus.go (evcc) — a control box meets the same states, timeouts and answers here as at evcc.

// Timings of docs/state-machine.md.
const (
	// HeartbeatTimeout: no heartbeat for this long is a missing heartbeat (T4).
	HeartbeatTimeout = 120 * time.Second
	// ReleaseTimeout: init without a limit (T3), and failsafe with the
	// heartbeat back but no limit (T5), end after this long.
	ReleaseTimeout = 120 * time.Second
	// LimitWriteWindow: outside "controlled" a limit write is evaluated only
	// this long after a heartbeat. The specification says 60 s; 65 s is
	// evcc's value, kept on purpose.
	LimitWriteWindow = 65 * time.Second
	// MinFailsafeDuration and MaxFailsafeDuration bound the failsafe
	// duration minimum a box may write (verdict table).
	MinFailsafeDuration = 2 * time.Hour
	MaxFailsafeDuration = 24 * time.Hour
)

// Kind is the use case.
type Kind int

// The two use cases.
const (
	LPC Kind = iota // limitation of power consumption
	LPP             // limitation of power production (feed-in)
)

func (k Kind) String() string {
	if k == LPP {
		return "lpp"
	}
	return "lpc"
}

// State is the published state of one use case. evcc's "normal" is split
// by whether a limit is in force.
type State string

// States of docs/state-machine.md.
const (
	Init                State = "init"
	Limited             State = "limited"
	UnlimitedControlled State = "unlimited_controlled"
	Failsafe            State = "failsafe"
	UnlimitedAutonomous State = "unlimited_autonomous"
)

func (s State) failsafe() bool   { return s == Init || s == Failsafe }
func (s State) controlled() bool { return s == Limited || s == UnlimitedControlled }

// Limit is a limit as the box states it. Duration is the time remaining at
// receipt; HasDuration tells an absent duration (no expiry) from an
// explicit 0, which the adapter must distinguish (notes/lpc-lpp-facts.md §2).
type Limit struct {
	Value       float64
	Active      bool
	Duration    time.Duration
	HasDuration bool
}

// Verdict answers a write.
type Verdict struct {
	Accept bool
	Reason string // set on a NACK
}

// Reasons of a NACK.
const (
	ReasonInvalidLimit         = "invalid limit"
	ReasonNoNominalMax         = "production nominal max not configured"
	ReasonNoPrecedingHeartbeat = "no preceding heartbeat"
	ReasonNotControlled        = "no heartbeat and limit received"
	ReasonInvalidConfig        = "invalid"
	ReasonAmbiguousLimit       = "ambiguous limit write"
	ReasonUnsupportedLimit     = "unsupported form of a limit write"
	ReasonUnsupportedConfig    = "unsupported form of a configuration write"
	ReasonNotLimitHolder       = "not from the device that sets the limits"
	ReasonOtherLimit           = "refused with the other limit of the same write"
	ReasonNotStored            = "not stored"
)

// Config are the values in force at start: the failsafe values are the
// configured presets or the ones the box wrote earlier (the adapter
// resolves them).
type Config struct {
	FailsafeConsumption  float64
	FailsafeProduction   *float64 // nil: no failsafe feed-in limit
	FailsafeDuration     time.Duration
	ProductionNominalMax float64 // 0: active LPP limits are declined
	ExitAfterDuration    bool    // row T6b
}

// Effective is the limit in force.
type Effective struct {
	Active bool
	Value  float64
}

// Status is the observable state of one use case.
type Status struct {
	Kind        Kind
	State       State
	Since       time.Time
	Effective   Effective
	Stored      Limit     // the box's limit as stored
	StoredAt    time.Time // when it was received
	Until       time.Time // end of its duration; zero without one
	Applied     bool      // the stored limit is in force
	Failsafe    *float64
	Duration    time.Duration // failsafe duration minimum
	Heartbeat   time.Time     // last heartbeat, zero if none
	LastVerdict *Verdict
	TestLimit   *float64 // in force until TestUntil
	TestUntil   time.Time
}

type useCase struct {
	kind         Kind
	state        State
	since        time.Time
	limitAt      time.Time // last limit of this use case written or received
	stored       Limit
	storedAt     time.Time
	applied      bool
	appliedSince time.Time
	deactivated  bool // stored limit to be stated as deactivated to the box
	verdict      *Verdict
	testValue    *float64
	testUntil    time.Time

	// journal (journal.go)
	rule      string    // the rule of this evaluation, see mark
	testEnded time.Time // end of a test limit that ran out in it
	last      recorded
}

// Machine is the state machine of both use cases. Safe for concurrent use.
type Machine struct {
	mu  sync.Mutex
	cfg Config

	lastHeartbeat time.Time
	heartbeatFrom time.Time // first heartbeat since it was last missing
	returnedAt    time.Time // heartbeat back while a use case is in init/failsafe

	uc      [2]*useCase
	journal journal
}

// New starts the machine: both use cases enter init with the failsafe limit
// in force (T1).
func New(cfg Config, now time.Time) *Machine {
	m := &Machine{cfg: cfg}
	for _, k := range []Kind{LPC, LPP} {
		m.uc[k] = &useCase{kind: k, state: Init, since: now, rule: "T1"}
		m.record(m.uc[k], now)
	}
	return m
}

// Heartbeat records a heartbeat of the box.
func (m *Machine) Heartbeat(now time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	// Evaluate the gap first: a missing heartbeat no tick observed must
	// still be taken (T4) before this heartbeat ends it.
	m.evaluate(now)
	if !m.heartbeatOK(now) {
		m.heartbeatFrom = now
	}
	m.lastHeartbeat = now
	m.evaluate(now)
}

// Tick evaluates the timer rules; call it at NextDeadline and periodically.
func (m *Machine) Tick(now time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.evaluate(now)
}

// AcceptsLimit reports whether a limit write of k would be evaluated now, that
// is, not refused with ReasonNoPrecedingHeartbeat.
func (m *Machine) AcceptsLimit(k Kind, now time.Time) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.evaluate(now)
	return m.acceptsLimitWrite(m.uc[k], now)
}

// AcceptsConfig reports whether w would be evaluated now, that is, not refused
// with ReasonNotControlled.
func (m *Machine) AcceptsConfig(w ConfigWrite, now time.Time) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.evaluate(now)
	return m.acceptsConfigWrite(w, now)
}

// ApproveLimit decides on a pending limit write (verdict table). A NACK
// never changes the stored limit; a NACKed write that would have been
// evaluated still counts as written for T2/T7.
func (m *Machine) ApproveLimit(k Kind, l Limit, now time.Time) Verdict {
	return m.ApproveLimits(map[Kind]Limit{k: l}, now)[k]
}

// ApproveLimits decides on a write that carries the limits of several use
// cases. It has one answer, so one refused limit refuses the others too, with
// ReasonOtherLimit; they don't count as written.
func (m *Machine) ApproveLimits(limits map[Kind]Limit, now time.Time) map[Kind]Verdict {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.evaluate(now)
	out := make(map[Kind]Verdict, len(limits))
	refused := false
	for k, l := range limits {
		out[k] = m.limitVerdict(k, l, now)
		refused = refused || !out[k].Accept
	}
	for k, v := range out {
		uc := m.uc[k]
		switch {
		case !v.Accept:
			if v.Reason != ReasonNoPrecedingHeartbeat && m.acceptsLimitWrite(uc, now) {
				uc.limitAt = now
			}
		case refused:
			v = Verdict{Reason: ReasonOtherLimit}
			out[k] = v
		default:
			uc.deactivated = false // superseded by this limit
		}
		uc.verdict = &v
	}
	m.evaluate(now)
	return out
}

// limitVerdict is the verdict table for one limit; caller holds mu.
func (m *Machine) limitVerdict(k Kind, l Limit, now time.Time) Verdict {
	switch {
	case invalid(l.Value):
		return Verdict{Reason: ReasonInvalidLimit}
	// An active limit with duration 0 is a deactivation (notes/lpc-lpp-facts.md §2) and
	// is accepted.
	case k == LPP && l.Active && (!l.HasDuration || l.Duration != 0) && m.cfg.ProductionNominalMax <= 0:
		return Verdict{Reason: ReasonNoNominalMax}
	case !m.acceptsLimitWrite(m.uc[k], now):
		return Verdict{Reason: ReasonNoPrecedingHeartbeat}
	}
	return Verdict{Accept: true}
}

// RefuseLimit records the refusal of a write whose form the bridge does not
// follow. Unlike a limit refused in ApproveLimit it does not count as written
// for T2/T7: init and failsafe keep their limit.
func (m *Machine) RefuseLimit(k Kind, reason string, now time.Time) Verdict {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.evaluate(now)
	v := Verdict{Reason: reason}
	m.uc[k].verdict = &v
	return v
}

// LimitReceived stores a limit the box wrote (after an ACK). It is stored as
// sent, also above the nominal max; an active limit with an explicit
// duration 0 is stored deactivated (notes/lpc-lpp-facts.md §2).
func (m *Machine) LimitReceived(k Kind, l Limit, now time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if invalid(l.Value) {
		return
	}
	uc := m.uc[k]
	if l.Active && l.HasDuration && l.Duration == 0 {
		l.Active = false
	}
	uc.stored, uc.storedAt, uc.limitAt = l, now, now
	if uc.applied {
		uc.appliedSince = now // the duration is remaining time: restart the clock
	}
	m.evaluate(now)
}

// ConfigWrite is a pending write of failsafe values; nil fields are not written.
type ConfigWrite struct {
	Consumption *float64
	Production  *float64
	Duration    *time.Duration
}

// ConfigVerdict answers a ConfigWrite. ClampDuration asks the adapter to set
// its own failsafe duration minimum to MaxFailsafeDuration (verdict table).
type ConfigVerdict struct {
	Verdict
	ClampDuration bool
}

// ApproveConfig decides on a write of failsafe values (verdict table): denied
// unless the heartbeat is present and the use case of every written value is
// controlled; denied for a negative limit or a duration outside 2 h … 24 h.
func (m *Machine) ApproveConfig(w ConfigWrite, now time.Time) ConfigVerdict {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.evaluate(now)

	if !m.acceptsConfigWrite(w, now) {
		return ConfigVerdict{Verdict: Verdict{Reason: ReasonNotControlled}}
	}

	var out ConfigVerdict
	bad := w.Consumption != nil && invalid(*w.Consumption) || w.Production != nil && invalid(*w.Production)
	if w.Duration != nil {
		d := *w.Duration
		bad = bad || d < MinFailsafeDuration || d > MaxFailsafeDuration
		out.ClampDuration = d > MaxFailsafeDuration
	}
	if bad {
		out.Reason = ReasonInvalidConfig
		return out
	}
	out.Accept = true
	return out
}

// SetFailsafe replaces the failsafe values in force: the ones the box wrote, or
// the configured ones again. In init and failsafe the new limit applies at
// once. Invalid values are refused and change nothing. evcc drops an invalid
// limit here too, but takes the duration unchecked (hems/eebus/events.go:363-423).
func (m *Machine) SetFailsafe(consumption float64, production *float64, duration time.Duration, now time.Time) bool {
	if invalid(consumption) || production != nil && invalid(*production) ||
		duration < MinFailsafeDuration || duration > MaxFailsafeDuration {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.cfg.FailsafeConsumption = consumption
	m.cfg.FailsafeProduction = production
	m.cfg.FailsafeDuration = duration
	m.evaluate(now)
	return true
}

// SetTestLimit sets a simulated limit until until. It only ever
// tightens: the effective limit is the stricter of the real and the test
// one, in every state — in init and failsafe too.
func (m *Machine) SetTestLimit(k Kind, value float64, until, now time.Time) bool {
	if invalid(value) || !until.After(now) {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.evaluate(now)
	m.uc[k].testValue, m.uc[k].testUntil = &value, until
	m.record(m.uc[k], now)
	return true
}

// ClearTestLimit removes the simulated limit.
func (m *Machine) ClearTestLimit(k Kind, now time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.evaluate(now)
	m.uc[k].testValue, m.uc[k].testUntil = nil, time.Time{}
	m.record(m.uc[k], now)
}

// TakeDeactivations returns the use cases whose stored limit the machine
// deactivated itself (failsafe, autonomous, expiry) and that must be stated
// to the box as deactivated, with the stored value; it clears them.
func (m *Machine) TakeDeactivations() map[Kind]float64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out map[Kind]float64
	for _, uc := range m.uc {
		if uc.deactivated {
			if out == nil {
				out = map[Kind]float64{}
			}
			out[uc.kind] = uc.stored.Value
			uc.deactivated = false
		}
	}
	return out
}

// RestoreDeactivation puts a deactivation back that could not be stated.
func (m *Machine) RestoreDeactivation(k Kind) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.uc[k].deactivated = true
}

// Status returns the observable state of one use case at now.
func (m *Machine) Status(k Kind, now time.Time) Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.evaluate(now)
	uc := m.uc[k]
	s := Status{
		Kind: k, State: uc.state, Since: uc.since,
		Effective: m.effective(uc, now),
		Stored:    uc.stored, StoredAt: uc.storedAt, Applied: uc.applied,
		Duration:  m.cfg.FailsafeDuration,
		Heartbeat: m.lastHeartbeat, LastVerdict: uc.verdict,
	}
	if fs, ok := m.failsafeLimit(k); ok {
		s.Failsafe = &fs
	}
	if uc.stored.HasDuration && uc.stored.Duration > 0 {
		start := uc.storedAt
		if uc.applied {
			start = uc.appliedSince
		}
		s.Until = start.Add(uc.stored.Duration)
	}
	if uc.testValue != nil && now.Before(uc.testUntil) {
		v := *uc.testValue
		s.TestLimit, s.TestUntil = &v, uc.testUntil
	}
	return s
}

// NextDeadline is the next instant a timer rule can fire (T3, T4, T5, T6b,
// T11, the test limit's end); the caller ticks the machine then.
func (m *Machine) NextDeadline(now time.Time) (time.Time, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var next time.Time
	add := func(t time.Time) {
		if !t.IsZero() && (next.IsZero() || t.Before(next)) {
			next = t
		}
	}
	hb := m.heartbeatOK(now)
	if hb {
		add(m.lastHeartbeat.Add(HeartbeatTimeout))
	}
	for _, uc := range m.uc {
		switch uc.state {
		case Init:
			add(uc.since.Add(ReleaseTimeout))
		case Failsafe:
			switch {
			case hb && !m.returnedAt.IsZero():
				add(m.returnedAt.Add(ReleaseTimeout))
			case !hb && m.cfg.ExitAfterDuration:
				add(uc.since.Add(m.cfg.FailsafeDuration))
			}
		case Limited:
			if uc.stored.HasDuration && uc.stored.Duration > 0 {
				add(uc.appliedSince.Add(uc.stored.Duration))
			}
		case UnlimitedControlled, UnlimitedAutonomous:
			// no timer rule (T4 is the heartbeat's deadline above)
		}
		if uc.testValue != nil {
			add(uc.testUntil)
		}
	}
	return next, !next.IsZero()
}

// --- rules; caller holds mu ---

func (m *Machine) heartbeatOK(now time.Time) bool {
	return !m.lastHeartbeat.IsZero() && now.Sub(m.lastHeartbeat) < HeartbeatTimeout
}

// follows reports whether a limit of the use case was written after the
// first heartbeat since it was last missing (T2, T7).
func (m *Machine) follows(uc *useCase) bool {
	return !m.heartbeatFrom.IsZero() && !uc.limitAt.IsZero() && !uc.limitAt.Before(m.heartbeatFrom)
}

func (m *Machine) controlled(uc *useCase) bool {
	return uc.state.controlled() || m.follows(uc)
}

func (m *Machine) acceptsLimitWrite(uc *useCase, now time.Time) bool {
	return m.controlled(uc) || !m.heartbeatFrom.IsZero() && now.Sub(m.lastHeartbeat) <= LimitWriteWindow
}

func (m *Machine) acceptsConfigWrite(w ConfigWrite, now time.Time) bool {
	hb := m.heartbeatOK(now)
	lpc := hb && m.controlled(m.uc[LPC])
	lpp := hb && m.controlled(m.uc[LPP])
	return (lpc || lpp) && (w.Consumption == nil || lpc) && (w.Production == nil || lpp)
}

func (m *Machine) evaluate(now time.Time) {
	hb := m.heartbeatOK(now)
	if !hb {
		m.heartbeatFrom, m.returnedAt = time.Time{}, time.Time{}
	}
	if hb && m.returnedAt.IsZero() && (m.uc[LPC].state.failsafe() || m.uc[LPP].state.failsafe()) {
		m.returnedAt = now
	}
	for _, uc := range m.uc {
		if m.updateState(uc, hb, now) {
			m.applyLimit(uc, now)
		}
		if uc.testValue != nil && !now.Before(uc.testUntil) {
			uc.testEnded = uc.testUntil
			uc.testValue, uc.testUntil = nil, time.Time{}
		}
		m.record(uc, now)
	}
}

// updateState advances one use case and reports whether it is controlled.
func (m *Machine) updateState(uc *useCase, hb bool, now time.Time) bool {
	// T4: heartbeat missing while controlled. Failsafe begins when the
	// heartbeat went missing, not at a late evaluation.
	if !hb && uc.state.controlled() {
		since := now
		if !m.lastHeartbeat.IsZero() {
			since = m.lastHeartbeat.Add(HeartbeatTimeout)
		}
		uc.mark("T4")
		m.set(uc, Failsafe, since)
		m.deactivate(uc)
		return false
	}

	if uc.state.failsafe() {
		written := m.follows(uc)
		switch {
		case written: // T2
			uc.mark("T2")
		case uc.state == Init && !now.Before(uc.since.Add(ReleaseTimeout)): // T3
			uc.mark("T3")
		// T5: heartbeat back for 120 s without a limit; [LPC-921] permits
		// this before the failsafe duration minimum, as evcc does.
		case uc.state == Failsafe && hb && !m.returnedAt.IsZero() &&
			!now.Before(m.returnedAt.Add(ReleaseTimeout)):
			uc.mark("T5")
		// T6b, only with the switch and never before the failsafe
		// duration minimum (T6c); T6 otherwise.
		case uc.state == Failsafe && !hb && m.cfg.ExitAfterDuration &&
			!now.Before(uc.since.Add(m.cfg.FailsafeDuration)):
			uc.mark("T6b")
		default:
			return false
		}
		uc.applied = false
		if !written {
			m.set(uc, UnlimitedAutonomous, now)
			m.deactivate(uc)
			return false
		}
		m.set(uc, UnlimitedControlled, now)
	}

	// T7 / T8.
	if uc.state == UnlimitedAutonomous {
		if !m.follows(uc) {
			return false
		}
		uc.mark("T7")
		m.set(uc, UnlimitedControlled, now)
	}
	return true
}

// applyLimit applies the stored limit of a controlled use case (T9–T11).
func (m *Machine) applyLimit(uc *useCase, now time.Time) {
	if !uc.applied && uc.stored.Active && (uc.kind == LPC || m.cfg.ProductionNominalMax > 0) {
		uc.applied, uc.appliedSince = true, uc.storedAt // T9
		uc.mark("T9")
	}
	if uc.applied {
		switch {
		case !uc.stored.Active: // T10
			uc.mark("T10")
			uc.applied = false
		// T11; at the deadline itself (evcc: strictly after, on its 10 s
		// loop), so the tick at NextDeadline takes it.
		case uc.stored.HasDuration && uc.stored.Duration > 0 &&
			!now.Before(uc.appliedSince.Add(uc.stored.Duration)):
			uc.mark("T11")
			uc.applied = false
			m.deactivate(uc)
		}
	}
	state := UnlimitedControlled
	if uc.applied {
		state = Limited
	}
	if uc.state != state {
		m.set(uc, state, now)
	}
}

func (m *Machine) set(uc *useCase, s State, now time.Time) {
	uc.state, uc.since = s, now
}

// deactivate marks the stored limit inactive and without duration, to be
// stated so to the box.
func (m *Machine) deactivate(uc *useCase) {
	if uc.stored.Active || uc.stored.Duration > 0 {
		uc.stored.Active, uc.stored.Duration, uc.stored.HasDuration = false, 0, false
		uc.deactivated = true
	}
}

func (m *Machine) failsafeLimit(k Kind) (float64, bool) {
	if k == LPC {
		return m.cfg.FailsafeConsumption, true
	}
	if m.cfg.FailsafeProduction != nil {
		return *m.cfg.FailsafeProduction, true
	}
	return 0, false
}

// base is the limit in force without the test limit.
func (m *Machine) base(uc *useCase) Effective {
	switch {
	case uc.state.failsafe():
		if v, ok := m.failsafeLimit(uc.kind); ok {
			return Effective{Active: true, Value: v}
		}
	case uc.applied:
		return Effective{Active: true, Value: uc.stored.Value}
	}
	return Effective{}
}

func (m *Machine) effective(uc *useCase, now time.Time) Effective {
	e := m.base(uc)
	if uc.testValue != nil && now.Before(uc.testUntil) && (!e.Active || *uc.testValue < e.Value) {
		e = Effective{Active: true, Value: *uc.testValue}
	}
	return e
}

func invalid(v float64) bool {
	return math.IsNaN(v) || math.IsInf(v, 0) || v < 0
}
