// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package web

import (
	"net/http"
	"os"
	"regexp"
	"strings"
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

// Without a password this computer acts by its own names only: a request a
// proxy passes on comes from loopback as well, whoever sent it.
func TestLoopbackThroughAProxyIsLocked(t *testing.T) {
	for _, tc := range []struct {
		name, host, from string
		hdr              []string
		locked           bool
	}{
		{"localhost", "localhost:8080", fromLoopback, nil, false},
		{"upper case, IPv6 peer", "LOCALHOST", "[::1]:50000", nil, false},
		{"IPv4 loopback", "127.0.0.1:8080", fromLoopback, nil, false},
		{"IPv6 loopback", "[::1]:8080", "[::1]:50000", nil, false},
		{"IPv6 loopback without a port", "[::1]", "[::1]:50000", nil, false},
		{"allowed name", "nas.local", fromLoopback, nil, true},
		{"address of the network", "192.0.2.10:8080", fromLoopback, nil, true},
		{"Forwarded", "localhost:8080", fromLoopback, []string{"Forwarded", "for=192.0.2.50"}, true},
		{"X-Forwarded-For", "localhost:8080", fromLoopback, []string{"X-Forwarded-For", "192.0.2.50"}, true},
		{"X-Forwarded-Host", "localhost:8080", fromLoopback, []string{"X-Forwarded-Host", "nas.local"}, true},
		{"X-Forwarded-Proto", "localhost:8080", fromLoopback, []string{"X-Forwarded-Proto", "https"}, true},
		{"X-Real-IP", "localhost:8080", fromLoopback, []string{"X-Real-IP", "192.0.2.50"}, true},
		{"Via", "localhost:8080", fromLoopback, []string{"Via", "1.1 proxy"}, true},
		{"Ingress", "ha.example.org", fromIngress, []string{"X-Forwarded-For", "192.0.2.50"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t, rigOpts{cfg: func(c *config.Config) {
				c.WebAllowedHosts = []string{"nas.local"}
				c.WebTrustedProxies = []string{IngressProxy}
			}})
			r.host = tc.host
			for _, route := range []string{"GET /api/pairing/qr.svg", "POST /api/pairing/export"} {
				method, path, _ := strings.Cut(route, " ")
				code := r.do(method, path, tc.from, `{}`, tc.hdr...).Code
				if got := code == http.StatusForbidden; got != tc.locked {
					t.Errorf("%s: %d, locked should be %v", route, code, tc.locked)
				}
			}
			r2 := newRig(t, rigOpts{user: "u", password: "p"})
			r2.host = tc.host
			hdr := append([]string{"Authorization", "Basic dTpw"}, tc.hdr...)
			if code := r2.do(http.MethodGet, "/api/pairing/qr.svg", tc.from, "", hdr...).Code; code != http.StatusOK {
				t.Errorf("with the password: %d", code)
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
