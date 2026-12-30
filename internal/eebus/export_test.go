// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package eebus

import (
	"time"

	eebusapi "github.com/enbility/eebus-go/api"
	"github.com/enbility/ship-go/logging"

	"github.com/SukramJ/go-eebus2mqtt/internal/cs"
)

// ReadLimit exposes the tolerant reader to the tests of package eebus_test.
func (c *Controller) ReadLimit(k cs.Kind) (cs.Limit, error) { return readLimit(c.entity, k) }

// SetLibClock replaces the clock of the logger InstallLogging installed.
func SetLibClock(now func() time.Time) {
	if l, ok := logging.Log().(*libLogger); ok {
		l.mu.Lock()
		defer l.mu.Unlock()
		l.now = now
	}
}

// SetSaveRetry sets when a failed save is tried again; before any write.
func (c *Controller) SetSaveRetry(d time.Duration) {
	c.fsMu.Lock()
	defer c.fsMu.Unlock()
	c.saveRetry = d
}

// Configuration is the running service's configuration.
func (s *Service) Configuration() *eebusapi.Configuration { return s.svc.Configuration() }

// HoldState stops every decision until release is called.
func (c *Controller) HoldState() (release func()) {
	c.stateMu.Lock()
	return c.stateMu.Unlock
}

// StoreFailsafeConsumption leaves w stored in the library as a write does that
// has not been taken over yet.
func (c *Controller) StoreFailsafeConsumption(w float64) {
	if err := c.lpc.SetFailsafeConsumptionActivePowerLimit(w, true); err != nil {
		panic(err)
	}
}

// Settle waits until the write being answered is done with, its list completed.
func (c *Controller) Settle() {
	c.stateMu.Lock()
	c.stateMu.Unlock() //nolint:gocritic,staticcheck // nothing to do but wait
}
