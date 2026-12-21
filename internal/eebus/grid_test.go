// SPDX-License-Identifier: MIT
// Copyright (C) 2026 SukramJ

package eebus_test

import (
	"context"
	"log/slog"
	"math"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/enbility/eebus-go/features/client"
	spineapi "github.com/enbility/spine-go/api"
	"github.com/enbility/spine-go/model"
	"github.com/enbility/spine-go/util"

	"github.com/SukramJ/go-eebus2mqtt/internal/eebus"
	"github.com/SukramJ/go-eebus2mqtt/internal/eebus/eebustest"
	"github.com/SukramJ/go-eebus2mqtt/internal/evcc"
)

// The Monitoring Appliance tests of notes/s9-guard-spec.md §4: the fake box
// (eebustest) offers a grid connection point or a monitored unit, the
// bridge's Controller reads it through its real use cases, and the test
// asserts the snapshot Controller.Grid / Controller.MonitoredUnit.
//
// The library race of internal/eebus/rig_test.go skipLibraryRace is
// avoided as the eebustest smoke tests do: values are set before the link,
// so the first read carries them, and a test that notifies afterwards
// waits until the bridge has been quiet for a moment (settle).
//
// Every number is a value we chose; none is a specification or device value.

var (
	stError      = util.Ptr(model.MeasurementValueStateTypeError)
	stOutOfRange = util.Ptr(model.MeasurementValueStateTypeOutofrange)
	stNormal     = util.Ptr(model.MeasurementValueStateTypeNormal)
)

// invalidStates are the two states a client must discard ([MGCP-003],
// [MPC-003]; HL-MGCP §6.11.2).
var invalidStates = []*model.MeasurementValueStateType{stError, stOutOfRange}

// newGridRig is a rig whose box is linked after preset has stated its
// values, so the bridge's first read already carries them.
func newGridRig(t *testing.T, o eebustest.Options, ro rigOptions, preset func(*eebustest.Box)) *rig {
	t.Helper()
	skipLibraryRace(t)
	ro.noLink = true
	r := newRig(t, ro)
	r.box = eebustest.New(t, o)
	if preset != nil {
		preset(r.box)
	}
	r.linkBox()
	return r
}

// linkBox links the rig's box and waits until the bridge is bound to it.
func (r *rig) linkBox() {
	r.t.Helper()
	r.link = eebustest.LinkPipe(r.svc.LocalDevice(), r.svc.SKI(), r.box.Device(), r.box.SKI())
	r.t.Cleanup(r.link.Unlink)
	r.waitReady(r.box)
}

// settle waits until the bridge has signalled no change for a moment, which
// is after the library's handlers have finished the last notify.
func (r *rig) settle() {
	r.t.Helper()
	last, quiet := r.changes.Load(), time.Now()
	deadline := time.Now().Add(10 * time.Second)
	for time.Since(quiet) < 200*time.Millisecond {
		if time.Now().After(deadline) {
			r.t.Fatal("bridge never went quiet")
		}
		time.Sleep(10 * time.Millisecond)
		if n := r.changes.Load(); n != last {
			last, quiet = n, time.Now()
		}
	}
}

func near(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

// waitGrid waits until pred holds for the snapshot snap returns.
func (r *rig) waitGrid(snap func() eebus.Grid, what string, pred func(eebus.Grid) bool) eebus.Grid {
	r.t.Helper()
	var g eebus.Grid
	eventually(r.t, 5*time.Second, what, func() bool {
		g = snap()
		return pred(g)
	})
	return g
}

func validAt(key string, want float64) func(eebus.Grid) bool {
	return func(g eebus.Grid) bool { v := g[key]; return v.Valid && near(v.Value, want) }
}

// logSink collects what the bridge logs.
type logSink struct {
	mu   sync.Mutex
	recs []slog.Record
}

func (l *logSink) Enabled(context.Context, slog.Level) bool { return true }
func (l *logSink) Handle(_ context.Context, rec slog.Record) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.recs = append(l.recs, rec.Clone())
	return nil
}
func (l *logSink) WithAttrs([]slog.Attr) slog.Handler { return l }
func (l *logSink) WithGroup(string) slog.Handler      { return l }

// warnings counts the warnings of message msg that name key.
func (l *logSink) warnings(msg, key string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	n := 0
	for i := range l.recs {
		rec := &l.recs[i]
		if rec.Level != slog.LevelWarn || rec.Message != msg {
			continue
		}
		rec.Attrs(func(a slog.Attr) bool {
			if a.Key == "key" && a.Value.String() == key {
				n++
			}
			return true
		})
	}
	return n
}

// point is one value of the fake box and the raw key it ends up under.
type point struct {
	key string
	val float64
	set func(b *eebustest.Box, v float64, st *model.MeasurementValueStateType)
}

func gridPoint(m eebustest.GridMeasurement, key string, val float64) point {
	return point{key, val, func(b *eebustest.Box, v float64, st *model.MeasurementValueStateType) {
		b.SetGrid(m, v, t0, st)
	}}
}

func monitoredPoint(m eebustest.MonitoredMeasurement, key string, val float64) point {
	return point{key, val, func(b *eebustest.Box, v float64, st *model.MeasurementValueStateType) {
		b.SetMonitored(m, v, t0, st)
	}}
}

// side is the grid connection point or the monitored unit of the box.
type side struct {
	opts eebustest.Options
	snap func(*rig) eebus.Grid
}

var (
	mgcpSide = side{
		opts: eebustest.Options{Grid: &eebustest.GridOptions{}},
		snap: func(r *rig) eebus.Grid { return r.ctl.Grid() },
	}
	mpcSide = side{
		opts: eebustest.Options{Monitored: &eebustest.MonitoredOptions{}},
		snap: func(r *rig) eebus.Grid { return r.ctl.MonitoredUnit() },
	}
)

// group is the points of one scenario; one of them is under test.
type group []point

// pt: every point of the group valid, the tested one carrying the value as
// sent; signed groups run twice, with the tested value consumed (positive)
// and produced (negative), as HL-MGCP §6.11.4 states for c/p.
func (s side) pt(g group, tested int, signed bool) func(*testing.T) {
	return func(t *testing.T) { //nolint:thelper // a subtest body, not a helper
		signs := []float64{1}
		if signed {
			signs = []float64{1, -1}
		}
		for _, sign := range signs {
			want := make(map[string]float64, len(g))
			r := newGridRig(t, s.opts, rigOptions{}, func(b *eebustest.Box) {
				for i, p := range g {
					v := p.val
					if i == tested {
						v *= sign
					}
					want[p.key] = v
					p.set(b, v, nil)
				}
			})
			snap := func() eebus.Grid { return s.snap(r) }
			got := r.waitGrid(snap, "all values of the group", func(gr eebus.Grid) bool {
				for k, v := range want {
					if !validAt(k, v)(gr) {
						return false
					}
				}
				return true
			})
			for k, v := range want {
				if !got[k].Offered || !near(got[k].Value, v) {
					t.Errorf("sign %+.0f: %s = %+v, want %v", sign, k, got[k], v)
				}
			}
		}
	}
}

// nt: the tested point carries each invalid state; it is not taken over,
// while its neighbours in the group (D5, one phase hides only itself) and a
// witness of another scenario are.
func (s side) nt(g group, tested int, witness point, bothSigns bool) func(*testing.T) {
	return func(t *testing.T) { //nolint:thelper // a subtest body, not a helper
		signs := []float64{1}
		if bothSigns {
			signs = []float64{1, -1}
		}
		for _, st := range invalidStates {
			for _, sign := range signs {
				r := newGridRig(t, s.opts, rigOptions{}, func(b *eebustest.Box) {
					for i, p := range g {
						if i == tested {
							p.set(b, p.val*sign, st)
						} else {
							p.set(b, p.val, nil)
						}
					}
					witness.set(b, witness.val, nil)
				})
				snap := func() eebus.Grid { return s.snap(r) }
				r.waitGrid(snap, "the witness", func(gr eebus.Grid) bool {
					for i, p := range g {
						if i != tested && !validAt(p.key, p.val)(gr) {
							return false
						}
					}
					return validAt(witness.key, witness.val)(gr)
				})
				r.settle()
				v := snap()[g[tested].key]
				if !v.Offered || v.Valid {
					t.Errorf("state %s, sign %+.0f: %s = %+v, want offered and not valid", *st, sign, g[tested].key, v)
				}
			}
		}
	}
}

// atcCase is one subtest named after the specification's test id.
type atcCase struct {
	id  string
	run func(*testing.T)
}

func runATC(t *testing.T, cases []atcCase) {
	t.Helper()
	for _, c := range cases {
		t.Run(c.id, func(t *testing.T) {
			t.Parallel()
			c.run(t)
		})
	}
}

// ptNT adds the PT/NT pair of one tested point; ids are the PT id and the
// NT id.
func (s side) ptNT(g group, tested int, signed bool, witness point, ptID, ntID string, bothSigns bool) []atcCase {
	return []atcCase{
		{ptID, s.pt(g, tested, signed)},
		{ntID, s.nt(g, tested, witness, bothSigns)},
	}
}

var (
	mgcpPower     = group{gridPoint(eebustest.GridPower, "power", 4200)}
	mgcpFeedIn    = group{gridPoint(eebustest.GridEnergyFeedIn, "energy_feed_in", -3250)}
	mgcpConsumed  = group{gridPoint(eebustest.GridEnergyConsumed, "energy_consumed", 12500)}
	mgcpFrequency = group{gridPoint(eebustest.GridFrequency, "frequency", 50.02)}
	mgcpCurrents  = group{
		gridPoint(eebustest.GridCurrentA, "current_l1", 6.1),
		gridPoint(eebustest.GridCurrentB, "current_l2", 6.2),
		gridPoint(eebustest.GridCurrentC, "current_l3", 6.3),
	}
	mgcpVoltages = group{
		gridPoint(eebustest.GridVoltageA, "voltage_l1", 231),
		gridPoint(eebustest.GridVoltageB, "voltage_l2", 232),
		gridPoint(eebustest.GridVoltageC, "voltage_l3", 233),
		gridPoint(eebustest.GridVoltageAB, "voltage_l1_l2", 401),
		gridPoint(eebustest.GridVoltageBC, "voltage_l2_l3", 402),
		gridPoint(eebustest.GridVoltageCA, "voltage_l3_l1", 403),
	}

	mpcPower     = group{monitoredPoint(eebustest.MonitoredPower, "power", 3000)}
	mpcConsumed  = group{monitoredPoint(eebustest.MonitoredEnergyConsumed, "energy_consumed", 8000)}
	mpcProduced  = group{monitoredPoint(eebustest.MonitoredEnergyProduced, "energy_produced", -500)}
	mpcFrequency = group{monitoredPoint(eebustest.MonitoredFrequency, "frequency", 49.98)}
	mpcPhasePow  = group{
		monitoredPoint(eebustest.MonitoredPowerA, "power_l1", 1000),
		monitoredPoint(eebustest.MonitoredPowerB, "power_l2", 1100),
		monitoredPoint(eebustest.MonitoredPowerC, "power_l3", 900),
	}
	mpcCurrents = group{
		monitoredPoint(eebustest.MonitoredCurrentA, "current_l1", 4.1),
		monitoredPoint(eebustest.MonitoredCurrentB, "current_l2", 4.2),
		monitoredPoint(eebustest.MonitoredCurrentC, "current_l3", 4.3),
	}
	mpcVoltages = group{
		monitoredPoint(eebustest.MonitoredVoltageA, "voltage_l1", 230),
		monitoredPoint(eebustest.MonitoredVoltageB, "voltage_l2", 231),
		monitoredPoint(eebustest.MonitoredVoltageC, "voltage_l3", 232),
		monitoredPoint(eebustest.MonitoredVoltageAB, "voltage_l1_l2", 400),
		monitoredPoint(eebustest.MonitoredVoltageBC, "voltage_l2_l3", 401),
		monitoredPoint(eebustest.MonitoredVoltageCA, "voltage_l3_l1", 402),
	}
)

// phaseCases builds the PT/NT pairs of a group of three or six points: the
// catalog numbers the PT of point i 2i+1 and its NT 2i+2.
func (s side) phaseCases(prefix, name string, g group, witness point, signed bool) []atcCase {
	out := make([]atcCase, 0, 2*len(g))
	for i := range g {
		out = append(out, s.ptNT(g, i, signed, witness,
			prefix+"_PT_"+name+"_"+threeDigits(2*i+1),
			prefix+"_NT_"+name+"_"+threeDigits(2*i+2), false)...)
	}
	return out
}

func threeDigits(n int) string {
	d := []byte{'0', '0', '0'}
	for i := 2; i >= 0 && n > 0; i-- {
		d[i] = byte('0' + n%10)
		n /= 10
	}
	return string(d)
}

// subscribedAtBox reports whether the bridge holds a subscription on the
// Measurement server of e at the box.
func subscribedAtBox(r *rig, e spineapi.EntityLocalInterface) bool {
	f := e.FeatureOfTypeAndRole(model.FeatureTypeTypeMeasurement, model.RoleTypeServer)
	if f == nil {
		return false
	}
	subs := r.box.Device().SubscriptionManager().SubscriptionsForFeatureAddress(*f.Address())
	bridge := r.svc.LocalDevice().Address()
	for _, s := range subs {
		if s.ClientAddress != nil && s.ClientAddress.Device != nil && bridge != nil && *s.ClientAddress.Device == *bridge {
			return true
		}
	}
	return false
}

// announcedAtBox reports whether the box has learned that the bridge
// supports the use case as Monitoring Appliance.
func announcedAtBox(r *rig, name model.UseCaseNameType) bool {
	dev := r.box.Device().RemoteDeviceForSki(r.svc.SKI())
	if dev == nil {
		return false
	}
	for _, uc := range dev.UseCases() {
		if uc.Actor == nil || *uc.Actor != model.UseCaseActorTypeMonitoringAppliance {
			continue
		}
		for _, sup := range uc.UseCaseSupport {
			if sup.UseCaseName != nil && *sup.UseCaseName == name {
				return true
			}
		}
	}
	return false
}

// notification: the bridge announces the use case as Monitoring Appliance,
// subscribes to the Measurement server and takes five changes of the total
// power over, one snapshot each.
func (s side) notification(entity func(*eebustest.Box) spineapi.EntityLocalInterface, name model.UseCaseNameType, p point) func(*testing.T) {
	return func(t *testing.T) { //nolint:thelper // a subtest body, not a helper
		r := newGridRig(t, s.opts, rigOptions{}, func(b *eebustest.Box) { p.set(b, 100, nil) })
		snap := func() eebus.Grid { return s.snap(r) }
		r.waitGrid(snap, "first value", validAt(p.key, 100))
		eventually(t, 5*time.Second, "use case announced to the box", func() bool { return announcedAtBox(r, name) })
		eventually(t, 5*time.Second, "subscription at the box", func() bool { return subscribedAtBox(r, entity(r.box)) })
		for i := 1; i <= 5; i++ {
			r.settle()
			want := 100 + 1000*float64(i)
			p.set(r.box, want, nil)
			r.waitGrid(snap, "change "+threeDigits(i), validAt(p.key, want))
		}
	}
}

func mgcpCases() []atcCase {
	s := mgcpSide
	freq, power := mgcpFrequency[0], mgcpPower[0]
	cases := make([]atcCase, 0, 28)
	cases = append(cases,
		atcCase{"ATC_MGCP_COM_PT_MANotification_001", s.notification((*eebustest.Box).GridEntity, model.UseCaseNameTypeMonitoringOfGridConnectionPoint, power)},
		atcCase{"ATC_MGCP_SCE1_PT_MAPowerLimitFactor_001", factorTaken},
	)
	cases = append(cases, s.ptNT(mgcpPower, 0, true, freq,
		"ATC_MGCP_SCE2_PT_MATotalActivePower_001", "ATC_MGCP_SCE2_NT_MATotalActivePower_002", true)...)
	cases = append(cases, s.ptNT(mgcpFeedIn, 0, false, freq,
		"ATC_MGCP_SCE3_PT_MATotalFeedInEnergy_001", "ATC_MGCP_SCE3_NT_MATotalFeedInEnergy_002", false)...)
	cases = append(cases, s.ptNT(mgcpConsumed, 0, false, freq,
		"ATC_MGCP_SCE4_PT_MATotalConsumedEnergy_001", "ATC_MGCP_SCE4_NT_MATotalConsumedEnergy_002", false)...)
	cases = append(cases, s.phaseCases("ATC_MGCP_SCE5", "MAActiveACCurrent", mgcpCurrents, freq, true)...)
	cases = append(cases, s.phaseCases("ATC_MGCP_SCE6", "MAACVoltage", mgcpVoltages, freq, false)...)
	cases = append(cases, s.ptNT(mgcpFrequency, 0, false, power,
		"ATC_MGCP_SCE7_PT_MAFrequency_001", "ATC_MGCP_SCE7_NT_MAFrequency_002", false)...)
	return cases
}

func mpcCases() []atcCase {
	s := mpcSide
	freq, power := mpcFrequency[0], mpcPower[0]
	cases := make([]atcCase, 0, 33)
	cases = append(cases, atcCase{"ATC_MPC_COM_PT_MANotification_001", s.notification((*eebustest.Box).MonitoredEntity, model.UseCaseNameTypeMonitoringOfPowerConsumption, power)})
	cases = append(cases, s.ptNT(mpcPower, 0, true, freq,
		"ATC_MPC_SCE1_PT_MATotalActivePower_001", "ATC_MPC_SCE1_NT_MATotalActivePower_002", true)...)
	cases = append(cases, s.phaseCases("ATC_MPC_SCE1", "MAPhaseActivePower", mpcPhasePow, freq, true)...)
	cases = append(cases, s.ptNT(mpcConsumed, 0, false, freq,
		"ATC_MPC_SCE2_PT_MATotalConsumedEnergy_001", "ATC_MPC_SCE2_NT_MATotalConsumedEnergy_002", false)...)
	cases = append(cases, s.ptNT(mpcProduced, 0, false, freq,
		"ATC_MPC_SCE2_PT_MATotalProducedEnergy_001", "ATC_MPC_SCE2_NT_MATotalProducedEnergy_002", false)...)
	cases = append(cases, s.phaseCases("ATC_MPC_SCE3", "MAActiveACCurrent", mpcCurrents, freq, true)...)
	cases = append(cases, s.phaseCases("ATC_MPC_SCE4", "MAACVoltage", mpcVoltages, freq, false)...)
	cases = append(cases, s.ptNT(mpcFrequency, 0, false, power,
		"ATC_MPC_SCE5_PT_MAFrequency_001", "ATC_MPC_SCE5_NT_MAFrequency_002", false)...)
	return cases
}

func TestATC_MGCP_MA(t *testing.T) {
	t.Parallel()
	runATC(t, mgcpCases())
}

func TestATC_MPC_MA(t *testing.T) {
	t.Parallel()
	runATC(t, mpcCases())
}

// factorTaken: the PV feed-in limitation factor (scenario 1) is taken over
// from the first read and from a later change.
func factorTaken(t *testing.T) { //nolint:thelper // a subtest body, not a helper
	r := newGridRig(t, mgcpSide.opts, rigOptions{}, func(b *eebustest.Box) {
		b.SetGridLimitationFactor(70)
		b.SetGrid(eebustest.GridFrequency, 50.02, t0, nil)
	})
	snap := func() eebus.Grid { return r.ctl.Grid() }
	r.waitGrid(snap, "factor 70", validAt("power_limitation_factor", 70))
	r.settle()
	r.box.SetGridLimitationFactor(55)
	r.waitGrid(snap, "factor 55", validAt("power_limitation_factor", 55))
}

// TestATC_Coverage: the subtests of the two catalog tests are exactly the
// ids of notes/conformance-catalog.md §3 and §4 — the Notification test and
// 27 and 32 scenario tests — so the conformance gate of S11 finds each one.
// The lists below are transcribed from the catalog, not derived from the
// builders. The Polling tests do not apply (notes/s9-guard-spec.md §5). The
// 18 ids of the grid connection point as device under test are listed in
// package coordinator's TestATC_Coverage, next to TestATC_MGCP_GCP, which runs
// them through the MQTT input (notes/s9b-guard-spec.md §8).
func TestATC_Coverage(t *testing.T) {
	t.Parallel()
	wantMGCP := []string{
		"ATC_MGCP_COM_PT_MANotification_001",
		"ATC_MGCP_SCE1_PT_MAPowerLimitFactor_001",
		"ATC_MGCP_SCE2_PT_MATotalActivePower_001", "ATC_MGCP_SCE2_NT_MATotalActivePower_002",
		"ATC_MGCP_SCE3_PT_MATotalFeedInEnergy_001", "ATC_MGCP_SCE3_NT_MATotalFeedInEnergy_002",
		"ATC_MGCP_SCE4_PT_MATotalConsumedEnergy_001", "ATC_MGCP_SCE4_NT_MATotalConsumedEnergy_002",
		"ATC_MGCP_SCE5_PT_MAActiveACCurrent_001", "ATC_MGCP_SCE5_PT_MAActiveACCurrent_003", "ATC_MGCP_SCE5_PT_MAActiveACCurrent_005",
		"ATC_MGCP_SCE5_NT_MAActiveACCurrent_002", "ATC_MGCP_SCE5_NT_MAActiveACCurrent_004", "ATC_MGCP_SCE5_NT_MAActiveACCurrent_006",
		"ATC_MGCP_SCE6_PT_MAACVoltage_001", "ATC_MGCP_SCE6_PT_MAACVoltage_003", "ATC_MGCP_SCE6_PT_MAACVoltage_005",
		"ATC_MGCP_SCE6_PT_MAACVoltage_007", "ATC_MGCP_SCE6_PT_MAACVoltage_009", "ATC_MGCP_SCE6_PT_MAACVoltage_011",
		"ATC_MGCP_SCE6_NT_MAACVoltage_002", "ATC_MGCP_SCE6_NT_MAACVoltage_004", "ATC_MGCP_SCE6_NT_MAACVoltage_006",
		"ATC_MGCP_SCE6_NT_MAACVoltage_008", "ATC_MGCP_SCE6_NT_MAACVoltage_010", "ATC_MGCP_SCE6_NT_MAACVoltage_012",
		"ATC_MGCP_SCE7_PT_MAFrequency_001", "ATC_MGCP_SCE7_NT_MAFrequency_002",
	}
	wantMPC := []string{
		"ATC_MPC_COM_PT_MANotification_001",
		"ATC_MPC_SCE1_PT_MATotalActivePower_001", "ATC_MPC_SCE1_NT_MATotalActivePower_002",
		"ATC_MPC_SCE1_PT_MAPhaseActivePower_001", "ATC_MPC_SCE1_PT_MAPhaseActivePower_003", "ATC_MPC_SCE1_PT_MAPhaseActivePower_005",
		"ATC_MPC_SCE1_NT_MAPhaseActivePower_002", "ATC_MPC_SCE1_NT_MAPhaseActivePower_004", "ATC_MPC_SCE1_NT_MAPhaseActivePower_006",
		"ATC_MPC_SCE2_PT_MATotalConsumedEnergy_001", "ATC_MPC_SCE2_NT_MATotalConsumedEnergy_002",
		"ATC_MPC_SCE2_PT_MATotalProducedEnergy_001", "ATC_MPC_SCE2_NT_MATotalProducedEnergy_002",
		"ATC_MPC_SCE3_PT_MAActiveACCurrent_001", "ATC_MPC_SCE3_PT_MAActiveACCurrent_003", "ATC_MPC_SCE3_PT_MAActiveACCurrent_005",
		"ATC_MPC_SCE3_NT_MAActiveACCurrent_002", "ATC_MPC_SCE3_NT_MAActiveACCurrent_004", "ATC_MPC_SCE3_NT_MAActiveACCurrent_006",
		"ATC_MPC_SCE4_PT_MAACVoltage_001", "ATC_MPC_SCE4_PT_MAACVoltage_003", "ATC_MPC_SCE4_PT_MAACVoltage_005",
		"ATC_MPC_SCE4_PT_MAACVoltage_007", "ATC_MPC_SCE4_PT_MAACVoltage_009", "ATC_MPC_SCE4_PT_MAACVoltage_011",
		"ATC_MPC_SCE4_NT_MAACVoltage_002", "ATC_MPC_SCE4_NT_MAACVoltage_004", "ATC_MPC_SCE4_NT_MAACVoltage_006",
		"ATC_MPC_SCE4_NT_MAACVoltage_008", "ATC_MPC_SCE4_NT_MAACVoltage_010", "ATC_MPC_SCE4_NT_MAACVoltage_012",
		"ATC_MPC_SCE5_PT_MAFrequency_001", "ATC_MPC_SCE5_NT_MAFrequency_002",
	}
	// 27 and 32 scenario ids, plus the Notification test of each
	if len(wantMGCP) != 27+1 || len(wantMPC) != 32+1 {
		t.Fatalf("catalog lists %d MGCP and %d MPC ids, want 27+1 and 32+1", len(wantMGCP), len(wantMPC))
	}
	ids := func(cases []atcCase) []string {
		out := make([]string, len(cases))
		for i, c := range cases {
			out[i] = c.id
		}
		slices.Sort(out)
		return out
	}
	for name, p := range map[string]struct{ got, want []string }{
		"TestATC_MGCP_MA": {ids(mgcpCases()), wantMGCP},
		"TestATC_MPC_MA":  {ids(mpcCases()), wantMPC},
	} {
		slices.Sort(p.want)
		if !slices.Equal(p.got, p.want) {
			t.Errorf("%s subtests differ from the catalog:\n got  %v\n want %v", name, p.got, p.want)
		}
	}
}

// TestGrid_EnergyUnit: the consumed energy with the unit Wh is taken over
// and becomes evcc's energy in kWh; the same description rewritten to kWh,
// then to no unit, is not offered and warns once.
func TestGrid_EnergyUnit(t *testing.T) {
	t.Parallel()
	sink := &logSink{}
	r := newGridRig(t, mgcpSide.opts, rigOptions{log: slog.New(sink)}, func(b *eebustest.Box) {
		b.SetGrid(eebustest.GridEnergyConsumed, 12500, t0, nil)
		b.SetGrid(eebustest.GridFrequency, 50.02, t0, nil)
	})
	snap := func() eebus.Grid { return r.ctl.Grid() }
	g := r.waitGrid(snap, "energy in Wh", validAt("energy_consumed", 12500))
	valid := map[string]float64{}
	for k, v := range g {
		if v.Valid {
			valid[k] = v.Value
		}
	}
	if got := evcc.Grid(valid)["energy"]; !near(got, 12.5) {
		t.Errorf("evcc energy = %v, want 12.5", got)
	}

	r.settle()
	kWh := model.UnitOfMeasurementType("kWh")
	r.box.SetGridUnit(eebustest.GridEnergyConsumed, &kWh)
	r.waitGrid(snap, "kWh not offered", func(g eebus.Grid) bool { _, ok := g["energy_consumed"]; return !ok })
	r.settle()
	r.box.SetGridUnit(eebustest.GridEnergyConsumed, nil)
	r.settle()
	if v, ok := snap()["energy_consumed"]; ok {
		t.Errorf("energy_consumed without a unit = %+v, want not offered", v)
	}
	if v := snap()["frequency"]; !v.Valid {
		t.Errorf("frequency = %+v, want still valid", v)
	}
	if n := sink.warnings("eebus.grid_unit", "energy_consumed"); n != 1 {
		t.Errorf("unit warnings for energy_consumed = %d, want 1", n)
	}
}

// TestGrid_InvalidPublishesNothing: a value that turns invalid leaves the
// snapshot as offered but not valid, and an explicit normal state makes it
// valid again.
func TestGrid_InvalidPublishesNothing(t *testing.T) {
	t.Parallel()
	r := newGridRig(t, mgcpSide.opts, rigOptions{}, func(b *eebustest.Box) {
		b.SetGrid(eebustest.GridPower, 4200, t0, nil)
		b.SetGrid(eebustest.GridFrequency, 50.02, t0, nil)
	})
	snap := func() eebus.Grid { return r.ctl.Grid() }
	r.waitGrid(snap, "power valid", validAt("power", 4200))
	r.settle()
	r.box.UpdateGrid(
		eebustest.GridValue{Measurement: eebustest.GridPower, Value: 4300, Timestamp: t0, State: stError},
		eebustest.GridValue{Measurement: eebustest.GridFrequency, Value: 50.01, Timestamp: t0},
	)
	r.waitGrid(snap, "frequency changed", validAt("frequency", 50.01))
	r.settle()
	if v := snap()["power"]; !v.Offered || v.Valid {
		t.Fatalf("power after error = %+v, want offered and not valid", v)
	}
	r.box.UpdateGrid(
		eebustest.GridValue{Measurement: eebustest.GridPower, Value: 4400, Timestamp: t0, State: stNormal},
		eebustest.GridValue{Measurement: eebustest.GridFrequency, Value: 50.0, Timestamp: t0},
	)
	r.waitGrid(snap, "power valid again", validAt("power", 4400))
}

// gridItem is the bridge's stored data item of the box's measurement m.
func gridItem(r *rig, m eebustest.GridMeasurement) (model.MeasurementDataType, bool) {
	dev := r.svc.LocalDevice().RemoteDeviceForSki(r.box.SKI())
	if dev == nil {
		return model.MeasurementDataType{}, false
	}
	for _, e := range dev.Entities() {
		if e.EntityType() != model.EntityTypeTypeGridConnectionPointOfPremises {
			continue
		}
		mc, err := client.NewMeasurement(r.svc.Entity(), e)
		if err != nil {
			return model.MeasurementDataType{}, false
		}
		d, err := mc.GetDataForId(r.box.GridMeasurementID(m))
		if err != nil || d == nil {
			return model.MeasurementDataType{}, false
		}
		return *d, true
	}
	return model.MeasurementDataType{}, false
}

// TestGrid_ValueOnlyNotifyAfterError: after an `error`, a notify whose item
// has no valueState element. Measured first: the stored item at the bridge
// keeps the state error (the fixture author measured the same), so the
// value stays not valid. Source: notes/lpc-lpp-facts.md §1 (SPINE IG §3.3).
func TestGrid_ValueOnlyNotifyAfterError(t *testing.T) {
	t.Parallel()
	r := newGridRig(t, mgcpSide.opts, rigOptions{}, func(b *eebustest.Box) {
		b.UpdateGrid(
			eebustest.GridValue{Measurement: eebustest.GridPower, Value: 4200, Timestamp: t0, State: stError},
			eebustest.GridValue{Measurement: eebustest.GridFrequency, Value: 50.02, Timestamp: t0},
		)
	})
	snap := func() eebus.Grid { return r.ctl.Grid() }
	r.waitGrid(snap, "power offered and frequency valid", func(g eebus.Grid) bool {
		return g["power"].Offered && validAt("frequency", 50.02)(g)
	})
	r.settle()
	if v := snap()["power"]; v.Valid {
		t.Fatalf("power with state error = %+v, want not valid", v)
	}

	r.box.NotifyGridValueOnly(eebustest.GridPower, 4300, t0.Add(time.Second))
	eventually(t, 5*time.Second, "the value-only item at the bridge", func() bool {
		d, ok := gridItem(r, eebustest.GridPower)
		return ok && d.Value != nil && near(d.Value.GetValue(), 4300)
	})
	r.settle()
	d, _ := gridItem(r, eebustest.GridPower)
	state := "absent"
	if d.ValueState != nil {
		state = string(*d.ValueState)
	}
	t.Logf("measured: after a value-only notify the stored valueState at the bridge is %s", state)
	if d.ValueState == nil || *d.ValueState != model.MeasurementValueStateTypeError {
		t.Errorf("stored valueState = %s, want error (the measured behaviour)", state)
	}
	if v := snap()["power"]; v.Valid {
		t.Errorf("power after a value-only notify = %+v, want not valid", v)
	}
}

// TestGrid_OtherUnitNotPublished: a power description with the unit VA, or
// without one, is not offered (D4) and warns once; the other values stay.
func TestGrid_OtherUnitNotPublished(t *testing.T) {
	t.Parallel()
	for name, unit := range map[string]*model.UnitOfMeasurementType{
		"VA":   util.Ptr(model.UnitOfMeasurementTypeVA),
		"none": nil,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			sink := &logSink{}
			r := newGridRig(t, mgcpSide.opts, rigOptions{log: slog.New(sink)}, func(b *eebustest.Box) {
				b.SetGrid(eebustest.GridPower, 4200, t0, nil)
				b.SetGrid(eebustest.GridFrequency, 50.02, t0, nil)
				b.SetGridUnit(eebustest.GridPower, unit)
			})
			snap := func() eebus.Grid { return r.ctl.Grid() }
			r.waitGrid(snap, "frequency", validAt("frequency", 50.02))
			r.settle()
			if v, ok := snap()["power"]; ok {
				t.Errorf("power with unit %s = %+v, want not offered", name, v)
			}
			if n := sink.warnings("eebus.grid_unit", "power"); n != 1 {
				t.Errorf("unit warnings for power = %d, want 1", n)
			}
		})
	}
}

// TestGrid_DirectionProduce: a connection that states positiveEnergyDirection
// produce yields no power and no currents; voltages and frequency carry no
// direction and stay.
func TestGrid_DirectionProduce(t *testing.T) {
	t.Parallel()
	r := newGridRig(t, mgcpSide.opts, rigOptions{}, func(b *eebustest.Box) {
		b.UpdateGrid(
			eebustest.GridValue{Measurement: eebustest.GridPower, Value: 4200, Timestamp: t0},
			eebustest.GridValue{Measurement: eebustest.GridCurrentA, Value: 6.1, Timestamp: t0},
			eebustest.GridValue{Measurement: eebustest.GridVoltageA, Value: 231, Timestamp: t0},
			eebustest.GridValue{Measurement: eebustest.GridFrequency, Value: 50.02, Timestamp: t0},
		)
		b.SetGridEnergyDirection(model.EnergyDirectionTypeProduce)
	})
	snap := func() eebus.Grid { return r.ctl.Grid() }
	r.waitGrid(snap, "voltage and frequency", func(g eebus.Grid) bool {
		return validAt("voltage_l1", 231)(g) && validAt("frequency", 50.02)(g)
	})
	r.settle()
	for k := range snap() {
		if k == "power" || k == "current_l1" || k == "current_l2" || k == "current_l3" {
			t.Errorf("key %s offered with direction produce", k)
		}
	}
}

// TestGrid_PartialPhases: a box that connects phase a only has current_l1
// and voltage_l1; no other phase key exists and nothing is padded with 0.
func TestGrid_PartialPhases(t *testing.T) {
	t.Parallel()
	a := []model.ElectricalConnectionPhaseNameType{model.ElectricalConnectionPhaseNameTypeA}
	o := eebustest.Options{Grid: &eebustest.GridOptions{Currents: a, Voltages: a, NoLimitationFactor: true}}
	r := newGridRig(t, o, rigOptions{}, func(b *eebustest.Box) {
		b.UpdateGrid(
			eebustest.GridValue{Measurement: eebustest.GridCurrentA, Value: 6.1, Timestamp: t0},
			eebustest.GridValue{Measurement: eebustest.GridVoltageA, Value: 231, Timestamp: t0},
			eebustest.GridValue{Measurement: eebustest.GridFrequency, Value: 50.02, Timestamp: t0},
		)
	})
	snap := func() eebus.Grid { return r.ctl.Grid() }
	r.waitGrid(snap, "phase a", func(g eebus.Grid) bool {
		return validAt("current_l1", 6.1)(g) && validAt("voltage_l1", 231)(g)
	})
	r.settle()
	for k := range snap() {
		switch k {
		case "power", "energy_consumed", "energy_feed_in", "frequency", "current_l1", "voltage_l1":
		default:
			t.Errorf("unexpected key %s in the snapshot of a one-phase box", k)
		}
	}
}

// TestGrid_NoMGCP: a box without a grid connection point, and a box whose
// guard entity is of type CEM without any measurement, leave the snapshots
// empty.
func TestGrid_NoMGCP(t *testing.T) {
	t.Parallel()
	for name, o := range map[string]eebustest.Options{
		"no grid connection point": {},
		"CEM without measurement":  {EntityType: model.EntityTypeTypeCEM},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newGridRig(t, o, rigOptions{}, nil)
			eventually(t, 5*time.Second, "box known", func() bool { return r.ctl.Box().SKI == r.box.SKI() })
			r.settle()
			if g := r.ctl.Grid(); len(g) != 0 {
				t.Errorf("Grid() = %+v, want empty", g)
			}
			if g := r.ctl.MonitoredUnit(); len(g) != 0 {
				t.Errorf("MonitoredUnit() = %+v, want empty", g)
			}
		})
	}
}

// TestGrid_Disconnect: the values, then the link is removed — the snapshot
// is empty — and linked again — the values are back.
func TestGrid_Disconnect(t *testing.T) {
	t.Parallel()
	r := newGridRig(t, mgcpSide.opts, rigOptions{}, func(b *eebustest.Box) {
		b.SetGrid(eebustest.GridPower, 4200, t0, nil)
		b.SetGrid(eebustest.GridFrequency, 50.02, t0, nil)
	})
	snap := func() eebus.Grid { return r.ctl.Grid() }
	r.waitGrid(snap, "values", validAt("power", 4200))

	r.link.Unlink()
	eventually(t, 5*time.Second, "the box known but disconnected", func() bool {
		b := r.ctl.Box()
		return !b.Connected && b.SKI == r.box.SKI()
	})
	r.waitGrid(snap, "snapshot empty after the unlink", func(g eebus.Grid) bool { return len(g) == 0 })
	b := r.ctl.Box()
	t.Logf("box after the unlink: %+v", b)
	if b.Connected {
		t.Errorf("box = %+v, want not connected after the unlink", b)
	}

	r.linkBox()
	r.waitGrid(snap, "values after the relink", func(g eebus.Grid) bool {
		return validAt("power", 4200)(g) && validAt("frequency", 50.02)(g)
	})
}
