// SPDX-License-Identifier: MIT
// Copyright (C) 2026 SukramJ

package coordinator

import (
	"context"
	"log/slog"
	"maps"
	"math"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	mamgcp "github.com/enbility/eebus-go/usecases/ma/mgcp"
	"github.com/enbility/ship-go/mdns"
	spineapi "github.com/enbility/spine-go/api"
	"github.com/enbility/spine-go/model"

	"sukramj.dev/go-hamqtt/publisher"
	hagomqtt "sukramj.dev/go-hamqtt/publisher/gomqtt"

	"github.com/SukramJ/go-eebus2mqtt/internal/eebus"
	"github.com/SukramJ/go-eebus2mqtt/internal/eebus/eebustest"
	"github.com/SukramJ/go-eebus2mqtt/internal/failsafe"
)

// The grid meter input of notes/s9b-guard-spec.md §4 on a fake Source: the
// topics that are subscribed, what a payload becomes and which messages
// count as live. The values are ours.

// gridYAML configures every grid meter topic; the sources publish below
// "meter/", outside the bridge's own topic root.
const gridYAML = `
GRID_POWER_TOPIC: meter/power
GRID_ENERGY_TOPIC: meter/energy
GRID_RETURN_ENERGY_TOPIC: meter/returnenergy
GRID_CURRENT_L1_TOPIC: meter/current/1
GRID_CURRENT_L2_TOPIC: meter/current/2
GRID_CURRENT_L3_TOPIC: meter/current/3
GRID_VOLTAGE_L1_TOPIC: meter/voltage/1
GRID_VOLTAGE_L2_TOPIC: meter/voltage/2
GRID_VOLTAGE_L3_TOPIC: meter/voltage/3
`

// gridTopics are the nine topics of gridYAML by wire key.
var gridTopics = map[string]string{
	eebus.MeterPower:          "meter/power",
	eebus.MeterEnergyConsumed: "meter/energy",
	eebus.MeterEnergyFeedIn:   "meter/returnenergy",
	eebus.MeterCurrentL1:      "meter/current/1",
	eebus.MeterCurrentL2:      "meter/current/2",
	eebus.MeterCurrentL3:      "meter/current/3",
	eebus.MeterVoltageL1:      "meter/voltage/1",
	eebus.MeterVoltageL2:      "meter/voltage/2",
	eebus.MeterVoltageL3:      "meter/voltage/3",
}

// logSink collects what the coordinator logs.
type logSink struct {
	mu   sync.Mutex
	recs []slog.Record
}

func (l *logSink) Enabled(context.Context, slog.Level) bool { return true }
func (l *logSink) Handle(_ context.Context, rec slog.Record) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.recs = append(l.recs, rec.Clone())
	return nil
}
func (l *logSink) WithAttrs([]slog.Attr) slog.Handler { return l }
func (l *logSink) WithGroup(string) slog.Handler      { return l }

// count is the number of records of message msg.
func (l *logSink) count(msg string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	n := 0
	for i := range l.recs {
		if l.recs[i].Message == msg {
			n++
		}
	}
	return n
}

// gridFixture is a fixture with the grid meter configured, running, and its
// log collected.
func gridFixture(t *testing.T, extra string) (*fixture, *logSink) {
	t.Helper()
	sink := &logSink{}
	f := newFixtureLogged(t, gridYAML+extra, slog.New(sink))
	f.run(t)
	eventually(t, "grid meter subscribed", func() bool {
		return len(f.broker.subscriptions()) >= len(gridTopics)
	})
	return f, sink
}

func TestGridInput_Subscribes(t *testing.T) {
	t.Parallel()
	t.Run("every configured topic once", func(t *testing.T) {
		t.Parallel()
		f, _ := gridFixture(t, "")
		subs := f.broker.subscriptions()
		for key, topic := range gridTopics {
			if n := strings.Count(strings.Join(subs, "\n")+"\n", topic+"\n"); n != 1 {
				t.Errorf("%s (%s) subscribed %d times, want once; subscriptions %v", key, topic, n, subs)
			}
			// no wildcard filter reaches the topic: not the command router's
			var hit []string
			for _, filter := range subs {
				if publisher.MatchFilter(filter, topic) {
					hit = append(hit, filter)
				}
			}
			if !slices.Equal(hit, []string{topic}) {
				t.Errorf("%s: filters that match %s = %v, want only its own", key, topic, hit)
			}
		}
	})
	t.Run("none without configuration", func(t *testing.T) {
		t.Parallel()
		f := newFixture(t, "")
		f.run(t)
		eventually(t, "command routing installed", func() bool { return len(f.broker.subscriptions()) > 0 })
		for _, filter := range f.broker.subscriptions() {
			if strings.HasPrefix(filter, "meter/") {
				t.Errorf("subscribed %s without GRID_POWER_TOPIC", filter)
			}
		}
	})
}

func TestGridInput_Payloads(t *testing.T) {
	t.Parallel()
	accepted := []struct{ name, payload, fed string }{
		{"plain number", "1234.5", "power 1234.5 live=true"},
		{"negative number", "-80", "power -80 live=true"},
		{"object with val", `{"val": 1234.5, "ts": 1766311200, "lc": 1766311200}`, "power 1234.5 live=true"},
	}
	for _, tc := range accepted {
		t.Run("accepts "+tc.name, func(t *testing.T) {
			t.Parallel()
			f, sink := gridFixture(t, "")
			f.broker.deliver("meter/power", tc.payload)
			if got := f.src.takeFed(); !slices.Equal(got, []string{tc.fed}) {
				t.Errorf("fed %v, want [%s]", got, tc.fed)
			}
			if n := sink.count("coordinator.grid_meter_payload"); n != 0 {
				t.Errorf("%d refusals logged for an accepted payload", n)
			}
		})
	}
	rejected := []struct{ name, payload string }{
		{"empty", ""},
		{"null", `{"val": null}`},
		{"text", "unavailable"},
		{"not available", "ErrNotAvailable"},
		{"boolean", "true"},
		{"NaN", "NaN"},
		{"Inf", "Inf"},
		{"object without val", `{"value": 12}`},
	}
	for _, tc := range rejected {
		t.Run("rejects "+tc.name, func(t *testing.T) {
			t.Parallel()
			f, sink := gridFixture(t, "")
			f.broker.deliver("meter/power", "100") // a value to keep
			f.src.takeFed()
			f.broker.deliver("meter/power", tc.payload)
			f.broker.deliver("meter/power", tc.payload)
			if got := f.src.takeFed(); len(got) != 0 {
				t.Errorf("fed %v for the rejected payload %q, want nothing", got, tc.payload)
			}
			if n := sink.count("coordinator.grid_meter_payload"); n != 1 {
				t.Errorf("%d refusals logged for two messages, want once", n)
			}
		})
	}
	t.Run("logged again after a good one", func(t *testing.T) {
		t.Parallel()
		f, sink := gridFixture(t, "")
		f.broker.deliver("meter/power", "x")
		f.broker.deliver("meter/power", "100")
		f.broker.deliver("meter/power", "y")
		if n := sink.count("coordinator.grid_meter_payload"); n != 2 {
			t.Errorf("%d refusals logged, want 2", n)
		}
		if got := f.src.takeFed(); !slices.Equal(got, []string{"power 100 live=true"}) {
			t.Errorf("fed %v, want only the good one", got)
		}
	})
}

func TestGridInput_Units(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		extra string
		topic string
		in    string
		want  string
	}{
		{"consumed kWh", "", "meter/energy", "12.5", "energy_consumed 12500 live=true"},
		{"consumed Wh", "GRID_ENERGY_UNIT: Wh\n", "meter/energy", "12500", "energy_consumed 12500 live=true"},
		{"return kWh is negative", "", "meter/returnenergy", "3.25", "energy_feed_in -3250 live=true"},
		{"return Wh is negative", "GRID_ENERGY_UNIT: Wh\n", "meter/returnenergy", "3250", "energy_feed_in -3250 live=true"},
		{"return negative by magnitude", "", "meter/returnenergy", "-3.25", "energy_feed_in -3250 live=true"},
		{"power as is", "", "meter/power", "4200", "power 4200 live=true"},
		{"power inverted", "GRID_POWER_INVERT: true\n", "meter/power", "4200", "power -4200 live=true"},
		{"power inverted, export", "GRID_POWER_INVERT: true\n", "meter/power", "-3100", "power 3100 live=true"},
		{"current as is", "", "meter/current/2", "-6.2", "current_l2 -6.2 live=true"},
		{"voltage as is", "", "meter/voltage/3", "233", "voltage_l3 233 live=true"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f, sink := gridFixture(t, tc.extra)
			f.broker.deliver(tc.topic, tc.in)
			if got := f.src.takeFed(); !slices.Equal(got, []string{tc.want}) {
				t.Errorf("fed %v, want [%s]", got, tc.want)
			}
			wantWarn := 0
			if tc.name == "return negative by magnitude" {
				wantWarn = 1
			}
			if n := sink.count("coordinator.grid_meter_sign"); n != wantWarn {
				t.Errorf("%d sign warnings, want %d", n, wantWarn)
			}
		})
	}
	t.Run("the sign warning is given once", func(t *testing.T) {
		t.Parallel()
		f, sink := gridFixture(t, "")
		f.broker.deliver("meter/returnenergy", "-3.25")
		f.broker.deliver("meter/returnenergy", "-3.5")
		if n := sink.count("coordinator.grid_meter_sign"); n != 1 {
			t.Errorf("%d sign warnings for two negative counters, want 1", n)
		}
	})
}

func TestGridInput_Retained(t *testing.T) {
	t.Parallel()
	f, _ := gridFixture(t, "")
	f.broker.deliverRetained("meter/power", "4200")
	if got := f.src.takeFed(); !slices.Equal(got, []string{"power 4200 live=false"}) {
		t.Errorf("a retained message fed %v, want the value without liveness", got)
	}
	f.broker.deliver("meter/power", "4300")
	if got := f.src.takeFed(); !slices.Equal(got, []string{"power 4300 live=true"}) {
		t.Errorf("a live message fed %v, want the value with liveness", got)
	}
}

func TestGridInput_RejectedIsNotLive(t *testing.T) {
	t.Parallel()
	f, _ := gridFixture(t, "")
	for _, topic := range gridTopics {
		f.broker.deliver(topic, "")
		f.broker.deliver(topic, "ErrNotAvailable")
		f.broker.deliver(topic, `{"val": null}`)
	}
	if got := f.src.takeFed(); len(got) != 0 {
		t.Errorf("rejected payloads fed %v, want nothing: they must not renew the liveness", got)
	}
}

// --- the catalog: the grid connection point as device under test -----------------

// skipLibraryRace skips a test under the race detector where the fake box
// is a Monitoring Appliance: the eebus libraries race on the box's notify
// path (see internal/eebus/rig_test.go skipLibraryRace; reported, not fixed).
// EEBUS_TEST_FINDINGS=1 runs it anyway.
func skipLibraryRace(t *testing.T) {
	t.Helper()
	if raceDetector && os.Getenv("EEBUS_TEST_FINDINGS") != "1" {
		t.Skip("FINDING (reported): library data race on the box's notify path, see internal/eebus/rig_test.go skipLibraryRace")
	}
}

// gcpRig is the whole path of the grid meter: MQTT message → coordinator →
// real Controller serving → pipe link → the fake box as Monitoring
// Appliance.
type gcpRig struct {
	t      *testing.T
	f      *fixture
	ctrl   *eebus.Controller
	svc    *eebus.Service
	box    *eebustest.Box
	topics map[string]string
}

// newGCPRig composes as cmd/eebus2mqtt/source.go does (the mapping of the
// configuration onto the serving options is tested there) and starts the
// coordinator, which runs the controller.
func newGCPRig(t *testing.T, extra string) *gcpRig {
	t.Helper()
	skipLibraryRace(t)
	cfg := loadConfig(t, gridYAML+"GRID_UPDATE_INTERVAL: 50ms\nGRID_TIMEOUT: 30s\n"+extra)
	cert, err := eebus.NewCertificate("go-eebus2mqtt", "EEBUS2MQTT_TEST")
	if err != nil {
		t.Fatal(err)
	}
	svc, err := eebus.New(eebus.Options{
		Identity:            eebus.Identity{Vendor: "SukramJ", Brand: "go-eebus2mqtt", Model: "Bridge", Serial: "0001"},
		Certificate:         cert,
		Mdns:                mdns.MdnsProviderSelectionTestSetup,
		GridConnectionPoint: cfg.GridServing(),
	}, eebustest.NopReader{})
	if err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.DiscardHandler)
	ctrl, err := eebus.NewController(eebus.ControllerOptions{
		Service: svc,
		Store:   failsafe.NewStore(t.TempDir()),
		Preset: failsafe.Values{
			ConsumptionLimit: cfg.FailsafeConsumptionActivePowerLimit,
			ProductionLimit:  cfg.FailsafeProductionActivePowerLimit,
			DurationMinimum:  cfg.FailsafeDurationMinimum,
		},
		ConsumptionNominalMax: cfg.ContractualConsumptionNominalMax,
		ProductionNominalMax:  cfg.ProductionNominalMax,
		StateInterval:         cfg.StateInterval,
		GridServe: &eebus.GridServeOptions{
			Currents:       [3]bool{cfg.GridCurrentL1Topic != "", cfg.GridCurrentL2Topic != "", cfg.GridCurrentL3Topic != ""},
			Voltages:       [3]bool{cfg.GridVoltageL1Topic != "", cfg.GridVoltageL2Topic != "", cfg.GridVoltageL3Topic != ""},
			Timeout:        cfg.GridTimeout,
			UpdateInterval: cfg.GridUpdateInterval,
		},
		Log: log,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(ctrl.Close)

	broker := newStubMQTT()
	haCfg := HARuntimeConfig(cfg, log)
	newRT := func() *publisher.Runtime { return publisher.New(hagomqtt.Split(broker, broker), haCfg) }
	rt := newRT()
	f := &fixture{
		c: New(Deps{
			Cfg: cfg, Source: ctrl, MQTT: broker, Logger: log,
			NewHARuntime: newRT, StatePlane: publisher.StateFor(rt, StateConfig(cfg, log)),
		}),
		broker: broker, cfg: cfg,
	}
	f.run(t)
	eventually(t, "grid meter subscribed", func() bool { return len(broker.subscriptions()) >= len(gridTopics) })

	box := eebustest.New(t, eebustest.Options{Reader: true})
	link := eebustest.LinkPipe(svc.LocalDevice(), svc.SKI(), box.Device(), box.SKI())
	t.Cleanup(link.Unlink)
	eventually(t, "box ready and bound", func() bool {
		remote := svc.LocalDevice().RemoteDeviceForSki(box.SKI())
		return box.Ready() && remote != nil &&
			len(svc.LocalDevice().BindingManager().BindingsForRemoteDevice(remote)) == 2
	})
	r := &gcpRig{t: t, f: f, ctrl: ctrl, svc: svc, box: box, topics: gridTopics}
	eventually(t, "box knows the served descriptions", func() bool {
		items, err := box.ServedItems()
		return err == nil && len(items) > 0
	})
	return r
}

// send publishes payload on the topic of key.
func (r *gcpRig) send(key string, v float64) {
	r.t.Helper()
	r.f.broker.deliver(r.topics[key], strconv.FormatFloat(v, 'f', -1, 64))
}

// near compares scaled numbers, which come back as number × 10^scale
// (spine-go: model/commondatatypes_additions.go:346-355).
func near(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

// arrives waits until the box's getter returns want.
func (r *gcpRig) arrives(what string, want float64, get func(*mamgcp.MGCP, spineapi.EntityRemoteInterface) (float64, error)) {
	r.t.Helper()
	var got float64
	var err error
	deadline := time.Now().Add(5 * time.Second)
	for {
		if e := r.box.Served(); e != nil {
			got, err = get(r.box.Reader(), e)
			if err == nil && near(got, want) {
				return
			}
		}
		if time.Now().After(deadline) {
			r.t.Fatalf("%s = %v, %v; want %v", what, got, err, want)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// arrivesPhases waits until the box's per-phase getter returns want.
func (r *gcpRig) arrivesPhases(what string, want map[model.ElectricalConnectionPhaseNameType]float64,
	get func(*mamgcp.MGCP, spineapi.EntityRemoteInterface) (map[model.ElectricalConnectionPhaseNameType]float64, error),
) {
	r.t.Helper()
	var got map[model.ElectricalConnectionPhaseNameType]float64
	var err error
	deadline := time.Now().Add(5 * time.Second)
	for {
		if e := r.box.Served(); e != nil {
			got, err = get(r.box.Reader(), e)
			if err == nil && maps.EqualFunc(got, want, near) {
				return
			}
		}
		if time.Now().After(deadline) {
			r.t.Fatalf("%s = %v, %v; want %v", what, got, err, want)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// stays reads five times and requires the value each time.
func (r *gcpRig) stays(what string, want float64, get func(*mamgcp.MGCP, spineapi.EntityRemoteInterface) (float64, error)) {
	r.t.Helper()
	for i := range 5 {
		got, err := get(r.box.Reader(), r.box.Served())
		if err != nil || !near(got, want) {
			r.t.Fatalf("%s, read %d = %v, %v; want %v", what, i+1, got, err, want)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

type (
	phase    = model.ElectricalConnectionPhaseNameType
	phaseGet = func(*mamgcp.MGCP, spineapi.EntityRemoteInterface) (map[phase]float64, error)
)

// phaseCase is the c/p test of one phase: the other phases carry their
// constant, the tested one a consumed and then a produced value.
func phaseCase(keys [3]string, base [3]float64, get phaseGet, tested int, signed bool) func(*testing.T) {
	names := [3]phase{"a", "b", "c"}
	return func(t *testing.T) { //nolint:thelper // a subtest body, not a helper
		r := newGCPRig(t, "")
		want := func(v float64) map[phase]float64 {
			m := map[phase]float64{}
			for i, n := range names {
				m[n] = base[i]
			}
			m[names[tested]] = v
			return m
		}
		for i, k := range keys {
			r.send(k, base[i])
		}
		r.arrivesPhases("all phases as fed", want(base[tested]), get)
		values := []float64{base[tested] + 1}
		if signed {
			values = append(values, -base[tested]-2)
		}
		for _, v := range values {
			r.send(keys[tested], v)
			r.arrivesPhases(string(names[tested])+" as fed", want(v), get)
		}
	}
}

// atcGCP is one subtest named after the specification's test id.
type atcGCP struct {
	id  string
	run func(*testing.T)
}

// notApplicableGCP are the ids the bridge does not serve, with the reason
// (owner decisions E4, 2026-12-21): the frequency, the phase-to-phase
// voltages and the PV limitation factor are not offered.
var notApplicableGCP = map[string]string{
	"ATC_MGCP_SCE1_PT_GCPPowerLimitFactor_001": "the PV feed-in limitation factor is not served (E4)",
	"ATC_MGCP_SCE6_PT_GCPACVoltage_004":        "the phase-to-phase voltage A-B is not served (E4)",
	"ATC_MGCP_SCE6_PT_GCPACVoltage_005":        "the phase-to-phase voltage B-C is not served (E4)",
	"ATC_MGCP_SCE6_PT_GCPACVoltage_006":        "the phase-to-phase voltage C-A is not served (E4)",
	"ATC_MGCP_SCE7_PT_GCPFrequency_001":        "the frequency is not served (E4)",
}

func gcpCases() []atcGCP {
	currents := [3]string{eebus.MeterCurrentL1, eebus.MeterCurrentL2, eebus.MeterCurrentL3}
	voltages := [3]string{eebus.MeterVoltageL1, eebus.MeterVoltageL2, eebus.MeterVoltageL3}
	currentGet, voltageGet := (*mamgcp.MGCP).CurrentPerPhase, (*mamgcp.MGCP).VoltagePerPhase
	cases := make([]atcGCP, 0, 13)
	cases = append(cases, []atcGCP{
		{"ATC_MGCP_COM_PT_GCPNotification_001", func(t *testing.T) { //nolint:thelper // a subtest body, not a helper
			r := newGCPRig(t, "")
			for i := 1; i <= 5; i++ {
				v := 1000 * float64(i)
				r.send(eebus.MeterPower, v)
				r.arrives("power", v, (*mamgcp.MGCP).Power)
			}
			feature := r.svc.GridEntity().FeatureOfTypeAndRole(model.FeatureTypeTypeMeasurement, model.RoleTypeServer)
			if feature == nil {
				t.Fatal("no Measurement server on the grid connection point entity")
			}
			subscribed := false
			for _, s := range r.svc.LocalDevice().SubscriptionManager().SubscriptionsForFeatureAddress(*feature.Address()) {
				if s.ClientAddress != nil && s.ClientAddress.Device != nil && *s.ClientAddress.Device == *r.box.Device().Address() {
					subscribed = true
				}
			}
			if !subscribed {
				t.Error("the box holds no subscription on the Measurement server")
			}
		}},
		{"ATC_MGCP_COM_PT_GCPPolling_001", func(t *testing.T) { //nolint:thelper // a subtest body, not a helper
			r := newGCPRig(t, "")
			r.send(eebus.MeterPower, 4200)
			r.arrives("power", 4200, (*mamgcp.MGCP).Power)
			for i := 1; i <= 5; i++ {
				items, err := r.box.PollServed()
				if err != nil {
					t.Fatalf("read %d: %v", i, err)
				}
				found := false
				for _, it := range items {
					if v, ok := it.Number(); it.Scope == model.ScopeTypeTypeACPowerTotal && ok && near(v, 4200) {
						found = true
					}
				}
				if !found {
					t.Errorf("read %d: the answer carries no power of 4200: %v", i, items)
				}
			}
		}},
		{"ATC_MGCP_SCE2_PT_GCPTotalActivePower_001", func(t *testing.T) { //nolint:thelper // a subtest body, not a helper
			r := newGCPRig(t, "")
			for _, v := range []float64{4200, -3100} { // consumed, produced
				r.send(eebus.MeterPower, v)
				r.arrives("power", v, (*mamgcp.MGCP).Power)
			}
		}},
		{"ATC_MGCP_SCE3_PT_GCPTotalFeedInEnergy_001", func(t *testing.T) { //nolint:thelper // a subtest body, not a helper
			r := newGCPRig(t, "")
			r.send(eebus.MeterEnergyFeedIn, 3.25) // kWh, a positive counter
			r.arrives("feed-in energy", -3250, (*mamgcp.MGCP).EnergyFeedIn)
			r.stays("feed-in energy", -3250, (*mamgcp.MGCP).EnergyFeedIn)
		}},
		{"ATC_MGCP_SCE3_PT_GCPTotalFeedInEnergy_002", func(t *testing.T) { //nolint:thelper // a subtest body, not a helper
			r := newGCPRig(t, "")
			for _, kwh := range []float64{3.25, 3.5} {
				r.send(eebus.MeterEnergyFeedIn, kwh)
				r.arrives("feed-in energy", -kwh*1000, (*mamgcp.MGCP).EnergyFeedIn)
			}
		}},
		{"ATC_MGCP_SCE4_PT_GCPTotalConsumedEnergy_001", func(t *testing.T) { //nolint:thelper // a subtest body, not a helper
			r := newGCPRig(t, "")
			for _, kwh := range []float64{12.5, 12.75} {
				r.send(eebus.MeterEnergyConsumed, kwh)
				r.arrives("consumed energy", kwh*1000, (*mamgcp.MGCP).EnergyConsumed)
			}
		}},
		{"ATC_MGCP_SCE4_PT_GCPTotalConsumedEnergy_002", func(t *testing.T) { //nolint:thelper // a subtest body, not a helper
			r := newGCPRig(t, "")
			r.send(eebus.MeterPower, -2000) // producing
			r.send(eebus.MeterEnergyConsumed, 12.5)
			r.arrives("consumed energy", 12500, (*mamgcp.MGCP).EnergyConsumed)
			r.stays("consumed energy", 12500, (*mamgcp.MGCP).EnergyConsumed)
		}},
	}...)
	for i := range 3 {
		n := strconv.Itoa(i + 1)
		cases = append(cases,
			atcGCP{"ATC_MGCP_SCE5_PT_GCPActiveACCurrent_00" + n, phaseCase(currents, [3]float64{6.1, 6.2, 6.3}, currentGet, i, true)},
			atcGCP{"ATC_MGCP_SCE6_PT_GCPACVoltage_00" + n, phaseCase(voltages, [3]float64{231, 232, 233}, voltageGet, i, false)},
		)
	}
	return cases
}

// TestATC_MGCP_GCP: the bridge as the grid connection point, tested by the
// ids of HL-MGCP §6.13 Table 11 and chapter 7 (notes/conformance-catalog.md
// §3a), through the whole path from the MQTT message to the box's getter.
func TestATC_MGCP_GCP(t *testing.T) {
	t.Parallel()
	for _, c := range gcpCases() {
		t.Run(c.id, func(t *testing.T) {
			t.Parallel()
			c.run(t)
		})
	}
}

// TestATC_Coverage: the subtests of TestATC_MGCP_GCP and the ids that do not
// apply are exactly the 18 ids of the catalog, so the conformance gate of S11
// finds each one. The list is transcribed from notes/conformance-catalog.md
// §3a, not derived from the builders.
func TestATC_Coverage(t *testing.T) {
	t.Parallel()
	want := []string{
		"ATC_MGCP_COM_PT_GCPNotification_001",
		"ATC_MGCP_COM_PT_GCPPolling_001",
		"ATC_MGCP_SCE1_PT_GCPPowerLimitFactor_001",
		"ATC_MGCP_SCE2_PT_GCPTotalActivePower_001",
		"ATC_MGCP_SCE3_PT_GCPTotalFeedInEnergy_001", "ATC_MGCP_SCE3_PT_GCPTotalFeedInEnergy_002",
		"ATC_MGCP_SCE4_PT_GCPTotalConsumedEnergy_001", "ATC_MGCP_SCE4_PT_GCPTotalConsumedEnergy_002",
		"ATC_MGCP_SCE5_PT_GCPActiveACCurrent_001", "ATC_MGCP_SCE5_PT_GCPActiveACCurrent_002", "ATC_MGCP_SCE5_PT_GCPActiveACCurrent_003",
		"ATC_MGCP_SCE6_PT_GCPACVoltage_001", "ATC_MGCP_SCE6_PT_GCPACVoltage_002", "ATC_MGCP_SCE6_PT_GCPACVoltage_003",
		"ATC_MGCP_SCE6_PT_GCPACVoltage_004", "ATC_MGCP_SCE6_PT_GCPACVoltage_005", "ATC_MGCP_SCE6_PT_GCPACVoltage_006",
		"ATC_MGCP_SCE7_PT_GCPFrequency_001",
	}
	if len(want) != 18 {
		t.Fatalf("catalog lists %d GCP ids, want 18", len(want))
	}
	got := make([]string, 0, 18)
	for _, c := range gcpCases() {
		got = append(got, c.id)
	}
	for id, reason := range notApplicableGCP {
		if reason == "" {
			t.Errorf("%s is not applicable without a reason", id)
		}
		got = append(got, id)
	}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("subtests and not-applicable ids differ from the catalog:\n got  %v\n want %v", got, want)
	}
	for _, c := range gcpCases() {
		if _, both := notApplicableGCP[c.id]; both {
			t.Errorf("%s is both tested and not applicable", c.id)
		}
	}
}
