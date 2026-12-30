// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package eebus_test

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/enbility/spine-go/model"

	"github.com/SukramJ/go-eebus2mqtt/internal/cs"
	"github.com/SukramJ/go-eebus2mqtt/internal/eebus"
	"github.com/SukramJ/go-eebus2mqtt/internal/failsafe"
)

// boxWrites has the box write 3000 W, 2000 W and 3 h as failsafe values, with
// both use cases limited.
func (r *rig) boxWrites() {
	r.t.Helper()
	skipLibraryRace(r.t) // the box's handlers read what the next notify rewrites
	for _, k := range []cs.Kind{cs.LPC, cs.LPP} {
		r.write(k, limitWrite(k, 6000, true, nil))
		r.waitState(k, cs.Limited)
	}
	for name, res := range map[string]uint{
		"LPC":      uint(r.box.WriteFailsafeLimit(cs.LPC, 3000).ErrorNumber),
		"LPP":      uint(r.box.WriteFailsafeLimit(cs.LPP, 2000).ErrorNumber),
		"duration": uint(r.box.WriteFailsafeDuration(3 * time.Hour).ErrorNumber),
	} {
		if res != 0 {
			r.t.Fatalf("failsafe %s: error %d", name, res)
		}
	}
	r.waitFailsafe(3000, ptr(2000.0), 3*time.Hour)
}

// waitFailsafe waits until the values are in force and the box reads them.
func (r *rig) waitFailsafe(consumption float64, production *float64, d time.Duration) {
	r.t.Helper()
	stated := 0.0
	if production != nil {
		stated = *production
	}
	eventually(r.t, 3*time.Second, "failsafe values in force and with the box", func() bool {
		lpc, lpp := r.ctl.Status(cs.LPC), r.ctl.Status(cs.LPP)
		v, err1 := r.box.ReadFailsafeLimit(cs.LPC)
		p, err2 := r.box.ReadFailsafeLimit(cs.LPP)
		bd, err3 := r.box.ReadFailsafeDuration()
		return watts(lpc.Failsafe) == watts(&consumption) && watts(lpp.Failsafe) == watts(production) && lpc.Duration == d &&
			errors.Join(err1, err2, err3) == nil && v == consumption && p == stated && bd == d
	})
}

func (r *rig) seen() time.Time {
	w, _ := r.ctl.FailsafeWritten()
	return w.Updated
}

func (r *rig) reset() {
	r.t.Helper()
	if err := r.ctl.ResetFailsafe(r.t.Context(), r.seen()); err != nil {
		r.t.Fatalf("ResetFailsafe: %v", err)
	}
}

func nothingWritten(w failsafe.Written) bool {
	return w.ConsumptionLimit == nil && w.ProductionLimit == nil && w.DurationMinimum == nil
}

// The configured values are in force at once, stated to the box and on the
// disk; the box's limit stays as it is, and the box can write again.
func TestResetFailsafe(t *testing.T) {
	r := newRig(t, rigOptions{produce: ptr(2500.0)})
	r.boxWrites()
	n := r.verdictCount()
	r.reset()

	if st := r.ctl.Status(cs.LPC); watts(st.Failsafe) != "4200" || st.State != cs.Limited || st.Effective.Value != 6000 {
		t.Errorf("LPC %+v, want 4200 W failsafe and the box's 6000 W in force", st)
	}
	if w, err := failsafe.NewStore(r.dir).Load(); err != nil || !nothingWritten(w) {
		t.Errorf("on the disk: %+v, %v; want nothing written", w, err)
	}
	if w, err := r.ctl.FailsafeWritten(); err != nil || !nothingWritten(w) {
		t.Errorf("FailsafeWritten = %+v, %v; want nothing written", w, err)
	}
	r.waitFailsafe(failsafeConsumption, ptr(2500.0), failsafeDuration)

	eventually(t, 3*time.Second, "a record per use case", func() bool { return r.verdictCount() == n+2 })
	r.mu.Lock()
	for i, v := range r.verdicts[n:] {
		if !v.Reset || !v.Config || v.Kind != cs.Kind(i) || v.SKI != "" || v.State != cs.Limited ||
			watts(v.Write.Consumption) != "4200" || watts(v.Write.Production) != "2500" || *v.Write.Duration != failsafeDuration {
			t.Errorf("record %d: %+v", i, v)
		}
	}
	r.mu.Unlock()

	if res := r.box.WriteFailsafeLimit(cs.LPC, 3500); res.ErrorNumber != 0 {
		t.Fatalf("write after the reset: %s", res)
	}
	r.waitFailsafe(3500, ptr(2500.0), failsafeDuration)
}

// A whole write that names none of the failsafe values keeps the configured
// ones, not the ones from before the reset. Bite: drop complete from resetFailsafe.
func TestResetFailsafe_ThenWholeWrite(t *testing.T) {
	r, p, _ := commissioned(t)
	var key int
	for id, e := range p.configs(r) {
		if v, _ := e["value"].(obj); v["duration"] != nil {
			key = id
		}
	}
	p.result("duration", p.writeDuration(r, "PT5H"), 0)
	eventually(t, 3*time.Second, "5 h in force", func() bool { return r.ctl.Status(cs.LPC).Duration == 5*time.Hour })
	r.reset()

	p.result("whole write", p.send("write", p.guard(), p.server(r, model.FeatureTypeTypeDeviceConfiguration), obj{"ackRequest": true},
		obj{fnConfig: obj{"deviceConfigurationKeyValueData": []obj{{"keyId": 99, "value": obj{"string": "x"}}}}}), 0)
	eventually(t, 3*time.Second, "complete list with the configured duration", func() bool {
		v, _ := p.configs(r)[key]["value"].(obj)
		d, _ := v["duration"].(string)
		got, err := new(model.DurationType(d)).GetTimeDuration()
		return err == nil && got == failsafeDuration
	})
}

// In failsafe the limit in force follows at once; the state and its start stay.
func TestResetFailsafe_InFailsafe(t *testing.T) {
	r := newRig(t, rigOptions{})
	r.boxWrites()
	var mu sync.Mutex
	var rows []string
	r.ctl.OnVerdict(func(v eebus.VerdictRecord) {
		mu.Lock()
		defer mu.Unlock()
		if v.Reset && v.Kind == cs.LPC {
			rows = append(rows, "reset")
		}
	})
	r.ctl.OnLimitChange(func(ch eebus.LimitChange) {
		mu.Lock()
		defer mu.Unlock()
		if ch.Kind == cs.LPC && ch.Rule == cs.RuleFailsafeValue {
			rows = append(rows, watts(&ch.Before.Value)+">"+watts(&ch.After.Value))
		}
	})
	r.box.Heartbeat(false)
	r.clock.Advance(cs.HeartbeatTimeout)
	r.ctl.Step(r.clock.Now())
	before := r.waitState(cs.LPC, cs.Failsafe)
	if before.Effective.Value != 3000 {
		t.Fatalf("in force %+v, want the box's 3000 W", before.Effective)
	}
	r.clock.Advance(time.Minute)
	r.reset()
	st := r.ctl.Status(cs.LPC)
	if st.State != cs.Failsafe || !st.Since.Equal(before.Since) || !st.Effective.Active || st.Effective.Value != failsafeConsumption {
		t.Errorf("after the reset: %+v, want failsafe since %s with 4200 W", st, before.Since)
	}
	eventually(t, 3*time.Second, "the row, then the change", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return slices.Equal(rows, []string{"reset", "3000>4200"})
	})
}

// With FAILSAFE_EXIT_AFTER_DURATION a shorter configured duration that is over
// already ends the failsafe (T6b).
func TestResetFailsafe_EndsTheFailsafe(t *testing.T) {
	r := newRig(t, rigOptions{exit: true})
	r.boxWrites()
	r.box.Heartbeat(false)
	r.clock.Advance(cs.HeartbeatTimeout + 150*time.Minute)
	r.ctl.Step(r.clock.Now())
	r.waitState(cs.LPC, cs.Failsafe) // 2.5 of 3 h
	r.reset()
	if st := r.ctl.Status(cs.LPC); st.State != cs.UnlimitedAutonomous || st.Effective.Active {
		t.Errorf("after the reset: %+v, want no limit: 2.5 h are over the configured 2 h", st)
	}
}

// Without any configured feed-in value the box reads 0 W, as after a start, and
// the bridge limits no feed-in. Bite: skip a nil limit in stateFailsafe.
func TestResetFailsafe_NoProductionLimit(t *testing.T) {
	skipLibraryRace(t)
	r := newRig(t, rigOptions{noFeed: true})
	r.write(cs.LPP, limitWrite(cs.LPP, 0, false, nil))
	r.waitState(cs.LPP, cs.UnlimitedControlled)
	if res := r.box.WriteFailsafeLimit(cs.LPP, 2000); res.ErrorNumber != 0 {
		t.Fatalf("failsafe production limit: %s", res)
	}
	r.waitFailsafe(failsafeConsumption, ptr(2000.0), failsafeDuration)
	r.reset()
	r.waitFailsafe(failsafeConsumption, nil, failsafeDuration)
}

// A value the box wrote after the caller had looked is kept.
func TestResetFailsafe_KeepsWhatTheCallerHasNotSeen(t *testing.T) {
	r := newRig(t, rigOptions{})
	r.boxWrites()
	seen := r.seen()
	r.clock.Advance(time.Second)
	if res := r.box.WriteFailsafeLimit(cs.LPC, 3500); res.ErrorNumber != 0 {
		t.Fatalf("failsafe limit: %s", res)
	}
	r.waitFailsafe(3500, ptr(2000.0), 3*time.Hour)
	if err := r.ctl.ResetFailsafe(t.Context(), seen); !errors.Is(err, eebus.ErrFailsafeChanged) {
		t.Fatalf("ResetFailsafe = %v, want ErrFailsafeChanged", err)
	}
	r.waitFailsafe(3500, ptr(2000.0), 3*time.Hour)
}

// A write that is acknowledged while the values are returned is in force
// afterwards, whichever came first, also when it repeats the value in force.
// Bite: drop the check of untaken.
func TestResetFailsafe_RacesWithTheBox(t *testing.T) {
	r, p, _ := commissioned(t)
	const want = 5 * time.Hour
	resets := 0
	for i := range 150 {
		r.clock.Advance(time.Millisecond) // Updated tells the writes apart
		seen := r.seen()
		var wg sync.WaitGroup
		var err error
		wg.Go(func() {
			time.Sleep(time.Duration(i%50) * 20 * time.Microsecond)
			err = r.ctl.ResetFailsafe(t.Context(), seen)
		})
		wg.Go(func() { r.ctl.Step(r.clock.Now()) })
		p.result("duration", p.writeDuration(r, "PT5H"), 0)
		wg.Wait()
		switch {
		case err == nil:
			resets++
		case !errors.Is(err, eebus.ErrFailsafeChanged):
			t.Fatalf("round %d: %v", i, err)
		}
		eventually(t, 2*time.Second, "the box's value in force and marked as its own", func() bool {
			w, _ := r.ctl.FailsafeWritten()
			return w.Updated.After(seen) && w.DurationMinimum != nil && *w.DurationMinimum == int64(want/time.Second) &&
				r.ctl.Status(cs.LPC).Duration == want
		})
	}
	t.Logf("%d of 150 resets came first", resets)
	r.ctl.Close()
	if w, err := failsafe.NewStore(r.dir).Load(); err != nil || w.DurationMinimum == nil || *w.DurationMinimum != int64(want/time.Second) {
		t.Errorf("on the disk: %+v, %v; want %s", w, err, want)
	}
}

// A write that is stored but not taken over yet is kept as well.
func TestResetFailsafe_StoredButNotTakenOver(t *testing.T) {
	r := newRig(t, rigOptions{})
	r.boxWrites()
	r.ctl.StoreFailsafeConsumption(3500)
	if err := r.ctl.ResetFailsafe(t.Context(), r.seen()); !errors.Is(err, eebus.ErrFailsafeChanged) {
		t.Fatalf("ResetFailsafe = %v, want ErrFailsafeChanged", err)
	}
	eventually(t, 3*time.Second, "the box reads its value", func() bool {
		v, err := r.box.ReadFailsafeLimit(cs.LPC)
		return err == nil && v == 3500
	})
}

// A failed save is told to the caller and stays visible until one succeeds.
func TestResetFailsafe_NotSaved(t *testing.T) {
	dir := t.TempDir()
	store := &brokenStore{FailsafeStore: failsafe.NewStore(dir)}
	r := newRig(t, rigOptions{dir: dir, store: store, retry: 300 * time.Millisecond})
	r.boxWrites()
	eventually(t, 3*time.Second, "3 h on the disk", func() bool {
		w, err := failsafe.NewStore(dir).Load()
		return err == nil && w.ConsumptionLimit != nil && w.ProductionLimit != nil && w.DurationMinimum != nil
	})
	store.failures.Store(1)
	if err := r.ctl.ResetFailsafe(t.Context(), r.seen()); !errors.Is(err, eebus.ErrFailsafeNotSaved) {
		t.Fatalf("ResetFailsafe = %v, want ErrFailsafeNotSaved", err)
	}
	if w, err := r.ctl.FailsafeWritten(); err == nil || !nothingWritten(w) {
		t.Errorf("FailsafeWritten = %+v, %v; want nothing written, and the error", w, err)
	}
	if fs := r.ctl.Status(cs.LPC).Failsafe; watts(fs) != "4200" {
		t.Errorf("in force %s, want 4200", watts(fs))
	}
	eventually(t, 3*time.Second, "saved at the next attempt", func() bool {
		w, err := failsafe.NewStore(dir).Load()
		_, serr := r.ctl.FailsafeWritten()
		return err == nil && serr == nil && nothingWritten(w)
	})
}

// A disk that hangs holds the caller until its deadline, not the box.
func TestResetFailsafe_DiskHangs(t *testing.T) {
	skipLibraryRace(t)
	r, store := stuckRig(t)
	if res := r.box.WriteFailsafeLimit(cs.LPC, 3000); res.ErrorNumber != 0 {
		t.Fatalf("failsafe limit: %s", res)
	}
	eventually(t, 3*time.Second, "3000 W in force", func() bool { return watts(r.ctl.Status(cs.LPC).Failsafe) == "3000" })
	ctx, cancel := context.WithTimeout(t.Context(), 500*time.Millisecond)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- r.ctl.ResetFailsafe(ctx, r.seen()) }()
	eventually(t, 400*time.Millisecond, "4200 W in force while the disk hangs", func() bool {
		return watts(r.ctl.Status(cs.LPC).Failsafe) == "4200"
	})
	res := within(t, "limit", func() uint { return uint(r.box.WriteLimit(cs.LPC, limitWrite(cs.LPC, 5000, true, nil)).ErrorNumber) })
	if res != 0 {
		t.Errorf("limit during the reset: error %d", res)
	}
	if err := <-done; !errors.Is(err, eebus.ErrFailsafeNotSaved) || !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("ResetFailsafe = %v, want not saved in time", err)
	}
	store.open()
	r.ctl.Close()
	if w, ok := store.last(); !ok || !nothingWritten(w) {
		t.Errorf("saved %+v (any: %t), want nothing written", w, ok)
	}
	if err := r.ctl.ResetFailsafe(t.Context(), r.seen()); err == nil {
		t.Error("ResetFailsafe after Close: want an error")
	}
}
