// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package eebus_test

import (
	"testing"
	"time"

	eebusapi "github.com/enbility/eebus-go/api"
	cslpc "github.com/enbility/eebus-go/usecases/cs/lpc"
	cslpp "github.com/enbility/eebus-go/usecases/cs/lpp"
	"github.com/enbility/ship-go/mdns"

	"github.com/SukramJ/go-eebus2mqtt/internal/eebus"
	"github.com/SukramJ/go-eebus2mqtt/internal/eebus/eebustest"
)

// newBridgeService is the bridge's service, set up but not started. mods
// change its options before it is created.
func newBridgeService(t *testing.T, mods ...func(*eebus.Options)) *eebus.Service {
	t.Helper()
	c, err := eebus.NewCertificate("go-eebus2mqtt", "EEBUS2MQTT_TEST")
	if err != nil {
		t.Fatal(err)
	}
	opts := eebus.Options{
		Identity:    eebus.Identity{Vendor: "SukramJ", Brand: "go-eebus2mqtt", Model: "Bridge", Serial: "0001"},
		Certificate: c,
		Mdns:        mdns.MdnsProviderSelectionTestSetup,
	}
	for _, mod := range mods {
		mod(&opts)
	}
	s, err := eebus.New(opts, eebustest.NopReader{})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func eventually(t *testing.T, within time.Duration, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(within)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("%s: not within %s", what, within)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func hasEntity(list []eebusapi.RemoteEntityScenarios) bool {
	for _, s := range list {
		if s.Entity != nil {
			return true
		}
	}
	return false
}

// Two back-to-back local devices complete discovery over the pipe link:
// each side reports the other's use cases. Source: (d), a session we run
// ourselves — this test is the measurement (notes/s5-s6-guard-spec.md §2,
// §5 item 1). Also measured: the box's binding requests reach the bridge.
func TestPipe_Discovers(t *testing.T) {
	bridge := newBridgeService(t)
	csLPC := cslpc.NewLPC(bridge.Entity(), nil)
	if err := bridge.AddUseCase(csLPC); err != nil {
		t.Fatal(err)
	}
	csLPP := cslpp.NewLPP(bridge.Entity(), nil)
	if err := bridge.AddUseCase(csLPP); err != nil {
		t.Fatal(err)
	}

	box := eebustest.New(t, eebustest.Options{})
	link := eebustest.LinkPipe(bridge.LocalDevice(), bridge.SKI(), box.Device(), box.SKI())
	t.Cleanup(link.Unlink)

	eventually(t, 5*time.Second, "bridge sees the box's LPC and LPP", func() bool {
		return hasEntity(csLPC.RemoteEntitiesScenarios()) && hasEntity(csLPP.RemoteEntitiesScenarios())
	})
	eventually(t, 5*time.Second, "box sees the bridge's LPC and LPP", func() bool {
		return box.Remote() != nil && box.RemoteLPP() != nil && box.Ready()
	})
	eventually(t, 5*time.Second, "box bound LoadControl and DeviceConfiguration", func() bool {
		remote := bridge.LocalDevice().RemoteDeviceForSki(box.SKI())
		return remote != nil && len(bridge.LocalDevice().BindingManager().BindingsForRemoteDevice(remote)) == 2
	})
}
