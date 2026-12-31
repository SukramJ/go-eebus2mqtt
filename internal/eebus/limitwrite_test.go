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

// deleteFilter deletes elements of the limits the selector names; selector nil:
// of all, elements nil: the entries themselves.
func deleteFilter(selector, elements obj) obj {
	f := obj{"cmdControl": obj{"delete": obj{}}}
	if selector != nil {
		f["loadControlLimitListDataSelectors"] = selector
	}
	if elements != nil {
		f["loadControlLimitDataElements"] = elements
	}
	return f
}

var endTime = obj{"timePeriod": obj{"endTime": obj{}}}

// A write the bridge does not follow is refused, logged as refused, and changes
// neither the limit in force nor the stored data. The box gets one answer:
// error 8 for a form SPINE knows (Protocol Specification V1.3.0 §5.3.4.2
// Table 6) and the bridge does not support, error 7 for one that contradicts
// itself or lacks something required (LPC TS V1.0.0 §3.2.2.2.2.2: limitId is
// the identifier). Bites: approve all in the capture callback; hand the message
// to approveLimits before the refusal is sent.
func TestLimitWrite_Refused(t *testing.T) {
	both := []cs.Kind{cs.LPC, cs.LPP}
	lpc := []cs.Kind{cs.LPC}
	named := func(id int) []obj { return []obj{activeLimit(1000, obj{"limitId": id})} }
	unnamed := func(int) []obj { return []obj{activeLimit(1000, nil)} }
	empty := func(int) []obj { return []obj{} }
	valueOnly := func(id int) []obj { return []obj{{"limitId": id, "value": obj{"number": 1000, "scale": 0}}} }
	whole := func(int) []obj { return nil }
	partial := func(int) []obj { return partialFilter(nil) }
	selects := func(id int) []obj { return partialFilter(obj{"limitId": id}) }
	deletes := func(elements obj, selector func(id int) obj) func(int) []obj {
		return func(id int) []obj { return append([]obj{deleteFilter(selector(id), elements)}, partialFilter(nil)...) }
	}
	this := func(id int) obj { return obj{"limitId": id} }
	other := func(id int) obj { return obj{"limitId": 1 - id} }
	unknown := func(int) obj { return obj{"limitId": 77} }
	all := func(int) obj { return nil }
	for _, tc := range []struct {
		name    string
		want    int
		filter  func(id int) []obj
		entries func(id int) []obj
		rows    []cs.Kind
	}{
		{"selector only, release", 8, selects, func(int) []obj { return []obj{{"isLimitActive": false}} }, lpc},
		{"selector only, stricter", 8, selects, unnamed, lpc},
		{"no identifier", 8, partial, unnamed, both},
		{"end deleted only", 8, func(id int) []obj { return []obj{deleteFilter(this(id), endTime)} }, empty, lpc},
		{"end of all deleted only", 8, func(int) []obj { return []obj{deleteFilter(nil, endTime)} }, empty, both},
		{"end of the other limit deleted", 8, deletes(endTime, other), named, lpc},
		{"end of all deleted, one written", 8, deletes(endTime, all), named, lpc},
		{"start deleted", 8, deletes(obj{"timePeriod": obj{"startTime": obj{}}}, this), named, lpc},

		{"no identifier, whole list", 7, whole, unnamed, both},
		{"one entry without", 7, partial, func(id int) []obj { return append(named(id), activeLimit(900, nil)) }, lpc},
		{"two entries without", 7, partial, func(int) []obj { return []obj{activeLimit(1000, nil), activeLimit(900, nil)} }, both},
		{"another limit selected", 7, func(id int) []obj { return partialFilter(other(id)) }, named, both},
		{"empty selector", 7, func(int) []obj { return partialFilter(obj{}) }, named, lpc},
		{"unknown limit selected", 7, func(id int) []obj { return partialFilter(unknown(id)) }, unnamed, both},
		{"the same limit twice", 7, partial, func(id int) []obj { return append(named(id), named(id)...) }, lpc},
		{"unknown limit, whole list", 7, whole, func(int) []obj { return named(77) }, both},
		{"whole list, not said whether active", 7, whole, valueOnly, lpc},
		{"nothing written", 7, partial, empty, both},
		{"identifier deleted", 7, deletes(obj{"limitId": obj{}}, this), named, lpc},
		{"activation deleted", 7, deletes(obj{"isLimitActive": obj{}}, this), valueOnly, lpc},
		{"limit deleted", 7, func(id int) []obj { return []obj{deleteFilter(this(id), nil)} }, empty, lpc},
		{"end of an unknown limit deleted", 7, deletes(endTime, unknown), named, lpc},
		{"end deleted, empty selector", 7, deletes(endTime, func(int) obj { return obj{} }), named, lpc},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, p, id := commissioned(t)
			before, err := r.ctl.ReadLimit(cs.LPC)
			if err != nil {
				t.Fatal(err)
			}
			reason := cs.ReasonAmbiguousLimit
			if tc.want == 8 {
				reason = cs.ReasonUnsupportedLimit
			}
			n := r.verdictCount()
			counter := p.writeEntries(r, tc.filter(id), tc.entries(id)...)
			if got := p.answer(counter).errorNumber(); got != tc.want {
				t.Errorf("error %d, want %d", got, tc.want)
			}
			eventually(t, 3*time.Second, "the refusal is logged", func() bool { return r.verdictCount() >= n+len(tc.rows) })
			time.Sleep(100 * time.Millisecond) // no further row or answer
			if got := p.answers(counter); len(got) != 1 {
				t.Errorf("answers %v, want one", got)
			}
			r.mu.Lock()
			rows := slices.Clone(r.verdicts[n:])
			r.mu.Unlock()
			kinds := make([]cs.Kind, 0, len(rows))
			for _, v := range rows {
				kinds = append(kinds, v.Kind)
				if v.Verdict.Accept || v.Verdict.Reason != reason || v.SKI != p.ski {
					t.Errorf("row %+v, want a refusal of %s: %s", v, p.ski, reason)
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

// Deleting the end of every limit is followed when the write has an entry for
// each: both use cases are told.
func TestLimitWrite_DeletesEveryEnd(t *testing.T) {
	r, p, id := commissioned(t)
	entries := func(more obj) []obj {
		out := []obj{activeLimit(1000, obj{"limitId": id}), activeLimit(-900, obj{"limitId": 1 - id})}
		for _, e := range out {
			for k, v := range more {
				e[k] = v
			}
		}
		return out
	}
	p.result("with an end", p.writeEntries(r, partialFilter(nil), entries(obj{"timePeriod": obj{"endTime": "PT1H"}})...), 0)
	eventually(t, 3*time.Second, "both ends stored", func() bool {
		return r.ctl.Status(cs.LPC).Stored.HasDuration && r.ctl.Status(cs.LPP).Stored.HasDuration
	})
	p.result("ends deleted", p.writeEntries(r, append([]obj{deleteFilter(nil, endTime)}, partialFilter(nil)...), entries(nil)...), 0)
	eventually(t, 3*time.Second, "no end left", func() bool {
		return r.ctl.Status(cs.LPC).Stored == cs.Limit{Value: 1000, Active: true} &&
			r.ctl.Status(cs.LPP).Stored == cs.Limit{Value: 900, Active: true}
	})
}

// An entry next to a delete filter alone is merged like a partial one, and logged
// so. Bite: look for the partial filter only.
func TestLimitWrite_DeleteFilterWithEntry_IsPartial(t *testing.T) {
	r, p, id := commissioned(t)
	n := r.verdictCount()
	p.result("write", p.writeEntries(r, []obj{deleteFilter(obj{"limitId": id}, endTime)},
		obj{"limitId": id, "value": obj{"number": 1000, "scale": 0}}), 0)
	if v := r.verdictAfter(n); v.Limit != (cs.Limit{Value: 1000, Active: true}) {
		t.Errorf("logged %+v, want 1000 W active", v.Limit)
	}
	r.inForce("the new limit applies", 1000)
}

// A selector that names the limit of the one entry is tolerated: SPINE does not
// allow it beside an identifier (Protocol Specification V1.3.0 §5.3.4.6 rule 2),
// but it can't be misunderstood.
func TestLimitWrite_SelectorAndIdentifier_Applies(t *testing.T) {
	r, p, id := commissioned(t)
	p.result("write", p.writeEntries(r, partialFilter(obj{"limitId": id}), activeLimit(1000, obj{"limitId": id})), 0)
	r.inForce("the new limit applies", 1000)
}

// The library replaces the value a selector names, so a number without a scale
// has none then, and the row says what is in force. Bite: merge the scale.
func TestLimitWrite_SelectorAndNumberWithoutScale(t *testing.T) {
	r, p, id := commissioned(t)
	p.result("4200.5 W", p.writeEntries(r, partialFilter(nil),
		obj{"limitId": id, "isLimitActive": true, "value": obj{"number": 42005, "scale": -1}}), 0)
	r.inForce("the limit with a scale applies", 4200.5)
	eventually(t, 3*time.Second, "it is logged", func() bool { return r.verdictCount() == 2 })
	p.result("write", p.writeEntries(r, partialFilter(obj{"limitId": id}), obj{"limitId": id, "value": obj{"number": 3000}}), 0)
	if v := r.verdictAfter(2); v.Limit.Value != 3000 {
		t.Errorf("logged %v W, want 3000", v.Limit.Value)
	}
	r.inForce("the number alone applies", 3000)
}

// A box counts its messages anew after a reconnect; its write is not taken for
// the one with the same number before. Bite: key the captured writes by SKI.
func TestWrite_SameNumberAfterReconnect(t *testing.T) {
	r, p := rawRig(t, rawOptions{})
	p.commission(r, 5000)
	p.disconnect(r)
	n := r.verdictCount()
	p = newRawPeer(t, r, rawOptions{})
	p.commission(r, 4500)
	if v := r.verdictAfter(n); !v.Verdict.Accept || v.Limit.Value != 4500 {
		t.Errorf("logged %+v, %+v, want 4500 W accepted", v.Verdict, v.Limit)
	}
}
