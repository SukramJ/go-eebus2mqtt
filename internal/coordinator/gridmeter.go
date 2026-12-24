// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package coordinator

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"sync"

	"sukramj.dev/go-hamqtt/publisher"
	mqtt "sukramj.dev/go-mqtt"

	"github.com/SukramJ/go-eebus2mqtt/internal/config"
	"github.com/SukramJ/go-eebus2mqtt/internal/eebus"
)

// gridInput is one input topic of the grid meter the bridge serves to the
// box (notes/s9b-guard-spec.md §4).
type gridInput struct {
	topic   string
	key     string // eebus.Meter… key
	convert func(float64) float64
}

// gridInputs maps the configured topics onto the wire's units and signs
// ([MGCP-001], MGCP TS V1.0.0 §2.6.1, our reading): W and A positive for
// consumption, energies in Wh, the feed-in energy negative.
func gridInputs(cfg *config.Config) []gridInput {
	same := func(v float64) float64 { return v }
	power := same
	if cfg.GridPowerInvert {
		power = func(v float64) float64 { return -v }
	}
	wh := 1000.0
	if cfg.GridEnergyUnit == "Wh" {
		wh = 1
	}
	all := []gridInput{
		{cfg.GridPowerTopic, eebus.MeterPower, power},
		{cfg.GridEnergyTopic, eebus.MeterEnergyConsumed, func(v float64) float64 { return v * wh }},
		// a counter that arrives negative is taken by magnitude (E9)
		{cfg.GridReturnEnergyTopic, eebus.MeterEnergyFeedIn, func(v float64) float64 { return -math.Abs(v) * wh }},
		{cfg.GridCurrentL1Topic, eebus.MeterCurrentL1, same},
		{cfg.GridCurrentL2Topic, eebus.MeterCurrentL2, same},
		{cfg.GridCurrentL3Topic, eebus.MeterCurrentL3, same},
		{cfg.GridVoltageL1Topic, eebus.MeterVoltageL1, same},
		{cfg.GridVoltageL2Topic, eebus.MeterVoltageL2, same},
		{cfg.GridVoltageL3Topic, eebus.MeterVoltageL3, same},
	}
	out := all[:0]
	for _, in := range all {
		if in.topic != "" {
			out = append(out, in)
		}
	}
	return out
}

// subscribeGridMeter subscribes the grid meter's topics, directly and not
// through the command router: they are foreign status topics.
func (c *Coordinator) subscribeGridMeter(ctx context.Context) error {
	if !c.deps.Cfg.GridServing() {
		return nil
	}
	for _, in := range gridInputs(c.deps.Cfg) {
		h := c.gridMeterHandler(in)
		if err := c.retryWithBackoff(ctx, "coordinator.subscribe_retry", func(ctx context.Context) error {
			_, err := c.deps.MQTT.Subscribe(ctx, in.topic, mqtt.QoS1, h)
			return err
		}, slog.String("filter", in.topic)); err != nil {
			return fmt.Errorf("coordinator: subscribe %s: %w", in.topic, err)
		}
	}
	return nil
}

// maxWireValue is the largest magnitude every value below it can be stated
// with on the wire: spine-go scales by up to 10^4 and converts to int64
// (spine-go: model/commondatatypes_additions.go:357-383).
const maxWireValue = float64(1<<63) / 1e4

var errNotStatable = errors.New("the value is too large to be stated to the control box")

// gridMeterHandler reads one topic's messages. A payload that is no number
// changes nothing and does not count as input; it is logged once per topic
// until a good one arrives.
func (c *Coordinator) gridMeterHandler(in gridInput) func(*mqtt.Message) {
	var mu sync.Mutex
	var refused, signWarned bool
	return func(msg *mqtt.Message) {
		// An empty retained payload is a cleared topic; ParseSet refuses it
		// like any other empty one.
		v, err := publisher.ParseSet(msg.Payload)
		var n float64
		if err == nil {
			n, err = v.Number(-math.MaxFloat64, math.MaxFloat64, 0)
		}
		w := in.convert(n)
		if err == nil && !(math.Abs(w) < maxWireValue) { // NaN too
			err = errNotStatable
		}
		mu.Lock()
		logRefused := err != nil && !refused
		refused = err != nil
		logSign := err == nil && in.key == eebus.MeterEnergyFeedIn && n < 0 && !signWarned
		signWarned = signWarned || logSign
		mu.Unlock()
		if logRefused {
			c.log.Warn("coordinator.grid_meter_payload", slog.String("topic", in.topic), slog.String("err", err.Error()))
		}
		if err != nil {
			return
		}
		if logSign {
			c.log.Warn("coordinator.grid_meter_sign", slog.String("topic", in.topic), slog.Float64("value", n),
				slog.String("hint", "the exported energy is expected as a positive counter; its magnitude is used"))
		}
		c.deps.Source.FeedGridMeter(in.key, w, !msg.Retain)
	}
}
