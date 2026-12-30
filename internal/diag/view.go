// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

// Package diag states the bridge's condition for the commissioning page and
// builds the diagnostic report.
package diag

import (
	"math"
	"strconv"
	"time"

	"github.com/SukramJ/go-eebus2mqtt/internal/cs"
	"github.com/SukramJ/go-eebus2mqtt/internal/eebus"
	"github.com/SukramJ/go-eebus2mqtt/internal/failsafe"
	"github.com/SukramJ/go-eebus2mqtt/internal/limitlog"
	"github.com/SukramJ/go-eebus2mqtt/internal/trace"
)

// verdictsShown is how many answers to the box a view lists.
const verdictsShown = 10

// Source is the controller's read side; *eebus.Controller satisfies it.
type Source interface {
	Status(cs.Kind) cs.Status
	Box() eebus.BoxState
}

// LimitLog is what a view reads of the limitation log.
type LimitLog interface {
	Health() limitlog.Health
	RecentVerdicts(n int) []limitlog.Record
}

// TraceState is what a view reads of the trace.
type TraceState interface {
	State() trace.State
}

// Inputs are what a view is built from. LimitLog, Trace and Written may be
// nil.
type Inputs struct {
	Source   Source
	LimitLog LimitLog
	Trace    TraceState
	// Written is what the box wrote of the failsafe values, and why it is not
	// saved, if it is not.
	Written func() (failsafe.Written, error)
}

// Num is a number in JSON; a value JSON has no number for (a box may state
// one that overflows) is its text.
type Num float64

// MarshalJSON implements json.Marshaler.
func (n Num) MarshalJSON() ([]byte, error) {
	f := float64(n)
	s := strconv.FormatFloat(f, 'f', -1, 64)
	if math.IsNaN(f) || math.IsInf(f, 0) {
		s = strconv.Quote(s)
	}
	return []byte(s), nil
}

func num(f *float64) *Num {
	if f == nil {
		return nil
	}
	return new(Num(*f))
}

// View is the bridge's condition; every time is UTC.
type View struct {
	Now       time.Time `json:"now"`
	Box       Box       `json:"box"`
	Heartbeat Heartbeat `json:"heartbeat"`
	UseCases  []UseCase `json:"use_cases"`
	Failsafe  Failsafe  `json:"failsafe"`
	Verdicts  []Verdict `json:"verdicts"` // newest first
	LimitLog  *LogState `json:"limitlog"`
	Trace     *Trace    `json:"trace"`
}

// Box is the connected or last known control box, as it announced itself.
type Box struct {
	Connected bool     `json:"connected"`
	SKI       string   `json:"ski"`
	Brand     string   `json:"brand"`
	Model     string   `json:"model"`
	Serial    string   `json:"serial"`
	ShipID    string   `json:"ship_id"`
	UseCases  []string `json:"use_cases"`
}

// Heartbeat is the box's heartbeat.
type Heartbeat struct {
	Last time.Time `json:"last,omitzero"`
	OK   bool      `json:"ok"`
}

// UseCase is the state of LPC or LPP.
type UseCase struct {
	Kind       string    `json:"kind"`
	State      string    `json:"state"`
	Since      time.Time `json:"since,omitzero"`
	EffectiveW *Num      `json:"effective_w"` // null: no limit in force
	Stored     *Stored   `json:"stored"`      // null: none received yet
	FailsafeW  *Num      `json:"failsafe_w"`
	TestLimitW *Num      `json:"test_limit_w"`
}

// Stored is the box's limit as stored.
type Stored struct {
	ValueW Num       `json:"value_w"`
	Active bool      `json:"active"`
	Until  time.Time `json:"until,omitzero"`
}

// Failsafe is the failsafe duration in force, whether the box wrote any of the
// failsafe values, and whether that is saved.
type Failsafe struct {
	DurationS float64 `json:"duration_s"`
	// WrittenByBox names the values the box wrote: lpc, lpp, duration.
	WrittenByBox []string `json:"written_by_box"`
	// Updated is when that last changed.
	Updated time.Time `json:"updated,omitzero"`
	// NotSaved says why the values in force are not on the disk.
	NotSaved string `json:"not_saved,omitempty"`
}

// Verdict is one answer to a write of the box.
type Verdict struct {
	Time      time.Time `json:"time"`
	UseCase   string    `json:"use_case"`
	Kind      string    `json:"kind"`
	ValueW    *Num      `json:"value_w"`
	Active    *bool     `json:"active"`
	DurationS *float64  `json:"duration_s"`
	State     string    `json:"state"`
	BoxSKI    string    `json:"box_ski"`
	Reason    string    `json:"reason,omitempty"`
}

// LogState is the health of the limitation log.
type LogState struct {
	OK    bool      `json:"ok"`
	Error string    `json:"error,omitempty"`
	Lost  int       `json:"lost"`
	Since time.Time `json:"since,omitzero"`
}

// Trace is the state of the trace.
type Trace struct {
	On      bool      `json:"on"`
	Until   time.Time `json:"until,omitzero"` // when it switches itself off
	Source  string    `json:"source,omitempty"`
	Bytes   int64     `json:"bytes"`
	Failing string    `json:"failing,omitempty"`
	Dropped int       `json:"dropped"`
}

// NewView reads the condition at now.
func NewView(now time.Time, in Inputs) View {
	lpc, lpp, box := in.Source.Status(cs.LPC), in.Source.Status(cs.LPP), in.Source.Box()
	v := View{
		Now: now.UTC(),
		Box: Box{
			Connected: box.Connected, SKI: box.SKI, Brand: box.Brand, Model: box.Model,
			Serial: box.Serial, ShipID: box.ShipID, UseCases: append([]string{}, box.UseCases...),
		},
		Heartbeat: Heartbeat{
			Last: lpc.Heartbeat.UTC(),
			OK:   !lpc.Heartbeat.IsZero() && now.Sub(lpc.Heartbeat) < cs.HeartbeatTimeout,
		},
		UseCases: []UseCase{newUseCase(&lpc), newUseCase(&lpp)},
		Failsafe: Failsafe{DurationS: lpc.Duration.Seconds(), WrittenByBox: []string{}},
		Verdicts: []Verdict{},
	}
	if in.Written != nil {
		w, err := in.Written()
		v.Failsafe.WrittenByBox, v.Failsafe.Updated = writtenValues(&w), w.Updated
		if err != nil {
			v.Failsafe.NotSaved = err.Error()
		}
	}
	if in.LimitLog != nil {
		h := in.LimitLog.Health()
		v.LimitLog = &LogState{OK: h.OK, Error: h.Error, Lost: h.Lost, Since: h.Since.UTC()}
		rows := in.LimitLog.RecentVerdicts(verdictsShown)
		for i := range rows {
			v.Verdicts = append(v.Verdicts, newVerdict(&rows[i]))
		}
	}
	if in.Trace != nil {
		s := in.Trace.State()
		v.Trace = &Trace{On: s.On, Until: s.Until.UTC(), Source: s.Source, Bytes: s.Bytes, Failing: s.Failing, Dropped: s.Dropped}
	}
	return v
}

func writtenValues(w *failsafe.Written) []string {
	names := []string{}
	if w.ConsumptionLimit != nil {
		names = append(names, "lpc")
	}
	if w.ProductionLimit != nil {
		names = append(names, "lpp")
	}
	if w.DurationMinimum != nil {
		names = append(names, "duration")
	}
	return names
}

func newUseCase(st *cs.Status) UseCase {
	uc := UseCase{
		Kind: st.Kind.String(), State: string(st.State), Since: st.Since.UTC(),
		FailsafeW: num(st.Failsafe), TestLimitW: num(st.TestLimit),
	}
	if st.Effective.Active {
		uc.EffectiveW = num(&st.Effective.Value)
	}
	if !st.StoredAt.IsZero() {
		uc.Stored = &Stored{ValueW: Num(st.Stored.Value), Active: st.Stored.Active, Until: st.Until.UTC()}
	}
	return uc
}

func newVerdict(r *limitlog.Record) Verdict {
	v := Verdict{
		Time: r.Time.UTC(), UseCase: r.UseCase, Kind: r.Kind, ValueW: num(r.Value), Active: r.Active,
		State: r.StateAfter, BoxSKI: r.BoxSKI, Reason: r.Reason,
	}
	if r.Duration != nil {
		v.DurationS = new(r.Duration.Seconds())
	}
	return v
}
