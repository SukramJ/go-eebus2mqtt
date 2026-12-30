// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package web

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	shipapi "github.com/enbility/ship-go/api"
	"gopkg.in/yaml.v3"

	"github.com/SukramJ/go-bridgeui"
	"github.com/SukramJ/go-bridgeui/diagreport"

	"github.com/SukramJ/go-eebus2mqtt/internal/config"
	"github.com/SukramJ/go-eebus2mqtt/internal/cs"
	"github.com/SukramJ/go-eebus2mqtt/internal/diag"
	"github.com/SukramJ/go-eebus2mqtt/internal/eebus"
	"github.com/SukramJ/go-eebus2mqtt/internal/eebus/eebustest"
	"github.com/SukramJ/go-eebus2mqtt/internal/failsafe"
	"github.com/SukramJ/go-eebus2mqtt/internal/identity"
	"github.com/SukramJ/go-eebus2mqtt/internal/limitlog"
	"github.com/SukramJ/go-eebus2mqtt/internal/trace"
	"github.com/SukramJ/go-eebus2mqtt/internal/trust"
)

var t0 = time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)

// fakeSource is a deterministic Source.
type fakeSource struct {
	mu        sync.Mutex
	ski       string
	lpc, lpp  cs.Status
	box       eebus.BoxState
	setKind   cs.Kind
	setW      float64
	setTTL    time.Duration
	cleared   []cs.Kind
	refuseSet bool
}

func (f *fakeSource) SKI() string { return f.ski }
func (f *fakeSource) Status(k cs.Kind) cs.Status {
	f.mu.Lock()
	defer f.mu.Unlock()
	if k == cs.LPP {
		return f.lpp
	}
	return f.lpc
}
func (f *fakeSource) Box() eebus.BoxState { return f.box }
func (f *fakeSource) OnChange(func())     {}
func (f *fakeSource) SetTestLimit(k cs.Kind, w float64, ttl time.Duration) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.setKind, f.setW, f.setTTL = k, w, ttl
	return !f.refuseSet
}

func (f *fakeSource) ClearTestLimit(k cs.Kind) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.cleared = append(f.cleared, k)
}

// rig is a web server over a real identity, trust store, limitation log,
// trace and eeBUS service (Setup only, no Start) in a temp data directory.
type rig struct {
	t        *testing.T
	cfg      *config.Config
	id       *identity.Identity
	store    *trust.Store
	mgr      *trust.Manager
	src      *fakeSource
	srv      *Server
	restarts int
	mu       sync.Mutex

	limits *limitlog.Log
	trace  *trace.Recorder
	// events is what the daemon's log holds; eventsN the count last asked for.
	events []diagreport.LogRecord
	// host is the Host header of the requests.
	host    string
	eventsN int
}

type rigOpts struct {
	user, password, remoteSKI string

	noLimitLog, brokenLimitLog, noTrace bool
	openRows                            limitlog.OpenFunc
	report                              func(io.Writer) error
	written                             func() (failsafe.Written, error)
	resetFailsafe                       func(context.Context, time.Time) error
	reports                             *diagreport.Store
	cfg                                 func(*config.Config)
}

func newRig(t *testing.T, o rigOpts) *rig {
	t.Helper()
	dir := t.TempDir()
	cfg := &config.Config{
		DataDir: dir, ShipPort: 4712, PairingService: true,
		WebBind: "127.0.0.1:0", WebUser: o.user, WebPassword: o.password, Language: "en",
		ContractualConsumptionNominalMax: 30000, FailsafeConsumptionActivePowerLimit: 4200,
		ProductionNominalMax: 10000, TestLimitTTL: 15 * time.Minute, RemoteSKI: o.remoteSKI,
		MQTTServer: "broker", MQTTPort: 1883, MQTTTopic: "eebus",
	}
	if o.cfg != nil {
		o.cfg(cfg)
	}
	id, err := identity.LoadOrCreate(identity.Options{
		DataDir: dir, CertPath: cfg.CertPath(), KeyPath: cfg.KeyPath(), Brand: "go-eebus2mqtt", DeviceCode: "EEBUS2MQTT_TEST",
	})
	if err != nil {
		t.Fatal(err)
	}
	store, err := trust.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.DiscardHandler)
	mgr := trust.NewManager(store, o.remoteSKI, "", log)
	svc, err := eebus.New(eebus.Options{
		Identity:    eebus.Identity{Vendor: "SukramJ", Brand: "go-eebus2mqtt", Model: "HEMS", Serial: "0005"},
		Certificate: id.Certificate, Port: eebustest.FreePort(t), ShipID: id.ShipID,
		Pairing:    shipapi.NewPairingConfig(shipapi.PairingModeListener, store.Secret()),
		RingBuffer: store,
	}, mgr)
	if err != nil {
		t.Fatal(err)
	}
	r := &rig{t: t, cfg: cfg, id: id, store: store, mgr: mgr, src: &fakeSource{ski: id.SKI}, host: "localhost"}
	if o.brokenLimitLog {
		// A file where the directory belongs: no row can be written.
		if err := os.WriteFile(filepath.Join(dir, "limitlog"), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	r.limits = limitlog.Open(limitlog.Options{Dir: dir, Now: func() time.Time { return t0 }, Open: o.openRows, Log: log})
	r.trace = trace.Open(trace.Options{Dir: dir, Withhold: eebus.Withhold(store.Secret()), Log: log})
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = r.limits.Close(ctx) // a broken log reports its error again
		_ = r.trace.Close(ctx)
	})
	written := failsafe.NewStore(dir)
	d := Deps{
		Cfg: cfg, Source: r.src, Trust: mgr, Identity: id,
		QRText:  svc.QRCodeText,
		Secret:  func() string { return hex.EncodeToString(store.Secret()) },
		Restart: func() { r.mu.Lock(); r.restarts++; r.mu.Unlock() },
		Version: "0.0.0-test", Logger: log,
		Interfaces: func() []Interface { return []Interface{{Name: "eth0", Addresses: []string{"192.0.2.10"}}} },
		Now:        func() time.Time { return t0 },
		Written:    written.Load, ResetFailsafe: o.resetFailsafe,
		Events: func(n int) []diagreport.LogRecord {
			r.mu.Lock()
			defer r.mu.Unlock()
			r.eventsN = n
			return r.events
		},
	}
	if o.written != nil {
		d.Written = o.written
	}
	// The collaborators are left out as interfaces, not as nil pointers.
	in := diag.Inputs{Source: r.src, Written: written.Load}
	var traceFile diag.TraceFile
	if !o.noLimitLog {
		d.LimitLog, in.LimitLog = r.limits, r.limits
	}
	if !o.noTrace {
		d.Trace, in.Trace, traceFile = r.trace, r.trace, r.trace
	}
	// The report as cmd/eebus2mqtt/main.go builds it.
	d.Report = func(w io.Writer) error {
		return diag.WriteReport(w, diag.ReportOptions{
			Inputs: in, Cfg: cfg, Identity: id, TraceFile: traceFile, Trust: mgr,
			Interfaces: func() any { return d.Interfaces() },
			Events:     d.Events,
			Now:        time.Now,
		})
	}
	d.Reports = o.reports
	if o.report != nil {
		d.Report = o.report
	}
	r.srv = New(d)
	return r
}

func (r *rig) secretHex() string { return hex.EncodeToString(r.store.Secret()) }

// Request origins of D4.
const (
	fromLoopback = "127.0.0.1:50000"
	fromIngress  = IngressProxy + ":50000"
	fromLAN      = "192.0.2.50:50000"
)

func (r *rig) do(method, path, from, body string, hdr ...string) *httptest.ResponseRecorder {
	r.t.Helper()
	var rd io.Reader = http.NoBody
	if body != "" {
		rd = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, rd)
	req.Host = r.host
	req.RemoteAddr = from
	if method == http.MethodPost {
		req.Header.Set("Content-Type", "application/json")
	}
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	rec := httptest.NewRecorder()
	r.srv.Handler().ServeHTTP(rec, req)
	return rec
}

// downloadRoutes are the downloads of the commissioning page.
var downloadRoutes = []string{
	"/api/commissioning/limitlog.csv",
	"/api/commissioning/trace.jsonl",
	"/api/commissioning/report.zip",
}

// postRoutes are every mutating route of the pairing and the commissioning
// page.
func postRoutes(t *testing.T) []string {
	t.Helper()
	p := &pairing{d: &Deps{Trust: &trust.Manager{}}}
	routes := p.mutating()
	out := make([]string, 0, len(routes))
	for path := range routes {
		out = append(out, path)
	}
	slices.Sort(out)
	if len(out) != 6 {
		t.Fatalf("mutating routes = %v, want the six of the pairing page", out)
	}
	c := &commissioning{d: &Deps{}}
	for path := range c.mutating() {
		out = append(out, path)
	}
	slices.Sort(out[6:])
	if want := []string{"/api/commissioning/failsafe/reset", "/api/commissioning/trace"}; !slices.Equal(out[6:], want) {
		t.Fatalf("mutating routes of the commissioning page = %v, want %v", out[6:], want)
	}
	return out
}

// The private key and the secret leave only when asked; the export with the key
// is a pair evcc can load (evcc f8b532c8a: server/eebus/eebus.go:198
// tls.X509KeyPair) with our SKI.
func TestExportHasNoKeyUnlessAsked(t *testing.T) {
	r := newRig(t, rigOpts{})
	plain := r.do(http.MethodPost, "/api/pairing/export", fromLoopback, `{}`)
	if plain.Code != http.StatusOK {
		t.Fatalf("export: %d %s", plain.Code, plain.Body)
	}
	if b := plain.Body.String(); strings.Contains(b, "PRIVATE KEY") || strings.Contains(strings.ToLower(b), r.secretHex()) {
		t.Fatalf("export without the flag carries the key or the secret:\n%s", b)
	}
	if cc := plain.Header().Get("Cache-Control"); cc != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", cc)
	}

	withKey := r.do(http.MethodPost, "/api/pairing/export", fromLoopback, `{"private_key":true}`)
	if withKey.Code != http.StatusOK || withKey.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("export with key: %d, Cache-Control %q", withKey.Code, withKey.Header().Get("Cache-Control"))
	}
	var doc struct {
		EEBus struct {
			Certificate struct{ Public, Private string } `yaml:"certificate"`
			Secret      string                           `yaml:"secret"`
		} `yaml:"eebus"`
	}
	if err := yaml.Unmarshal(withKey.Body.Bytes(), &doc); err != nil {
		t.Fatal(err)
	}
	pair, err := tls.X509KeyPair([]byte(doc.EEBus.Certificate.Public), []byte(doc.EEBus.Certificate.Private))
	if err != nil {
		t.Fatalf("export with key is no key pair: %v", err)
	}
	if ski, err := eebus.SKI(pair); err != nil || ski != r.id.SKI {
		t.Fatalf("exported SKI = %q (%v), want %s", ski, err, r.id.SKI)
	}
	if doc.EEBus.Secret != r.secretHex() {
		t.Errorf("secret = %q, want the store's", doc.EEBus.Secret)
	}
}

// Every POST route is go-bridgeui's SameOrigin (server.go:236-252):
// text/plain is 415, a cross-site request 403.
func TestMutatingRoutesAreSameOrigin(t *testing.T) {
	r := newRig(t, rigOpts{})
	for _, path := range postRoutes(t) {
		if rec := r.do(http.MethodPost, path, fromLoopback, `{}`, "Content-Type", "text/plain"); rec.Code != http.StatusUnsupportedMediaType {
			t.Errorf("%s text/plain: %d, want 415", path, rec.Code)
		}
		if rec := r.do(http.MethodPost, path, fromLoopback, `{}`, "Sec-Fetch-Site", "cross-site"); rec.Code != http.StatusForbidden {
			t.Errorf("%s cross-site: %d, want 403", path, rec.Code)
		}
	}
}

// Without WEB_USER the QR code, the QR text, every mutating route and
// the export answer 403 unless the request comes from loopback or the
// Ingress proxy; the page itself stays readable. With WEB_USER
// go-bridgeui's Basic auth covers the whole mux (server.go:95, :194-212 at v0.7.0).
func TestCredentialRoutesNeedAuth(t *testing.T) {
	r := newRig(t, rigOpts{})
	credential := append(postRoutes(t), "GET /api/pairing/qr.svg")
	for _, path := range downloadRoutes {
		credential = append(credential, "GET "+path)
	}
	call := func(route, from string, hdr ...string) int {
		method, path := http.MethodPost, route
		if m, p, ok := strings.Cut(route, " "); ok {
			method, path = m, p
		}
		return r.do(method, path, from, `{}`, hdr...).Code
	}
	for _, route := range credential {
		if code := call(route, fromLAN); code != http.StatusForbidden {
			t.Errorf("%s from the LAN without auth: %d, want 403", route, code)
		}
		if code := call(route, "172.30.32.3:50000"); code != http.StatusForbidden {
			t.Errorf("%s from another hassio address: %d, want 403", route, code)
		}
		for _, from := range []string{fromLoopback, "[::1]:50000", fromIngress} {
			if code := call(route, from); code == http.StatusForbidden || code == http.StatusUnauthorized {
				t.Errorf("%s from %s: %d, want it served", route, from, code)
			}
		}
	}
	var view stateView
	rec := r.do(http.MethodGet, "/api/pairing", fromLAN, "")
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &view) != nil {
		t.Fatalf("GET /api/pairing from the LAN: %d %s", rec.Code, rec.Body)
	}
	if !view.Locked || view.QRText != "" || view.SKI != r.id.SKI {
		t.Errorf("LAN view = locked %v, qr %q, ski %q; want locked, no QR, our SKI", view.Locked, view.QRText, view.SKI)
	}

	auth := newRig(t, rigOpts{user: "admin", password: "pw"})
	if code := auth.do(http.MethodPost, "/api/pairing/export", fromLAN, `{}`).Code; code != http.StatusUnauthorized {
		t.Errorf("export without credentials, WEB_USER set: %d, want 401", code)
	}
	for _, route := range credential {
		method, path, _ := strings.Cut(route, " ")
		if path == "" {
			method, path = http.MethodPost, route
		}
		req := httptest.NewRequest(method, path, strings.NewReader(`{}`))
		req.Host = "localhost"
		req.RemoteAddr = fromLAN
		req.Header.Set("Content-Type", "application/json")
		req.SetBasicAuth("admin", "pw")
		rec := httptest.NewRecorder()
		auth.srv.Handler().ServeHTTP(rec, req)
		if rec.Code == http.StatusForbidden || rec.Code == http.StatusUnauthorized {
			t.Errorf("%s from the LAN with Basic auth: %d, want it served", route, rec.Code)
		}
	}
}

// The secret is shown in the QR code of the pairing page only: never on
// the dashboard's API (notes/lpc-lpp-facts.md §6 SRIP-310/16).
func TestSecretStaysOnThePairingPage(t *testing.T) {
	r := newRig(t, rigOpts{})
	r.src.box = eebus.BoxState{Connected: true, SKI: strings.Repeat("ab", 20)}
	low, up := r.secretHex(), strings.ToUpper(r.secretHex())
	r.events = []diagreport.LogRecord{{Time: t0, Level: "INFO", Message: "web.test_event"}}
	if err := r.trace.Set(true, "web"); err != nil {
		t.Fatal(err)
	}
	r.trace.Message("recv", "peer", `{"data":1}`)
	zipped := r.do(http.MethodGet, "/api/commissioning/report.zip", fromLoopback, "")
	if zipped.Code != http.StatusOK {
		t.Fatalf("report.zip: %d", zipped.Code)
	}
	members := unzip(t, zipped.Body.Bytes())
	if members["report.json"] == "" || members["trace.jsonl"] == "" {
		t.Fatalf("report.zip has %d members, want report.json and trace.jsonl", len(members))
	}
	for name, b := range members {
		if strings.Contains(b, low) || strings.Contains(b, up) {
			t.Errorf("report.zip member %s carries the pairing secret", name)
		}
	}
	for _, path := range []string{"/api/status", "/api/snapshot", "/api/config", "/api/items", "/api/health", "/api/ui", "/i18n/en.json", "/api/commissioning"} {
		rec := r.do(http.MethodGet, path, fromLoopback, "")
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: %d", path, rec.Code)
		}
		if b := rec.Body.String(); strings.Contains(b, low) || strings.Contains(b, up) {
			t.Errorf("%s carries the pairing secret", path)
		}
	}
	// Positive control: the privileged pairing view carries it in the QR text.
	var view stateView
	if err := json.Unmarshal(r.do(http.MethodGet, "/api/pairing", fromLoopback, "").Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(view.QRText, "SPSEC:"+up) {
		t.Errorf("privileged QR text %q lacks SPSEC:<secret>", view.QRText)
	}
}

// unzip returns the members of a zip by name.
func unzip(t *testing.T, b []byte) map[string]string {
	t.Helper()
	z, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, f := range z.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(rc)
		_ = rc.Close()
		if err != nil {
			t.Fatal(err)
		}
		out[f.Name] = string(body)
	}
	return out
}

// The import writes only with the new SKI typed; it keeps backups and
// the trust store and asks for a restart.
func TestImportNeedsTheTypedSKI(t *testing.T) {
	r := newRig(t, rigOpts{})
	if err := r.mgr.Add(strings.Repeat("cd", 20), ""); err != nil {
		t.Fatal(err)
	}
	newCert, err := eebus.NewCertificate("go-eebus2mqtt", "EEBUS2MQTT_TEST")
	if err != nil {
		t.Fatal(err)
	}
	newSKI, err := eebus.SKI(newCert)
	if err != nil {
		t.Fatal(err)
	}
	certPEM, keyPEM, err := identity.EncodePEM(newCert)
	if err != nil {
		t.Fatal(err)
	}
	files := []string{r.cfg.CertPath(), r.cfg.KeyPath(), filepath.Join(r.cfg.DataDir, identity.MarkerFile), filepath.Join(r.cfg.DataDir, identity.TrustStoreFile)}
	read := func() [][]byte {
		out := make([][]byte, 0, len(files))
		for _, f := range files {
			b, err := os.ReadFile(f) // #nosec G304 -- test temp dir
			if err != nil {
				t.Fatal(err)
			}
			out = append(out, b)
		}
		return out
	}
	before := read()
	body := func(confirm string) string {
		b, _ := json.Marshal(importRequest{Certificate: string(certPEM), PrivateKey: string(keyPEM), ConfirmSKI: confirm})
		return string(b)
	}
	for _, confirm := range []string{"", r.id.SKI, strings.Repeat("0", 40)} {
		rec := r.do(http.MethodPost, "/api/pairing/import", fromLoopback, body(confirm))
		var ans importAnswer
		_ = json.Unmarshal(rec.Body.Bytes(), &ans)
		if rec.Code != http.StatusBadRequest || ans.NewSKI != newSKI || ans.OldSKI != r.id.SKI {
			t.Errorf("confirm %q: %d %+v, want 400 with old and new SKI", confirm, rec.Code, ans)
		}
		for i, b := range read() {
			if !bytes.Equal(b, before[i]) {
				t.Fatalf("confirm %q changed %s", confirm, files[i])
			}
		}
	}
	if r.restarts != 0 {
		t.Fatal("restart requested without an import")
	}

	rec := r.do(http.MethodPost, "/api/pairing/import", fromLoopback, body(groupSKI(strings.ToUpper(newSKI))))
	if rec.Code != http.StatusOK {
		t.Fatalf("import with the typed SKI: %d %s", rec.Code, rec.Body)
	}
	after := read()
	var marker struct{ SKI string }
	if err := json.Unmarshal(after[2], &marker); err != nil || marker.SKI != newSKI {
		t.Errorf("marker = %s, want SKI %s", after[2], newSKI)
	}
	if !bytes.Equal(after[3], before[3]) {
		t.Error("the trust store changed on import")
	}
	for _, f := range files[:2] {
		backups, _ := filepath.Glob(f + ".bak-*")
		if len(backups) != 1 {
			t.Errorf("backups of %s = %v, want one", f, backups)
			continue
		}
		old, _ := os.ReadFile(backups[0]) // #nosec G304 -- test temp dir
		if !bytes.Equal(old, before[slices.Index(files, f)]) {
			t.Errorf("backup %s is not the old file", backups[0])
		}
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		r.mu.Lock()
		n := r.restarts
		r.mu.Unlock()
		if n == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("restarts = %d, want 1", n)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// REMOTE_SKI is configuration and cannot be removed on the page.
func TestConfiguredSKIIsNotRemovable(t *testing.T) {
	ski := strings.Repeat("ef", 20)
	r := newRig(t, rigOpts{remoteSKI: ski})
	rec := r.do(http.MethodPost, "/api/pairing/remove", fromLoopback, `{"ski":"`+ski+`"}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("remove REMOTE_SKI: %d, want 400", rec.Code)
	}
	var view stateView
	_ = json.Unmarshal(r.do(http.MethodGet, "/api/pairing", fromLoopback, "").Body.Bytes(), &view)
	if len(view.Trusted) != 1 || view.Trusted[0].Removable || view.Trusted[0].Source != trust.SourceConfigured {
		t.Fatalf("trusted = %+v, want REMOTE_SKI, not removable", view.Trusted)
	}
}

// A second trusted box is allowed and flagged.
func TestMultipleBoxesWarn(t *testing.T) {
	r := newRig(t, rigOpts{})
	for i, ski := range []string{strings.Repeat("a1", 20), strings.Repeat("b2", 20)} {
		if rec := r.do(http.MethodPost, "/api/pairing/trust", fromLoopback, `{"ski":"`+groupSKI(ski)+`"}`); rec.Code != http.StatusOK {
			t.Fatalf("trust %s: %d %s", ski, rec.Code, rec.Body)
		}
		var view stateView
		_ = json.Unmarshal(r.do(http.MethodGet, "/api/pairing", fromLoopback, "").Body.Bytes(), &view)
		if len(view.Trusted) != i+1 || view.Multiple != (i > 0) {
			t.Fatalf("after %d boxes: trusted %d, multiple %v", i+1, len(view.Trusted), view.Multiple)
		}
	}
}

// The dashboard's entries are the controller's status, as the status
// topics publish it (coordinator/publish.go); Write classes its errors by
// go-bridgeui's (model.go:39-51).
func TestSnapshotPerUseCase(t *testing.T) {
	r := newRig(t, rigOpts{})
	stored := 4200.0
	test := 3000.0
	r.src.lpc = cs.Status{
		Kind: cs.LPC, State: cs.Limited, Effective: cs.Effective{Active: true, Value: 6000},
		Stored: cs.Limit{Value: 6000, Active: true}, Until: t0.Add(time.Hour), Failsafe: &stored,
		Duration: 2 * time.Hour, Heartbeat: t0.Add(-time.Second), LastVerdict: &cs.Verdict{Accept: true},
		TestLimit: &test,
	}
	r.src.lpp = cs.Status{Kind: cs.LPP, State: cs.Failsafe, LastVerdict: &cs.Verdict{Reason: "negative"}}
	r.src.box = eebus.BoxState{Connected: true, SKI: strings.Repeat("ab", 20)}
	a := &adapter{d: &Deps{Cfg: r.cfg, Source: r.src, Trust: r.mgr, Now: func() time.Time { return t0 }, Logger: slog.New(slog.DiscardHandler)}}
	snap := a.Snapshot()
	got := map[string]bridgeui.Entry{}
	for _, e := range snap.Devices[0].Entries {
		got[e.Key] = e
	}
	want := map[string]any{
		"lpc_state": "limited", "lpc_effective_limit": 6000.0, "lpc_limit": 6000.0, "lpc_limit_active": true,
		"lpc_limit_until": "2026-12-21T13:00:00Z", "lpc_failsafe_limit": 4200.0, "lpc_nominal_max": 30000.0,
		"lpc_last_verdict": "ack", "lpp_state": "failsafe", "lpp_effective_limit": 0.0, "lpp_nominal_max": 10000.0,
		"lpp_last_verdict": "nack: negative", "lpp_limit_until": "",
		"cs_connected": true, "cs_heartbeat_ok": true, "cs_heartbeat_last": "2026-12-21T11:59:59Z",
		"cs_failsafe_duration_minimum": 7200.0, "cs_test_limit_active": true, "cs_test_limit": 3000.0, "cs_test_limit_lpp": 0.0,
		"cs_paired": false,
	}
	for k, v := range want {
		if e, ok := got[k]; !ok || e.Value != v {
			t.Errorf("%s = %#v (present %v), want %#v", k, e.Value, ok, v)
		}
	}
	if _, ok := got["lpp_failsafe_limit"]; ok {
		t.Error("lpp_failsafe_limit shown without a failsafe value (internal/coordinator/publish.go)")
	}
	if got["lpc_state"].Tone != "warn" || got["lpp_state"].Tone != "err" {
		t.Errorf("state tones = %q / %q", got["lpc_state"].Tone, got["lpp_state"].Tone)
	}
	if e := got["lpp_state"]; e.Text != "com.state_failsafe" {
		t.Errorf("state text = %q, want the i18n key of the state", e.Text)
	}
	tiles := map[string]string{}
	for _, tile := range a.Health().Tiles {
		tiles[tile.Label] = tile.Text
	}
	if tiles["health.lpc"] != "com.state_limited" || tiles["health.lpp"] != "com.state_failsafe" {
		t.Errorf("state tiles = %q / %q, want the i18n keys of the states", tiles["health.lpc"], tiles["health.lpp"])
	}
	if h := a.Health(); h.Status != "ok" {
		t.Errorf("health with box and heartbeat = %q, want ok", h.Status)
	}

	ctx := context.Background()
	if err := a.Write(ctx, "", "cs_trace", "true"); !errors.Is(err, bridgeui.ErrNotWritable) {
		t.Errorf("write cs_trace: %v, want ErrNotWritable", err)
	}
	if err := a.Write(ctx, "", "nope", "1"); !errors.Is(err, bridgeui.ErrNotWritable) {
		t.Errorf("write unknown: %v, want ErrNotWritable", err)
	}
	if err := a.Write(ctx, "", itemTestLimit, "-1"); !errors.Is(err, bridgeui.ErrInvalidValue) {
		t.Errorf("write negative: %v, want ErrInvalidValue", err)
	}
	if err := a.Write(ctx, "", itemTestLimitLPP, "2500"); err != nil || r.src.setKind != cs.LPP || r.src.setW != 2500 || r.src.setTTL != 15*time.Minute {
		t.Errorf("write LPP 2500: %v, set %v %v %v", err, r.src.setKind, r.src.setW, r.src.setTTL)
	}
	if err := a.Write(ctx, "", itemTestLimit, "0"); err != nil || !slices.Equal(r.src.cleared, []cs.Kind{cs.LPC}) {
		t.Errorf("write 0: %v, cleared %v", err, r.src.cleared)
	}
	r.src.refuseSet = true
	if err := a.Write(ctx, "", itemTestLimit, "100"); !errors.Is(err, bridgeui.ErrInvalidValue) {
		t.Errorf("refused test limit: %v, want ErrInvalidValue", err)
	}
	keys := map[string]bool{}
	for _, it := range a.Items() {
		keys[it.Key] = true
		if _, ok := got[it.Key]; !ok {
			t.Errorf("item %s has no entry to read its value from", it.Key)
		}
	}
	if !keys[itemTestLimit] || !keys[itemTestLimitLPP] {
		t.Errorf("items = %v", keys)
	}
}

var (
	inlineScript  = regexp.MustCompile(`(?is)<script\b([^>]*)>(.*?)</script>`)
	inlineHandler = regexp.MustCompile(`(?i)\son[a-z]+\s*=`)
	absoluteURL   = regexp.MustCompile(`(?i)\b(?:href|src|action)\s*=\s*["']/`)
)

// The CSP is default-src 'self' (go-bridgeui: server.go:295): no inline
// script, no inline handler; relative URLs only, for Ingress (server.go:29-33).
func TestPagesHaveNoInlineScript(t *testing.T) {
	err := fs.WalkDir(assetsFS, "assets", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".html") {
			return err
		}
		b, err := assetsFS.ReadFile(path)
		if err != nil {
			return err
		}
		for _, m := range inlineScript.FindAllSubmatch(b, -1) {
			if !bytes.Contains(m[1], []byte("src=")) || len(bytes.TrimSpace(m[2])) > 0 {
				t.Errorf("%s: inline script %q", path, m[0])
			}
		}
		if m := inlineHandler.Find(b); m != nil {
			t.Errorf("%s: inline handler %q", path, m)
		}
		if m := absoluteURL.Find(b); m != nil {
			t.Errorf("%s: absolute URL %q breaks Ingress", path, m)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// The pages are served, and the pairing link is in the layout.
func TestPairingPageIsServed(t *testing.T) {
	r := newRig(t, rigOpts{})
	for _, p := range []string{"/pairing.html", "/pairing.js", "/commissioning.html", "/commissioning.js", "/page.js", "/page.css", "/app.css", "/theme.js"} {
		if rec := r.do(http.MethodGet, p, fromLAN, ""); rec.Code != http.StatusOK || rec.Header().Get("ETag") == "" {
			t.Errorf("GET %s: %d, ETag %q", p, rec.Code, rec.Header().Get("ETag"))
		}
	}
	if !strings.Contains(r.do(http.MethodGet, "/api/ui", fromLAN, "").Body.String(), `"href":"pairing.html"`) {
		t.Error("the layout does not link the pairing page")
	}
}

// go-bridgeui's app.css has no colours without the mode theme.js sets: a page
// that does not load it, in the head and without defer, is black on black in
// dark mode. A colour of our own would not follow the theme.
func TestPagesFollowTheTheme(t *testing.T) {
	pages, err := fs.Glob(assetsFS, "assets/*.html")
	if err != nil || len(pages) != 2 {
		t.Fatalf("pages = %v, %v, want two", pages, err)
	}
	for _, page := range pages {
		b, err := assetsFS.ReadFile(page)
		if err != nil {
			t.Fatal(err)
		}
		head, _, _ := strings.Cut(string(b), "</head>")
		for _, tag := range []string{`<link rel="stylesheet" href="app.css" />`, `<script src="theme.js"></script>`} {
			if !strings.Contains(head, tag) {
				t.Errorf("%s: the head lacks %s", page, tag)
			}
		}
		if bytes.Contains(b, []byte("style=")) {
			t.Errorf("%s has an inline style", page)
		}
	}
	css, err := assetsFS.ReadFile("assets/page.css")
	if err != nil {
		t.Fatal(err)
	}
	rules := regexp.MustCompile(`(?s)/\*.*?\*/`).ReplaceAllString(string(css), "")
	if c := regexp.MustCompile(`:[^;{}]*(#[0-9a-fA-F]{3,8}\b|\b(?:rgba?|hsla?)\(|\b(?:white|black)\b)`).FindString(rules); c != "" {
		t.Errorf("page.css hard-codes a colour (%q); use a token of app.css", c)
	}
}

// The QR code is a well-formed SVG, one unit per module, quiet zone
// included.
func TestQRIsSVG(t *testing.T) {
	r := newRig(t, rigOpts{})
	rec := r.do(http.MethodGet, "/api/pairing/qr.svg", fromLoopback, "")
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "image/svg+xml" || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("qr.svg: %d %q %q", rec.Code, rec.Header().Get("Content-Type"), rec.Header().Get("Cache-Control"))
	}
	var svg struct {
		XMLName xml.Name `xml:"svg"`
		ViewBox string   `xml:"viewBox,attr"`
		Path    struct {
			D string `xml:"d,attr"`
		} `xml:"path"`
	}
	if err := xml.Unmarshal(rec.Body.Bytes(), &svg); err != nil {
		t.Fatalf("not XML: %v", err)
	}
	if !strings.HasPrefix(svg.ViewBox, "0 0 ") || strings.Count(svg.Path.D, "z") < 100 {
		t.Errorf("svg viewBox %q, %d modules", svg.ViewBox, strings.Count(svg.Path.D, "z"))
	}
}

// Both bundles carry the same keys, and every label the adapter names.
func TestTranslations(t *testing.T) {
	tr, err := bridgeui.LoadTranslations(i18nFS, "i18n")
	if err != nil {
		t.Fatal(err)
	}
	for k := range tr["en"] {
		if _, ok := tr["de"][k]; !ok {
			t.Errorf("de lacks %s", k)
		}
	}
	for k := range tr["de"] {
		if _, ok := tr["en"][k]; !ok {
			t.Errorf("en lacks %s", k)
		}
	}
	pageKey := regexp.MustCompile(`data-i18n="([^"]*)"`)
	pages, err := fs.Glob(assetsFS, "assets/*.html")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(pages, "assets/commissioning.html") {
		t.Fatalf("pages = %v, want the commissioning page among them", pages)
	}
	for _, page := range pages {
		b, err := assetsFS.ReadFile(page)
		if err != nil {
			t.Fatal(err)
		}
		keys := pageKey.FindAllSubmatch(b, -1)
		if len(keys) == 0 {
			t.Errorf("%s names no label", page)
		}
		for _, m := range keys {
			for _, lang := range []string{"en", "de"} {
				if _, ok := tr[lang][string(m[1])]; !ok {
					t.Errorf("%s: %s lacks %s", page, lang, m[1])
				}
			}
		}
	}
	r := newRig(t, rigOpts{})
	a := &adapter{d: &Deps{Cfg: r.cfg, Source: r.src, Trust: r.mgr, Now: func() time.Time { return t0 }}}
	one := 1.0
	r.src.lpc.Failsafe, r.src.lpc.LastVerdict = &one, &cs.Verdict{Accept: true}
	r.src.lpp.Failsafe, r.src.lpp.LastVerdict = &one, &cs.Verdict{Accept: true}
	names := make([]string, 0, 64)
	for _, e := range a.Snapshot().Devices[0].Entries {
		names = append(names, e.Name)
	}
	for _, it := range a.Items() {
		names = append(names, it.Name)
	}
	for _, tl := range append(a.Health().Tiles, a.Config()...) {
		names = append(names, tl.Label)
	}
	for _, n := range names {
		if _, ok := tr["en"][n]; !ok {
			t.Errorf("no label for %s", n)
		}
	}
}
