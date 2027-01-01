// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package main

import (
	"bytes"
	"errors"
	"io"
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
	if err := run(t.Context(), []string{"--version"}, &stdout, &stderr); err != nil {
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
	err := run(t.Context(), []string{"--config", path}, &stdout, &stderr)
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

// The report of a failed start, as it goes into an issue, names neither the
// broker nor a user; no form of it holds a password.
// Bite: drop IdentifyConfig or AddSecret from run.
func TestFailedStartReport(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	// The log names the path of the configuration.
	path := filepath.Join(dir, "sentinel-login", "config.yaml")
	if err := os.Mkdir(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	cfg := "MQTT_SERVER: sentinel-broker\nMQTT_LOGIN: sentinel-login\nMQTT_PASSWORD: secret-mqtt-1\n" +
		"MQTT_TLS: true\nMQTT_TLS_CA: /none/sentinel-broker/sentinel-login/sentinel-user/secret-mqtt-1/secret-web-2.crt\n" +
		"WEB_USER: sentinel-user\nWEB_PASSWORD: secret-web-2\n" +
		"CONTRACTUAL_CONSUMPTION_NOMINAL_MAX: 11000\nFAILSAFE_CONSUMPTION_ACTIVE_POWER_LIMIT: 4200\nDATA_DIR: " + dir + "\n"
	if err := os.WriteFile(path, []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := run(t.Context(), []string{"--config", path}, io.Discard, io.Discard); err == nil {
		t.Fatal("the start did not fail")
	}
	reports, err := diagreport.Open(diagreport.Options{Dir: filepath.Join(dir, diag.ReportDir)})
	if err != nil {
		t.Fatal(err)
	}
	heads := reports.List(diagreport.KindStartup)
	if len(heads) != 1 {
		t.Fatalf("%d start reports, want 1", len(heads))
	}
	r, err := reports.Get(heads[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	full, _ := r.JSON(diagreport.Full)
	public, _ := r.JSON(diagreport.Public)
	if !strings.Contains(string(full), "/none/sentinel-broker/sentinel-login/sentinel-user") || strings.Count(string(full), "sentinel-login") < 2 {
		t.Errorf("the full report lacks a path:\n%s", full)
	}
	for name, text := range map[string]string{"full": string(full), "public": string(public), "issue": r.Issue()} {
		if strings.Contains(text, "secret-") {
			t.Errorf("%s holds a password", name)
		}
		if i := strings.Index(text, "sentinel"); i >= 0 && name != "full" {
			t.Errorf("%s: …%s…", name, text[max(0, i-80):min(len(text), i+80)])
		}
	}
}

func TestRunRejectsUnknownFlag(t *testing.T) {
	t.Parallel()

	var stdout, stderr bytes.Buffer
	if err := run(t.Context(), []string{"--nope"}, &stdout, &stderr); err == nil {
		t.Fatal("run --nope: want an error")
	}
}
