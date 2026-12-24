// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package web

import (
	"net/http"
	"strings"
	"testing"

	"github.com/SukramJ/go-bridgeui"
	"github.com/SukramJ/go-bridgeui/diagreport"

	"github.com/SukramJ/go-eebus2mqtt/internal/diag"
)

// The stored reports are as locked as the ZIP report (S10 F1): without
// WEB_USER only this host and Ingress read them.
// Bite: pass the store as Options.Reports of the dashboard instead.
func TestStoredReportsAreGuarded(t *testing.T) {
	store, err := diagreport.Open(diagreport.Options{Catalog: diag.Catalog()})
	if err != nil {
		t.Fatal(err)
	}
	id := store.Begin(diagreport.KindConnection, diagreport.Begin{Subject: "box-1"}).Finish(diag.ErrOffline).ID
	one := "/api/reports/" + id
	routes := []string{"/api/reports", one, one + "/full.json", one + "/public.json", one + "/public.md"}

	open := newRig(t, rigOpts{reports: store})
	locked := newRig(t, rigOpts{reports: store, user: "u", password: "p"})
	for _, path := range routes {
		for from, want := range map[string]int{fromLoopback: http.StatusOK, fromIngress: http.StatusOK, fromLAN: http.StatusForbidden} {
			rec := open.do(http.MethodGet, path, from, "")
			if rec.Code != want {
				t.Errorf("%s from %s: %d, want %d", path, from, rec.Code, want)
			}
			if want != http.StatusOK && strings.Contains(rec.Body.String(), id) {
				t.Errorf("%s from %s names the report", path, from)
			}
		}
		if rec := locked.do(http.MethodGet, path, fromLoopback, ""); rec.Code != http.StatusUnauthorized {
			t.Errorf("%s without the password: %d, want 401", path, rec.Code)
		}
		if rec := locked.do(http.MethodGet, path, fromLAN, "", "Authorization", "Basic dTpw"); rec.Code != http.StatusOK {
			t.Errorf("%s with the password: %d, want 200", path, rec.Code)
		}
	}
	if rec := open.do(http.MethodGet, "/api/reports", fromLoopback, ""); !strings.Contains(rec.Body.String(), id) {
		t.Errorf("the list lacks the report: %s", rec.Body)
	}
	if rec := open.do(http.MethodPost, "/api/reports", fromLoopback, `{"kind":"device"}`); rec.Code < 400 {
		t.Errorf("POST /api/reports: %d, want it refused", rec.Code)
	}
	if rec := newRig(t, rigOpts{}).do(http.MethodGet, "/api/reports", fromLoopback, ""); rec.Code != http.StatusNotFound {
		t.Errorf("without a store: %d, want 404, which hides the section", rec.Code)
	}
}

// Every code and step of this bridge has a text in both languages
// (go-keba2mqtt: internal/web/diag_i18n_test.go).
func TestReportCatalogIsTranslated(t *testing.T) {
	tr, err := bridgeui.LoadTranslations(i18nFS, "i18n")
	if err != nil {
		t.Fatal(err)
	}
	for _, lang := range []string{"en", "de"} {
		for code, e := range diag.Catalog() {
			if tr[lang]["diag.code."+string(code)] == "" {
				t.Errorf("%s lacks diag.code.%s", lang, code)
			}
			for _, g := range e.Steps {
				if g.ID != diagreport.GuideReportIssue && tr[lang]["diag.step."+g.ID] == "" {
					t.Errorf("%s lacks diag.step.%s", lang, g.ID)
				}
			}
		}
	}
}
