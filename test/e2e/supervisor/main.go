// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

// Command supervisor stands in for the Home Assistant Supervisor in the
// add-on check (test/e2e/addon.yaml). It answers the two requests
// script/run.sh makes through bashio (the add-on's options, the MQTT service)
// and forwards /ingress/ to the add-on as the Ingress proxy does: from this
// container's address, to the network's gateway and the manifest's
// ingress_port, with the browser's Host kept (supervisor:
// supervisor/api/ingress.py, _create_url and _init_header).
//
// It checks no token and no options schema: what it answers is our reading of
// the API, not the Supervisor.
package main

import (
	"encoding/json"
	"log"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"time"
)

func main() {
	addon, err := url.Parse(os.Getenv("ADDON_URL"))
	if err != nil {
		log.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /addons/self/options/config", answer(json.RawMessage(os.Getenv("ADDON_OPTIONS"))))
	mux.HandleFunc("GET /services/mqtt", answer(map[string]any{
		"host": "core-mosquitto", "port": 1883, "ssl": false, "username": "addons", "password": "e2e", "protocol": "3.1.1",
	}))
	mux.Handle("/ingress/", http.StripPrefix("/ingress", &httputil.ReverseProxy{Rewrite: func(r *httputil.ProxyRequest) {
		r.SetURL(addon)
		r.Out.Host = r.In.Host
	}}))
	srv := &http.Server{Addr: ":80", Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	log.Fatal(srv.ListenAndServe())
}

func answer(data any) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(map[string]any{"result": "ok", "data": data}); err != nil {
			log.Print(err)
		}
	}
}
