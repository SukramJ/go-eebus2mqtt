// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package web

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"time"

	"github.com/SukramJ/go-bridgeui"
)

// Paths of the dashboard's write: go-bridgeui's own (v0.11.0: server.go,
// routes), and the route that answers it for a visitor who may only read.
const (
	writePath       = "/api/write"
	writeLockedPath = "/api/write/locked"
)

// Server serves the dashboard and the bridge's own pages. The dashboard's
// write sets and clears the test limit, so it needs the access the pairing
// page asks for. go-bridgeui registers that route itself and passes no request
// to its backend, hence the guard in front of its handler.
type Server struct {
	ui   *bridgeui.Server
	d    *Deps
	open access
}

// Handler is go-bridgeui's handler with the guard.
func (s *Server) Handler() http.Handler {
	next := s.ui.Handler()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == writePath && !s.open.privileged(r) {
			// Sent on, not answered here, so that go-bridgeui's checks and
			// deadlines apply as to every route.
			locked := *r
			locked.URL = &url.URL{Path: writeLockedPath}
			r = &locked
		}
		next.ServeHTTP(w, r)
	})
}

// registerLocked adds the route behind which a write without access ends.
func registerLocked(mux *http.ServeMux, open access) {
	mux.Handle("POST "+writeLockedPath, bridgeui.SameOrigin(open.credential(http.NotFoundHandler())))
}

// Run binds the socket and serves until ctx ends; nil on a clean stop. It is
// go-bridgeui's Server.Run (v0.11.0: server.go) around [Server.Handler]: that
// one serves its own handler only. Timeouts and log lines are the same.
func (s *Server) Run(ctx context.Context) error {
	bind, log := s.d.Cfg.WebBind, s.d.Logger
	if bind == "" {
		// net.Listen would take a random port on every interface.
		return errors.New("web: WEB_BIND is empty, want host:port")
	}
	srv := &http.Server{
		Addr:              bind,
		Handler:           s.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		// No ReadTimeout and no WriteTimeout: either would end the event
		// stream; go-bridgeui's handler sets deadlines per request.
		IdleTimeout: 120 * time.Second,
		// The event streams end with ctx, else Shutdown waits for them.
		BaseContext: func(net.Listener) context.Context { return ctx },
	}
	var lc net.ListenConfig
	ln, err := lc.Listen(ctx, "tcp", bind)
	if err != nil {
		return fmt.Errorf("web: listen on %s: %w", bind, err)
	}
	log.Info("web.listening", slog.String("bind", bind), slog.Bool("auth", s.open.authOn))
	if tcp, ok := ln.Addr().(*net.TCPAddr); ok && !tcp.IP.IsLoopback() && !s.open.authOn && len(s.d.Cfg.AllowedPeers()) == 0 {
		log.Warn("web.open", slog.String("bind", bind),
			slog.String("hint", "whoever reaches this address can read the page: set a user and a password, or bind to 127.0.0.1"))
	}
	if s.d.Cfg.WebUser != "" && s.d.Cfg.WebPassword == "" {
		log.Warn("web.no_password",
			slog.String("hint", "a user is set without a password: whoever knows the name gets in with an empty one"))
	}

	served := make(chan error, 1)
	go func() { served <- srv.Serve(ln) }()
	select {
	case <-ctx.Done():
		stop, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		if err := srv.Shutdown(stop); err != nil {
			_ = srv.Close() // connections still active
		}
		log.Info("web.stopped")
		return nil
	case err := <-served:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	}
}
