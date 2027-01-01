// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

// Package web is this bridge's side of go-bridgeui, the dashboard every
// go-*2mqtt bridge embeds: an adapter presenting the controller's state as
// go-bridgeui's Backend, and the pairing and the commissioning page with their
// routes, served through Options.Routes behind the same auth and headers. The
// server, the API, the hardening and the single-page app are go-bridgeui's
// (v0.12.0). The construction follows go-keba2mqtt's internal/web/web.go; the
// own page and its routes follow go-daikin2mqtt's internal/web/web.go.
package web

import (
	"context"
	"embed"
	"io"
	"log/slog"
	"net/http"
	"time"

	"github.com/SukramJ/go-bridgeui"
	"github.com/SukramJ/go-bridgeui/diagreport"

	"github.com/SukramJ/go-eebus2mqtt/internal/config"
	"github.com/SukramJ/go-eebus2mqtt/internal/cs"
	"github.com/SukramJ/go-eebus2mqtt/internal/eebus"
	"github.com/SukramJ/go-eebus2mqtt/internal/failsafe"
	"github.com/SukramJ/go-eebus2mqtt/internal/identity"
	"github.com/SukramJ/go-eebus2mqtt/internal/trust"
)

// i18nFS holds this bridge's labels, merged over go-bridgeui's built-in
// bundles (go-keba2mqtt: internal/web/web.go). The pairing page reads the
// merged bundle from i18n/<lang>.json too.
//
//go:embed i18n
var i18nFS embed.FS

// Source is the controller's read side and the test-limit write path;
// *eebus.Controller satisfies it.
type Source interface {
	SKI() string
	Status(cs.Kind) cs.Status
	Box() eebus.BoxState
	OnChange(func())
	SetTestLimit(k cs.Kind, w float64, ttl time.Duration) bool
	ClearTestLimit(cs.Kind)
}

// Trust is the pairing manager; *trust.Manager satisfies it.
type Trust interface {
	Add(ski, ipv4 string) error
	Accept(ski string) error
	Deny(ski string) error
	Remove(ski, shipID string) error
	Pending() []trust.Pending
	Trusted() []trust.Trusted
	Paired() bool
	OnChange(func())
	// Unsaved is why the trusted boxes are not stored as they are in force.
	Unsaved() (since time.Time, err error)
}

// Broker is the state of the MQTT connection; *coordinator.Coordinator
// satisfies it.
type Broker interface {
	BrokerConnected() bool
	OnBrokerChange(func())
}

// Deps are the collaborators of the web server.
type Deps struct {
	Cfg    *config.Config
	Source Source
	Trust  Trust
	// Broker is the MQTT connection; nil shows no state of it.
	Broker   Broker
	Identity *identity.Identity
	// QRText is the SHIP QR text (eebus.Service.QRCodeText).
	QRText func() (string, error)
	// Secret is the Pairing Service secret, hex; it leaves only in the QR
	// code and an export with the key.
	Secret func() string
	// Restart ends the daemon after a certificate import; the supervisor
	// starts it again with the new certificate.
	Restart func()
	// Version is the build version for the status tile.
	Version string
	// Interfaces lists the addresses per network interface for the pairing
	// page; nil means the host's (net.Interfaces).
	Interfaces func() []Interface
	Logger     *slog.Logger
	// Now is the clock; nil means time.Now.
	Now func() time.Time

	// The commissioning page's sources. What is nil is shown as missing and
	// its download answers 503.
	LimitLog LimitLog
	Trace    Trace
	// Written is what the box wrote of the failsafe values, and why it is not
	// saved, if it is not (eebus.Controller.FailsafeWritten).
	Written func() (failsafe.Written, error)
	// ResetFailsafe returns the failsafe values to the configured ones
	// (eebus.Controller.ResetFailsafe).
	ResetFailsafe func(ctx context.Context, seen time.Time) error
	// Events are the newest n records of the daemon's log, redacted.
	Events func(n int) []diagreport.LogRecord
	// Report writes the diagnostic report, a zip.
	Report func(io.Writer) error
	// Reports are the stored reports of the dashboard's diagnostics section;
	// nil hides it.
	Reports *diagreport.Store
}

// layout is the bridge's page: the two use cases and the controllable
// system with the trusted boxes; the pairing page as a link.
var layout = bridgeui.Layout{
	Brand:   "eebus2mqtt",
	Product: "EEBus §14a controllable system",
	Icon:    "⚡",
	Sections: []bridgeui.Section{
		{ID: "lpc", Title: "section.lpc", Nav: "nav.lpc", Groups: []string{groupLPC}},
		{ID: "lpp", Title: "section.lpp", Nav: "nav.lpp", Groups: []string{groupLPP}},
		{ID: "cs", Title: "section.cs", Nav: "nav.cs", Groups: []string{groupCS}, Tables: []string{tableBoxes}},
	},
	Links: []bridgeui.Link{
		{Href: "pairing.html", Title: "link.pairing"},
		{Href: "commissioning.html", Title: "link.commissioning"},
	},
}

// Server serves the dashboard and the bridge's own pages.
type Server = bridgeui.Server

// New builds the dashboard with the pairing and the commissioning page
// beside it. It does not
// bind a socket — call Run on the result.
func New(d Deps) *Server {
	if d.Logger == nil {
		d.Logger = slog.Default()
	}
	if d.Now == nil {
		d.Now = time.Now
	}
	if d.Interfaces == nil {
		d.Interfaces = HostInterfaces(d.Cfg.ShipInterfaces)
	}
	tr, err := bridgeui.LoadTranslations(i18nFS, "i18n")
	if err != nil {
		// The bundles are embedded and covered by a test.
		panic("web: " + err.Error())
	}
	a := newAdapter(&d)
	guard := access{authOn: d.Cfg.WebUser != "" || d.Cfg.WebPassword != ""}
	p := &pairing{d: &d, access: guard}
	c := &commissioning{d: &d, access: guard}
	return bridgeui.New(bridgeui.Options{
		Bind: d.Cfg.WebBind,
		// A port in use costs the page, not the bridge.
		RetryBind: true,
		User:      d.Cfg.WebUser,
		Password:  d.Cfg.WebPassword,
		// Who may open the page (go-bridgeui README).
		AllowedHosts:   d.Cfg.WebAllowedHosts,
		TrustedProxies: d.Cfg.TrustedProxies(),
		AllowedPeers:   d.Cfg.AllowedPeers(),
		// The dashboard's write sets and clears the test limit, so it needs the
		// access the pairing page asks for.
		AuthorizeWrite: guard.check,
		Realm:          "eebus2mqtt",
		Logger:         d.Logger,
		Language:       d.Cfg.Language,
		Layout:         layout,
		Translations:   tr,
		Routes: func(mux *http.ServeMux) {
			p.register(mux)
			c.register(mux)
			if d.Reports != nil {
				registerReports(mux, &d, guard, tr, a)
			}
		},
	}, a)
}
