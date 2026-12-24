// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors. Portions derived from evcc, Copyright evcc.io (andig, naltatis, premultiply), MIT.

package eebustest

import (
	"fmt"
	"slices"
	"time"

	"github.com/enbility/eebus-go/features/server"
	ucapi "github.com/enbility/eebus-go/usecases/api"
	gcpmgcp "github.com/enbility/eebus-go/usecases/gcp/mgcp"
	mumpc "github.com/enbility/eebus-go/usecases/mu/mpc"
	spineapi "github.com/enbility/spine-go/api"
	"github.com/enbility/spine-go/model"
	"github.com/enbility/spine-go/spine"
	"github.com/enbility/spine-go/util"
)

// The grid connection point and the monitored unit of the fake box. Each lives
// on its own entity of a type the Monitoring Appliance accepts (eebus-go
// v0.8.0: usecases/ma/mgcp/usecase.go:26-29,
// usecases/ma/mpc/usecase.go:25-33), created after the pattern of evcc
// f8b532c8a: server/eebus/gcp.go:79-101. Every value is one the test chooses;
// none is device data.

// GridOptions shape the box's grid connection point, an entity of type
// GridConnectionPointOfPremises running eebus-go usecases/gcp/mgcp. The
// zero value offers every scenario of the library: the power limitation
// factor, power, both energies, currents a/b/c, voltages a/b/c/ab/bc/ac
// and the frequency.
type GridOptions struct {
	// Currents are the phases with a current (a, b, c); nil: all three,
	// empty: no current scenario.
	Currents []model.ElectricalConnectionPhaseNameType
	// Voltages are the phases with a voltage (a, b, c, ab, bc, ac — the
	// library names C–A "ac", gcp/mgcp/usecase.go:37-50); nil: all six,
	// empty: no voltage scenario.
	Voltages []model.ElectricalConnectionPhaseNameType
	// NoLimitationFactor leaves out scenario 1.
	NoLimitationFactor bool
	// NoFrequency leaves out the frequency scenario.
	NoFrequency bool
}

// MonitoredOptions shape the box's monitored unit, an entity of type
// SubMeterElectricity running eebus-go usecases/mu/mpc. The zero value
// offers every scenario on phases a, b and c: power total and per phase,
// consumed and produced energy, currents, voltages a/b/c/ab/bc/ac and the
// frequency.
type MonitoredOptions struct {
	// Phases are the connected phases ("a", "ab", "abc", …); empty: abc.
	Phases model.ElectricalConnectionPhaseNameType
	// NoEnergy, NoCurrents, NoVoltages, NoFrequency leave out the
	// scenario.
	NoEnergy, NoCurrents, NoVoltages, NoFrequency bool
}

// GridMeasurement names a measurement of the grid connection point.
type GridMeasurement int

// Grid measurements, one per UpdateData* setter of eebus-go
// usecases/gcp/mgcp/public.go:219-496.
const (
	GridPower GridMeasurement = iota
	GridEnergyFeedIn
	GridEnergyConsumed
	GridCurrentA
	GridCurrentB
	GridCurrentC
	GridVoltageA
	GridVoltageB
	GridVoltageC
	GridVoltageAB
	GridVoltageBC
	GridVoltageCA
	GridFrequency
)

var gridNames = [...]string{
	"power", "energyFeedIn", "energyConsumed",
	"currentA", "currentB", "currentC",
	"voltageA", "voltageB", "voltageC", "voltageAB", "voltageBC", "voltageCA",
	"frequency",
}

func (m GridMeasurement) String() string {
	if m < 0 || int(m) >= len(gridNames) {
		return fmt.Sprintf("GridMeasurement(%d)", int(m))
	}
	return gridNames[m]
}

// MonitoredMeasurement names a measurement of the monitored unit.
type MonitoredMeasurement int

// Monitored-unit measurements, one per UpdateData* setter of eebus-go
// usecases/mu/mpc/public.go:184-614.
const (
	MonitoredPower MonitoredMeasurement = iota
	MonitoredPowerA
	MonitoredPowerB
	MonitoredPowerC
	MonitoredEnergyConsumed
	MonitoredEnergyProduced
	MonitoredCurrentA
	MonitoredCurrentB
	MonitoredCurrentC
	MonitoredVoltageA
	MonitoredVoltageB
	MonitoredVoltageC
	MonitoredVoltageAB
	MonitoredVoltageBC
	MonitoredVoltageCA
	MonitoredFrequency
)

var monitoredNames = [...]string{
	"power", "powerA", "powerB", "powerC",
	"energyConsumed", "energyProduced",
	"currentA", "currentB", "currentC",
	"voltageA", "voltageB", "voltageC", "voltageAB", "voltageBC", "voltageCA",
	"frequency",
}

func (m MonitoredMeasurement) String() string {
	if m < 0 || int(m) >= len(monitoredNames) {
		return fmt.Sprintf("MonitoredMeasurement(%d)", int(m))
	}
	return monitoredNames[m]
}

// GridValue is one measurement update of the grid connection point.
type GridValue struct {
	Measurement GridMeasurement
	Value       float64
	Timestamp   time.Time                        // zero: no timestamp element
	State       *model.MeasurementValueStateType // nil: no valueState element
}

// MonitoredValue is one measurement update of the monitored unit.
type MonitoredValue struct {
	Measurement MonitoredMeasurement
	Value       float64
	Timestamp   time.Time                        // zero: no timestamp element
	State       *model.MeasurementValueStateType // nil: no valueState element
}

func measured() *model.MeasurementValueSourceType {
	return util.Ptr(model.MeasurementValueSourceTypeMeasuredValue)
}

// addEntity adds an entity of type et to the box's device at the next
// address, the address rule of eebus-go: service/service.go:132-136.
func (b *Box) addEntity(et model.EntityTypeType) spineapi.EntityLocalInterface {
	dev := b.svc.LocalDevice()
	addr := model.AddressEntityType(len(dev.Entities()))
	e := spine.NewEntityLocal(dev, et, []model.AddressEntityType{addr}, b.svc.Configuration().HeartbeatTimeout())
	dev.AddEntity(e)
	return e
}

func (b *Box) setupGrid(o GridOptions) {
	b.t.Helper()
	src := measured()
	var factor *gcpmgcp.MonitorPvFeedInPowerLimitationFactorConfig
	if !o.NoLimitationFactor {
		factor = &gcpmgcp.MonitorPvFeedInPowerLimitationFactorConfig{}
	}
	currents := o.Currents
	if currents == nil {
		currents = []model.ElectricalConnectionPhaseNameType{"a", "b", "c"}
	}
	var currentCfg *gcpmgcp.MonitorCurrentConfig
	if len(currents) > 0 {
		currentCfg = &gcpmgcp.MonitorCurrentConfig{}
		for _, p := range currents {
			switch p {
			case model.ElectricalConnectionPhaseNameTypeA:
				currentCfg.ValueSourcePhaseA = src
			case model.ElectricalConnectionPhaseNameTypeB:
				currentCfg.ValueSourcePhaseB = src
			case model.ElectricalConnectionPhaseNameTypeC:
				currentCfg.ValueSourcePhaseC = src
			default:
				b.t.Fatalf("box: grid current phase %q", p)
			}
		}
	}
	voltages := o.Voltages
	if voltages == nil {
		voltages = []model.ElectricalConnectionPhaseNameType{"a", "b", "c", "ab", "bc", "ac"}
	}
	var voltageCfg *gcpmgcp.MonitorVoltageConfig
	if len(voltages) > 0 {
		voltageCfg = &gcpmgcp.MonitorVoltageConfig{}
		for _, p := range voltages {
			switch p {
			case model.ElectricalConnectionPhaseNameTypeA:
				voltageCfg.ValueSourcePhaseA = src
			case model.ElectricalConnectionPhaseNameTypeB:
				voltageCfg.ValueSourcePhaseB = src
			case model.ElectricalConnectionPhaseNameTypeC:
				voltageCfg.ValueSourcePhaseC = src
			case model.ElectricalConnectionPhaseNameTypeAb:
				voltageCfg.ValueSourcePhaseAToB = src
			case model.ElectricalConnectionPhaseNameTypeBc:
				voltageCfg.ValueSourcePhaseBToC = src
			case model.ElectricalConnectionPhaseNameTypeAc:
				voltageCfg.ValueSourcePhaseCToA = src
			default:
				b.t.Fatalf("box: grid voltage phase %q", p)
			}
		}
	}
	var freqCfg *gcpmgcp.MonitorFrequencyConfig
	if !o.NoFrequency {
		freqCfg = &gcpmgcp.MonitorFrequencyConfig{ValueSource: src}
	}

	b.gridEntity = b.addEntity(model.EntityTypeTypeGridConnectionPointOfPremises)
	uc, err := gcpmgcp.NewMGCP(b.gridEntity, nil,
		factor,
		&gcpmgcp.MonitorPowerConfig{ValueSource: src},
		&gcpmgcp.MonitorEnergyConfig{ValueSourceProduction: src, ValueSourceConsumption: src},
		currentCfg, voltageCfg, freqCfg,
	)
	if err != nil {
		b.t.Fatalf("box: mgcp: %v", err)
	}
	if err := b.svc.AddUseCase(uc); err != nil {
		b.t.Fatalf("box: mgcp: %v", err)
	}
	b.gcp = uc
}

func (b *Box) setupMonitored(o MonitoredOptions) {
	b.t.Helper()
	src := measured()
	phases := o.Phases
	if phases == "" {
		phases = model.ElectricalConnectionPhaseNameTypeAbc
	}
	var single []model.ElectricalConnectionPhaseNameType
	for _, p := range []model.ElectricalConnectionPhaseNameType{"a", "b", "c"} {
		if containsPhase(phases, p) {
			single = append(single, p)
		}
	}
	perPhase := func() mumpc.PhaseMeasurementSourceMap {
		m := mumpc.PhaseMeasurementSourceMap{}
		for _, p := range single {
			m[p] = src
		}
		return m
	}
	power := &mumpc.MonitorPowerConfig{ConnectedPhases: phases, ValueSourceTotal: src, ValueSourcePerPhase: perPhase()}
	var energy *mumpc.MonitorEnergyConfig
	if !o.NoEnergy {
		energy = &mumpc.MonitorEnergyConfig{ValueSourceProduction: src, ValueSourceConsumption: src}
	}
	var current *mumpc.MonitorCurrentConfig
	if !o.NoCurrents {
		current = &mumpc.MonitorCurrentConfig{ValueSourcePerPhase: perPhase()}
	}
	var voltage *mumpc.MonitorVoltageConfig
	if !o.NoVoltages {
		v := perPhase()
		// pairs whose two phases are connected (mu/mpc/usecase.go:415-428)
		for _, p := range []model.ElectricalConnectionPhaseNameType{"ab", "bc", "ac"} {
			if containsPhase(phases, p[:1]) && containsPhase(phases, p[1:]) {
				v[p] = src
			}
		}
		voltage = &mumpc.MonitorVoltageConfig{ValueSourcePerPhase: v}
	}
	var freq *mumpc.MonitorFrequencyConfig
	if !o.NoFrequency {
		freq = &mumpc.MonitorFrequencyConfig{ValueSource: src}
	}

	b.monitoredEntity = b.addEntity(model.EntityTypeTypeSubMeterElectricity)
	uc, err := mumpc.NewMPC(b.monitoredEntity, nil, power, energy, current, voltage, freq)
	if err != nil {
		b.t.Fatalf("box: mpc: %v", err)
	}
	if err := b.svc.AddUseCase(uc); err != nil {
		b.t.Fatalf("box: mpc: %v", err)
	}
	b.mpc = uc
}

func containsPhase(phases, p model.ElectricalConnectionPhaseNameType) bool {
	return slices.Contains([]byte(phases), p[0])
}

// GridEntity is the grid connection point's entity, nil without
// Options.Grid.
func (b *Box) GridEntity() spineapi.EntityLocalInterface { return b.gridEntity }

// GridUseCase is the grid connection point's use case, nil without
// Options.Grid.
func (b *Box) GridUseCase() *gcpmgcp.MGCP { return b.gcp }

// MonitoredEntity is the monitored unit's entity, nil without
// Options.Monitored.
func (b *Box) MonitoredEntity() spineapi.EntityLocalInterface { return b.monitoredEntity }

// MonitoredUseCase is the monitored unit's use case, nil without
// Options.Monitored.
func (b *Box) MonitoredUseCase() *mumpc.MPC { return b.mpc }

func optTime(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}

func (b *Box) gridUpdate(v GridValue) ucapi.UpdateData {
	b.t.Helper()
	if b.gcp == nil {
		b.t.Fatal("box: no grid connection point (Options.Grid)")
	}
	u, ts, st := b.gcp, optTime(v.Timestamp), v.State
	switch v.Measurement {
	case GridPower:
		return u.UpdateDataPowerTotal(v.Value, ts, st)
	case GridEnergyFeedIn:
		return u.UpdateDataEnergyFeedIn(v.Value, ts, st, nil, nil)
	case GridEnergyConsumed:
		return u.UpdateDataEnergyConsumed(v.Value, ts, st, nil, nil)
	case GridCurrentA:
		return u.UpdateDataCurrentPhaseA(v.Value, ts, st)
	case GridCurrentB:
		return u.UpdateDataCurrentPhaseB(v.Value, ts, st)
	case GridCurrentC:
		return u.UpdateDataCurrentPhaseC(v.Value, ts, st)
	case GridVoltageA:
		return u.UpdateDataVoltagePhaseA(v.Value, ts, st)
	case GridVoltageB:
		return u.UpdateDataVoltagePhaseB(v.Value, ts, st)
	case GridVoltageC:
		return u.UpdateDataVoltagePhaseC(v.Value, ts, st)
	case GridVoltageAB:
		return u.UpdateDataVoltagePhaseAToB(v.Value, ts, st)
	case GridVoltageBC:
		return u.UpdateDataVoltagePhaseBToC(v.Value, ts, st)
	case GridVoltageCA:
		return u.UpdateDataVoltagePhaseCToA(v.Value, ts, st)
	case GridFrequency:
		return u.UpdateDataFrequency(v.Value, ts, st)
	}
	b.t.Fatalf("box: unknown grid measurement %v", v.Measurement)
	return nil
}

func (b *Box) monitoredUpdate(v MonitoredValue) ucapi.UpdateMeasurementData {
	b.t.Helper()
	if b.mpc == nil {
		b.t.Fatal("box: no monitored unit (Options.Monitored)")
	}
	u, ts, st := b.mpc, optTime(v.Timestamp), v.State
	switch v.Measurement {
	case MonitoredPower:
		return u.UpdateDataPowerTotal(v.Value, ts, st)
	case MonitoredPowerA:
		return u.UpdateDataPowerPhaseA(v.Value, ts, st)
	case MonitoredPowerB:
		return u.UpdateDataPowerPhaseB(v.Value, ts, st)
	case MonitoredPowerC:
		return u.UpdateDataPowerPhaseC(v.Value, ts, st)
	case MonitoredEnergyConsumed:
		return u.UpdateDataEnergyConsumed(v.Value, ts, st, nil, nil)
	case MonitoredEnergyProduced:
		return u.UpdateDataEnergyProduced(v.Value, ts, st, nil, nil)
	case MonitoredCurrentA:
		return u.UpdateDataCurrentPhaseA(v.Value, ts, st)
	case MonitoredCurrentB:
		return u.UpdateDataCurrentPhaseB(v.Value, ts, st)
	case MonitoredCurrentC:
		return u.UpdateDataCurrentPhaseC(v.Value, ts, st)
	case MonitoredVoltageA:
		return u.UpdateDataVoltagePhaseA(v.Value, ts, st)
	case MonitoredVoltageB:
		return u.UpdateDataVoltagePhaseB(v.Value, ts, st)
	case MonitoredVoltageC:
		return u.UpdateDataVoltagePhaseC(v.Value, ts, st)
	case MonitoredVoltageAB:
		return u.UpdateDataVoltagePhaseAToB(v.Value, ts, st)
	case MonitoredVoltageBC:
		return u.UpdateDataVoltagePhaseBToC(v.Value, ts, st)
	case MonitoredVoltageCA:
		return u.UpdateDataVoltagePhaseAToC(v.Value, ts, st) // the library's C–A setter
	case MonitoredFrequency:
		return u.UpdateDataFrequency(v.Value, ts, st)
	}
	b.t.Fatalf("box: unknown monitored measurement %v", v.Measurement)
	return nil
}

func (b *Box) supported(u ucapi.UpdateData, what fmt.Stringer) {
	b.t.Helper()
	if !u.Supported() {
		b.t.Fatalf("box: %v not configured: %v", what, u.NotSupportedError())
	}
}

// UpdateGrid sets the values through the library's MGCP.Update
// (eebus-go: usecases/gcp/mgcp/public.go:150-192): one partial update of
// the box's measurement list and one notify to the subscribers.
func (b *Box) UpdateGrid(values ...GridValue) {
	b.t.Helper()
	data := make([]ucapi.UpdateData, 0, len(values))
	for _, v := range values {
		u := b.gridUpdate(v)
		b.supported(u, v.Measurement)
		data = append(data, u)
	}
	if err := b.gcp.Update(data...); err != nil {
		b.t.Fatalf("box: grid update: %v", err)
	}
}

// SetGrid sets one grid value; a zero ts sends no timestamp, a nil state
// no valueState element.
func (b *Box) SetGrid(m GridMeasurement, value float64, ts time.Time, state *model.MeasurementValueStateType) {
	b.t.Helper()
	b.UpdateGrid(GridValue{Measurement: m, Value: value, Timestamp: ts, State: state})
}

// SetGridLimitationFactor sets the PV feed-in power limitation factor
// (wire unit pct) through MGCP.Update (gcp/mgcp/public.go:197-218); the
// key value carries no value state.
func (b *Box) SetGridLimitationFactor(pct float64) {
	b.t.Helper()
	if b.gcp == nil {
		b.t.Fatal("box: no grid connection point (Options.Grid)")
	}
	u := b.gcp.UpdateDataPowerLimitationFactor(pct)
	if !u.Supported() {
		b.t.Fatalf("box: limitation factor not configured: %v", u.NotSupportedError())
	}
	if err := b.gcp.Update(u); err != nil {
		b.t.Fatalf("box: limitation factor: %v", err)
	}
}

// UpdateMonitored sets the values through the library's MPC.Update
// (eebus-go: usecases/mu/mpc/public.go:160-178).
func (b *Box) UpdateMonitored(values ...MonitoredValue) {
	b.t.Helper()
	data := make([]ucapi.UpdateMeasurementData, 0, len(values))
	for _, v := range values {
		u := b.monitoredUpdate(v)
		b.supported(u, v.Measurement)
		data = append(data, u)
	}
	if err := b.mpc.Update(data...); err != nil {
		b.t.Fatalf("box: monitored update: %v", err)
	}
}

// SetMonitored sets one value of the monitored unit; a zero ts sends no
// timestamp, a nil state no valueState element.
func (b *Box) SetMonitored(m MonitoredMeasurement, value float64, ts time.Time, state *model.MeasurementValueStateType) {
	b.t.Helper()
	b.UpdateMonitored(MonitoredValue{Measurement: m, Value: value, Timestamp: ts, State: state})
}

// gridItem is the data item the library builds for m and its id.
func (b *Box) gridItem(m GridMeasurement, value float64, ts time.Time) (model.MeasurementIdType, model.MeasurementDataType) {
	b.t.Helper()
	u := b.gridUpdate(GridValue{Measurement: m, Value: value, Timestamp: ts})
	b.supported(u, m)
	md, ok := u.(ucapi.UpdateMeasurementData)
	if !ok {
		b.t.Fatalf("box: %v is no measurement", m)
	}
	d := md.MeasurementData()
	return d.Id, d.Data
}

// GridMeasurementID is the box's measurement id of m, as the library
// assigned it.
func (b *Box) GridMeasurementID(m GridMeasurement) model.MeasurementIdType {
	b.t.Helper()
	id, _ := b.gridItem(m, 0, time.Time{})
	return id
}

// GridData is the box's own stored data item of m (its server feature),
// false if none is stored.
func (b *Box) GridData(m GridMeasurement) (model.MeasurementDataType, bool) {
	b.t.Helper()
	id := b.GridMeasurementID(m)
	ms, err := server.NewMeasurement(b.gridEntity)
	if err != nil {
		b.t.Fatalf("box: %v", err)
	}
	d, err := ms.GetDataForId(id)
	if err != nil || d == nil {
		return model.MeasurementDataType{}, false
	}
	return *d, true
}

func (b *Box) gridFeature(ft model.FeatureTypeType) spineapi.FeatureLocalInterface {
	b.t.Helper()
	if b.gridEntity == nil {
		b.t.Fatal("box: no grid connection point (Options.Grid)")
	}
	f := b.gridEntity.FeatureOfTypeAndRole(ft, model.RoleTypeServer)
	if f == nil {
		b.t.Fatalf("box: grid connection point has no %s server", ft)
	}
	return f
}

// SetGridUnit rewrites the unit of m's measurement description to unit;
// nil removes the element. The library never sends another unit
// (gcp/mgcp/usecase.go:285-485). The box's description list is replaced
// with the rewritten copy, which notifies the subscribers with the whole
// list and no filter (spine-go: spine/feature_local.go:324-348), so a
// removed unit is removed at the receiver too.
func (b *Box) SetGridUnit(m GridMeasurement, unit *model.UnitOfMeasurementType) {
	b.t.Helper()
	id := b.GridMeasurementID(m)
	f := b.gridFeature(model.FeatureTypeTypeMeasurement)
	fn := model.FunctionTypeMeasurementDescriptionListData
	list, ok := f.DataCopy(fn).(*model.MeasurementDescriptionListDataType)
	if !ok || list == nil {
		b.t.Fatal("box: no measurement descriptions")
	}
	// DataCopy copies the list struct only: build a new slice and replace
	// pointers, never write through them.
	items := slices.Clone(list.MeasurementDescriptionData)
	found := false
	for i := range items {
		if items[i].MeasurementId != nil && *items[i].MeasurementId == id {
			if unit != nil {
				items[i].Unit = util.Ptr(*unit)
			} else {
				items[i].Unit = nil
			}
			found = true
		}
	}
	if !found {
		b.t.Fatalf("box: no description for %v (id %d)", m, id)
	}
	f.SetData(fn, &model.MeasurementDescriptionListDataType{MeasurementDescriptionData: items})
}

// SetGridEnergyDirection rewrites positiveEnergyDirection of the grid
// connection point's electrical connection description (the library fixes
// consume, gcp/mgcp/usecase.go:224-230), the same whole-list replace and
// notify as SetGridUnit.
func (b *Box) SetGridEnergyDirection(dir model.EnergyDirectionType) {
	b.t.Helper()
	f := b.gridFeature(model.FeatureTypeTypeElectricalConnection)
	fn := model.FunctionTypeElectricalConnectionDescriptionListData
	list, ok := f.DataCopy(fn).(*model.ElectricalConnectionDescriptionListDataType)
	if !ok || list == nil || len(list.ElectricalConnectionDescriptionData) == 0 {
		b.t.Fatal("box: no electrical connection description")
	}
	items := slices.Clone(list.ElectricalConnectionDescriptionData)
	for i := range items {
		items[i].PositiveEnergyDirection = util.Ptr(dir)
	}
	f.SetData(fn, &model.ElectricalConnectionDescriptionListDataType{ElectricalConnectionDescriptionData: items})
}

// NotifyGridValueOnly sends a notify of measurementListData with one item
// for m — the item MGCP.Update would build (measurementId, valueType,
// value, valueSource, timestamp when ts is set), without a valueState
// element — and an empty partial filter, the filter form spine-go sends
// for a partial update (spine/function_data_cmd.go:50-53). It is a raw
// notify to every subscriber of the box's measurement server; the box's
// own stored item is not changed. Through the library this cannot be
// sent: the server merges the item into the stored one, which keeps the
// earlier state, and notifies the merged list
// (features/server/measurement.go:118-136).
func (b *Box) NotifyGridValueOnly(m GridMeasurement, value float64, ts time.Time) {
	b.t.Helper()
	id, item := b.gridItem(m, value, ts)
	item.MeasurementId = &id
	item.ValueState = nil
	f := b.gridFeature(model.FeatureTypeTypeMeasurement)
	cmd := model.CmdType{
		Function: util.Ptr(model.FunctionTypeMeasurementListData),
		Filter:   []model.FilterType{{CmdControl: &model.CmdControlType{Partial: &model.ElementTagType{}}}},
		MeasurementListData: &model.MeasurementListDataType{
			MeasurementData: []model.MeasurementDataType{item},
		},
	}
	b.svc.LocalDevice().NotifySubscribers(f.Address(), cmd)
}
