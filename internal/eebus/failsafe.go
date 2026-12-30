// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors. Portions derived from evcc, Copyright evcc.io (andig, naltatis, premultiply), MIT.

package eebus

import (
	"context"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/enbility/eebus-go/features/server"
	"github.com/enbility/spine-go/model"

	"github.com/SukramJ/go-eebus2mqtt/internal/cs"
	"github.com/SukramJ/go-eebus2mqtt/internal/failsafe"
)

type failsafeKey int

const (
	failsafeConsumption failsafeKey = iota
	failsafeProduction
	failsafeDuration
)

// failsafeWritten takes over the failsafe values of a stored write. Only the
// ones it carried count as written by the box: the others may be the configured
// ones, which must stay changeable. The library reports a write when it has
// stored it, so nothing else needs to be known about it, not even the message
// that was approved. Caller holds stateMu.
func (c *Controller) failsafeWritten(data *model.DeviceConfigurationKeyValueListDataType) {
	dc, err := server.NewDeviceConfiguration(c.entity)
	if err != nil {
		c.log.Error("eebus: failsafe values not taken over", "error", err)
		return
	}
	for _, e := range data.DeviceConfigurationKeyValueData {
		if e.KeyId == nil || e.Value == nil {
			continue
		}
		d, err := dc.GetKeyValueDescriptionFoKeyId(*e.KeyId)
		if err != nil || d.KeyName == nil {
			continue // not one of ours
		}
		switch *d.KeyName {
		case model.DeviceConfigurationKeyNameTypeFailsafeConsumptionActivePowerLimit:
			c.takeOverFailsafe(failsafeConsumption)
		case model.DeviceConfigurationKeyNameTypeFailsafeProductionActivePowerLimit:
			c.takeOverFailsafe(failsafeProduction)
		case model.DeviceConfigurationKeyNameTypeFailsafeDurationMinimum:
			c.takeOverFailsafe(failsafeDuration)
		default:
		}
	}
}

// takeOverFailsafe takes a failsafe value the box wrote: read the getter
// (eebus-go: usecases/cs/lpc/public.go:166, :215; cs/lpp/public.go:168),
// drop an invalid value (evcc f8b532c8a: hems/eebus/events.go:363-397 does so
// for the limits, and takes the duration unchecked at :399-423), persist it and hand the machine all three values in force.
// Caller holds stateMu.
func (c *Controller) takeOverFailsafe(key failsafeKey) {
	c.fsMu.Lock()
	defer c.fsMu.Unlock()

	switch key {
	case failsafeConsumption:
		v, _, err := c.lpc.FailsafeConsumptionActivePowerLimit()
		c.stated.consumption = v
		if err != nil || invalidWatts(v) {
			c.log.Error("eebus: failsafe consumption limit dropped", "value", v, "error", err)
			return
		}
		c.written.ConsumptionLimit = &v
		c.values.ConsumptionLimit = v
	case failsafeProduction:
		v, _, err := c.lpp.FailsafeProductionActivePowerLimit()
		c.stated.production = v
		if err != nil || invalidWatts(v) {
			c.log.Error("eebus: failsafe production limit dropped", "value", v, "error", err)
			return
		}
		c.written.ProductionLimit = &v
		p := v
		c.values.ProductionLimit = &p
	case failsafeDuration:
		d, _, err := c.lpc.FailsafeDurationMinimum()
		c.stated.duration = d
		if err != nil || d < failsafe.MinDuration || d > failsafe.MaxDuration {
			c.log.Error("eebus: failsafe duration minimum dropped", "value", d, "error", err)
			return
		}
		s := int64(d / time.Second)
		c.written.DurationMinimum = &s
		c.values.DurationMinimum = d
	}

	now := c.now()
	c.written.Updated = now.UTC()
	// This runs on the library's event goroutine, for a clamped duration
	// before the box has its answer: the disk is the saver's.
	c.queueSave()
	if !c.m.SetFailsafe(c.values.ConsumptionLimit, c.values.ProductionLimit, c.values.DurationMinimum, now) {
		c.log.Error("eebus: failsafe values refused by the state machine",
			"consumption", c.values.ConsumptionLimit, "duration", c.values.DurationMinimum)
	}
}

// clampDuration sets the failsafe duration minimum to its maximum on both
// use cases and takes it over; it counts as written, because the box asked for
// the change.
func (c *Controller) clampDuration() {
	for name, set := range map[string]func(time.Duration, bool) error{
		"LPC": c.lpc.SetFailsafeDurationMinimum,
		"LPP": c.lpp.SetFailsafeDurationMinimum,
	} {
		if err := set(cs.MaxFailsafeDuration, true); err != nil {
			c.log.Error("eebus: SetFailsafeDurationMinimum", "use_case", name, "error", err)
		}
	}
	c.takeOverFailsafe(failsafeDuration)
}

// queueSave hands the written values to the saver; caller holds fsMu.
func (c *Controller) queueSave() {
	w := c.written
	c.unsaved = &w
	select {
	case c.save <- struct{}{}:
	default:
	}
}

// statedFailsafe are the failsafe values as the library holds them.
type statedFailsafe struct {
	consumption, production float64
	duration                time.Duration
}

// readFailsafe reads the values the library holds; one it can't read is 0.
func (c *Controller) readFailsafe() statedFailsafe {
	var s statedFailsafe
	s.consumption, _, _ = c.lpc.FailsafeConsumptionActivePowerLimit()
	s.production, _, _ = c.lpp.FailsafeProductionActivePowerLimit()
	s.duration, _, _ = c.lpc.FailsafeDurationMinimum()
	return s
}

// stateFailsafe states v to the box. Without a production limit that is 0 W,
// what the library starts at (eebus-go: usecases/cs/lpp/usecase.go:309-311).
// The duration is one value of both use cases.
func (c *Controller) stateFailsafe(v failsafe.Values) error {
	var production float64
	if v.ProductionLimit != nil {
		production = *v.ProductionLimit
	}
	if err := c.lpc.SetFailsafeConsumptionActivePowerLimit(v.ConsumptionLimit, true); err != nil {
		return fmt.Errorf("SetFailsafeConsumptionActivePowerLimit: %w", err)
	}
	if err := c.lpp.SetFailsafeProductionActivePowerLimit(production, true); err != nil {
		return fmt.Errorf("SetFailsafeProductionActivePowerLimit: %w", err)
	}
	if err := c.lpc.SetFailsafeDurationMinimum(v.DurationMinimum, true); err != nil {
		return fmt.Errorf("LPC SetFailsafeDurationMinimum: %w", err)
	}
	if err := c.lpp.SetFailsafeDurationMinimum(v.DurationMinimum, true); err != nil {
		return fmt.Errorf("LPP SetFailsafeDurationMinimum: %w", err)
	}
	return nil
}

// Errors of ResetFailsafe.
var (
	// ErrFailsafeChanged: the values have changed since the caller saw them,
	// mostly because the box wrote one. Nothing was changed.
	ErrFailsafeChanged = errors.New("the failsafe values have changed since the page showed them; look at them and try again")
	// ErrFailsafeNotSaved: the configured values are in force, but the file
	// still holds the earlier ones. The saver keeps trying.
	ErrFailsafeNotSaved = errors.New("the configured failsafe values are in force, but not saved")
)

// FailsafeWritten is what the box wrote of the failsafe values in force, and
// the error of the last attempt to save it, nil when it is on the disk or on
// its way.
func (c *Controller) FailsafeWritten() (failsafe.Written, error) {
	c.fsMu.Lock()
	defer c.fsMu.Unlock()
	return c.written, c.saveErr
}

// ResetFailsafe returns all three failsafe values to the configured ones, at
// once in the machine and towards the box, and waits until that is saved or ctx
// ends. seen is the Updated of the FailsafeWritten the caller decided on: a
// value the box has written since is kept, and the answer is ErrFailsafeChanged.
func (c *Controller) ResetFailsafe(ctx context.Context, seen time.Time) error {
	if !c.enter() {
		return errors.New("the bridge is stopping")
	}
	saved, err := c.resetFailsafe(seen)
	if err == nil {
		c.flush() // a shorter duration can end the failsafe (T6b)
		c.kick()
		c.notify()
	}
	c.inflight.Done()
	if err != nil {
		return err
	}
	select {
	case err = <-saved:
	case <-ctx.Done():
		err = ctx.Err()
	}
	if err != nil {
		return fmt.Errorf("%w: %w", ErrFailsafeNotSaved, err)
	}
	return nil
}

func (c *Controller) resetFailsafe(seen time.Time) (saved <-chan error, err error) {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	c.fsMu.Lock()
	written, before := c.written, c.values
	c.fsMu.Unlock() // both change under stateMu only

	// A write the library has stored and acknowledged reaches failsafeWritten on
	// a goroutine of its own. Setting the values before that would replace the
	// box's value, and the bridge would then take its own for the box's.
	if !written.Updated.Equal(seen) || len(c.untaken) > 0 || c.readFailsafe() != c.stated {
		return nil, ErrFailsafeChanged
	}

	if written.ConsumptionLimit != nil || written.ProductionLimit != nil || written.DurationMinimum != nil {
		err := c.stateFailsafe(c.preset)
		if err != nil {
			err = errors.Join(err, c.stateFailsafe(before))
		}
		c.stated = c.readFailsafe()
		c.complete() // remembers them for the next whole write
		if err != nil {
			return nil, fmt.Errorf("eebus: the configured failsafe values were not set: %w", err)
		}
		c.recordReset()
		c.log.Warn("eebus: failsafe values returned to the configured ones",
			"consumption_before", before.ConsumptionLimit, "consumption", c.preset.ConsumptionLimit,
			"production_before", optional(before.ProductionLimit), "production", optional(c.preset.ProductionLimit),
			"duration_before", before.DurationMinimum, "duration", c.preset.DurationMinimum)
	}

	c.fsMu.Lock()
	defer c.fsMu.Unlock()
	now := c.now()
	c.values = c.preset
	c.written = failsafe.Written{Updated: now.UTC()}
	done := make(chan error, 1)
	c.waiting = append(c.waiting, done)
	c.queueSave()
	if !c.m.SetFailsafe(c.values.ConsumptionLimit, c.values.ProductionLimit, c.values.DurationMinimum, now) {
		c.log.Error("eebus: failsafe values refused by the state machine",
			"consumption", c.values.ConsumptionLimit, "duration", c.values.DurationMinimum)
	}
	return done, nil
}

// recordReset records the return to the configured values, for both use cases
// and ahead of the change it causes. Caller holds stateMu.
func (c *Controller) recordReset() {
	now := c.now()
	w := cs.ConfigWrite{Consumption: &c.preset.ConsumptionLimit, Production: c.preset.ProductionLimit, Duration: &c.preset.DurationMinimum}
	for _, k := range []cs.Kind{cs.LPC, cs.LPP} {
		st := c.m.Status(k, now)
		c.recordVerdict(VerdictRecord{
			Kind: k, At: now, Verdict: cs.Verdict{Accept: true},
			State: st.State, Effective: st.Effective,
			Config: true, Write: w, Reset: true,
		})
	}
}

// optional is a limit for the log.
func optional(w *float64) any {
	if w == nil {
		return "none"
	}
	return *w
}

func invalidWatts(v float64) bool { return math.IsNaN(v) || math.IsInf(v, 0) || v < 0 }

// defaultSaveRetry is when a failed save is tried again.
const defaultSaveRetry = 30 * time.Second

// saver persists the newest failsafe values until Close, the last ones
// included. A failed save is repeated until one succeeds.
func (c *Controller) saver() {
	defer close(c.saved)
	var retry <-chan time.Time
	for ended := false; !ended; {
		select {
		case <-c.save:
		case <-retry:
		case <-c.done:
			ended = true
		}
		c.fsMu.Lock()
		w, waiting := c.unsaved, c.waiting
		c.unsaved, c.waiting = nil, nil
		c.fsMu.Unlock()
		if w == nil {
			continue
		}
		retry = nil
		err := c.store.Save(*w)
		c.fsMu.Lock()
		c.saveErr = err
		if err != nil && c.unsaved == nil {
			c.unsaved = w
		}
		wait := c.saveRetry
		c.fsMu.Unlock()
		for _, done := range waiting {
			done <- err // buffered
		}
		if err != nil {
			c.log.Error("eebus: persisting the failsafe values failed", "error", err)
			retry = time.After(wait)
		}
	}
}
