// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package coordinator

import (
	"log/slog"
	"testing"
	"time"

	"github.com/enbility/ship-go/mdns"

	"sukramj.dev/go-hamqtt/publisher"
	hagomqtt "sukramj.dev/go-hamqtt/publisher/gomqtt"

	"github.com/SukramJ/go-eebus2mqtt/internal/cs"
	"github.com/SukramJ/go-eebus2mqtt/internal/eebus"
	"github.com/SukramJ/go-eebus2mqtt/internal/eebus/eebustest"
	"github.com/SukramJ/go-eebus2mqtt/internal/evcc"
	"github.com/SukramJ/go-eebus2mqtt/internal/failsafe"
	"github.com/SukramJ/go-eebus2mqtt/internal/hass"
)

var _ Source = (*eebus.Controller)(nil)

// TestFakeBoxToTopics (guard spec §4): a pipe-linked fake control box
// writes an active limit of 6000 W after its heartbeat; the evcc topics
// follow through the real adapter — maxconsumptionpower 6000, limit true.
func TestFakeBoxToTopics(t *testing.T) {
	cert, err := eebus.NewCertificate("go-eebus2mqtt", "EEBUS2MQTT_TEST")
	if err != nil {
		t.Fatal(err)
	}
	svc, err := eebus.New(eebus.Options{
		Identity:    eebus.Identity{Vendor: "SukramJ", Brand: "go-eebus2mqtt", Model: "Bridge", Serial: "0001"},
		Certificate: cert,
		Mdns:        mdns.MdnsProviderSelectionTestSetup,
	}, eebustest.NopReader{})
	if err != nil {
		t.Fatal(err)
	}
	cfg := loadConfig(t, "")
	ctrl, err := eebus.NewController(eebus.ControllerOptions{
		Service: svc,
		Store:   failsafe.NewStore(t.TempDir()),
		Preset: failsafe.Values{
			ConsumptionLimit: cfg.FailsafeConsumptionActivePowerLimit,
			ProductionLimit:  cfg.FailsafeProductionActivePowerLimit,
			DurationMinimum:  cfg.FailsafeDurationMinimum,
		},
		ConsumptionNominalMax: cfg.ContractualConsumptionNominalMax,
		ProductionNominalMax:  cfg.ProductionNominalMax,
		StateInterval:         cfg.StateInterval,
		Log:                   slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(ctrl.Close)

	broker := newStubMQTT()
	log := slog.New(slog.DiscardHandler)
	haCfg := HARuntimeConfig(cfg, log)
	newRT := func() *publisher.Runtime { return publisher.New(hagomqtt.Split(broker, broker), haCfg) }
	rt := newRT()
	f := &fixture{
		c: New(Deps{
			Cfg: cfg, Source: ctrl, MQTT: broker, Logger: log,
			NewHARuntime: newRT, StatePlane: publisher.StateFor(rt, StateConfig(cfg, log)),
		}),
		broker: broker, cfg: cfg,
	}
	f.run(t)

	box := eebustest.New(t, eebustest.Options{})
	link := eebustest.LinkPipe(svc.LocalDevice(), svc.SKI(), box.Device(), box.SKI())
	t.Cleanup(link.Unlink)
	// Readiness and heartbeat as the adapter's own rig waits for them
	// (internal/eebus/rig_test.go: waitReady, heartbeatOn): starting the
	// box's heartbeat sends one at once, the next only after 58 s.
	eventually(t, "box ready and bound", func() bool {
		remote := svc.LocalDevice().RemoteDeviceForSki(box.SKI())
		return box.Ready() && remote != nil &&
			len(svc.LocalDevice().BindingManager().BindingsForRemoteDevice(remote)) == 2
	})
	deadline := time.Now().Add(5 * time.Second)
	for ctrl.Status(cs.LPC).Heartbeat.IsZero() {
		if time.Now().After(deadline) {
			t.Fatal("bridge saw no heartbeat of the box")
		}
		box.Heartbeat(true)
		time.Sleep(50 * time.Millisecond)
	}

	v, active := 6000.0, true
	if r := box.WriteLimit(cs.LPC, eebustest.Write{Value: &v, Active: &active}); r.ErrorNumber != 0 || r.TimedOut {
		t.Fatalf("write: %s", r)
	}
	topic := func(k string) string { return hass.StateTopic(cfg.MQTTTopic, svc.SKI(), hass.GroupEVCCHEMS, k) }
	eventually(t, "maxconsumptionpower 6000", func() bool {
		v, _ := broker.val(topic(evcc.KeyMaxConsumptionPower))
		return v == 6000.0
	})
	if v, _ := broker.val(topic(evcc.KeyLimit)); v != true {
		t.Errorf("limit = %v, want true", v)
	}
	if v, _ := broker.val(hass.StateTopic(cfg.MQTTTopic, svc.SKI(), hass.GroupLPC, hass.KeyState)); v != string(cs.Limited) {
		t.Errorf("lpc/state = %v, want limited", v)
	}
}
