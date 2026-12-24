// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package eebus_test

import (
	"bytes"
	"testing"
	"time"

	"github.com/enbility/ship-go/mdns"

	"github.com/SukramJ/go-eebus2mqtt/internal/cs"
	"github.com/SukramJ/go-eebus2mqtt/internal/eebus"
	"github.com/SukramJ/go-eebus2mqtt/internal/eebus/eebustest"
	"github.com/SukramJ/go-eebus2mqtt/internal/failsafe"
)

// startShipSession runs a bridge with its controller and a box that dials
// it over real SHIP without multicast, until the controller knows the box.
func startShipSession(t *testing.T, opts eebustest.Options) (*eebus.Controller, *eebustest.ShipBox) {
	t.Helper()
	port := eebustest.FreePort(t)
	box := eebustest.NewShipBox(t, opts)
	svc := newBridgeService(t, func(o *eebus.Options) {
		o.Port = port
		o.Mdns = mdns.MdnsProviderSelectionGoZeroConfOnly
	})
	ctl, err := eebus.NewController(eebus.ControllerOptions{
		Service:               svc,
		Store:                 failsafe.NewStore(t.TempDir()),
		Preset:                failsafe.Values{ConsumptionLimit: failsafeConsumption, DurationMinimum: failsafeDuration},
		ConsumptionNominalMax: nominalMax,
		ProductionNominalMax:  productionNominalMax,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(ctl.Close)
	svc.RegisterRemote(box.SKI(), "")
	if err := svc.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(svc.Shutdown)
	start := time.Now()
	box.Dial(svc.SKI(), port)
	eventually(t, shipWithin, "box connected over SHIP", func() bool { return ctl.Box().Connected && box.Box.Ready() })
	t.Logf("SPINE over SHIP without multicast after %s", time.Since(start).Round(time.Millisecond))
	return ctl, box
}

// heartbeatOverSHIP starts the box's heartbeat until the bridge has seen
// one, as rig.heartbeatOn: one sent before the bridge's subscription
// arrived is lost, and the next follows only after 58 s.
func heartbeatOverSHIP(t *testing.T, ctl *eebus.Controller, box *eebustest.ShipBox) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for ctl.Status(cs.LPC).Heartbeat.IsZero() {
		if time.Now().After(deadline) {
			notifies := 0
			for _, m := range box.Sent() {
				if bytes.Contains(m, []byte(`"cmdClassifier":"notify"`)) && bytes.Contains(m, []byte("deviceDiagnosisHeartbeatData")) {
					notifies++
				}
			}
			t.Fatalf("bridge saw no heartbeat of the box over SHIP; the box sent %d", notifies)
		}
		box.Box.Heartbeat(true)
		time.Sleep(200 * time.Millisecond)
	}
}

// The box announces brand, model, serial and SHIP id; the controller has
// them, also after the box is gone.
func TestShipBox_IdentityOfTheBox(t *testing.T) {
	ctl, box := startShipSession(t, eebustest.Options{})
	eventually(t, 5*time.Second, "identity of the box", func() bool {
		b := ctl.Box()
		return b.Brand != "" && b.Model != "" && b.Serial != "" && b.ShipID != ""
	})
	b := ctl.Box()
	if b.SKI != box.SKI() || b.Brand != "Demo" || b.Model != "ControlBox" || b.ShipID != "Demo-ShipPeer-"+box.SKI()[:8] {
		t.Errorf("box = %+v", b)
	}
	heartbeatOverSHIP(t, ctl, box)
}
