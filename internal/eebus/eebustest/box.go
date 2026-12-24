// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors. Portions derived from evcc, Copyright evcc.io (andig, naltatis, premultiply), MIT. Portions derived from eebus-go, Copyright 2022 Andreas Linde & Timo Vogel, Copyright 2023-2024 Andreas Linde, MIT.

// Package eebustest is a fake Energy Guard (control box) for tests: an
// eebus-go service with the EG use cases LPC and LPP, modelled on evcc
// f8b532c8a: server/eebus/test/controlbox.go:49-93, and a SHIP-less pipe link
// to the bridge. As options it adds a grid connection point (gcp/mgcp) and a
// monitored unit (mu/mpc), see grid.go.
package eebustest

import (
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	eebusapi "github.com/enbility/eebus-go/api"
	"github.com/enbility/eebus-go/features/client"
	"github.com/enbility/eebus-go/service"
	"github.com/enbility/eebus-go/usecases/eg/lpc"
	"github.com/enbility/eebus-go/usecases/eg/lpp"
	gcpmgcp "github.com/enbility/eebus-go/usecases/gcp/mgcp"
	mumpc "github.com/enbility/eebus-go/usecases/mu/mpc"
	shipapi "github.com/enbility/ship-go/api"
	"github.com/enbility/ship-go/cert"
	"github.com/enbility/ship-go/mdns"
	spineapi "github.com/enbility/spine-go/api"
	"github.com/enbility/spine-go/model"
	"github.com/enbility/spine-go/util"

	"github.com/SukramJ/go-eebus2mqtt/internal/cs"
	"github.com/SukramJ/go-eebus2mqtt/internal/eebus"
)

// ResultTimeout bounds the wait for a write's result; above the library's
// 10 s approval timeout (spine-go: spine/feature_local.go:46).
const ResultTimeout = 15 * time.Second

// Options shape the box.
type Options struct {
	// EntityType of the box's entities; the zero value is GridGuard
	// (evcc: server/eebus/test/controlbox.go:71).
	EntityType model.EntityTypeType
	// Entities is the number of such entities, default 1. The use cases
	// live on the first; each further one carries only a DeviceDiagnosis
	// server, so the bridge sees several heartbeat sources.
	Entities int
	// NoHeartbeat stops the box's heartbeat after set-up.
	NoHeartbeat bool
	// Port is the SHIP port, used by LinkSHIP only.
	Port int
	// Grid adds a grid connection point on its own entity (grid.go); nil:
	// none.
	Grid *GridOptions
	// Monitored adds a monitored unit on its own entity (grid.go); nil:
	// none.
	Monitored *MonitoredOptions
	// Reader makes the box a Monitoring Appliance for MGCP on its first
	// entity (reader.go); false: it is not.
	Reader bool
}

// Box is the fake control box.
type Box struct {
	t      testing.TB
	svc    *service.Service
	ski    string
	entity spineapi.EntityLocalInterface
	guards []spineapi.EntityLocalInterface
	lpc    *lpc.LPC
	lpp    *lpp.LPP

	gridEntity      spineapi.EntityLocalInterface
	gcp             *gcpmgcp.MGCP
	monitoredEntity spineapi.EntityLocalInterface
	mpc             *mumpc.MPC
	reader          *readerState

	mu         sync.Mutex
	results    map[resultKey]Result
	heartbeats []time.Time
}

// Result is the answer to a write: the error number and description of the
// result the bridge sent (eebus-go: usecases/internal/loadcontrol.go:194-203).
type Result struct {
	ErrorNumber model.ErrorNumberType
	Description string
	Elapsed     time.Duration // wall time from send to result
	TimedOut    bool          // no result within ResultTimeout
}

func (r Result) String() string {
	if r.TimedOut {
		return "no result"
	}
	return fmt.Sprintf("error %d %q", r.ErrorNumber, r.Description)
}

// New creates and sets up a box; it is not started.
func New(tb testing.TB, opts Options) *Box {
	tb.Helper()
	t := tb
	if opts.EntityType == "" {
		opts.EntityType = model.EntityTypeTypeGridGuard
	}
	if opts.Entities == 0 {
		opts.Entities = 1
	}
	certificate, err := cert.CreateCertificate("Demo", "Demo", "DE", "Demo-Unit-01")
	if err != nil {
		t.Fatal(err)
	}
	ski, err := eebus.SKI(certificate)
	if err != nil {
		t.Fatal(err)
	}
	b := &Box{t: t, ski: ski, results: map[resultKey]Result{}}

	// unique per instance (evcc: server/eebus/test/controlbox.go:64-65)
	serial := ski[:8]
	entityTypes := make([]model.EntityTypeType, opts.Entities)
	for i := range entityTypes {
		entityTypes[i] = opts.EntityType
	}
	port := opts.Port
	if port == 0 {
		port = eebus.DefaultPort
	}
	cfg, err := eebusapi.NewConfiguration(
		"Demo", "Demo", "ControlBox", serial,
		[]shipapi.DeviceCategoryType{shipapi.DeviceCategoryTypeGridConnectionHub},
		model.DeviceTypeTypeElectricitySupplySystem,
		entityTypes,
		port, certificate, 60*time.Second, nil, nil,
	)
	if err != nil {
		t.Fatal(err)
	}
	cfg.SetAlternateIdentifier("Demo-ControlBox-" + serial)
	cfg.SetMdnsProviderSelection(mdns.MdnsProviderSelectionAll)

	b.svc = service.NewService(cfg, NopReader{})
	if err := b.svc.Setup(); err != nil {
		t.Fatal(err)
	}

	entities := b.svc.LocalDevice().Entities()
	var own []spineapi.EntityLocalInterface
	for _, e := range entities {
		if e.EntityType() == opts.EntityType {
			own = append(own, e)
		}
	}
	if len(own) != opts.Entities {
		t.Fatalf("box: %d entities of type %s, want %d", len(own), opts.EntityType, opts.Entities)
	}
	b.entity, b.guards = own[0], own
	b.lpc = lpc.NewLPC(b.entity, nil)
	if err := b.svc.AddUseCase(b.lpc); err != nil {
		t.Fatal(err)
	}
	b.lpp = lpp.NewLPP(b.entity, nil)
	if err := b.svc.AddUseCase(b.lpp); err != nil {
		t.Fatal(err)
	}
	for _, e := range own[1:] {
		f := e.GetOrAddFeature(model.FeatureTypeTypeDeviceDiagnosis, model.RoleTypeServer)
		f.AddFunctionType(model.FunctionTypeDeviceDiagnosisHeartbeatData, true, false)
	}
	if opts.Grid != nil {
		b.setupGrid(*opts.Grid)
	}
	if opts.Monitored != nil {
		b.setupMonitored(*opts.Monitored)
	}
	if opts.Reader {
		b.setupReader()
	}

	// The EG talks through its Generic client feature (eebus-go:
	// features/client/feature.go:190-193); results arrive there.
	generic := b.entity.FeatureOfTypeAndRole(model.FeatureTypeTypeGeneric, model.RoleTypeClient)
	if generic == nil {
		t.Fatal("box: no Generic client")
	}
	generic.AddResultCallback(b.onResult)
	if err := b.svc.LocalDevice().Events().Subscribe(b); err != nil {
		t.Fatal(err)
	}
	if opts.NoHeartbeat {
		b.Heartbeat(false)
	}
	return b
}

// GuardEntity is the box's i-th entity of Options.EntityType; the use
// cases live on the first.
func (b *Box) GuardEntity(i int) spineapi.EntityLocalInterface { return b.guards[i] }

// SKI is the box's SKI.
func (b *Box) SKI() string { return b.ski }

// Device is the box's local SPINE device.
func (b *Box) Device() spineapi.DeviceLocalInterface { return b.svc.LocalDevice() }

// Service is the box's eebus-go service (LinkSHIP).
func (b *Box) Service() *service.Service { return b.svc }

// Heartbeat starts or stops the box's heartbeat (eebus-go:
// usecases/eg/lpc/public.go:242, :249). Starting sends one at once.
func (b *Box) Heartbeat(on bool) {
	if on {
		b.lpc.StartHeartbeat()
		return
	}
	b.lpc.StopHeartbeat()
	for _, e := range b.svc.LocalDevice().Entities() {
		if hm := e.HeartbeatManager(); hm != nil {
			hm.StopHeartbeat()
		}
	}
}

// Remote is the bridge entity the box's LPC found, or nil.
func (b *Box) Remote() spineapi.EntityRemoteInterface {
	for _, s := range b.lpc.RemoteEntitiesScenarios() {
		if s.Entity != nil {
			return s.Entity
		}
	}
	return nil
}

// RemoteLPP is the bridge entity the box's LPP found, or nil.
func (b *Box) RemoteLPP() spineapi.EntityRemoteInterface {
	for _, s := range b.lpp.RemoteEntitiesScenarios() {
		if s.Entity != nil {
			return s.Entity
		}
	}
	return nil
}

// Ready reports whether the box knows the bridge's limit descriptions and
// failsafe keys of both use cases, the condition for its writes.
func (b *Box) Ready() bool {
	r := b.Remote()
	if r == nil {
		return false
	}
	lc, err := client.NewLoadControl(b.entity, r)
	if err != nil {
		return false
	}
	for _, k := range []cs.Kind{cs.LPC, cs.LPP} {
		if _, err := b.limitID(lc, k); err != nil {
			return false
		}
	}
	dc, err := client.NewDeviceConfiguration(b.entity, r)
	if err != nil {
		return false
	}
	for _, key := range []model.DeviceConfigurationKeyNameType{
		model.DeviceConfigurationKeyNameTypeFailsafeConsumptionActivePowerLimit,
		model.DeviceConfigurationKeyNameTypeFailsafeProductionActivePowerLimit,
		model.DeviceConfigurationKeyNameTypeFailsafeDurationMinimum,
	} {
		if _, err := b.keyID(dc, key); err != nil {
			return false
		}
	}
	return true
}

// The box's own record of its bindings cannot be used: spine-go sends a
// binding request from the NodeManagement feature (spine-go:
// spine/send.go:347-356), so the result reaches NodeManagement, while the
// callback that records the binding waits on the client feature
// (spine/feature_local.go:603-605, :725-758). Check the bridge's
// BindingManager instead.

func direction(k cs.Kind) model.EnergyDirectionType {
	if k == cs.LPP {
		return model.EnergyDirectionTypeProduce
	}
	return model.EnergyDirectionTypeConsume
}

// limitID is the bridge's limit id of k, the filter of eebus-go:
// usecases/eg/lpc/public.go:92-96 (LPP: direction Produce).
func (b *Box) limitID(lc *client.LoadControl, k cs.Kind) (model.LoadControlLimitIdType, error) {
	descs, err := lc.GetLimitDescriptionsForFilter(model.LoadControlLimitDescriptionDataType{
		LimitType:      util.Ptr(model.LoadControlLimitTypeTypeSignDependentAbsValueLimit),
		LimitDirection: util.Ptr(direction(k)),
		ScopeType:      util.Ptr(model.ScopeTypeTypeActivePowerLimit),
	})
	if err != nil || len(descs) != 1 || descs[0].LimitId == nil {
		return 0, errors.New("eebustest: limit description not available")
	}
	return *descs[0].LimitId, nil
}

func (b *Box) keyID(dc *client.DeviceConfiguration, key model.DeviceConfigurationKeyNameType) (model.DeviceConfigurationKeyIdType, error) {
	descs, err := dc.GetKeyValueDescriptionsForFilter(model.DeviceConfigurationKeyValueDescriptionDataType{KeyName: &key})
	if err != nil || len(descs) != 1 || descs[0].KeyId == nil {
		return 0, fmt.Errorf("eebustest: key %s not available", key)
	}
	return *descs[0].KeyId, nil
}

func (b *Box) onResult(msg spineapi.ResponseMessage) {
	r, ok := msg.Data.(*model.ResultDataType)
	if !ok {
		return
	}
	res := Result{}
	if r.ErrorNumber != nil {
		res.ErrorNumber = *r.ErrorNumber
	}
	if r.Description != nil {
		res.Description = string(*r.Description)
	}
	b.mu.Lock()
	b.results[resultKey{msg.DeviceRemote, msg.MsgCounterReference}] = res
	b.mu.Unlock()
}

// resultKey tells results apart per remote device: a relinked bridge is a
// new remote device whose message counters start again.
type resultKey struct {
	device  spineapi.DeviceRemoteInterface
	counter model.MsgCounterType
}

func (b *Box) wait(device spineapi.DeviceRemoteInterface, counter *model.MsgCounterType, sent time.Time) Result {
	deadline := sent.Add(ResultTimeout)
	for time.Now().Before(deadline) {
		b.mu.Lock()
		r, ok := b.results[resultKey{device, *counter}]
		b.mu.Unlock()
		if ok {
			r.Elapsed = time.Since(sent)
			return r
		}
		time.Sleep(2 * time.Millisecond)
	}
	return Result{TimedOut: true, Elapsed: time.Since(sent)}
}

// DeleteForm is how a write deletes the limit's duration.
type DeleteForm int

// Delete forms.
const (
	NoDelete DeleteForm = iota
	// DeleteEndTime: elements timePeriod{endTime}, the form of the
	// specification's example (LPC TS §3.4.1.4).
	DeleteEndTime
	// DeleteTimePeriod: elements timePeriod{}, what eebus-go's own EG
	// sends (eebus-go: usecases/internal/loadcontrol.go:181-188).
	DeleteTimePeriod
)

func (d DeleteForm) String() string {
	switch d {
	case DeleteEndTime:
		return "endTime"
	case DeleteTimePeriod:
		return "timePeriod"
	default:
		return "none"
	}
}

// Write is a partial limit write; nil fields are not sent. Value is the
// wire value (LPP limits are negative on the wire).
type Write struct {
	Value          *float64
	Scaled         *model.ScaledNumberType // sent as it is, instead of Value
	Active         *bool
	Duration       *time.Duration
	DeleteDuration DeleteForm
}

// WriteLimit sends w as a partial write through the client LoadControl
// helper (eebus-go: features/client/loadcontrol.go:65-121) and waits for
// the result.
func (b *Box) WriteLimit(k cs.Kind, w Write) Result {
	b.t.Helper()
	lc, id := b.loadControl(k)
	item := model.LoadControlLimitDataType{LimitId: &id, IsLimitActive: w.Active}
	if w.Value != nil {
		item.Value = model.NewScaledNumberType(*w.Value)
	}
	if w.Scaled != nil {
		item.Value = w.Scaled
	}
	if w.Duration != nil {
		item.TimePeriod = &model.TimePeriodType{EndTime: model.NewAbsoluteOrRelativeTimeTypeFromDuration(*w.Duration)}
	}
	var sel *model.LoadControlLimitListDataSelectorsType
	var elem *model.LoadControlLimitDataElementsType
	switch w.DeleteDuration {
	case DeleteEndTime:
		sel = &model.LoadControlLimitListDataSelectorsType{LimitId: &id}
		elem = &model.LoadControlLimitDataElementsType{TimePeriod: &model.TimePeriodElementsType{EndTime: &model.ElementTagType{}}}
	case DeleteTimePeriod:
		sel = &model.LoadControlLimitListDataSelectorsType{LimitId: &id}
		elem = &model.LoadControlLimitDataElementsType{TimePeriod: &model.TimePeriodElementsType{}}
	case NoDelete:
	}
	sent := time.Now()
	counter, err := lc.WriteLimitData([]model.LoadControlLimitDataType{item}, sel, elem)
	if err != nil {
		b.t.Fatalf("box: write limit: %v", err)
	}
	return b.wait(b.Remote().Device(), counter, sent)
}

// WriteFullList sends item as the whole limit list, without any filter, as
// a raw SPINE write (spine-go: api/sender.go:34). item.LimitId is set to
// the limit of k when nil.
func (b *Box) WriteFullList(k cs.Kind, item model.LoadControlLimitDataType) Result {
	b.t.Helper()
	_, id := b.loadControl(k)
	if item.LimitId == nil {
		item.LimitId = &id
	}
	r := b.Remote()
	local := b.entity.FeatureOfTypeAndRole(model.FeatureTypeTypeGeneric, model.RoleTypeClient)
	remote := r.FeatureOfTypeAndRole(model.FeatureTypeTypeLoadControl, model.RoleTypeServer)
	cmd := model.CmdType{LoadControlLimitListData: &model.LoadControlLimitListDataType{
		LoadControlLimitData: []model.LoadControlLimitDataType{item},
	}}
	sent := time.Now()
	counter, err := r.Device().Sender().Write(local.Address(), remote.Address(), cmd)
	if err != nil {
		b.t.Fatalf("box: write full list: %v", err)
	}
	return b.wait(r.Device(), counter, sent)
}

func (b *Box) loadControl(k cs.Kind) (*client.LoadControl, model.LoadControlLimitIdType) {
	b.t.Helper()
	r := b.Remote()
	if r == nil {
		b.t.Fatal("box: bridge not discovered")
	}
	lc, err := client.NewLoadControl(b.entity, r)
	if err != nil {
		b.t.Fatalf("box: %v", err)
	}
	id, err := b.limitID(lc, k)
	if err != nil {
		b.t.Fatal(err)
	}
	return lc, id
}

func (b *Box) writeKey(key model.DeviceConfigurationKeyNameType, v model.DeviceConfigurationKeyValueValueType) Result {
	b.t.Helper()
	r := b.Remote()
	if r == nil {
		b.t.Fatal("box: bridge not discovered")
	}
	dc, err := client.NewDeviceConfiguration(b.entity, r)
	if err != nil {
		b.t.Fatalf("box: %v", err)
	}
	id, err := b.keyID(dc, key)
	if err != nil {
		b.t.Fatal(err)
	}
	sent := time.Now()
	counter, err := dc.WriteKeyValues([]model.DeviceConfigurationKeyValueDataType{{KeyId: &id, Value: &v}})
	if err != nil {
		b.t.Fatalf("box: write %s: %v", key, err)
	}
	return b.wait(r.Device(), counter, sent)
}

// WriteFailsafeLimit writes the failsafe limit of k, positive watts for both
// use cases, the write of eebus-go: usecases/eg/lpc/public.go:134 (LPP
// namesake), with a result.
func (b *Box) WriteFailsafeLimit(k cs.Kind, w float64) Result {
	key := model.DeviceConfigurationKeyNameTypeFailsafeConsumptionActivePowerLimit
	if k == cs.LPP {
		key = model.DeviceConfigurationKeyNameTypeFailsafeProductionActivePowerLimit
	}
	return b.writeKey(key, model.DeviceConfigurationKeyValueValueType{ScaledNumber: model.NewScaledNumberType(w)})
}

// WriteFailsafeDuration writes the failsafe duration minimum, the write of
// eebus-go: usecases/eg/lpc/public.go:199 without its client-side range
// check (:204-206), so values above 24 h reach the bridge.
func (b *Box) WriteFailsafeDuration(d time.Duration) Result {
	return b.writeKey(model.DeviceConfigurationKeyNameTypeFailsafeDurationMinimum,
		model.DeviceConfigurationKeyValueValueType{Duration: model.NewDurationType(d)})
}

// Limit is a limit as the box reads it, wire sign.
type Limit struct {
	Value       float64
	HasValue    bool
	Active      bool
	Duration    time.Duration // remaining
	HasDuration bool          // timePeriod.endTime present
}

// ReadLimit reads the bridge's limit of k as the box's view holds it — the
// read of eebus-go: usecases/eg/lpc/public.go:29 without its value
// requirement, and telling an absent duration from 0.
func (b *Box) ReadLimit(k cs.Kind) (Limit, error) {
	lc, id := b.loadControl(k)
	d, err := lc.GetLimitDataForId(id)
	if err != nil || d == nil {
		return Limit{}, errors.New("eebustest: limit data not available")
	}
	var l Limit
	if d.Value != nil {
		l.Value, l.HasValue = d.Value.GetValue(), true
	}
	l.Active = d.IsLimitActive != nil && *d.IsLimitActive
	if d.TimePeriod != nil && d.TimePeriod.EndTime != nil {
		l.HasDuration = true
		if dur, err := d.TimePeriod.GetDuration(); err == nil {
			l.Duration = dur
		}
	}
	return l, nil
}

// ReadNominalMax reads the bridge's nominal max of k (eebus-go:
// usecases/eg/lpc/public.go:271, LPP namesake).
func (b *Box) ReadNominalMax(k cs.Kind) (float64, error) {
	if k == cs.LPP {
		return b.lpp.ProductionNominalMax(b.RemoteLPP())
	}
	return b.lpc.ConsumptionNominalMax(b.Remote())
}

// ReadFailsafeLimit reads the bridge's failsafe limit of k.
func (b *Box) ReadFailsafeLimit(k cs.Kind) (float64, error) {
	if k == cs.LPP {
		return b.lpp.FailsafeProductionActivePowerLimit(b.RemoteLPP())
	}
	return b.lpc.FailsafeConsumptionActivePowerLimit(b.Remote())
}

// ReadFailsafeDuration reads the bridge's failsafe duration minimum.
func (b *Box) ReadFailsafeDuration() (time.Duration, error) {
	return b.lpc.FailsafeDurationMinimum(b.Remote())
}

// HeartbeatSeen reports a heartbeat of the bridge within 2 minutes
// (eebus-go: usecases/eg/lpc/public.go:258).
func (b *Box) HeartbeatSeen() bool {
	r := b.Remote()
	return r != nil && b.lpc.IsHeartbeatWithinDuration(r)
}

// HandleEvent records when a heartbeat notify of the bridge arrives.
func (b *Box) HandleEvent(p spineapi.EventPayload) {
	if _, ok := p.Data.(*model.DeviceDiagnosisHeartbeatDataType); !ok || p.EventType != spineapi.EventTypeDataChange ||
		p.CmdClassifier == nil || *p.CmdClassifier != model.CmdClassifierTypeNotify {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.heartbeats = append(b.heartbeats, time.Now())
}

// HeartbeatTimes is the wall-clock receipt of every heartbeat notify of the
// bridge.
func (b *Box) HeartbeatTimes() []time.Time {
	b.mu.Lock()
	defer b.mu.Unlock()
	return slices.Clone(b.heartbeats)
}

// Characteristics are the bridge's ElectricalConnection characteristics as
// the box's view holds them.
func (b *Box) Characteristics() []model.ElectricalConnectionCharacteristicDataType {
	r := b.Remote()
	if r == nil {
		return nil
	}
	f := r.FeatureOfTypeAndRole(model.FeatureTypeTypeElectricalConnection, model.RoleTypeServer)
	if f == nil {
		return nil
	}
	d, ok := f.DataCopy(model.FunctionTypeElectricalConnectionCharacteristicListData).(*model.ElectricalConnectionCharacteristicListDataType)
	if !ok || d == nil {
		return nil
	}
	return d.ElectricalConnectionCharacteristicData
}

// Clock is a manual clock for ControllerOptions.Now.
type Clock struct {
	mu sync.Mutex
	t  time.Time
}

// NewClock starts a clock at t.
func NewClock(t time.Time) *Clock { return &Clock{t: t} }

// Now is the clock's time.
func (c *Clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

// Set sets the clock.
func (c *Clock) Set(t time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = t
}

// Advance moves the clock forward.
func (c *Clock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

// NopReader is a service reader that ignores every event.
type NopReader struct{}

var _ eebusapi.ServiceReaderInterface = NopReader{}

// RemoteServiceConnected implements the service reader.
func (NopReader) RemoteServiceConnected(eebusapi.ServiceInterface, shipapi.ServiceIdentity) {}

// RemoteServiceDisconnected implements the service reader.
func (NopReader) RemoteServiceDisconnected(eebusapi.ServiceInterface, shipapi.ServiceIdentity) {}

// VisibleRemoteMdnsServicesUpdated implements the service reader.
func (NopReader) VisibleRemoteMdnsServicesUpdated(eebusapi.ServiceInterface, []shipapi.RemoteMdnsService) {
}

// ServiceUpdated implements the service reader.
func (NopReader) ServiceUpdated(shipapi.ServiceIdentity) {}

// ServicePairingDetailUpdate implements the service reader.
func (NopReader) ServicePairingDetailUpdate(shipapi.ServiceIdentity, *shipapi.ConnectionStateDetail) {
}

// ServiceAutoTrusted implements the service reader.
func (NopReader) ServiceAutoTrusted(eebusapi.ServiceInterface, shipapi.ServiceIdentity) {}

// ServiceAutoTrustFailed implements the service reader.
func (NopReader) ServiceAutoTrustFailed(eebusapi.ServiceInterface, shipapi.ServiceIdentity, error) {
}

// ServiceAutoTrustRemoved implements the service reader.
func (NopReader) ServiceAutoTrustRemoved(eebusapi.ServiceInterface, shipapi.ServiceIdentity, string) {
}

// ShapeDuration is the duration a shape carries, 60 s (HL-LPC V1.0.2
// §6.11.3).
const ShapeDuration = 60 * time.Second

// Shape is one limit-write message shape of HL-LPC V1.0.2 §6.11.4
// (Table 11, MSG_01…17): which elements it carries. Active nil carries no
// isLimitActive; Delete deletes the duration, Duration carries
// ShapeDuration.
type Shape struct {
	Name     string
	Value    bool
	Active   *bool
	Delete   bool
	Duration bool
}

var (
	on  = true
	off = false
)

// Shapes are the 17 message shapes.
var Shapes = [17]Shape{
	{Name: "MSG_01", Value: true},
	{Name: "MSG_02", Active: &on},
	{Name: "MSG_03", Active: &off},
	{Name: "MSG_04", Delete: true},
	{Name: "MSG_05", Duration: true},
	{Name: "MSG_06", Value: true, Active: &on},
	{Name: "MSG_07", Value: true, Active: &off},
	{Name: "MSG_08", Value: true, Delete: true},
	{Name: "MSG_09", Value: true, Duration: true},
	{Name: "MSG_10", Active: &on, Delete: true},
	{Name: "MSG_11", Active: &on, Duration: true},
	{Name: "MSG_12", Active: &off, Delete: true},
	{Name: "MSG_13", Active: &off, Duration: true},
	{Name: "MSG_14", Value: true, Active: &on, Delete: true},
	{Name: "MSG_15", Value: true, Active: &on, Duration: true},
	{Name: "MSG_16", Value: true, Active: &off, Delete: true},
	{Name: "MSG_17", Value: true, Active: &off, Duration: true},
}

// Write is the shape as a write of wireValue; form is the delete form of a
// delete shape.
func (s Shape) Write(wireValue float64, form DeleteForm) Write {
	var w Write
	if s.Value {
		w.Value = &wireValue
	}
	if s.Active != nil {
		a := *s.Active
		w.Active = &a
	}
	if s.Duration {
		d := ShapeDuration
		w.Duration = &d
	}
	if s.Delete {
		w.DeleteDuration = form
	}
	return w
}
