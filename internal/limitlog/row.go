// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package limitlog

import (
	"bytes"
	"encoding/csv"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
)

// Header is the first line of every file, without the line break.
const Header = "time,use_case,kind,value_w,active,duration_s,state_before,state_after,effective_w,box_ski,reason,basis"

const (
	columns    = 12
	timeLayout = "2006-01-02T15:04:05.000Z"
)

func formatTime(t time.Time) string { return t.UTC().Format(timeLayout) }

// line returns r as one line of CSV, line break included.
func (r *Record) line() []byte {
	var active, duration string
	if r.Active != nil {
		active = strconv.FormatBool(*r.Active)
	}
	if r.Duration != nil {
		duration = formatFloat(r.Duration.Seconds())
	}
	var b bytes.Buffer
	w := csv.NewWriter(&b)
	// A bytes.Buffer does not fail and the separator is valid.
	_ = w.Write([]string{
		formatTime(r.Time), safe(r.UseCase), safe(r.Kind),
		formatOptional(r.Value), active, duration,
		safe(r.StateBefore), safe(r.StateAfter), formatOptional(r.Effective),
		safe(r.BoxSKI), safe(r.Reason), safe(r.Basis),
	})
	w.Flush()
	return b.Bytes()
}

func formatOptional(v *float64) string {
	if v == nil {
		return ""
	}
	return formatFloat(*v)
}

func formatFloat(v float64) string {
	if math.IsInf(v, 1) {
		return "Inf" // FormatFloat writes +Inf, which begins like a formula
	}
	return strconv.FormatFloat(v, 'f', -1, 64)
}

// safe makes s a single line that a spreadsheet does not take for a formula.
// Whitespace in front of the formula character does not hide it.
func safe(s string) string {
	flat := strings.Map(func(r rune) rune {
		switch r {
		case '\n', '\r', '\t', '\v', '\f', '\u0085', '\u2028', '\u2029':
			return ' '
		}
		return r
	}, s)
	if s != "" && strings.ContainsRune("\t\r\n", rune(s[0])) {
		return "'" + flat
	}
	if t := strings.TrimLeft(flat, " "); t != "" && strings.ContainsRune("=+-@", rune(t[0])) {
		return "'" + flat
	}
	return flat
}

// parseLine reads one line back. The header, a torn line and anything else
// that is not a row is an error.
func parseLine(line []byte) (Record, error) {
	cr := csv.NewReader(bytes.NewReader(line))
	cr.FieldsPerRecord = columns
	f, err := cr.Read()
	if err != nil {
		return Record{}, err
	}
	r := Record{
		UseCase: f[1], Kind: f[2], StateBefore: f[6], StateAfter: f[7],
		BoxSKI: f[9], Reason: f[10], Basis: f[11],
	}
	var errs [5]error
	r.Time, errs[0] = time.Parse(timeLayout, f[0])
	r.Value, errs[1] = parseOptional(f[3], parseFloat)
	r.Active, errs[2] = parseOptional(f[4], strconv.ParseBool)
	r.Duration, errs[3] = parseOptional(f[5], parseSeconds)
	r.Effective, errs[4] = parseOptional(f[8], parseFloat)
	return r, errors.Join(errs[:]...)
}

func parseOptional[T any](s string, parse func(string) (T, error)) (*T, error) {
	if s == "" {
		return nil, nil
	}
	v, err := parse(s)
	if err != nil {
		return nil, err
	}
	return &v, nil
}

func parseFloat(s string) (float64, error) { return strconv.ParseFloat(s, 64) }

func parseSeconds(s string) (time.Duration, error) {
	v, err := parseFloat(s)
	if err != nil {
		return 0, err
	}
	ns := math.Round(v * float64(time.Second))
	if math.IsNaN(ns) || math.Abs(ns) >= math.MaxInt64 {
		return 0, fmt.Errorf("duration %s s is out of range", s)
	}
	return time.Duration(ns), nil
}
