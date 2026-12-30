// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package web

import (
	"net/http"
	"os"
	"regexp"
	"testing"

	"github.com/SukramJ/go-bridgeui/diagreport"

	"github.com/SukramJ/go-eebus2mqtt/internal/config"
	"github.com/SukramJ/go-eebus2mqtt/internal/diag"
)

// The three keys reach the server. Bite: drop one of them from New.
func TestWhoMayOpenThePage(t *testing.T) {
	addon := func(c *config.Config) {
		c.WebTrustedProxies = []string{IngressProxy + "/32"}
		c.WebAllowedPeers = []string{IngressProxy + "/32"}
	}
	for _, tc := range []struct {
		name       string
		cfg        func(*config.Config)
		host, from string
		want       int
	}{
		{"by address", nil, "192.0.2.10:8080", fromLAN, http.StatusOK},
		{"by an unknown name", nil, "nas.local:8080", fromLAN, http.StatusForbidden},
		{"by an allowed name", func(c *config.Config) { c.WebAllowedHosts = []string{"nas.local"} }, "nas.local:8080", fromLAN, http.StatusOK},
		{"add-on, Ingress", addon, "ha.example.org", fromIngress, http.StatusOK},
		{"add-on, this computer", addon, "172.30.32.1:8471", "172.30.32.1:50000", http.StatusForbidden},
		{"add-on, another add-on", addon, "172.30.32.1:8471", "172.30.33.4:50000", http.StatusForbidden},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t, rigOpts{cfg: tc.cfg})
			r.host = tc.host
			for _, path := range []string{"/", "/pairing.html", "/api/pairing", "/api/status"} {
				if rec := r.do(http.MethodGet, path, tc.from, ""); rec.Code != tc.want {
					t.Errorf("%s: %d, want %d", path, rec.Code, tc.want)
				}
			}
		})
	}
}

// The stored reports have a server of their own; it serves whom the
// dashboard serves, whatever name the page is opened by.
func TestStoredReportsByAnyServedName(t *testing.T) {
	store, err := diagreport.Open(diagreport.Options{Catalog: diag.Catalog()})
	if err != nil {
		t.Fatal(err)
	}
	password := newRig(t, rigOpts{reports: store, user: "u", password: "p"})
	password.host = "nas.example.org"
	if rec := password.do(http.MethodGet, "/api/reports", fromLAN, "", "Authorization", "Basic dTpw"); rec.Code != http.StatusOK {
		t.Errorf("with the password: %d %s", rec.Code, rec.Body)
	}
	if rec := password.do(http.MethodGet, "/api/reports", fromLAN, ""); rec.Code != http.StatusUnauthorized {
		t.Errorf("without the password: %d, want 401", rec.Code)
	}
	ingress := newRig(t, rigOpts{reports: store, cfg: func(c *config.Config) { c.WebTrustedProxies = []string{IngressProxy} }})
	ingress.host = "ha.example.org"
	if rec := ingress.do(http.MethodGet, "/api/reports", fromIngress, ""); rec.Code != http.StatusOK {
		t.Errorf("through Ingress: %d %s", rec.Code, rec.Body)
	}
}

// The add-on serves Ingress and nobody else: script/run.sh names the address
// of IngressProxy.
func TestAddonServesIngressOnly(t *testing.T) {
	sh, err := os.ReadFile("../../script/run.sh")
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"WEB_TRUSTED_PROXIES", "WEB_ALLOWED_PEERS"} {
		m := regexp.MustCompile(`(?m)^export ` + config.EnvPrefix + key + `="([^"]+)"$`).FindSubmatch(sh)
		if want := IngressProxy + "/32"; len(m) != 2 || string(m[1]) != want {
			t.Errorf("script/run.sh sets %s to %q, want %s", key, m, want)
		}
	}
}
