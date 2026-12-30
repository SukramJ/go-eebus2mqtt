// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package eebus_test

import (
	"testing"
	"time"

	"github.com/SukramJ/go-eebus2mqtt/internal/cs"
)

// Only the heartbeat of the box that holds the binding counts, also after that
// box is gone. That the binding tells who the Energy Guard of [LPC-911] and
// [LPC-912] is, is our reading (LPC TS V1.0.0 §3.4.1.1, LPC IG V1.1.0 §3.5, §3.8
// and §2.17). Bite: drop the SKI again.
func TestHeartbeat_OfAnotherDevice_DoesNotCount(t *testing.T) {
	for _, gone := range []bool{false, true} {
		r, first, _ := commissioned(t)
		second := newRawPeer(t, r, rawOptions{peerSKI: "raw-peer-2", address: "d:_i:RAW_2"})
		second.discovered(r)
		eventually(t, 5*time.Second, "the bridge subscribes to the second device", func() bool {
			second.mu.Lock()
			defer second.mu.Unlock()
			return second.diagnosisTo != nil
		})
		if gone {
			first.disconnect(r)
		}
		for range 3 {
			r.clock.Advance(50 * time.Second)
			second.result("heartbeat", second.heartbeat(nil), 0)
			time.Sleep(100 * time.Millisecond) // events run on goroutines
		}
		if st := r.waitState(cs.LPC, cs.Failsafe); st.Effective.Value != failsafeConsumption {
			t.Errorf("gone=%v: %+v in force, want the failsafe limit", gone, st.Effective)
		}
		if gone {
			continue
		}
		first.result("heartbeat", first.heartbeat(nil), 0)
		first.result("limit write", first.writeLimit(r, nil, activeLimit(3000, obj{"limitId": first.consumptionLimit(r)}), nil), 0)
		r.inForce("the bound box controls again", 3000)
	}
}

// After the bound box has left, another one that binds takes its place.
func TestHeartbeat_NewHolderOfTheBinding_Counts(t *testing.T) {
	r, first, _ := commissioned(t)
	first.disconnect(r)
	second := newRawPeer(t, r, rawOptions{peerSKI: "raw-peer-2", address: "d:_i:RAW_2"})
	r.clock.Advance(130 * time.Second)
	r.waitState(cs.LPC, cs.Failsafe)
	second.commission(r, 3000)
}
