// SPDX-License-Identifier: MIT
// Copyright (C) 2026 SukramJ

// Package web is this bridge's side of go-bridgeui, the dashboard every
// go-*2mqtt bridge embeds: an adapter presenting the controller's state as
// go-bridgeui's Backend, and the pairing page with its routes, served
// through Options.Routes behind the same auth and headers
// (notes/s7-s8-guard-spec.md §3). The server, the API, the hardening and
// the single-page app are go-bridgeui's (v0.7.0). The construction follows
// go-keba2mqtt's internal/web/web.go:66-83; the own page and its routes
// follow go-daikin2mqtt's internal/web/web.go:220-254.
package web

import (
	"embed"
	"log/slog"
	"time"

	"github.com/SukramJ/go-bridgeui"

	"github.com/SukramJ/go-eebus2mqtt/internal/config"
	"github.com/SukramJ/go-eebus2mqtt/internal/cs"
	"github.com/SukramJ/go-eebus2mqtt/internal/eebus"
	"github.com/SukramJ/go-eebus2mqtt/internal/identity"
	"github.com/SukramJ/go-eebus2mqtt/internal/trust"
)

// i18nFS holds this bridge's labels, merged over go-bridgeui's built-in
// bundles (go-keba2mqtt: internal/web/web.go:26-30). The pairing page
// reads the merged bundle from i18n/<lang>.json too.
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
	Remove(ski string) error
	Pending() []trust.Pending
	Trusted() []trust.Trusted
	Paired() bool
	OnChange(func())
}

// Deps are the collaborators of the web server.
type Deps struct {
	Cfg      *config.Config
	Source   Source
	Trust    Trust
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
	Links: []bridgeui.Link{{Href: "pairing.html", Title: "link.pairing"}},
}

// New builds the dashboard with the pairing page beside it. It does not
// bind a socket — call Run on the result.
func New(d Deps) *bridgeui.Server {
	if d.Logger == nil {
		d.Logger = slog.Default()
	}
	if d.Now == nil {
		d.Now = time.Now
	}
	if d.Interfaces == nil {
		d.Interfaces = hostInterfaces(d.Cfg.ShipInterfaces)
	}
	tr, err := bridgeui.LoadTranslations(i18nFS, "i18n")
	if err != nil {
		// The bundles are embedded and covered by a test.
		panic("web: " + err.Error())
	}
	a := newAdapter(&d)
	p := &pairing{d: &d, authOn: d.Cfg.WebUser != "" || d.Cfg.WebPassword != ""}
	return bridgeui.New(bridgeui.Options{
		Bind:         d.Cfg.WebBind,
		User:         d.Cfg.WebUser,
		Password:     d.Cfg.WebPassword,
		Realm:        "eebus2mqtt",
		Logger:       d.Logger,
		Language:     d.Cfg.Language,
		Layout:       layout,
		Translations: tr,
		Routes:       p.register,
	}, a)
}
