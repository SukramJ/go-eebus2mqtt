// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package eebus_test

import (
	"encoding/json"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	shipapi "github.com/enbility/ship-go/api"
	"github.com/enbility/spine-go/model"

	"github.com/SukramJ/go-eebus2mqtt/internal/cs"
)

const (
	fnDiscovery    = "nodeManagementDetailedDiscoveryData"
	fnUseCases     = "nodeManagementUseCaseData"
	fnSubscription = "nodeManagementSubscriptionData"
	fnBinding      = "nodeManagementBindingData"
	fnSubscribe    = "nodeManagementSubscriptionRequestCall"
	fnUnsubscribe  = "nodeManagementSubscriptionDeleteCall"
	fnBind         = "nodeManagementBindingRequestCall"
	fnUnbind       = "nodeManagementBindingDeleteCall"

	// futureVersion is a minor version no peer has yet.
	futureVersion = "1.999.999"

	// answerWithin is the default time-out of the SPINE test specification
	// (V1.1.0, 2.4) plus its tolerance; silence is the same time-out as the
	// window in which nothing may come.
	answerWithin = 12 * time.Second
	silence      = 10 * time.Second

	rawDiagnosis = 10 // DeviceDiagnosis server of the raw peer
)

type obj = map[string]any

// datagram is one message of the bridge as it left the device.
type datagram struct {
	at      time.Time
	header  obj
	cmd     obj
	class   string
	counter uint64
	ref     uint64 // msgCounterReference; 0: none
}

func (d datagram) function() string {
	for k := range d.cmd {
		if k != "function" && k != "filter" {
			return k
		}
	}
	return ""
}

// errorNumber is the one of a result, -1 for every other message.
func (d datagram) errorNumber() int {
	if res, ok := d.cmd["resultData"].(obj); ok && d.class == "result" {
		if n, ok := res["errorNumber"].(float64); ok {
			return int(n)
		}
	}
	return -1
}

func (d datagram) String() string {
	return fmt.Sprintf("%s %s (error %d)", d.class, d.function(), d.errorNumber())
}

// rawPeer is an Energy Guard at datagram level: it records what the bridge
// sends and injects any JSON, also what the typed box can't send. It answers
// the bridge's own reads and calls. SHIP is not in the path.
type rawPeer struct {
	t      *testing.T
	ski    string
	dut    string
	in     shipapi.ShipConnectionDataReaderInterface
	start  time.Time
	jobs   chan datagram
	done   chan struct{}
	served sync.WaitGroup
	taken  func()        // closes known
	known  chan struct{} // the bridge has processed our answer to its discovery read

	counter atomic.Uint64

	mu          sync.Mutex
	got         []datagram
	diagnosisTo obj // client address of the bridge's subscription to our DeviceDiagnosis

	rawOptions
}

type rawOptions struct {
	entity  int    // address of the guard entity; 0: 1
	client  string // type of its client feature; "": Generic
	version string // of every header; "": 1.3.0
	peerSKI string // "": raw-peer
	address string // of the device; "": d:_i:RAW_1
	// discovery answers the bridge's discovery read; nil: the regular reply.
	discovery func(p *rawPeer, read datagram)
}

func newRawPeer(t *testing.T, r *rig, o rawOptions) *rawPeer {
	t.Helper()
	if o.entity == 0 {
		o.entity = 1
	}
	if o.client == "" {
		o.client = "Generic"
	}
	if o.version == "" {
		o.version = "1.3.0"
	}
	if o.peerSKI == "" {
		o.peerSKI = "raw-peer"
	}
	if o.address == "" {
		o.address = "d:_i:RAW_1"
	}
	p := &rawPeer{
		t: t, ski: o.peerSKI, dut: string(*r.svc.LocalDevice().Address()), rawOptions: o,
		jobs: make(chan datagram, 256), done: make(chan struct{}), start: time.Now(),
	}
	p.known = make(chan struct{})
	p.taken = sync.OnceFunc(func() { close(p.known) })
	p.counter.Store(1000)
	ready := make(chan struct{})
	p.served.Go(func() {
		<-ready
		for {
			select {
			case <-p.done:
				return
			case d := <-p.jobs:
				p.react(d)
			}
		}
	})
	p.in = r.svc.LocalDevice().SetupRemoteDevice(p.ski, p)
	close(ready)
	t.Cleanup(func() { p.disconnect(r) })
	return p
}

// disconnect ends the session; a second call does nothing.
func (p *rawPeer) disconnect(r *rig) {
	select {
	case <-p.done:
		return
	default:
	}
	close(p.done)
	p.served.Wait()
	r.svc.LocalDevice().RemoveRemoteDeviceConnection(p.ski)
}

// WriteShipMessageWithPayload takes a message of the bridge.
func (p *rawPeer) WriteShipMessageWithPayload(msg []byte) {
	var m struct {
		Datagram struct {
			Header  obj `json:"header"`
			Payload struct {
				Cmd []obj `json:"cmd"`
			} `json:"payload"`
		} `json:"datagram"`
	}
	if err := json.Unmarshal(msg, &m); err != nil || len(m.Datagram.Payload.Cmd) != 1 {
		p.t.Errorf("the bridge sent no datagram with one cmd (%v): %s", err, msg)
		return
	}
	d := datagram{at: time.Now(), header: m.Datagram.Header, cmd: m.Datagram.Payload.Cmd[0]}
	d.class, _ = d.header["cmdClassifier"].(string)
	if v, ok := d.header["msgCounter"].(float64); ok {
		d.counter = uint64(v)
	}
	if v, ok := d.header["msgCounterReference"].(float64); ok {
		d.ref = uint64(v)
	}
	p.mu.Lock()
	p.got = append(p.got, d)
	p.mu.Unlock()
	select {
	case p.jobs <- d:
	case <-p.done:
	}
}

func (p *rawPeer) react(d datagram) {
	ref := obj{"msgCounterReference": d.counter}
	switch fn := d.function(); {
	case d.class == "read" && fn == fnDiscovery:
		defer p.taken() // an injected message is processed before send returns
		if p.discovery != nil {
			p.discovery(p, d)
			return
		}
		p.send("reply", p.node(), p.dutNode(), ref, p.topology())
	case d.class == "read" && fn == fnUseCases:
		p.send("reply", p.node(), p.dutNode(), ref, p.useCases())
	case d.class == "call":
		if req, ok := d.cmd[fnSubscribe].(obj); ok {
			if sub, _ := req["subscriptionRequest"].(obj); sub["serverFeatureType"] == "DeviceDiagnosis" {
				p.mu.Lock()
				p.diagnosisTo, _ = sub["clientAddress"].(obj)
				p.mu.Unlock()
			}
		}
		p.send("result", p.node(), p.dutNode(), ref, obj{"resultData": obj{"errorNumber": 0}})
	}
}

func featureAddress(device string, entity, feature int) obj {
	return obj{"device": device, "entity": []int{entity}, "feature": feature}
}

func (p *rawPeer) device() string { return p.address }
func (p *rawPeer) node() obj      { return featureAddress(p.device(), 0, 0) }
func (p *rawPeer) dutNode() obj   { return featureAddress(p.dut, 0, 0) }
func (p *rawPeer) guard() obj     { return featureAddress(p.device(), p.entity, 1) }

func (p *rawPeer) topology() obj {
	entity := func(n int, typ string) obj {
		return obj{"description": obj{"entityAddress": obj{"device": p.device(), "entity": []int{n}}, "entityType": typ}}
	}
	read := obj{"read": obj{}}
	return obj{fnDiscovery: obj{
		"specificationVersionList": obj{"specificationVersion": []string{"1.3.0"}},
		"deviceInformation": obj{"description": obj{
			"deviceAddress": obj{"device": p.device()}, "deviceType": "ElectricitySupplySystem", "networkFeatureSet": "smart",
		}},
		"entityInformation": []obj{entity(0, "DeviceInformation"), entity(p.entity, "GridGuard")},
		"featureInformation": []obj{
			{"description": obj{
				"featureAddress": p.node(), "featureType": "NodeManagement", "role": "special",
				"supportedFunction": []obj{
					{"function": fnDiscovery, "possibleOperations": read},
					{"function": fnUseCases, "possibleOperations": read},
					{"function": fnSubscription, "possibleOperations": read},
					{"function": fnSubscribe, "possibleOperations": obj{}},
					{"function": fnUnsubscribe, "possibleOperations": obj{}},
					{"function": fnBinding, "possibleOperations": read},
					{"function": fnBind, "possibleOperations": obj{}},
					{"function": fnUnbind, "possibleOperations": obj{}},
				},
			}},
			{"description": obj{"featureAddress": p.guard(), "featureType": p.client, "role": "client"}},
			{"description": obj{
				"featureAddress": featureAddress(p.device(), p.entity, rawDiagnosis), "featureType": "DeviceDiagnosis", "role": "server",
				"supportedFunction": []obj{{"function": "deviceDiagnosisHeartbeatData", "possibleOperations": read}},
			}},
		},
	}}
}

func (p *rawPeer) useCases() obj {
	support := func(name string) obj {
		return obj{
			"useCaseName": name, "useCaseVersion": "1.0.0", "useCaseAvailable": true,
			"scenarioSupport": []int{1, 2, 3, 4}, "useCaseDocumentSubRevision": "release",
		}
	}
	return obj{fnUseCases: obj{"useCaseInformation": []obj{{
		"address":        obj{"device": p.device(), "entity": []int{p.entity}},
		"actor":          "EnergyGuard",
		"useCaseSupport": []obj{support("limitationOfPowerConsumption"), support("limitationOfPowerProduction")},
	}}}}
}

// send injects a message and returns its counter; fields of extra replace
// those of the header.
func (p *rawPeer) send(class string, from, to, extra, cmd obj) uint64 {
	p.t.Helper()
	header := obj{
		"specificationVersion": p.version, "addressSource": from, "addressDestination": to,
		"msgCounter": p.counter.Add(1), "cmdClassifier": class,
	}
	for k, v := range extra {
		header[k] = v
	}
	msg, err := json.Marshal(obj{"datagram": obj{"header": header, "payload": obj{"cmd": []obj{cmd}}}})
	if err != nil {
		p.t.Errorf("marshal: %v", err)
		return 0
	}
	func() {
		// over SHIP a panic closes the connection; here it would end the
		// test binary (ship-go: ws/websocket.go, the read pump)
		defer func() {
			if v := recover(); v != nil {
				p.t.Errorf("the bridge panicked on a %s: %v\n%s", class, v, msg)
			}
		}()
		p.in.HandleShipPayloadMessage(msg)
	}()
	counter, _ := header["msgCounter"].(uint64) // 0: the test left it out
	return counter
}

// read and call send to the bridge's NodeManagement.
func (p *rawPeer) read(fn string, extra obj) uint64 {
	p.t.Helper()
	return p.send("read", p.node(), p.dutNode(), extra, obj{fn: obj{}})
}

func (p *rawPeer) call(fn, element string, content obj) uint64 {
	p.t.Helper()
	return p.send("call", p.node(), p.dutNode(), obj{"ackRequest": true}, obj{fn: obj{element: content}})
}

func (p *rawPeer) all() []datagram {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]datagram(nil), p.got...)
}

// first waits for the first message cond holds for.
func (p *rawPeer) first(what string, within time.Duration, cond func(datagram) bool) datagram {
	p.t.Helper()
	deadline := time.Now().Add(within)
	for {
		for _, d := range p.all() {
			if cond(d) {
				return d
			}
		}
		if time.Now().After(deadline) {
			p.t.Fatalf("no %s within %s; the bridge sent %v", what, within, p.all())
		}
		time.Sleep(3 * time.Millisecond)
	}
}

func (p *rawPeer) answers(counter uint64) []datagram {
	var out []datagram
	for _, d := range p.all() {
		if d.ref == counter {
			out = append(out, d)
		}
	}
	return out
}

func (p *rawPeer) answer(counter uint64) datagram {
	p.t.Helper()
	return p.first(fmt.Sprintf("answer to message %d", counter), answerWithin, func(d datagram) bool { return d.ref == counter })
}

// reply waits for the answer and requires a reply with the function.
func (p *rawPeer) reply(counter uint64, fn string) datagram {
	p.t.Helper()
	d := p.answer(counter)
	if d.class != "reply" || d.function() != fn {
		p.t.Fatalf("answer = %v, want a reply with %s", d, fn)
	}
	return d
}

// result waits for the answer and requires a result with the error number.
func (p *rawPeer) result(what string, counter uint64, want int) {
	p.t.Helper()
	if d := p.answer(counter); d.errorNumber() != want {
		p.t.Fatalf("%s: answer = %v, want a result with error %d", what, d, want)
	}
}

// alive requires that the bridge still answers a read.
func (p *rawPeer) alive() {
	p.t.Helper()
	p.reply(p.read(fnDiscovery, nil), fnDiscovery)
}

// discovered waits until the bridge has taken the peer's discovery reply.
func (p *rawPeer) discovered(r *rig) {
	p.t.Helper()
	select {
	case <-p.known:
	case <-time.After(answerWithin):
		p.t.Fatal("the bridge did not read the peer's discovery")
	}
	if remote := r.svc.LocalDevice().RemoteDeviceForSki(p.ski); remote == nil || remote.Address() == nil {
		p.t.Fatal("the bridge does not know the peer's address")
	}
}

// entries are the lines of the subscription or binding data as
// "client → server".
func (p *rawPeer) entries(fn, element string) []string {
	p.t.Helper()
	data, _ := p.reply(p.read(fn, nil), fn).cmd[fn].(obj)
	list, _ := data[element].([]any)
	out := make([]string, 0, len(list))
	for _, e := range list {
		m, _ := e.(obj)
		out = append(out, link(m["clientAddress"], m["serverAddress"]))
	}
	return out
}

// link names a pair of feature addresses, device part included.
func link(client, server any) string {
	name := func(a any) string {
		m, _ := a.(obj)
		return fmt.Sprintf("%v:%v:%v", m["device"], m["entity"], m["feature"])
	}
	return name(client) + " → " + name(server)
}

// server is the address of the bridge's server feature of a type.
func (p *rawPeer) server(r *rig, typ model.FeatureTypeType) obj {
	p.t.Helper()
	f := r.svc.Entity().FeatureOfTypeAndRole(typ, model.RoleTypeServer)
	if f == nil {
		p.t.Fatalf("the bridge has no %s server", typ)
	}
	return featureAddress(p.dut, int(f.Address().Entity[0]), int(*f.Address().Feature))
}

func (p *rawPeer) heartbeat(extra obj) uint64 {
	p.t.Helper()
	p.mu.Lock()
	to := p.diagnosisTo
	p.mu.Unlock()
	header := obj{"ackRequest": true}
	for k, v := range extra {
		header[k] = v
	}
	return p.send("notify", featureAddress(p.device(), p.entity, rawDiagnosis), to, header, obj{"deviceDiagnosisHeartbeatData": obj{
		"timestamp": t0.Format("2006-01-02T15:04:05.0Z"), "heartbeatCounter": p.counter.Load(), "heartbeatTimeout": "PT1M",
	}})
}

const fnLimit = "loadControlLimitListData"

// partialFilter is the filter of a partial write; selector nil: none.
func partialFilter(selector obj) []obj {
	f := obj{"cmdControl": obj{"partial": obj{}}}
	if selector != nil {
		f["loadControlLimitListDataSelectors"] = selector
	}
	return []obj{f}
}

// writeEntries is a write of limit entries as they are; filter nil: the
// whole list.
func (p *rawPeer) writeEntries(r *rig, filter []obj, entries ...obj) uint64 {
	p.t.Helper()
	cmd := obj{fnLimit: obj{"loadControlLimitData": entries}}
	if filter != nil {
		cmd["function"], cmd["filter"] = fnLimit, filter
	}
	return p.send("write", p.guard(), p.server(r, model.FeatureTypeTypeLoadControl), obj{"ackRequest": true}, cmd)
}

// writeLimit is a partial write of one consumption limit entry; beside is
// put next to the entry list.
func (p *rawPeer) writeLimit(r *rig, extra, entry, beside obj) uint64 {
	p.t.Helper()
	header := obj{"ackRequest": true}
	for k, v := range extra {
		header[k] = v
	}
	data := obj{"loadControlLimitData": []obj{entry}}
	for k, v := range beside {
		data[k] = v
	}
	return p.send("write", p.guard(), p.server(r, model.FeatureTypeTypeLoadControl), header, obj{
		"function": fnLimit, "filter": partialFilter(nil), fnLimit: data,
	})
}

// writeDuration is a partial write of the failsafe duration minimum.
func (p *rawPeer) writeDuration(r *rig, d string) uint64 {
	p.t.Helper()
	server := p.server(r, model.FeatureTypeTypeDeviceConfiguration)
	const describe, fn = "deviceConfigurationKeyValueDescriptionListData", "deviceConfigurationKeyValueListData"
	data, _ := p.reply(p.send("read", p.guard(), server, nil, obj{describe: obj{}}), describe).cmd[describe].(obj)
	list, _ := data["deviceConfigurationKeyValueDescriptionData"].([]any)
	for _, e := range list {
		if m, _ := e.(obj); m["keyName"] == "failsafeDurationMinimum" {
			return p.send("write", p.guard(), server, obj{"ackRequest": true}, obj{
				"function": fn, "filter": []obj{{"cmdControl": obj{"partial": obj{}}}},
				fn: obj{"deviceConfigurationKeyValueData": []obj{{"keyId": m["keyId"], "value": obj{"duration": d}}}},
			})
		}
	}
	p.t.Fatalf("no failsafe duration minimum in %v", data)
	return 0
}

// connect sets the bindings and subscriptions up in both directions.
func (p *rawPeer) connect(r *rig) {
	p.t.Helper()
	p.discovered(r)
	p.bind(r, model.FeatureTypeTypeLoadControl, model.FeatureTypeTypeDeviceConfiguration)
	p.subscribe(r)
}

// bind requires the bindings to the bridge's server features, in this order.
func (p *rawPeer) bind(r *rig, types ...model.FeatureTypeType) {
	p.t.Helper()
	for _, typ := range types {
		p.result("binding to "+string(typ), p.call(fnBind, "bindingRequest", obj{
			"clientAddress": p.guard(), "serverAddress": p.server(r, typ), "serverFeatureType": string(typ),
		}), 0)
	}
}

// subscribe sets the subscriptions up in both directions.
func (p *rawPeer) subscribe(r *rig) {
	p.t.Helper()
	for _, typ := range []model.FeatureTypeType{
		model.FeatureTypeTypeLoadControl, model.FeatureTypeTypeDeviceConfiguration, model.FeatureTypeTypeDeviceDiagnosis,
	} {
		p.result("subscription to "+string(typ), p.call(fnSubscribe, "subscriptionRequest", obj{
			"clientAddress": p.guard(), "serverAddress": p.server(r, typ), "serverFeatureType": string(typ),
		}), 0)
	}
	eventually(p.t, 5*time.Second, "the bridge subscribes to the peer's DeviceDiagnosis", func() bool {
		p.mu.Lock()
		defer p.mu.Unlock()
		return p.diagnosisTo != nil
	})
}

// consumptionLimit reads the id of the consumption limit.
func (p *rawPeer) consumptionLimit(r *rig) int {
	p.t.Helper()
	const fn = "loadControlLimitDescriptionListData"
	d := p.reply(p.send("read", p.guard(), p.server(r, model.FeatureTypeTypeLoadControl), nil, obj{fn: obj{}}), fn)
	id := -1
	data, _ := d.cmd[fn].(obj)
	list, _ := data["loadControlLimitDescriptionData"].([]any)
	for _, e := range list {
		if m, _ := e.(obj); m["limitDirection"] == "consume" {
			if n, ok := m["limitId"].(float64); ok {
				id = int(n)
			}
		}
	}
	if id < 0 {
		p.t.Fatalf("no consumption limit in %v", d.cmd)
	}
	return id
}

// commission is the set-up the specification's scenario needs (V1.1.0, 2.2):
// bindings and subscriptions in both directions, a heartbeat and an active
// limit, all acknowledged. It returns the id of the consumption limit.
func (p *rawPeer) commission(r *rig, watts float64) int {
	p.t.Helper()
	p.connect(r)
	return p.control(r, watts)
}

// control is the part of commission after the set-up of the connection.
func (p *rawPeer) control(r *rig, watts float64) int {
	p.t.Helper()
	p.result("heartbeat", p.heartbeat(nil), 0)
	id := p.consumptionLimit(r)
	p.result("limit write", p.writeLimit(r, nil, obj{
		"limitId": id, "isLimitActive": true, "value": obj{"number": watts, "scale": 0},
	}, nil), 0)
	eventually(p.t, 3*time.Second, fmt.Sprintf("limit of %v W in force", watts), func() bool {
		st := r.ctl.Status(cs.LPC)
		return st.State == cs.Limited && st.Effective.Active && st.Effective.Value == watts
	})
	return id
}
