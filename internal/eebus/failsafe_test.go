// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package eebus_test

import (
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SukramJ/go-eebus2mqtt/internal/cs"
	"github.com/SukramJ/go-eebus2mqtt/internal/eebus"
	"github.com/SukramJ/go-eebus2mqtt/internal/failsafe"
)

// stuckStore is a failsafe store whose Save hangs until open is called.
type stuckStore struct {
	eebus.FailsafeStore
	release chan struct{}
	open    func()

	mu    sync.Mutex
	saved []failsafe.Written
}

func newStuckStore(dir string) *stuckStore {
	s := &stuckStore{FailsafeStore: failsafe.NewStore(dir), release: make(chan struct{})}
	s.open = sync.OnceFunc(func() { close(s.release) })
	return s
}

func (s *stuckStore) Save(w failsafe.Written) error {
	<-s.release
	s.mu.Lock()
	s.saved = append(s.saved, w)
	s.mu.Unlock()
	return s.FailsafeStore.Save(w)
}

func (s *stuckStore) last() (failsafe.Written, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.saved) == 0 {
		return failsafe.Written{}, false
	}
	return s.saved[len(s.saved)-1], true
}

// stuckRig is a controlled LPC use case on a store that hangs.
func stuckRig(t *testing.T) (*rig, *stuckStore) {
	t.Helper()
	dir := t.TempDir()
	store := newStuckStore(dir)
	r := newRig(t, rigOptions{dir: dir, store: store})
	t.Cleanup(store.open) // runs before the controller's Close
	r.write(cs.LPC, limitWrite(cs.LPC, 6000, true, nil))
	r.waitState(cs.LPC, cs.Limited)
	return r, store
}

// within runs a write of the box and fails if it has no answer in 1 s.
func within[T any](t *testing.T, what string, write func() T) T {
	t.Helper()
	done := make(chan T, 1)
	go func() { done <- write() }()
	select {
	case res := <-done:
		return res
	case <-time.After(time.Second):
		t.Fatalf("%s: no answer within 1s while the disk hangs", what)
		var zero T
		return zero
	}
}

// A disk that hangs does not hold back the box's failsafe writes or the
// values in force; the newest value is on disk once it works again.
func TestFailsafeSave_DoesNotDelayTheBox(t *testing.T) {
	r, store := stuckRig(t)
	for _, v := range []float64{3000, 2500} {
		res := within(t, "failsafe limit", func() uint {
			return uint(r.box.WriteFailsafeLimit(cs.LPC, v).ErrorNumber)
		})
		if res != 0 {
			t.Fatalf("failsafe limit %v: error %d, want 0", v, res)
		}
		eventually(t, time.Second, "failsafe value in force while the disk hangs", func() bool {
			fs := r.ctl.Status(cs.LPC).Failsafe
			return fs != nil && *fs == v
		})
	}

	store.open()
	r.ctl.Close()
	w, ok := store.last()
	if !ok || w.ConsumptionLimit == nil || *w.ConsumptionLimit != 2500 {
		t.Fatalf("saved %+v (any: %t), want the newest value 2500", w.ConsumptionLimit, ok)
	}
}

// A duration above the maximum is clamped before the box has its answer;
// that answer must not wait for the disk either.
func TestFailsafeSave_DoesNotDelayTheClampedAnswer(t *testing.T) {
	skipLibraryRace(t)
	r, store := stuckRig(t)
	res := within(t, "failsafe duration 25 h", func() uint {
		return uint(r.box.WriteFailsafeDuration(25 * time.Hour).ErrorNumber)
	})
	if res != 7 {
		t.Fatalf("25 h: error %d, want 7", res)
	}
	eventually(t, time.Second, "24 h in force", func() bool { return r.ctl.Status(cs.LPC).Duration == 24*time.Hour })
	store.open()
	r.ctl.Close()
	w, ok := store.last()
	if !ok || w.DurationMinimum == nil || *w.DurationMinimum != int64((24*time.Hour)/time.Second) {
		t.Fatalf("saved %+v (any: %t), want 24 h", w.DurationMinimum, ok)
	}
}

// brokenStore refuses the first saves.
type brokenStore struct {
	eebus.FailsafeStore
	failures atomic.Int32
}

func (s *brokenStore) Save(w failsafe.Written) error {
	if s.failures.Add(-1) >= 0 {
		return errors.New("disk full")
	}
	return s.FailsafeStore.Save(w)
}

// A failsafe value the box wrote reaches the disk although the first save
// failed.
// Bite: drop the value on an error in saver.
func TestFailsafeSave_IsRepeated(t *testing.T) {
	dir := t.TempDir()
	store := &brokenStore{FailsafeStore: failsafe.NewStore(dir)}
	store.failures.Store(2)
	r := newRig(t, rigOptions{dir: dir, store: store, retry: 10 * time.Millisecond})
	r.write(cs.LPC, limitWrite(cs.LPC, 6000, true, nil))
	r.waitState(cs.LPC, cs.Limited)
	if res := r.box.WriteFailsafeLimit(cs.LPC, 3000); res.ErrorNumber != 0 {
		t.Fatalf("failsafe limit: %s", res)
	}
	eventually(t, 3*time.Second, "value on disk", func() bool {
		w, err := failsafe.NewStore(dir).Load()
		return err == nil && w.ConsumptionLimit != nil && *w.ConsumptionLimit == 3000
	})
}
