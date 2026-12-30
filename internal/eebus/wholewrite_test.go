// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package eebus_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"testing"
	"time"

	spineapi "github.com/enbility/spine-go/api"
	"github.com/enbility/spine-go/model"

	"github.com/SukramJ/go-eebus2mqtt/internal/cs"
)

const fnConfig = "deviceConfigurationKeyValueListData"

// list is what the box reads of a server list, by identifier, once the bridge
// is done with the last write: the box has its answer before the bridge has
// completed the list (docs/state-machine.md, "Answers to the box").
func (p *rawPeer) list(r *rig, typ model.FeatureTypeType, fn, element, id string) map[int]obj {
	p.t.Helper()
	r.ctl.Settle()
	cmd := p.reply(p.send("read", p.guard(), p.server(r, typ), nil, obj{fn: obj{}}), fn).cmd
	return byID(p.t, cmd, fn, element, id)
}

func byID(t *testing.T, cmd obj, fn, element, id string) map[int]obj {
	t.Helper()
	data, _ := cmd[fn].(obj)
	entries, _ := data[element].([]any)
	out := map[int]obj{}
	for _, e := range entries {
		m, _ := e.(obj)
		n, ok := m[id].(float64)
		if !ok {
			t.Fatalf("entry without %s: %v", id, m)
		}
		out[int(n)] = m
	}
	return out
}

func (p *rawPeer) limits(r *rig) map[int]obj {
	p.t.Helper()
	return p.list(r, model.FeatureTypeTypeLoadControl, fnLimit, "loadControlLimitData", "limitId")
}

func (p *rawPeer) configs(r *rig) map[int]obj {
	p.t.Helper()
	return p.list(r, model.FeatureTypeTypeDeviceConfiguration, fnConfig, "deviceConfigurationKeyValueData", "keyId")
}

// limitEntry requires an entry the box can read and change.
func limitEntry(t *testing.T, e obj, watts int, active bool) {
	t.Helper()
	v, _ := e["value"].(obj)
	if e["isLimitChangeable"] != true || e["isLimitActive"] != active || fmt.Sprint(v["number"]) != fmt.Sprint(watts) {
		t.Errorf("the box reads %v, want %d W, active %v, changeable", e, watts, active)
	}
}

// A whole write that leaves out the other limit or isLimitChangeable, which is
// the server's own element (LPC TS V1.0.0 §3.1.3.5, §3.2.1.3.1.1), is accepted,
// and the bridge completes the list: the box reads both limits, partial writes
// work, and the omitted limit stays in force. Bite: drop complete.
func TestWholeWrite_Limits_Completed(t *testing.T) {
	for _, tc := range []struct {
		name string
		more obj
		both bool
	}{
		{"one limit", nil, false},
		{"one limit, not changeable", obj{"isLimitChangeable": false}, false},
		{"both limits", nil, true},
		{"both limits, not changeable", obj{"isLimitChangeable": false}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, p, id := commissioned(t)
			lpp := 1 - id
			p.result("LPP limit", p.writeEntries(r, partialFilter(nil), activeLimit(-3000, obj{"limitId": lpp})), 0)
			entry := func(watts, id int) obj {
				e := activeLimit(watts, obj{"limitId": id})
				for k, v := range tc.more {
					e[k] = v
				}
				return e
			}
			entries := []obj{entry(1000, id)}
			if tc.both {
				entries = append(entries, entry(-3000, lpp))
			}
			p.result("whole write", p.writeEntries(r, nil, entries...), 0)
			got := p.limits(r)
			limitEntry(t, got[id], 1000, true)
			limitEntry(t, got[lpp], -3000, true)
			for k, want := range map[cs.Kind]cs.Limit{cs.LPC: {Value: 1000, Active: true}, cs.LPP: {Value: 3000, Active: true}} {
				if st := r.ctl.Status(k); st.State != cs.Limited || st.Stored != want {
					t.Errorf("%v: %v %+v, want limited %+v", k, st.State, st.Stored, want)
				}
			}
			p.result("partial LPC", p.writeEntries(r, partialFilter(nil), activeLimit(900, obj{"limitId": id})), 0)
			p.result("partial LPP", p.writeEntries(r, partialFilter(nil), obj{"limitId": lpp, "isLimitActive": false}), 0)
			r.inForce("the partial write applies", 900)
			r.waitState(cs.LPP, cs.UnlimitedControlled)
		})
	}
}

// The omitted limit keeps its end, in the machine and in the data. Bite: insert
// the entry without its time period, or count it as received.
func TestWholeWrite_OmittedLimitKeepsItsEnd(t *testing.T) {
	r, p, id := commissioned(t)
	lpp := 1 - id
	p.result("LPP limit", p.writeEntries(r, partialFilter(nil),
		activeLimit(-3000, obj{"limitId": lpp, "timePeriod": obj{"endTime": "PT1H"}})), 0)
	r.waitState(cs.LPP, cs.Limited)
	before := r.ctl.Status(cs.LPP)
	r.clock.Advance(100 * time.Second)
	p.result("heartbeat", p.heartbeat(nil), 0)
	p.result("whole write", p.writeEntries(r, nil, activeLimit(1000, obj{"limitId": id})), 0)
	r.inForce("the whole write applies", 1000)
	if st := r.ctl.Status(cs.LPP); !st.Until.Equal(before.Until) || !st.StoredAt.Equal(before.StoredAt) {
		t.Errorf("the machine has the limit from %v until %v, want %v until %v", st.StoredAt, st.Until, before.StoredAt, before.Until)
	}
	// the library counts by the wall clock, which the test does not advance
	l, err := r.ctl.ReadLimit(cs.LPP)
	if want := before.Until.Sub(before.StoredAt); err != nil || !l.Active || !l.HasDuration || (l.Duration-want).Abs() > 3*time.Second {
		t.Errorf("stored %+v (%v), want about %v left", l, err, want)
	}
}

// After the heartbeat was away, a whole write of one limit does not count as a
// limit for the other use case: that one stays in failsafe (T2). Bite: count the
// omitted limit as received.
func TestWholeWrite_OmittedLimitIsNotReceived(t *testing.T) {
	r, p, id := commissioned(t)
	p.result("LPP limit", p.writeEntries(r, partialFilter(nil), activeLimit(-3000, obj{"limitId": 1 - id})), 0)
	r.waitState(cs.LPP, cs.Limited)
	r.clock.Advance(3 * time.Minute)
	r.waitState(cs.LPP, cs.Failsafe)
	p.result("heartbeat", p.heartbeat(nil), 0)
	p.result("whole write", p.writeEntries(r, nil, activeLimit(1000, obj{"limitId": id})), 0)
	r.waitState(cs.LPC, cs.Limited)
	if st := r.ctl.Status(cs.LPP); st.State != cs.Failsafe {
		t.Errorf("LPP is %v, want failsafe", st.State)
	}
	if got := p.limits(r)[1-id]; got["isLimitActive"] != false || got["isLimitChangeable"] != true {
		t.Errorf("the box reads %v, want an inactive, changeable limit", got)
	}
}

// A limit the machine has switched off is not switched on by the completion,
// and the failsafe or a test limit is not stated as the box's.
func TestWholeWrite_OmittedLimitStaysOff(t *testing.T) {
	r, p, id := commissioned(t)
	lpp := 1 - id
	p.result("LPP limit", p.writeEntries(r, partialFilter(nil),
		activeLimit(-3000, obj{"limitId": lpp, "timePeriod": obj{"endTime": "PT1M"}})), 0)
	r.waitState(cs.LPP, cs.Limited) // taken over, before the clock moves
	if !r.ctl.SetTestLimit(cs.LPP, 500, time.Hour) {
		t.Fatal("test limit refused")
	}
	r.clock.Advance(90 * time.Second) // no Step: the deactivation is not stated yet
	p.result("heartbeat", p.heartbeat(nil), 0)
	p.result("whole write", p.writeEntries(r, nil, activeLimit(1000, obj{"limitId": id})), 0)
	limitEntry(t, p.limits(r)[lpp], -3000, false)
	r.waitState(cs.LPP, cs.UnlimitedControlled)
	if st := r.ctl.Status(cs.LPP); st.State != cs.UnlimitedControlled || st.Stored.Active {
		t.Errorf("%v %+v, want the limit over", st.State, st.Stored)
	}
}

// The omitted limit ends while whole writes of the other one come in: it is
// stated as ended and not switched on again. Bite: complete from an entry read
// before the deactivation was stated.
func TestWholeWrite_OmittedLimitEndsMeanwhile(t *testing.T) {
	r, p, id := commissioned(t)
	lpp := 1 - id
	p.result("LPP limit", p.writeEntries(r, partialFilter(nil),
		activeLimit(-3000, obj{"limitId": lpp, "timePeriod": obj{"endTime": "PT1M"}})), 0)
	r.waitState(cs.LPP, cs.Limited)
	stepped := make(chan struct{})
	go func() {
		defer close(stepped)
		for range 100 {
			r.clock.Advance(time.Second)
			r.ctl.Step(r.clock.Now())
			time.Sleep(time.Millisecond)
		}
	}()
	for i := range 20 {
		p.result("whole write", p.writeEntries(r, nil, activeLimit(1000+i, obj{"limitId": id})), 0)
	}
	<-stepped
	r.waitState(cs.LPP, cs.UnlimitedControlled)
	got := p.limits(r)
	limitEntry(t, got[id], 1019, true)
	limitEntry(t, got[lpp], -3000, false)
}

// Whole and partial writes in a row, none waiting for its answer: each is
// answered with 0 and the last one of each limit holds, in the machine and in
// the data. Bite: complete the list outside the lock of the decision.
func TestWholeWrite_InARow(t *testing.T) {
	r, p, id := commissioned(t)
	lpp := 1 - id
	sent := make([]uint64, 0, 40)
	for i := range 20 {
		sent = append(sent,
			p.writeEntries(r, nil, activeLimit(1000+i, obj{"limitId": id})),
			p.writeEntries(r, partialFilter(nil), activeLimit(-2000-i, obj{"limitId": lpp})))
	}
	for _, c := range sent {
		p.result("write", c, 0)
	}
	// the library hands every message to a goroutine of its own, so writes this
	// close may be taken in another order; the data and the machine must agree
	got := p.limits(r)
	for k, i := range map[cs.Kind]int{cs.LPC: id, cs.LPP: lpp} {
		st := r.ctl.Status(k)
		l, err := r.ctl.ReadLimit(k)
		if err != nil || l != st.Stored || st.State != cs.Limited || got[i]["isLimitChangeable"] != true {
			t.Errorf("%v: data %+v (%v), machine %v %+v, box reads %v", k, l, err, st.State, st.Stored, got[i])
		}
	}
}

// A refused whole write changes nothing. One answer covers both limits, so the
// valid one is not logged as accepted, and it does not end a failsafe. Bite:
// decide per use case.
func TestWholeWrite_RefusedForOneLimit(t *testing.T) {
	r, p, id := commissioned(t)
	lpp := 1 - id
	before := p.limits(r)
	for _, failsafe := range []bool{false, true} {
		if failsafe {
			r.clock.Advance(3 * time.Minute)
			r.waitState(cs.LPC, cs.Failsafe)
			r.ctl.Step(r.clock.Now()) // states the deactivation
			before = p.limits(r)
			p.result("heartbeat", p.heartbeat(nil), 0)
		}
		n := r.verdictCount()
		p.result("whole write", p.writeEntries(r, nil, activeLimit(1000, obj{"limitId": id}), activeLimit(3000, obj{"limitId": lpp})), 7)
		eventually(t, 3*time.Second, "two rows", func() bool { return r.verdictCount() == n+2 })
		r.mu.Lock()
		rows := slices.Clone(r.verdicts[n:])
		r.mu.Unlock()
		for _, v := range rows {
			want := cs.ReasonOtherLimit
			if v.Kind == cs.LPP {
				want = cs.ReasonInvalidLimit
			}
			if v.Verdict != (cs.Verdict{Reason: want}) {
				t.Errorf("%v logged as %+v, want refused: %s", v.Kind, v.Verdict, want)
			}
		}
		if got := p.limits(r); fmt.Sprint(got) != fmt.Sprint(before) {
			t.Errorf("the box reads %v, want %v", got, before)
		}
		want := cs.Limited
		if failsafe {
			want = cs.Failsafe
		}
		if st := r.ctl.Status(cs.LPC); st.State != want {
			t.Errorf("state %v, want %v", st.State, want)
		}
	}
}

// A write the library does not store is refused and logged so, and the bridge
// does not follow it; one it stores late is followed and complete. Bite: record
// the row without waiting for the event.
func TestWrite_RowSaysWhatWasStored(t *testing.T) {
	for _, tc := range []struct {
		name  string
		delay time.Duration // 0: the last approval never comes
		want  cs.Verdict
		code  int
	}{
		{"never", 0, cs.Verdict{Reason: cs.ReasonNotStored}, 7},
		{"late", 300 * time.Millisecond, cs.Verdict{Accept: true}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, p, id := commissioned(t)
			f := r.svc.Entity().FeatureOfTypeAndRole(model.FeatureTypeTypeLoadControl, model.RoleTypeServer)
			if err := f.AddWriteApprovalCallback(func(msg *spineapi.Message) {
				if tc.delay > 0 {
					time.Sleep(tc.delay)
					f.ApproveOrDenyWrite(msg, model.ErrorType{})
				}
			}); err != nil {
				t.Fatal(err)
			}
			n := r.verdictCount()
			if got := p.answer(p.writeEntries(r, nil, activeLimit(1000, obj{"limitId": id}))).errorNumber(); got != tc.code {
				t.Errorf("answer %d, want %d", got, tc.code)
			}
			if v := r.verdictAfter(n); v.Verdict != tc.want {
				t.Errorf("logged %+v, want %+v", v.Verdict, tc.want)
			}
			watts := 5000
			if tc.want.Accept {
				watts = 1000
			}
			r.inForce("the limit", float64(watts))
			got := p.limits(r)
			limitEntry(t, got[id], watts, true)
			if len(got) != 2 {
				t.Errorf("the box reads %v, want two limits", got)
			}
		})
	}
}

// A subscriber is told the complete list.
func TestWholeWrite_NotifiesTheCompleteList(t *testing.T) {
	r, p, id := commissioned(t)
	n := len(p.all())
	p.result("whole write", p.writeEntries(r, nil, activeLimit(1000, obj{"limitId": id})), 0)
	eventually(t, 3*time.Second, "a notify with both limits, changeable", func() bool {
		var last map[int]obj
		for _, d := range p.all()[n:] {
			if d.class == "notify" && d.function() == fnLimit {
				last = byID(t, d.cmd, fnLimit, "loadControlLimitData", "limitId")
			}
		}
		return len(last) == 2 && last[id]["isLimitChangeable"] == true && last[1-id]["isLimitChangeable"] == true
	})
}

// The same for the failsafe values.
func TestWholeWrite_FailsafeValues_Completed(t *testing.T) {
	r, p, _ := commissioned(t)
	before := p.configs(r)
	key := -1
	for k, e := range before {
		if v, _ := e["value"].(obj); fmt.Sprint(v["scaledNumber"]) == fmt.Sprint(obj{"number": 4200.0, "scale": 0.0}) {
			key = k
		}
	}
	if key < 0 || len(before) != 3 {
		t.Fatalf("no failsafe consumption limit in %v", before)
	}
	write := func(watts int, filter []obj, more obj) int {
		e := obj{"keyId": key, "value": obj{"scaledNumber": obj{"number": watts, "scale": 0}}}
		for k, v := range more {
			e[k] = v
		}
		cmd := obj{fnConfig: obj{"deviceConfigurationKeyValueData": []obj{e}}}
		if filter != nil {
			cmd["function"], cmd["filter"] = fnConfig, filter
		}
		return p.answer(p.send("write", p.guard(), p.server(r, model.FeatureTypeTypeDeviceConfiguration), obj{"ackRequest": true}, cmd)).errorNumber()
	}
	for i, more := range []obj{nil, {"isValueChangeable": false}} {
		watts := 3000 + i
		if got := write(watts, nil, more); got != 0 {
			t.Fatalf("whole write: error %d", got)
		}
		got := p.configs(r)
		for k, e := range before {
			want := e
			if k == key {
				want = obj{"keyId": float64(key), "isValueChangeable": true, "value": obj{"scaledNumber": obj{"number": float64(watts), "scale": 0.0}}}
			}
			a, _ := json.Marshal(got[k])
			if b, _ := json.Marshal(want); !bytes.Equal(a, b) {
				t.Errorf("key %d: the box reads %s, want %s", k, a, b)
			}
		}
	}
	if got := write(3100, partialFilter(nil), nil); got != 0 {
		t.Errorf("partial write: error %d", got)
	}
	eventually(t, 3*time.Second, "the failsafe limit is taken over", func() bool {
		f := r.ctl.Status(cs.LPC).Failsafe
		return f != nil && *f == 3100
	})
}
