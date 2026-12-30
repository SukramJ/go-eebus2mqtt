// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package eebus_test

import (
	"slices"
	"testing"
	"time"

	"github.com/SukramJ/go-eebus2mqtt/internal/cs"
)

// commissioned is a raw peer with a limit of 5000 W in force.
func commissioned(t *testing.T) (r *rig, p *rawPeer, limit int) {
	t.Helper()
	r = newRig(t, rigOptions{noLink: true})
	p = newRawPeer(t, r, rawOptions{})
	limit = p.commission(r, 5000)
	// rows are delivered on a goroutine of their own; the tests count from here
	eventually(t, 3*time.Second, "the limit is logged", func() bool { return r.verdictCount() == 1 })
	return r, p, limit
}

func activeLimit(watts int, more obj) obj {
	e := obj{"isLimitActive": true, "value": obj{"number": watts, "scale": 0}}
	for k, v := range more {
		e[k] = v
	}
	return e
}

// inForce waits until the consumption limit in force is watts.
func (r *rig) inForce(what string, watts float64) {
	r.t.Helper()
	eventually(r.t, 3*time.Second, what, func() bool {
		st := r.ctl.Status(cs.LPC)
		return st.State == cs.Limited && st.Effective == cs.Effective{Active: true, Value: watts}
	})
}

// A write without msgCounter can't be answered; the bridge goes on with the
// limit it has. Bite: approve in the capture callback without the check.
func TestLimitWrite_WithoutCounter_KeepsLimit(t *testing.T) {
	r, p, id := commissioned(t)
	verdicts := r.verdictCount()
	p.writeLimit(r, obj{"msgCounter": nil}, activeLimit(1000, obj{"limitId": id}), nil)
	time.Sleep(300 * time.Millisecond) // the library's callbacks run on goroutines
	p.alive()
	r.inForce("the old limit stays", 5000)
	if n := r.verdictCount(); n != verdicts {
		t.Errorf("%d answers recorded for a write that got none", n-verdicts)
	}
	p.result("next write", p.writeLimit(r, nil, activeLimit(2000, obj{"limitId": id}), nil), 0)
	r.inForce("the next write applies", 2000)
}

// A write that doesn't say which limit each entry changes, or whether a limit
// it replaces is active, is refused with error 7 (LPC TS V1.0.0 §3.4.1.4 [LPC-003/1]), logged as refused, and changes
// neither the limit in force nor the stored data. LPC TS §3.2.2.2.2.2 makes
// limitId the identifier. Bite: let the capture callback approve all.
func TestLimitWrite_Ambiguous_Refused(t *testing.T) {
	both := []cs.Kind{cs.LPC, cs.LPP}
	lpc := []cs.Kind{cs.LPC}
	for _, tc := range []struct {
		name    string
		filter  func(id int) []obj
		entries func(id int) []obj
		rows    []cs.Kind
	}{
		{
			"selector only, release", func(id int) []obj { return partialFilter(obj{"limitId": id}) },
			func(int) []obj { return []obj{{"isLimitActive": false}} }, lpc,
		},
		{
			"selector only, stricter", func(id int) []obj { return partialFilter(obj{"limitId": id}) },
			func(int) []obj { return []obj{activeLimit(1000, nil)} }, lpc,
		},
		{
			"no identifier", func(int) []obj { return partialFilter(nil) },
			func(int) []obj { return []obj{activeLimit(900, nil)} }, both,
		},
		{
			"no identifier, whole list", func(int) []obj { return nil },
			func(int) []obj { return []obj{activeLimit(900, nil)} }, both,
		},
		{
			"one entry without", func(int) []obj { return partialFilter(nil) },
			func(id int) []obj { return []obj{activeLimit(1000, obj{"limitId": id}), activeLimit(900, nil)} }, lpc,
		},
		{
			"another limit selected", func(id int) []obj { return partialFilter(obj{"limitId": 1 - id}) },
			func(id int) []obj { return []obj{activeLimit(1000, obj{"limitId": id})} }, both,
		},
		{
			"empty selector", func(int) []obj { return partialFilter(obj{}) },
			func(id int) []obj { return []obj{activeLimit(1000, obj{"limitId": id})} }, lpc,
		},
		{
			"the same limit twice", func(int) []obj { return partialFilter(nil) },
			func(id int) []obj {
				return []obj{activeLimit(4000, obj{"limitId": id}), activeLimit(1000, obj{"limitId": id})}
			}, lpc,
		},
		{
			"unknown limit, whole list", func(int) []obj { return nil },
			func(int) []obj { return []obj{activeLimit(1000, obj{"limitId": 77})} }, both,
		},
		{
			"whole list, not said whether active", func(int) []obj { return nil },
			func(id int) []obj { return []obj{{"limitId": id, "value": obj{"number": 1000, "scale": 0}}} }, lpc,
		},
		{"identifier deleted", func(id int) []obj {
			return append([]obj{{
				"cmdControl":                        obj{"delete": obj{}},
				"loadControlLimitListDataSelectors": obj{"limitId": id}, "loadControlLimitDataElements": obj{"limitId": obj{}},
			}}, partialFilter(nil)...)
		}, func(id int) []obj { return []obj{activeLimit(1000, obj{"limitId": id})} }, lpc},
		{"activation deleted", func(id int) []obj {
			return append([]obj{{
				"cmdControl":                        obj{"delete": obj{}},
				"loadControlLimitListDataSelectors": obj{"limitId": id}, "loadControlLimitDataElements": obj{"isLimitActive": obj{}},
			}}, partialFilter(nil)...)
		}, func(id int) []obj { return []obj{{"limitId": id, "value": obj{"number": 1000, "scale": 0}}} }, lpc},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, p, id := commissioned(t)
			before, err := r.ctl.ReadLimit(cs.LPC)
			if err != nil {
				t.Fatal(err)
			}
			n := r.verdictCount()
			p.result("write", p.writeEntries(r, tc.filter(id), tc.entries(id)...), 7)
			eventually(t, 3*time.Second, "the refusal is logged", func() bool { return r.verdictCount() >= n+len(tc.rows) })
			time.Sleep(100 * time.Millisecond) // no further row
			r.mu.Lock()
			rows := slices.Clone(r.verdicts[n:])
			r.mu.Unlock()
			kinds := make([]cs.Kind, 0, len(rows))
			for _, v := range rows {
				kinds = append(kinds, v.Kind)
				if v.Verdict.Accept || v.Verdict.Reason != cs.ReasonAmbiguousLimit || v.SKI != p.ski {
					t.Errorf("row %+v, want a refusal of %s: %s", v, p.ski, cs.ReasonAmbiguousLimit)
				}
			}
			slices.Sort(kinds)
			if !slices.Equal(kinds, tc.rows) {
				t.Errorf("rows of %v, want %v", kinds, tc.rows)
			}
			r.inForce("the old limit stays", 5000)
			if after, err := r.ctl.ReadLimit(cs.LPC); err != nil || after != before {
				t.Errorf("stored %+v (%v), want %+v", after, err, before)
			}
			p.result("next write", p.writeLimit(r, nil, activeLimit(2000, obj{"limitId": id}), nil), 0)
			r.inForce("the next write applies", 2000)
		})
	}
}

// A selector that names the limit of the one entry is no contradiction.
func TestLimitWrite_SelectorAndIdentifier_Applies(t *testing.T) {
	r, p, id := commissioned(t)
	p.result("write", p.writeEntries(r, partialFilter(obj{"limitId": id}), activeLimit(1000, obj{"limitId": id})), 0)
	r.inForce("the new limit applies", 1000)
}
