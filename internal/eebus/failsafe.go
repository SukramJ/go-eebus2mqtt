// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors. Portions derived from evcc, Copyright evcc.io (andig, naltatis, premultiply), MIT.

package eebus

import (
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
func (c *Controller) takeOverFailsafe(key failsafeKey) {
	c.fsMu.Lock()
	defer c.fsMu.Unlock()

	switch key {
	case failsafeConsumption:
		v, _, err := c.lpc.FailsafeConsumptionActivePowerLimit()
		if err != nil || invalidWatts(v) {
			c.log.Error("eebus: failsafe consumption limit dropped", "value", v, "error", err)
			return
		}
		c.written.ConsumptionLimit = &v
		c.values.ConsumptionLimit = v
	case failsafeProduction:
		v, _, err := c.lpp.FailsafeProductionActivePowerLimit()
		if err != nil || invalidWatts(v) {
			c.log.Error("eebus: failsafe production limit dropped", "value", v, "error", err)
			return
		}
		c.written.ProductionLimit = &v
		p := v
		c.values.ProductionLimit = &p
	case failsafeDuration:
		d, _, err := c.lpc.FailsafeDurationMinimum()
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
	w := c.written
	c.unsaved = &w
	select {
	case c.save <- struct{}{}:
	default:
	}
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

func invalidWatts(v float64) bool { return math.IsNaN(v) || math.IsInf(v, 0) || v < 0 }

// defaultSaveRetry is when a failed save is tried again.
const defaultSaveRetry = 30 * time.Second

// saver persists the newest failsafe values the box wrote until Close, the
// last ones included. A failed save is repeated until one succeeds.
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
		w := c.unsaved
		c.unsaved = nil
		c.fsMu.Unlock()
		if w == nil {
			continue
		}
		retry = nil
		if err := c.store.Save(*w); err != nil {
			c.log.Error("eebus: persisting the failsafe values failed", "error", err)
			c.fsMu.Lock()
			if c.unsaved == nil {
				c.unsaved = w
			}
			wait := c.saveRetry
			c.fsMu.Unlock()
			retry = time.After(wait)
		}
	}
}
