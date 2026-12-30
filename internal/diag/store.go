// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package diag

import (
	"encoding/json"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/SukramJ/go-bridgeui/diagreport"

	"github.com/SukramJ/go-eebus2mqtt/internal/config"
	"github.com/SukramJ/go-eebus2mqtt/internal/identity"
	"github.com/SukramJ/go-eebus2mqtt/internal/trust"
	"github.com/SukramJ/go-eebus2mqtt/internal/version"
)

const (
	// Repository is where issues about this bridge go.
	Repository = "SukramJ/go-eebus2mqtt"
	// ReportDir is the directory of the stored reports in DATA_DIR.
	ReportDir = "diagreports"
)

// OpenStore opens the stored reports in DATA_DIR. A directory that cannot
// be created is no reason not to run: the reports then stay in memory
// (go-keba2mqtt: cmd/keba2mqtt/main.go, openReports).
func OpenStore(cfg *config.Config, capture *diagreport.Capture, log *slog.Logger) *diagreport.Store {
	env := environment(cfg)
	opts := diagreport.Options{
		Dir: filepath.Join(cfg.DataDir, ReportDir),
		Bridge: diagreport.Bridge{
			Name: "eebus2mqtt", Version: version.Version, Commit: version.Commit,
			Install: install(os.Getenv, fileExists), Repository: Repository,
			// The options of .github/ISSUE_TEMPLATE/bug_report.yml.
			InstallOptions: map[string]string{
				"addon": "Home Assistant add-on", "container": "Docker image", "binary": "Binary / systemd",
			},
		},
		Capture:     capture,
		Catalog:     Catalog(),
		Classifiers: []diagreport.Classifier{Classify},
		Describe:    Describe,
		Environment: func() []diagreport.Attr { return slices.Clone(env) },
		Logger:      log,
	}
	s, err := diagreport.Open(opts)
	if err == nil {
		return s
	}
	log.Warn("diag.reports_in_memory", slog.String("err", err.Error()))
	opts.Dir = ""
	if s, err = diagreport.Open(opts); err != nil {
		// Open fails on its directory only; there is none.
		panic("diag: " + err.Error())
	}
	return s
}

// plainKeys are the keys with a fixed set of values: none identifies a home.
var plainKeys = map[string]bool{"MDNS_PROVIDER": true, "GRID_ENERGY_UNIT": true, "LANGUAGE": true}

// environment is the configuration as the ZIP report shows it, by key.
//
// The public variant replaces the value of a key it does not know, and then
// every occurrence of that value in the report: MDNS_PROVIDER "auto" would
// turn "autonomous" into a hash. A value that identifies nothing therefore
// gets a key ending in ".option", which go-bridgeui keeps
// (diagreport/public.go, publicKeys).
func environment(cfg *config.Config) []diagreport.Attr {
	values, defaults := configValues(cfg), configValues(config.Defaults())
	out := make([]diagreport.Attr, 0, len(values))
	for _, k := range slices.Sorted(maps.Keys(values)) {
		v, key := text(values[k]), strings.ToLower(k)
		if v == "" {
			continue
		}
		if plainKeys[k] || v == "set" && classes[k] == classPrivate || v == text(defaults[k]) {
			key += ".option"
		}
		out = append(out, diagreport.Attr{Key: key, Value: v})
	}
	return out
}

// text is a value of configValues in one line, empty for none.
func text(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	b, err := json.Marshal(v)
	if s := string(b); err == nil && s != "null" && s != "[]" {
		return s
	}
	return ""
}

// Trust is what the reports read of the trust manager.
type Trust interface {
	Trusted() []trust.Trusted
	Pending() []trust.Pending
	Paired() bool
}

// IdentifyConfig names the identifiers of the configuration in rec, so the
// public variant hashes them wherever they appear.
func IdentifyConfig(rec *diagreport.Recorder, cfg *config.Config) {
	host, _ := os.Hostname()
	rec.Identify("host", particular(cfg.MQTTServer, cfg.RemoteIP, host)...)
	rec.Identify("host", particular(slices.Clone(cfg.WebAllowedHosts)...)...)
	rec.Identify("name", particular(cfg.MQTTLogin, cfg.WebUser)...)
	// Paths in the log, --config among them, may name the user.
	if home, err := os.UserHomeDir(); err == nil && home != "/root" && home != "/" {
		rec.Identify("file", home)
		rec.Identify("name", particular(filepath.Base(home))...)
	}
	rec.Identify("device", cfg.RemoteSKI, cfg.ShipID, cfg.DeviceSerial)
	// "/data" is the add-on's and the image's, the same everywhere.
	if cfg.DataDir != "/data" && cfg.DataDir != config.DefaultDataDir {
		rec.Identify("file", cfg.DataDir)
	}
	rec.Identify("file", cfg.CertFile, cfg.KeyFile, cfg.MQTTTLSCA)
	rec.Identify("topic", particular(cfg.MQTTTopic)...)
	rec.Identify("topic", cfg.GridPowerTopic, cfg.GridEnergyTopic, cfg.GridReturnEnergyTopic,
		cfg.GridCurrentL1Topic, cfg.GridCurrentL2Topic, cfg.GridCurrentL3Topic,
		cfg.GridVoltageL1Topic, cfg.GridVoltageL2Topic, cfg.GridVoltageL3Topic)
}

// particular leaves out the names every installation may have, "mqtt" or
// "homeassistant": they identify nobody, and hashing them would make the
// log's own names unreadable.
func particular(names ...string) []string {
	const common = "eebus2mqtt homeassistant"
	return slices.DeleteFunc(names, func(n string) bool {
		return strings.Contains(common, strings.ToLower(n))
	})
}

// IdentifyPeers names the bridge and the boxes it knows in rec.
func IdentifyPeers(rec *diagreport.Recorder, id *identity.Identity, t Trust) {
	rec.Identify("device", id.SKI, id.ShipID)
	for _, b := range t.Trusted() {
		rec.Identify("device", b.SKI, b.ShipID)
		rec.Identify("host", b.IPv4)
	}
	pending := t.Pending()
	for i := range pending {
		rec.Identify("device", pending[i].Identity.SKI, pending[i].Identity.ShipID)
	}
}
