// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package config

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestUnknownKeys(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte("mqtt_server: x\nSHIP_PROT: 4713\nWEB_ENABLE: true\nfuture: [1]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, want := UnknownKeys(path), []string{"SHIP_PROT", "future"}; !slices.Equal(got, want) {
		t.Errorf("unknown keys = %v, want %v", got, want)
	}
}
