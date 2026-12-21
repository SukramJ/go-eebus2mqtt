// SPDX-License-Identifier: MIT
// Copyright (C) 2026 SukramJ

package eebus

import "github.com/SukramJ/go-eebus2mqtt/internal/cs"

// ReadLimit exposes the tolerant reader to the tests of package eebus_test.
func (c *Controller) ReadLimit(k cs.Kind) (cs.Limit, error) { return readLimit(c.entity, k) }
