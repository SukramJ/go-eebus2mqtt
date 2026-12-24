// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors. Portions derived from spine-go, Copyright 2022 Andreas Linde & Timo Vogel, Copyright 2022-2025 Andreas Linde, MIT.

package eebus

import (
	"encoding/json"
	"os"
	"sync"
	"testing"
	"time"

	shipapi "github.com/enbility/ship-go/api"
	spineapi "github.com/enbility/spine-go/api"
	"github.com/enbility/spine-go/model"
	"github.com/enbility/spine-go/spine"
)

// The fixtures in testdata/spine are copied from SukramJ/spine-go at tag
// v0.8.0-sukramj.1 (spine/testdata, MIT, © Andreas Linde & Timo Vogel);
// see notes/fork-diff-facts.md §4 for why the fix matters.

// recordingWriter captures what the local device sends to the remote.
type recordingWriter struct {
	mu   sync.Mutex
	msgs [][]byte
}

var _ shipapi.ShipConnectionDataWriterInterface = (*recordingWriter)(nil)

func (w *recordingWriter) WriteShipMessageWithPayload(msg []byte) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.msgs = append(w.msgs, msg)
}

// result returns the error number of the result answering msgCounter, and
// whether such a result was sent at all.
func (w *recordingWriter) result(t *testing.T, msgCounter *model.MsgCounterType) (model.ErrorNumberType, bool) {
	t.Helper()
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, msg := range w.msgs {
		var d model.Datagram
		if err := json.Unmarshal(msg, &d); err != nil {
			t.Fatalf("sent message is not a datagram: %v", err)
		}
		ref := d.Datagram.Header.MsgCounterReference
		if ref == nil || *ref != *msgCounter {
			continue
		}
		for i := range d.Datagram.Payload.Cmd {
			if r := d.Datagram.Payload.Cmd[i].ResultData; r != nil && r.ErrorNumber != nil {
				return *r.ErrorNumber, true
			}
		}
	}
	return 0, false
}

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile("testdata/spine/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// earlyRequestSetup builds a local EMS device with a DeviceDiagnosis server
// at entity [1] feature 1 — the target the fixtures address — and a remote
// device whose detailed discovery has not completed yet.
func earlyRequestSetup(t *testing.T) (*spine.DeviceLocal, spineapi.DeviceRemoteInterface, *recordingWriter, string) {
	t.Helper()
	local := spine.NewDeviceLocal("Brand", "Model", "Serial", "Code", "TestDeviceAddress",
		model.DeviceTypeTypeEnergyManagementSystem, model.NetworkManagementFeatureSetTypeSmart)
	entity := spine.NewEntityLocal(local, model.EntityTypeTypeCEM, []model.AddressEntityType{1}, HeartbeatTimeout)
	feature := spine.NewFeatureLocal(entity.NextFeatureId(), entity, model.FeatureTypeTypeDeviceDiagnosis, model.RoleTypeServer)
	entity.AddFeature(feature)
	local.AddEntity(entity)

	const ski = "TestRemoteSki"
	w := &recordingWriter{}
	_ = local.SetupRemoteDevice(ski, w)
	remote := local.RemoteDeviceForSki(ski)
	return local, remote, w, ski
}

// A subscription or binding request the control box sends before our
// detailed discovery of it has completed must not be refused. Upstream
// spine-go v0.8.0 answers it at once with an error result; the pinned fix
// defers it and acknowledges it once discovery completes
// (notes/fork-diff-facts.md §4). Bite: drop the spine-go replace in go.mod.
func TestEarlyNodeManagementRequestIsDeferredNotRefused(t *testing.T) {
	cases := []struct {
		name    string
		fixture string
		count   func(*spine.DeviceLocal, spineapi.DeviceRemoteInterface) int
	}{
		{
			name:    "subscription",
			fixture: "nm_subscriptionRequestCall_recv_call_early.json",
			count: func(l *spine.DeviceLocal, r spineapi.DeviceRemoteInterface) int {
				return len(l.SubscriptionManager().SubscriptionsForRemoteDevice(r))
			},
		},
		{
			name:    "binding",
			fixture: "nm_bindingRequestCall_recv_call_early.json",
			count: func(l *spine.DeviceLocal, r spineapi.DeviceRemoteInterface) int {
				return len(l.BindingManager().BindingsForRemoteDevice(r))
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			local, remote, w, _ := earlyRequestSetup(t)

			msgCounter, err := remote.HandleSpineMesssage(fixture(t, tc.fixture))
			if err != nil {
				t.Fatalf("handle early request: %v", err)
			}
			if code, sent := w.result(t, msgCounter); sent {
				t.Fatalf("early %s request answered before discovery with error %d; want it deferred", tc.name, code)
			}

			if _, err := remote.HandleSpineMesssage(fixture(t, "wallbox_detaileddiscoverydata_recv_reply.json")); err != nil {
				t.Fatalf("handle discovery reply: %v", err)
			}

			deadline := time.Now().Add(2 * time.Second)
			for {
				code, sent := w.result(t, msgCounter)
				if sent {
					if code != model.ErrorNumberTypeNoError {
						t.Fatalf("deferred %s request answered with error %d", tc.name, code)
					}
					break
				}
				if time.Now().After(deadline) {
					t.Fatalf("deferred %s request never answered after discovery", tc.name)
				}
				time.Sleep(10 * time.Millisecond)
			}
			if n := tc.count(local, remote); n != 1 {
				t.Fatalf("%s count after discovery = %d, want 1", tc.name, n)
			}
		})
	}
}
