// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors. Portions derived from eebus-go, Copyright 2022 Andreas Linde & Timo Vogel, Copyright 2023-2024 Andreas Linde, MIT.

package eebus

import (
	"log/slog"
	"maps"
	"sync"

	"github.com/enbility/eebus-go/features/client"
	spineapi "github.com/enbility/spine-go/api"
	"github.com/enbility/spine-go/model"
)

// Raw keys of the grid connection point and of a monitored unit (MPC, read by
// the adapter, not published).
const (
	GridPower                 = "power"
	GridPowerLimitationFactor = "power_limitation_factor"
	GridFrequency             = "frequency"
	GridEnergyConsumed        = "energy_consumed"
	GridEnergyFeedIn          = "energy_feed_in"
	GridEnergyProduced        = "energy_produced" // MPC only
	GridCurrent               = "current"         // + "_l1".."_l3"
	GridVoltage               = "voltage"         // + "_l1".."_l3", "_l1_l2", "_l2_l3", "_l3_l1"
	GridPowerPhase            = "power"           // MPC: + "_l1".."_l3"
)

// GridValue is one value of a grid snapshot. Offered: the remote states a
// description for it with the specification's unit. Valid: a value arrived
// whose valueState is absent or normal (MGCP TS §2.6.2 [MGCP-003], our
// reading); Value is meaningful only then.
type GridValue struct {
	Offered bool
	Valid   bool
	Value   float64
}

// Grid is a snapshot keyed by the raw key; a missing key is not offered.
type Grid map[string]GridValue

// measurementSpec is one measurement the Monitoring Appliance reads. The
// units are the ones the MA tables fix (MGCP TS V1.0.0 §3.2.1.3; MPC TS
// V1.0.0 §3.2.1.3, our reading).
type measurementSpec struct {
	key   string
	mtype model.MeasurementTypeType
	scope model.ScopeTypeType
	unit  model.UnitOfMeasurementType
	// phased: one value per phase (or phase pair), key + phase suffix
	phased bool
	// consume: the value carries the load convention; a connection that
	// states another positive direction is not read (eebus-go v0.8.0:
	// usecases/internal/measurement.go:64-77 does the same for power and
	// current)
	consume bool
}

var mgcpMeasurements = []measurementSpec{
	{GridPower, model.MeasurementTypeTypePower, model.ScopeTypeTypeACPowerTotal, model.UnitOfMeasurementTypeW, false, true},
	{GridEnergyFeedIn, model.MeasurementTypeTypeEnergy, model.ScopeTypeTypeGridFeedIn, model.UnitOfMeasurementTypeWh, false, false},
	{GridEnergyConsumed, model.MeasurementTypeTypeEnergy, model.ScopeTypeTypeGridConsumption, model.UnitOfMeasurementTypeWh, false, false},
	{GridCurrent, model.MeasurementTypeTypeCurrent, model.ScopeTypeTypeACCurrent, model.UnitOfMeasurementTypeA, true, true},
	{GridVoltage, model.MeasurementTypeTypeVoltage, model.ScopeTypeTypeACVoltage, model.UnitOfMeasurementTypeV, true, false},
	{GridFrequency, model.MeasurementTypeTypeFrequency, model.ScopeTypeTypeACFrequency, model.UnitOfMeasurementTypeHz, false, false},
}

var mpcMeasurements = []measurementSpec{
	{GridPower, model.MeasurementTypeTypePower, model.ScopeTypeTypeACPowerTotal, model.UnitOfMeasurementTypeW, false, true},
	{GridPowerPhase, model.MeasurementTypeTypePower, model.ScopeTypeTypeACPower, model.UnitOfMeasurementTypeW, true, true},
	{GridEnergyConsumed, model.MeasurementTypeTypeEnergy, model.ScopeTypeTypeACEnergyConsumed, model.UnitOfMeasurementTypeWh, false, false},
	{GridEnergyProduced, model.MeasurementTypeTypeEnergy, model.ScopeTypeTypeACEnergyProduced, model.UnitOfMeasurementTypeWh, false, false},
	{GridCurrent, model.MeasurementTypeTypeCurrent, model.ScopeTypeTypeACCurrent, model.UnitOfMeasurementTypeA, true, true},
	{GridVoltage, model.MeasurementTypeTypeVoltage, model.ScopeTypeTypeACVoltage, model.UnitOfMeasurementTypeV, true, false},
	{GridFrequency, model.MeasurementTypeTypeFrequency, model.ScopeTypeTypeACFrequency, model.UnitOfMeasurementTypeHz, false, false},
}

// gridReader reads snapshots item by item: one invalid phase hides only
// itself, unlike the library's group getters (eebus-go v0.8.0:
// usecases/internal/measurement.go:79-83).
type gridReader struct {
	log *slog.Logger

	mu     sync.Mutex
	warned map[string]bool // one warning per key and cause
}

func (g *gridReader) warnOnce(key, cause string, attrs ...any) {
	g.mu.Lock()
	id := key + "|" + cause
	seen := g.warned[id]
	if g.warned == nil {
		g.warned = map[string]bool{}
	}
	g.warned[id] = true
	g.mu.Unlock()
	if !seen && g.log != nil {
		g.log.Warn("eebus.grid_"+cause, append([]any{slog.String("key", key)}, attrs...)...)
	}
}

// read builds the snapshot of one remote entity. withFactor adds the PV
// feed-in limitation factor (MGCP scenario 1).
func (g *gridReader) read(local spineapi.EntityLocalInterface, remote spineapi.EntityRemoteInterface, specs []measurementSpec, withFactor bool) Grid {
	out := Grid{}
	if remote == nil {
		return out
	}
	if meas, err := client.NewMeasurement(local, remote); err == nil {
		ec, _ := client.NewElectricalConnection(local, remote)
		for i := range specs {
			g.readMeasurement(out, meas, ec, &specs[i])
		}
	}
	if withFactor {
		g.readFactor(out, local, remote)
	}
	return out
}

func (g *gridReader) readMeasurement(out Grid, meas *client.Measurement, ec *client.ElectricalConnection, s *measurementSpec) {
	descs, err := meas.GetDescriptionsForFilter(model.MeasurementDescriptionDataType{
		MeasurementType: &s.mtype,
		CommodityType:   ptrTo(model.CommodityTypeTypeElectricity),
		ScopeType:       &s.scope,
	})
	if err != nil {
		return
	}
	for i := range descs {
		d := &descs[i]
		if d.MeasurementId == nil {
			continue
		}
		key := s.key
		var param *model.ElectricalConnectionParameterDescriptionDataType
		if ec != nil {
			if ps, err := ec.GetParameterDescriptionsForFilter(model.ElectricalConnectionParameterDescriptionDataType{
				MeasurementId: d.MeasurementId,
			}); err == nil && len(ps) > 0 {
				param = &ps[0]
			}
		}
		if s.phased {
			if param == nil {
				continue
			}
			suffix, ok := phaseSuffix(param)
			if !ok {
				continue
			}
			key += suffix
		}
		// A unit other than the table's, or none, is not published
		if d.Unit == nil || *d.Unit != s.unit {
			unit := "none"
			if d.Unit != nil {
				unit = string(*d.Unit)
			}
			g.warnOnce(key, "unit", slog.String("unit", unit), slog.String("want", string(s.unit)))
			continue
		}
		if s.consume && !consumeDirection(ec, d.MeasurementId) {
			g.warnOnce(key, "direction")
			continue
		}
		v := GridValue{Offered: true}
		if data, err := meas.GetDataForId(*d.MeasurementId); err == nil && data != nil && data.Value != nil {
			// A value state decides whether the value counts; without one the
			// value is normal (MGCP TS V1.0.0 §3.1.8.1, our reading).
			// The state is the stored item's, not a notify's (SPINE IG
			// §3.3, notes/lpc-lpp-facts.md §1).
			if data.ValueState == nil || *data.ValueState == model.MeasurementValueStateTypeNormal {
				v.Valid, v.Value = true, data.Value.GetValue()
			}
		}
		// The feed-in energy is negative on the wire ([MGCP-001], MGCP TS
		// V1.0.0 §2.6.1, our reading); a positive one is still published,
		// by magnitude for evcc, with one warning.
		if s.key == GridEnergyFeedIn && v.Valid && v.Value > 0 {
			g.warnOnce(key, "sign", slog.Float64("value", v.Value))
		}
		out[key] = v
	}
}

// consumeDirection reports whether the electrical connection of the
// measurement states positiveEnergyDirection "consume" (MGCP TS §3.4.2.4,
// our reading; eebus-go v0.8.0: usecases/internal/measurement.go:64-77).
func consumeDirection(ec *client.ElectricalConnection, id *model.MeasurementIdType) bool {
	if ec == nil {
		return false
	}
	desc, err := ec.GetDescriptionForParameterDescriptionFilter(model.ElectricalConnectionParameterDescriptionDataType{
		MeasurementId: id,
	})
	return err == nil && desc != nil && desc.PositiveEnergyDirection != nil &&
		*desc.PositiveEnergyDirection == model.EnergyDirectionTypeConsume
}

// phaseSuffix names a phase or phase pair as the topic suffix. A phase
// referenced to itself, neutral, ground or none is that phase; a pair is
// named by both phases in order (MGCP TS Table 19: C–A arrives as c
// referenced to a; eebus-go v0.8.0: usecases/internal/measurement.go:123-174
// names the same pairs ab, bc, ac).
func phaseSuffix(p *model.ElectricalConnectionParameterDescriptionDataType) (string, bool) {
	if p.AcMeasuredPhases == nil {
		return "", false
	}
	single := map[model.ElectricalConnectionPhaseNameType]string{
		model.ElectricalConnectionPhaseNameTypeA: "_l1",
		model.ElectricalConnectionPhaseNameTypeB: "_l2",
		model.ElectricalConnectionPhaseNameTypeC: "_l3",
	}
	ph := *p.AcMeasuredPhases
	ref := model.ElectricalConnectionPhaseNameTypeNone
	if p.AcMeasuredInReferenceTo != nil {
		ref = *p.AcMeasuredInReferenceTo
	}
	if ref == ph || ref == model.ElectricalConnectionPhaseNameTypeNeutral ||
		ref == model.ElectricalConnectionPhaseNameTypeGround || ref == model.ElectricalConnectionPhaseNameTypeNone {
		s, ok := single[ph]
		return s, ok
	}
	pair := func(x, y model.ElectricalConnectionPhaseNameType) bool {
		return (ph == x && ref == y) || (ph == y && ref == x)
	}
	switch {
	case pair(model.ElectricalConnectionPhaseNameTypeA, model.ElectricalConnectionPhaseNameTypeB):
		return "_l1_l2", true
	case pair(model.ElectricalConnectionPhaseNameTypeB, model.ElectricalConnectionPhaseNameTypeC):
		return "_l2_l3", true
	case pair(model.ElectricalConnectionPhaseNameTypeA, model.ElectricalConnectionPhaseNameTypeC):
		return "_l3_l1", true
	}
	return "", false
}

// readFactor reads the PV feed-in limitation factor, a scaled number with
// unit pct, 0…100 (MGCP TS V1.0.0 Table 14, our reading). It carries no
// value state.
func (g *gridReader) readFactor(out Grid, local spineapi.EntityLocalInterface, remote spineapi.EntityRemoteInterface) {
	dc, err := client.NewDeviceConfiguration(local, remote)
	if err != nil {
		return
	}
	name := model.DeviceConfigurationKeyNameTypePvCurtailmentLimitFactor
	descs, err := dc.GetKeyValueDescriptionsForFilter(model.DeviceConfigurationKeyValueDescriptionDataType{KeyName: &name})
	if err != nil || len(descs) == 0 {
		return
	}
	if descs[0].Unit == nil || *descs[0].Unit != model.UnitOfMeasurementTypepct {
		unit := "none"
		if descs[0].Unit != nil {
			unit = string(*descs[0].Unit)
		}
		g.warnOnce(GridPowerLimitationFactor, "unit", slog.String("unit", unit), slog.String("want", "pct"))
		return
	}
	v := GridValue{Offered: true}
	data, err := dc.GetKeyValueDataForFilter(model.DeviceConfigurationKeyValueDescriptionDataType{
		KeyName:   &name,
		ValueType: ptrTo(model.DeviceConfigurationKeyValueTypeTypeScaledNumber),
	})
	if err == nil && data != nil && data.Value != nil && data.Value.ScaledNumber != nil {
		v.Valid, v.Value = true, data.Value.ScaledNumber.GetValue()
	}
	out[GridPowerLimitationFactor] = v
}

func ptrTo[T any](v T) *T { return &v }

// clone copies a snapshot for a caller.
func (g Grid) clone() Grid { return maps.Clone(g) }
