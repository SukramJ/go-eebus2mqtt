// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package web

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SukramJ/go-bridgeui"
	"github.com/SukramJ/go-bridgeui/diagreport"

	"github.com/SukramJ/go-eebus2mqtt/internal/cs"
	"github.com/SukramJ/go-eebus2mqtt/internal/diag"
	"github.com/SukramJ/go-eebus2mqtt/internal/eebus"
	"github.com/SukramJ/go-eebus2mqtt/internal/failsafe"
	"github.com/SukramJ/go-eebus2mqtt/internal/hass"
	"github.com/SukramJ/go-eebus2mqtt/internal/limitlog"
)

// flush waits for the rows appended to the rig's limitation log.
func (r *rig) flush() {
	r.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := r.limits.Flush(ctx); err != nil {
		r.t.Fatal(err)
	}
}

// traceOn switches the trace on over the page's route and records texts.
func (r *rig) traceOn(texts ...string) {
	r.t.Helper()
	if rec := r.do(http.MethodPost, "/api/commissioning/trace", fromLoopback, `{"on":true}`); rec.Code != http.StatusOK {
		r.t.Fatalf("trace on: %d %s", rec.Code, rec.Body)
	}
	for _, s := range texts {
		r.trace.Message("recv", "peer", s)
	}
}

func TestCommissioningView(t *testing.T) {
	r := newRig(t, rigOpts{})
	failsafeW, testW := 4200.0, 3000.0
	beat := t0.Add(-time.Second)
	r.src.lpc = cs.Status{
		Kind: cs.LPC, State: cs.Limited, Since: t0.Add(-time.Minute), Effective: cs.Effective{Active: true, Value: 6000},
		Stored: cs.Limit{Value: 6000, Active: true}, StoredAt: t0.Add(-time.Minute), Until: t0.Add(time.Hour),
		Failsafe: &failsafeW, TestLimit: &testW, Duration: 2 * time.Hour, Heartbeat: beat,
	}
	r.src.lpp = cs.Status{Kind: cs.LPP, State: cs.Init, Since: t0}
	r.src.box = eebus.BoxState{
		Connected: true, SKI: strings.Repeat("ab", 20), Brand: "Box", Model: "M1", Serial: "S1", ShipID: "ship-1",
		UseCases: []string{"limitationOfPowerConsumption"},
	}
	if err := r.mgr.Add(r.src.box.SKI, ""); err != nil {
		t.Fatal(err)
	}
	seconds := int64(7200)
	if err := failsafe.NewStore(r.cfg.DataDir).Save(failsafe.Written{DurationMinimum: &seconds, Updated: t0}); err != nil {
		t.Fatal(err)
	}
	// Twelve verdicts, a change of the limit after each.
	for i := 1; i <= 12; i++ {
		w := float64(i)
		at := t0.Add(time.Duration(i-20) * time.Second)
		r.limits.Append(limitlog.Record{Time: at, UseCase: "lpc", Kind: limitlog.KindAck, Value: &w, StateAfter: "limited", BoxSKI: r.src.box.SKI})
		r.limits.Append(limitlog.Record{Time: at, UseCase: "lpc", Kind: limitlog.KindLimit, Value: &w, StateAfter: "limited"})
	}
	r.flush()
	r.events = []diagreport.LogRecord{{Time: t0, Level: "INFO", Message: "web.test_event"}}
	r.traceOn(`{"data":1}`)

	rec := r.do(http.MethodGet, "/api/commissioning", fromLoopback, "")
	if rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("view: %d, Cache-Control %q", rec.Code, rec.Header().Get("Cache-Control"))
	}
	var got map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	at := func(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }
	want := map[string]any{
		"now": at(t0), "locked": false, "paired": true,
		"box": map[string]any{
			"connected": true, "ski": r.src.box.SKI, "brand": "Box", "model": "M1", "serial": "S1", "ship_id": "ship-1",
			"use_cases": []any{"limitationOfPowerConsumption"},
		},
		"heartbeat": map[string]any{"last": at(beat), "ok": true},
		"use_cases": []any{
			map[string]any{
				"kind": "lpc", "state": "limited", "since": at(t0.Add(-time.Minute)), "effective_w": 6000.0,
				"stored":     map[string]any{"value_w": 6000.0, "active": true, "until": at(t0.Add(time.Hour))},
				"failsafe_w": 4200.0, "test_limit_w": 3000.0,
			},
			map[string]any{
				"kind": "lpp", "state": "init", "since": at(t0), "effective_w": nil,
				"stored": nil, "failsafe_w": nil, "test_limit_w": nil,
			},
		},
		"failsafe": map[string]any{"duration_s": 7200.0, "written_by_box": []any{"duration"}, "updated": at(t0)},
		"limitlog": map[string]any{"ok": true, "lost": 0.0, "since": at(t0)},
	}
	for k, v := range want {
		if !reflect.DeepEqual(got[k], v) {
			t.Errorf("%s = %#v, want %#v", k, got[k], v)
		}
	}
	verdicts, _ := got["verdicts"].([]any)
	if len(verdicts) != 10 {
		t.Fatalf("verdicts = %d, want the newest ten", len(verdicts))
	}
	for i, v := range verdicts {
		m, _ := v.(map[string]any)
		if m["kind"] != "ack" || m["value_w"] != float64(12-i) || m["use_case"] != "lpc" ||
			m["state"] != "limited" || m["box_ski"] != r.src.box.SKI || m["time"] != at(t0.Add(time.Duration(-8-i)*time.Second)) {
			t.Errorf("verdict %d = %v, want the ack of %d W", i, m, 12-i)
		}
	}
	tr, _ := got["trace"].(map[string]any)
	if tr["on"] != true || tr["source"] != "web" || tr["until"] == nil || tr["dropped"] != 0.0 {
		t.Errorf("trace = %v", tr)
	}
	if _, ok := tr["bytes"].(float64); !ok {
		t.Errorf("trace lacks bytes: %v", tr)
	}
	events, _ := got["events"].([]any)
	if len(events) != 1 || r.eventsN != 200 {
		t.Errorf("events = %v (asked for %d), want the record, of 200", events, r.eventsN)
	}

	lan := r.do(http.MethodGet, "/api/commissioning", fromLAN, "")
	var locked map[string]any
	if err := json.Unmarshal(lan.Body.Bytes(), &locked); err != nil {
		t.Fatal(err)
	}
	if _, ok := locked["events"]; ok || locked["locked"] != true {
		t.Errorf("LAN view: locked %v, events present %v; want locked without events", locked["locked"], ok)
	}
}

// slug is a reason as commissioning.js makes it the end of a label.
func slug(reason string) string { return strings.ReplaceAll(reason, " ", "_") }

// Every label the scripts and the commissioning page name, composed ones
// included, is in both bundles.
func TestCommissioningLabels(t *testing.T) {
	keys := map[string]bool{}
	for file, re := range map[string]*regexp.Regexp{
		"assets/commissioning.js":   regexp.MustCompile(`"(com\.[a-z0-9_]*)"`),
		"assets/pairing.js":         regexp.MustCompile(`"((?:pair|source)\.[a-z0-9_]*)"`),
		"assets/page.js":            regexp.MustCompile(`"(page\.[a-z0-9_]*)"`),
		"assets/commissioning.html": regexp.MustCompile(`data-i18n="([^"]*)"`),
	} {
		b, err := assetsFS.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		found := re.FindAllSubmatch(b, -1)
		if len(found) == 0 {
			t.Fatalf("%s names no label", file)
		}
		for _, m := range found {
			keys[string(m[1])] = true
		}
	}
	// A key ending in "_" is the prefix of a composed one.
	composed := map[string][]string{
		"com.state_": hass.States(),
		"com.reason_": {
			slug(cs.ReasonInvalidLimit), slug(cs.ReasonNoNominalMax), slug(cs.ReasonNoPrecedingHeartbeat),
			slug(cs.ReasonNotControlled), slug(cs.ReasonInvalidConfig),
		},
		"com.kind_": {limitlog.KindAck, limitlog.KindNack, limitlog.KindConfigAck, limitlog.KindConfigNack},
	}
	for k := range keys {
		if k == "source." { // its ends are the labels of the dashboard's table
			delete(keys, k)
			continue
		}
		if !strings.HasSuffix(k, "_") {
			continue
		}
		if _, ok := composed[k]; !ok {
			t.Errorf("the page composes %s<...>, which this test does not know", k)
		}
		delete(keys, k)
	}
	for prefix, ends := range composed {
		for _, end := range ends {
			keys[prefix+end] = true
		}
	}
	tr, err := bridgeui.LoadTranslations(i18nFS, "i18n")
	if err != nil {
		t.Fatal(err)
	}
	for k := range keys {
		for _, lang := range []string{"en", "de"} {
			if _, ok := tr[lang][k]; !ok {
				t.Errorf("%s lacks %s", lang, k)
			}
		}
	}
}

// The route hands on what the page showed and tells a value that is in force
// from one that is also saved.
func TestFailsafeResetRoute(t *testing.T) {
	const path = "/api/commissioning/failsafe/reset"
	seen := t0.Add(-time.Hour + 123456789*time.Nanosecond)
	body := `{"updated":"` + seen.Format(time.RFC3339Nano) + `"}`
	for _, tc := range []struct {
		name string
		err  error
		code int
		want string
	}{
		{"done", nil, http.StatusOK, `{"ok":true}`},
		{"not saved", fmt.Errorf("%w: %w", eebus.ErrFailsafeNotSaved, errors.New("disk full")), http.StatusOK, `disk full`},
		{"the box was faster", eebus.ErrFailsafeChanged, http.StatusConflict, `failsafe values have changed`},
		{"failed", errors.New("no feature"), http.StatusInternalServerError, `no feature`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var got []time.Time
			r := newRig(t, rigOpts{resetFailsafe: func(ctx context.Context, at time.Time) error {
				if _, ok := ctx.Deadline(); !ok {
					t.Error("the wait for the disk has no end")
				}
				got = append(got, at)
				return tc.err
			}})
			if rec := r.do(http.MethodPost, path, fromLAN, body); rec.Code != http.StatusForbidden || len(got) != 0 {
				t.Errorf("from the network without a password: %d, %d calls; want 403 and none", rec.Code, len(got))
			}
			rec := r.do(http.MethodPost, path, fromLoopback, body)
			if rec.Code != tc.code || !strings.Contains(rec.Body.String(), tc.want) {
				t.Errorf("%d %s, want %d with %s", rec.Code, rec.Body, tc.code, tc.want)
			}
			if len(got) != 1 || !got[0].Equal(seen) {
				t.Errorf("called with %v, want once with %v", got, seen)
			}
		})
	}
	r := newRig(t, rigOpts{})
	if code := r.do(http.MethodPost, path, fromLoopback, `{}`).Code; code != http.StatusServiceUnavailable {
		t.Errorf("without a controller: %d, want 503", code)
	}
	if code := r.do(http.MethodPost, path, fromLoopback, `{"updated":"yesterday"}`).Code; code != http.StatusBadRequest {
		t.Errorf("no time: %d, want 400", code)
	}
}

// Values that are in force but not on the disk are shown as such, with the
// source they have now.
func TestCommissioningView_FailsafeNotSaved(t *testing.T) {
	r := newRig(t, rigOpts{written: func() (failsafe.Written, error) {
		return failsafe.Written{Updated: t0}, errors.New("disk full")
	}})
	var got struct {
		Failsafe diag.Failsafe `json:"failsafe"`
	}
	if err := json.Unmarshal(r.do(http.MethodGet, "/api/commissioning", fromLoopback, "").Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if f := got.Failsafe; f.NotSaved != "disk full" || len(f.WrittenByBox) != 0 || !f.Updated.Equal(t0) {
		t.Errorf("failsafe = %+v, want nothing written by the box, not saved", f)
	}
}

func TestTraceSwitchRoute(t *testing.T) {
	r := newRig(t, rigOpts{})
	post := func(r *rig, body string) int {
		return r.do(http.MethodPost, "/api/commissioning/trace", fromLoopback, body).Code
	}
	if code := post(r, `{"on":true}`); code != http.StatusOK {
		t.Fatalf("on: %d", code)
	}
	if s := r.trace.State(); !s.On || s.Source != "web" {
		t.Errorf("after on: %+v, want on by web", s)
	}
	if code := post(r, `{}`); code != http.StatusBadRequest {
		t.Errorf("{}: %d, want 400", code)
	}
	if !r.trace.State().On {
		t.Error("{} switched the trace off")
	}
	if code := post(r, `{"on":false}`); code != http.StatusOK {
		t.Fatalf("off: %d", code)
	}
	if s := r.trace.State(); s.On || s.Source != "web" {
		t.Errorf("after off: %+v, want off by web", s)
	}
	// the switch counts although its state cannot be written
	if err := os.Remove(filepath.Join(r.cfg.DataDir, "trace", "state.json")); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(r.cfg.DataDir, "trace", "state.json", "in the way"), 0o700); err != nil {
		t.Fatal(err)
	}
	if code := post(r, `{"on":true}`); code != http.StatusOK || !r.trace.State().On {
		t.Errorf("on, state not writable: %d, on %t, want 200 and on", code, r.trace.State().On)
	}
	if code := post(newRig(t, rigOpts{noTrace: true}), `{"on":true}`); code != http.StatusServiceUnavailable {
		t.Errorf("without a trace: %d, want 503", code)
	}
}

// A download whose source fails midway is cut off: the client must not take
// a part for the whole.
func TestDownloadAbortsOnFailingSource(t *testing.T) {
	r := newRig(t, rigOpts{report: func(w io.Writer) error {
		if _, err := w.Write(make([]byte, 100<<10)); err != nil {
			return err
		}
		return errors.New("source failed")
	}})
	srv := httptest.NewServer(r.srv.Handler())
	defer srv.Close()
	res, err := srv.Client().Get(srv.URL + "/api/commissioning/report.zip")
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("status %d, want the download started", res.StatusCode)
	}
	if n, err := io.Copy(io.Discard, res.Body); err == nil {
		t.Errorf("body of %d bytes read to its end without error", n)
	}
}

// slowFile delays each write while slow is set.
type slowFile struct {
	*os.File
	slow *atomic.Bool
}

func (f slowFile) Write(p []byte) (int, error) {
	if f.slow.Load() {
		time.Sleep(300 * time.Millisecond)
	}
	return f.File.Write(p)
}

// twoMonths appends a row in November and one in December 2026.
func (r *rig) twoMonths() {
	r.t.Helper()
	for i, at := range []time.Time{time.Date(2026, 11, 10, 8, 0, 0, 0, time.UTC), t0.Add(-time.Hour)} {
		w := float64(1100 + i)
		r.limits.Append(limitlog.Record{Time: at, UseCase: "lpc", Kind: limitlog.KindLimit, Value: &w})
	}
	r.flush()
}

// dataLines are the stored rows of a month file, without its header.
func (r *rig) dataLines(month string) string {
	r.t.Helper()
	b, err := os.ReadFile(filepath.Join(r.cfg.DataDir, "limitlog", "limits-"+month+".csv")) // #nosec G304 -- test temp dir
	if err != nil {
		r.t.Fatal(err)
	}
	_, rows, _ := strings.Cut(string(b), "\n")
	return rows
}

func TestLimitLogDownloadMatchesLog(t *testing.T) {
	var slow atomic.Bool
	r := newRig(t, rigOpts{openRows: func(path string) (limitlog.File, error) {
		f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600) // #nosec G304 -- test temp dir
		if err != nil {
			return nil, err
		}
		return slowFile{File: f, slow: &slow}, nil
	}})
	r.twoMonths()
	slow.Store(true)
	queued := 1234.0
	r.limits.Append(limitlog.Record{Time: t0, UseCase: "lpc", Kind: limitlog.KindLimit, Value: &queued})

	rec := r.do(http.MethodGet, "/api/commissioning/limitlog.csv", fromLoopback, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("limitlog.csv: %d %s", rec.Code, rec.Body)
	}
	body := rec.Body.String()
	if !strings.Contains(body, ",1234,") {
		t.Errorf("the queued row is missing:\n%s", body)
	}
	r.flush()
	if want := limitlog.Header + "\n" + r.dataLines("2026-11") + r.dataLines("2026-12"); body != want {
		t.Errorf("body =\n%s\nwant\n%s", body, want)
	}
}

func TestLimitLogDownloadRange(t *testing.T) {
	r := newRig(t, rigOpts{})
	r.twoMonths()
	get := func(query string) (int, string) {
		rec := r.do(http.MethodGet, "/api/commissioning/limitlog.csv"+query, fromLoopback, "")
		return rec.Code, rec.Body.String()
	}
	for _, q := range []string{"?from=2026-13", "?to=2026-13"} {
		if code, _ := get(q); code != http.StatusBadRequest {
			t.Errorf("%s: %d, want 400", q, code)
		}
	}
	head := limitlog.Header + "\n"
	for q, want := range map[string]string{
		"?from=2026-12":            head + r.dataLines("2026-12"),
		"?to=2026-11":              head + r.dataLines("2026-11"),
		"?from=2026-11&to=2026-11": head + r.dataLines("2026-11"),
		"":                         head + r.dataLines("2026-11") + r.dataLines("2026-12"),
	} {
		if code, body := get(q); code != http.StatusOK || body != want {
			t.Errorf("%q: %d\n%s\nwant\n%s", q, code, body, want)
		}
	}
}

// deadlines records the write deadlines set on a response.
type deadlines struct {
	*httptest.ResponseRecorder
	set []time.Time
}

func (d *deadlines) SetWriteDeadline(t time.Time) error {
	d.set = append(d.set, t)
	return nil
}

func TestDownloadsRenewTheDeadline(t *testing.T) {
	r := newRig(t, rigOpts{})
	big := `{"data":"` + strings.Repeat("x", 800<<10) + `"}`
	r.traceOn(big, big, big, big)
	req := httptest.NewRequest(http.MethodGet, "/api/commissioning/trace.jsonl", http.NoBody)
	req.Host = r.host
	req.RemoteAddr = fromLoopback
	w := &deadlines{ResponseRecorder: httptest.NewRecorder()}
	r.srv.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusOK || w.Body.Len() < 3<<20 {
		t.Fatalf("trace.jsonl: %d, %d bytes, want 3 MiB", w.Code, w.Body.Len())
	}
	// The server sets one before the handler; three chunks need three more.
	if len(w.set) < 4 {
		t.Fatalf("write deadline set %d times, want it renewed for every chunk", len(w.set))
	}
	for i := 1; i < len(w.set); i++ {
		// equal is possible: the clock of Windows is coarse
		if w.set[i].Before(w.set[i-1]) {
			t.Errorf("deadline %d moves back", i)
		}
	}
}

func TestDownloadHeaders(t *testing.T) {
	r := newRig(t, rigOpts{})
	r.twoMonths()
	r.traceOn(`{"data":1}`)
	for path, want := range map[string]struct{ contentType, name string }{
		"/api/commissioning/limitlog.csv": {"text/csv; charset=utf-8", ".csv"},
		"/api/commissioning/trace.jsonl":  {"application/jsonl; charset=utf-8", ".jsonl"},
		"/api/commissioning/report.zip":   {"application/zip", ".zip"},
	} {
		rec := r.do(http.MethodGet, path, fromLoopback, "")
		if rec.Code != http.StatusOK {
			t.Errorf("%s: %d", path, rec.Code)
			continue
		}
		if got := rec.Header().Get("Content-Type"); got != want.contentType {
			t.Errorf("%s: Content-Type %q, want %q", path, got, want.contentType)
		}
		d, params, err := mime.ParseMediaType(rec.Header().Get("Content-Disposition"))
		if err != nil || d != "attachment" || !strings.HasPrefix(params["filename"], "eebus2mqtt-") || !strings.HasSuffix(params["filename"], want.name) {
			t.Errorf("%s: Content-Disposition %q", path, rec.Header().Get("Content-Disposition"))
		}
		if got := rec.Header().Get("Cache-Control"); got != "no-store" {
			t.Errorf("%s: Cache-Control %q, want no-store", path, got)
		}
	}
}

func TestTraceDownload_CompleteLines(t *testing.T) {
	r := newRig(t, rigOpts{})
	r.traceOn(`{"data":"complete"}`)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := r.trace.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	// The line the recorder would be writing just now.
	f, err := os.OpenFile(filepath.Join(r.cfg.DataDir, "trace", "trace.jsonl"), os.O_APPEND|os.O_WRONLY, 0) // #nosec G304 -- test temp dir
	if err != nil {
		t.Fatal(err)
	}
	_, werr := f.WriteString(`{"t":"half-written`)
	if err := errors.Join(werr, f.Close()); err != nil {
		t.Fatal(err)
	}
	rec := r.do(http.MethodGet, "/api/commissioning/trace.jsonl", fromLoopback, "")
	body := rec.Body.String()
	if rec.Code != http.StatusOK || !strings.Contains(body, "complete") {
		t.Fatalf("trace.jsonl: %d %s", rec.Code, body)
	}
	if !strings.HasSuffix(body, "}\n") || strings.Contains(body, "half-written") {
		t.Errorf("body ends in %q, want the last complete record", body[max(0, len(body)-60):])
	}
}
