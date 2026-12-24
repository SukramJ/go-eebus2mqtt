// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package cs

import "time"

// Cause says why the pair (state, limit in force) of a use case changed.
type Cause string

// Causes of a [Change] (notes/s10-guard-spec.md §3).
const (
	CauseInit     Cause = "init"     // the machine started
	CauseFailsafe Cause = "failsafe" // failsafe entered, or its value changed in init/failsafe
	CauseLimit    Cause = "limit"    // a limit of the box came into force or changed
	CauseExpired  Cause = "expired"  // its duration ran out
	CauseRelease  Cause = "release"  // no limit of the box is in force any more
	CauseTest     Cause = "test"     // only the test limit changed the limit in force
)

// Rules a [Change] can name besides the rows of plan §4.
const (
	RuleValue         = "value"          // the value changed while limited
	RuleFailsafeValue = "failsafe-value" // the failsafe value changed in init/failsafe
	RuleTest          = "test"
)

// Change is one change of the pair (state, limit in force) of a use case.
type Change struct {
	Kind          Kind
	At            time.Time
	From, To      State // From is empty for CauseInit
	Before, After Effective
	Stored        Limit     // the box's limit as stored after the change
	StoredAt      time.Time // zero before any limit
	Cause         Cause
	Rule          string // a row of plan §4, or one of the Rule constants
}

// journalSize bounds the journal of a machine nobody drains.
const journalSize = 256

// journal holds the changes not yet taken, oldest first.
type journal struct {
	changes []Change
	dropped int
}

func (j *journal) add(c Change) {
	if len(j.changes) >= journalSize {
		n := copy(j.changes, j.changes[1:])
		j.changes = j.changes[:n]
		j.dropped++
	}
	j.changes = append(j.changes, c)
}

// TakeChanges returns the changes since the last call, in order, and how
// many older ones were dropped because nobody took them; it clears both.
func (m *Machine) TakeChanges() (changes []Change, dropped int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	changes, dropped = m.journal.changes, m.journal.dropped
	m.journal = journal{}
	return changes, dropped
}

// recorded is the last picture of a use case the journal has seen.
type recorded struct {
	state State
	eff   Effective
	base  Effective // eff without the test limit
}

// mark names the rule that moves the use case in this evaluation. The first
// one counts: T2 and T7 pass through unlimited_controlled and may apply the
// limit (T9) in the same step.
func (uc *useCase) mark(rule string) {
	if uc.rule == "" {
		uc.rule = rule
	}
}

// record adds a Change if the pair (state, limit in force) differs from the
// last one recorded. Caller holds mu.
func (m *Machine) record(uc *useCase, now time.Time) {
	last := uc.last
	next := recorded{state: uc.state, eff: m.effective(uc, now), base: m.base(uc)}
	rule, testEnded := uc.rule, uc.testEnded
	uc.last, uc.rule, uc.testEnded = next, "", time.Time{}
	if next.state == last.state && next.eff == last.eff {
		return
	}
	c := Change{
		Kind: uc.kind, At: uc.since, From: last.state, To: next.state,
		Before: last.eff, After: next.eff,
		Stored: uc.stored, StoredAt: uc.storedAt, Rule: rule,
	}
	switch {
	case next.state != last.state:
		switch {
		case last.state == "":
			c.Cause = CauseInit
		case next.state == Failsafe:
			c.Cause = CauseFailsafe
		case next.state == Limited:
			c.Cause = CauseLimit
		case rule == "T11":
			c.Cause = CauseExpired
		default:
			c.Cause = CauseRelease
		}
	case next.base != last.base && next.state.failsafe():
		c.Cause, c.Rule, c.At = CauseFailsafe, RuleFailsafeValue, now
	case next.base != last.base:
		c.Cause, c.Rule, c.At = CauseLimit, RuleValue, now
	default:
		c.Cause, c.Rule, c.At = CauseTest, RuleTest, now
		if !testEnded.IsZero() {
			c.At = testEnded
		}
	}
	m.journal.add(c)
}
