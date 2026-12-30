// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package eebus_test

import (
	"fmt"
	"testing"
	"time"

	spineapi "github.com/enbility/spine-go/api"
	"github.com/enbility/spine-go/model"

	"github.com/SukramJ/go-eebus2mqtt/internal/cs"
	"github.com/SukramJ/go-eebus2mqtt/internal/failsafe"
)

const (
	keyConsumption = "failsafeConsumptionActivePowerLimit"
	keyProduction  = "failsafeProductionActivePowerLimit"
	keyDuration    = "failsafeDurationMinimum"
)

// originRig is commissioned with both use cases controlled, so that every
// failsafe value may be written.
func originRig(t *testing.T) (*rig, *rawPeer) {
	t.Helper()
	r, p, id := commissioned(t)
	p.result("LPP limit", p.writeEntries(r, partialFilter(nil), activeLimit(-3000, obj{"limitId": 1 - id})), 0)
	r.waitState(cs.LPP, cs.Limited)
	return r, p
}

// writeFailsafe writes values by key name, whole or partial, and returns the
// message counter.
func (p *rawPeer) writeFailsafe(r *rig, partial bool, values obj) uint64 {
	p.t.Helper()
	server := p.server(r, model.FeatureTypeTypeDeviceConfiguration)
	const describe = "deviceConfigurationKeyValueDescriptionListData"
	cmd := p.reply(p.send("read", p.guard(), server, nil, obj{describe: obj{}}), describe).cmd
	entries := make([]obj, 0, 3)
	for id, d := range byID(p.t, cmd, describe, "deviceConfigurationKeyValueDescriptionData", "keyId") {
		if v, ok := values[fmt.Sprint(d["keyName"])]; ok {
			entries = append(entries, obj{"keyId": id, "value": v})
		}
	}
	if len(entries) != len(values) {
		p.t.Fatalf("keys of %v not in %v", values, cmd)
	}
	out := obj{fnConfig: obj{"deviceConfigurationKeyValueData": entries}}
	if partial {
		out["function"], out["filter"] = fnConfig, partialFilter(nil)
	}
	return p.send("write", p.guard(), server, obj{"ackRequest": true}, out)
}

func power(watts int) obj { return obj{"scaledNumber": obj{"number": watts, "scale": 0}} }

// written is the file after the bridge has stopped.
func (r *rig) written() string {
	r.t.Helper()
	// the last event of the library has been handled before Close
	time.Sleep(200 * time.Millisecond)
	r.ctl.Close()
	w, err := failsafe.NewStore(r.dir).Load()
	if err != nil {
		r.t.Fatal(err)
	}
	return writtenString(w)
}

func writtenString(w failsafe.Written) string {
	s := ""
	if w.ConsumptionLimit != nil {
		s += fmt.Sprintf("consumption %v ", *w.ConsumptionLimit)
	}
	if w.ProductionLimit != nil {
		s += fmt.Sprintf("production %v ", *w.ProductionLimit)
	}
	if w.DurationMinimum != nil {
		s += fmt.Sprintf("duration %v ", time.Duration(*w.DurationMinimum)*time.Second)
	}
	return s
}

// Only the values a stored write carried count as written by the box, also one
// that equals the configured value (4200 W); the others stay configured. Bite:
// take over every value the use cases report as changed.
func TestFailsafeOrigin_OnlyWhatWasWritten(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		values obj
		code   int
		want   string
	}{
		{"consumption", obj{keyConsumption: power(3000)}, 0, "consumption 3000 "},
		{"production", obj{keyProduction: power(2000)}, 0, "production 2000 "},
		{"duration", obj{keyDuration: obj{"duration": "PT3H"}}, 0, "duration 3h0m0s "},
		{"two", obj{keyConsumption: power(3000), keyProduction: power(2000)}, 0, "consumption 3000 production 2000 "},
		{
			"three",
			obj{keyConsumption: power(3000), keyProduction: power(2000), keyDuration: obj{"duration": "PT3H"}},
			0,
			"consumption 3000 production 2000 duration 3h0m0s ",
		},
		{"the configured value", obj{keyConsumption: power(4200)}, 0, "consumption 4200 "},
		{"refused", obj{keyConsumption: power(-1)}, 7, ""},
		{"clamped", obj{keyDuration: obj{"duration": "PT25H"}, keyConsumption: power(3000)}, 7, "duration 24h0m0s "},
	} {
		for _, partial := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, partial %v", tc.name, partial), func(t *testing.T) {
				t.Parallel()
				r, p := originRig(t)
				p.result("write", p.writeFailsafe(r, partial, tc.values), tc.code)
				if got := r.written(); got != tc.want {
					t.Errorf("written %q, want %q", got, tc.want)
				}
			})
		}
	}
}

// A write the library did not store leaves nothing behind.
func TestFailsafeOrigin_NotStored(t *testing.T) {
	r, p := originRig(t)
	f := r.svc.Entity().FeatureOfTypeAndRole(model.FeatureTypeTypeDeviceConfiguration, model.RoleTypeServer)
	if err := f.AddWriteApprovalCallback(func(*spineapi.Message) {}); err != nil {
		t.Fatal(err)
	}
	p.result("write", p.writeFailsafe(r, false, obj{keyConsumption: power(3000)}), 7)
	if fs := r.ctl.Status(cs.LPC).Failsafe; fs == nil || *fs != 4200 {
		t.Errorf("failsafe %s, want 4200", watts(fs))
	}
	if got := r.written(); got != "" {
		t.Errorf("written %q, want nothing", got)
	}
}

// The raw message comes too late for the decision; what was stored still says
// which value the box wrote.
func TestFailsafeOrigin_RawMessageLate(t *testing.T) {
	r, p := originRig(t)
	release := r.ctl.HoldState()
	msg := p.writeFailsafe(r, false, obj{keyConsumption: power(3000)})
	time.Sleep(2500 * time.Millisecond) // over captureWait
	release()
	p.result("write", msg, 0)
	eventually(t, 3*time.Second, "failsafe limit in force", func() bool {
		fs := r.ctl.Status(cs.LPC).Failsafe
		return fs != nil && *fs == 3000
	})
	if got := r.written(); got != "consumption 3000 " {
		t.Errorf("written %q, want the consumption limit only", got)
	}
}

// Values add up over several writes, and a changed configured value applies
// after a restart unless the box wrote it.
func TestFailsafeOrigin_ConfiguredValueAppliesAfterRestart(t *testing.T) {
	r, p := originRig(t)
	for _, v := range []int{3000, 3100} {
		p.result("write", p.writeFailsafe(r, true, obj{keyConsumption: power(v)}), 0)
	}
	if got := r.written(); got != "consumption 3100 " {
		t.Fatalf("written %q", got)
	}
	changed := 1234.0
	r2 := newRig(t, rigOptions{dir: r.dir, noLink: true, produce: &changed})
	if c, p := r2.ctl.Status(cs.LPC).Failsafe, r2.ctl.Status(cs.LPP).Failsafe; *c != 3100 || *p != changed {
		t.Errorf("failsafe %v and %v, want 3100 and %v", *c, *p, changed)
	}
}
