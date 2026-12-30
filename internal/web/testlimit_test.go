// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package web

import (
	"context"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/SukramJ/go-eebus2mqtt/internal/config"
)

func (f *fakeSource) written() (watts float64, cleared int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.setW, len(f.cleared)
}

// The dashboard's write sets and clears the test limit for who may act on the
// pairing page only (TestCredentialRoutesNeedAuth). Bite: serve go-bridgeui's
// handler itself.
func TestTestLimitNeedsAccess(t *testing.T) {
	const set, clearIt = `{"key":"cs_test_limit","value":1500}`, `{"key":"cs_test_limit_lpp","value":0}`
	r := newRig(t, rigOpts{})
	for _, path := range []string{"/api/write", "/api/%77rite", "/api/write?x=1"} {
		for _, body := range []string{set, clearIt} {
			for from, hdr := range map[string][]string{
				fromLAN:             nil,
				"172.30.32.3:50000": nil,
				fromLoopback:        {"X-Forwarded-For", "192.0.2.50"}, // a proxy on this computer
			} {
				rec := r.do(http.MethodPost, path, from, body, hdr...)
				if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "WEB_USER") {
					t.Errorf("%s from %s: %d %s, want 403 with the way in", path, from, rec.Code, rec.Body)
				}
			}
		}
	}
	if w, cleared := r.src.written(); w != 0 || cleared != 0 {
		t.Fatalf("a refused write reached the controller: %v W, %d cleared", w, cleared)
	}
	// go-bridgeui's own checks stay in front
	if rec := r.do(http.MethodPost, "/api/write", fromLAN, set, "Content-Type", "text/plain"); rec.Code != http.StatusUnsupportedMediaType {
		t.Errorf("text/plain: %d, want 415", rec.Code)
	}
	if rec := r.do(http.MethodGet, "/api/status", fromLAN, ""); rec.Code != http.StatusOK {
		t.Errorf("reading from the LAN: %d, want 200", rec.Code)
	}
	for _, from := range []string{fromLoopback, "[::1]:50000", fromIngress} {
		if rec := r.do(http.MethodPost, "/api/write", from, set); rec.Code != http.StatusOK {
			t.Errorf("from %s: %d %s, want 200", from, rec.Code, rec.Body)
		}
	}
	if w, _ := r.src.written(); w != 1500 {
		t.Errorf("test limit = %v W, want 1500", w)
	}

	auth := newRig(t, rigOpts{user: "admin", password: "pw"})
	if rec := auth.do(http.MethodPost, "/api/write", fromLAN, set); rec.Code != http.StatusUnauthorized {
		t.Errorf("without credentials, WEB_USER set: %d, want 401", rec.Code)
	}
	if rec := auth.do(http.MethodPost, "/api/write", fromLAN, set, "Authorization", "Basic YWRtaW46cHc="); rec.Code != http.StatusOK {
		t.Errorf("with credentials: %d %s, want 200", rec.Code, rec.Body)
	}
}

// Run serves the guarded handler until its context ends.
func TestRunServesAndStops(t *testing.T) {
	var lc net.ListenConfig
	ln, err := lc.Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	r := newRig(t, rigOpts{cfg: func(c *config.Config) { c.WebBind = addr }})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- r.srv.Run(ctx) }()

	post := func() (int, string) {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, "http://"+addr+"/api/write",
			strings.NewReader(`{"key":"cs_test_limit","value":1500}`))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Forwarded-For", "192.0.2.50")
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			return 0, err.Error()
		}
		defer func() { _ = res.Body.Close() }()
		b, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(b)
	}
	code, body := post()
	for deadline := time.Now().Add(5 * time.Second); code == 0 && time.Now().Before(deadline); code, body = post() {
		time.Sleep(10 * time.Millisecond)
	}
	if code != http.StatusForbidden {
		t.Errorf("write through a proxy: %d %s, want 403", code, body)
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("Run: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Run did not stop")
	}

	if err := newRig(t, rigOpts{cfg: func(c *config.Config) { c.WebBind = "" }}).srv.Run(t.Context()); err == nil {
		t.Error("Run without an address succeeded")
	}
}
