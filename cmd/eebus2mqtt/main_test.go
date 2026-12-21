// SPDX-License-Identifier: MIT
// Copyright (C) 2026 SukramJ

package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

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

func TestRunWithoutAdapterStopsBeforeTheBroker(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "config.yaml")
	cfg := "MQTT_SERVER: 127.0.0.1\nCONTRACTUAL_CONSUMPTION_NOMINAL_MAX: 11000\nFAILSAFE_CONSUMPTION_ACTIVE_POWER_LIMIT: 4200\n"
	if err := os.WriteFile(path, []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	err := run([]string{"--config", path}, &stdout, &stderr)
	if !errors.Is(err, errSourceNotWired) {
		t.Fatalf("run = %v, want errSourceNotWired", err)
	}
	if !strings.Contains(stderr.String(), "eebus2mqtt.boot") {
		t.Errorf("boot line missing from log: %q", stderr.String())
	}
}

func TestRunRejectsUnknownFlag(t *testing.T) {
	t.Parallel()

	var stdout, stderr bytes.Buffer
	if err := run([]string{"--nope"}, &stdout, &stderr); err == nil {
		t.Fatal("run --nope: want an error")
	}
}
