// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package limitlog

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestOpen_TornTail(t *testing.T) {
	const fragment = "2026-12-22T10:15:00.000Z,lpc,limit,42"
	dir := t.TempDir()
	path := monthFile(dir, "2026-12")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(Header+"\n"+fragment), 0o600); err != nil {
		t.Fatal(err)
	}
	l := Open(Options{Dir: dir, Now: clock(t0)})
	l.Append(numbered(1))
	closeLog(t, l)

	lines := readLines(t, path)
	if len(lines) != 4 || lines[0] != Header || lines[1] != fragment {
		t.Fatalf("lines %q, want header, the fragment alone, a gap row, the new row", lines)
	}
	if gap, err := parseLine([]byte(lines[2])); err != nil || gap.Kind != KindGap {
		t.Fatalf("third line %q %v, want a gap row", lines[2], err)
	}
	if r, err := parseLine([]byte(lines[3])); err != nil || r.Reason != "r1" {
		t.Fatalf("fourth line %q %v, want the new row with 12 fields", lines[3], err)
	}
}

// The month of a file is that of the row's time in UTC, whatever zone the
// process runs in and whatever the clock says when it is written.
func TestMonthRollover(t *testing.T) {
	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	local := time.Local
	time.Local = berlin //nolint:reassign // the zone of the process is the stimulus
	t.Cleanup(func() { time.Local = local })

	dir := t.TempDir()
	l := Open(Options{Dir: dir, Now: clock(time.Date(2027, 3, 1, 0, 0, 0, 0, time.UTC))})
	for _, at := range []time.Time{
		time.Date(2026, 12, 31, 23, 59, 59, 999e6, time.UTC),
		time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC),
	} {
		l.Append(Record{Time: at.In(berlin), Kind: KindLimit})
	}
	closeLog(t, l)

	for month, stamp := range map[string]string{
		"2026-12": "2026-12-31T23:59:59.999Z,",
		"2027-01": "2027-01-01T00:00:00.000Z,",
	} {
		lines := readLines(t, monthFile(dir, month))
		if len(lines) != 2 || lines[0] != Header || !strings.HasPrefix(lines[1], stamp) {
			t.Errorf("%s: %q, want the header and the row of %s", month, lines, stamp)
		}
	}
}

func TestFileModes(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no Unix file modes")
	}
	dir := t.TempDir()
	l := Open(Options{Dir: dir, Now: clock(t0)})
	l.Append(numbered(0))
	closeLog(t, l)
	for path, want := range map[string]os.FileMode{
		filepath.Join(dir, "limitlog"): 0o700,
		monthFile(dir, "2026-12"):      0o600,
	} {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if got := info.Mode().Perm(); got != want {
			t.Errorf("%s: mode %o, want %o", path, got, want)
		}
	}
}
