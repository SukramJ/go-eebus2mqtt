// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors. Portions derived from evcc, Copyright evcc.io (andig, naltatis, premultiply), MIT.

package eebus

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"time"

	eebusapi "github.com/enbility/eebus-go/api"
	ucapi "github.com/enbility/eebus-go/usecases/api"
	gcpmgcp "github.com/enbility/eebus-go/usecases/gcp/mgcp"
	spineapi "github.com/enbility/spine-go/api"
	"github.com/enbility/spine-go/model"
)

// Keys of the grid meter values the bridge serves to the box as the MGCP grid
// connection point. Units and signs are the wire's: W and A positive for
// consumption, Wh, the feed-in energy negative ([MGCP-001], MGCP TS V1.0.0
// §2.6.1, our reading).
const (
	MeterPower          = "power"
	MeterEnergyConsumed = "energy_consumed"
	MeterEnergyFeedIn   = "energy_feed_in"
	MeterCurrentL1      = "current_l1"
	MeterCurrentL2      = "current_l2"
	MeterCurrentL3      = "current_l3"
	MeterVoltageL1      = "voltage_l1"
	MeterVoltageL2      = "voltage_l2"
	MeterVoltageL3      = "voltage_l3"
)

// GridServeState is the state of the grid meter input.
type GridServeState string

// States of the grid meter input.
const (
	GridServeOff     GridServeState = "off"     // serving is not configured
	GridServeWaiting GridServeState = "waiting" // no live input yet
	GridServeLive    GridServeState = "live"    // input within the timeout
	GridServeStale   GridServeState = "stale"   // the box sees valueState error
)

// GridServeStates lists the states a serving bridge can report.
func GridServeStates() []GridServeState {
	return []GridServeState{GridServeWaiting, GridServeLive, GridServeStale}
}

// GridServeOptions turn serving on. Power and both energies are always
// served (eebus-go v0.8.0: usecases/gcp/mgcp/usecase.go:78-84).
type GridServeOptions struct {
	// Currents and Voltages select the phases L1..L3 that are announced:
	// only connected phases are delivered (MGCP TS V1.0.0 §2.4.6.1 *1, our
	// reading).
	Currents, Voltages [3]bool
	// Timeout without live input after which every value is restated with
	// valueState error.
	Timeout time.Duration
	// UpdateInterval bounds the updates to the box; the change to error after
	// Timeout, and back, goes out at once.
	UpdateInterval time.Duration
}

// GridServeStatus is what the coordinator publishes about serving.
type GridServeStatus struct {
	State GridServeState
	// Reader: the connected box announces MGCP as Monitoring Appliance. An
	// announcement, not proof of a subscription.
	Reader bool
}

type meterSample struct {
	value float64
	at    time.Time
}

type meterSetter func(v float64, at *time.Time, st *model.MeasurementValueStateType) ucapi.UpdateData

// gridServer feeds the grid connection point use case. It has its own loop
// and touches neither the state machine nor flush.
type gridServer struct {
	uc      *gcpmgcp.MGCP
	setters map[string]meterSetter // configured keys only
	opts    GridServeOptions
	log     *slog.Logger
	wake    chan struct{}

	stepMu sync.Mutex // one step at a time, so updates stay in order

	mu       sync.Mutex
	started  time.Time
	lastLive time.Time
	lastSent time.Time
	stale    bool
	values   map[string]meterSample
	dirty    map[string]bool
	reported GridServeState
}

func newGridServer(entity spineapi.EntityLocalInterface, opts GridServeOptions, now time.Time, log *slog.Logger, cb eebusapi.EntityEventCallback) (*gridServer, error) {
	if entity == nil {
		return nil, errors.New("eebus: service has no grid connection point entity")
	}
	if opts.Timeout <= 0 || opts.UpdateInterval <= 0 {
		return nil, errors.New("eebus: grid serving needs a timeout and an update interval")
	}
	// The values are a meter's; evcc states the same source for a copied
	// reading (evcc f8b532c8a: server/eebus/gcp.go:59).
	source := ptrTo(model.MeasurementValueSourceTypeMeasuredValue)
	phase := func(on bool) *model.MeasurementValueSourceType {
		if on {
			return source
		}
		return nil
	}
	var current *gcpmgcp.MonitorCurrentConfig
	if slices.Contains(opts.Currents[:], true) {
		current = &gcpmgcp.MonitorCurrentConfig{
			ValueSourcePhaseA: phase(opts.Currents[0]), ValueSourcePhaseB: phase(opts.Currents[1]), ValueSourcePhaseC: phase(opts.Currents[2]),
		}
	}
	var voltage *gcpmgcp.MonitorVoltageConfig
	if slices.Contains(opts.Voltages[:], true) {
		voltage = &gcpmgcp.MonitorVoltageConfig{
			ValueSourcePhaseA: phase(opts.Voltages[0]), ValueSourcePhaseB: phase(opts.Voltages[1]), ValueSourcePhaseC: phase(opts.Voltages[2]),
		}
	}
	uc, err := gcpmgcp.NewMGCP(entity, cb, nil,
		&gcpmgcp.MonitorPowerConfig{ValueSource: source},
		&gcpmgcp.MonitorEnergyConfig{ValueSourceProduction: source, ValueSourceConsumption: source},
		current, voltage, nil)
	if err != nil {
		return nil, fmt.Errorf("eebus: grid connection point: %w", err)
	}
	g := &gridServer{
		uc: uc, opts: opts, log: log, started: now,
		wake:     make(chan struct{}, 1),
		values:   map[string]meterSample{},
		dirty:    map[string]bool{},
		reported: GridServeWaiting,
	}
	energy := func(fn func(float64, *time.Time, *model.MeasurementValueStateType, *time.Time, *time.Time) ucapi.UpdateData) meterSetter {
		return func(v float64, at *time.Time, st *model.MeasurementValueStateType) ucapi.UpdateData {
			return fn(v, at, st, nil, nil)
		}
	}
	g.setters = map[string]meterSetter{
		MeterPower:          uc.UpdateDataPowerTotal,
		MeterEnergyConsumed: energy(uc.UpdateDataEnergyConsumed),
		MeterEnergyFeedIn:   energy(uc.UpdateDataEnergyFeedIn),
	}
	// A setter of a group that was not configured dereferences nil
	// (eebus-go v0.8.0: usecases/gcp/mgcp/public.go:297-312), so only the
	// configured ones are reachable.
	for i, s := range []struct {
		current, voltage string
		setA, setV       meterSetter
	}{
		{MeterCurrentL1, MeterVoltageL1, uc.UpdateDataCurrentPhaseA, uc.UpdateDataVoltagePhaseA},
		{MeterCurrentL2, MeterVoltageL2, uc.UpdateDataCurrentPhaseB, uc.UpdateDataVoltagePhaseB},
		{MeterCurrentL3, MeterVoltageL3, uc.UpdateDataCurrentPhaseC, uc.UpdateDataVoltagePhaseC},
	} {
		if opts.Currents[i] {
			g.setters[s.current] = s.setA
		}
		if opts.Voltages[i] {
			g.setters[s.voltage] = s.setV
		}
	}
	return g, nil
}

// feed takes one meter value. live is false for a retained message: it
// sets the value and does not renew the input's liveness.
func (g *gridServer) feed(key string, v float64, live bool, now time.Time) {
	if g.setters[key] == nil {
		return
	}
	g.mu.Lock()
	g.values[key] = meterSample{value: v, at: now}
	g.dirty[key] = true
	if live {
		g.lastLive = now
	}
	g.mu.Unlock()
	select {
	case g.wake <- struct{}{}:
	default:
	}
}

// expiry is the instant the input counts as stale: one liveness for the
// whole input, counted from the start until the first live value.
func (g *gridServer) expiry() time.Time {
	ref := g.lastLive
	if ref.IsZero() {
		ref = g.started
	}
	return ref.Add(g.opts.Timeout)
}

func (g *gridServer) state() GridServeState {
	switch {
	case len(g.values) == 0:
		return GridServeWaiting
	case g.stale:
		return GridServeStale
	case g.lastLive.IsZero():
		return GridServeWaiting
	}
	return GridServeLive
}

// step sends what is due and reports whether the state changed.
func (g *gridServer) step(now time.Time) bool {
	g.stepMu.Lock()
	defer g.stepMu.Unlock()

	g.mu.Lock()
	stale := !now.Before(g.expiry())
	turned := stale != g.stale
	if turned {
		g.stale = stale
		for k := range g.values {
			g.dirty[k] = true
		}
	}
	state := g.state()
	changed := state != g.reported
	g.reported = state
	var updates []ucapi.UpdateData
	var sent []string
	if len(g.dirty) > 0 && (turned || !now.Before(g.lastSent.Add(g.opts.UpdateInterval))) {
		// The state is always explicit: an update is a merge that keeps a
		// stored "error" when the element is missing (spine-go: model/update.go:1203-1240).
		st := ptrTo(model.MeasurementValueStateTypeNormal)
		if stale {
			st = ptrTo(model.MeasurementValueStateTypeError)
		}
		for k := range g.dirty {
			s := g.values[k]
			// one unsupported entry fails the whole Update
			// (eebus-go v0.8.0: usecases/gcp/mgcp/public.go:154-162)
			if u := g.setters[k](s.value, &s.at, st); u.Supported() {
				updates = append(updates, u)
			}
			sent = append(sent, k)
		}
		clear(g.dirty)
		g.lastSent = now
	}
	g.mu.Unlock()

	if len(updates) > 0 {
		if err := g.uc.Update(updates...); err != nil {
			g.log.Warn("eebus.grid_serve_update", slog.String("err", err.Error()))
			g.mu.Lock()
			for _, k := range sent {
				g.dirty[k] = true
			}
			g.mu.Unlock()
		}
	}
	if changed {
		g.log.Info("eebus.grid_serve_state", slog.String("state", string(state)))
	}
	return changed
}

// next is the time until step has something to do.
func (g *gridServer) next(now time.Time) time.Duration {
	g.mu.Lock()
	defer g.mu.Unlock()
	wait := time.Hour
	if !g.stale {
		wait = min(wait, g.expiry().Sub(now))
	}
	if len(g.dirty) > 0 {
		wait = min(wait, g.lastSent.Add(g.opts.UpdateInterval).Sub(now))
	}
	return max(wait, 0)
}

// FeedGridMeter takes one value of the grid meter in wire unit and sign
// (Meter… keys); live is false for a retained message. A key that is not
// served, or serving switched off, is ignored.
func (c *Controller) FeedGridMeter(key string, v float64, live bool) {
	if c.gcp != nil {
		c.gcp.feed(key, v, live, c.now())
	}
}

// StepGrid evaluates the grid meter input at now: due updates go to the
// box, values without live input are restated as invalid.
func (c *Controller) StepGrid(now time.Time) {
	if c.gcp != nil && c.gcp.step(now) {
		c.notify()
	}
}

// GridServe is the state of the served grid connection point.
func (c *Controller) GridServe() GridServeStatus {
	if c.gcp == nil {
		return GridServeStatus{State: GridServeOff}
	}
	c.gcp.mu.Lock()
	out := GridServeStatus{State: c.gcp.state()}
	c.gcp.mu.Unlock()
	if ski := c.Box().SKI; ski != "" {
		if dev := c.svc.LocalDevice().RemoteDeviceForSki(ski); dev != nil {
			out.Reader = announces(dev.UseCases(), model.UseCaseActorTypeMonitoringAppliance,
				model.UseCaseNameTypeMonitoringOfGridConnectionPoint)
		}
	}
	return out
}

func (c *Controller) runGrid(ctx context.Context) {
	for {
		t := time.NewTimer(c.gcp.next(c.now()))
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-t.C:
		case <-c.gcp.wake:
			t.Stop()
		}
		c.StepGrid(c.now())
	}
}

// onServeEvent follows the box's Monitoring Appliance announcement
// (eebus-go v0.8.0: usecases/gcp/mgcp/types.go:5-10).
func (c *Controller) onServeEvent(_ string, _ spineapi.DeviceRemoteInterface, _ spineapi.EntityRemoteInterface, _ eebusapi.EventType) {
	if !c.enter() {
		return
	}
	defer c.inflight.Done()
	c.notify()
}
