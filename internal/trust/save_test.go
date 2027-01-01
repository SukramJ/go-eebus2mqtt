// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package trust

import (
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	shipapi "github.com/enbility/ship-go/api"
)

// blockDir puts a file where dir was, so nothing can be written there, until
// the returned function takes it away again.
func blockDir(t *testing.T, dir string) (unblock func()) {
	t.Helper()
	aside := dir + ".aside"
	if err := os.Rename(dir, aside); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dir, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	return func() {
		t.Helper()
		if err := os.Remove(dir); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(aside, dir); err != nil {
			t.Fatal(err)
		}
	}
}

// The library trusts a box before it says so: when the disk is full at that
// moment, the next save that works holds the box.
// Bite: put the list back when the save fails.
func TestTrustIsInTheNextSave(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(t.TempDir(), "data")
	store := open(t, dir)
	m := NewManager(store, "", "", nil)
	unblock := blockDir(t, dir)
	m.ServiceAutoTrusted(nil, shipapi.ServiceIdentity{SKI: skiA, ShipID: "box-a"})
	unblock()
	if err := store.SaveRingBuffer(nil, 0); err != nil {
		t.Fatal(err)
	}
	if got := open(t, dir).Identities(); len(got) != 1 || got[0].SKI != skiA {
		t.Errorf("after a restart: %+v, want the box", got)
	}
}

func unsaved(m *Manager) error {
	_, err := m.Unsaved()
	return err
}

// Nobody else saves: the manager tries again by itself, says why it can't
// until then, and a removal is kept as well.
// Bite: no scheduleRetry.
func TestAFailedSaveIsRepeated(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(t.TempDir(), "data")
	m := NewManager(open(t, dir), "", "", slog.New(slog.DiscardHandler))
	m.retryEvery = 10 * time.Millisecond
	stored := func(want int) {
		t.Helper()
		for deadline := time.Now().Add(3 * time.Second); unsaved(m) != nil; time.Sleep(5 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatal("not saved")
			}
		}
		if got := open(t, dir).Identities(); len(got) != want {
			t.Fatalf("after a restart: %+v, want %d", got, want)
		}
	}
	box := shipapi.ServiceIdentity{SKI: skiA, ShipID: "box-a"}

	unblock := blockDir(t, dir)
	m.ServiceAutoTrusted(nil, box)
	if unsaved(m) == nil || !m.Paired() {
		t.Errorf("unsaved = %v, paired = %t, want the box in force and the error", unsaved(m), m.Paired())
	}
	unblock()
	stored(1)

	unblock = blockDir(t, dir)
	m.ServiceAutoTrustRemoved(nil, box, "test")
	unblock()
	stored(0)
}
