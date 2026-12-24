// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package web

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/SukramJ/go-bridgeui"
)

// A limitation log that cannot be written is a problem of the dashboard and
// turns cs_limit_log_ok off; a bridge without one shows neither.
func TestDashboardReportsTheLimitLog(t *testing.T) {
	get := func(r *rig) (bridgeui.Health, map[string]any) {
		t.Helper()
		var h bridgeui.Health
		var snap bridgeui.Snapshot
		for path, into := range map[string]any{"/api/health": &h, "/api/snapshot": &snap} {
			rec := r.do(http.MethodGet, path, fromLoopback, "")
			if rec.Code != http.StatusOK {
				t.Fatalf("%s: %d", path, rec.Code)
			}
			if err := json.Unmarshal(rec.Body.Bytes(), into); err != nil {
				t.Fatal(err)
			}
		}
		if len(snap.Devices) != 1 {
			t.Fatalf("devices = %d, want the bridge", len(snap.Devices))
		}
		entries := map[string]any{}
		for _, e := range snap.Devices[0].Entries {
			entries[e.Key] = e.Value
		}
		return h, entries
	}

	broken := newRig(t, rigOpts{brokenLimitLog: true})
	h, entries := get(broken)
	if len(h.Problems) != 1 || h.Problems[0].Event != "problem.limit_log" || h.Problems[0].Detail == "" || !h.Problems[0].At.Equal(t0) {
		t.Errorf("problems with a failing log = %+v, want problem.limit_log with its error since %s", h.Problems, t0.Format(time.RFC3339))
	}
	if v, ok := entries["cs_limit_log_ok"]; !ok || v != false {
		t.Errorf("cs_limit_log_ok = %v (present %v), want false", v, ok)
	}

	h, entries = get(newRig(t, rigOpts{}))
	if len(h.Problems) != 0 || entries["cs_limit_log_ok"] != true {
		t.Errorf("working log: problems %+v, cs_limit_log_ok %v", h.Problems, entries["cs_limit_log_ok"])
	}

	h, entries = get(newRig(t, rigOpts{noLimitLog: true, brokenLimitLog: true}))
	if len(h.Problems) != 0 {
		t.Errorf("problems without a log = %+v", h.Problems)
	}
	if v, ok := entries["cs_limit_log_ok"]; ok {
		t.Errorf("cs_limit_log_ok = %v without a log, want no entry", v)
	}

	tr, err := bridgeui.LoadTranslations(i18nFS, "i18n")
	if err != nil {
		t.Fatal(err)
	}
	for _, lang := range []string{"en", "de"} {
		for _, k := range []string{"problem.limit_log", "entry.cs_limit_log_ok"} {
			if _, ok := tr[lang][k]; !ok {
				t.Errorf("%s lacks %s", lang, k)
			}
		}
	}
}
