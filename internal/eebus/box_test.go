// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors. Portions derived from evcc, Copyright evcc.io (andig, naltatis, premultiply), MIT.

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

// wireLimit is the wire value of a limit of w watts: LPP limits are negative
// on the wire (notes/lpc-lpp-facts.md §2).
func wireLimit(k cs.Kind, w float64) float64 {
	if k == cs.LPP {
		return -w
	}
	return w
}

// limitSets are the limit values of the data sets _01…_05 of HL-LPC and
// HL-LPP V1.0.2 §6.11.2 in watts, for the declared ranges 0…11000 W (LPC)
// and 0…10000 W (LPP); the arithmetic is ours.
func limitSets(k cs.Kind) []float64 {
	if k == cs.LPP {
		return []float64{0, 500, 5000, 9500, 10500}
	}
	return []float64{0, 550, 5500, 10450, 11550}
}

// shape is the message shape MSG_n with the wire value of w watts.
func shape(k cs.Kind, n int, w float64) eebustest.Write {
	return eebustest.Shapes[n-1].Write(wireLimit(k, w), eebustest.DeleteEndTime)
}

// A limit write before any heartbeat is NACKed in init; after a heartbeat the
// same write is ACKed and applied. Source: notes/conformance-catalog.md §1
// (ATC_LPC_COM_NT_CSConnection_001); docs/state-machine.md verdict table;
// error number 7 with the reason (eebus-go:
// usecases/cs/lpc/usecase.go:128-131). Bite: drop the Heartbeat call in
// events.go.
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
// limit", ends init (a write was evaluated) and leaves the stored limit; then
// a negative failsafe limit is refused and a valid one taken and read back.
// Source: notes/conformance-catalog.md §1/§2; HL-LPC V1.0.2 §8.2.2 Table 25,
// §6.11.2 for the values −1000 / +1000 W; evcc: hems/eebus/events.go:191-198.
// Bite: pass the wire sign to cs unchanged for LPP; accept every configuration
// write in events.go.
func TestBox_ATC_LPC_COM_PT_CSConnection_003(t *testing.T) { testInvalidLimit(t, cs.LPC) }

// LPP namesake of TestBox_ATC_LPC_COM_PT_CSConnection_003.
func TestBox_ATC_LPP_COM_PT_CSConnection_003(t *testing.T) { testInvalidLimit(t, cs.LPP) }

func testInvalidLimit(t *testing.T, k cs.Kind) {
	t.Helper()
	for _, msg := range []int{14, 16} {
		t.Run(eebustest.Shapes[msg-1].Name, func(t *testing.T) {
			r := newRig(t, rigOptions{})
			before := r.ctl.Status(k).Stored
			res := r.box.WriteLimit(k, shape(k, msg, -1000))
			if res.ErrorNumber != 7 || res.Description != cs.ReasonInvalidLimit {
				t.Fatalf("limit write: %s, want error 7 %q", res, cs.ReasonInvalidLimit)
			}
			st := r.waitState(k, cs.UnlimitedControlled)
			if st.Stored != before {
				t.Fatalf("stored %+v, want unchanged %+v", st.Stored, before)
			}

			if res := r.box.WriteFailsafeLimit(k, -1000); res.ErrorNumber != 7 {
				t.Fatalf("failsafe limit −1000 W: %s, want error 7", res)
			}
			valid := limitSets(k)[2]
			if res := r.box.WriteFailsafeLimit(k, valid); res.TimedOut || res.ErrorNumber != 0 {
				t.Fatalf("failsafe limit %v W: %s, want error 0", valid, res)
			}
			eventually(t, 3*time.Second, "box reads the failsafe limit back", func() bool {
				v, err := r.box.ReadFailsafeLimit(k)
				return err == nil && v == valid
			})
		})
	}
}

// readBack waits until the box reads the limit active, as sent and without
// a duration.
func (r *rig) readBack(k cs.Kind, wireValue float64) {
	r.t.Helper()
	var l eebustest.Limit
	eventually(r.t, 3*time.Second, "box reads the limit back as sent", func() bool {
		var err error
		l, err = r.box.ReadLimit(k)
		return err == nil && l.HasValue && l.Value == wireValue && l.Active && !l.HasDuration
	})
}

// A limit above the range is accepted, applied and stated back as sent.
// Source: HL-LPC and HL-LPP V1.0.2 §8.2.2 Table 28; the range is a
// declaration of ours, no constraint on the wire is involved.
// Bite: deny a limit above the nominal max in approveLimits.
func TestBox_ATC_LPC_COM_PT_CSConnection_006(t *testing.T) { testLimitAboveRange(t, cs.LPC) }

// LPP namesake of TestBox_ATC_LPC_COM_PT_CSConnection_006.
func TestBox_ATC_LPP_COM_PT_CSConnection_006(t *testing.T) { testLimitAboveRange(t, cs.LPP) }

func testLimitAboveRange(t *testing.T, k cs.Kind) {
	t.Helper()
	r := newRig(t, rigOptions{})
	v := limitSets(k)[4]
	r.write(k, shape(k, 14, v))
	if st := r.waitState(k, cs.Limited); st.Effective.Value != v {
		t.Fatalf("effective %+v, want %v", st.Effective, v)
	}
	r.readBack(k, wireLimit(k, v))
}

// From unlimited/controlled every limit of the data sets is accepted and
// stated back as sent. Source: HL-LPC V1.0.2 §8.2.2 Table 29 (sets _02…_05),
// HL-LPP V1.0.2 §8.2.2 (_01…_05).
// Bite: as _006.
func TestBox_ATC_LPC_COM_PT_CSConnection_007(t *testing.T) {
	testLimitRange(t, cs.LPC, limitSets(cs.LPC)[1:])
}

// LPP namesake of TestBox_ATC_LPC_COM_PT_CSConnection_007.
func TestBox_ATC_LPP_COM_PT_CSConnection_007(t *testing.T) {
	testLimitRange(t, cs.LPP, limitSets(cs.LPP))
}

func testLimitRange(t *testing.T, k cs.Kind, values []float64) {
	t.Helper()
	r := newRig(t, rigOptions{})
	for _, v := range values {
		r.write(k, shape(k, 16, limitSets(k)[2]))
		r.waitState(k, cs.UnlimitedControlled)
		r.write(k, shape(k, 14, v))
		if st := r.waitState(k, cs.Limited); st.Effective.Value != v {
			t.Fatalf("effective %+v, want %v", st.Effective, v)
		}
		r.readBack(k, wireLimit(k, v))
	}
}

// After both sides restarted, heartbeat and a limit write are all it takes.
// The in-process half of the test id only: a power cycle of the deployed
// bridge and a box over real SHIP stays open (coverage.tsv). Source: HL-LPC
// V1.0.2 §8.2.2 Table 31. No bite of its own.
func TestBox_ATC_LPC_COM_PT_CSConnection_009(t *testing.T) { testBothRestart(t, cs.LPC) }

// LPP namesake of TestBox_ATC_LPC_COM_PT_CSConnection_009.
func TestBox_ATC_LPP_COM_PT_CSConnection_009(t *testing.T) { testBothRestart(t, cs.LPP) }

func testBothRestart(t *testing.T, k cs.Kind) {
	t.Helper()
	r := newRig(t, rigOptions{})
	r.write(k, shape(k, 14, limitSets(k)[2]))
	r.waitState(k, cs.Limited)
	r.link.Unlink()
	r.ctl.Close()

	r2 := newRig(t, rigOptions{dir: r.dir})
	r2.write(k, shape(k, 16, limitSets(k)[2]))
	r2.waitState(k, cs.UnlimitedControlled)
}

// On an empty data directory the box reads the limit deactivated and the
// declared presets. Source: HL-LPC V1.0.2 §8.2.3 Table 33.
// Bite: state other failsafe values than the preset in NewController.
func TestBox_ATC_LPC_COM_PT_CSInit_002(t *testing.T) { testPresets(t, cs.LPC, failsafeConsumption) }

// LPP namesake of TestBox_ATC_LPC_COM_PT_CSInit_002.
func TestBox_ATC_LPP_COM_PT_CSInit_002(t *testing.T) { testPresets(t, cs.LPP, 1500) }

func testPresets(t *testing.T, k cs.Kind, preset float64) {
	t.Helper()
	o := rigOptions{noBeat: true}
	if k == cs.LPP {
		o.produce = &preset
	}
	r := newRig(t, o)
	eventually(t, 3*time.Second, "box reads the presets and no active limit", func() bool {
		l, err1 := r.box.ReadLimit(k)
		v, err2 := r.box.ReadFailsafeLimit(k)
		d, err3 := r.box.ReadFailsafeDuration()
		return err1 == nil && err2 == nil && err3 == nil && !l.Active && v == preset && d == failsafeDuration
	})
	st := r.ctl.Status(k)
	if st.State != cs.Init || !st.Effective.Active || st.Effective.Value != preset {
		t.Fatalf("state %s effective %+v, want init at %v W", st.State, st.Effective, preset)
	}
}

// Without a configured failsafe feed-in limit the box reads the nominal maximum
// production, the limit the bridge then applies in init and failsafe.
// Bite: leave the preset nil in NewController; the box reads the library's 0 W.
func TestBox_FailsafeProductionDefaultsToNominalMax(t *testing.T) {
	r := newRig(t, rigOptions{noBeat: true})
	eventually(t, 3*time.Second, "box reads the nominal maximum as failsafe limit", func() bool {
		v, err := r.box.ReadFailsafeLimit(cs.LPP)
		return err == nil && v == productionNominalMax
	})
	st := r.ctl.Status(cs.LPP)
	if st.State != cs.Init || !st.Effective.Active || st.Effective.Value != productionNominalMax {
		t.Fatalf("state %s effective %+v, want init at %v W", st.State, st.Effective, productionNominalMax)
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
func TestATC_TC_SPINE_RTS_003_HeartbeatOnlyAtBindingEntity(t *testing.T) {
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
	for deadline := time.Now().Add(500 * time.Millisecond); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if r.heartbeatSubscribed(r.box, 1) {
			t.Fatal("heartbeat subscribed on the entity without the binding")
		}
	}
}

// A partial write that omits the scale is taken with the stored scale, by the
// verdict and by the machine alike. Source: EEBus SPINE Test Specification
// V1.1.0 §4.8.5 (our reading in notes/transport-ids.md §7.1); the library
// merges the number the same way (spine-go v0.8.0:
// model/collection_operations.go:115-150). Bite: drop mergeNumber in
// pendingOf.
func TestATC_TC_SPINE_RTS_005_PartialWriteWithoutScale(t *testing.T) {
	r := newRig(t, rigOptions{})
	number := func(n int64) *model.NumberType { return ptr(model.NumberType(n)) }
	r.write(cs.LPC, eebustest.Write{Active: ptr(true), Scaled: &model.ScaledNumberType{Number: number(42), Scale: ptr(model.ScaleType(2))}})
	r.waitStored(cs.LPC, predicted{4200, true, nil}, "42 × 10²")
	r.write(cs.LPC, eebustest.Write{Active: ptr(true), Scaled: &model.ScaledNumberType{Number: number(30)}})
	r.waitStored(cs.LPC, predicted{3000, true, nil}, "30 without a scale")
	if v := r.verdictAfter(1); v.Limit.Value != 3000 {
		t.Errorf("verdict on %v W, want 3000", v.Limit.Value)
	}
	if st := r.ctl.Status(cs.LPC); st.Effective.Value != 3000 {
		t.Errorf("effective %v W, want 3000", st.Effective.Value)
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

// The box reads the contractual nominal max with its value and is offered no
// device-level nominal max. Source: notes/conformance-catalog.md §1; HL-LPC
// V1.0.2 §8.2.5 Table 38; eebus-go: usecases/cs/lpc/public.go,
// characteristicType. Bite: skip SetConsumptionNominalMax /
// SetProductionNominalMax; another device type than the energy management
// system in service.go.
func TestBox_ATC_LPC_COM_PT_CSUnlCntrl_002(t *testing.T) {
	testNominalMax(t, cs.LPC, nominalMax,
		model.ElectricalConnectionCharacteristicTypeTypeContractualConsumptionNominalMax,
		model.ElectricalConnectionCharacteristicTypeTypePowerConsumptionNominalMax)
}

// LPP namesake of TestBox_ATC_LPC_COM_PT_CSUnlCntrl_002.
func TestBox_ATC_LPP_COM_PT_CSUnlCntrl_002(t *testing.T) {
	testNominalMax(t, cs.LPP, productionNominalMax,
		model.ElectricalConnectionCharacteristicTypeTypeContractualProductionNominalMax,
		model.ElectricalConnectionCharacteristicTypeTypePowerProductionNominalMax)
}

func testNominalMax(t *testing.T, k cs.Kind, want float64, contractual, device model.ElectricalConnectionCharacteristicTypeType) {
	t.Helper()
	r := newRig(t, rigOptions{noBeat: true})
	eventually(t, 3*time.Second, k.String()+" nominal max readable", func() bool {
		got, err := r.box.ReadNominalMax(k)
		return err == nil && got == want
	})
	n := 0
	for _, c := range r.box.Characteristics() {
		if c.CharacteristicType == nil {
			continue
		}
		switch *c.CharacteristicType { //nolint:exhaustive // the other types are not ours to state
		case contractual:
			n++
			if c.Value == nil || c.Value.GetValue() != want {
				t.Errorf("%s = %v, want %v", contractual, c.Value, want)
			}
		case device:
			t.Errorf("the bridge offers %s", device)
		}
	}
	if n != 1 {
		t.Errorf("%d entries of %s, want one", n, contractual)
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
// notes/conformance-catalog.md §1 (ATC_LPC_COM_PT_CSInit_003, LPP namesake).
// Bite: skip Store.Load.
func TestBox_ATC_LPC_COM_PT_CSInit_003(t *testing.T) { testFailsafeSurvivesRestart(t, cs.LPC) }

// LPP namesake of TestBox_ATC_LPC_COM_PT_CSInit_003.
func TestBox_ATC_LPP_COM_PT_CSInit_003(t *testing.T) { testFailsafeSurvivesRestart(t, cs.LPP) }

func testFailsafeSurvivesRestart(t *testing.T, k cs.Kind) {
	t.Helper()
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
	r.ctl.Close() // the stop of the daemon, which saves the last values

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
}

// A failsafe duration above 24 h is NACKed and the bridge's own value
// becomes 24 h, persisted. Source: notes/conformance-catalog.md §1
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
	eventually(t, 3*time.Second, "24 h in force", func() bool { return r.ctl.Status(cs.LPC).Duration == 24*time.Hour })
	eventually(t, 3*time.Second, "24 h persisted", func() bool { // the saver writes on its own goroutine
		w, err := failsafe.NewStore(r.dir).Load()
		return err == nil && w.DurationMinimum != nil && *w.DurationMinimum == int64((24*time.Hour)/time.Second)
	})
}

// A missing heartbeat for 120 s puts a limited use case into failsafe with the
// failsafe limit in force, and the box reads the limit deactivated without a
// duration. Source: notes/conformance-catalog.md §1
// (ATC_LPC_COM_PT_CSTransition5_001); row T4 of docs/state-machine.md. Bite:
// skip the flush in Step.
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
	eventually(t, 3*time.Second, "box reads the limit deactivated", func() bool {
		l, err := r.box.ReadLimit(cs.LPC)
		return err == nil && !l.Active
	})
	if bl, err := r.ctl.ReadLimit(cs.LPC); err != nil || bl.Active || bl.HasDuration {
		t.Fatalf("bridge stores %+v (%v), want inactive without duration", bl, err)
	}
}

// The box keeps reading the duration of a limit the bridge deactivated.
// spine-go notifies a partial update without selector with the partial
// filter only and drops the delete filter (spine-go:
// spine/feature_local.go:372-378, spine/function_data_cmd.go:46-53), so the
// subscriber keeps the old time period. Known behaviour of the library, bound to no id.
func TestBox_Finding_StatedDeactivationKeepsDuration(t *testing.T) {
	skipLibraryRace(t)
	r := newRig(t, rigOptions{})
	r.write(cs.LPC, limitWrite(cs.LPC, 6000, true, ptr(time.Hour)))
	r.waitState(cs.LPC, cs.Limited)
	r.box.Heartbeat(false)
	r.clock.Advance(cs.HeartbeatTimeout)
	r.ctl.Step(r.clock.Now())
	var l eebustest.Limit
	eventually(t, 3*time.Second, "box reads the limit deactivated", func() bool {
		var err error
		l, err = r.box.ReadLimit(cs.LPC)
		return err == nil && !l.Active
	})
	if l.HasDuration {
		finding(t, "box still reads a duration (%s) after the statement; the notify of SetConsumptionLimit carries no delete filter", l.Duration)
	}
}

// Five heartbeats of the bridge arrive with no gap above 60 s. Source:
// HL-LPC V1.0.2 §8.2.1 Table 22; spine-go: spine/heartbeat_manager.go:118-143
// (interval: timeout − 2 s).
// Bite: do not start the heartbeat — a timeout of 0 in service.go.
func TestBox_ATC_LPC_COM_PT_CSHeartbeat_001(t *testing.T) { t.Parallel(); testHeartbeatGap(t) }

// LPP namesake of TestBox_ATC_LPC_COM_PT_CSHeartbeat_001: one entity, one
// heartbeat for both use cases.
func TestBox_ATC_LPP_COM_PT_CSHeartbeat_001(t *testing.T) { t.Parallel(); testHeartbeatGap(t) }

func testHeartbeatGap(t *testing.T) {
	t.Helper()
	r := newRig(t, rigOptions{noBeat: true})
	eventually(t, 20*time.Second, "five heartbeats of the bridge", func() bool { return len(r.box.HeartbeatTimes()) >= 5 })
	times := r.box.HeartbeatTimes()
	for i := 1; i < len(times); i++ {
		if gap := times[i].Sub(times[i-1]); gap > time.Minute {
			t.Errorf("gap %s between heartbeats %d and %d", gap, i, i+1)
		}
	}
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

// Run ticks at the machine's next deadline, not only every StateInterval: a
// test limit with a 50 ms TTL is gone, and OnChange signalled, within 1 s
// although StateInterval is 1 h. Source: cs.Machine.NextDeadline. The 120 s
// rules through Run are not performable in a unit test — missing: an
// injectable cs.HeartbeatTimeout (covered in internal/cs). Bite: ignore
// NextDeadline in Run.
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
