// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package eebustest_test

import (
	"errors"
	"maps"
	"math"
	"sync"
	"testing"
	"time"

	eebusapi "github.com/enbility/eebus-go/api"
	"github.com/enbility/eebus-go/features/client"
	"github.com/enbility/eebus-go/service"
	mamgcp "github.com/enbility/eebus-go/usecases/ma/mgcp"
	mampc "github.com/enbility/eebus-go/usecases/ma/mpc"
	shipapi "github.com/enbility/ship-go/api"
	"github.com/enbility/ship-go/cert"
	spineapi "github.com/enbility/spine-go/api"
	"github.com/enbility/spine-go/model"
	"github.com/enbility/spine-go/util"

	"github.com/SukramJ/go-eebus2mqtt/internal/eebus"
	"github.com/SukramJ/go-eebus2mqtt/internal/eebus/eebustest"
)

// Smoke tests of the grid options: what the fake sets arrives at a plain
// eebus-go Monitoring Appliance (usecases/ma/mgcp, ma/mpc) on the other
// end of LinkPipe. Every number is test data we chose.
//
// The library race of SkipLibraryRace hits the
// MA too: it stores a reply's object and hands the same object to its
// asynchronous handler (spine-go: spine/feature_local.go:818,
// spine/events.go:108), and the next partial notify rewrites it in place
// while ma/mgcp's handler still reads it (eebus-go:
// usecases/ma/mgcp/events.go:128-166). The use cases
// race among themselves as well, so the tests skip under -race; without it
// they keep the order that avoids a torn value: values are set before the link, so the first read carries
// them, and before each further notify the test waits for the MA's
// DataUpdateFrequency event, the last read of the handler (:161-165).

type ma struct {
	t      *testing.T
	svc    *service.Service
	ski    string
	entity spineapi.EntityLocalInterface
	mgcp   *mamgcp.MGCP
	mpc    *mampc.MPC

	mu     sync.Mutex
	events map[eebusapi.EventType]int
}

func (m *ma) onEvent(_ string, _ spineapi.DeviceRemoteInterface, _ spineapi.EntityRemoteInterface, ev eebusapi.EventType) {
	m.mu.Lock()
	m.events[ev]++
	m.mu.Unlock()
}

// settled waits until the MA's MGCP handler has finished n measurement
// payloads that carry the frequency.
func (m *ma) settled(n int) {
	m.t.Helper()
	eventually(m.t, "MA handler settled", func() bool {
		m.mu.Lock()
		defer m.mu.Unlock()
		return m.events[mamgcp.DataUpdateFrequency] >= n
	})
}

// newMA is a plain eebus-go service with one CEM entity running the MA
// side of MGCP and MPC, linked to box.
func newMA(t *testing.T, box *eebustest.Box) *ma {
	t.Helper()
	eebustest.SkipLibraryRace(t)
	c, err := cert.CreateCertificate("Demo", "Demo", "DE", "Demo-MA-01")
	if err != nil {
		t.Fatal(err)
	}
	ski, err := eebus.SKI(c)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := eebusapi.NewConfiguration(
		"Demo", "Demo", "MA", ski[:8],
		[]shipapi.DeviceCategoryType{shipapi.DeviceCategoryTypeEnergyManagementSystem},
		model.DeviceTypeTypeEnergyManagementSystem,
		[]model.EntityTypeType{model.EntityTypeTypeCEM},
		eebus.DefaultPort, c, 60*time.Second, nil, nil,
	)
	if err != nil {
		t.Fatal(err)
	}
	cfg.SetAlternateIdentifier("Demo-MA-" + ski[:8])
	svc := service.NewService(cfg, eebustest.NopReader{})
	if err := svc.Setup(); err != nil {
		t.Fatal(err)
	}
	m := &ma{t: t, svc: svc, ski: ski, events: map[eebusapi.EventType]int{}}
	for _, e := range svc.LocalDevice().Entities() {
		if e.EntityType() == model.EntityTypeTypeCEM {
			m.entity = e
		}
	}
	m.mgcp = mamgcp.NewMGCP(m.entity, m.onEvent)
	if err := svc.AddUseCase(m.mgcp); err != nil {
		t.Fatal(err)
	}
	m.mpc = mampc.NewMPC(m.entity, nil)
	if err := svc.AddUseCase(m.mpc); err != nil {
		t.Fatal(err)
	}
	link := eebustest.LinkPipe(svc.LocalDevice(), ski, box.Device(), box.SKI())
	t.Cleanup(link.Unlink)
	return m
}

// remote is the MA's view of the box's entity of type et.
func (m *ma) remote(box *eebustest.Box, et model.EntityTypeType) spineapi.EntityRemoteInterface {
	m.t.Helper()
	var found spineapi.EntityRemoteInterface
	eventually(m.t, "remote "+string(et), func() bool {
		dev := m.svc.LocalDevice().RemoteDeviceForSki(box.SKI())
		if dev == nil {
			return false
		}
		for _, e := range dev.Entities() {
			if e.EntityType() == et {
				found = e
				return true
			}
		}
		return false
	})
	return found
}

func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("%s: not within 5s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// arrives waits until get returns want.
func arrives(t *testing.T, what string, want float64, get func() (float64, error)) {
	t.Helper()
	var got float64
	var err error
	deadline := time.Now().Add(5 * time.Second)
	for {
		got, err = get()
		if err == nil && near(got, want) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s = %v, %v; want %v", what, got, err, want)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func arrivesMap(t *testing.T, what string, want map[model.ElectricalConnectionPhaseNameType]float64,
	get func() (map[model.ElectricalConnectionPhaseNameType]float64, error),
) {
	t.Helper()
	var got map[model.ElectricalConnectionPhaseNameType]float64
	var err error
	deadline := time.Now().Add(5 * time.Second)
	for {
		got, err = get()
		if err == nil && maps.EqualFunc(got, want, near) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s = %v, %v; want %v", what, got, err, want)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// near compares scaled numbers, which come back as number × 10^scale
// (spine-go: model/commondatatypes_additions.go:346-355).
func near(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

var ts = time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)

func gv(m eebustest.GridMeasurement, v float64) eebustest.GridValue {
	return eebustest.GridValue{Measurement: m, Value: v, Timestamp: ts}
}

func TestGridConnectionPoint(t *testing.T) {
	box := eebustest.New(t, eebustest.Options{Grid: &eebustest.GridOptions{}})
	if box.GridEntity() == nil || box.GridEntity().EntityType() != model.EntityTypeTypeGridConnectionPointOfPremises {
		t.Fatal("no grid connection point entity")
	}
	box.SetGridLimitationFactor(70)
	box.UpdateGrid(
		gv(eebustest.GridPower, 4200),
		gv(eebustest.GridEnergyFeedIn, -3250),
		gv(eebustest.GridEnergyConsumed, 12500),
		gv(eebustest.GridCurrentA, 6.1), gv(eebustest.GridCurrentB, 6.2), gv(eebustest.GridCurrentC, 6.3),
		gv(eebustest.GridVoltageA, 231), gv(eebustest.GridVoltageB, 232), gv(eebustest.GridVoltageC, 233),
		gv(eebustest.GridVoltageAB, 401), gv(eebustest.GridVoltageBC, 402), gv(eebustest.GridVoltageCA, 403),
		gv(eebustest.GridFrequency, 50.02),
	)
	m := newMA(t, box)
	r := m.remote(box, model.EntityTypeTypeGridConnectionPointOfPremises)

	arrives(t, "PowerLimitationFactor", 70, func() (float64, error) { return m.mgcp.PowerLimitationFactor(r) })
	arrives(t, "Power", 4200, func() (float64, error) { return m.mgcp.Power(r) })
	arrives(t, "EnergyFeedIn", -3250, func() (float64, error) { return m.mgcp.EnergyFeedIn(r) })
	arrives(t, "EnergyConsumed", 12500, func() (float64, error) { return m.mgcp.EnergyConsumed(r) })
	arrivesMap(t, "CurrentPerPhase", map[model.ElectricalConnectionPhaseNameType]float64{"a": 6.1, "b": 6.2, "c": 6.3},
		func() (map[model.ElectricalConnectionPhaseNameType]float64, error) { return m.mgcp.CurrentPerPhase(r) })
	arrivesMap(t, "VoltagePerPhase", map[model.ElectricalConnectionPhaseNameType]float64{
		"a": 231, "b": 232, "c": 233, "ab": 401, "bc": 402, "ac": 403,
	}, func() (map[model.ElectricalConnectionPhaseNameType]float64, error) { return m.mgcp.VoltagePerPhase(r) })
	arrives(t, "Frequency", 50.02, func() (float64, error) { return m.mgcp.Frequency(r) })

	// a value state reaches the MA: error → ErrDataInvalid (ma/mgcp/public.go:62-90)
	m.settled(1)
	box.UpdateGrid(
		eebustest.GridValue{Measurement: eebustest.GridPower, Value: 4300, Timestamp: ts, State: util.Ptr(model.MeasurementValueStateTypeError)},
		gv(eebustest.GridFrequency, 50.01),
	)
	eventually(t, "power invalid", func() bool {
		_, err := m.mgcp.Power(r)
		return errors.Is(err, eebusapi.ErrDataInvalid)
	})
	m.settled(2)
	box.UpdateGrid(
		eebustest.GridValue{Measurement: eebustest.GridPower, Value: 4400, Timestamp: ts, State: util.Ptr(model.MeasurementValueStateTypeNormal)},
		gv(eebustest.GridFrequency, 50.0),
	)
	arrives(t, "Power after normal", 4400, func() (float64, error) { return m.mgcp.Power(r) })
}

func TestGridPartialPhases(t *testing.T) {
	a := []model.ElectricalConnectionPhaseNameType{model.ElectricalConnectionPhaseNameTypeA}
	box := eebustest.New(t, eebustest.Options{Grid: &eebustest.GridOptions{
		Currents: a, Voltages: a, NoLimitationFactor: true, NoFrequency: true,
	}})
	box.UpdateGrid(gv(eebustest.GridPower, -1500), gv(eebustest.GridCurrentA, -6.5), gv(eebustest.GridVoltageA, 229))
	m := newMA(t, box)
	r := m.remote(box, model.EntityTypeTypeGridConnectionPointOfPremises)
	arrives(t, "Power", -1500, func() (float64, error) { return m.mgcp.Power(r) })
	arrivesMap(t, "CurrentPerPhase", map[model.ElectricalConnectionPhaseNameType]float64{"a": -6.5},
		func() (map[model.ElectricalConnectionPhaseNameType]float64, error) { return m.mgcp.CurrentPerPhase(r) })
	arrivesMap(t, "VoltagePerPhase", map[model.ElectricalConnectionPhaseNameType]float64{"a": 229},
		func() (map[model.ElectricalConnectionPhaseNameType]float64, error) { return m.mgcp.VoltagePerPhase(r) })
	if _, err := m.mgcp.Frequency(r); err == nil {
		t.Error("Frequency without the scenario: no error")
	}
}

func TestNoGrid(t *testing.T) {
	box := eebustest.New(t, eebustest.Options{})
	if box.GridEntity() != nil || box.MonitoredEntity() != nil {
		t.Fatal("zero options created a grid entity")
	}
	if box.Reader() != nil {
		t.Fatal("zero options made the box a Monitoring Appliance")
	}
	for _, e := range box.Device().Entities() {
		if et := e.EntityType(); et == model.EntityTypeTypeGridConnectionPointOfPremises || et == model.EntityTypeTypeSubMeterElectricity {
			t.Errorf("zero options: entity %s", et)
		}
	}
}

func TestMonitoredUnit(t *testing.T) {
	box := eebustest.New(t, eebustest.Options{Monitored: &eebustest.MonitoredOptions{}})
	if box.MonitoredEntity() == nil || box.MonitoredEntity().EntityType() != model.EntityTypeTypeSubMeterElectricity {
		t.Fatal("no monitored unit entity")
	}
	mv := func(k eebustest.MonitoredMeasurement, v float64) eebustest.MonitoredValue {
		return eebustest.MonitoredValue{Measurement: k, Value: v, Timestamp: ts}
	}
	box.UpdateMonitored(
		mv(eebustest.MonitoredPower, 3000),
		mv(eebustest.MonitoredPowerA, 1000), mv(eebustest.MonitoredPowerB, 1100), mv(eebustest.MonitoredPowerC, 900),
		mv(eebustest.MonitoredEnergyConsumed, 8000), mv(eebustest.MonitoredEnergyProduced, -500),
		mv(eebustest.MonitoredCurrentA, 4.1), mv(eebustest.MonitoredCurrentB, 4.2), mv(eebustest.MonitoredCurrentC, 4.3),
		mv(eebustest.MonitoredVoltageA, 230), mv(eebustest.MonitoredVoltageB, 231), mv(eebustest.MonitoredVoltageC, 232),
		mv(eebustest.MonitoredVoltageAB, 400), mv(eebustest.MonitoredVoltageBC, 401), mv(eebustest.MonitoredVoltageCA, 402),
		mv(eebustest.MonitoredFrequency, 49.98),
	)
	m := newMA(t, box)
	r := m.remote(box, model.EntityTypeTypeSubMeterElectricity)
	type phases = map[model.ElectricalConnectionPhaseNameType]float64
	arrives(t, "Power", 3000, func() (float64, error) { return m.mpc.Power(r) })
	arrivesMap(t, "PowerPerPhase", phases{"a": 1000, "b": 1100, "c": 900},
		func() (phases, error) { return m.mpc.PowerPerPhase(r) })
	arrives(t, "EnergyConsumed", 8000, func() (float64, error) { return m.mpc.EnergyConsumed(r) })
	arrives(t, "EnergyProduced", -500, func() (float64, error) { return m.mpc.EnergyProduced(r) })
	arrivesMap(t, "CurrentPerPhase", phases{"a": 4.1, "b": 4.2, "c": 4.3},
		func() (phases, error) { return m.mpc.CurrentPerPhase(r) })
	arrivesMap(t, "VoltagePerPhase", phases{"a": 230, "b": 231, "c": 232, "ab": 400, "bc": 401, "ac": 402},
		func() (phases, error) { return m.mpc.VoltagePerPhase(r) })
	arrives(t, "Frequency", 49.98, func() (float64, error) { return m.mpc.Frequency(r) })
}

// unitAt is the unit of the box's measurement id as the MA holds it.
func (m *ma) unitAt(r spineapi.EntityRemoteInterface, id model.MeasurementIdType) (*model.UnitOfMeasurementType, bool) {
	mc, err := client.NewMeasurement(m.entity, r)
	if err != nil {
		return nil, false
	}
	d, err := mc.GetDescriptionForId(id)
	if err != nil || d == nil {
		return nil, false
	}
	return d.Unit, true
}

func TestGridUnitRewrite(t *testing.T) {
	box := eebustest.New(t, eebustest.Options{Grid: &eebustest.GridOptions{}})
	m := newMA(t, box)
	r := m.remote(box, model.EntityTypeTypeGridConnectionPointOfPremises)
	id := box.GridMeasurementID(eebustest.GridEnergyConsumed)
	unitIs := func(want *model.UnitOfMeasurementType) func() bool {
		return func() bool {
			u, ok := m.unitAt(r, id)
			if !ok {
				return false
			}
			if want == nil {
				return u == nil
			}
			return u != nil && *u == *want
		}
	}
	eventually(t, "unit Wh", unitIs(util.Ptr(model.UnitOfMeasurementTypeWh)))

	// spine-go's unit enum has no kWh (model/commondatatypes.go:221); the
	// type is a string, so it is sent as given.
	kWh := model.UnitOfMeasurementType("kWh")
	box.SetGridUnit(eebustest.GridEnergyConsumed, &kWh)
	eventually(t, "unit kWh", unitIs(&kWh))
	box.SetGridUnit(eebustest.GridEnergyConsumed, util.Ptr(model.UnitOfMeasurementTypeVA))
	eventually(t, "unit VA", unitIs(util.Ptr(model.UnitOfMeasurementTypeVA)))
	box.SetGridUnit(eebustest.GridEnergyConsumed, nil)
	eventually(t, "no unit", unitIs(nil))

	// the other descriptions are untouched
	pid := box.GridMeasurementID(eebustest.GridPower)
	if u, ok := m.unitAt(r, pid); !ok || u == nil || *u != model.UnitOfMeasurementTypeW {
		t.Errorf("power unit = %v, %v; want W", u, ok)
	}
}

func TestGridEnergyDirection(t *testing.T) {
	box := eebustest.New(t, eebustest.Options{Grid: &eebustest.GridOptions{}})
	box.SetGrid(eebustest.GridPower, 4200, ts, nil)
	m := newMA(t, box)
	r := m.remote(box, model.EntityTypeTypeGridConnectionPointOfPremises)
	arrives(t, "Power", 4200, func() (float64, error) { return m.mgcp.Power(r) })

	box.SetGridEnergyDirection(model.EnergyDirectionTypeProduce)
	eventually(t, "direction produce", func() bool {
		ec, err := client.NewElectricalConnection(m.entity, r)
		if err != nil {
			return false
		}
		d, err := ec.GetDescriptionsForFilter(model.ElectricalConnectionDescriptionDataType{})
		return err == nil && len(d) == 1 && d[0].PositiveEnergyDirection != nil &&
			*d[0].PositiveEnergyDirection == model.EnergyDirectionTypeProduce
	})
	// the library's MA returns no power for another direction
	// (eebus-go: usecases/internal/measurement.go:64-77)
	if v, err := m.mgcp.Power(r); err == nil {
		t.Errorf("Power with direction produce = %v, want an error", v)
	}
}

func TestGridValueOnlyNotify(t *testing.T) {
	box := eebustest.New(t, eebustest.Options{Grid: &eebustest.GridOptions{}})
	box.UpdateGrid(
		eebustest.GridValue{Measurement: eebustest.GridPower, Value: 4200, Timestamp: ts, State: util.Ptr(model.MeasurementValueStateTypeError)},
		gv(eebustest.GridFrequency, 50.0),
	)
	m := newMA(t, box)
	r := m.remote(box, model.EntityTypeTypeGridConnectionPointOfPremises)
	id := box.GridMeasurementID(eebustest.GridPower)
	itemAt := func() (model.MeasurementDataType, bool) {
		mc, err := client.NewMeasurement(m.entity, r)
		if err != nil {
			return model.MeasurementDataType{}, false
		}
		d, err := mc.GetDataForId(id)
		if err != nil || d == nil {
			return model.MeasurementDataType{}, false
		}
		return *d, true
	}
	eventually(t, "error state at the MA", func() bool {
		d, ok := itemAt()
		return ok && d.ValueState != nil && *d.ValueState == model.MeasurementValueStateTypeError
	})

	m.settled(1)
	box.NotifyGridValueOnly(eebustest.GridPower, 4300, ts.Add(time.Second))
	eventually(t, "value-only item at the MA", func() bool {
		d, ok := itemAt()
		return ok && d.Value != nil && d.Value.GetValue() == 4300
	})
	d, _ := itemAt()
	t.Logf("after a value-only notify: valueState at the MA = %v", stateString(d.ValueState))
	// the raw notify leaves the box's own item as it was
	own, ok := box.GridData(eebustest.GridPower)
	if !ok || own.Value == nil || own.Value.GetValue() != 4200 {
		t.Errorf("box's own item = %+v, %v; want value 4200", own, ok)
	}
}

func stateString(s *model.MeasurementValueStateType) string {
	if s == nil {
		return "absent"
	}
	return string(*s)
}
