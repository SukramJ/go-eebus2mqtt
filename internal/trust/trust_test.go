// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors. Portions derived from evcc, Copyright evcc.io (andig, naltatis, premultiply), MIT.

package trust

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
	"time"

	shipapi "github.com/enbility/ship-go/api"

	"github.com/SukramJ/go-eebus2mqtt/internal/identity"
)

const (
	skiA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	skiB = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
)

// fakeService records the calls the manager makes; current, when set, is
// the hub's current pairing state per SKI.
type fakeService struct {
	calls      []string
	registered []shipapi.ServiceIdentity

	unregistered []shipapi.ServiceIdentity
	current      map[string]shipapi.ConnectionState
}

func (f *fakeService) PairingDetailFor(id shipapi.ServiceIdentity) *shipapi.ConnectionStateDetail {
	s, ok := f.current[id.SKI]
	if !ok {
		return nil
	}
	return shipapi.NewConnectionStateDetail(s, nil)
}

func (f *fakeService) RegisterRemoteService(id shipapi.ServiceIdentity) {
	f.calls = append(f.calls, "register "+id.SKI)
	f.registered = append(f.registered, id)
}

func (f *fakeService) UnregisterRemoteService(id shipapi.ServiceIdentity) {
	f.calls = append(f.calls, "unregister "+id.SKI)
	f.unregistered = append(f.unregistered, id)
}

func (f *fakeService) CancelPairing(id shipapi.ServiceIdentity) {
	f.calls = append(f.calls, "cancel "+id.SKI)
}

func open(t *testing.T, dir string) *Store {
	t.Helper()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// pending is a request the hub holds and reports.
func pending(m *Manager, ski string) {
	if f, ok := m.service().(*fakeService); ok {
		if f.current == nil {
			f.current = map[string]shipapi.ConnectionState{}
		}
		f.current[ski] = shipapi.ConnectionStateReceivedPairingRequest
	}
	m.ServicePairingDetailUpdate(shipapi.ServiceIdentity{SKI: ski},
		shipapi.NewConnectionStateDetail(shipapi.ConnectionStateReceivedPairingRequest, nil))
}

// A restart keeps trust; the file is 0600.
func TestRestartKeepsTrust(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	m := NewManager(open(t, dir), "", "", nil)
	if err := m.Add(skiA, "192.0.2.7"); err != nil {
		t.Fatal(err)
	}
	got := NewManager(open(t, dir), "", "", nil).Trusted()
	if len(got) != 1 || got[0].SKI != skiA || got[0].IPv4 != "192.0.2.7" || got[0].Source != SourceManual {
		t.Fatalf("after reopen: %+v", got)
	}
	if runtime.GOOS != "windows" {
		fi, err := os.Stat(filepath.Join(dir, identity.TrustStoreFile))
		if err != nil {
			t.Fatal(err)
		}
		if fi.Mode().Perm() != 0o600 {
			t.Errorf("mode %v, want 0600", fi.Mode().Perm())
		}
	}
}

// The secret is created once (evcc f8b532c8a: server/eebus/types.go:77-84):
// 16 bytes, the same on every open.
func TestSecretCreatedOnce(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	a, b := open(t, dir).Secret(), open(t, dir).Secret()
	if len(a) != 16 || !bytes.Equal(a, b) {
		t.Fatalf("secrets %x and %x, want the same 16 bytes", a, b)
	}
}

// §2: a store that does not parse is an error, never an empty store.
func TestCorruptStoreIsFatal(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, identity.TrustStoreFile), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(dir); err == nil {
		t.Fatal("Open of a corrupt store succeeded")
	}
}

// ship-go v0.7.0: api/shippairing.go:198-240 — empty is (nil, 0, nil);
// what was saved survives a restart.
func TestATC_TC_SPS_DIGEST_003_RingBufferSurvivesRestart(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	s := open(t, dir)
	if e, n, err := s.LoadRingBuffer(); len(e) != 0 || n != 0 || err != nil {
		t.Fatalf("empty: %v %d %v", e, n, err)
	}
	ts := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	want := []shipapi.DigestEntry{{Algorithm: "sha256", Digest: "ab", Timestamp: ts}, {}}
	if err := s.SaveRingBuffer(want, 1); err != nil {
		t.Fatal(err)
	}
	got, n, err := open(t, dir).LoadRingBuffer()
	if err != nil || n != 1 || len(got) != 2 || got[0].Digest != "ab" || !got[0].Timestamp.Equal(ts) {
		t.Fatalf("reloaded %+v %d %v", got, n, err)
	}
}

// Accept stores first, then registers (ship-go: hub/hub_pairing.go:165-170);
// a failed save registers nothing.
func TestAcceptPersistsThenRegisters(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	svc := &fakeService{}
	m := NewManager(open(t, dir), "", "", nil)
	m.Attach(svc)
	pending(m, skiA)
	if p := m.Pending(); len(p) != 1 || p[0].Identity.SKI != skiA {
		t.Fatalf("pending %+v", p)
	}
	if err := m.Accept(skiA); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(svc.calls, []string{"register " + skiA}) || len(m.Pending()) != 0 {
		t.Fatalf("calls %v, pending %v", svc.calls, m.Pending())
	}
	if got := NewManager(open(t, dir), "", "", nil).Trusted(); len(got) != 1 || got[0].Source != SourceAccepted {
		t.Fatalf("stored %+v", got)
	}

	if runtime.GOOS == "windows" {
		return // a read-only directory does not stop writes there
	}
	ro := t.TempDir()
	svc2 := &fakeService{}
	m2 := NewManager(open(t, ro), "", "", nil)
	m2.Attach(svc2)
	pending(m2, skiB)
	if err := os.Chmod(ro, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(ro, 0o700) })
	if err := m2.Accept(skiB); err == nil {
		t.Fatal("accept with a failing save succeeded")
	}
	if len(svc2.calls) != 0 {
		t.Fatalf("registered despite the failed save: %v", svc2.calls)
	}
}

// Deny cancels (ship-go: hub/hub_pairing.go:232-247) and stores nothing.
func TestDenyCancels(t *testing.T) {
	t.Parallel()
	svc := &fakeService{}
	m := NewManager(open(t, t.TempDir()), "", "", nil)
	m.Attach(svc)
	pending(m, skiA)
	if err := m.Deny(skiA); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(svc.calls, []string{"cancel " + skiA}) || m.Paired() || len(m.Pending()) != 0 {
		t.Fatalf("calls %v paired %v pending %v", svc.calls, m.Paired(), m.Pending())
	}
}

// Remove unregisters (ship-go: hub/hub_pairing.go:188-216) and forgets.
func TestRemoveUnregisters(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	svc := &fakeService{}
	m := NewManager(open(t, dir), "", "", nil)
	m.Attach(svc)
	if err := m.Add(skiA, ""); err != nil {
		t.Fatal(err)
	}
	if err := m.Remove(skiA, ""); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(svc.calls, []string{"register " + skiA, "unregister " + skiA}) {
		t.Fatalf("calls %v", svc.calls)
	}
	if NewManager(open(t, dir), "", "", nil).Paired() {
		t.Fatal("removed box still stored")
	}
}

// The Pairing Service's trust is stored (evcc: server/eebus/eebus.go:701-738).
func TestAutoTrustedIsPersisted(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	m := NewManager(open(t, dir), "", "", nil)
	id := shipapi.ServiceIdentity{SKI: skiA, ShipID: "BOX-1", PairingType: shipapi.PairingTypeAddCu}
	m.ServiceAutoTrusted(nil, id)
	got := NewManager(open(t, dir), "", "", nil).Trusted()
	if len(got) != 1 || got[0].Source != SourcePairingService || got[0].ShipID != "BOX-1" {
		t.Fatalf("stored %+v", got)
	}
	m.ServiceAutoTrustRemoved(nil, id, "test")
	if NewManager(open(t, dir), "", "", nil).Paired() {
		t.Fatal("auto-trust removal kept the box")
	}
}

// A control unit trusted by the Pairing Service is registered with its
// pairing type after a restart; ship-go then keeps the pairing listener off
// at start (ship-go v0.7.0: hub/hub_pairing_test.go,
// TestStartPairingService_TrustedAddCuPresent_ListenerNotStarted).
// Bite: clear the pairing type in Store.Identities.
func TestATC_TC_SPS_PROC_001_RestartKeepsControlUnit(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	NewManager(open(t, dir), "", "", nil).ServiceAutoTrusted(nil,
		shipapi.ServiceIdentity{SKI: skiA, ShipID: "BOX-1", PairingType: shipapi.PairingTypeAddCu})
	svc := &fakeService{}
	NewManager(open(t, dir), "", "", nil).Attach(svc)
	if len(svc.registered) != 1 || svc.registered[0].SKI != skiA || svc.registered[0].PairingType != shipapi.PairingTypeAddCu {
		t.Fatalf("registered %+v, want %s with pairing type addCu", svc.registered, skiA)
	}
}

// REMOTE_SKI: registered, never written, not removable.
func TestConfiguredSKIIsNotStored(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	before := open(t, dir)
	b0, err := os.ReadFile(before.Path())
	if err != nil {
		t.Fatal(err)
	}
	svc := &fakeService{}
	m := NewManager(open(t, dir), skiA, "192.0.2.9", nil)
	m.Attach(svc)
	if !slices.Equal(svc.calls, []string{"register " + skiA}) || !m.Paired() {
		t.Fatalf("calls %v paired %v", svc.calls, m.Paired())
	}
	if err := m.Remove(skiA, ""); err == nil {
		t.Fatal("REMOTE_SKI removed")
	}
	b1, _ := os.ReadFile(before.Path())
	if !bytes.Equal(b0, b1) {
		t.Fatal("REMOTE_SKI was written to the trust store")
	}
	if tr := m.Trusted(); len(tr) != 1 || tr[0].Source != SourceConfigured || tr[0].Removable {
		t.Fatalf("trusted %+v", tr)
	}
}

// "Unknown SKI stays pending": a pairing request alone never stores or
// registers anything.
func TestPendingIsNeverTrustedWithoutAccept(t *testing.T) {
	t.Parallel()
	svc := &fakeService{}
	m := NewManager(open(t, t.TempDir()), "", "", nil)
	m.Attach(svc)
	pending(m, skiA)
	if m.Paired() || len(svc.calls) != 0 {
		t.Fatalf("paired %v calls %v", m.Paired(), svc.calls)
	}
	// another state ends the request
	svc.current[skiA] = shipapi.ConnectionStateRemoteDeniedTrust
	m.ServicePairingDetailUpdate(shipapi.ServiceIdentity{SKI: skiA},
		shipapi.NewConnectionStateDetail(shipapi.ConnectionStateRemoteDeniedTrust, nil))
	if len(m.Pending()) != 0 {
		t.Fatalf("pending after denial: %v", m.Pending())
	}
}

func TestAddRefusesANonSKI(t *testing.T) {
	t.Parallel()
	m := NewManager(open(t, t.TempDir()), "", "", nil)
	for _, s := range []string{"", "xyz", skiA[:39], skiA + "0", "gggggggggggggggggggggggggggggggggggggggg"} {
		if err := m.Add(s, ""); err == nil {
			t.Errorf("Add(%q) succeeded", s)
		}
	}
}

func update(m *Manager, ski string, s shipapi.ConnectionState) {
	m.ServicePairingDetailUpdate(shipapi.ServiceIdentity{SKI: ski}, shipapi.NewConnectionStateDetail(s, nil))
}

// ship-go delivers the delayed updates in any order
// (hub/hub_shipconnection.go:160-168): an InProgress that lands after the
// pairing request — the hello between prolongations, hub/hub_pairing.go:65-69
// — must not drop the waiting request (found by the SHIP pairing tests).
func TestPendingSurvivesUpdatesOutOfOrder(t *testing.T) {
	t.Parallel()
	svc := &fakeService{current: map[string]shipapi.ConnectionState{}}
	m := NewManager(open(t, t.TempDir()), "", "", nil)
	m.Attach(svc)
	svc.current[skiA] = shipapi.ConnectionStateReceivedPairingRequest
	update(m, skiA, shipapi.ConnectionStateInitiated)
	update(m, skiA, shipapi.ConnectionStateReceivedPairingRequest)
	update(m, skiA, shipapi.ConnectionStateInProgress)
	if p := m.Pending(); len(p) != 1 {
		t.Fatalf("pending %v, want the request to stay", p)
	}
	// between prolongations the hub itself reports InProgress
	svc.current[skiA] = shipapi.ConnectionStateInProgress
	update(m, skiA, shipapi.ConnectionStateInProgress)
	if p := m.Pending(); len(p) != 1 {
		t.Fatalf("pending %v after a prolongation, want it kept", p)
	}
	// a stale request update after the hub aborted adds nothing
	svc.current[skiA] = shipapi.ConnectionStateNone
	update(m, skiA, shipapi.ConnectionStateNone)
	update(m, skiA, shipapi.ConnectionStateReceivedPairingRequest)
	if p := m.Pending(); len(p) != 0 {
		t.Fatalf("pending %v after the abort, want none", p)
	}
}

// ship-go reports a state 500 ms late (hub/hub_shipconnection.go,
// HandleShipHandshakeStateUpdate): a request that arrives after its device has left, when the hub knows
// nothing of it any more, is not listed. Bite: take the update's state then.
func TestRequestOfADeviceThatLeftIsNotPending(t *testing.T) {
	t.Parallel()
	svc := &fakeService{}
	m := NewManager(open(t, t.TempDir()), "", "", nil)
	m.Attach(svc)
	pending(m, skiA)
	delete(svc.current, skiA)
	m.RemoteServiceDisconnected(nil, shipapi.ServiceIdentity{SKI: skiA})
	update(m, skiA, shipapi.ConnectionStateReceivedPairingRequest)
	if p := m.Pending(); len(p) != 0 {
		t.Fatalf("pending %+v, want none", p)
	}
}

// A trusted SKI is never listed as pending.
func TestTrustedSKIIsNeverPending(t *testing.T) {
	t.Parallel()
	m := NewManager(open(t, t.TempDir()), skiA, "", nil)
	m.Attach(&fakeService{})
	pending(m, skiA)
	if p := m.Pending(); len(p) != 0 {
		t.Fatalf("pending %v", p)
	}
}

// paired is a box as the Pairing Service reports it: the pairing record has a
// SHIP id and a fingerprint, the SKI is known only once the box has connected
// (ship-go v0.7.0: hub/hub_pairing.go, OnPairingSuccess).
var paired = shipapi.ServiceIdentity{ShipID: "BOX-1", Fingerprint: "ab12", PairingType: shipapi.PairingTypeAddCu}

// connected is the same box once connected (hub/hub_shipconnection.go,
// HandleShipHandshakeStateUpdate).
var connected = shipapi.ServiceIdentity{SKI: skiA, ShipID: "BOX-1", Fingerprint: "ab12", PairingType: shipapi.PairingTypeAddCu}

// Bite: look for the SKI only.
func TestRemoveByShipID(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	svc := &fakeService{}
	m := NewManager(open(t, dir), "", "", nil)
	m.Attach(svc)
	m.ServiceAutoTrusted(nil, paired)
	if err := m.Remove("", "BOX-2"); !errors.Is(err, ErrUnknown) {
		t.Errorf("another SHIP id: %v, want ErrUnknown", err)
	}
	if err := m.Remove("", ""); !errors.Is(err, ErrUnknown) {
		t.Errorf("no identifier: %v, want ErrUnknown", err)
	}
	if err := m.Remove("", "BOX-1"); err != nil {
		t.Fatal(err)
	}
	if len(svc.unregistered) != 1 || svc.unregistered[0].ShipID != "BOX-1" {
		t.Fatalf("unregistered %+v, want the box", svc.unregistered)
	}
	if NewManager(open(t, dir), "", "", nil).Paired() {
		t.Fatal("removed box still stored")
	}
}

// The SKI is stored when the box connects, and an entry for the typed SKI
// becomes one with it, so one removal ends the trust. Bite: no store update in
// RemoteServiceConnected.
func TestConnectionCompletesTheEntry(t *testing.T) {
	t.Parallel()
	for _, typed := range []bool{false, true} {
		dir := t.TempDir()
		svc := &fakeService{}
		m := NewManager(open(t, dir), "", "", nil)
		m.Attach(svc)
		m.ServiceAutoTrusted(nil, paired)
		if typed {
			if err := m.Add(skiA, "192.0.2.7"); err != nil {
				t.Fatal(err)
			}
		}
		m.RemoteServiceConnected(nil, connected)
		got := NewManager(open(t, dir), "", "", nil).store.Identities()
		if len(got) != 1 || got[0].SKI != skiA || got[0].ShipID != "BOX-1" || got[0].Fingerprint != "ab12" ||
			got[0].PairingType != shipapi.PairingTypeAddCu || (got[0].IPv4 == "192.0.2.7") != typed {
			t.Fatalf("typed=%v: stored %+v, want one complete entry", typed, got)
		}
		if err := m.Remove(skiA, "BOX-1"); err != nil {
			t.Fatal(err)
		}
		if NewManager(open(t, dir), "", "", nil).Paired() {
			t.Fatalf("typed=%v: the box is trusted again at the next start", typed)
		}
		if n := len(svc.unregistered); n != 1 || svc.unregistered[n-1].SKI != skiA {
			t.Fatalf("typed=%v: unregistered %+v, want the SKI, which closes the connection", typed, svc.unregistered)
		}
	}
}

// Two entries that share only what a device says of itself stay two; both go
// when the box is removed by that SHIP id.
func TestSHIPIDDoesNotJoinEntries(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	svc := &fakeService{}
	m := NewManager(open(t, dir), "", "", nil)
	m.Attach(svc)
	m.ServiceAutoTrusted(nil, paired)
	for _, id := range []shipapi.ServiceIdentity{{SKI: skiB, ShipID: "BOX-1"}, {SKI: skiA}} {
		if err := m.store.Upsert(Entry{ServiceIdentity: id, Source: SourceAccepted}); err != nil {
			t.Fatal(err)
		}
	}
	if got := m.store.Identities(); len(got) != 3 {
		t.Fatalf("stored %+v, want three entries", got)
	}
	if err := m.Remove("", "BOX-1"); err != nil {
		t.Fatal(err)
	}
	if got := NewManager(open(t, dir), "", "", nil).store.Identities(); len(got) != 1 || got[0].SKI != skiA {
		t.Fatalf("stored %+v, want only the unrelated box", got)
	}
	// each with its full identity: without a SKI the hub needs both others
	if len(svc.unregistered) != 2 || svc.unregistered[0] != paired || svc.unregistered[1].SKI != skiB {
		t.Fatalf("unregistered %+v, want both entries as stored", svc.unregistered)
	}
}

// Typing the SKI of a stored box keeps what is known of it.
func TestAddKeepsTheIdentity(t *testing.T) {
	t.Parallel()
	m := NewManager(open(t, t.TempDir()), "", "", nil)
	m.ServiceAutoTrusted(nil, connected)
	if err := m.Add(skiA, ""); err != nil {
		t.Fatal(err)
	}
	if got := m.store.Identities(); len(got) != 1 || got[0].ServiceIdentity != connected || got[0].Source != SourceManual {
		t.Fatalf("stored %+v, want %+v", got, connected)
	}
}

// A device can't take over the entry of another one by naming its SHIP id, and
// an untrusted one adds none.
func TestIdentityOfAnotherDeviceChangesNothing(t *testing.T) {
	t.Parallel()
	m := NewManager(open(t, t.TempDir()), "", "", nil)
	m.ServiceAutoTrusted(nil, connected)
	before := m.store.Identities()
	for _, id := range []shipapi.ServiceIdentity{
		{SKI: skiB, ShipID: "BOX-1"},
		{SKI: skiB, ShipID: "BOX-1", Fingerprint: "cd34"},
		{ShipID: "BOX-1", Fingerprint: "cd34"},
		{SKI: skiB},
		{ShipID: "BOX-1"},
	} {
		m.ServiceUpdated(id)
		m.RemoteServiceConnected(nil, id)
	}
	if got := m.store.Identities(); !slices.Equal(got, before) {
		t.Fatalf("stored %+v, want %+v", got, before)
	}
}
