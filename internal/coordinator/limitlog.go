// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package coordinator

import (
	"github.com/SukramJ/go-eebus2mqtt/internal/cs"
	"github.com/SukramJ/go-eebus2mqtt/internal/eebus"
	"github.com/SukramJ/go-eebus2mqtt/internal/limitlog"
)

// LimitLog is the limitation log; *limitlog.Log implements it. Append must
// not block: it runs on the controller's dispatcher goroutine.
type LimitLog interface {
	Append(limitlog.Record)
	Health() limitlog.Health
	OnHealth(func())
}

// TraceSwitch switches the SHIP/SPINE trace; *trace.Recorder implements it.
type TraceSwitch interface {
	Enabled() bool
	Set(on bool, source string) error
	OnChange(func())
}

var changeKinds = map[cs.Cause]string{
	cs.CauseInit:     limitlog.KindInit,
	cs.CauseFailsafe: limitlog.KindFailsafe,
	cs.CauseLimit:    limitlog.KindLimit,
	cs.CauseExpired:  limitlog.KindExpired,
	cs.CauseRelease:  limitlog.KindRelease,
	cs.CauseTest:     limitlog.KindTest,
}

// onLimitChange writes one row per change of the state or the limit in force.
func (c *Coordinator) onLimitChange(ch eebus.LimitChange) {
	if c.deps.LimitLog != nil {
		c.deps.LimitLog.Append(changeRecord(ch))
	}
}

// changeRecord is the row of one change.
func changeRecord(ch eebus.LimitChange) limitlog.Record {
	r := limitlog.Record{
		Time: ch.At, UseCase: ch.Kind.String(), Kind: changeKinds[ch.Cause],
		StateBefore: string(ch.From), StateAfter: string(ch.To),
		Effective: effectiveValue(ch.After),
		BoxSKI:    ch.SKI, Reason: ch.Rule,
	}
	if !ch.StoredAt.IsZero() {
		limitColumns(&r, ch.Stored)
	}
	return r
}

// verdictRecord is the row of one verdict. An ACK rests on the limit being
// published to MQTT, and says so, or that the broker could not be reached
// (online false). The return to the configured failsafe values
// comes the same way.
func verdictRecord(v eebus.VerdictRecord, online bool) limitlog.Record {
	r := limitlog.Record{
		Time: v.At, UseCase: v.Kind.String(),
		StateBefore: string(v.State), StateAfter: string(v.State),
		Effective: effectiveValue(v.Effective),
		BoxSKI:    v.SKI, Reason: v.Verdict.Reason,
	}
	switch {
	case v.Reset:
		r.Kind, r.Reason = limitlog.KindConfigReset, limitlog.ReasonUser
	case v.Config && v.Verdict.Accept:
		r.Kind = limitlog.KindConfigAck
	case v.Config:
		r.Kind = limitlog.KindConfigNack
	case v.Verdict.Accept:
		r.Kind, r.Basis = limitlog.KindAck, limitlog.BasisMQTT
		if !online {
			r.Basis = limitlog.BasisNoBroker
		}
	default:
		r.Kind = limitlog.KindNack
	}
	if !v.Config {
		limitColumns(&r, v.Limit)
		return r
	}
	r.Value, r.Duration = v.Write.Consumption, v.Write.Duration
	if v.Kind == cs.LPP {
		r.Value = v.Write.Production
	}
	return r
}

func limitColumns(r *limitlog.Record, l cs.Limit) {
	r.Value, r.Active = &l.Value, &l.Active
	if l.HasDuration {
		r.Duration = &l.Duration
	}
}

func effectiveValue(e cs.Effective) *float64 {
	if !e.Active {
		return nil
	}
	return &e.Value
}
