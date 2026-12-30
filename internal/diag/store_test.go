// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package diag

import (
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	shipapi "github.com/enbility/ship-go/api"

	"github.com/SukramJ/go-bridgeui/diagreport"
	"sukramj.dev/go-mqtt"
	mqttprotocol "sukramj.dev/go-mqtt/protocol"

	"github.com/SukramJ/go-eebus2mqtt/internal/config"
	"github.com/SukramJ/go-eebus2mqtt/internal/cs"
	"github.com/SukramJ/go-eebus2mqtt/internal/eebus"
	"github.com/SukramJ/go-eebus2mqtt/internal/identity"
	"github.com/SukramJ/go-eebus2mqtt/internal/trust"
)

// fakeTrust is a trust manager with fixed lists.
type fakeTrust struct {
	trusted []trust.Trusted
	pending []trust.Pending
}

func (f *fakeTrust) Trusted() []trust.Trusted { return f.trusted }
func (f *fakeTrust) Pending() []trust.Pending { return f.pending }
func (f *fakeTrust) Paired() bool             { return len(f.trusted) > 0 }

// boxSource is a source whose box and heartbeat the test moves.
type boxSource struct {
	box  eebus.BoxState
	beat time.Time
}

func (s *boxSource) Box() eebus.BoxState { return s.box }
func (s *boxSource) Status(k cs.Kind) cs.Status {
	return cs.Status{Kind: k, State: cs.Init, Heartbeat: s.beat}
}

// secrets and identifiers a report must not carry.
const (
	secretMQTT = "sentinel-mqtt-9x"
	secretWeb  = "sentinel-web-7k"
)

type storeRig struct {
	cfg     *config.Config
	log     *slog.Logger
	store   *diagreport.Store
	src     *boxSource
	trust   *fakeTrust
	contact *Contact
	now     time.Time
}

func newStoreRig(t *testing.T) *storeRig {
	t.Helper()
	r := &storeRig{now: time.Now(), src: &boxSource{}, trust: &fakeTrust{}}
	r.cfg = &config.Config{
		DataDir: filepath.Join(t.TempDir(), "sentinel-home"), MQTTServer: "sentinel-broker", MQTTPort: 1883, MQTTTopic: "sentinel-topic",
		MQTTLogin: "sentinel-login", MQTTPassword: secretMQTT, WebUser: "sentinel-user", WebPassword: secretWeb,
		WebAllowedHosts: []string{"sentinel-nas"}, RemoteIP: "192.0.2.77", GridPowerTopic: "sentinel-grid/power",
	}
	red := diagreport.NewRedactor(secretMQTT, secretWeb)
	capture := diagreport.NewCapture(slog.DiscardHandler, diagreport.CaptureOptions{Redactor: red})
	r.log = slog.New(capture)
	r.store = OpenStore(r.cfg, capture, r.log)
	r.contact = &Contact{
		Store: r.store, Source: r.src, Trust: r.trust, Cfg: r.cfg,
		Identity: &identity.Identity{SKI: strings.Repeat("1a", 20), ShipID: "SENTINEL-OWN-ship"},
	}
	return r
}

func (r *storeRig) pair() {
	r.trust.trusted = []trust.Trusted{{SKI: strings.Repeat("2b", 20), ShipID: "SENTINEL-BOX-ship", IPv4: "192.0.2.78"}}
}

func (r *storeRig) connect(on bool) {
	r.src.box = eebus.BoxState{Connected: on, SKI: strings.Repeat("2b", 20), ShipID: "SENTINEL-BOX-ship", Brand: "Brand", Model: "M1", Serial: "SENTINEL-SERIAL"}
}

// run advances the clock in steps of contactEvery; the box sends a heartbeat
// at each when beat is set.
func (r *storeRig) run(d time.Duration, beat bool) {
	for end := r.now.Add(d); r.now.Before(end); {
		r.now = r.now.Add(contactEvery)
		if beat {
			r.src.beat = r.now
		}
		r.contact.step(r.now)
	}
}

// codes lists the kept connection reports, oldest first.
func (r *storeRig) codes() string {
	heads := r.store.List(diagreport.KindConnection)
	out := make([]string, 0, len(heads))
	for i := len(heads) - 1; i >= 0; i-- {
		out = append(out, heads[i].Trigger+":"+string(heads[i].Code))
	}
	return strings.Join(out, " ")
}

// One report per outage and kind of trouble, none for a short one.
// Bite: drop the contactGrace comparison; drop c.reported.
func TestContact_Reports(t *testing.T) {
	r := newStoreRig(t)
	expect := func(when, want string) {
		t.Helper()
		if got := r.codes(); got != want {
			t.Fatalf("%s: reports %q, want %q", when, got, want)
		}
	}
	r.run(10*time.Minute, false)
	expect("not paired", "")

	r.pair()
	r.run(contactGrace, false)
	expect("just paired", "")
	r.run(10*time.Minute, false)
	want := "start:box-never-connected"
	expect("never connected", want)

	r.connect(true)
	r.run(time.Minute, false)
	expect("connected, first heartbeat still out", want)
	r.run(10*time.Minute, true)
	want += " start:ok"
	expect("in contact", want)

	r.connect(false)
	r.run(contactGrace-contactEvery, false)
	r.connect(true)
	r.run(time.Minute, true)
	expect("short outage", want)

	r.connect(false)
	r.run(time.Hour, false)
	want += " offline:box-offline"
	expect("long outage", want)

	r.connect(true)
	r.run(time.Minute, true)
	r.run(time.Hour, false)
	want += " offline:box-no-heartbeat"
	expect("heartbeat missing", want)

	r.run(time.Minute, true)
	r.connect(false)
	r.run(time.Hour, false)
	expect("second outage", want+" offline:box-offline")
}

// The full report carries no secret; the public one and the issue text no
// identifier either. Bite: drop IdentifyConfig or IdentifyPeers from
// Contact.report; classify MQTT_PASSWORD as public.
func TestStoredReport_Masks(t *testing.T) {
	r := newStoreRig(t)
	r.pair()
	r.trust.pending = []trust.Pending{{Identity: shipapi.ServiceIdentity{SKI: strings.Repeat("3c", 20), ShipID: "SENTINEL-PENDING-ship"}}}
	r.connect(true)
	r.run(time.Minute, true)
	r.connect(false)
	box, pend, own := strings.Repeat("2b", 20), strings.Repeat("3c", 20), strings.Repeat("1a", 20)
	r.log.Warn("connect "+strings.ToUpper(box)+" SENTINEL-BOX-ship SENTINEL-PENDING-ship at 192.0.2.78",
		"err", "broker sentinel-broker refused sentinel-login with "+secretMQTT+", "+secretWeb,
		"own", own, "other", pend, "topic", "sentinel-topic/cs/x", "path", filepath.Join(r.cfg.DataDir, "x"),
		"reason", "serial SENTINEL-SERIAL, ship SENTINEL-OWN-ship, user sentinel-user, sentinel-nas, sentinel-grid/power, 192.0.2.77")
	r.run(10*time.Minute, false)

	heads := r.store.List(diagreport.KindConnection)
	rep, err := r.store.Get(heads[0].ID)
	if err != nil || rep.Diagnosis.Code != CodeBoxOffline {
		t.Fatalf("newest report %+v (%v), want box-offline", heads[0], err)
	}
	full, _ := rep.JSON(diagreport.Full)
	public, _ := rep.JSON(diagreport.Public)
	for _, s := range []string{secretMQTT, secretWeb} {
		if strings.Contains(string(full), s) {
			t.Errorf("the full report holds the secret %s", s)
		}
	}
	// Positive control: the log line is in the report, identifiers and all.
	for _, s := range []string{"SENTINEL-BOX-ship", "sentinel-broker", "SENTINEL-SERIAL", diagreport.Redacted} {
		if !strings.Contains(string(full), s) {
			t.Errorf("the full report lacks %s", s)
		}
	}
	for name, text := range map[string]string{"public.json": string(public), "issue": rep.Issue(), "public.md": rep.Markdown(diagreport.Public)} {
		low := strings.ToLower(text)
		if !strings.Contains(low, string(CodeBoxOffline)) {
			t.Errorf("%s names no code", name)
		}
		for _, s := range []string{"sentinel", box, pend, own, "192.0.2."} {
			if i := strings.Index(low, s); i >= 0 {
				t.Errorf("%s holds %q: …%s…", name, s, low[max(0, i-60):min(len(low), i+60)])
			}
		}
	}
}

// The public report stays readable: values that identify nothing are kept,
// and do not take words of the log with them.
// Bite: drop plainKeys or the default comparison; drop particular.
func TestStoredReport_PublicStaysReadable(t *testing.T) {
	r := newStoreRig(t)
	limit := 4200.0
	cfg := config.Defaults()
	cfg.DataDir, cfg.MQTTLogin, cfg.MQTTPassword, cfg.FailsafeProductionActivePowerLimit = r.cfg.DataDir, "mqtt", secretMQTT, &limit
	cfg.MDNSProvider = config.MDNSProviderAvahi
	r.contact.Cfg = cfg
	r.contact.Store = OpenStore(cfg, diagreport.NewCapture(slog.DiscardHandler, diagreport.CaptureOptions{}), r.log)
	r.pair()
	r.run(10*time.Minute, false)
	rep, err := r.contact.Store.Get(r.contact.Store.List("")[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := rep.JSON(diagreport.Public)
	pub := string(b)
	for _, want := range []string{
		`"init"`, `"mdns_provider.option",\n      "value": "avahi"`, `"mqtt_login.option",\n      "value": "set"`,
		`"mqtt_topic.option",\n      "value": "eebus"`, `"web_password.option",\n      "value": "unset"`,
		`"mqtt_password",\n      "value": "[redacted]"`, `"failsafe_production_active_power_limit",\n      "value": "4200"`,
		`"name": "eebus2mqtt"`,
	} {
		if want = strings.ReplaceAll(want, `\n`, "\n"); !strings.Contains(pub, want) {
			t.Errorf("the public report lacks %s", want)
		}
	}
	if t.Failed() {
		t.Log(pub)
	}
}

// A path under the home directory does not name the user.
// Bite: drop the home directory from IdentifyConfig.
func TestStoredReport_HidesTheHomeDirectory(t *testing.T) {
	home := filepath.Join(t.TempDir(), "sentinel-person")
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home) // Windows
	r := newStoreRig(t)
	r.pair()
	r.log.Info("config_loaded", "path", filepath.Join(home, "config.yaml"))
	r.now = time.Now()
	r.run(10*time.Minute, false)
	rep, err := r.store.Get(r.store.List("")[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	full, _ := rep.JSON(diagreport.Full)
	public, _ := rep.JSON(diagreport.Public)
	if !strings.Contains(string(full), "sentinel-person") || strings.Contains(string(public), "sentinel-person") {
		t.Errorf("full has the path: %v, public has it: %v; want true, false",
			strings.Contains(string(full), "sentinel-person"), strings.Contains(string(public), "sentinel-person"))
	}
}

// Without a usable directory the reports stay in memory.
func TestOpenStore_FallsBackToMemory(t *testing.T) {
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	s := OpenStore(&config.Config{DataDir: file}, nil, slog.New(slog.DiscardHandler))
	rep := s.Begin(diagreport.KindStartup, diagreport.Begin{}).Finish(nil)
	if _, err := s.Get(rep.ID); err != nil {
		t.Fatal(err)
	}
}

func TestClassify(t *testing.T) {
	r := newStoreRig(t)
	pathErr := &fs.PathError{Op: "open", Path: "x", Err: fs.ErrPermission}
	for _, tc := range []struct {
		step string
		err  error
		want diagreport.Code
	}{
		{StepMQTTTLS, errors.New("no such file"), diagreport.CodeMQTTTLS},
		{StepIdentity, fmt.Errorf("start: %w", identity.ErrIdentityLost), CodeIdentityLost},
		{StepIdentity, fmt.Errorf("start: %w", pathErr), CodeDataDir},
		{StepEEBus, fmt.Errorf("start: %w", &net.OpError{Op: "listen", Err: os.NewSyscallError("bind", syscall.EADDRINUSE)}), CodeShipPortInUse},
		{StepEEBus, errors.New("anything"), diagreport.CodeInternal},
		{StepMQTT, &net.OpError{Op: "dial", Err: errors.New("refused")}, diagreport.CodeMQTTUnreachable},
		{StepMQTT, &mqtt.ReasonError{Code: mqttprotocol.NotAuthorized}, diagreport.CodeMQTTAuthRefused},
	} {
		rec := r.store.Begin(diagreport.KindStartup, diagreport.Begin{})
		rec.Step("before").End(nil)
		rec.Step(tc.step).End(tc.err)
		if got := rec.Finish(tc.err).Diagnosis; got.Code != tc.want || len(got.Steps) == 0 {
			t.Errorf("%s, %v: %s with %d steps, want %s", tc.step, tc.err, got.Code, len(got.Steps), tc.want)
		}
	}
}
