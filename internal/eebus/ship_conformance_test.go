// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package eebus_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	shipapi "github.com/enbility/ship-go/api"
	"github.com/enbility/ship-go/mdns"
	shipmodel "github.com/enbility/ship-go/model"
	"github.com/enbility/spine-go/model"

	"github.com/SukramJ/go-eebus2mqtt/internal/eebus/eebustest"
)

// Test cases of the EEBus SHIP Test Specification V1.0.0 (© EEBus Initiative
// e.V., not included here); the steps are our reading in our own words. The
// peer is eebustest.RawPeer, which has no SHIP logic of its own.
//
// The device under test (DUT) is the bridge service where it is the SHIP
// server. As SHIP client it is the pinned ship-go hub, not the bridge
// service: that one dials only what its private mDNS manager reports
// (eebus-go v0.8.0-sukramj.2: service/service.go:140-155), which takes real
// multicast. These tests find a fault in the library, not in our wiring.

const (
	// shipStep bounds an answer that comes at once; below the library's
	// 10 s timers (ship-go: ship/types.go:20).
	shipStep = 8 * time.Second
	// shipSettle is how long the test cases let a silent phase last before
	// they look at the connection.
	shipSettle = 7 * time.Second
)

// dialBridge starts a bridge that trusts the raw peer and connects it.
func dialBridge(t *testing.T) (*shipBridge, *eebustest.RawPeer) {
	t.Helper()
	id := eebustest.NewRawIdentity(t)
	b := startShipBridge(t, bridgeOpts{remoteSKI: id.SKI()})
	return b, eebustest.DialRaw(t, id, b.port)
}

// dialedByHub lets the pinned hub dial a raw server it trusts.
func dialedByHub(t *testing.T) *eebustest.RawPeer {
	t.Helper()
	id := eebustest.NewRawIdentity(t)
	srv := eebustest.ListenRaw(t, id)
	eebustest.NewShipPeer(t).Dial(id.SKI(), srv.Port())
	return srv.Accept(t, shipWithin)
}

func stillOpen(t *testing.T, p *eebustest.RawPeer, until time.Time) {
	t.Helper()
	if at, closed := p.ClosedBy(until); closed {
		t.Fatalf("connection closed %s after it was opened", at.Sub(p.Opened))
	}
}

func expectCMI(t *testing.T, p *eebustest.RawPeer) {
	t.Helper()
	f, ok := p.Next(shipStep)
	if !ok || !bytes.Equal(f.Data, []byte{0, 0}) {
		t.Fatalf("got %v (received: %t), want the CMI message 00 00", f, ok)
	}
}

// expect is the very next frame, which has to carry this root tag.
func expect(t *testing.T, p *eebustest.RawPeer, typ byte, root string) eebustest.RawFrame {
	t.Helper()
	f, ok := p.Next(shipStep)
	if !ok || f.Type() != typ || f.Root() != root {
		t.Fatalf("got %v (received: %t), want type %d %s", f, ok, typ, root)
	}
	return f
}

// find is the next frame with this root tag; in the data exchange SPINE
// messages may come in between.
func find(t *testing.T, p *eebustest.RawPeer, typ byte, root string) eebustest.RawFrame {
	t.Helper()
	f, ok := p.Find(shipStep, func(f eebustest.RawFrame) bool { return f.Type() == typ && f.Root() == root })
	if !ok {
		t.Fatalf("no message of type %d %s", typ, root)
	}
	return f
}

func decode[T any](t *testing.T, f eebustest.RawFrame) T {
	t.Helper()
	var v T
	if err := f.Decode(&v); err != nil {
		t.Fatalf("%v: %v", f, err)
	}
	return v
}

func expectReady(t *testing.T, p *eebustest.RawPeer) eebustest.RawFrame {
	t.Helper()
	f := expect(t, p, shipmodel.MsgTypeControl, "connectionHello")
	if h := decode[shipmodel.ConnectionHello](t, f); h.ConnectionHello.Phase != shipmodel.ConnectionHelloPhaseTypeReady {
		t.Fatalf("hello %v, want phase ready", f)
	}
	return f
}

func sendReady(t *testing.T, p *eebustest.RawPeer) {
	t.Helper()
	waiting := uint(60000)
	p.SendControl(t, shipmodel.ConnectionHello{ConnectionHello: shipmodel.ConnectionHelloType{
		Phase: shipmodel.ConnectionHelloPhaseTypeReady, Waiting: &waiting,
	}})
}

func protocolHandshake(kind shipmodel.ProtocolHandshakeTypeType) shipmodel.MessageProtocolHandshake {
	return shipmodel.MessageProtocolHandshake{MessageProtocolHandshake: shipmodel.MessageProtocolHandshakeType{
		HandshakeType: kind,
		Version:       shipmodel.Version{Major: 1, Minor: 0},
		Formats:       shipmodel.MessageProtocolFormatsType{Format: []shipmodel.MessageProtocolFormatType{shipmodel.MessageProtocolFormatTypeUTF8}},
	}}
}

// The stages of a client towards a trusting server. Each reaches the next
// from the end of the one before.

func toHello(t *testing.T, p *eebustest.RawPeer) eebustest.RawFrame {
	t.Helper()
	p.Send(t, []byte{0, 0})
	expectCMI(t, p)
	return expectReady(t, p)
}

func toHelloDone(t *testing.T, p *eebustest.RawPeer) {
	t.Helper()
	toHello(t, p)
	sendReady(t, p)
}

func toHandshakeDone(t *testing.T, p *eebustest.RawPeer) {
	t.Helper()
	toHelloDone(t, p)
	p.SendControl(t, protocolHandshake(shipmodel.ProtocolHandshakeTypeTypeAnnounceMax))
	f := expect(t, p, shipmodel.MsgTypeControl, "messageProtocolHandshake")
	p.Send(t, f.Data) // the identical select
}

func sendPinNone(t *testing.T, p *eebustest.RawPeer) {
	t.Helper()
	p.SendControl(t, shipmodel.ConnectionPinState{ConnectionPinState: shipmodel.ConnectionPinStateType{PinState: shipmodel.PinStateTypeNone}})
}

// toDataExchange ends with both access methods exchanged; its result are
// the frames that came before the DUT's own request.
func toDataExchange(t *testing.T, p *eebustest.RawPeer) (before []eebustest.RawFrame) {
	t.Helper()
	toHandshakeDone(t, p)
	expect(t, p, shipmodel.MsgTypeControl, "connectionPinState")
	sendPinNone(t, p)
	_, ok := p.Find(shipStep, func(f eebustest.RawFrame) bool {
		if f.Root() == "accessMethodsRequest" {
			return true
		}
		before = append(before, f)
		return false
	})
	if !ok {
		t.Fatalf("no access methods request of the DUT, got %v", before)
	}
	id := "Demo-RawPeer-01"
	p.SendControl(t, shipmodel.AccessMethods{AccessMethods: shipmodel.AccessMethodsType{Id: &id}})
	accessMethodsID(t, p)
	return before
}

// accessMethodsID asks for the DUT's access methods and is their id.
func accessMethodsID(t *testing.T, p *eebustest.RawPeer) string {
	t.Helper()
	p.SendControl(t, shipmodel.AccessMethodsRequest{})
	am := decode[shipmodel.AccessMethods](t, find(t, p, shipmodel.MsgTypeControl, "accessMethods"))
	if am.AccessMethods.Id == nil {
		t.Fatal("access methods without an id")
	}
	return *am.AccessMethods.Id
}

// announcement is an mDNS provider that keeps what it is told to announce.
type announcement struct {
	mu  sync.Mutex
	txt map[string][]string // by service type
}

var _ shipapi.MdnsProviderInterface = (*announcement)(nil)

func (a *announcement) Start(shipapi.PairingMode, bool, shipapi.MdnsResolveCB) bool { return true }
func (a *announcement) Shutdown()                                                   {}
func (a *announcement) UnannounceService(string) error                              { return nil }
func (a *announcement) AnnounceService(serviceType, _ string, _ int, txt []string) (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.txt == nil {
		a.txt = map[string][]string{}
	}
	a.txt[serviceType] = slices.Clone(txt)
	return "1", nil
}

// §4.1.1: the TXT record carries the mandatory keys in valid UTF-8 and
// within their limits.
//
// The DUT is the pinned ship-go mDNS manager with a stub provider, fed from
// the bridge service's own configuration; the service's manager is private.
// That the service hands its manager these arguments was read (eebus-go
// v0.8.0-sukramj.2: service/service.go:140-152), not run, and no PTR query
// is answered.
func TestATC_TC_SHIP_MDNS_001_TXTRecord(t *testing.T) {
	t.Parallel()
	b := startShipBridge(t, bridgeOpts{})
	cfg := b.svc.Configuration()
	m := mdns.NewMDNS(b.svc.SKI(), cfg.DeviceBrand(), cfg.DeviceModel(), string(cfg.DeviceType()), cfg.DeviceSerialNumber(),
		cfg.DeviceCategories(), cfg.Identifier(), cfg.MdnsServiceName(), cfg.Port(), cfg.Interfaces(),
		mdns.MdnsProviderSelectionTestSetup)
	var a announcement
	m.SetMdnsProvider(&a)
	if err := m.Start(shipapi.PairingModeListener, nil); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Shutdown)
	if err := m.AnnounceMdnsEntry(); err != nil {
		t.Fatal(err)
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	record := a.txt["_ship._tcp"]
	if len(record) == 0 {
		t.Fatalf("no TXT record for _ship._tcp, announced: %v", a.txt)
	}
	txt := map[string]string{}
	for _, entry := range record {
		k, v, ok := strings.Cut(entry, "=")
		if _, twice := txt[k]; !ok || twice || !utf8.ValidString(entry) {
			t.Errorf("entry %q: no '=', a repeated key or no valid UTF-8", entry)
		}
		txt[k] = v
	}
	if txt["txtvers"] != "1" {
		t.Errorf("txtvers = %q", txt["txtvers"])
	}
	if id := txt["id"]; id != b.shipID || id == "" || len(id) > 63 {
		t.Errorf("id = %q, want the SHIP id %q in at most 63 bytes", id, b.shipID)
	}
	if p := txt["path"]; !strings.Contains(p, "/") || len(p) > 32 {
		t.Errorf("path = %q", p)
	}
	if ski := txt["ski"]; ski != b.svc.SKI() || !regexp.MustCompile(`^[0-9a-fA-F]{40}$`).MatchString(ski) {
		t.Errorf("ski = %q, want %q in 40 hex digits", ski, b.svc.SKI())
	}
	if r := txt["register"]; r != "true" && r != "false" {
		t.Errorf("register = %q", r)
	}
	cats := strings.Split(txt["cat"], ",")
	for _, c := range cats {
		if _, err := strconv.ParseUint(c, 10, 32); err != nil {
			t.Errorf("cat = %q: %v", txt["cat"], err)
		}
	}
	if !slices.Contains(cats, fmt.Sprintf("%d", shipapi.DeviceCategoryTypeEnergyManagementSystem)) {
		t.Errorf("cat = %q lacks the energy management system", txt["cat"])
	}
	for _, k := range []string{"brand", "model", "type"} {
		if len(txt[k]) > 32 {
			t.Errorf("%s = %q is longer than 32 bytes", k, txt[k])
		}
	}
}

// §4.3.1: as server the DUT waits for the client's CMI, still after 7 s,
// answers it and goes on to the hello. DUT: the bridge service.
func TestATC_TC_SHIP_ROLE_001_Server(t *testing.T) {
	t.Parallel()
	_, p := dialBridge(t)
	stillOpen(t, p, p.Opened.Add(shipSettle))
	if f, ok := p.Next(0); ok {
		t.Fatalf("the server spoke first: %v", f)
	}
	p.Send(t, []byte{0, 0})
	expectCMI(t, p)
	expect(t, p, shipmodel.MsgTypeControl, "connectionHello")
}

// §4.3.2: as client the DUT sends its CMI first, waits for the server's,
// still after 7 s, and goes on to the hello.
// DUT: the pinned ship-go hub, not the bridge service.
func TestATC_TC_SHIP_ROLE_002_Client(t *testing.T) {
	t.Parallel()
	p := dialedByHub(t)
	expectCMI(t, p)
	stillOpen(t, p, time.Now().Add(shipSettle))
	if f, ok := p.Next(0); ok {
		t.Fatalf("the client went on without the server's CMI: %v", f)
	}
	p.Send(t, []byte{0, 0})
	expect(t, p, shipmodel.MsgTypeControl, "connectionHello")
}

// §4.3.3: the DUT is client towards instance B and server for instance A at
// the same time and sends a ready hello on both within 30 s.
// DUT: the pinned ship-go hub, not the bridge service.
func TestATC_TC_SHIP_ROLE_003_BothRoles(t *testing.T) {
	t.Parallel()
	idA, idB := eebustest.NewRawIdentity(t), eebustest.NewRawIdentity(t)
	srv := eebustest.ListenRaw(t, idB)
	dut := eebustest.NewShipPeer(t)
	dut.Trust(idA.SKI())
	dut.Dial(idB.SKI(), srv.Port())

	b := srv.Accept(t, shipWithin)
	a := eebustest.DialRaw(t, idA, dut.Port())
	a.Send(t, []byte{0, 0})
	expectCMI(t, b)
	b.Send(t, []byte{0, 0})
	expectCMI(t, a)
	for _, p := range []*eebustest.RawPeer{a, b} {
		if at := expectReady(t, p).At.Sub(p.Opened); at > 30*time.Second {
			t.Errorf("hello after %s", at)
		}
	}
	stillOpen(t, a, time.Now())
	stillOpen(t, b, time.Now())
}

// closedOrIgnored is the common part of §4.5.1 and §4.5.2: the DUT closes
// the connection, or it ignores the message and answers a later request.
func closedOrIgnored(t *testing.T, message []byte) {
	t.Helper()
	b, p := dialBridge(t)
	toDataExchange(t, p)
	sent := time.Now()
	p.Send(t, message)
	if at, closed := p.ClosedBy(sent.Add(3 * time.Second)); closed {
		t.Logf("closed after %s", at.Sub(sent).Round(time.Millisecond))
		return
	}
	if id := accessMethodsID(t, p); id != b.shipID {
		t.Errorf("access methods id = %q, want %q", id, b.shipID)
	}
	t.Log("ignored")
}

// §4.5.1: a data message without a value. DUT: the bridge service.
//
// Both outcomes pass, so no single line of the library turns this red: it
// takes the length check (ship-go: ws/websocket.go:268-270) and the answer to
// the request (ship/hs_access.go:122-127) together.
func TestATC_TC_SHIP_MSG_001_EmptyValue(t *testing.T) {
	t.Parallel()
	closedOrIgnored(t, []byte{2})
}

// §4.5.2: a message of the undefined type 0xFF. DUT: the bridge service.
func TestATC_TC_SHIP_MSG_002_UnknownType(t *testing.T) {
	t.Parallel()
	closedOrIgnored(t, []byte{0xff, 0})
}

// cmiTimeout is the common part of §4.6.3 and §4.6.4: without the peer's CMI
// the connection is open at 7 s and closed by the DUT at 32 s. Ours in
// addition: it is not closed before 10 s, the lower end of the timeout's
// range (SHIP 1.0.1 §13.4.3), counted from before the DUT's timer started.
func cmiTimeout(t *testing.T, p *eebustest.RawPeer, from time.Time) {
	t.Helper()
	stillOpen(t, p, from.Add(shipSettle))
	at, closed := p.ClosedBy(from.Add(32 * time.Second))
	if !closed {
		t.Fatal("still open 32 s after the start without a CMI message")
	}
	t.Logf("closed after %s", at.Sub(from).Round(time.Millisecond))
	if d := at.Sub(p.Began); d < 10*time.Second {
		t.Errorf("closed after %s, before the 10 s the timeout has at least", d)
	}
}

// §4.6.3: the server's CMI timeout. DUT: the bridge service.
func TestATC_TC_SHIP_CMI_003_ServerTimeout(t *testing.T) {
	t.Parallel()
	_, p := dialBridge(t)
	cmiTimeout(t, p, p.Opened)
}

// §4.6.4: the client's CMI timeout, on the first of the hub's dials.
// DUT: the pinned ship-go hub, not the bridge service.
func TestATC_TC_SHIP_CMI_004_ClientTimeout(t *testing.T) {
	t.Parallel()
	p := dialedByHub(t)
	expectCMI(t, p)
	cmiTimeout(t, p, time.Now())
}

// §4.7.3: the DUT's hello announces how long it waits; without an answer it
// sends an aborted hello with nothing else in it and closes. The test case
// looks at waiting + 2 s; the abort has to be there by then. The library
// closes 1 s after the abort (ship-go: ship/types.go:34), so the close gets
// 3 s more for a loaded host. DUT: the bridge service.
func TestATC_TC_SHIP_HELLO_003_WaitForReadyTimeout(t *testing.T) {
	t.Parallel()
	_, p := dialBridge(t)
	hello := toHello(t, p)
	w := decode[shipmodel.ConnectionHello](t, hello).ConnectionHello.Waiting
	if w == nil || *w < 58000 || *w > 240000 {
		t.Fatalf("hello %v, want waiting in 58000..240000", hello)
	}
	waiting := time.Duration(*w) * time.Millisecond //nolint:gosec // bounded above
	end := hello.At.Add(waiting + 2*time.Second)

	abort, ok := p.Next(time.Until(end))
	if !ok {
		t.Fatalf("no message within waiting + 2 s (%s)", waiting+2*time.Second)
	}
	var m map[string]map[string]any
	if err := abort.Decode(&m); err != nil {
		t.Fatalf("%v: %v", abort, err)
	}
	if want := (map[string]map[string]any{"connectionHello": {"phase": "aborted"}}); !reflect.DeepEqual(m, want) {
		t.Errorf("got %v, want an aborted hello with nothing else", abort)
	}
	if d := abort.At.Sub(p.Began); d < waiting {
		t.Errorf("aborted after %s, before the announced %s", d, waiting)
	}
	at, closed := p.ClosedBy(end.Add(3 * time.Second))
	if !closed {
		t.Fatal("not closed after the abort")
	}
	t.Logf("aborted %s and closed %s after the hello", abort.At.Sub(hello.At).Round(time.Millisecond), at.Sub(hello.At).Round(time.Millisecond))
}

// §4.8.1: the server answers announceMax with a select of JSON-UTF8 and a
// version not above the client's, and the returned select with its PIN
// state. DUT: the bridge service.
func TestATC_TC_SHIP_PROT_001_ServerSelects(t *testing.T) {
	t.Parallel()
	_, p := dialBridge(t)
	toHelloDone(t, p)
	p.SendControl(t, protocolHandshake(shipmodel.ProtocolHandshakeTypeTypeAnnounceMax))
	f := expect(t, p, shipmodel.MsgTypeControl, "messageProtocolHandshake")
	got := decode[shipmodel.MessageProtocolHandshake](t, f).MessageProtocolHandshake
	if got.HandshakeType != shipmodel.ProtocolHandshakeTypeTypeSelect ||
		!slices.Contains(got.Formats.Format, shipmodel.MessageProtocolFormatTypeUTF8) {
		t.Errorf("got %v, want a select of JSON-UTF8", f)
	}
	if v := got.Version; v.Major > 1 || v.Major == 1 && v.Minor > 0 {
		t.Errorf("selected version %+v is above the announced 1.0", v)
	}
	p.Send(t, f.Data)
	expect(t, p, shipmodel.MsgTypeControl, "connectionPinState")
}

// §4.8.2: the client announces JSON-UTF8 and its version, returns the
// server's select and sends its PIN state. The library builds the returned
// select itself (ship-go: ship/hs_prot.go:166-169), so it is compared by
// content, and only for a select of 1.0 and JSON-UTF8.
// DUT: the pinned ship-go hub, not the bridge service.
func TestATC_TC_SHIP_PROT_002_ClientAnnounces(t *testing.T) {
	t.Parallel()
	p := dialedByHub(t)
	expectCMI(t, p)
	p.Send(t, []byte{0, 0})
	expectReady(t, p)
	sendReady(t, p)
	f := expect(t, p, shipmodel.MsgTypeControl, "messageProtocolHandshake")
	if got, want := decode[shipmodel.MessageProtocolHandshake](t, f), protocolHandshake(shipmodel.ProtocolHandshakeTypeTypeAnnounceMax); !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want announceMax with 1.0 and JSON-UTF8", f)
	}
	sel := protocolHandshake(shipmodel.ProtocolHandshakeTypeTypeSelect)
	p.SendControl(t, sel)
	f = expect(t, p, shipmodel.MsgTypeControl, "messageProtocolHandshake")
	if got := decode[shipmodel.MessageProtocolHandshake](t, f); !reflect.DeepEqual(got, sel) {
		t.Errorf("got %v, want the select returned", f)
	}
	expect(t, p, shipmodel.MsgTypeControl, "connectionPinState")
}

// §4.9.1: the DUT has no PIN and enters the data exchange without one: it
// answers an access methods request. DUT: the bridge service.
func TestATC_TC_SHIP_PIN_001_None(t *testing.T) {
	t.Parallel()
	b, p := dialBridge(t)
	toHandshakeDone(t, p)
	sendPinNone(t, p)
	f := expect(t, p, shipmodel.MsgTypeControl, "connectionPinState")
	if got := decode[shipmodel.ConnectionPinState](t, f); got.ConnectionPinState.PinState != shipmodel.PinStateTypeNone {
		t.Errorf("got %v, want none", f)
	}
	if id := accessMethodsID(t, p); id != b.shipID {
		t.Errorf("access methods id = %q, want the SHIP id %q", id, b.shipID)
	}
}

// §4.10.1: with the trust removed the DUT announces the end of the
// connection, with a reason and a time, and closes it by then + 2 s without
// a confirmation. The trust is removed as the pairing page does.
// DUT: the bridge service.
func TestATC_TC_SHIP_TERM_001_TrustRemoved(t *testing.T) {
	t.Parallel()
	id := eebustest.NewRawIdentity(t)
	b := startShipBridge(t, bridgeOpts{})
	if err := b.trust.Add(id.SKI(), ""); err != nil {
		t.Fatal(err)
	}
	p := eebustest.DialRaw(t, id, b.port)
	toDataExchange(t, p)
	if err := b.trust.Remove(id.SKI(), ""); err != nil {
		t.Fatal(err)
	}
	f := find(t, p, shipmodel.MsgTypeEnd, "connectionClose")
	c := decode[shipmodel.ConnectionClose](t, f).ConnectionClose
	if c.Phase != shipmodel.ConnectionClosePhaseTypeAnnounce || c.Reason == nil || c.MaxTime == nil || *c.MaxTime == 0 {
		t.Fatalf("got %v, want an announce with a reason and a maxTime", f)
	}
	if r := *c.Reason; r != shipmodel.ConnectionCloseReasonTypeUnspecific && r != shipmodel.ConnectionCloseReasonTypeRemovedconnection {
		t.Errorf("reason %q is none SHIP names", r)
	}
	limit := time.Duration(*c.MaxTime)*time.Millisecond + 2*time.Second //nolint:gosec // milliseconds of a uint in the hundreds
	at, closed := p.ClosedBy(f.At.Add(limit))
	if !closed {
		t.Fatalf("not closed within maxTime + 2 s (%s)", limit)
	}
	t.Logf("%v, closed after %s", f, at.Sub(f.At).Round(time.Millisecond))
}

// spineMessage is the SPINE message of a data frame.
func spineMessage(t *testing.T, f eebustest.RawFrame) (raw []byte, header model.HeaderType, cmd []model.CmdType) {
	t.Helper()
	raw = decode[shipmodel.ShipData](t, f).Data.Payload
	var d model.Datagram
	if err := json.Unmarshal(raw, &d); err != nil {
		t.Fatalf("%v: %v", f, err)
	}
	return raw, d.Datagram.Header, d.Datagram.Payload.Cmd
}

// spineWriter keeps what a device writes.
type spineWriter struct {
	mu  sync.Mutex
	out [][]byte
}

func (w *spineWriter) WriteShipMessageWithPayload(b []byte) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.out = append(w.out, bytes.Clone(b))
}

// answerOf is what the fake box's SPINE device answers to read.
func answerOf(t *testing.T, ski string, read []byte) []byte {
	t.Helper()
	box := eebustest.New(t, eebustest.Options{NoHeartbeat: true})
	var w spineWriter
	r := box.Device().SetupRemoteDevice(ski, &w)
	t.Cleanup(func() { box.Device().RemoveRemoteDeviceConnection(ski) })
	r.HandleShipPayloadMessage(read)
	var answer []byte
	eventually(t, shipStep, "the box's answer", func() bool {
		w.mu.Lock()
		defer w.mu.Unlock()
		for _, b := range w.out {
			var d model.Datagram
			if json.Unmarshal(b, &d) == nil && d.Datagram.Header.CmdClassifier != nil && *d.Datagram.Header.CmdClassifier == model.CmdClassifierTypeReply {
				answer = b
			}
		}
		return answer != nil
	})
	return answer
}

// §4.11.4: while the DUT's detailed discovery read is unanswered it answers
// an access methods request, and it is still connected when the answer comes
// 8 s later. Ours in addition: it then goes on with its next SPINE message.
// The answer comes from the fake box's SPINE device. DUT: the bridge service.
func TestATC_TC_SHIP_AMDATA_003_DelayedDiscoveryReply(t *testing.T) {
	t.Parallel()
	b, p := dialBridge(t)
	before := toDataExchange(t, p)
	isRead := func(f eebustest.RawFrame) bool {
		if f.Type() != shipmodel.MsgTypeData {
			return false
		}
		_, h, cmd := spineMessage(t, f)
		return h.CmdClassifier != nil && *h.CmdClassifier == model.CmdClassifierTypeRead &&
			len(cmd) == 1 && cmd[0].NodeManagementDetailedDiscoveryData != nil
	}
	i := slices.IndexFunc(before, isRead)
	var read eebustest.RawFrame
	if i >= 0 {
		read = before[i]
	} else {
		var ok bool
		if read, ok = p.Find(10*time.Second, isRead); !ok {
			t.Fatal("no detailed discovery read within 10 s")
		}
	}
	raw, h, _ := spineMessage(t, read)
	if to := h.AddressDestination; to == nil || !slices.Equal(to.Entity, []model.AddressEntityType{0}) || to.Feature == nil || *to.Feature != 0 {
		t.Errorf("the read goes to %v, want entity 0, feature 0", to)
	}

	if id := accessMethodsID(t, p); id != b.shipID {
		t.Errorf("access methods id = %q, want %q", id, b.shipID)
	}
	stillOpen(t, p, time.Now().Add(8*time.Second))
	p.SendSpine(t, answerOf(t, b.svc.SKI(), raw))
	if _, ok := p.Find(shipStep, func(f eebustest.RawFrame) bool { return f.Type() == shipmodel.MsgTypeData }); !ok {
		t.Error("the DUT did not go on after the answer")
	}
	stillOpen(t, p, time.Now().Add(time.Second))
}
