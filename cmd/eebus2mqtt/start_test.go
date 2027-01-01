// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package main

import (
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SukramJ/go-eebus2mqtt/internal/config"
	"github.com/SukramJ/go-eebus2mqtt/internal/identity"
)

// A trust store that is gone is a loss, not a first start: a new one would
// forget every box and hide that.
// Bite: open the store without asking the marker.
func TestALostTrustStoreStopsTheStart(t *testing.T) {
	t.Parallel()
	cfg := config.Defaults()
	cfg.DataDir = t.TempDir()
	log := slog.New(slog.DiscardHandler)
	for range 2 {
		if _, err := openIdentity(cfg, log); err != nil {
			t.Fatal(err)
		}
	}
	path := filepath.Join(cfg.DataDir, identity.TrustStoreFile)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	_, err := openIdentity(cfg, log)
	if err == nil || !strings.Contains(err.Error(), path) || !strings.Contains(err.Error(), identity.MarkerFile) {
		t.Fatalf("err = %v, want one that names %s and how to pair anew", err, path)
	}
	if _, err := os.Stat(path); err == nil {
		t.Error("the refused start made a new trust store")
	}

	// The way the message names: the same SKI, nobody trusted.
	if err := os.Remove(filepath.Join(cfg.DataDir, identity.MarkerFile)); err != nil {
		t.Fatal(err)
	}
	again, err := openIdentity(cfg, log)
	if err != nil || again.id.Created || len(again.store.Identities()) != 0 {
		t.Errorf("after deleting the marker: %+v, %v", again, err)
	}
}
