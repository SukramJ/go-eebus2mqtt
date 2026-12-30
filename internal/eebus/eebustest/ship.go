// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package eebustest

import (
	"crypto/x509"
	"net"
	"sync"
	"testing"
	"time"

	shipapi "github.com/enbility/ship-go/api"
	"github.com/enbility/ship-go/cert"
	"github.com/enbility/ship-go/hub"
)

// ShipPeer is a SHIP-only remote service: a ship-go hub without SPINE whose
// mDNS is a stub. It finds the bridge only through Dial, which reports the
// bridge at 127.0.0.1 to the hub as if mDNS had (ship-go v0.7.0:
// hub/hub_mdns.go:16). The hub dials trusted services only
// (hub/hub_connections_retry.go:61-63), so Dial trusts the bridge first; the
// bridge sees an incoming connection it may or may not trust, which is what
// the pairing tests need. No multicast is used by the peer.
type ShipPeer struct {
	id    shipapi.ServiceIdentity
	hub   *hub.Hub
	ski   string
	port  int
	mdns  *stubMdns
	setup setupFunc // nil: the peer speaks no SPINE

	mu           sync.Mutex
	connected    map[string]bool
	disconnected int
	states       map[string][]shipapi.ConnectionState
}

type setupFunc func(shipapi.ServiceIdentity, shipapi.ShipConnectionDataWriterInterface) shipapi.ShipConnectionDataReaderInterface

// NewShipPeer creates and starts the peer on a free port; it is shut down
// by the test's cleanup.
func NewShipPeer(tb testing.TB) *ShipPeer {
	tb.Helper()
	return newShipPeer(tb, nil)
}

func newShipPeer(tb testing.TB, setup setupFunc) *ShipPeer {
	tb.Helper()
	c, err := cert.CreateCertificate("", "Demo", "DE", "SHIPPEER")
	if err != nil {
		tb.Fatal(err)
	}
	leaf, err := x509.ParseCertificate(c.Certificate[0])
	if err != nil {
		tb.Fatal(err)
	}
	ski, err := cert.SkiFromCertificate(leaf)
	if err != nil {
		tb.Fatal(err)
	}
	fp, err := cert.FingerprintFromCertificate(leaf)
	if err != nil {
		tb.Fatal(err)
	}
	local, err := shipapi.NewServiceDetails(ski, fp, "Demo-ShipPeer-"+ski[:8])
	if err != nil {
		tb.Fatal(err)
	}
	port := FreePort(tb)
	p := &ShipPeer{id: local.ToServiceIdentity(), ski: ski, port: port, setup: setup, mdns: newStubMdns(), connected: map[string]bool{}, states: map[string][]shipapi.ConnectionState{}}
	// No pairing config: the peer is a plain SHIP client (hub/hub.go:120-127).
	h, err := hub.NewHub(p, p.mdns, port, c, local, nil, nil)
	if err != nil {
		tb.Fatal(err)
	}
	if err := h.Start(); err != nil {
		tb.Fatal(err)
	}
	p.hub = h
	tb.Cleanup(func() {
		p.mdns.Shutdown()
		h.Shutdown()
	})
	return p
}

// SKI is the peer's SKI.
func (p *ShipPeer) SKI() string { return p.ski }

// Identity is the peer's full identity: SKI, fingerprint and SHIP id.
func (p *ShipPeer) Identity() shipapi.ServiceIdentity { return p.id }

// Port is the port the peer's hub listens on.
func (p *ShipPeer) Port() int { return p.port }

// Trust trusts ski without dialing it.
func (p *ShipPeer) Trust(ski string) {
	p.hub.RegisterRemoteService(shipapi.NewServiceIdentity(ski, "", ""))
}

// Dial trusts the bridge's SKI and reports it at 127.0.0.1:port until the
// peer is shut down; the hub dials it after its connection delay
// (0–3 s on the first attempt, hub/hub.go:27-31).
func (p *ShipPeer) Dial(bridgeSKI string, port int) {
	p.mdns.set(&shipapi.MdnsEntry{
		Name:       "bridge-" + bridgeSKI[:8],
		Ski:        bridgeSKI,
		Identifier: "bridge-" + bridgeSKI[:8],
		Path:       "/ship/", // ship-go: mdns/mdns.go:21
		Host:       "127.0.0.1",
		Port:       port,
		Addresses:  []net.IP{net.IPv4(127, 0, 0, 1)},
	})
	p.hub.RegisterRemoteService(shipapi.NewServiceIdentity(bridgeSKI, "", ""))
}

// Connected reports whether the SHIP connection to ski completed its
// handshake and is up.
func (p *ShipPeer) Connected(ski string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.connected[ski]
}

// Disconnects counts the connections that ended after completing.
func (p *ShipPeer) Disconnects() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.disconnected
}

// Saw reports whether the peer's hub reported state for its connection
// to ski at any time.
func (p *ShipPeer) Saw(ski string, state shipapi.ConnectionState) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, s := range p.states[ski] {
		if s == state {
			return true
		}
	}
	return false
}

// --- api.HubReaderInterface ---

// RemoteServiceConnected implements the hub reader.
func (p *ShipPeer) RemoteServiceConnected(id shipapi.ServiceIdentity) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.connected[id.SKI] = true
}

// RemoteServiceDisconnected implements the hub reader.
func (p *ShipPeer) RemoteServiceDisconnected(id shipapi.ServiceIdentity) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.connected[id.SKI] {
		p.disconnected++
	}
	delete(p.connected, id.SKI)
}

// SetupRemoteService implements the hub reader; without SPINE the bridge's
// messages are dropped.
func (p *ShipPeer) SetupRemoteService(id shipapi.ServiceIdentity, w shipapi.ShipConnectionDataWriterInterface) shipapi.ShipConnectionDataReaderInterface {
	if p.setup != nil {
		return p.setup(id, w)
	}
	return dropReader{}
}

// VisibleRemoteMdnsServicesUpdated implements the hub reader.
func (p *ShipPeer) VisibleRemoteMdnsServicesUpdated([]shipapi.RemoteMdnsService) {}

// ServiceUpdated implements the hub reader.
func (p *ShipPeer) ServiceUpdated(shipapi.ServiceIdentity) {}

// ServicePairingDetailUpdate implements the hub reader; it records the
// states for Saw.
func (p *ShipPeer) ServicePairingDetailUpdate(id shipapi.ServiceIdentity, d *shipapi.ConnectionStateDetail) {
	if d == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.states[id.SKI] = append(p.states[id.SKI], d.State())
}

// AllowWaitingForTrust implements the hub reader; the peer trusts the
// bridge before it dials, so it never waits itself.
func (p *ShipPeer) AllowWaitingForTrust(shipapi.ServiceIdentity) bool { return true }

type dropReader struct{}

func (dropReader) HandleShipPayloadMessage([]byte) {}

// stubMdns is an api.MdnsInterface that announces nothing and reports the
// one entry Dial set, on every RequestMdnsEntries and once a second — a
// real provider re-reports what it still sees, and the hub retries a
// failed dial only on a report (hub/hub_mdns.go:16-86).
type stubMdns struct {
	mu    sync.Mutex
	cb    shipapi.MdnsReportInterface
	entry *shipapi.MdnsEntry
	done  chan struct{}
	once  sync.Once
}

var _ shipapi.MdnsInterface = (*stubMdns)(nil)

func newStubMdns() *stubMdns { return &stubMdns{done: make(chan struct{})} }

func (m *stubMdns) Start(_ shipapi.PairingMode, cb shipapi.MdnsReportInterface) error {
	m.mu.Lock()
	m.cb = cb
	m.mu.Unlock()
	go m.loop()
	return nil
}

func (m *stubMdns) loop() {
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for {
		select {
		case <-m.done:
			return
		case <-t.C:
			m.report()
		}
	}
}

func (m *stubMdns) set(e *shipapi.MdnsEntry) {
	m.mu.Lock()
	m.entry = e
	m.mu.Unlock()
}

// report hands a copy of the entry to the hub, off the caller's goroutine
// (RequestMdnsEntries is called with hub locks held).
func (m *stubMdns) report() {
	m.mu.Lock()
	cb, e := m.cb, m.entry
	m.mu.Unlock()
	select {
	case <-m.done:
		return
	default:
	}
	if cb == nil || e == nil {
		return
	}
	cp := *e
	cb.ReportMdnsEntries(map[string]*shipapi.MdnsEntry{cp.Name: &cp}, true)
}

func (m *stubMdns) Shutdown()                { m.once.Do(func() { close(m.done) }) }
func (m *stubMdns) AnnounceMdnsEntry() error { return nil }
func (m *stubMdns) UnannounceMdnsEntry()     {}
func (m *stubMdns) SetAutoAccept(bool)       {}
func (m *stubMdns) DeviceBrand() string      { return "Demo" }
func (m *stubMdns) DeviceModel() string      { return "ShipPeer" }
func (m *stubMdns) DeviceSerial() string     { return "" }
func (m *stubMdns) DeviceType() string       { return "EnergyManagementSystem" }
func (m *stubMdns) RequestMdnsEntries()      { go m.report() }
func (m *stubMdns) DeviceCategories() []shipapi.DeviceCategoryType {
	return []shipapi.DeviceCategoryType{shipapi.DeviceCategoryTypeGridConnectionHub}
}
