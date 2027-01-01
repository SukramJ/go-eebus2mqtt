// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package main

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"testing"

	"github.com/SukramJ/go-eebus2mqtt/internal/failsafe"
	"github.com/SukramJ/go-eebus2mqtt/internal/trust"
)

func TestLoggerRedacts(t *testing.T) {
	const password = "sentinel-mqtt-2v6n"

	// The daemon's own composition: the secrets are those run gives the
	// redactor.
	t.Run("run", func(t *testing.T) {
		root := t.TempDir()
		dataDir := filepath.Join(root, "first")
		start := func() (string, error) {
			path := filepath.Join(root, "config.yaml")
			cfg := "MQTT_SERVER: 127.0.0.1\nCONTRACTUAL_CONSUMPTION_NOMINAL_MAX: 11000\nFAILSAFE_CONSUMPTION_ACTIVE_POWER_LIMIT: 4200\n" +
				"MQTT_PASSWORD: " + password + "\nDATA_DIR: " + dataDir + "\n"
			if err := os.WriteFile(path, []byte(cfg), 0o600); err != nil {
				t.Fatal(err)
			}
			// What the box wrote does not parse: the run ends where the
			// controller loads it, after the logs are open, before the broker.
			if err := os.MkdirAll(dataDir, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dataDir, failsafe.File), []byte("{"), 0o600); err != nil {
				t.Fatal(err)
			}
			var stdout, stderr bytes.Buffer
			err := run(t.Context(), []string{"--config", path}, &stdout, &stderr)
			return stderr.String(), err
		}
		if _, err := start(); err == nil {
			t.Fatal("run with an unreadable failsafe store: want an error")
		}
		store, err := trust.Open(dataDir)
		if err != nil {
			t.Fatal(err)
		}
		low := hex.EncodeToString(store.Secret())
		up := strings.ToUpper(low)

		// A data directory whose path holds the secrets, so that the errors
		// about it quote them.
		renamed := filepath.Join(root, "a-"+password+"-b-"+low+"-c-"+up)
		if err := os.Rename(dataDir, renamed); err != nil {
			t.Fatal(err)
		}
		dataDir = renamed
		for _, name := range []string{"limitlog", "trace"} {
			if err := os.RemoveAll(filepath.Join(dataDir, name)); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.WriteFile(filepath.Join(dataDir, "limitlog"), nil, 0o600); err != nil {
			t.Fatal(err)
		}
		// a directory in the file's place: under a file, Windows reports the
		// state as missing, which is no error
		if err := os.MkdirAll(filepath.Join(dataDir, "trace", "state.json"), 0o700); err != nil {
			t.Fatal(err)
		}
		console, err := start()
		if err == nil {
			t.Fatal("run with an unreadable failsafe store: want an error")
		}
		// Positive control: both errors are on the console and quote the path,
		// one logged as a string, one as an error value.
		for _, msg := range []string{"limitation log not written", "trace: state not readable"} {
			found := false
			for line := range strings.Lines(console) {
				line = strings.ReplaceAll(line, `\\`, `\`) // quoted Windows paths
				found = found || strings.Contains(line, msg) && strings.Contains(line, root)
			}
			if !found {
				t.Fatalf("no console line %q quoting the data directory", msg)
			}
		}
		for name, secret := range map[string]string{"MQTT password": password, "pairing secret, lower hex": low, "pairing secret, upper hex": up} {
			for line := range strings.Lines(console) {
				if !strings.Contains(line, secret) {
					continue
				}
				_, msg, _ := strings.Cut(line, "msg=")
				msg, _, _ = strings.Cut(msg, "=")
				msg = strings.ReplaceAll(msg, secret, "<secret>")
				t.Errorf("the %s is on the console, line %.40q", name, msg)
				break
			}
		}
	})

	t.Run("capture", func(t *testing.T) {
		var console bytes.Buffer
		logger, capture := newLogger(&console, slog.LevelInfo)
		capture.Redactor().AddSecret(password)
		logger.Info("sent "+password+" along", slog.String("detail", "got "+password), slog.Any("err", errors.New("refused "+password)))
		records, err := json.Marshal(capture.Records(10))
		if err != nil {
			t.Fatal(err)
		}
		for name, out := range map[string]string{"console": console.String(), "capture": string(records)} {
			if !strings.Contains(out, "along") || !strings.Contains(out, "refused") {
				t.Fatalf("the record is not in the %s output", name)
			}
			if strings.Contains(out, password) {
				t.Errorf("the MQTT password is in the %s output", name)
			}
		}
	})
}

func TestLibraries(t *testing.T) {
	t.Parallel()

	info := &debug.BuildInfo{Deps: []*debug.Module{
		{Path: "github.com/enbility/eebus-go", Version: "v0.8.0", Replace: &debug.Module{Path: "github.com/SukramJ/eebus-go", Version: "v0.8.0-sukramj.2"}},
		{Path: "github.com/enbility/ship-go", Version: "v0.7.0"},
		{Path: "github.com/enbility/spine-go", Version: "v0.8.0"},
		{Path: "github.com/enbility/zeroconf/v3", Version: "v3.0.0"},
		{Path: "golang.org/x/sync", Version: "v0.1.0"},
	}}
	want := map[string]string{
		"github.com/enbility/eebus-go": "github.com/SukramJ/eebus-go@v0.8.0-sukramj.2",
		"github.com/enbility/ship-go":  "v0.7.0",
		"github.com/enbility/spine-go": "v0.8.0",
	}
	if got := libraries(info); !maps.Equal(got, want) {
		t.Errorf("libraries = %v, want %v", got, want)
	}
	if got := libraries(&debug.BuildInfo{}); got != nil {
		t.Errorf("libraries without dependency information = %v, want nil", got)
	}
}
