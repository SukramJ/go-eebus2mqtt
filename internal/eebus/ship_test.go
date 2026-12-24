// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package eebus_test

import (
	"os"
	"testing"
	"time"

	"github.com/enbility/ship-go/mdns"

	"github.com/SukramJ/go-eebus2mqtt/internal/cs"
	"github.com/SukramJ/go-eebus2mqtt/internal/eebus"
	"github.com/SukramJ/go-eebus2mqtt/internal/eebus/eebustest"
	"github.com/SukramJ/go-eebus2mqtt/internal/failsafe"
)

// The one smoke test over real SHIP with mDNS: the box connects, discovers
// the bridge, its heartbeat reaches the machine and it sees the bridge's
// heartbeat. Skipped unless EEBUS_TEST_MDNS=1 (owner, 2026-12-21; evcc
// skips its mDNS-racy test in CI, server/eebus/test/pairing_test.go:113).
func TestSHIP_ConnectHeartbeat(t *testing.T) {
	if os.Getenv("EEBUS_TEST_MDNS") != "1" {
		t.Skip("needs multicast; set EEBUS_TEST_MDNS=1")
	}
	c, err := eebus.NewCertificate("go-eebus2mqtt", "EEBUS2MQTT_TEST")
	if err != nil {
		t.Fatal(err)
	}
	svc, err := eebus.New(eebus.Options{
		Identity:    eebus.Identity{Vendor: "SukramJ", Brand: "go-eebus2mqtt", Model: "Bridge", Serial: "0002"},
		Certificate: c,
		Port:        eebustest.FreePort(t),
		Mdns:        mdns.MdnsProviderSelectionAll,
	}, eebustest.NopReader{})
	if err != nil {
		t.Fatal(err)
	}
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
	box := eebustest.New(t, eebustest.Options{Port: eebustest.FreePort(t)})
	eebustest.LinkSHIP(t, svc, box)

	eventually(t, 60*time.Second, "box discovered the bridge over SHIP", box.Ready)
	eventually(t, 10*time.Second, "box sees the bridge's heartbeat", box.HeartbeatSeen)
	deadline := time.Now().Add(10 * time.Second)
	for ctl.Status(cs.LPC).Heartbeat.IsZero() {
		if time.Now().After(deadline) {
			t.Fatal("bridge saw no heartbeat of the box")
		}
		box.Heartbeat(true)
		time.Sleep(200 * time.Millisecond)
	}
}
