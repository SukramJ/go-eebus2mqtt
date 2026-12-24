// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package coordinator

import (
	"context"
	"errors"
	"log/slog"
	"math"

	"sukramj.dev/go-hamqtt/publisher"

	"github.com/SukramJ/go-eebus2mqtt/internal/cs"
	"github.com/SukramJ/go-eebus2mqtt/internal/hass"
	"github.com/SukramJ/go-eebus2mqtt/internal/trace"
)

// The three commands of plan §6. No command changes a limit, a failsafe
// value or trust: the test limit is cs's simulated limit (D8), which only
// ever tightens and expires after TEST_LIMIT_TTL.
var (
	errUnknownCommand  = errors.New("unknown command")
	errNegativeLimit   = errors.New("a test limit is a positive power in W, 0 clears it")
	errTestLimitRefuse = errors.New("test limit refused")
	errNoTrace         = errors.New("no trace available")
)

// onSet handles `<name>/set/<own>/cs/<key>` (pattern go-keba2mqtt:
// internal/coordinator/write.go:214-250).
func (c *Coordinator) onSet(_ context.Context, cmd publisher.Command, v publisher.SetValue) {
	if len(cmd.Wildcards) != 3 || cmd.Wildcards[0] != c.own {
		return
	}
	group, key := cmd.Wildcards[1], cmd.Wildcards[2]
	var err error
	switch {
	case group == hass.GroupCS[0] && key == hass.CmdTrace:
		err = c.setTrace(v)
	case group == hass.GroupCS[0] && key == hass.CmdTestLimit:
		err = c.setTestLimit(cs.LPC, v)
	case group == hass.GroupCS[0] && key == hass.CmdTestLimitLPP:
		err = c.setTestLimit(cs.LPP, v)
	default:
		err = errUnknownCommand
	}
	if err != nil {
		// mqtt-smarthome §3.3: a rejected request is logged at warn with
		// its topic and payload.
		c.log.Warn("coordinator.set_rejected", slog.String("topic", cmd.Topic),
			slog.String("payload", string(cmd.Payload)), slog.String("err", err.Error()))
		return
	}
	c.log.Info("coordinator.set", slog.String("topic", cmd.Topic), slog.String("payload", string(cmd.Payload)))
	c.Wake()
}

func (c *Coordinator) setTrace(v publisher.SetValue) error {
	on, err := v.Bool()
	if err != nil {
		return err
	}
	if c.deps.Trace == nil {
		return errNoTrace
	}
	err = c.deps.Trace.Set(on, "mqtt")
	if errors.Is(err, trace.ErrNotSaved) {
		c.log.Warn("coordinator.trace_not_saved", slog.String("err", err.Error()))
		return nil
	}
	return err
}

func (c *Coordinator) setTestLimit(k cs.Kind, v publisher.SetValue) error {
	// Read unclamped: Number clamps to its bounds, and a negative value
	// clamped to 0 would clear the limit instead of being refused.
	w, err := v.Number(-math.MaxFloat64, math.MaxFloat64, 0)
	if err != nil {
		return err
	}
	switch {
	case w < 0:
		return errNegativeLimit
	case w == 0:
		c.deps.Source.ClearTestLimit(k)
	default:
		if !c.deps.Source.SetTestLimit(k, w, c.deps.Cfg.TestLimitTTL) {
			return errTestLimitRefuse
		}
	}
	return nil
}
