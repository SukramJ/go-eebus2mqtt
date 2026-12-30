// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package eebus

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/enbility/eebus-go/usecases/cs/lpc"
	"github.com/enbility/eebus-go/usecases/cs/lpp"
	"github.com/enbility/eebus-go/usecases/ma/mgcp"
	"github.com/enbility/eebus-go/usecases/ma/mpc"
	spineapi "github.com/enbility/spine-go/api"
	"github.com/enbility/spine-go/model"

	"github.com/SukramJ/go-eebus2mqtt/internal/cs"
	"github.com/SukramJ/go-eebus2mqtt/internal/failsafe"
)

// DefaultStateInterval is the tick of Run when ControllerOptions leaves it
// zero (config STATE_INTERVAL, default 10 s).
const DefaultStateInterval = 10 * time.Second

// FailsafeStore keeps the failsafe values the box wrote; *failsafe.Store is
// the implementation. Save runs on a goroutine of the controller's own.
type FailsafeStore interface {
	Load() (failsafe.Written, error)
	Save(w failsafe.Written) error
}

// ControllerOptions configure the Controllable System adapter.
type ControllerOptions struct {
	Service *Service
	Store   FailsafeStore
	// Preset are the configured failsafe values; a value the box wrote
	// earlier (Store) wins. Without a production limit the nominal maximum
	// production is preset: the library would state 0 W to the box.
	Preset failsafe.Values
	// ConsumptionNominalMax is CONTRACTUAL_CONSUMPTION_NOMINAL_MAX,
	// ProductionNominalMax PRODUCTION_NOMINAL_MAX, both W.
	ConsumptionNominalMax, ProductionNominalMax float64
	ExitAfterDuration                           bool
	StateInterval                               time.Duration
	// GridServe serves a grid meter's values to the box as the MGCP grid
	// connection point; nil: off. It needs Options.GridConnectionPoint.
	GridServe *GridServeOptions
	// Now is the clock of the state machine; nil is time.Now.
	Now func() time.Time
	Log *slog.Logger
}

// Controller is the bridge's Controllable System for LPC and LPP: it feeds
// the eeBUS events into the state machine (internal/cs), answers the box's
// writes with the machine's verdicts and states deactivated limits back.
type Controller struct {
	svc      *Service
	store    FailsafeStore
	now      func() time.Time
	log      *slog.Logger
	interval time.Duration
	entity   spineapi.EntityLocalInterface
	m        *cs.Machine
	lpc      *lpc.LPC
	lpp      *lpp.LPP
	mgcp     *mgcp.MGCP
	mpc      *mpc.MPC
	caps     *captures
	gridRd   gridReader
	gcp      *gridServer // nil: serving off

	// stateMu is held around {approve + store + complete} of a write and around
	// the flush, so a statement cannot overwrite a limit just ACKed
	// (evcc f8b532c8a: hems/eebus/events.go:200-217, eebus.go:443-444), and one
	// write cannot come between another and its completion (complete.go).
	// Taken before fsMu.
	stateMu sync.Mutex
	known   lists
	stores  stores

	fsMu      sync.Mutex
	written   failsafe.Written
	values    failsafe.Values
	unsaved   *failsafe.Written // the newest values the saver has not taken yet
	save      chan struct{}
	saved     chan struct{} // closed when the saver has ended
	drained   chan struct{} // closed when the dispatcher has ended
	saveRetry time.Duration

	// gridMu serialises updateGrid: read and store are one step, so an
	// older snapshot never overwrites a newer one.
	gridMu sync.Mutex

	boxMu sync.Mutex
	guard string // SKI of the box that holds, or last held, the limit binding
	box   BoxState
	grid  Grid // the box's grid connection point (MGCP)
	unit  Grid // a monitored unit of the box's device (MPC)

	wake chan struct{}

	cbMu      sync.Mutex
	onChange  []func()
	onVerdict []func(VerdictRecord)
	verdicts  []VerdictRecord
	onLimit   []func(LimitChange)
	limits    []LimitChange
	changed   bool
	signal    chan struct{}
	done      chan struct{}
	closeOnce sync.Once

	lifeMu   sync.Mutex
	closed   bool
	inflight sync.WaitGroup
}

// NewController sets the use cases up and states the bridge's values to the
// box. A store that cannot be read is a start-up error.
func NewController(opts ControllerOptions) (*Controller, error) {
	if opts.Service == nil || opts.Store == nil {
		return nil, errors.New("eebus: controller needs a service and a store")
	}
	c := &Controller{
		svc:       opts.Service,
		store:     opts.Store,
		now:       opts.Now,
		log:       opts.Log,
		interval:  opts.StateInterval,
		entity:    opts.Service.Entity(),
		caps:      newCaptures(),
		wake:      make(chan struct{}, 1),
		signal:    make(chan struct{}, 1),
		done:      make(chan struct{}),
		saveRetry: defaultSaveRetry,
		save:      make(chan struct{}, 1),
		saved:     make(chan struct{}),
		drained:   make(chan struct{}),
	}
	if c.now == nil {
		c.now = time.Now
	}
	if c.log == nil {
		c.log = slog.Default()
	}
	if c.interval <= 0 {
		c.interval = DefaultStateInterval
	}
	if c.entity == nil {
		return nil, errors.New("eebus: service has no CEM entity")
	}

	w, err := c.store.Load()
	if err != nil {
		return nil, err
	}
	c.written = w
	preset := opts.Preset
	if preset.ProductionLimit == nil && opts.ProductionNominalMax > 0 {
		// A value has to be preconfigured, and the nominal maximum is one of
		// the specification's examples (LPP TS V1.0.0 §2.6.2.1 [LPP-021/1],
		// our reading; notes/lpc-lpp-facts.md §3).
		preset.ProductionLimit = &opts.ProductionNominalMax
	}
	c.values = failsafe.Resolve(preset, w)
	c.m = cs.New(cs.Config{
		FailsafeConsumption:  c.values.ConsumptionLimit,
		FailsafeProduction:   c.values.ProductionLimit,
		FailsafeDuration:     c.values.DurationMinimum,
		ProductionNominalMax: opts.ProductionNominalMax,
		ExitAfterDuration:    opts.ExitAfterDuration,
	}, c.now())

	// eebus-go: usecases/cs/lpc/usecase.go:43, cs/lpp/usecase.go:44
	c.lpc = lpc.NewLPC(c.entity, c.onEvent)
	if err := c.svc.AddUseCase(c.lpc); err != nil {
		return nil, fmt.Errorf("eebus: add LPC: %w", err)
	}
	c.lpp = lpp.NewLPP(c.entity, c.onEvent)
	if err := c.svc.AddUseCase(c.lpp); err != nil {
		return nil, fmt.Errorf("eebus: add LPP: %w", err)
	}
	// The Monitoring Appliance on the same entity, with its own callback
	// (eebus-go: usecases/ma/mgcp/usecase.go:24, ma/mpc/usecase.go:24).
	c.gridRd.log = c.log
	c.mgcp = mgcp.NewMGCP(c.entity, c.onGridEvent)
	if err := c.svc.AddUseCase(c.mgcp); err != nil {
		return nil, fmt.Errorf("eebus: add MGCP: %w", err)
	}
	c.mpc = mpc.NewMPC(c.entity, c.onGridEvent)
	if err := c.svc.AddUseCase(c.mpc); err != nil {
		return nil, fmt.Errorf("eebus: add MPC: %w", err)
	}
	if opts.GridServe != nil {
		g, err := newGridServer(c.svc.GridEntity(), *opts.GridServe, c.now(), c.log, c.onServeEvent)
		if err != nil {
			return nil, err
		}
		if err := c.svc.AddUseCase(g.uc); err != nil {
			return nil, fmt.Errorf("eebus: add the grid connection point: %w", err)
		}
		c.gcp = g
	}

	// State the values; the library starts all of them at 0 (eebus-go:
	// usecases/cs/lpc/usecase.go:309-339). The nominal max is always
	// stated; evcc states the one for consumption only when it is configured
	// (hems/eebus/eebus.go:170-186).
	steps := []struct {
		name string
		fn   func() error
	}{
		{"SetConsumptionNominalMax", func() error { return c.lpc.SetConsumptionNominalMax(opts.ConsumptionNominalMax) }},
		{"SetProductionNominalMax", func() error { return c.lpp.SetProductionNominalMax(opts.ProductionNominalMax) }},
		{"SetFailsafeConsumptionActivePowerLimit", func() error {
			return c.lpc.SetFailsafeConsumptionActivePowerLimit(c.values.ConsumptionLimit, true)
		}},
		{"SetFailsafeProductionActivePowerLimit", func() error {
			if c.values.ProductionLimit == nil {
				return nil
			}
			return c.lpp.SetFailsafeProductionActivePowerLimit(*c.values.ProductionLimit, true)
		}},
		{"LPC SetFailsafeDurationMinimum", func() error { return c.lpc.SetFailsafeDurationMinimum(c.values.DurationMinimum, true) }},
		{"LPP SetFailsafeDurationMinimum", func() error { return c.lpp.SetFailsafeDurationMinimum(c.values.DurationMinimum, true) }},
	}
	for _, s := range steps {
		if err := s.fn(); err != nil {
			return nil, fmt.Errorf("eebus: %s: %w", s.name, err)
		}
	}

	// The third approval callback on the LoadControl server feature
	// captures the raw write (pending.go).
	f := c.entity.FeatureOfTypeAndRole(model.FeatureTypeTypeLoadControl, model.RoleTypeServer)
	if f == nil {
		return nil, errors.New("eebus: no LoadControl server feature")
	}
	if err := f.AddWriteApprovalCallback(func(msg *spineapi.Message) {
		c.captureWrite(f, msg)
	}); err != nil {
		return nil, fmt.Errorf("eebus: capture callback: %w", err)
	}

	// the same for the failsafe values
	fc := c.entity.FeatureOfTypeAndRole(model.FeatureTypeTypeDeviceConfiguration, model.RoleTypeServer)
	if fc == nil {
		return nil, errors.New("eebus: no DeviceConfiguration server feature")
	}
	if err := fc.AddWriteApprovalCallback(func(msg *spineapi.Message) {
		if msg != nil {
			c.capture(fc, msg)
		}
	}); err != nil {
		return nil, fmt.Errorf("eebus: capture callback: %w", err)
	}
	c.known = lists{limits: c.storedLimits(), configs: c.storedConfigs()}

	if err := c.svc.LocalDevice().Events().Subscribe(writeWatcher{c}); err != nil {
		return nil, fmt.Errorf("eebus: write watcher: %w", err)
	}

	if err := c.svc.LocalDevice().Events().Subscribe(limitWatcher{c}); err != nil {
		return nil, fmt.Errorf("eebus: limit watcher: %w", err)
	}

	if err := c.svc.LocalDevice().Events().Subscribe(boxWatcher{c}); err != nil {
		return nil, fmt.Errorf("eebus: box watcher: %w", err)
	}

	go c.saver()
	go c.dispatch()
	return c, nil
}

// SKI is the bridge's own SKI.
func (c *Controller) SKI() string { return c.svc.SKI() }

// Machine is the state machine.
func (c *Controller) Machine() *cs.Machine { return c.m }

// Status is the observable state of one use case at the controller's clock.
func (c *Controller) Status(k cs.Kind) cs.Status { return c.m.Status(k, c.now()) }

// Grid is the snapshot of the box's grid connection point (MGCP); empty
// while no box is connected or the box offers none.
func (c *Controller) Grid() Grid {
	c.boxMu.Lock()
	defer c.boxMu.Unlock()
	return c.grid.clone()
}

// MonitoredUnit is the snapshot of a monitored unit on the box's device
// (MPC). It is read and tested only; no topic carries it.
func (c *Controller) MonitoredUnit() Grid {
	c.boxMu.Lock()
	defer c.boxMu.Unlock()
	return c.unit.clone()
}

// Box is what the bridge knows about the connected box.
func (c *Controller) Box() BoxState {
	c.boxMu.Lock()
	defer c.boxMu.Unlock()
	if c.box.ShipID == "" && c.box.SKI != "" {
		// The hub learns the SHIP id in the handshake, possibly after the
		// SPINE connection is up (ship-go: hub/hub_shipconnection.go:76-96);
		// the trust manager hears of it and wakes the coordinator.
		c.box.ShipID = c.svc.remoteShipID(c.box.SKI)
	}
	b := c.box
	b.UseCases = append([]string(nil), b.UseCases...)
	return b
}

// OnChange registers a callback run after state may have changed; calls
// are coalesced and run on the dispatcher goroutine, never on the approval
// path. Re-read Status in it.
func (c *Controller) OnChange(f func()) {
	c.cbMu.Lock()
	defer c.cbMu.Unlock()
	c.onChange = append(c.onChange, f)
}

// OnVerdict registers a callback for every answered write of a limit or of
// failsafe values, in order, on the dispatcher goroutine. Answers from
// before the first registration are kept for it, the newest
// maxEarlyVerdicts of them: the box may connect before the broker does.
func (c *Controller) OnVerdict(f func(VerdictRecord)) {
	c.cbMu.Lock()
	c.onVerdict = append(c.onVerdict, f)
	c.cbMu.Unlock()
	c.wakeDispatcher()
}

// OnLimitChange registers a callback for every change of the state or the
// limit in force, in order, on the dispatcher goroutine; a verdict is
// delivered before the change it caused. Changes from before the first
// registration, the start among them, are kept for it.
func (c *Controller) OnLimitChange(f func(LimitChange)) {
	c.cbMu.Lock()
	c.onLimit = append(c.onLimit, f)
	c.cbMu.Unlock()
	c.notify()
}

// SetTestLimit sets a simulated limit for ttl; see
// cs.Machine.SetTestLimit.
func (c *Controller) SetTestLimit(k cs.Kind, w float64, ttl time.Duration) bool {
	now := c.now()
	ok := c.m.SetTestLimit(k, w, now.Add(ttl), now)
	if ok {
		c.kick()
		c.notify()
	}
	return ok
}

// ClearTestLimit removes the simulated limit.
func (c *Controller) ClearTestLimit(k cs.Kind) {
	c.m.ClearTestLimit(k, c.now())
	c.kick()
	c.notify()
}

// Step evaluates the timer rules at now, states deactivated limits and
// signals OnChange.
func (c *Controller) Step(now time.Time) {
	c.m.Tick(now)
	c.flush()
	c.notify()
}

// Run ticks the machine at its next deadline, at most StateInterval apart,
// and after every event, until ctx ends. The loop lives here, not in the
// coordinator, because the statement must follow each tick.
func (c *Controller) Run(ctx context.Context) error {
	if c.gcp != nil {
		var wg sync.WaitGroup
		wg.Go(func() { c.runGrid(ctx) })
		defer wg.Wait()
	}
	for {
		now := c.now()
		wait := c.interval
		if d, ok := c.m.NextDeadline(now); ok {
			if until := d.Sub(now); until < wait {
				wait = until
			}
		}
		wait = max(wait, 0)
		t := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			t.Stop()
			return nil
		case <-t.C:
		case <-c.wake:
			t.Stop()
		}
		c.Step(c.now())
	}
}

// Close ignores further library events, waits for the running ones and
// stops the dispatcher goroutine. No registered callback is called
// afterwards. It returns once the last failsafe values are saved and
// the last verdicts and changes are delivered.
func (c *Controller) Close() {
	c.closeOnce.Do(func() {
		c.lifeMu.Lock()
		c.closed = true
		c.lifeMu.Unlock()
		c.inflight.Wait()
		_ = c.svc.LocalDevice().Events().Unsubscribe(writeWatcher{c})
		_ = c.svc.LocalDevice().Events().Unsubscribe(limitWatcher{c})
		_ = c.svc.LocalDevice().Events().Unsubscribe(boxWatcher{c})
		c.notify() // what a Status call changed since the last event
		close(c.done)
		<-c.saved
		<-c.drained
	})
}

// enter admits a library event unless the controller is closed; the caller
// calls c.inflight.Done when it returns true.
func (c *Controller) enter() bool {
	c.lifeMu.Lock()
	defer c.lifeMu.Unlock()
	if c.closed {
		return false
	}
	c.inflight.Add(1)
	return true
}

func (c *Controller) kick() {
	select {
	case c.wake <- struct{}{}:
	default:
	}
}

func (c *Controller) notify() {
	c.boxMu.Lock()
	ski := c.box.SKI
	c.boxMu.Unlock()
	c.cbMu.Lock()
	c.changed = true
	// Without a receiver the journal stays in the machine, which bounds it.
	// Taken under cbMu, so concurrent calls keep the machine's order.
	dropped := 0
	if len(c.onLimit) > 0 {
		var changes []cs.Change
		changes, dropped = c.m.TakeChanges()
		for i := range changes {
			ch := LimitChange{Change: changes[i], SKI: ski}
			if ch.Cause == cs.CauseInit {
				ch.SKI = "" // the start, before any box
			}
			c.limits = append(c.limits, ch)
		}
	}
	c.cbMu.Unlock()
	if dropped > 0 {
		c.log.Error("eebus: changes of the limit in force were dropped from the journal", "count", dropped)
	}
	c.wakeDispatcher()
}

func (c *Controller) wakeDispatcher() {
	select {
	case c.signal <- struct{}{}:
	default:
	}
}

// maxEarlyVerdicts bounds the answers kept while nobody receives them.
const maxEarlyVerdicts = 256

func (c *Controller) recordVerdict(r VerdictRecord) {
	c.cbMu.Lock()
	dropped := len(c.onVerdict) == 0 && len(c.verdicts) >= maxEarlyVerdicts
	if dropped {
		c.verdicts = slices.Delete(c.verdicts, 0, 1)
	}
	c.verdicts = append(c.verdicts, r)
	c.cbMu.Unlock()
	if dropped {
		c.log.Error("eebus: an answer to the box was dropped before anything received it")
	}
}

// dispatch runs the callbacks, fed by the 1-slot signal channel. What was
// recorded before Close is still delivered: the limitation log needs it.
func (c *Controller) dispatch() {
	defer close(c.drained)
	for {
		select {
		case <-c.done:
			c.deliver()
			return
		case <-c.signal:
			c.deliver()
		}
	}
}

// deliver hands one batch out: verdicts, then changes, then OnChange.
func (c *Controller) deliver() {
	c.cbMu.Lock()
	verdicts, limits, changed := c.verdicts, c.limits, c.changed
	c.limits, c.changed = nil, false
	if len(c.onVerdict) > 0 {
		c.verdicts = nil
	}
	onVerdict := slices.Clone(c.onVerdict)
	onLimit := slices.Clone(c.onLimit)
	onChange := slices.Clone(c.onChange)
	c.cbMu.Unlock()
	for i := range verdicts {
		for _, f := range onVerdict {
			f(verdicts[i])
		}
	}
	for i := range limits {
		for _, f := range onLimit {
			f(limits[i])
		}
	}
	if changed {
		for _, f := range onChange {
			f()
		}
	}
}
