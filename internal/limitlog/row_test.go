// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package limitlog

import (
	"bytes"
	"encoding/csv"
	"math"
	"os"
	"strings"
	"testing"
	"time"
)

// writeRows appends rows and returns the lines of the month file of t0.
func writeRows(t *testing.T, rows ...Record) []string {
	t.Helper()
	dir := t.TempDir()
	l := Open(Options{Dir: dir, Now: clock(t0)})
	for i := range rows {
		l.Append(rows[i])
	}
	closeLog(t, l)
	return readLines(t, monthFile(dir, "2026-12"))
}

func fields(t *testing.T, line string) []string {
	t.Helper()
	all, err := csv.NewReader(strings.NewReader(line + "\n")).ReadAll()
	if err != nil || len(all) != 1 || len(all[0]) != 12 {
		t.Fatalf("line %q does not read back as 12 fields: %v %q", line, err, all)
	}
	return all[0]
}

func TestCSV_Header(t *testing.T) {
	const header = "time,use_case,kind,value_w,active,duration_s,state_before,state_after,effective_w,box_ski,reason,basis"
	if Header != header {
		t.Fatalf("Header = %q", Header)
	}

	value, effective, failsafe, on := 5000.0, 4200.0, 3000.0, true
	hour := time.Hour
	change := func(kind, rule, from, to string) Record {
		return Record{
			Time: t0, UseCase: "lpc", Kind: kind, Value: &value, Active: &on, Duration: &hour,
			StateBefore: from, StateAfter: to, Effective: &effective, BoxSKI: "0a1b", Reason: rule,
		}
	}
	verdict := func(kind, useCase, reason, basis string) Record {
		return Record{
			Time: t0, UseCase: useCase, Kind: kind, Value: &value, Active: &on, Duration: &hour,
			StateBefore: "limited", StateAfter: "limited", Effective: &effective,
			BoxSKI: "0a1b", Reason: reason, Basis: basis,
		}
	}
	config := func(kind, reason string) Record {
		return Record{
			Time: t0, UseCase: "lpp", Kind: kind, Value: &failsafe, Duration: &hour,
			StateBefore: "limited", StateAfter: "limited", BoxSKI: "0a1b", Reason: reason,
		}
	}
	got := writeRows(t,
		change(KindInit, "T1", "", "init"),
		change(KindLimit, "T9", "unlimited_controlled", "limited"),
		change(KindRelease, "T10", "limited", "unlimited_controlled"),
		change(KindExpired, "T11", "limited", "unlimited_controlled"),
		change(KindFailsafe, "T4", "limited", "failsafe"),
		change(KindTest, "test", "limited", "limited"),
		verdict(KindAck, "lpc", "", BasisMQTT),
		verdict(KindNack, "lpp", "invalid limit", ""),
		config(KindConfigAck, ""),
		config(KindConfigNack, "invalid"),
		config(KindConfigReset, ReasonUser),
		Record{Time: t0, Kind: KindGap, Reason: "976 rows lost"},
	)

	golden, err := os.ReadFile("testdata/rows.golden")
	if err != nil {
		t.Fatal(err)
	}
	if file := strings.Join(got, "\n") + "\n"; file != string(golden) {
		t.Fatalf("file differs from testdata/rows.golden:\n%s", file)
	}
}

func TestCSV_Injection(t *testing.T) {
	reasons := []string{
		`=cmd|' /C calc'!A0`, "+1", "-1", "@SUM(1)", "\tindented",
		"a, \"b\"\nc",
		"\nx", "  =1",
	}
	rows := make([]Record, 0, len(reasons))
	for _, reason := range reasons {
		rows = append(rows, Record{Time: t0, Kind: KindNack, BoxSKI: "=1", Reason: reason})
	}
	lines := writeRows(t, rows...)
	if len(lines) != len(reasons)+1 {
		t.Fatalf("%d lines for %d rows: %q", len(lines), len(reasons), lines)
	}
	for i, line := range lines[1:] {
		f := fields(t, line)
		if f[9] != "'=1" {
			t.Errorf("box_ski %q, want '=1", f[9])
		}
		quoted := reasons[i] != "a, \"b\"\nc"
		if strings.HasPrefix(f[10], "'") != quoted {
			t.Errorf("reason %q written as %q", reasons[i], f[10])
		}
	}
}

func TestCSV_Numbers(t *testing.T) {
	values := []float64{-4200, math.NaN(), math.Inf(1), 4200.5}
	want := []string{"-4200", "NaN", "Inf", "4200.5"}
	rows := make([]Record, 0, len(values))
	for i := range values {
		rows = append(rows, Record{Time: t0, Kind: KindNack, Value: &values[i]})
	}
	lines := writeRows(t, rows...)
	for i, line := range lines[1:] {
		if got := fields(t, line)[3]; got != want[i] {
			t.Errorf("value_w %q, want %q", got, want[i])
		}
	}
}

func FuzzRow(f *testing.F) {
	f.Add("lpc", "nack", "a\nb", "=1\r", 4200.5)
	f.Add("", "\t", "\"", "\xff,", math.Inf(1))
	f.Fuzz(func(t *testing.T, a, b, c, d string, v float64) {
		r := Record{
			Time: t0, UseCase: a, Kind: b, Value: &v, Effective: &v,
			StateBefore: c, StateAfter: d, BoxSKI: a, Reason: c, Basis: d,
		}
		line := r.line()
		if bytes.IndexByte(line, '\n') != len(line)-1 || bytes.IndexByte(line, '\r') >= 0 {
			t.Fatalf("not one line: %q", line)
		}
		fields(t, strings.TrimSuffix(string(line), "\n"))
	})
}
