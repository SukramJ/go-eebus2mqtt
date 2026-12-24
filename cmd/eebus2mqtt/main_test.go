// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SukramJ/go-bridgeui/diagreport"

	"github.com/SukramJ/go-eebus2mqtt/internal/diag"
	"github.com/SukramJ/go-eebus2mqtt/internal/identity"
	"github.com/SukramJ/go-eebus2mqtt/internal/version"
)

func TestRunVersionPrintsBanner(t *testing.T) {
	t.Parallel()

	var stdout, stderr bytes.Buffer
	if err := run([]string{"--version"}, &stdout, &stderr); err != nil {
		t.Fatalf("run --version: %v", err)
	}
	if got, want := strings.TrimSpace(stdout.String()), version.String(); got != want {
		t.Errorf("banner = %q, want %q", got, want)
	}
}

// A lost identity (certificate without its key) stops the daemon before it
// touches eeBUS or the broker: a new key would change the SKI the grid
// operator registered (internal/identity).
func TestRunWithLostIdentityStopsBeforeTheBroker(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "cert.pem"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "config.yaml")
	cfg := "MQTT_SERVER: 127.0.0.1\nCONTRACTUAL_CONSUMPTION_NOMINAL_MAX: 11000\nFAILSAFE_CONSUMPTION_ACTIVE_POWER_LIMIT: 4200\nDATA_DIR: " + dir + "\n"
	if err := os.WriteFile(path, []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	err := run([]string{"--config", path}, &stdout, &stderr)
	if !errors.Is(err, identity.ErrIdentityLost) {
		t.Fatalf("run = %v, want identity.ErrIdentityLost", err)
	}
	if !strings.Contains(stderr.String(), "eebus2mqtt.boot") {
		t.Errorf("boot line missing from log: %q", stderr.String())
	}
	// The failed start is a stored report.
	reports, err := diagreport.Open(diagreport.Options{Dir: filepath.Join(dir, diag.ReportDir)})
	if err != nil {
		t.Fatal(err)
	}
	if l := reports.List(diagreport.KindStartup); len(l) != 1 || l[0].Code != diag.CodeIdentityLost {
		t.Errorf("stored start reports = %+v, want one identity-lost", l)
	}
}

func TestRunRejectsUnknownFlag(t *testing.T) {
	t.Parallel()

	var stdout, stderr bytes.Buffer
	if err := run([]string{"--nope"}, &stdout, &stderr); err == nil {
		t.Fatal("run --nope: want an error")
	}
}
