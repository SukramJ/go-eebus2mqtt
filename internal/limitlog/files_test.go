// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package limitlog

import (
	"bytes"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// plant creates a file in the log directory with the given modification time.
func plant(t *testing.T, dir, name string, modified time.Time) string {
	t.Helper()
	path := filepath.Join(dir, "limitlog", name)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(Header+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, modified, modified); err != nil {
		t.Fatal(err)
	}
	return path
}

// startAndStop runs the log once at now and returns what it logged.
func startAndStop(t *testing.T, dir string, retention time.Duration, now time.Time) string {
	t.Helper()
	var out bytes.Buffer
	l := Open(Options{
		Dir: dir, Retention: retention, Now: clock(now),
		Log: slog.New(slog.NewTextHandler(&out, nil)),
	})
	closeLog(t, l)
	return out.String()
}

func wantKept(t *testing.T, paths ...string) {
	t.Helper()
	for _, p := range paths {
		if _, err := os.Stat(p); err != nil {
			t.Errorf("deleted: %v", err)
		}
	}
}

var (
	dec2026 = time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)
	jan2029 = time.Date(2029, 1, 15, 0, 0, 0, 0, time.UTC)
	year96  = time.Date(2096, 1, 1, 0, 0, 0, 0, time.UTC)
)

func TestRetention_Floor(t *testing.T) {
	dir := t.TempDir()
	old := plant(t, dir, "limits-2026-11.csv", dec2026)
	startAndStop(t, dir, time.Hour, dec2026)
	wantKept(t, old)
}

func TestRetention_EndOfMonth(t *testing.T) {
	dir := t.TempDir()
	gone := plant(t, dir, "limits-2026-12.csv", jan2029)
	kept := plant(t, dir, "limits-2027-01.csv", jan2029)
	startAndStop(t, dir, 17520*time.Hour, jan2029)
	if _, err := os.Stat(gone); err == nil {
		t.Error("limits-2026-12.csv kept, its month ended more than two years ago")
	}
	wantKept(t, kept)
}

func TestRetention_ClockJump(t *testing.T) {
	dir := t.TempDir()
	a := plant(t, dir, "limits-2026-11.csv", dec2026)
	b := plant(t, dir, "limits-2026-12.csv", dec2026)
	logged := startAndStop(t, dir, 17520*time.Hour, year96)
	wantKept(t, a, b)
	if n := strings.Count(logged, "level=WARN"); n != 1 {
		t.Errorf("%d warnings, want one: %s", n, logged)
	}
}

// The first start with a wrong clock leaves a file that makes the same
// clock look right on the second.
func TestRetention_ClockJumpStays(t *testing.T) {
	dir := t.TempDir()
	a := plant(t, dir, "limits-2026-11.csv", dec2026)
	b := plant(t, dir, "limits-2026-12.csv", dec2026)
	startAndStop(t, dir, 17520*time.Hour, year96)
	// The file system stamped the new file with the real clock; the host of
	// this test would have stamped it with its wrong one.
	left := monthFile(dir, "2096-01")
	if err := os.Chtimes(left, year96, year96); err != nil {
		t.Fatal(err)
	}
	startAndStop(t, dir, 17520*time.Hour, year96)
	wantKept(t, a, b, left)
}

func TestRetention_ForeignFiles(t *testing.T) {
	dir := t.TempDir()
	long := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	notes := plant(t, dir, "notes.txt", long)
	backup := plant(t, dir, "limits-2020-01.csv.bak", long)
	plant(t, dir, "limits-2028-12.csv", jan2029)

	var out bytes.Buffer
	l := Open(Options{Dir: dir, Now: clock(jan2029), Log: slog.New(slog.NewTextHandler(&out, nil))})
	months := l.Months()
	closeLog(t, l)

	wantKept(t, notes, backup)
	if slices.Contains(months, "2020-01") {
		t.Errorf("months %v: a foreign file counts as a month file", months)
	}
	if strings.Contains(out.String(), "level=WARN") {
		t.Errorf("warnings about foreign files: %s", out.String())
	}
}
