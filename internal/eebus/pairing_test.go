// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors. Portions derived from evcc, Copyright evcc.io (andig, naltatis, premultiply), MIT.

package eebus_test

import (
	"encoding/hex"
	"log/slog"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	shipapi "github.com/enbility/ship-go/api"
	"github.com/enbility/ship-go/mdns"

	"github.com/SukramJ/go-eebus2mqtt/internal/eebus"
	"github.com/SukramJ/go-eebus2mqtt/internal/eebus/eebustest"
	"github.com/SukramJ/go-eebus2mqtt/internal/identity"
	"github.com/SukramJ/go-eebus2mqtt/internal/trust"
)

// The SHIP-level pairing tests: the bridge is a real eebus-go service with its
// trust manager, the remote side the SHIP-only eebustest.ShipPeer, which dials
// 127.0.0.1 without mDNS. The bridge's own mDNS still starts (eebus-go creates
// its provider privately, service/service.go:140-152); it is not needed for
// the connection.

// shipBridge is one running bridge over a data directory.
type shipBridge struct {
	svc   *eebus.Service
	trust *trust.Manager
	port  int
	dir   string
	// shipID is the identity's, not what the service made of it.
	shipID string
	stop   func()
}

type bridgeOpts struct {
	dir, remoteSKI string
	port           int
	pairing        bool
}

// startShipBridge composes the service as cmd/eebus2mqtt/source.go does:
// identity, trust store, manager as reader, Attach before Start.
func startShipBridge(t *testing.T, o bridgeOpts) *shipBridge {
	t.Helper()
	if o.dir == "" {
		o.dir = t.TempDir()
	}
	if o.port == 0 {
		o.port = eebustest.FreePort(t)
	}
	id, err := identity.LoadOrCreate(identity.Options{
		DataDir: o.dir, CertPath: o.dir + "/cert.pem", KeyPath: o.dir + "/key.pem",
		Brand: "go-eebus2mqtt", DeviceCode: "EEBUS2MQTT_TEST",
	})
	if err != nil {
		t.Fatal(err)
	}
	store, err := trust.Open(o.dir)
	if err != nil {
		t.Fatal(err)
	}
	mgr := trust.NewManager(store, o.remoteSKI, "", slog.New(slog.DiscardHandler))
	opts := eebus.Options{
		Identity:    eebus.Identity{Vendor: "SukramJ", Brand: "go-eebus2mqtt", Model: "Bridge", Serial: "0003"},
		Certificate: id.Certificate,
		Port:        o.port,
		ShipID:      id.ShipID,
		Mdns:        mdns.MdnsProviderSelectionGoZeroConfOnly,
	}
	if o.pairing {
		opts.Pairing = shipapi.NewPairingConfig(shipapi.PairingModeListener, store.Secret())
		opts.RingBuffer = store
	}
	svc, err := eebus.New(opts, mgr)
	if err != nil {
		t.Fatal(err)
	}
	mgr.Attach(svc)
	if err := svc.Start(); err != nil {
		t.Fatal(err)
	}
	b := &shipBridge{svc: svc, trust: mgr, port: o.port, dir: o.dir, shipID: id.ShipID}
	b.stop = sync.OnceFunc(svc.Shutdown)
	t.Cleanup(b.stop)
	return b
}

// shipWithin is how long a dial may take: the first connection delay is
// up to 3 s (ship-go: hub/hub.go:27-31), the handshake a few hundred ms.
const shipWithin = 15 * time.Second

func pendingSKI(m *trust.Manager, ski string) bool {
	pending := m.Pending()
	for i := range pending {
		if pending[i].Identity.SKI == ski {
			return true
		}
	}
	return false
}

// Harness proof: a peer whose SKI the bridge trusts (REMOTE_SKI) completes
// the SHIP handshake over 127.0.0.1 without mDNS.
func TestShipPeer_Connects(t *testing.T) {
	t.Parallel()
	peer := eebustest.NewShipPeer(t)
	b := startShipBridge(t, bridgeOpts{remoteSKI: peer.SKI()})
	peer.Dial(b.svc.SKI(), b.port)
	eventually(t, shipWithin, "peer connected to the trusted bridge", func() bool { return peer.Connected(b.svc.SKI()) })
}

// never asserts that cond stays false for the whole of d.
func never(t *testing.T, d time.Duration, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		if cond() {
			t.Fatalf("%s", what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// An unknown SKI is held as pending and never connected or stored without
// a web action: the server's hello phase waits unless the SKI is trusted
// or auto-accept is on (ship-go v0.7.0: ship/handshake.go:141-143).
func TestSHIP_UnknownSKIStaysPending(t *testing.T) {
	t.Parallel()
	peer := eebustest.NewShipPeer(t)
	b := startShipBridge(t, bridgeOpts{})
	peer.Dial(b.svc.SKI(), b.port)
	// The first dial comes within 3 s (hub/hub.go:27-31); 5 s more as the
	// spec asks.
	sawPending := false
	never(t, 8*time.Second, "an unknown SKI connected without an accept", func() bool {
		sawPending = sawPending || pendingSKI(b.trust, peer.SKI())
		return peer.Connected(b.svc.SKI())
	})
	if !sawPending {
		t.Fatal("the peer's request was never listed as pending")
	}
	if got := b.trust.Trusted(); len(got) != 0 {
		t.Fatalf("trusted = %+v, want none", got)
	}
	store, err := trust.Open(b.dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := store.Identities(); len(got) != 0 {
		t.Fatalf("trust.json identities = %+v, want none", got)
	}
}

// Accepting a pending request connects it, and the trust survives a
// restart on the same DATA_DIR.
func TestSHIP_AcceptPending(t *testing.T) {
	t.Parallel()
	peer := eebustest.NewShipPeer(t)
	dir := t.TempDir()
	b := startShipBridge(t, bridgeOpts{dir: dir})
	peer.Dial(b.svc.SKI(), b.port)
	eventually(t, shipWithin, "pending", func() bool { return pendingSKI(b.trust, peer.SKI()) })
	if err := b.trust.Accept(peer.SKI()); err != nil {
		t.Fatal(err)
	}
	eventually(t, shipWithin, "connected after accept", func() bool { return peer.Connected(b.svc.SKI()) })

	b.stop()
	eventually(t, shipWithin, "peer saw the bridge go", func() bool { return peer.Disconnects() >= 1 && !peer.Connected(b.svc.SKI()) })
	again := startShipBridge(t, bridgeOpts{dir: dir, port: b.port})
	if again.svc.SKI() != b.svc.SKI() {
		t.Fatalf("SKI changed across the restart: %s → %s", b.svc.SKI(), again.svc.SKI())
	}
	eventually(t, 2*shipWithin, "reconnected after the restart with no action", func() bool { return peer.Connected(again.svc.SKI()) })
	if pendingSKI(again.trust, peer.SKI()) {
		t.Fatal("the accepted peer is pending again after the restart")
	}
}

// A SKI typed on the pairing page first: the peer connects and is never
// listed as pending (ship-go: hub/hub_pairing.go:117-170).
func TestSHIP_ManualSKI(t *testing.T) {
	t.Parallel()
	peer := eebustest.NewShipPeer(t)
	b := startShipBridge(t, bridgeOpts{})
	var mu sync.Mutex
	sawPending := false
	b.trust.OnChange(func() {
		if pendingSKI(b.trust, peer.SKI()) {
			mu.Lock()
			sawPending = true
			mu.Unlock()
		}
	})
	if err := b.trust.Add(peer.SKI(), ""); err != nil {
		t.Fatal(err)
	}
	peer.Dial(b.svc.SKI(), b.port)
	eventually(t, shipWithin, "connected with the SKI added", func() bool { return peer.Connected(b.svc.SKI()) })
	mu.Lock()
	defer mu.Unlock()
	if sawPending || pendingSKI(b.trust, peer.SKI()) {
		t.Fatal("a pre-trusted SKI was listed as pending")
	}
}

// Deny aborts the waiting handshake: the peer is told trust was denied
// and does not connect (ship-go: hub/hub_pairing.go:232-247). Remove
// closes a trusted connection (:188-216).
func TestSHIP_DenyAndRemove(t *testing.T) {
	t.Parallel()
	t.Run("deny", func(t *testing.T) {
		t.Parallel()
		peer := eebustest.NewShipPeer(t)
		b := startShipBridge(t, bridgeOpts{})
		peer.Dial(b.svc.SKI(), b.port)
		eventually(t, shipWithin, "pending", func() bool { return pendingSKI(b.trust, peer.SKI()) })
		if err := b.trust.Deny(peer.SKI()); err != nil {
			t.Fatal(err)
		}
		eventually(t, 5*time.Second, "the peer was told trust is denied", func() bool {
			return peer.Saw(b.svc.SKI(), shipapi.ConnectionStateRemoteDeniedTrust)
		})
		never(t, 2*time.Second, "a denied peer connected", func() bool { return peer.Connected(b.svc.SKI()) })
	})
	t.Run("remove", func(t *testing.T) {
		t.Parallel()
		peer := eebustest.NewShipPeer(t)
		b := startShipBridge(t, bridgeOpts{})
		if err := b.trust.Add(peer.SKI(), ""); err != nil {
			t.Fatal(err)
		}
		peer.Dial(b.svc.SKI(), b.port)
		eventually(t, shipWithin, "connected", func() bool { return peer.Connected(b.svc.SKI()) })
		if err := b.trust.Remove(peer.SKI(), ""); err != nil {
			t.Fatal(err)
		}
		eventually(t, 5*time.Second, "the connection was closed on remove", func() bool {
			return peer.Disconnects() >= 1 && !peer.Connected(b.svc.SKI())
		})
	})
}

// A box the Pairing Service trusted, known by SHIP id and fingerprint only: its
// connection completes the stored entry, and removing the listed box closes
// that connection.
func TestSHIP_RemoveBoxOfThePairingService(t *testing.T) {
	t.Parallel()
	peer := eebustest.NewShipPeer(t)
	b := startShipBridge(t, bridgeOpts{})
	id := peer.Identity()
	id.SKI, id.PairingType = "", shipapi.PairingTypeAddCu
	b.svc.RegisterRemoteService(id) // the hub does so before it reports the box
	b.trust.ServiceAutoTrusted(nil, id)
	peer.Dial(b.svc.SKI(), b.port)
	eventually(t, shipWithin, "connected and stored with the SKI", func() bool {
		got := b.trust.Trusted()
		return peer.Connected(b.svc.SKI()) && len(got) == 1 && got[0].SKI == peer.SKI() && got[0].ShipID == id.ShipID
	})
	if err := b.trust.Remove(peer.SKI(), id.ShipID); err != nil {
		t.Fatal(err)
	}
	eventually(t, 5*time.Second, "the connection was closed on remove", func() bool {
		return peer.Disconnects() >= 1 && !peer.Connected(b.svc.SKI())
	})
	never(t, 4*time.Second, "a removed box connected again", func() bool { return peer.Connected(b.svc.SKI()) })
	b.stop()
	again := startShipBridge(t, bridgeOpts{dir: b.dir, port: b.port})
	if again.trust.Paired() {
		t.Error("the box is trusted after a restart")
	}
	// the peer dials again; the first delay is up to 3 s (ship-go: hub/hub.go:27-31)
	never(t, 8*time.Second, "a removed box connected after a restart", func() bool { return peer.Connected(again.svc.SKI()) })
}

var qrFingerprint = regexp.MustCompile(`FPH256:[0-9A-Fa-f]{64};`)

// The QR text carries the Pairing Service secret as SPSEC (upper-case
// hex, 32 digits) and the fingerprint (64 digits) only with the service on (ship-go:
// hub/hub_pairing.go:662-714; evcc f8b532c8a:
// server/eebus/test/pairing_test.go:144-145). Setup only, no Start.
func TestATC_TC_SPS_QR_001_QRText(t *testing.T) {
	t.Parallel()
	for _, on := range []bool{true, false} {
		dir := t.TempDir()
		id, err := identity.LoadOrCreate(identity.Options{
			DataDir: dir, CertPath: dir + "/cert.pem", KeyPath: dir + "/key.pem",
			Brand: "go-eebus2mqtt", DeviceCode: "EEBUS2MQTT_TEST",
		})
		if err != nil {
			t.Fatal(err)
		}
		store, err := trust.Open(dir)
		if err != nil {
			t.Fatal(err)
		}
		opts := eebus.Options{
			Identity:    eebus.Identity{Vendor: "SukramJ", Brand: "go-eebus2mqtt", Model: "Bridge", Serial: "0004"},
			Certificate: id.Certificate, Port: eebustest.FreePort(t), ShipID: id.ShipID,
		}
		if on {
			opts.Pairing = shipapi.NewPairingConfig(shipapi.PairingModeListener, store.Secret())
			opts.RingBuffer = store
		}
		svc, err := eebus.New(opts, eebustest.NopReader{})
		if err != nil {
			t.Fatal(err)
		}
		qr, err := svc.QRCodeText()
		if err != nil {
			t.Fatal(err)
		}
		secret := "SPSEC:" + strings.ToUpper(hex.EncodeToString(store.Secret()))
		switch {
		case on && (!strings.Contains(qr, secret+";") || !qrFingerprint.MatchString(qr) || !strings.Contains(qr, "ID:"+id.ShipID+";")):
			t.Errorf("service on: QR %q lacks %s, a fingerprint of 64 hex digits or the id", qr, secret)
		case on && len(store.Secret()) != 16:
			t.Errorf("the secret has %d bytes, want 16", len(store.Secret()))
		case !on && (strings.Contains(qr, "SPSEC:") || strings.Contains(qr, "FPH256:")):
			t.Errorf("service off: QR %q carries the secret or the fingerprint", qr)
		}
		if !strings.Contains(qr, id.ShipID) {
			t.Errorf("QR %q lacks the SHIP id %s", qr, id.ShipID)
		}
	}
}
