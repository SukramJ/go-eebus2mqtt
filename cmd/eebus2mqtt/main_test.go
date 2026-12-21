// SPDX-License-Identifier: MIT
// Copyright (C) 2026 SukramJ

package main

import (
	"bytes"
	"errors"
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

func TestRunWithoutBridgeReportsNotImplemented(t *testing.T) {
	t.Parallel()

	var stdout, stderr bytes.Buffer
	err := run(nil, &stdout, &stderr)
	if !errors.Is(err, errNotImplemented) {
		t.Fatalf("run = %v, want errNotImplemented", err)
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
