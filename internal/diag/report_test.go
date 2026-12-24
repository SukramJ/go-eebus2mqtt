// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package diag

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/SukramJ/go-bridgeui/diagreport"

	"github.com/SukramJ/go-eebus2mqtt/internal/config"
	"github.com/SukramJ/go-eebus2mqtt/internal/eebus"
	"github.com/SukramJ/go-eebus2mqtt/internal/identity"
	"github.com/SukramJ/go-eebus2mqtt/internal/trace"
	"github.com/SukramJ/go-eebus2mqtt/internal/trust"
)

// reportRig holds the real collaborators of a report in a temp data
// directory.
type reportRig struct {
	cfg   *config.Config
	store *trust.Store
	rec   *trace.Recorder
	opts  ReportOptions
}

func newReportRig(t *testing.T, traceSize int64) *reportRig {
	t.Helper()
	dir := t.TempDir()
	cfg := &config.Config{DataDir: dir, MQTTServer: "broker"}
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
	rec := trace.Open(trace.Options{Dir: dir, MaxSize: traceSize, Withhold: eebus.Withhold(store.Secret())})
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = rec.Close(ctx)
	})
	return &reportRig{cfg: cfg, store: store, rec: rec, opts: ReportOptions{
		Inputs: Inputs{Source: fakeSource{}, Trace: rec},
		Cfg:    cfg, Identity: id, TraceFile: rec,
		Trust: trust.NewManager(store, "", "", slog.New(slog.DiscardHandler)),
		Now:   time.Now,
	}}
}

func (r *reportRig) on(t *testing.T) {
	t.Helper()
	if err := r.rec.Set(true, trace.SourceWeb); err != nil {
		t.Fatal(err)
	}
}

func (r *reportRig) flush(t *testing.T) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := r.rec.Flush(ctx); err != nil {
		t.Fatal(err)
	}
}

// members writes the report and returns the zip's members by name.
func (r *reportRig) members(t *testing.T) map[string]string {
	t.Helper()
	var buf bytes.Buffer
	if err := WriteReport(&buf, r.opts); err != nil {
		t.Fatal(err)
	}
	z, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, f := range z.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(rc)
		_ = rc.Close()
		if err != nil {
			t.Fatal(err)
		}
		out[f.Name] = string(b)
	}
	return out
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path) // #nosec G304 -- test temp dir
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestReport_NoSecret(t *testing.T) {
	const (
		mqttPW  = "sentinel-mqtt-5q8w"
		webPW   = "sentinel-web-7r2e"
		mqttUsr = "sentinel-login-3k9d"
		webUsr  = "sentinel-webuser-6m1z"
		logPW   = "sentinel-logged-4h0c"
		pin     = "83610247"
	)
	r := newReportRig(t, 0)
	r.cfg.MQTTPassword, r.cfg.WebPassword, r.cfg.MQTTLogin, r.cfg.WebUser = mqttPW, webPW, mqttUsr, webUsr
	low := hex.EncodeToString(r.store.Secret())
	up := strings.ToUpper(low)

	key := readFile(t, r.cfg.KeyPath())
	backup := r.cfg.KeyPath() + ".bak-20261221T120000Z"
	if err := os.WriteFile(backup, []byte(key), 0o600); err != nil {
		t.Fatal(err)
	}
	var body strings.Builder
	for line := range strings.Lines(key) {
		if !strings.HasPrefix(line, "-----") {
			body.WriteString(strings.TrimSpace(line))
		}
	}
	if body.Len() < 40 {
		t.Fatal("the key file holds no base64 body")
	}
	keyStart := body.String()[:40]

	// The capture as the daemon's logger wraps it.
	capture := diagreport.NewCapture(slog.DiscardHandler, diagreport.CaptureOptions{Redactor: diagreport.NewRedactor()})
	logged := "password=" + logPW
	slog.New(capture).Info(logged)
	r.opts.Events = capture.Records

	pinMessage := `{"connectionPinInput":[{"pin":"` + pin + `"}]}`
	secretMessage := `{"data":"` + up + `"}`
	r.on(t)
	r.rec.Message("recv", "peer", pinMessage)
	r.rec.Message("recv", "peer", secretMessage)

	// The scan looks for every sentinel in the form a line of the key or the
	// whole of it would have.
	joined := func(s string) string { return strings.NewReplacer("\n", "", `\n`, "", "\r", "").Replace(s) }
	sentinels := map[string]func(string) bool{}
	for name, v := range map[string]string{
		"MQTT password": mqttPW, "web password": webPW, "MQTT login": mqttUsr, "web user": webUsr,
		"logged password": logPW, "PIN": pin, "secret, lower hex": low, "secret, upper hex": up,
		"PEM private key mark": "PRIVATE KEY",
	} {
		sentinels[name] = func(s string) bool { return strings.Contains(s, v) }
	}
	sentinels["private key body"] = func(s string) bool { return strings.Contains(joined(s), keyStart) }

	// Positive control: the same scan finds each in the raw inputs.
	cfgRaw, err := json.Marshal(r.cfg)
	if err != nil {
		t.Fatal(err)
	}
	raw := strings.Join([]string{
		string(cfgRaw), logged, pinMessage, secretMessage, readFile(t, r.store.Path()),
		readFile(t, r.cfg.KeyPath()), readFile(t, backup),
	}, "\x00")
	for name, found := range sentinels {
		if !found(raw) {
			t.Fatalf("the scan does not find the %s in the raw inputs", name)
		}
	}

	members := r.members(t)
	if !strings.Contains(members["report.json"], `"events"`) || !strings.Contains(members["report.json"], "password=") ||
		strings.Count(members["trace.jsonl"], `"redacted"`) != 2 {
		t.Fatal("the report lacks the logged record or the two withheld trace records")
	}
	for member, content := range members {
		for name, found := range sentinels {
			if found(content) {
				t.Errorf("%s carries the %s", member, name)
			}
		}
	}
}

func TestReport_Members(t *testing.T) {
	r := newReportRig(t, 1024)
	traceFile := func() any {
		t.Helper()
		var doc map[string]any
		if err := json.Unmarshal([]byte(r.members(t)["report.json"]), &doc); err != nil {
			t.Fatal(err)
		}
		v, ok := doc["trace_file"]
		if !ok {
			t.Fatal("report.json does not say whether there is a trace")
		}
		return v
	}
	if _, ok := r.members(t)["trace.jsonl"]; ok || traceFile() != nil {
		t.Errorf("without a trace: member %v, trace_file %v", ok, traceFile())
	}

	r.on(t)
	for _, mark := range []string{"first-mark", "second-mark", "third-mark"} {
		r.rec.Message("recv", "peer", `{"data":"`+mark+strings.Repeat(".", 700)+`"}`)
		r.flush(t)
	}
	dir := filepath.Join(r.cfg.DataDir, "trace")
	renamed, err := filepath.Glob(filepath.Join(dir, "trace-*.jsonl"))
	if err != nil || len(renamed) < 2 {
		t.Fatalf("renamed trace files = %v (%v), want two", renamed, err)
	}
	got := r.members(t)["trace.jsonl"]
	if want := readFile(t, filepath.Join(dir, "trace.jsonl")); got != want {
		t.Errorf("trace.jsonl is not the current file:\n%s", got)
	}
	if !strings.Contains(got, "third-mark") || strings.Contains(got, "first-mark") {
		t.Error("trace.jsonl is not the newest file")
	}
	info, _ := traceFile().(map[string]any)
	if info["name"] != "trace.jsonl" || info["bytes"] != float64(len(got)) {
		t.Errorf("trace_file = %v, want the current file and %d bytes", info, len(got))
	}
}

func TestInstall(t *testing.T) {
	for name, c := range map[string]struct {
		token, file, want string
	}{
		"supervisor": {token: "x", file: "/.dockerenv", want: "addon"},
		"docker":     {file: "/.dockerenv", want: "container"},
		"podman":     {file: "/run/.containerenv", want: "container"},
		"neither":    {want: "binary"},
	} {
		getenv := func(k string) string {
			if k == "SUPERVISOR_TOKEN" {
				return c.token
			}
			return ""
		}
		if got := install(getenv, func(p string) bool { return p == c.file }); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}

// Only whether SUPERVISOR_TOKEN is set is read, never its value.
func TestReport_SupervisorTokenNeverWritten(t *testing.T) {
	const token = "sentinel-supervisor-9t4b"
	t.Setenv("SUPERVISOR_TOKEN", token)
	body := newReportRig(t, 0).members(t)["report.json"]
	if !strings.Contains(body, `"install": "addon"`) {
		t.Error("report.json does not state the add-on installation")
	}
	if strings.Contains(body, token) {
		t.Error("report.json carries the supervisor token")
	}
}
