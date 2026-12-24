// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package main

import (
	"io"
	"log/slog"
	"runtime/debug"

	"github.com/SukramJ/go-bridgeui/diagreport"

	"github.com/SukramJ/go-eebus2mqtt/internal/trace"
	"github.com/SukramJ/go-eebus2mqtt/internal/version"
)

// newLogger is the daemon's logger: the console at level, and around it the
// capture whose records the commissioning page and the report show at every
// level. Both know the secrets given to the redactor (go-keba2mqtt:
// cmd/keba2mqtt/main.go).
func newLogger(w io.Writer, level slog.Leveler) (*slog.Logger, *diagreport.Capture) {
	redactor := diagreport.NewRedactor()
	console := slog.NewTextHandler(w, &slog.HandlerOptions{Level: level, ReplaceAttr: redactAttr(redactor)})
	capture := diagreport.NewCapture(console, diagreport.CaptureOptions{Redactor: redactor})
	return slog.New(capture), capture
}

// redactAttr masks an attribute keyed like a secret and every known secret
// in a text or an error, on the console.
func redactAttr(r *diagreport.Redactor) func([]string, slog.Attr) slog.Attr {
	return func(_ []string, a slog.Attr) slog.Attr {
		if r.SecretKey(a.Key) {
			return slog.String(a.Key, diagreport.Redacted)
		}
		var s string
		switch a.Value.Kind() {
		case slog.KindString:
			s = a.Value.String()
		case slog.KindAny:
			err, ok := a.Value.Any().(error)
			if !ok {
				return a
			}
			s = err.Error()
		default:
			return a
		}
		if red := r.Text(s); red != s {
			return slog.String(a.Key, red)
		}
		return a
	}
}

// traceHeader is what the header record of a trace file names.
func traceHeader(ski string) trace.Record {
	h := trace.Record{App: "go-eebus2mqtt", Version: version.Version, Commit: version.Commit, SKI: ski}
	if info, ok := debug.ReadBuildInfo(); ok {
		h.Libs = libraries(info)
	}
	return h
}

// libraries are the versions of the eeBUS libraries in the build, a fork as
// "path@version"; nil when the build information does not carry them.
func libraries(info *debug.BuildInfo) map[string]string {
	var libs map[string]string
	for _, m := range info.Deps {
		switch m.Path {
		case "github.com/enbility/eebus-go", "github.com/enbility/ship-go", "github.com/enbility/spine-go":
		default:
			continue
		}
		v := m.Version
		if m.Replace != nil {
			v = m.Replace.Path + "@" + m.Replace.Version
		}
		if libs == nil {
			libs = map[string]string{}
		}
		libs[m.Path] = v
	}
	return libs
}
