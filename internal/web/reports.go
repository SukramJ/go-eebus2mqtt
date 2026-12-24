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
// the ZIP report (S10 F1): they hold the log and the identifiers of the home.
// Options.Reports would register the routes without it, so a server of
// their own answers them. A refused list leaves the section hidden.
func registerReports(mux *http.ServeMux, d *Deps, guard access, tr map[string]map[string]string, b bridgeui.Backend) {
	h := guard.credential(bridgeui.New(bridgeui.Options{
		Logger: d.Logger, Language: d.Cfg.Language, Translations: tr, Reports: d.Reports,
	}, b).Handler())
	for _, r := range reportRoutes {
		mux.Handle(r, h)
	}
}
