// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package web

import (
	"net/http"

	"github.com/SukramJ/go-bridgeui"
)

// reportRoutes are go-bridgeui's reading routes of the stored reports
// (go-bridgeui v0.7.0: reports.go:61-69). Its POST routes serve device
// profiles and recordings, which this bridge does not offer.
var reportRoutes = []string{
	"GET /api/reports",
	"GET /api/reports/{id}",
	"GET /api/reports/{id}/{file}",
}

// registerReports puts the stored reports behind the credential guard, as
// the ZIP report: they hold the log and the identifiers of the home.
// Options.Reports would register the routes without it, so a server of
// their own answers them. It needs no credentials, hosts or peers: the
// dashboard around it has checked them, and go-bridgeui does not check the
// Host header a second time (go-bridgeui v0.10.0: server.go, hostChecked). A
// refused list leaves the section hidden.
func registerReports(mux *http.ServeMux, d *Deps, guard access, tr map[string]map[string]string, b bridgeui.Backend) {
	h := guard.credential(bridgeui.New(bridgeui.Options{
		Logger: d.Logger, Language: d.Cfg.Language, Translations: tr, Reports: d.Reports,
	}, b).Handler())
	for _, r := range reportRoutes {
		mux.Handle(r, h)
	}
}
