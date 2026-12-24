// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package diag

import (
	"archive/zip"
	"context"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/enbility/ship-go/cert"

	"github.com/SukramJ/go-bridgeui/diagreport"

	"github.com/SukramJ/go-eebus2mqtt/internal/config"
	"github.com/SukramJ/go-eebus2mqtt/internal/eebus"
	"github.com/SukramJ/go-eebus2mqtt/internal/identity"
	"github.com/SukramJ/go-eebus2mqtt/internal/trust"
	"github.com/SukramJ/go-eebus2mqtt/internal/version"
)

const (
	reportSchema = "go-eebus2mqtt.commissioning/v1"
	reportEvents = 500
	// flushTimeout bounds the wait for queued trace records.
	flushTimeout = 2 * time.Second
)

// TraceFile is the trace as the report takes it; *trace.Recorder satisfies
// it.
type TraceFile interface {
	TraceState
	Flush(ctx context.Context) error
	Last() (rc io.ReadCloser, size int64, name string, ok bool)
}

// ReportOptions are what a report is built from. The report opens no file of
// the data directory but the last trace file, and takes the identities from
// the trust manager, never the store with its secret.
type ReportOptions struct {
	Inputs

	Cfg       *config.Config
	Identity  *identity.Identity
	TraceFile TraceFile // nil: no trace
	Trust     interface {
		Trusted() []trust.Trusted
		Pending() []trust.Pending
	}
	GridServe  func() eebus.GridServeStatus
	Interfaces func() any
	Events     func(n int) []diagreport.LogRecord // redacted at capture
	Now        func() time.Time
}

type report struct {
	Schema     string                 `json:"schema"`
	Generated  time.Time              `json:"generated"`
	Build      build                  `json:"build"`
	Config     map[string]any         `json:"config"`
	Identity   identityInfo           `json:"identity"`
	Trust      trustInfo              `json:"trust"`
	State      state                  `json:"state"`
	Verdicts   []Verdict              `json:"verdicts"`
	Events     []diagreport.LogRecord `json:"events"`
	TraceFile  *traceInfo             `json:"trace_file"` // null: there is none
	Interfaces any                    `json:"interfaces"`
}

type build struct {
	Version   string `json:"version"`
	Commit    string `json:"commit"`
	BuildDate string `json:"build_date"`
	Install   string `json:"install"`
}

type identityInfo struct {
	SKI         string    `json:"ski"`
	ShipID      string    `json:"ship_id"`
	Fingerprint string    `json:"fingerprint"`
	Subject     string    `json:"subject"`
	NotBefore   time.Time `json:"not_before,omitzero"`
	NotAfter    time.Time `json:"not_after,omitzero"`
}

type trustInfo struct {
	PairingService bool          `json:"pairing_service"`
	Trusted        []trustedInfo `json:"trusted"`
	Pending        []pendingInfo `json:"pending"`
}

type trustedInfo struct {
	SKI    string    `json:"ski"`
	ShipID string    `json:"ship_id"`
	IPv4   string    `json:"ipv4"`
	Source string    `json:"source"`
	Added  time.Time `json:"added,omitzero"`
}

type pendingInfo struct {
	SKI       string    `json:"ski"`
	ShipID    string    `json:"ship_id"`
	Brand     string    `json:"brand"`
	Model     string    `json:"model"`
	FirstSeen time.Time `json:"first_seen"`
}

type state struct {
	Box       Box        `json:"box"`
	Heartbeat Heartbeat  `json:"heartbeat"`
	UseCases  []UseCase  `json:"use_cases"`
	Failsafe  Failsafe   `json:"failsafe"`
	GridServe *gridServe `json:"grid_serve"` // null: not served
	LimitLog  *LogState  `json:"limitlog"`
	Trace     *Trace     `json:"trace"`
}

type gridServe struct {
	State  string `json:"state"`
	Reader bool   `json:"reader"`
}

type traceInfo struct {
	Name  string `json:"name"` // on the bridge
	Bytes int64  `json:"bytes"`
}

// WriteReport writes the diagnostic report, a zip of report.json and the
// last trace file, to w. Nothing is stored.
func WriteReport(w io.Writer, o ReportOptions) error {
	now := o.Now().UTC()
	v := NewView(now, o.Inputs)
	r := report{
		Schema: reportSchema, Generated: now,
		Build:    build{Version: version.Version, Commit: version.Commit, BuildDate: version.BuildDate, Install: install(os.Getenv, fileExists)},
		Config:   configValues(o.Cfg),
		Identity: newIdentityInfo(o.Identity),
		Trust:    trustInfo{PairingService: o.Cfg.PairingService, Trusted: []trustedInfo{}, Pending: []pendingInfo{}},
		State: state{
			Box: v.Box, Heartbeat: v.Heartbeat, UseCases: v.UseCases, Failsafe: v.Failsafe,
			LimitLog: v.LimitLog, Trace: v.Trace,
		},
		Verdicts: v.Verdicts,
		Events:   []diagreport.LogRecord{},
	}
	for _, t := range o.Trust.Trusted() {
		r.Trust.Trusted = append(r.Trust.Trusted, trustedInfo{SKI: t.SKI, ShipID: t.ShipID, IPv4: t.IPv4, Source: t.Source, Added: t.Added})
	}
	pending := o.Trust.Pending()
	for i := range pending {
		p := &pending[i]
		r.Trust.Pending = append(r.Trust.Pending, pendingInfo{SKI: p.Identity.SKI, ShipID: p.Identity.ShipID, Brand: p.Brand, Model: p.Model, FirstSeen: p.FirstSeen})
	}
	if o.GridServe != nil && o.Cfg.GridServing() {
		g := o.GridServe()
		r.State.GridServe = &gridServe{State: string(g.State), Reader: g.Reader}
	}
	if o.Interfaces != nil {
		r.Interfaces = o.Interfaces()
	}
	if o.Events != nil {
		r.Events = append(r.Events, o.Events(reportEvents)...)
	}
	var trc io.ReadCloser
	if o.TraceFile != nil {
		ctx, cancel := context.WithTimeout(context.Background(), flushTimeout)
		_ = o.TraceFile.Flush(ctx) // what is not on disk by then is left out
		cancel()
		if rc, size, name, ok := o.TraceFile.Last(); ok {
			defer func() { _ = rc.Close() }()
			trc, r.TraceFile = rc, &traceInfo{Name: name, Bytes: size}
		}
	}

	z := zip.NewWriter(w)
	member := func(name string) (io.Writer, error) {
		return z.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Deflate, Modified: now})
	}
	f, err := member("report.json")
	if err != nil {
		return fmt.Errorf("diag: %w", err)
	}
	enc := json.NewEncoder(f)
	enc.SetIndent("", "  ")
	if err := enc.Encode(r); err != nil {
		return fmt.Errorf("diag: report.json: %w", err)
	}
	if trc != nil {
		f, err := member("trace.jsonl")
		if err != nil {
			return fmt.Errorf("diag: %w", err)
		}
		if _, err := io.Copy(f, trc); err != nil {
			return fmt.Errorf("diag: trace.jsonl: %w", err)
		}
	}
	return z.Close()
}

// newIdentityInfo states the public half: the leaf certificate, never the
// key.
func newIdentityInfo(id *identity.Identity) identityInfo {
	info := identityInfo{SKI: id.SKI, ShipID: id.ShipID}
	if len(id.Certificate.Certificate) == 0 {
		return info
	}
	leaf, err := x509.ParseCertificate(id.Certificate.Certificate[0])
	if err != nil {
		return info
	}
	info.Subject, info.NotBefore, info.NotAfter = leaf.Subject.String(), leaf.NotBefore, leaf.NotAfter
	if fp, err := cert.FingerprintFromCertificate(leaf); err == nil {
		info.Fingerprint = fp
	}
	return info
}

// install names how the bridge runs (go-keba2mqtt: internal/diag/env.go:39-51).
// Only whether SUPERVISOR_TOKEN is set is read, never kept.
func install(getenv func(string) string, exists func(string) bool) string {
	switch {
	case getenv("SUPERVISOR_TOKEN") != "":
		return "addon"
	case exists("/.dockerenv") || exists("/run/.containerenv"):
		return "container"
	}
	return "binary"
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}
