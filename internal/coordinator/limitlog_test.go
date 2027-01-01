// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package coordinator

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/enbility/ship-go/logging"
	"github.com/enbility/ship-go/mdns"

	"sukramj.dev/go-hamqtt/publisher"
	hagomqtt "sukramj.dev/go-hamqtt/publisher/gomqtt"

	"github.com/SukramJ/go-eebus2mqtt/internal/cs"
	"github.com/SukramJ/go-eebus2mqtt/internal/eebus"
	"github.com/SukramJ/go-eebus2mqtt/internal/eebus/eebustest"
	"github.com/SukramJ/go-eebus2mqtt/internal/failsafe"
	"github.com/SukramJ/go-eebus2mqtt/internal/hass"
	"github.com/SukramJ/go-eebus2mqtt/internal/limitlog"
	"github.com/SukramJ/go-eebus2mqtt/internal/trace"
)

// boxBridge is a coordinator on a real controller with a fake clock, running,
// with no box linked yet.
type boxBridge struct {
	*fixture
	svc  *eebus.Service
	ctl  *eebus.Controller
	time *eebustest.Clock
}

func newBoxBridge(t *testing.T, limits LimitLog, trc TraceSwitch) *boxBridge {
	t.Helper()
	cert, err := eebus.NewCertificate("go-eebus2mqtt", "EEBUS2MQTT_TEST")
	if err != nil {
		t.Fatal(err)
	}
	svc, err := eebus.New(eebus.Options{
		Identity:    eebus.Identity{Vendor: "SukramJ", Brand: "go-eebus2mqtt", Model: "Bridge", Serial: "0001"},
		Certificate: cert,
		Mdns:        mdns.MdnsProviderSelectionTestSetup,
	}, eebustest.NopReader{})
	if err != nil {
		t.Fatal(err)
	}
	cfg := loadConfig(t, "")
	log := slog.New(slog.DiscardHandler)
	clk := eebustest.NewClock(t0)
	ctl, err := eebus.NewController(eebus.ControllerOptions{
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
		Now:                   clk.Now,
		Log:                   log,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(ctl.Close)
	broker := newStubMQTT()
	haCfg := HARuntimeConfig(cfg, log)
	newRT := func() *publisher.Runtime { return publisher.New(hagomqtt.Split(broker, broker), haCfg) }
	rt := newRT()
	f := &fixture{
		c: New(Deps{
			Cfg: cfg, Source: ctl, MQTT: broker, Logger: log, Now: clk.Now,
			NewHARuntime: newRT, StatePlane: publisher.StateFor(rt, StateConfig(cfg, log)),
			LimitLog: limits, Trace: trc,
		}),
		broker: broker, cfg: cfg,
	}
	f.c.PublishOnline(t.Context())
	f.run(t)
	return &boxBridge{fixture: f, svc: svc, ctl: ctl, time: clk}
}

// link connects a fake box and waits for its bindings and first heartbeat.
func (b *boxBridge) link(t *testing.T) *eebustest.Box {
	t.Helper()
	box := eebustest.New(t, eebustest.Options{})
	link := eebustest.LinkPipe(b.svc.LocalDevice(), b.svc.SKI(), box.Device(), box.SKI())
	t.Cleanup(link.Unlink)
	eventually(t, "box ready and bound", func() bool {
		remote := b.svc.LocalDevice().RemoteDeviceForSki(box.SKI())
		return box.Ready() && remote != nil &&
			len(b.svc.LocalDevice().BindingManager().BindingsForRemoteDevice(remote)) == 2
	})
	deadline := time.Now().Add(5 * time.Second)
	for b.ctl.Status(cs.LPC).Heartbeat.IsZero() {
		if time.Now().After(deadline) {
			t.Fatal("bridge saw no heartbeat of the box")
		}
		box.Heartbeat(true)
		time.Sleep(50 * time.Millisecond)
	}
	return box
}

// The limitation log of one session of a fake box: every change of the limit
// in force and every verdict is a row (testdata/limitlog.golden; the box's
// SKI, random per run, reads BOX).
func TestLimitLog_EndToEnd(t *testing.T) {
	// the box's handler reads a limit the next notify rewrites
	eebustest.SkipLibraryRace(t)
	t.Parallel()
	dir := t.TempDir()
	rows := limitlog.Open(limitlog.Options{Dir: dir, Now: func() time.Time { return t0 }})
	t.Cleanup(func() { _ = rows.Close(context.Background()) })
	b := newBoxBridge(t, rows, nil)

	wait := func(n int) {
		t.Helper()
		eventually(t, "rows of the limitation log", func() bool { return len(rows.Recent(50)) >= n })
	}
	wait(2) // the start of both use cases, before any box
	box := b.link(t)
	write := func(watts float64, d *time.Duration, want uint) {
		t.Helper()
		active := true
		r := box.WriteLimit(cs.LPC, eebustest.Write{Value: &watts, Active: &active, Duration: d})
		if r.TimedOut || uint(r.ErrorNumber) != want {
			t.Fatalf("write %v W: %s, want error %d", watts, r, want)
		}
	}
	minute := time.Minute
	write(4200, &minute, 0)
	wait(4) // ack, limit
	b.time.Advance(time.Minute)
	b.ctl.Step(b.time.Now())
	wait(5) // expired
	write(-1000, nil, 7)
	wait(6) // nack
	box.Heartbeat(false)
	b.time.Advance(cs.HeartbeatTimeout)
	b.ctl.Step(b.time.Now())
	wait(8) // failsafe (LPC), release (LPP)

	if err := rows.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "limitlog", "limits-2026-12.csv"))
	if err != nil {
		t.Fatal(err)
	}
	got := strings.ReplaceAll(string(raw), box.SKI(), "BOX")
	want, err := os.ReadFile(filepath.Join("testdata", "limitlog.golden"))
	if err != nil {
		t.Log(got)
		t.Fatal(err)
	}
	if got != strings.ReplaceAll(string(want), "\r\n", "\n") {
		t.Errorf("limitation log differs from testdata/limitlog.golden:\n--- got\n%s", got)
	}
}

// stuckFile is a file whose writes hang until released.
type stuckFile struct{ release chan struct{} }

func (f stuckFile) Write(p []byte) (int, error) { <-f.release; return len(p), nil }
func (f stuckFile) Sync() error                 { return nil }
func (f stuckFile) Close() error                { return nil }

// With neither the limitation log nor the trace reaching the disk, the box
// still gets its answer and the limit is published. It installs the
// package-global logger of ship-go and therefore does not run in parallel.
func TestSlowDiskDoesNotDelayTheBox(t *testing.T) {
	release := make(chan struct{})
	open := sync.OnceFunc(func() { close(release) })
	// A sink that writes on its caller's goroutine would hang the test: the
	// disk is then released after a while, and that fails the test.
	var forced atomic.Bool
	watchdog := time.AfterFunc(8*time.Second, func() { forced.Store(true); open() })
	t.Cleanup(func() {
		watchdog.Stop()
		if forced.Load() {
			t.Error("the bridge only went on after the disk was released")
		}
	})
	var logWrites, traceWrites sync.Once
	logStuck, traceStuck := make(chan struct{}), make(chan struct{})
	rows := limitlog.Open(limitlog.Options{Dir: t.TempDir(), Open: func(string) (limitlog.File, error) {
		logWrites.Do(func() { close(logStuck) })
		return stuckFile{release}, nil
	}})
	rec := trace.Open(trace.Options{Dir: t.TempDir(), Open: func(string) (trace.File, error) {
		traceWrites.Do(func() { close(traceStuck) })
		return stuckFile{release}, nil
	}})
	if err := rec.Set(true, trace.SourceWeb); err != nil {
		t.Fatal(err)
	}
	eebus.InstallLogging(rec, slog.New(slog.DiscardHandler))
	t.Cleanup(func() {
		logging.SetLogging(&logging.NoLogging{})
		open()
		_ = rows.Close(context.Background())
		_ = rec.Close(context.Background())
	})
	b := newBoxBridge(t, rows, rec)
	t.Cleanup(open) // before the controller and the coordinator stop
	box := b.link(t)
	for name, stuck := range map[string]chan struct{}{"limitation log": logStuck, "trace": traceStuck} {
		select {
		case <-stuck:
		case <-time.After(3 * time.Second):
			t.Fatalf("%s never reached its file", name)
		}
	}

	watts, active := 5000.0, true
	start := time.Now()
	done := make(chan eebustest.Result, 1)
	go func() { done <- box.WriteLimit(cs.LPC, eebustest.Write{Value: &watts, Active: &active}) }()
	select {
	case r := <-done:
		if r.TimedOut || r.ErrorNumber != 0 {
			t.Fatalf("write: %s", r)
		}
	case <-time.After(time.Second):
		t.Fatal("no answer to the box within 1s")
	}
	topic := hass.StateTopic(b.cfg.MQTTTopic, b.svc.SKI(), hass.GroupLPC, hass.KeyEffectiveLimit)
	for {
		if v, _ := b.broker.val(topic); v == watts {
			break
		}
		if time.Since(start) > time.Second {
			v, _ := b.broker.val(topic)
			t.Fatalf("lpc/effective_limit = %v after 1s, want %v", v, watts)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// show renders the columns of a record, "" for an empty one.
func show(r limitlog.Record) string {
	num := func(p *float64) string {
		if p == nil {
			return ""
		}
		return strconv.FormatFloat(*p, 'f', -1, 64)
	}
	active, duration := "", ""
	if r.Active != nil {
		active = map[bool]string{true: "true", false: "false"}[*r.Active]
	}
	if r.Duration != nil {
		duration = r.Duration.String()
	}
	return strings.Join([]string{
		r.Time.Format(time.RFC3339), r.UseCase, r.Kind, num(r.Value), active, duration,
		r.StateBefore, r.StateAfter, num(r.Effective), r.BoxSKI, r.Reason, r.Basis,
	}, ",")
}

// The rows of the limitation log, column by column.
func TestRecords(t *testing.T) {
	t.Parallel()
	const at = "2026-12-21T10:00:00Z"
	d := 2 * time.Hour
	eff := cs.Effective{Active: true, Value: 4200}
	verdict := func(k cs.Kind, accept bool, v eebus.VerdictRecord) eebus.VerdictRecord {
		v.Kind, v.At, v.SKI, v.State, v.Effective = k, t0, boxSKI, cs.Limited, eff
		v.Verdict = cs.Verdict{Accept: accept}
		if !accept {
			v.Verdict.Reason = "why"
		}
		return v
	}
	limit := eebus.VerdictRecord{Limit: cs.Limit{Value: -5, Active: true, Duration: time.Minute, HasDuration: true}}
	noDuration := eebus.VerdictRecord{Limit: cs.Limit{Value: 6000}}
	config := eebus.VerdictRecord{Config: true, Write: cs.ConfigWrite{Consumption: ptr(3000), Production: ptr(2000), Duration: &d}}
	reset := func(k cs.Kind) eebus.VerdictRecord {
		v := verdict(k, true, config)
		v.SKI, v.Reset = "", true
		return v
	}
	durationOnly := eebus.VerdictRecord{Config: true, Write: cs.ConfigWrite{Duration: &d}}

	change := func(k cs.Kind, cause cs.Cause, ch cs.Change) eebus.LimitChange {
		ch.Kind, ch.Cause, ch.At, ch.From, ch.To, ch.Rule = k, cause, t0, cs.Limited, cs.UnlimitedControlled, "T10"
		return eebus.LimitChange{Change: ch, SKI: boxSKI}
	}
	stored := cs.Change{Stored: cs.Limit{Value: 6000, Active: true, Duration: time.Hour, HasDuration: true}, StoredAt: t0, After: eff}

	row := func(cols ...string) string { return strings.Join(cols, ",") }
	verdictRow := func(useCase, kind, value, active, duration, reason, basis string) string {
		return row(at, useCase, kind, value, active, duration, "limited", "limited", "4200", boxSKI, reason, basis)
	}
	for _, tc := range []struct {
		name, want string
		got        limitlog.Record
	}{
		{"ack", verdictRow("lpc", "ack", "-5", "true", "1m0s", "", "mqtt"), verdictRecord(verdict(cs.LPC, true, limit), true)},
		{"ack without a broker", verdictRow("lpc", "ack", "-5", "true", "1m0s", "", "mqtt_unreachable"), verdictRecord(verdict(cs.LPC, true, limit), false)},
		{"nack", verdictRow("lpp", "nack", "6000", "false", "", "why", ""), verdictRecord(verdict(cs.LPP, false, noDuration), true)},
		{"config ack LPC", verdictRow("lpc", "config_ack", "3000", "", "2h0m0s", "", ""), verdictRecord(verdict(cs.LPC, true, config), true)},
		{"config ack LPP", verdictRow("lpp", "config_ack", "2000", "", "2h0m0s", "", ""), verdictRecord(verdict(cs.LPP, true, config), true)},
		{"config reset LPC", row(at, "lpc", "config_reset", "3000", "", "2h0m0s", "limited", "limited", "4200", "", "user", ""), verdictRecord(reset(cs.LPC), true)},
		{"config reset LPP", row(at, "lpp", "config_reset", "2000", "", "2h0m0s", "limited", "limited", "4200", "", "user", ""), verdictRecord(reset(cs.LPP), true)},
		{"config nack LPC", verdictRow("lpc", "config_nack", "3000", "", "2h0m0s", "why", ""), verdictRecord(verdict(cs.LPC, false, config), true)},
		{"config nack LPP, duration only", verdictRow("lpp", "config_nack", "", "", "2h0m0s", "why", ""), verdictRecord(verdict(cs.LPP, false, durationOnly), true)},
		{
			"change with a stored limit",
			row(at, "lpc", "release", "6000", "true", "1h0m0s", "limited", "unlimited_controlled", "4200", boxSKI, "T10", ""),
			changeRecord(change(cs.LPC, cs.CauseRelease, stored)),
		},
		{
			"change before any limit, nothing in force",
			row(at, "lpp", "init", "", "", "", "limited", "unlimited_controlled", "", boxSKI, "T10", ""),
			changeRecord(change(cs.LPP, cs.CauseInit, cs.Change{})),
		},
	} {
		if got := show(tc.got); got != tc.want {
			t.Errorf("%s:\n got %s\nwant %s", tc.name, got, tc.want)
		}
	}

	for cause, kind := range map[cs.Cause]string{
		cs.CauseInit: "init", cs.CauseFailsafe: "failsafe", cs.CauseLimit: "limit",
		cs.CauseExpired: "expired", cs.CauseRelease: "release", cs.CauseTest: "test",
	} {
		if got := changeRecord(change(cs.LPC, cause, cs.Change{})).Kind; got != kind {
			t.Errorf("cause %s: kind %q, want %q", cause, got, kind)
		}
	}
}
