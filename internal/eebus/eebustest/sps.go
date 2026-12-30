// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package eebustest

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"maps"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	shipapi "github.com/enbility/ship-go/api"
	"github.com/enbility/ship-go/cert"
	"github.com/enbility/ship-go/hub"
	"github.com/enbility/ship-go/logging"
	"github.com/enbility/ship-go/mdns"
)

// The harness of the SHIP Pairing Service tests. The device under test is
// the pinned ship-go hub with ship-go's mDNS manager, not the bridge
// service: eebus-go keeps the manager private (service/service.go:140-155),
// so a record cannot be handed to the running bridge without multicast.
// Only the mDNS provider is a fake.

// The service types as the manager compares them (ship-go: mdns/mdns.go:942-953).
const (
	SpsShipService    = "_ship._tcp"
	SpsPairingService = "_shippairing._tcp"
)

// SpsKeys are the keys of a pairing record, in the order of the digest's
// input; the digest itself is last and not part of it (ship-go:
// pairing/hmac.go:85-101, checked against the example of SPS V1.0.0,
// Annex A.3 by TestSpsDigest).
var SpsKeys = []string{
	"txtvers", "parType", "forId", "forPar", "trustId", "trustPar",
	"trustCurve", "type", "trustNonce", "alg", "digest",
}

// SpsDigest calculates a record's digest without ship-go's calculator: an
// HMAC-SHA256 over the "key=value;" text, keyed with secret and nonce.
func SpsDigest(secret []byte, rec map[string]string) (string, error) {
	nonce, err := hex.DecodeString(rec["trustNonce"])
	if err != nil {
		return "", err
	}
	mac := hmac.New(sha256.New, append(append([]byte(nil), secret...), nonce...))
	for _, k := range SpsKeys[:len(SpsKeys)-1] {
		mac.Write([]byte(k + "=" + rec[k] + ";"))
	}
	return strings.ToUpper(hex.EncodeToString(mac.Sum(nil))), nil
}

// spsIdentity is a fresh certificate with what SHIP derives from it.
type spsIdentity struct {
	cert                 tls.Certificate
	ski, fp, shipID      string
	port                 int
	local                *shipapi.ServiceDetails
	brand, model, serial string
}

func newSpsIdentity(tb testing.TB, prefix string) *spsIdentity {
	tb.Helper()
	c, err := cert.CreateCertificate("", "Demo", "DE", strings.ToUpper(prefix))
	if err != nil {
		tb.Fatal(err)
	}
	leaf, err := x509.ParseCertificate(c.Certificate[0])
	if err != nil {
		tb.Fatal(err)
	}
	id := &spsIdentity{cert: c, port: FreePort(tb), brand: "Demo", model: prefix, serial: "1"}
	if id.ski, err = cert.SkiFromCertificate(leaf); err != nil {
		tb.Fatal(err)
	}
	if id.fp, err = cert.FingerprintFromCertificate(leaf); err != nil {
		tb.Fatal(err)
	}
	id.fp = strings.ToUpper(id.fp)
	id.shipID = "Demo-" + prefix + "-" + id.ski[:8]
	if id.local, err = shipapi.NewServiceDetails(id.ski, id.fp, id.shipID); err != nil {
		tb.Fatal(err)
	}
	return id
}

// SpsAnnouncement is one service the device under test announced.
type SpsAnnouncement struct {
	Type, Name string
	Port       int
	TXT        []string
}

// spsProvider is an mDNS provider without a network: it keeps the
// manager's callback and what the manager announces.
type spsProvider struct {
	marker map[string]string // see spsMarker

	mu        sync.Mutex
	cb        shipapi.MdnsResolveCB
	announced []SpsAnnouncement
}

var _ shipapi.MdnsProviderInterface = (*spsProvider)(nil)

func (p *spsProvider) Start(_ shipapi.PairingMode, _ bool, cb shipapi.MdnsResolveCB) bool {
	p.mu.Lock()
	p.cb = cb
	p.mu.Unlock()
	p.report(SpsPairingService, spsMarker, 0, p.marker, false)
	return true
}

func (p *spsProvider) Shutdown() {}

func (p *spsProvider) AnnounceService(serviceType, name string, port int, txt []string) (string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.announced = append(p.announced, SpsAnnouncement{Type: serviceType, Name: name, Port: port, TXT: append([]string(nil), txt...)})
	return name, nil
}

func (p *spsProvider) UnannounceService(string) error { return nil }

// report delivers a record as the providers do: keys folded to lower case
// (ship-go: mdns/helper.go:34-52), on the caller's goroutine. The callback
// takes a map, so the order of the keys cannot be presented.
func (p *spsProvider) report(serviceType, name string, port int, txt map[string]string, remove bool) {
	p.mu.Lock()
	cb := p.cb
	p.mu.Unlock()
	elements := make(map[string]string, len(txt))
	for k, v := range txt {
		elements[strings.ToLower(k)] = v
	}
	cb(elements, name, "127.0.0.1", serviceType, []net.IP{net.IPv4(127, 0, 0, 1)}, port, remove)
}

// spsMarker is a request for another certificate (forPar) that is announced
// from before the start on. Whenever the listener starts, it evaluates the records
// already announced on its own goroutine (ship-go: pairing/listener.go:93-103);
// the marker's failure tells that it has read them, so that the next
// record is evaluated once and by the goroutine that announces it.
const spsMarker = "Demo-marker"

// spsRing is the replay store, in memory.
type spsRing struct {
	mu      sync.Mutex
	entries []shipapi.DigestEntry
	next    int
}

func (r *spsRing) LoadRingBuffer() ([]shipapi.DigestEntry, int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]shipapi.DigestEntry(nil), r.entries...), r.next, nil
}

func (r *spsRing) SaveRingBuffer(entries []shipapi.DigestEntry, next int) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.entries, r.next = append([]shipapi.DigestEntry(nil), entries...), next
	return nil
}

// SpsReject is one request the device under test reported as failed.
type SpsReject struct {
	ID     shipapi.ServiceIdentity
	Reason error
}

// SpsListener is the device under test: a ship-go hub in listener mode. As
// a reader it records the hub's decisions; like the bridge it lets an
// untrusted peer wait for trust (internal/eebus/service.go).
type SpsListener struct {
	*ShipPeer
	id       *spsIdentity
	secret   []byte
	provider *spsProvider
	stop     sync.Once

	smu      sync.Mutex
	trusted  []shipapi.ServiceIdentity
	rejected []SpsReject
	starts   int                                // of the pairing listener, by the marker's failures
	ids      map[string]shipapi.ServiceIdentity // connected, by SKI
}

var _ shipapi.PairingServiceReaderInterface = (*SpsListener)(nil)

// NewSpsListener starts the device under test on a free port.
func NewSpsListener(tb testing.TB) *SpsListener {
	tb.Helper()
	id := newSpsIdentity(tb, "devA")
	secret := make([]byte, 16)
	if _, err := rand.Read(secret); err != nil {
		tb.Fatal(err)
	}
	l := &SpsListener{
		ShipPeer: &ShipPeer{ski: id.ski, connected: map[string]bool{}, states: map[string][]shipapi.ConnectionState{}},
		id:       id, secret: secret, provider: &spsProvider{}, ids: map[string]shipapi.ServiceIdentity{},
	}
	l.provider.marker = map[string]string{
		"txtvers": "1", "parType": "fpSha256", "type": "addCu", "alg": "hmacSha256", "trustCurve": "secp256r1",
		"forId": id.shipID, "forPar": strings.Repeat("0", 64), "trustId": spsMarker, "trustPar": strings.Repeat("0", 64),
		"trustNonce": strings.Repeat("0", 32), "digest": strings.Repeat("0", 64),
	}
	m := mdns.NewMDNS(id.ski, id.brand, id.model, "EnergyManagementSystem", id.serial,
		[]shipapi.DeviceCategoryType{shipapi.DeviceCategoryTypeEnergyManagementSystem},
		id.shipID, id.shipID, id.port, nil, mdns.MdnsProviderSelectionTestSetup)
	m.SetMdnsProvider(l.provider)
	// Set by every listener: a test of the package's own logger, which runs
	// in no parallel test, puts the discarding one back.
	logging.SetLogging(shipTraceLog)
	h, err := hub.NewHub(l, m, id.port, id.cert, id.local,
		shipapi.NewPairingConfig(shipapi.PairingModeListener, secret), &spsRing{})
	if err != nil {
		tb.Fatal(err)
	}
	if err := h.Start(); err != nil {
		tb.Fatal(err)
	}
	l.hub = h
	tb.Cleanup(l.Stop)
	l.waitStarts(tb, 1)
	return l
}

// Stop ends the device under test.
func (l *SpsListener) Stop() { l.stop.Do(l.hub.Shutdown) }

// Request is a valid pairing request of z for the listener.
func (l *SpsListener) Request(tb testing.TB, z *SpsRequester) map[string]string {
	tb.Helper()
	nonce := make([]byte, 16)
	if _, err := rand.Read(nonce); err != nil {
		tb.Fatal(err)
	}
	rec := map[string]string{
		"txtvers": "1", "parType": "fpSha256", "type": "addCu", "alg": "hmacSha256", "trustCurve": "secp256r1",
		"forId": l.id.shipID, "forPar": l.id.fp, "trustId": z.id.shipID, "trustPar": z.id.fp,
		"trustNonce": strings.ToUpper(hex.EncodeToString(nonce)),
	}
	l.Sign(tb, rec)
	return rec
}

// Sign sets the digest that belongs to the record as it is.
func (l *SpsListener) Sign(tb testing.TB, rec map[string]string) {
	tb.Helper()
	d, err := SpsDigest(l.secret, rec)
	if err != nil {
		tb.Fatal(err)
	}
	rec["digest"] = d
}

// Announce reports a pairing record under an instance name and SRV port.
// The listener has evaluated it when Announce returns.
func (l *SpsListener) Announce(instance string, port int, rec map[string]string) {
	l.provider.report(SpsPairingService, instance, port, maps.Clone(rec), false)
}

// Withdraw reports the goodbye of a pairing instance.
func (l *SpsListener) Withdraw(instance string) {
	l.provider.report(SpsPairingService, instance, 0, nil, true)
}

// AnnounceShip reports z's SHIP service, so that the listener may dial it.
func (l *SpsListener) AnnounceShip(z *SpsRequester) {
	l.provider.report(SpsShipService, z.id.shipID, z.id.port, map[string]string{
		"txtvers": "1", "id": z.id.shipID, "path": "/ship/", "ski": z.id.ski, "register": "false",
		"brand": z.id.brand, "model": z.id.model, "type": "GridGuard",
	}, false)
}

// Announced is what the listener announced so far.
func (l *SpsListener) Announced() []SpsAnnouncement {
	l.provider.mu.Lock()
	defer l.provider.mu.Unlock()
	return append([]SpsAnnouncement(nil), l.provider.announced...)
}

// Trusted lists the units trusted through a request, in order.
func (l *SpsListener) Trusted() []shipapi.ServiceIdentity {
	l.smu.Lock()
	defer l.smu.Unlock()
	return append([]shipapi.ServiceIdentity(nil), l.trusted...)
}

// Rejected lists the requests reported as failed, in order.
func (l *SpsListener) Rejected() []SpsReject {
	l.smu.Lock()
	defer l.smu.Unlock()
	return append([]SpsReject(nil), l.rejected...)
}

// ControlUnit is the trusted control unit the hub holds, nil if none.
func (l *SpsListener) ControlUnit() *shipapi.ServiceDetails { return l.hub.GetTrustedAddCuDevice() }

// Trusts reports whether the hub holds the unit a request names as trusted.
func (l *SpsListener) Trusts(rec map[string]string) bool {
	s := l.hub.ServiceFor(shipapi.NewServiceIdentity("", rec["trustPar"], rec["trustId"]))
	return s != nil && s.Trusted()
}

func (l *SpsListener) startsSeen() int {
	l.smu.Lock()
	defer l.smu.Unlock()
	return l.starts
}

func (l *SpsListener) waitStarts(tb testing.TB, n int) {
	tb.Helper()
	for deadline := time.Now().Add(5 * time.Second); l.startsSeen() < n; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			tb.Fatal("the pairing listener did not start")
		}
	}
}

// Untrust removes the trust of z, the control unit, and waits until the
// listener evaluates requests again.
func (l *SpsListener) Untrust(tb testing.TB, z *SpsRequester) {
	tb.Helper()
	n := l.startsSeen()
	l.Remove(z)
	l.waitStarts(tb, n+1)
}

// Remove removes the trust of z, the user's action that starts the
// listener again (ship-go: hub/hub_pairing.go:188-216), without waiting.
func (l *SpsListener) Remove(z *SpsRequester) {
	l.hub.UnregisterRemoteService(shipapi.NewServiceIdentity(z.id.ski, z.id.fp, z.id.shipID))
}

// Peer is the identity the listener reported as connected under z's SKI.
func (l *SpsListener) Peer(z *SpsRequester) (shipapi.ServiceIdentity, bool) {
	l.smu.Lock()
	defer l.smu.Unlock()
	id, ok := l.ids[z.id.ski]
	return id, ok
}

// Attempted reports whether z's own connection attempt reached the listener
// and waited there for trust.
func (l *SpsListener) Attempted(z *SpsRequester) bool {
	return l.Saw(z.id.ski, shipapi.ConnectionStateReceivedPairingRequest)
}

// RemoteServiceConnected implements the hub reader.
func (l *SpsListener) RemoteServiceConnected(id shipapi.ServiceIdentity) {
	l.smu.Lock()
	l.ids[id.SKI] = id
	l.smu.Unlock()
	l.ShipPeer.RemoteServiceConnected(id)
}

// ServiceAutoTrusted implements the pairing reader.
func (l *SpsListener) ServiceAutoTrusted(id shipapi.ServiceIdentity) {
	l.smu.Lock()
	defer l.smu.Unlock()
	l.trusted = append(l.trusted, id)
}

// ServiceAutoTrustFailed implements the pairing reader.
func (l *SpsListener) ServiceAutoTrustFailed(id shipapi.ServiceIdentity, reason error) {
	if reason == nil {
		reason = errors.New("no reason")
	}
	l.smu.Lock()
	defer l.smu.Unlock()
	if id.ShipID == spsMarker {
		l.starts++
		return
	}
	l.rejected = append(l.rejected, SpsReject{ID: id, Reason: reason})
}

// ServiceAutoTrustRemoved implements the pairing reader.
func (l *SpsListener) ServiceAutoTrustRemoved(shipapi.ServiceIdentity, string) {}

// SpsRequester is a control box (devZ): a ShipPeer that already trusts the
// listener and connects only when told to.
type SpsRequester struct {
	*ShipPeer
	id   *spsIdentity
	stop sync.Once
}

// NewSpsRequester starts a box that accepts the listener's connection. It
// dials only after Connect.
func NewSpsRequester(tb testing.TB, l *SpsListener) *SpsRequester {
	tb.Helper()
	id := newSpsIdentity(tb, "devZ")
	p := &ShipPeer{ski: id.ski, mdns: newStubMdns(), connected: map[string]bool{}, states: map[string][]shipapi.ConnectionState{}}
	h, err := hub.NewHub(p, p.mdns, id.port, id.cert, id.local, nil, nil)
	if err != nil {
		tb.Fatal(err)
	}
	if err := h.Start(); err != nil {
		tb.Fatal(err)
	}
	p.hub = h
	h.RegisterRemoteService(shipapi.NewServiceIdentity(l.id.ski, "", ""))
	z := &SpsRequester{ShipPeer: p, id: id}
	tb.Cleanup(z.Stop)
	return z
}

// Connect lets the box dial the listener; the first dial comes within 3 s.
func (z *SpsRequester) Connect(l *SpsListener) { z.Dial(l.id.ski, l.id.port) }

// Stop ends the box's SHIP service.
func (z *SpsRequester) Stop() {
	z.stop.Do(func() {
		z.mdns.Shutdown()
		z.hub.Shutdown()
	})
}

// ShipID is the box's SHIP id.
func (z *SpsRequester) ShipID() string { return z.id.shipID }

// Fingerprint is the SHA-256 fingerprint of the box's certificate.
func (z *SpsRequester) Fingerprint() string { return z.id.fp }
