// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package eebus_test

import (
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/enbility/spine-go/model"

	"github.com/SukramJ/go-eebus2mqtt/internal/cs"
)

// The tests of this file follow the EEBus SPINE Test Specification V1.1.0
// (© EEBus Initiative e.V., not included here), in our own words. The device
// under test is the bridge's service with the pinned spine-go; the tool is a
// rawPeer below SHIP. What each one proves is mostly the library's work: the
// tests hold a library update to it.

func rawRig(t *testing.T, o rawOptions) (*rig, *rawPeer) {
	t.Helper()
	r := newRig(t, rigOptions{noLink: true})
	return r, newRawPeer(t, r, o)
}

func discoveredRig(t *testing.T) (*rig, *rawPeer) {
	t.Helper()
	r, p := rawRig(t, rawOptions{})
	p.discovered(r)
	return r, p
}

// §4.1.1: a read of a function nobody knows gets an error result. The number
// is the recommended one; the test case asks for any above 0.
func TestATC_TC_SPINE_COMP_001_UnknownFunction(t *testing.T) {
	t.Parallel()
	_, p := discoveredRig(t)
	p.result("read of an unknown function",
		p.read("abcdefghijKLMNOPQRST", obj{"specificationVersion": futureVersion}),
		int(model.ErrorNumberTypeCommandNotSupported))
}

// §4.1.2: a read with a higher version is answered.
func TestATC_TC_SPINE_COMP_002_HigherVersion(t *testing.T) {
	t.Parallel()
	_, p := discoveredRig(t)
	p.reply(p.read(fnDiscovery, obj{"specificationVersion": futureVersion}), fnDiscovery)
}

// §4.1.3: unknown types and elements in the discovery reply are ignored
// without a result, and the known content is used. The specification lists
// neither a role nor deviceInformation for the reply, so those shapes run too.
func TestATC_TC_SPINE_COMP_003_UnknownElementsInDiscovery(t *testing.T) {
	t.Parallel()
	entity := obj{"description": obj{"entityAddress": obj{"entity": []int{99}}, "entityType": "unsupportedEntityType"}}
	feature := func(role bool) obj {
		d := obj{
			"featureAddress": obj{"entity": []int{99}, "feature": 99}, "featureType": "unsupportedFeatureType",
			"QwErTyUiOpAsDfG": "testData",
		}
		if role {
			d["role"] = "client"
		}
		return obj{"description": d}
	}
	added := func(p *rawPeer, f obj) obj {
		cmd := p.topology()
		data := cmd[fnDiscovery].(obj)                                                //nolint:forcetypeassert // built by topology
		data["entityInformation"] = append(data["entityInformation"].([]obj), entity) //nolint:forcetypeassert // as above
		data["featureInformation"] = append(data["featureInformation"].([]obj), f)    //nolint:forcetypeassert // as above
		return cmd
	}
	for _, tc := range []struct {
		name  string
		reply func(p *rawPeer) obj
		known bool // the reply also carries the guard
	}{
		{"with role", func(p *rawPeer) obj { return added(p, feature(true)) }, true},
		{"without role", func(p *rawPeer) obj { return added(p, feature(false)) }, true},
		{"unknown content only", func(*rawPeer) obj {
			return obj{fnDiscovery: obj{"entityInformation": []obj{entity}, "featureInformation": []obj{feature(false)}}}
		}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			sent := make(chan uint64, 1)
			r, p := rawRig(t, rawOptions{discovery: func(p *rawPeer, read datagram) {
				select {
				case sent <- p.send("reply", p.node(), p.dutNode(), obj{"specificationVersion": futureVersion, "msgCounterReference": read.counter}, tc.reply(p)):
				default: // alive() reads nothing from us; a repeated read stays unanswered
				}
			}})
			counter := <-sent
			time.Sleep(silence)
			if got := p.answers(counter); len(got) != 0 {
				t.Errorf("the bridge answered the reply: %v", got)
			}
			p.alive()
			if tc.known {
				p.commission(r, 5000)
			}
		})
	}
}

// §4.1.4: a reply that can't be read gets no error, also when it asks for an
// acknowledgement. The second shape can be read and fails a check: beyond the
// test case, the same requirement.
func TestATC_TC_SPINE_COMP_004_InvalidReply(t *testing.T) {
	t.Parallel()
	for name, address := range map[string]any{
		"text in the address": []string{"InvalidStringValue"},
		"no device":           []int{1},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			sent := make(chan uint64, 1)
			_, p := rawRig(t, rawOptions{discovery: func(p *rawPeer, read datagram) {
				select {
				case sent <- p.send("reply", p.node(), p.dutNode(), obj{"ackRequest": true, "msgCounterReference": read.counter},
					obj{fnDiscovery: obj{"entityInformation": []obj{{"description": obj{"entityAddress": obj{"entity": address}}}}}}):
				default:
				}
			}})
			counter := <-sent
			time.Sleep(silence)
			for _, d := range p.answers(counter) {
				if d.errorNumber() != 0 {
					t.Errorf("the bridge answered the reply: %v", d)
				}
			}
			p.alive()
		})
	}
}

var threePartVersion = regexp.MustCompile(`^[1-9]\d*\.\d+\.\d+$`)

// §4.1.5: every version the bridge publishes has three parts, every use case
// a sub-revision. The use cases are the ones the service registers.
func TestATC_TC_SPINE_COMP_005_PublishedVersions(t *testing.T) {
	t.Parallel()
	base := []string{
		"ControllableSystem/limitationOfPowerConsumption", "ControllableSystem/limitationOfPowerProduction",
		"MonitoringAppliance/monitoringOfGridConnectionPoint", "MonitoringAppliance/monitoringOfPowerConsumption",
	}
	for _, tc := range []struct {
		name string
		opts rigOptions
		want []string
	}{
		{"without grid meter", rigOptions{noLink: true}, base},
		{
			"with grid meter",
			rigOptions{noLink: true, serve: serveOptions()},
			append(slices.Clone(base), "GridConnectionPoint/monitoringOfGridConnectionPoint"),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			r := newRig(t, tc.opts)
			p := newRawPeer(t, r, rawOptions{})
			p.discovered(r)
			check := func(what string, v any) {
				t.Helper()
				if s, _ := v.(string); !threePartVersion.MatchString(s) {
					t.Errorf("%s = %v, want three parts", what, v)
				}
			}
			d := p.reply(p.read(fnDiscovery, nil), fnDiscovery)
			check("header of the discovery reply", d.header["specificationVersion"])
			data, _ := d.cmd[fnDiscovery].(obj)
			versions, _ := data["specificationVersionList"].(obj)
			list, _ := versions["specificationVersion"].([]any)
			if len(list) == 0 {
				t.Error("no specificationVersionList")
			}
			for _, v := range list {
				check("specificationVersionList", v)
			}

			d = p.reply(p.read(fnUseCases, nil), fnUseCases)
			check("header of the use-case reply", d.header["specificationVersion"])
			data, _ = d.cmd[fnUseCases].(obj)
			infos, _ := data["useCaseInformation"].([]any)
			var got []string
			for _, i := range infos {
				info, _ := i.(obj)
				actor, _ := info["actor"].(string)
				support, _ := info["useCaseSupport"].([]any)
				for _, s := range support {
					uc, _ := s.(obj)
					name, _ := uc["useCaseName"].(string)
					got = append(got, actor+"/"+name)
					check(name, uc["useCaseVersion"])
					if sub, _ := uc["useCaseDocumentSubRevision"].(string); sub == "" {
						t.Errorf("%s has no sub-revision", name)
					}
				}
			}
			slices.Sort(got)
			want := slices.Sorted(slices.Values(tc.want))
			if !slices.Equal(got, want) {
				t.Errorf("use cases = %v, want %v", got, want)
			}
		})
	}
}

// §4.1.6: a malformed version is best rejected; a reply is tolerated with a
// warning. The library compares no version, so the bridge replies: this pins
// the tolerated outcome.
func TestATC_TC_SPINE_COMP_006_MalformedVersions(t *testing.T) {
	t.Parallel()
	_, p := discoveredRig(t)
	for _, v := range []string{"TS1.3.0", "V0.3.0", "v0.3.0", "0.3.0", "2.0.0", "V1.3.0", "v1.3.0"} {
		p.reply(p.read(fnDiscovery, obj{"specificationVersion": v}), fnDiscovery)
	}
}

// §4.2.2: a gap in the peer's counters is accepted.
func TestATC_TC_SPINE_DATA_002_CounterGap(t *testing.T) {
	t.Parallel()
	_, p := discoveredRig(t)
	for _, n := range []uint64{21012, 123321} {
		p.reply(p.read(fnDiscovery, obj{"msgCounter": n}), fnDiscovery)
	}
}

// §4.2.4: each of 20 replies refers to its own read.
func TestATC_TC_SPINE_DATA_004_ReplyReference(t *testing.T) {
	t.Parallel()
	_, p := discoveredRig(t)
	for i := range uint64(20) {
		p.reply(p.read(fnDiscovery, obj{"msgCounter": 88777 + 200*i}), fnDiscovery)
	}
	for i := range uint64(20) {
		if got := p.answers(88777 + 200*i); len(got) != 1 {
			t.Errorf("read %d has %d answers: %v", i, len(got), got)
		}
	}
}

// §4.2.5: a notify that asks for it is acknowledged; the test case's notify
// is a partial discovery notify for entity 0.
func TestATC_TC_SPINE_DATA_005_NotifyAcknowledged(t *testing.T) {
	t.Parallel()
	_, p := discoveredRig(t)
	p.first("subscription of the bridge to the peer's NodeManagement", answerWithin,
		func(d datagram) bool { return d.function() == fnSubscribe })
	p.result("notify", p.send("notify", p.node(), p.dutNode(), obj{"ackRequest": true}, obj{
		"function": fnDiscovery,
		"filter":   []obj{{"cmdControl": obj{"partial": obj{}}}},
		fnDiscovery: obj{"entityInformation": []obj{{"description": obj{
			"entityAddress": obj{"entity": []int{0}}, "lastStateChange": "modified",
		}}}},
	}), 0)
}

// §4.2.6: a result is not answered, whatever it asks for.
func TestATC_TC_SPINE_DATA_006_ResultNotAnswered(t *testing.T) {
	t.Parallel()
	_, p := discoveredRig(t)
	d := p.reply(p.read(fnDiscovery, nil), fnDiscovery)
	counter := p.send("result", p.node(), p.dutNode(), obj{"ackRequest": true, "msgCounterReference": d.counter},
		obj{"resultData": obj{"errorNumber": 0}})
	time.Sleep(silence)
	if got := p.answers(counter); len(got) != 0 {
		t.Errorf("the bridge answered the result: %v", got)
	}
	p.alive()
}

// §4.2.7: a read gets its reply and nothing else, with ackRequest or without.
func TestATC_TC_SPINE_DATA_007_ReadNotAcknowledged(t *testing.T) {
	t.Parallel()
	_, p := discoveredRig(t)
	counters := []uint64{p.read(fnDiscovery, obj{"ackRequest": false}), p.read(fnDiscovery, obj{"ackRequest": true})}
	time.Sleep(silence)
	for i, c := range counters {
		if got := p.answers(c); len(got) != 1 || got[0].class != "reply" {
			t.Errorf("read %d: answers = %v, want one reply", i, got)
		}
	}
}

// §4.2.8: a result in answer to the bridge's own read is not answered. The
// connection is kept; the test case would also accept its end.
func TestATC_TC_SPINE_DATA_008_ResultForRead(t *testing.T) {
	t.Parallel()
	sent := make(chan uint64, 1)
	_, p := rawRig(t, rawOptions{discovery: func(p *rawPeer, read datagram) {
		select {
		case sent <- p.send("result", p.node(), p.dutNode(), obj{"ackRequest": true, "msgCounterReference": read.counter},
			obj{"resultData": obj{"errorNumber": 0}}):
		default:
		}
	}})
	counter := <-sent
	time.Sleep(silence)
	if got := p.answers(counter); len(got) != 0 {
		t.Errorf("the bridge answered the result: %v", got)
	}
	p.alive()
}

// §4.3.1: a call to a feature that does not exist gets an error result.
func TestATC_TC_SPINE_FC_001_UnknownDestination(t *testing.T) {
	t.Parallel()
	_, p := discoveredRig(t)
	data, _ := p.reply(p.read(fnDiscovery, nil), fnDiscovery).cmd[fnDiscovery].(obj)
	features, _ := data["featureInformation"].([]any)
	entity1 := 0
	for _, f := range features {
		m, _ := f.(obj)
		desc, _ := m["description"].(obj)
		a, _ := desc["featureAddress"].(obj)
		if e, _ := a["entity"].([]any); len(e) == 1 && e[0] == 1.0 {
			entity1++
			if a["feature"] == 0.0 {
				t.Fatal("the bridge has a feature 0 at entity 1: the test needs another address")
			}
		}
	}
	if entity1 == 0 {
		t.Fatal("the bridge has no features at entity 1")
	}
	p.result("call to entity 1, feature 0", p.send("call", p.node(), featureAddress(p.dut, 1, 0), nil,
		obj{fnSubscribe: obj{"subscriptionRequest": obj{"clientAddress": p.node(), "serverAddress": p.dutNode()}}}),
		int(model.ErrorNumberTypeDestinationUnknown))
}

// §4.4.1: the bridge reads the detailed discovery of a new peer within 30 s,
// counted here from the set-up of the remote device, not from SHIP.
func TestATC_TC_SPINE_DDISC_001_BridgeReadsDiscovery(t *testing.T) {
	t.Parallel()
	_, p := rawRig(t, rawOptions{discovery: func(*rawPeer, datagram) {}})
	d := p.first("discovery read", 30*time.Second, func(d datagram) bool { return d.class == "read" && d.function() == fnDiscovery })
	if after := d.at.Sub(p.start); after > 30*time.Second {
		t.Errorf("read after %s", after)
	}
}

// §4.5.2: without its binding the guard can't write a limit any more, and the
// §14a state stays as it was.
func TestATC_TC_SPINE_BIND_002_WriteAfterUnbind(t *testing.T) {
	t.Parallel()
	r, p := rawRig(t, rawOptions{})
	id := p.commission(r, 5000)
	loadControl := p.server(r, model.FeatureTypeTypeLoadControl)
	before := r.verdictAfter(0)
	count := r.verdictCount()

	p.result("binding delete", p.call(fnUnbind, "bindingDelete", obj{"clientAddress": p.guard(), "serverAddress": loadControl}), 0)
	p.result("heartbeat", p.heartbeat(nil), 0)
	p.result("write without binding",
		p.writeLimit(r, nil, obj{"limitId": id, "isLimitActive": true, "value": obj{"number": 4321, "scale": 0}}, nil),
		int(model.ErrorNumberTypeBindingIsNecessaryForThisCommand))

	got := p.entries(fnBinding, "bindingEntry")
	if want := []string{link(p.guard(), p.server(r, model.FeatureTypeTypeDeviceConfiguration))}; !slices.Equal(got, want) {
		t.Errorf("bindings = %v, want %v", got, want)
	}
	if st := r.ctl.Status(cs.LPC); st.State != cs.Limited || !st.Effective.Active || st.Effective.Value != 5000 {
		t.Errorf("state = %s, effective %+v; want the limit of 5000 W unchanged", st.State, st.Effective)
	}
	time.Sleep(200 * time.Millisecond) // verdicts are delivered on their own goroutine
	if n := r.verdictCount(); n != count {
		t.Errorf("%d verdicts after %v, want none", n-count, before)
	}
}

// §4.6.1: a subscription to NodeManagement is accepted and listed. The bridge
// holds one of its own between the same features in the other direction, so
// the entries are compared with their devices.
func TestATC_TC_SPINE_SUBS_001_NodeManagement(t *testing.T) {
	t.Parallel()
	_, p := discoveredRig(t)
	ours := link(p.node(), p.dutNode())
	if got := p.entries(fnSubscription, "subscriptionEntry"); slices.Contains(got, ours) {
		t.Fatalf("subscriptions before the call = %v", got)
	}
	p.result("subscription", p.call(fnSubscribe, "subscriptionRequest", obj{"clientAddress": p.node(), "serverAddress": p.dutNode()}), 0)
	if got := p.entries(fnSubscription, "subscriptionEntry"); !slices.Contains(got, ours) {
		t.Errorf("subscriptions = %v, want %s among them", got, ours)
	}
}

// §4.6.2, in part: both deletes are answered and the peer's entry is gone.
// The test case wants no entry between the two NodeManagement features at
// all, whatever the device; the bridge's own subscription to the peer stays
// listed, so the id is open.
func TestATC_TC_SPINE_SUBS_002_DeletedTwice(t *testing.T) {
	t.Parallel()
	_, p := discoveredRig(t)
	ours := link(p.node(), p.dutNode())
	pair := obj{"clientAddress": p.node(), "serverAddress": p.dutNode()}
	p.result("subscription", p.call(fnSubscribe, "subscriptionRequest", pair), 0)
	if got := p.entries(fnSubscription, "subscriptionEntry"); !slices.Contains(got, ours) {
		t.Fatalf("subscriptions = %v, want %s among them", got, ours)
	}
	p.result("first delete", p.call(fnUnsubscribe, "subscriptionDelete", pair), 0)
	if d := p.answer(p.call(fnUnsubscribe, "subscriptionDelete", pair)); d.class != "result" {
		t.Errorf("second delete: %v, want a result", d)
	}
	if got := p.entries(fnSubscription, "subscriptionEntry"); slices.Contains(got, ours) {
		t.Errorf("subscriptions after the deletes = %v", got)
	}
}

// scenarioWithin is the time the specification gives the scenario.
const scenarioWithin = 120 * time.Second

// §4.7.2: the guard comes back with its entity at another address; the bridge
// subscribes to the heartbeat there and takes a limit. The reconnect itself,
// 300 s in the test case, is SHIP's and not in this test.
func TestATC_TC_SPINE_ENTITY_002_ShiftedGuard(t *testing.T) {
	t.Parallel()
	r, p := rawRig(t, rawOptions{})
	p.commission(r, 5000)
	p.disconnect(r)

	p = newRawPeer(t, r, rawOptions{entity: 1 + 37})
	p.commission(r, 4500)
	if took := time.Since(p.start); took > scenarioWithin {
		t.Errorf("the scenario took %s", took)
	}
	var servers []string
	for _, d := range p.all() {
		call, _ := d.cmd[fnSubscribe].(obj)
		sub, _ := call["subscriptionRequest"].(obj)
		if sub["serverFeatureType"] == "DeviceDiagnosis" {
			servers = append(servers, link(nil, sub["serverAddress"]))
		}
	}
	want := link(nil, featureAddress(p.device(), 38, rawDiagnosis))
	if len(servers) == 0 || slices.ContainsFunc(servers, func(s string) bool { return s != want }) {
		t.Errorf("heartbeat subscriptions = %s, want only %s", strings.Join(servers, ", "), want)
	}
}

// §4.8.1: a client feature of a known but unexpected type.
func TestATC_TC_SPINE_RTS_001_KnownClientType(t *testing.T) {
	t.Parallel()
	testClientType(t, rawOptions{client: "DeviceClassification"})
}

// §4.8.2: a client feature of a type of the future.
func TestATC_TC_SPINE_RTS_002_UnknownClientType(t *testing.T) {
	t.Parallel()
	testClientType(t, rawOptions{client: "CompletelyUnknownFeatureType", version: futureVersion})
}

func testClientType(t *testing.T, o rawOptions) {
	t.Helper()
	r, p := rawRig(t, o)
	p.commission(r, 5000)
	if took := time.Since(p.start); took > scenarioWithin {
		t.Errorf("the scenario took %s", took)
	}
}

// §4.8.4: an unknown element in a limit write is ignored, the rest applied.
// Where the tool puts it is not said, so both places run.
func TestATC_TC_SPINE_RTS_004_UnknownElementInWrite(t *testing.T) {
	t.Parallel()
	for _, inside := range []bool{true, false} {
		name := map[bool]string{true: "in the entry", false: "beside the entries"}[inside]
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r, p := rawRig(t, rawOptions{})
			id := p.commission(r, 5000)
			future := obj{"specificationVersion": futureVersion}
			p.result("heartbeat", p.heartbeat(future), 0)
			entry, beside := obj{"limitId": id, "isLimitActive": false}, obj{}
			if inside {
				entry["AbCdEfGhIjKlMnO"] = "testData"
			} else {
				beside["AbCdEfGhIjKlMnO"] = "testData"
			}
			p.result("write", p.writeLimit(r, future, entry, beside), 0)
			if st := r.waitState(cs.LPC, cs.UnlimitedControlled); st.Effective.Active {
				t.Errorf("effective limit = %+v, want none", st.Effective)
			}
		})
	}
}
