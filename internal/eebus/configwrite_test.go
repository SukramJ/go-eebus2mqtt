// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package eebus_test

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/enbility/spine-go/model"

	"github.com/SukramJ/go-eebus2mqtt/internal/cs"
)

// A failsafe value that is named but can't be read is refused, not
// acknowledged without effect. Bite: leave the field of cs.ConfigWrite nil.
func TestConfigWrite_UnreadableFailsafeLimit_Refused(t *testing.T) {
	r, p, _ := commissioned(t)
	server := p.server(r, model.FeatureTypeTypeDeviceConfiguration)
	const describe, fn = "deviceConfigurationKeyValueDescriptionListData", "deviceConfigurationKeyValueListData"
	data, _ := p.reply(p.send("read", p.guard(), server, nil, obj{describe: obj{}}), describe).cmd[describe].(obj)
	list, _ := data["deviceConfigurationKeyValueDescriptionData"].([]any)
	i := slices.IndexFunc(list, func(e any) bool {
		m, _ := e.(obj)
		return m["keyName"] == "failsafeConsumptionActivePowerLimit"
	})
	if i < 0 {
		t.Fatalf("no failsafe consumption limit in %v", data)
	}
	key := list[i].(obj)["keyId"] //nolint:forcetypeassert // found above
	for _, value := range []obj{{"string": "4000"}, {}} {
		n := r.verdictCount()
		p.result("write", p.send("write", p.guard(), server, obj{"ackRequest": true}, obj{
			"function": fn, "filter": []obj{{"cmdControl": obj{"partial": obj{}}}},
			fn: obj{"deviceConfigurationKeyValueData": []obj{{"keyId": key, "value": value}}},
		}), 7)
		if v := r.verdictAfter(n); !v.Config || v.Verdict.Accept {
			t.Errorf("row %+v, want a refused configuration write", v)
		}
	}
	// out of range of a Go duration: refused before and after the library reports the range
	p.result("duration", p.writeDuration(r, "PT9999999999H"), 7)
}

const (
	loadControl   = model.FeatureTypeTypeLoadControl
	configuration = model.FeatureTypeTypeDeviceConfiguration
)

// configKeys are the ids of the failsafe values by key name.
func (p *rawPeer) configKeys(r *rig) map[string]int {
	p.t.Helper()
	const describe = "deviceConfigurationKeyValueDescriptionListData"
	cmd := p.reply(p.send("read", p.guard(), p.server(r, configuration), nil, obj{describe: obj{}}), describe).cmd
	out := map[string]int{}
	for id, d := range byID(p.t, cmd, describe, "deviceConfigurationKeyValueDescriptionData", "keyId") {
		out[fmt.Sprint(d["keyName"])] = id
	}
	return out
}

// writeConfigs is a write of configuration entries as they are; filter nil: the
// whole list.
func (p *rawPeer) writeConfigs(r *rig, filter []obj, entries ...obj) uint64 {
	p.t.Helper()
	cmd := obj{fnConfig: obj{"deviceConfigurationKeyValueData": entries}}
	if filter != nil {
		cmd["function"], cmd["filter"] = fnConfig, filter
	}
	return p.send("write", p.guard(), p.server(r, configuration), obj{"ackRequest": true}, cmd)
}

// configFilter is a partial or delete filter; selector and elements nil: none.
func configFilter(kind string, selector, elements obj) obj {
	f := obj{"cmdControl": obj{kind: obj{}}}
	if selector != nil {
		f["deviceConfigurationKeyValueListDataSelectors"] = selector
	}
	if elements != nil {
		f["deviceConfigurationKeyValueDataElements"] = elements
	}
	return f
}

// rowsAfter waits for want rows beyond the first n, and requires no more.
func (r *rig) rowsAfter(n, want int) []cs.Kind {
	r.t.Helper()
	eventually(r.t, 3*time.Second, "the refusal is logged", func() bool { return r.verdictCount() >= n+want })
	time.Sleep(100 * time.Millisecond)
	r.mu.Lock()
	defer r.mu.Unlock()
	kinds := make([]cs.Kind, 0, want)
	for i := range r.verdicts[n:] {
		kinds = append(kinds, r.verdicts[n+i].Kind)
	}
	slices.Sort(kinds)
	return kinds
}

// secondDevice is another trusted device, discovered and not bound.
func secondDevice(t *testing.T, r *rig) *rawPeer {
	t.Helper()
	p := newRawPeer(t, r, rawOptions{peerSKI: "raw-peer-2", address: "d:_i:RAW_2"})
	p.discovered(r)
	return p
}

// Failsafe values are taken from the box that holds the binding to the limits,
// also after that box is gone. Another device can hold the binding to the
// configuration alone, as every feature gives its own (LPC IG V1.1.0 §3.5); its
// writes are refused, change nothing and are logged with its SKI. Bite: approve
// in the capture callback without the check.
func TestConfigWrite_OfAnotherDevice_Refused(t *testing.T) {
	t.Parallel()
	both, lpc, lpp := []cs.Kind{cs.LPC, cs.LPP}, []cs.Kind{cs.LPC}, []cs.Kind{cs.LPP}
	for _, gone := range []bool{false, true} {
		t.Run(fmt.Sprintf("box gone %v", gone), func(t *testing.T) {
			t.Parallel()
			r := newRig(t, rigOptions{noLink: true})
			second := secondDevice(t, r)
			second.bind(r, configuration)
			box := newRawPeer(t, r, rawOptions{})
			box.discovered(r)
			box.bind(r, loadControl)
			box.subscribe(r)
			id := box.control(r, 5000)
			box.result("LPP limit", box.writeEntries(r, partialFilter(nil), activeLimit(-3000, obj{"limitId": 1 - id})), 0)
			r.waitState(cs.LPP, cs.Limited)
			eventually(t, 3*time.Second, "both limits are logged", func() bool { return r.verdictCount() == 2 })
			before := fmt.Sprint(second.configs(r))
			if gone {
				box.disconnect(r)
			}
			for _, tc := range []struct {
				name   string
				values obj
				rows   []cs.Kind
			}{
				{"consumption", obj{keyConsumption: power(9000)}, lpc},
				{"production", obj{keyProduction: power(1)}, lpp},
				{"duration", obj{keyDuration: obj{"duration": "PT3H"}}, both},
				{"duration above the maximum", obj{keyDuration: obj{"duration": "PT25H"}}, both},
			} {
				for _, partial := range []bool{false, true} {
					n := r.verdictCount()
					second.result(tc.name, second.writeFailsafe(r, partial, tc.values), 7)
					if got := r.rowsAfter(n, len(tc.rows)); !slices.Equal(got, tc.rows) {
						t.Errorf("%s: rows of %v, want %v", tc.name, got, tc.rows)
					}
					if v := r.lastVerdict(); !v.Config || v.Verdict != (cs.Verdict{Reason: cs.ReasonNotLimitHolder}) || v.SKI != second.ski {
						t.Errorf("%s: row %+v, want a refusal of %s: %s", tc.name, v, second.ski, cs.ReasonNotLimitHolder)
					}
				}
			}
			if after := fmt.Sprint(second.configs(r)); after != before {
				t.Errorf("stored %s, want %s", after, before)
			}
			if got := r.written(); got != "" {
				t.Errorf("written %q, want nothing", got)
			}
		})
	}
}

// The raw message comes too late for the decision; a duration above the maximum
// is not set to the maximum for another device either. Bite: check in the
// capture callback only.
func TestConfigWrite_OfAnotherDevice_RawMessageLate(t *testing.T) {
	r := newRig(t, rigOptions{noLink: true})
	second := secondDevice(t, r)
	second.bind(r, configuration)
	box := newRawPeer(t, r, rawOptions{})
	box.discovered(r)
	box.bind(r, loadControl)
	box.subscribe(r)
	box.control(r, 5000)
	release := r.ctl.HoldState()
	msg := second.writeFailsafe(r, true, obj{keyDuration: obj{"duration": "PT25H"}})
	time.Sleep(2500 * time.Millisecond) // over captureWait
	release()
	second.result("write", msg, 7)
	if got := r.written(); got != "" {
		t.Errorf("written %q, want nothing", got)
	}
}

// The order in which a box sets its bindings up does not matter: not at the
// first connection, not when the box comes back and writes before it is bound to
// the limits again, and not when another box takes over and its write overtakes
// that binding. Bites: require the binding of this moment; do not wait for it.
func TestConfigWrite_OrderOfTheBindings(t *testing.T) {
	r := newRig(t, rigOptions{noLink: true})
	box := newRawPeer(t, r, rawOptions{})
	box.discovered(r)
	box.bind(r, configuration, loadControl)
	box.subscribe(r)
	box.control(r, 5000)
	box.result("first connection", box.writeFailsafe(r, true, obj{keyConsumption: power(3000)}), 0)

	box.disconnect(r)
	box = newRawPeer(t, r, rawOptions{})
	box.discovered(r)
	box.bind(r, configuration)
	box.result("back, not bound to the limits yet", box.writeFailsafe(r, true, obj{keyConsumption: power(3100)}), 0)
	box.bind(r, loadControl)
	box.result("back, bound", box.writeFailsafe(r, true, obj{keyConsumption: power(3200)}), 0)

	box.disconnect(r)
	second := secondDevice(t, r)
	second.bind(r, configuration)
	msg := second.writeFailsafe(r, true, obj{keyConsumption: power(3300)})
	time.Sleep(20 * time.Millisecond) // well inside the wait of 200 ms
	second.bind(r, loadControl)
	second.result("another box, bound a moment later", msg, 0)
	if got := r.written(); got != "consumption 3300 " {
		t.Errorf("written %q, want 3300 W", got)
	}
}

// Before any box has set a limit no failsafe value is taken, whoever writes, and
// the reason is the missing limit.
func TestConfigWrite_BeforeTheFirstLimit_Refused(t *testing.T) {
	r := newRig(t, rigOptions{noLink: true})
	p := newRawPeer(t, r, rawOptions{})
	p.discovered(r)
	p.bind(r, configuration)
	p.subscribe(r)
	p.result("heartbeat", p.heartbeat(nil), 0)
	n := r.verdictCount()
	p.result("write", p.writeFailsafe(r, true, obj{keyConsumption: power(3000)}), 7)
	if v := r.verdictAfter(n); v.Verdict.Reason != cs.ReasonNotControlled {
		t.Errorf("logged %+v, want %s", v.Verdict, cs.ReasonNotControlled)
	}
}

// A configuration write whose filters or entries do not say with one keyId each
// what they change is refused with error 7, logged, and changes nothing. Bite:
// approve all in the capture callback.
func TestConfigWrite_Form_Refused(t *testing.T) {
	t.Parallel()
	both, lpc := []cs.Kind{cs.LPC, cs.LPP}, []cs.Kind{cs.LPC}
	type keys = map[string]int
	entry := func(id, watts int) obj { return obj{"keyId": id, "value": power(watts)} }
	partial := func(selector obj) []obj { return []obj{configFilter("partial", selector, nil)} }
	value := obj{"value": obj{}}
	const unknown = 77
	for _, tc := range []struct {
		name    string
		filter  func(k keys) []obj
		entries func(k keys) []obj
		rows    []cs.Kind
	}{
		{
			"one value twice, whole list", func(keys) []obj { return nil },
			func(k keys) []obj { return []obj{entry(k[keyConsumption], 3000), entry(k[keyConsumption], 9000)} }, lpc,
		},
		{
			"one value twice", func(keys) []obj { return partial(nil) },
			func(k keys) []obj { return []obj{entry(k[keyConsumption], 3000), entry(k[keyConsumption], 9000)} }, lpc,
		},
		{
			"another value selected", func(k keys) []obj { return partial(obj{"keyId": k[keyProduction]}) },
			func(k keys) []obj { return []obj{entry(k[keyConsumption], 3000)} }, lpc,
		},
		{
			"selected, the entry unknown", func(k keys) []obj { return partial(obj{"keyId": k[keyConsumption]}) },
			func(keys) []obj { return []obj{entry(unknown, 3000)} }, both,
		},
		{
			"empty selector", func(keys) []obj { return partial(obj{}) },
			func(k keys) []obj { return []obj{entry(k[keyConsumption], 3000)} }, lpc,
		},
		{
			"selected, two entries", func(k keys) []obj { return partial(obj{"keyId": k[keyConsumption]}) },
			func(k keys) []obj { return []obj{entry(k[keyConsumption], 3000), entry(k[keyProduction], 1)} }, both,
		},
		{
			"no identifier", func(keys) []obj { return partial(nil) },
			func(keys) []obj { return []obj{{"value": power(3000)}} }, both,
		},
		{
			"nothing written", func(keys) []obj { return partial(nil) },
			func(keys) []obj { return []obj{} }, both,
		},
		{
			"another value deleted", func(k keys) []obj {
				return append([]obj{configFilter("delete", obj{"keyId": k[keyProduction]}, value)}, partial(nil)...)
			},
			func(k keys) []obj { return []obj{entry(k[keyConsumption], 3000)} }, lpc,
		},
		{
			"value deleted, the entry unknown", func(k keys) []obj {
				return []obj{configFilter("delete", obj{"keyId": k[keyConsumption]}, value)}
			},
			func(keys) []obj { return []obj{entry(unknown, 1)} }, both,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			r, p := originRig(t)
			eventually(t, 3*time.Second, "both limits are logged", func() bool { return r.verdictCount() == 2 })
			k := p.configKeys(r)
			before := fmt.Sprint(p.configs(r))
			n := r.verdictCount()
			msg := p.writeConfigs(r, tc.filter(k), tc.entries(k)...)
			p.result("write", msg, 7)
			if got := r.rowsAfter(n, len(tc.rows)); !slices.Equal(got, tc.rows) {
				t.Errorf("rows of %v, want %v", got, tc.rows)
			}
			if v := r.lastVerdict(); !v.Config || v.Verdict != (cs.Verdict{Reason: cs.ReasonUnsupportedConfig}) {
				t.Errorf("row %+v, want a refusal: %s", v, cs.ReasonUnsupportedConfig)
			}
			if got := p.answers(msg); len(got) != 1 {
				t.Errorf("answers %v, want one", got)
			}
			if after := fmt.Sprint(p.configs(r)); after != before {
				t.Errorf("stored %s, want %s", after, before)
			}
			p.result("next write", p.writeFailsafe(r, true, obj{keyConsumption: power(3000)}), 0)
			if got := r.written(); got != "consumption 3000 " {
				t.Errorf("written %q, want the next write only", got)
			}
		})
	}
}

// A number without a scale has the stored scale in a partial write, and none in
// a write that replaces the value: the whole list, or, in the library, the one
// value a selector names. The row and the value in force agree. Bite: read the
// written number alone.
func TestConfigWrite_NumberWithoutScale(t *testing.T) {
	t.Parallel()
	number := func(n int) obj { return obj{"scaledNumber": obj{"number": n}} }
	for _, tc := range []struct {
		name   string
		filter func(id int) []obj
		value  obj
		want   float64
	}{
		{"partial", func(int) []obj { return partialFilter(nil) }, number(30001), 3000.1},
		{"partial, scale only", func(int) []obj { return partialFilter(nil) }, obj{"scaledNumber": obj{"scale": 0}}, 42005},
		{"whole list", func(int) []obj { return nil }, number(3000), 3000},
		{"selected", func(id int) []obj { return []obj{configFilter("partial", obj{"keyId": id}, nil)} }, number(3000), 3000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			r, p := originRig(t)
			id := p.configKeys(r)[keyConsumption]
			p.result("4200.5 W", p.writeFailsafe(r, true, obj{keyConsumption: obj{"scaledNumber": obj{"number": 42005, "scale": -1}}}), 0)
			eventually(t, 3*time.Second, "it is in force", func() bool { return *r.ctl.Status(cs.LPC).Failsafe == 4200.5 })
			eventually(t, 3*time.Second, "it is logged", func() bool { return r.verdictCount() == 3 })
			p.result("write", p.writeConfigs(r, tc.filter(id), obj{"keyId": id, "value": tc.value}), 0)
			near := func(v *float64) bool { return v != nil && (*v-tc.want) < 1e-6 && (tc.want-*v) < 1e-6 }
			if v := r.verdictAfter(3); !near(v.Write.Consumption) {
				t.Errorf("logged %s W, want %v", watts(v.Write.Consumption), tc.want)
			}
			eventually(t, 3*time.Second, fmt.Sprintf("%v W in force", tc.want), func() bool {
				return near(r.ctl.Status(cs.LPC).Failsafe)
			})
		})
	}
}
