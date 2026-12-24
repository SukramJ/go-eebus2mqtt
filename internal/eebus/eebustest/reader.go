// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package eebustest

import (
	"errors"
	"fmt"
	"sync"
	"time"

	eebusapi "github.com/enbility/eebus-go/api"
	"github.com/enbility/eebus-go/features/client"
	mamgcp "github.com/enbility/eebus-go/usecases/ma/mgcp"
	spineapi "github.com/enbility/spine-go/api"
	"github.com/enbility/spine-go/model"
)

// The box as a Monitoring Appliance for MGCP (notes/s9b-guard-spec.md §8):
// the use case ma/mgcp on the box's first entity, the pattern of evcc
// f8b532c8a: server/eebus/test/gcp_test.go:26-79. It reads the grid
// connection point the bridge serves on its own entity. The zero Options
// leave the box as it was.

// ServedItem is one measurement of the entity the bridge serves, as the box
// holds it: the description, the electrical connection parameter that names
// the phase, and the data entry, if there is one.
type ServedItem struct {
	ID    model.MeasurementIdType
	Type  model.MeasurementTypeType
	Scope model.ScopeTypeType
	Unit  *model.UnitOfMeasurementType
	// Phase is the measured phase of the parameter description, "" if none.
	Phase model.ElectricalConnectionPhaseNameType
	// Direction is the positive energy direction of the item's electrical
	// connection, nil if the box holds none.
	Direction *model.EnergyDirectionType
	// Data is the data entry; nil: the bridge sent none.
	Data *model.MeasurementDataType
}

// Number is the value of the data entry.
func (i ServedItem) Number() (float64, bool) {
	if i.Data == nil || i.Data.Value == nil {
		return 0, false
	}
	return i.Data.Value.GetValue(), true
}

// State is the value state of the data entry: "absent" when it carries
// none, "none" without a data entry.
func (i ServedItem) State() string {
	switch {
	case i.Data == nil:
		return "none"
	case i.Data.ValueState == nil:
		return "absent"
	}
	return string(*i.Data.ValueState)
}

func (i ServedItem) String() string {
	v, ok := i.Number()
	return fmt.Sprintf("%s/%s phase=%q value=%v(%t) state=%s", i.Type, i.Scope, i.Phase, v, ok, i.State())
}

// readerState is the box's side of the MA use case.
type readerState struct {
	ma     *mamgcp.MGCP
	mu     sync.Mutex
	events map[eebusapi.EventType]int
}

func (b *Box) setupReader() {
	b.t.Helper()
	b.reader = &readerState{events: map[eebusapi.EventType]int{}}
	b.reader.ma = mamgcp.NewMGCP(b.entity, func(_ string, _ spineapi.DeviceRemoteInterface, _ spineapi.EntityRemoteInterface, ev eebusapi.EventType) {
		b.reader.mu.Lock()
		b.reader.events[ev]++
		b.reader.mu.Unlock()
	})
	if err := b.svc.AddUseCase(b.reader.ma); err != nil {
		b.t.Fatalf("box: ma/mgcp: %v", err)
	}
}

// StartReader makes the box a Monitoring Appliance after it is linked, as
// Options.Reader does before; the announcement then reaches the bridge as a
// change of the box's use case data. It does nothing when it already is.
func (b *Box) StartReader() {
	b.t.Helper()
	if b.reader == nil {
		b.setupReader()
	}
}

// Reader is the box's MA use case (Options.Reader), nil without it.
func (b *Box) Reader() *mamgcp.MGCP {
	if b.reader == nil {
		return nil
	}
	return b.reader.ma
}

// ReaderEvents counts the events of type ev the MA use case has raised.
func (b *Box) ReaderEvents(ev eebusapi.EventType) int {
	b.reader.mu.Lock()
	defer b.reader.mu.Unlock()
	return b.reader.events[ev]
}

// Served is the remote entity of type GridConnectionPointOfPremises the
// bridge serves, nil until the box has seen it.
func (b *Box) Served() spineapi.EntityRemoteInterface {
	for _, dev := range b.svc.LocalDevice().RemoteDevices() {
		for _, e := range dev.Entities() {
			if e.EntityType() == model.EntityTypeTypeGridConnectionPointOfPremises {
				return e
			}
		}
	}
	return nil
}

// servedClients are the box's clients of the served entity.
func (b *Box) servedClients() (*client.Measurement, *client.ElectricalConnection, error) {
	e := b.Served()
	if e == nil {
		return nil, nil, errors.New("eebustest: no served entity")
	}
	mc, err := client.NewMeasurement(b.entity, e)
	if err != nil {
		return nil, nil, err
	}
	ec, err := client.NewElectricalConnection(b.entity, e)
	if err != nil {
		return nil, nil, err
	}
	return mc, ec, nil
}

func (b *Box) servedItems(data func(model.MeasurementIdType) *model.MeasurementDataType) ([]ServedItem, error) {
	mc, ec, err := b.servedClients()
	if err != nil {
		return nil, err
	}
	descs, err := mc.GetDescriptionsForFilter(model.MeasurementDescriptionDataType{})
	if err != nil {
		return nil, err
	}
	conns, _ := ec.GetDescriptionsForFilter(model.ElectricalConnectionDescriptionDataType{})
	out := make([]ServedItem, 0, len(descs))
	for i := range descs {
		d := &descs[i]
		if d.MeasurementId == nil || d.MeasurementType == nil || d.ScopeType == nil {
			continue
		}
		it := ServedItem{ID: *d.MeasurementId, Type: *d.MeasurementType, Scope: *d.ScopeType, Unit: d.Unit}
		if ps, err := ec.GetParameterDescriptionsForFilter(model.ElectricalConnectionParameterDescriptionDataType{
			MeasurementId: d.MeasurementId,
		}); err == nil && len(ps) > 0 {
			if ps[0].AcMeasuredPhases != nil {
				it.Phase = *ps[0].AcMeasuredPhases
			}
			for j := range conns {
				if conns[j].ElectricalConnectionId != nil && ps[0].ElectricalConnectionId != nil &&
					*conns[j].ElectricalConnectionId == *ps[0].ElectricalConnectionId {
					it.Direction = conns[j].PositiveEnergyDirection
				}
			}
		}
		it.Data = data(it.ID)
		out = append(out, it)
	}
	return out, nil
}

// ServedItems are the served entity's measurements as the box holds them.
func (b *Box) ServedItems() ([]ServedItem, error) {
	mc, _, err := b.servedClients()
	if err != nil {
		return nil, err
	}
	return b.servedItems(func(id model.MeasurementIdType) *model.MeasurementDataType {
		d, err := mc.GetDataForId(id)
		if err != nil {
			return nil
		}
		return d
	})
}

// PollServed reads measurementListData of the served entity from the
// bridge and returns the items with what that one answer carries.
func (b *Box) PollServed() ([]ServedItem, error) {
	mc, _, err := b.servedClients()
	if err != nil {
		return nil, err
	}
	// the library's client falls back to the Generic client feature
	// (eebus-go: features/client/feature.go:190-193)
	feature := b.entity.FeatureOfTypeAndRole(model.FeatureTypeTypeMeasurement, model.RoleTypeClient)
	if feature == nil {
		feature = b.entity.FeatureOfTypeAndRole(model.FeatureTypeTypeGeneric, model.RoleTypeClient)
	}
	if feature == nil {
		return nil, errors.New("eebustest: no client feature")
	}
	remote := b.Remote()
	if remote == nil {
		return nil, errors.New("eebustest: no connection")
	}
	// The library notes a read as unanswered, and we register for its
	// answer, only after sending. An answer that is faster is missed, and
	// its note makes the next read a repetition that is not sent: take the
	// note back after every read, and read again if the answer was missed.
	for range 5 {
		answer := make(chan *model.MeasurementListDataType, 1)
		counter, err := mc.RequestData(nil, nil)
		if err != nil || counter == nil {
			return nil, fmt.Errorf("eebustest: read: %w", err)
		}
		if err := feature.AddResponseCallback(*counter, func(msg spineapi.ResponseMessage) {
			list, _ := msg.Data.(*model.MeasurementListDataType)
			answer <- list
		}); err != nil {
			return nil, err
		}
		var list *model.MeasurementListDataType
		select {
		case list = <-answer:
		case <-time.After(time.Second):
		}
		remote.Device().Sender().ProcessResponseForMsgCounterReference(counter)
		if list == nil {
			continue
		}
		return b.servedItems(func(id model.MeasurementIdType) *model.MeasurementDataType {
			for i := range list.MeasurementData {
				if d := &list.MeasurementData[i]; d.MeasurementId != nil && *d.MeasurementId == id {
					return d
				}
			}
			return nil
		})
	}
	return nil, errors.New("eebustest: no answer to five reads")
}
