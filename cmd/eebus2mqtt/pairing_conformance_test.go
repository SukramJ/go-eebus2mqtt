// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package main

import (
	"log/slog"
	"net"
	"reflect"
	"strings"
	"testing"

	shipapi "github.com/enbility/ship-go/api"

	"github.com/SukramJ/go-eebus2mqtt/internal/config"
)

// TS-SPS §5.1 (SHIP Pairing Service Test Specification V1.0.0, © EEBus
// Initiative e.V.; our reading): the bridge announces no pairing service.
// Our share is the mode: the service the daemon composes runs the hub as a
// listener. That a listener announces none is shown on the pinned ship-go
// hub, not on the bridge service, in internal/eebus.
//
// Neither the bridge nor its eeBUS library exposes the mode, and no effect
// of it can be seen without multicast, so the test reads it from the
// private fields of the running service.
func TestATC_TC_SPS_PARA_001_BridgeIsListener(t *testing.T) {
	t.Parallel()
	cfg, err := config.Load(strings.NewReader(gridBase+"PAIRING_SERVICE: true\nMDNS_PROVIDER: zeroconf\n"), nil)
	if err != nil {
		t.Fatal(err)
	}
	cfg.DataDir = t.TempDir()
	var lc net.ListenConfig
	port, err := lc.Listen(t.Context(), "tcp", ":0")
	if err != nil {
		t.Fatal(err)
	}
	addr, ok := port.Addr().(*net.TCPAddr)
	if !ok {
		t.Fatalf("address %v", port.Addr())
	}
	cfg.ShipPort = addr.Port
	_ = port.Close()

	logger := slog.New(slog.DiscardHandler)
	base, err := openIdentity(cfg, logger)
	if err != nil {
		t.Fatal(err)
	}
	side, err := newEEBus(cfg, base, logger)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(side.stop)

	v := reflect.ValueOf(side.svc)
	for _, field := range []string{"svc", "configuration", "pairingConfig"} {
		if v = v.Elem().FieldByName(field); !v.IsValid() || v.Kind() != reflect.Pointer || v.IsNil() {
			t.Fatalf("no %s in the running service", field)
		}
	}
	mode := v.Elem().FieldByName("Mode")
	if !mode.IsValid() || !mode.CanInt() {
		t.Fatal("the pairing configuration has no mode")
	}
	if got := shipapi.PairingMode(mode.Int()); got != shipapi.PairingModeListener {
		t.Errorf("pairing mode %v, want listener (%v)", got, shipapi.PairingModeListener)
	}
}
