// SPDX-License-Identifier: MIT
// Copyright (C) 2026 SukramJ

package eebus_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/enbility/spine-go/model"

	"github.com/SukramJ/go-eebus2mqtt/internal/cs"
	"github.com/SukramJ/go-eebus2mqtt/internal/eebus"
	"github.com/SukramJ/go-eebus2mqtt/internal/eebus/eebustest"
	"github.com/SukramJ/go-eebus2mqtt/internal/failsafe"
)

// Not built: ATC_LPC_COM_PT_CSConnection_006/_007 (the stated limit at the
// bounds of [APCLmin, APCLmax]). The owner decided the range 0 …
// CONTRACTUAL_CONSUMPTION_NOMINAL_MAX (LPP: 0 … PRODUCTION_NOMINAL_MAX), but
// eebus-go v0.8.0 cannot state it: cs/lpc, cs/lpp and features/server
// LoadControl have no limit-constraints setter. Not performable — missing:
// library API (notes/s5-s6-guard-spec.md §6).

// A limit write before any heartbeat is NACKed in init; after a heartbeat
// the same write is ACKed and applied. Source: catalog §1
// (ATC_LPC_COM_NT_CSConnection_001); plan §4 verdict table; error number 7
// with the reason (eebus-go: usecases/cs/lpc/usecase.go:128-131).
// Bite: drop the Heartbeat call in events.go.
func TestBox_ATC_LPC_COM_NT_CSConnection_001(t *testing.T) {
	r := newRig(t, rigOptions{box: eebustest.Options{NoHeartbeat: true}, noBeat: true})
	w := limitWrite(cs.LPC, 6000, true, nil)

	res := r.box.WriteLimit(cs.LPC, w)
	if res.ErrorNumber != 7 || res.Description != cs.ReasonNoPrecedingHeartbeat {
		t.Fatalf("write before heartbeat: %s, want error 7 %q", res, cs.ReasonNoPrecedingHeartbeat)
	}
	if st := r.ctl.Status(cs.LPC); st.State != cs.Init {
		t.Fatalf("state after NACK = %s, want init", st.State)
	}

	r.heartbeatOn(r.box)
	before := r.changes.Load()
	r.write(cs.LPC, w)
	st := r.waitState(cs.LPC, cs.Limited)
	if st.Stored.Value != 6000 || !st.Effective.Active || st.Effective.Value != 6000 {
		t.Fatalf("stored %+v effective %+v, want 6000 both", st.Stored, st.Effective)
	}
	eventually(t, time.Second, "OnChange after the ACKed write", func() bool { return r.changes.Load() > before })
}

// A full-list write of {limitId, isLimitActive false} without value
// releases a limit. Source: notes/fork-diff-facts.md §3.
// Bite: read with the upstream ConsumptionLimit() → stays limited.
func TestBox_ValuelessFullListDeactivation_Releases(t *testing.T) {
	r := newRig(t, rigOptions{})
	r.write(cs.LPC, limitWrite(cs.LPC, 6000, true, nil))
	r.waitState(cs.LPC, cs.Limited)

	res := r.box.WriteFullList(cs.LPC, model.LoadControlLimitDataType{IsLimitActive: ptr(false)})
	if res.ErrorNumber != 0 {
		t.Fatalf("value-less full list: %s, want error 0", res)
	}
	st := r.waitState(cs.LPC, cs.UnlimitedControlled)
	if st.Stored.Active || st.Stored.Value != 0 {
		t.Fatalf("stored %+v, want inactive with value 0", st.Stored)
	}
}

// A negative LPC / positive LPP limit after a heartbeat is NACKed "invalid
// limit", ends init (a write was evaluated) and leaves the stored limit.
// Source: catalog §1/§2 (ATC_LPC_COM_PT_CSConnection_003, CSTransition1_001;
// HL-LPC §6.11.2 for the values −1000 / +1000 W); evcc:
// hems/eebus/events.go:191-198.
// Bite: pass the wire sign to cs unchanged for LPP.
func TestBox_ATC_LPC_COM_PT_CSConnection_003(t *testing.T) {
	for _, k := range kinds() {
		t.Run(k.String(), func(t *testing.T) {
			r := newRig(t, rigOptions{})
			before := r.ctl.Status(k).Stored
			wireValue := -1000.0
			if k == cs.LPP {
				wireValue = 1000
			}
			res := r.box.WriteLimit(k, eebustest.Write{Value: &wireValue, Active: ptr(true)})
			if res.ErrorNumber != 7 || res.Description != cs.ReasonInvalidLimit {
				t.Fatalf("write %v W: %s, want error 7 %q", wireValue, res, cs.ReasonInvalidLimit)
			}
			st := r.waitState(k, cs.UnlimitedControlled)
			if st.Stored != before {
				t.Fatalf("stored %+v, want unchanged %+v", st.Stored, before)
			}
		})
	}
}

// A box with one GridGuard entity gets the heartbeat subscription within
// 10 s. Source: evcc: server/eebus/test/gridguard_test.go:14-53; GridGuard
// and CEM are the accepted entity types (eebus-go:
// usecases/cs/lpc/usecase.go:45-48). Deviation from the spec's wording
// ("Status(LPC).Heartbeat non-zero within 10 s"): evcc checks
// IsHeartbeatWithinDuration, which the reply to the CS's heartbeat read
// satisfies; the machine counts only heartbeat notifies (eebus-go:
// usecases/internal/heartbeat.go:10-22), and the box notifies every 58 s
// (spine-go: spine/heartbeat_manager.go:119-136, timeout 60 s − 2 s). The test
// therefore asserts the subscription, then that a notify reaches the machine.
// Bite: Options.EntityType outside those types.
func TestBox_GridGuardOnly_Heartbeat(t *testing.T) {
	r := newRig(t, rigOptions{noReady: true, box: eebustest.Options{EntityType: model.EntityTypeTypeGridGuard}})
	eventually(t, 10*time.Second, "heartbeat subscription to a GridGuard-only box", func() bool {
		return r.heartbeatSubscribed(r.box, 0)
	})
	r.heartbeatOn(r.box)
}

// With two GridGuard entities carrying a DeviceDiagnosis server the CS
// subscribes the heartbeat only after the LoadControl binding, on the
// entity that bound. Source: eebus-go: usecases/cs/lpc/events.go:119-141
// (and :102-116). No bite: the library's rule, the test pins it.
func TestBox_TwoGuardEntities_HeartbeatAfterBinding(t *testing.T) {
	r := newRig(t, rigOptions{noReady: true, box: eebustest.Options{Entities: 2}})
	var boundAtSubscription bool
	eventually(t, 10*time.Second, "heartbeat subscription with two guard entities", func() bool {
		if !r.heartbeatSubscribed(r.box, 0) {
			return false
		}
		boundAtSubscription = r.loadControlBound(r.box)
		return true
	})
	if !boundAtSubscription {
		t.Fatal("heartbeat subscribed before the LoadControl binding")
	}
	if r.heartbeatSubscribed(r.box, 1) {
		t.Fatal("heartbeat subscribed on the entity without the binding")
	}
}

// heartbeatSubscribed reports whether the bridge subscribed to the
// DeviceDiagnosis server of the box's i-th guard entity.
func (r *rig) heartbeatSubscribed(box *eebustest.Box, i int) bool {
	remote := box.Device().RemoteDeviceForSki(r.svc.SKI())
	if remote == nil {
		return false
	}
	f := box.GuardEntity(i).FeatureOfTypeAndRole(model.FeatureTypeTypeDeviceDiagnosis, model.RoleTypeServer)
	if f == nil {
		return false
	}
	for _, s := range box.Device().SubscriptionManager().SubscriptionsForRemoteDevice(remote) {
		if s.ServerAddress != nil && s.ServerAddress.Feature != nil && s.ServerAddress.Entity != nil &&
			*s.ServerAddress.Feature == *f.Address().Feature &&
			slices.Equal(s.ServerAddress.Entity, f.Address().Entity) {
			return true
		}
	}
	return false
}

// loadControlBound reports whether box holds a binding to the bridge's
// LoadControl server.
func (r *rig) loadControlBound(box *eebustest.Box) bool {
	remote := r.svc.LocalDevice().RemoteDeviceForSki(box.SKI())
	if remote == nil {
		return false
	}
	lc := r.svc.Entity().FeatureOfTypeAndRole(model.FeatureTypeTypeLoadControl, model.RoleTypeServer)
	for _, b := range r.svc.LocalDevice().BindingManager().BindingsForRemoteDevice(remote) {
		if b.ServerAddress != nil && b.ServerAddress.Feature != nil &&
			*b.ServerAddress.Feature == *lc.Address().Feature {
			return true
		}
	}
	return false
}

// The box reads the nominal max with a value. Source: catalog §1
// (ATC_LPC_COM_PT_CSUnlCntrl_002, LPP namesake); plan C5.
// Bite: skip SetConsumptionNominalMax.
func TestBox_ATC_LPC_COM_PT_CSUnlCntrl_002(t *testing.T) {
	r := newRig(t, rigOptions{noBeat: true})
	for k, want := range map[cs.Kind]float64{cs.LPC: nominalMax, cs.LPP: productionNominalMax} {
		var got float64
		var err error
		eventually(t, 3*time.Second, k.String()+" nominal max readable", func() bool {
			got, err = r.box.ReadNominalMax(k)
			return err == nil
		})
		if got != want {
			t.Errorf("%s nominal max = %v, want %v", k, got, want)
		}
	}
}

// A second box cannot write while the first holds the binding; once the
// first is gone and the second reconnects, it can. Source: spine-go:
// spine/binding_manager.go:58-64, spine/device_local.go:195-201, :441-445.
// No bite: the library's rule, the test pins it.
func TestBox_SecondBoxCannotBind(t *testing.T) {
	r := newRig(t, rigOptions{})
	before := r.ctl.Status(cs.LPC).Stored

	box2 := eebustest.New(t, eebustest.Options{})
	link2 := eebustest.LinkPipe(r.svc.LocalDevice(), r.svc.SKI(), box2.Device(), box2.SKI())
	t.Cleanup(link2.Unlink)
	eventually(t, 5*time.Second, "box 2 discovered the bridge", box2.Ready)

	verdicts := r.verdictCount()
	res := box2.WriteLimit(cs.LPC, limitWrite(cs.LPC, 6000, true, nil))
	if res.ErrorNumber != model.ErrorNumberTypeBindingIsNecessaryForThisCommand {
		t.Fatalf("box 2 write: %s, want error %d", res, model.ErrorNumberTypeBindingIsNecessaryForThisCommand)
	}
	time.Sleep(100 * time.Millisecond)
	if n := r.verdictCount(); n != verdicts {
		t.Fatalf("%d verdicts recorded for the unbound write", n-verdicts)
	}
	if st := r.ctl.Status(cs.LPC); st.Stored != before {
		t.Fatalf("stored %+v, want unchanged %+v", st.Stored, before)
	}

	r.link.Unlink()
	link2.Unlink()
	link2 = eebustest.LinkPipe(r.svc.LocalDevice(), r.svc.SKI(), box2.Device(), box2.SKI())
	t.Cleanup(link2.Unlink)
	r.waitReady(box2)
	if res := box2.WriteLimit(cs.LPC, limitWrite(cs.LPC, 6000, true, nil)); res.ErrorNumber != 0 {
		t.Fatalf("box 2 write after box 1 left: %s, want error 0", res)
	}
}

// Failsafe values the box wrote survive a restart of the bridge. Source:
// catalog §1 (ATC_LPC_COM_PT_CSInit_003, LPP namesake); plan C3.
// Bite: skip Store.Load.
func TestBox_ATC_LPC_COM_PT_CSInit_003(t *testing.T) {
	for _, k := range kinds() {
		t.Run(k.String(), func(t *testing.T) {
			r := newRig(t, rigOptions{})
			r.write(k, limitWrite(k, 6000, true, nil))
			r.waitState(k, cs.Limited)

			if res := r.box.WriteFailsafeLimit(k, 3000); res.ErrorNumber != 0 {
				t.Fatalf("failsafe limit: %s, want error 0", res)
			}
			if res := r.box.WriteFailsafeDuration(3 * time.Hour); res.ErrorNumber != 0 {
				t.Fatalf("failsafe duration: %s, want error 0", res)
			}
			eventually(t, 3*time.Second, "failsafe values taken over", func() bool {
				st := r.ctl.Status(k)
				return st.Failsafe != nil && *st.Failsafe == 3000 && st.Duration == 3*time.Hour
			})
			r.link.Unlink()

			r2 := newRig(t, rigOptions{dir: r.dir, noBeat: true})
			st := r2.ctl.Status(k)
			if st.Failsafe == nil || *st.Failsafe != 3000 || st.Duration != 3*time.Hour {
				t.Fatalf("after restart: failsafe %s duration %s, want 3000 and 3h", watts(st.Failsafe), st.Duration)
			}
			eventually(t, 3*time.Second, "box reads the persisted values", func() bool {
				v, err1 := r2.box.ReadFailsafeLimit(k)
				d, err2 := r2.box.ReadFailsafeDuration()
				return err1 == nil && err2 == nil && v == 3000 && d == 3*time.Hour
			})
		})
	}
}

// A failsafe duration above 24 h is NACKed and the bridge's own value
// becomes 24 h, persisted (owner, 2026-12-21). Source: catalog §1
// (ATC_LPC_COM_PT_CSConnection_005); evcc: hems/eebus/events.go:301-309.
// Bite: drop the clamp.
func TestBox_ATC_LPC_COM_PT_CSConnection_005(t *testing.T) {
	skipLibraryRace(t)
	r := newRig(t, rigOptions{})
	r.write(cs.LPC, limitWrite(cs.LPC, 6000, true, nil))
	r.waitState(cs.LPC, cs.Limited)

	if res := r.box.WriteFailsafeDuration(25 * time.Hour); res.ErrorNumber != 7 {
		t.Fatalf("25 h: %s, want error 7", res)
	}
	eventually(t, 3*time.Second, "box reads 24 h", func() bool {
		d, err := r.box.ReadFailsafeDuration()
		return err == nil && d == 24*time.Hour
	})
	if d := r.ctl.Status(cs.LPC).Duration; d != 24*time.Hour {
		t.Fatalf("duration in force %s, want 24h", d)
	}
	w, err := failsafe.NewStore(r.dir).Load()
	if err != nil || w.DurationMinimum == nil || *w.DurationMinimum != int64((24*time.Hour)/time.Second) {
		t.Fatalf("persisted %+v (%v), want 24 h", w.DurationMinimum, err)
	}
}

// A missing heartbeat for 120 s puts a limited use case into failsafe with
// the failsafe limit in force, and the box reads the limit deactivated
// without a duration. Source: catalog §1 (ATC_LPC_COM_PT_CSTransition5_001);
// plan T4.
// Bite: skip the flush in Step.
func TestBox_ATC_LPC_COM_PT_CSTransition5_001(t *testing.T) {
	skipLibraryRace(t)
	r := newRig(t, rigOptions{})
	r.write(cs.LPC, limitWrite(cs.LPC, 6000, true, ptr(time.Hour)))
	r.waitState(cs.LPC, cs.Limited)

	r.box.Heartbeat(false)
	r.clock.Advance(cs.HeartbeatTimeout)
	r.ctl.Step(r.clock.Now())

	st := r.ctl.Status(cs.LPC)
	if st.State != cs.Failsafe || !st.Effective.Active || st.Effective.Value != failsafeConsumption {
		t.Fatalf("state %s effective %+v, want failsafe at %v", st.State, st.Effective, failsafeConsumption)
	}
	var l eebustest.Limit
	eventually(t, 3*time.Second, "box reads the limit deactivated", func() bool {
		var err error
		l, err = r.box.ReadLimit(cs.LPC)
		return err == nil && !l.Active
	})
	if bl, err := r.ctl.ReadLimit(cs.LPC); err != nil || bl.Active || bl.HasDuration {
		t.Fatalf("bridge stores %+v (%v), want inactive without duration", bl, err)
	}
	if l.HasDuration {
		// spine-go notifies a partial update without selector with the
		// partial filter only and drops the delete filter (spine-go:
		// spine/feature_local.go:372-378, spine/function_data_cmd.go:46-53),
		// so the subscriber keeps the old time period.
		finding(t, "box still reads a duration (%s) after the statement; the notify of SetConsumptionLimit carries no delete filter", l.Duration)
	}
}

// The box sees the bridge's heartbeat. Source: catalog §1
// (ATC_LPC_COM_PT_CSHeartbeat_001). No bite: the library sends it.
func TestBox_ATC_LPC_COM_PT_CSHeartbeat_001(t *testing.T) {
	r := newRig(t, rigOptions{noBeat: true})
	eventually(t, 5*time.Second, "box sees the bridge's heartbeat", r.box.HeartbeatSeen)
}

// A limit write is answered well within the library's 10 s approval
// timeout, with the third (capture) approval callback in place. Source:
// notes/lpc-lpp-facts.md §2; spine-go: spine/feature_local.go:198-205.
// Bite: block the verdict — no result within 2 s.
func TestBox_ApprovalWithinDeadline(t *testing.T) {
	r := newRig(t, rigOptions{})
	res := r.box.WriteLimit(cs.LPC, limitWrite(cs.LPC, 6000, true, nil))
	if res.TimedOut || res.Elapsed >= 2*time.Second {
		t.Fatalf("result after %s (%s), want within 2s", res.Elapsed, res)
	}
	if res.ErrorNumber != 0 {
		t.Fatalf("result %s, want error 0", res)
	}
}

// Run ticks at the machine's next deadline, not only every StateInterval:
// a test limit with a 50 ms TTL is gone, and OnChange signalled, within 1 s
// although StateInterval is 1 h. Source: cs.NextDeadline
// (internal/cs/cs.go:383). The 120 s rules through Run are not performable
// in a unit test — missing: an injectable cs.HeartbeatTimeout (covered in
// internal/cs).
// Bite: ignore NextDeadline in Run.
func TestRun_FiresAtDeadline(t *testing.T) {
	svc := newBridgeService(t)
	ctl, err := eebus.NewController(eebus.ControllerOptions{
		Service:               svc,
		Store:                 failsafe.NewStore(t.TempDir()),
		Preset:                failsafe.Values{ConsumptionLimit: failsafeConsumption, DurationMinimum: failsafeDuration},
		ConsumptionNominalMax: nominalMax,
		ProductionNominalMax:  productionNominalMax,
		StateInterval:         time.Hour,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(ctl.Close)
	gone := make(chan struct{}, 1)
	ctl.OnChange(func() {
		if ctl.Status(cs.LPC).TestLimit == nil {
			select {
			case gone <- struct{}{}:
			default:
			}
		}
	})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- ctl.Run(ctx) }()
	t.Cleanup(func() { cancel(); <-done })

	if !ctl.SetTestLimit(cs.LPC, 1000, 50*time.Millisecond) {
		t.Fatal("SetTestLimit refused")
	}
	// drain an OnChange that ran before the limit was set
	select {
	case <-gone:
	default:
	}
	select {
	case <-gone:
	case <-time.After(time.Second):
		t.Fatal("no OnChange with the test limit gone within 1s")
	}
}
