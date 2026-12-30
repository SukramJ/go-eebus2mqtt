// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package web

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"time"

	"github.com/SukramJ/go-bridgeui"
	"github.com/SukramJ/go-bridgeui/diagreport"

	"github.com/SukramJ/go-eebus2mqtt/internal/diag"
	"github.com/SukramJ/go-eebus2mqtt/internal/eebus"
	"github.com/SukramJ/go-eebus2mqtt/internal/limitlog"
	"github.com/SukramJ/go-eebus2mqtt/internal/trace"
)

// LimitLog is the limitation log; *limitlog.Log satisfies it.
type LimitLog interface {
	Health() limitlog.Health
	OnHealth(func())
	RecentVerdicts(n int) []limitlog.Record
	Months() []string
	Flush(ctx context.Context) error
	WriteCSV(w io.Writer, from, to string) error
}

// Trace is the SHIP/SPINE trace; *trace.Recorder satisfies it.
type Trace interface {
	diag.TraceFile
	Set(on bool, source string) error
}

const (
	eventsShown = 200
	// flushTimeout bounds the wait for queued rows before a download.
	flushTimeout = 2 * time.Second
	// saveTimeout bounds the wait for the disk after the failsafe values were
	// returned to the configured ones.
	saveTimeout = 5 * time.Second
	// A download may outlast the deadline go-bridgeui sets per request
	// (server.go:312-327): each chunk gets its own.
	chunkDeadline = 30 * time.Second
	chunkSize     = 1 << 20
	monthLayout   = "2006-01"
)

// commissioning serves the commissioning page and its API.
type commissioning struct {
	d *Deps
	access
}

func (c *commissioning) register(mux *http.ServeMux) {
	servePage(mux, "commissioning")
	mux.HandleFunc("GET /api/commissioning", c.handleState)
	for path, h := range c.downloads() {
		mux.Handle("GET "+path, c.credential(h))
	}
	for path, h := range c.mutating() {
		mux.Handle("POST "+path, bridgeui.SameOrigin(c.credential(h)))
	}
}

// mutating lists the POST routes; the tests walk it.
func (c *commissioning) mutating() map[string]http.Handler {
	return map[string]http.Handler{
		"/api/commissioning/trace":          http.HandlerFunc(c.handleTrace),
		"/api/commissioning/failsafe/reset": http.HandlerFunc(c.handleFailsafeReset),
	}
}

// downloads lists the download routes; the tests walk it.
func (c *commissioning) downloads() map[string]http.Handler {
	return map[string]http.Handler{
		"/api/commissioning/limitlog.csv": http.HandlerFunc(c.handleLimitLog),
		"/api/commissioning/trace.jsonl":  http.HandlerFunc(c.handleTraceFile),
		"/api/commissioning/report.zip":   http.HandlerFunc(c.handleReport),
	}
}

type commissioningView struct {
	diag.View
	// Locked is true when this request may not see the events, download or
	// switch the trace.
	Locked bool     `json:"locked"`
	Paired bool     `json:"paired"`
	Months []string `json:"months"` // with a limitation log file
	// Events are the newest records of the daemon's log; absent when locked.
	Events []diagreport.LogRecord `json:"events,omitempty"`
}

func (c *commissioning) handleState(w http.ResponseWriter, r *http.Request) {
	in := diag.Inputs{Source: c.d.Source, Written: c.d.Written}
	v := commissioningView{Locked: !c.privileged(r), Paired: c.d.Trust.Paired(), Months: []string{}}
	if c.d.LimitLog != nil {
		in.LimitLog = c.d.LimitLog
		v.Months = append(v.Months, c.d.LimitLog.Months()...)
	}
	if c.d.Trace != nil {
		in.Trace = c.d.Trace
	}
	v.View = diag.NewView(c.d.Now(), in)
	if !v.Locked && c.d.Events != nil {
		v.Events = c.d.Events(eventsShown)
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, v)
}

func (c *commissioning) handleTrace(w http.ResponseWriter, r *http.Request) {
	var req struct {
		On *bool `json:"on"`
	}
	if !decode(w, r, &req) {
		return
	}
	switch {
	case req.On == nil:
		writeError(w, http.StatusBadRequest, `"on" is missing`)
		return
	case c.d.Trace == nil:
		writeError(w, http.StatusServiceUnavailable, "no trace available")
		return
	}
	err := c.d.Trace.Set(*req.On, "web")
	switch {
	case errors.Is(err, trace.ErrNotSaved):
		c.d.Logger.Warn("web.trace_not_saved", slog.String("err", err.Error()))
	case err != nil:
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	c.d.Logger.Info("web.trace", slog.Bool("on", *req.On))
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// handleFailsafeReset returns the failsafe values to the configured ones. The
// request names the state the page showed, so that a value the box has written
// since is not lost.
func (c *commissioning) handleFailsafeReset(w http.ResponseWriter, r *http.Request) {
	var req struct {
		// Updated is failsafe.updated of the view, absent when that has none.
		Updated time.Time `json:"updated"`
	}
	if !decode(w, r, &req) {
		return
	}
	if c.d.ResetFailsafe == nil {
		writeError(w, http.StatusServiceUnavailable, "the failsafe values can't be changed here")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), saveTimeout)
	defer cancel()
	ans := struct {
		OK bool `json:"ok"`
		// NotSaved: the values are in force, but a restart brings the old ones back.
		NotSaved string `json:"not_saved,omitempty"`
	}{OK: true}
	err := c.d.ResetFailsafe(ctx, req.Updated)
	switch {
	case errors.Is(err, eebus.ErrFailsafeNotSaved):
		c.d.Logger.Warn("web.failsafe_reset_not_saved", slog.String("err", err.Error()))
		ans.NotSaved = err.Error()
	case errors.Is(err, eebus.ErrFailsafeChanged):
		writeError(w, http.StatusConflict, err.Error())
		return
	case err != nil:
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, ans)
}

// handleLimitLog sends the stored rows, unchanged.
func (c *commissioning) handleLimitLog(w http.ResponseWriter, r *http.Request) {
	from, to := r.URL.Query().Get("from"), r.URL.Query().Get("to")
	for _, m := range []string{from, to} {
		if _, err := time.Parse(monthLayout, m); m != "" && err != nil {
			writeError(w, http.StatusBadRequest, fmt.Sprintf("%q is not a month (YYYY-MM)", m))
			return
		}
	}
	if c.d.LimitLog == nil {
		writeError(w, http.StatusServiceUnavailable, "no limitation log available")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), flushTimeout)
	defer cancel()
	if err := c.d.LimitLog.Flush(ctx); err != nil {
		// What is stored is still worth having; the page shows the state.
		c.d.Logger.Warn("web.limit_log_flush", slog.String("err", err.Error()))
	}
	first, last := from, to
	if months := c.d.LimitLog.Months(); len(months) > 0 {
		first, last = firstNonEmpty(from, months[0]), firstNonEmpty(to, months[len(months)-1])
	}
	name := "eebus2mqtt-limitlog-" + firstNonEmpty(first, "start") + "_" + firstNonEmpty(last, "now") + ".csv"
	c.finish("limitlog.csv", c.d.LimitLog.WriteCSV(download(w, "text/csv; charset=utf-8", name), from, to))
}

// handleTraceFile sends the last trace file up to its last complete line.
func (c *commissioning) handleTraceFile(w http.ResponseWriter, r *http.Request) {
	if c.d.Trace == nil {
		writeError(w, http.StatusServiceUnavailable, "no trace available")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), flushTimeout)
	defer cancel()
	if err := c.d.Trace.Flush(ctx); err != nil {
		c.d.Logger.Warn("web.trace_flush", slog.String("err", err.Error()))
	}
	rc, _, _, ok := c.d.Trace.Last()
	if !ok {
		writeError(w, http.StatusNotFound, "there is no trace yet")
		return
	}
	defer func() { _ = rc.Close() }()
	name := "eebus2mqtt-trace-" + c.stamp() + ".jsonl"
	_, err := io.Copy(download(w, "application/jsonl; charset=utf-8", name), rc)
	c.finish("trace.jsonl", err)
}

func (c *commissioning) handleReport(w http.ResponseWriter, _ *http.Request) {
	if c.d.Report == nil {
		writeError(w, http.StatusServiceUnavailable, "no report available")
		return
	}
	name := "eebus2mqtt-report-" + c.stamp() + ".zip"
	c.finish("report.zip", c.d.Report(download(w, "application/zip", name)))
}

func (c *commissioning) stamp() string { return c.d.Now().UTC().Format("20060102T150405Z") }

// finish ends a download. After an error the status is already sent: the
// connection is cut, so that the browser does not take a part for the whole.
func (c *commissioning) finish(what string, err error) {
	if err == nil {
		return
	}
	c.d.Logger.Warn("web.download_failed", slog.String("file", what), slog.String("err", err.Error()))
	panic(http.ErrAbortHandler)
}

// download starts an attachment.
func download(w http.ResponseWriter, contentType, name string) io.Writer {
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	w.Header().Set("Cache-Control", "no-store")
	return &deadlineWriter{w: w, rc: http.NewResponseController(w)}
}

// deadlineWriter renews the write deadline before every chunk.
type deadlineWriter struct {
	w  io.Writer
	rc *http.ResponseController
}

func (d *deadlineWriter) Write(p []byte) (int, error) {
	written := 0
	for {
		chunk := p[written:min(len(p), written+chunkSize)]
		_ = d.rc.SetWriteDeadline(time.Now().Add(chunkDeadline))
		n, err := d.w.Write(chunk)
		written += n
		if err != nil || written >= len(p) {
			return written, err
		}
	}
}
