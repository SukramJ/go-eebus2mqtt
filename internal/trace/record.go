// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

// Package trace records what the eeBUS libraries log, including every SHIP
// message, into rotated JSON Lines files (notes/s10-guard-spec.md §4), and
// reads such files (§5). It does not import the libraries.
package trace

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"
	"unicode/utf8"
)

// FormatVersion is the "v" of a header record.
const FormatVersion = 1

// MaxLine is the largest line of a trace file in bytes, without its newline.
const MaxLine = 1 << 20

// The record kinds, the "k" of a record.
const (
	KindHeader = "header"
	KindRecv   = "recv"
	KindSend   = "send"
	KindLog    = "log"
	KindNote   = "note"
	KindGap    = "gap"
)

// The events of a note record.
const (
	EventOn      = "trace_on"
	EventOff     = "trace_off"
	EventRotated = "rotated"
	EventStart   = "start"
	EventStop    = "stop"
)

// timeLayout is RFC 3339 with all nine digits, so equal times are equal text.
const timeLayout = "2006-01-02T15:04:05.000000000Z07:00"

// Record is one line of a trace file. Which fields are set depends on K; the
// others are zero. Encode and Parse translate it, not encoding/json.
type Record struct {
	T time.Time // our clock at the logger call, UTC
	N uint64    // strictly increasing within one process run
	K string    // one of the Kind constants, or unknown to this version

	// Header.
	V       int
	App     string
	Version string
	Commit  string
	// SKI is the bridge's own SKI in a header and the remote SKI, as the
	// library logged it, in a recv or send record.
	SKI  string
	Libs map[string]string // module -> version

	// Recv and send: at most one of Text, B64, Spine and Redacted.
	Text     *string // the message without its type byte
	B64      *string // the same in standard base64, when it is not UTF-8
	Spine    string  // a SPINE payload, from writers below SHIP
	Redacted string  // why the content was withheld: "pin" or "secret"
	Len      int     // length of the withheld content
	MT       *int    // SHIP type byte; never written by the daemon

	Lvl    string    // log
	Event  string    // note
	Source string    // note
	Lost   int       // gap: number of lost records
	From   time.Time // gap: time of the first lost record
	Msg    string    // log, note, gap
}

// wire is the JSON form of a Record, in the order the keys are written.
type wire struct {
	T        string            `json:"t"`
	N        uint64            `json:"n"`
	K        string            `json:"k"`
	V        int               `json:"v,omitempty"`
	App      string            `json:"app,omitempty"`
	Version  string            `json:"version,omitempty"`
	Commit   string            `json:"commit,omitempty"`
	SKI      string            `json:"ski,omitempty"`
	Libs     map[string]string `json:"libs,omitempty"`
	Text     *string           `json:"text,omitempty"`
	B64      *string           `json:"b64,omitempty"`
	Spine    string            `json:"spine,omitempty"`
	Redacted string            `json:"redacted,omitempty"`
	Len      *int              `json:"len,omitempty"`
	MT       *int              `json:"mt,omitempty"`
	Lvl      string            `json:"lvl,omitempty"`
	Event    string            `json:"event,omitempty"`
	Source   string            `json:"source,omitempty"`
	Lost     *int              `json:"lost,omitempty"`
	From     string            `json:"from,omitempty"`
	Msg      string            `json:"msg,omitempty"`
}

// Payload returns the message bytes of a recv or send record: those of Text
// or B64 (spine false), or a SPINE payload (spine true). ok is false for a
// withheld message and for a record without content.
func (r Record) Payload() (b []byte, spine, ok bool) {
	switch {
	case r.Redacted != "":
		return nil, false, false
	case r.Text != nil:
		return []byte(*r.Text), false, true
	case r.B64 != nil:
		b, err := base64.StdEncoding.DecodeString(*r.B64)
		if err != nil {
			return nil, false, false
		}
		return b, false, true
	case r.Spine != "":
		return []byte(r.Spine), true, true
	}
	return nil, false, false
}

// oneContent reports whether at most one form of the content is set.
func (r *Record) oneContent() error {
	n := 0
	for _, set := range []bool{r.Text != nil, r.B64 != nil, r.Spine != "", r.Redacted != ""} {
		if set {
			n++
		}
	}
	if n > 1 {
		return errors.New("trace: more than one of text, b64, spine, redacted")
	}
	return nil
}

// Encode returns the record as one line with its newline. A Text that is not
// valid UTF-8 is written as b64; other strings get U+FFFD for invalid bytes.
func Encode(r Record) ([]byte, error) {
	if err := r.oneContent(); err != nil {
		return nil, err
	}
	if !utf8.ValidString(r.Spine) {
		return nil, errors.New("trace: spine payload is not valid UTF-8")
	}
	w := wire{
		T: formatTime(r.T), N: r.N, K: r.K,
		V: r.V, App: r.App, Version: r.Version, Commit: r.Commit, SKI: r.SKI, Libs: r.Libs,
		Text: r.Text, B64: r.B64, Spine: r.Spine, Redacted: r.Redacted, MT: r.MT,
		Lvl: r.Lvl, Event: r.Event, Source: r.Source, Msg: r.Msg,
	}
	if r.Text != nil && !utf8.ValidString(*r.Text) {
		s := base64.StdEncoding.EncodeToString([]byte(*r.Text))
		w.Text, w.B64 = nil, &s
	}
	if r.Redacted != "" || r.Len != 0 {
		w.Len = &r.Len
	}
	if r.K == KindGap || r.Lost != 0 {
		w.Lost = &r.Lost
	}
	if !r.From.IsZero() {
		w.From = formatTime(r.From)
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(&w); err != nil {
		return nil, fmt.Errorf("trace: encode: %w", err)
	}
	if buf.Len()-1 > MaxLine {
		return nil, fmt.Errorf("trace: record of %d bytes exceeds %d", buf.Len()-1, MaxLine)
	}
	return buf.Bytes(), nil
}

// Parse reads one line, with or without its newline. A kind this version does
// not know gives a Record with K (and T and N where they are readable) and no
// error.
func Parse(line []byte) (Record, error) {
	line = bytes.TrimSuffix(line, []byte("\n"))
	if len(line) > MaxLine {
		return Record{}, fmt.Errorf("trace: line of %d bytes exceeds %d", len(line), MaxLine)
	}
	if !utf8.Valid(line) {
		return Record{}, errors.New("trace: line is not valid UTF-8")
	}
	var common struct {
		T json.RawMessage `json:"t"`
		N json.RawMessage `json:"n"`
		K string          `json:"k"`
	}
	if err := json.Unmarshal(line, &common); err != nil {
		return Record{}, fmt.Errorf("trace: parse: %w", err)
	}
	if common.K == "" {
		return Record{}, errors.New("trace: record without k")
	}
	if !knownKind(common.K) {
		r := Record{K: common.K}
		var s string
		if json.Unmarshal(common.T, &s) == nil {
			if t, err := parseTime(s); err == nil {
				r.T = t
			}
		}
		var n uint64
		if json.Unmarshal(common.N, &n) == nil {
			r.N = n
		}
		return r, nil
	}
	var w wire
	if err := json.Unmarshal(line, &w); err != nil {
		return Record{}, fmt.Errorf("trace: parse: %w", err)
	}
	return w.record()
}

func (w *wire) record() (Record, error) {
	r := Record{
		N: w.N, K: w.K,
		V: w.V, App: w.App, Version: w.Version, Commit: w.Commit, SKI: w.SKI,
		Text: w.Text, B64: w.B64, Spine: w.Spine, Redacted: w.Redacted, MT: w.MT,
		Lvl: w.Lvl, Event: w.Event, Source: w.Source, Msg: w.Msg,
	}
	var err error
	if r.T, err = parseTime(w.T); err != nil {
		return Record{}, fmt.Errorf("trace: t: %w", err)
	}
	if w.From != "" {
		if r.From, err = parseTime(w.From); err != nil {
			return Record{}, fmt.Errorf("trace: from: %w", err)
		}
	}
	if len(w.Libs) > 0 {
		r.Libs = w.Libs
	}
	if w.Len != nil {
		r.Len = *w.Len
	}
	if w.Lost != nil {
		r.Lost = *w.Lost
	}
	if err := r.oneContent(); err != nil {
		return Record{}, err
	}
	if r.B64 != nil {
		if _, err := base64.StdEncoding.DecodeString(*r.B64); err != nil {
			return Record{}, fmt.Errorf("trace: b64: %w", err)
		}
	}
	return r, nil
}

func formatTime(t time.Time) string { return t.UTC().Format(timeLayout) }

func parseTime(s string) (time.Time, error) {
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return time.Time{}, err
	}
	t = t.UTC()
	if y := t.Year(); y < 0 || y > 9999 {
		return time.Time{}, fmt.Errorf("year %d outside 0..9999", y)
	}
	return t, nil
}

// ReadAll reads a whole trace file and skips records of an unknown kind. A
// line that does not parse, such as the fragment an unclean stop leaves, does
// not end the reading: ReadAll returns every readable record and an error
// that names the first unreadable line and their number.
func ReadAll(rd io.Reader) ([]Record, error) {
	var (
		recs   []Record
		br     = bufio.NewReaderSize(rd, 64<<10)
		first  error
		bad    int
		lineNo int
	)
	result := func(readErr error) ([]Record, error) {
		if first != nil {
			first = fmt.Errorf("trace: %d unreadable line(s), the first: %w", bad, first)
		}
		return recs, errors.Join(first, readErr)
	}
	for {
		line, err := readLine(br)
		if err != nil && !errors.Is(err, io.EOF) {
			return result(fmt.Errorf("trace: read: %w", err))
		}
		lineNo++
		if len(bytes.TrimSpace(line)) > 0 {
			rec, perr := Parse(line)
			switch {
			case perr != nil:
				bad++
				if first == nil {
					first = fmt.Errorf("line %d: %w", lineNo, perr)
				}
			case knownKind(rec.K):
				recs = append(recs, rec)
			}
		}
		if err != nil {
			return result(nil)
		}
	}
}

func knownKind(k string) bool {
	switch k {
	case KindHeader, KindRecv, KindSend, KindLog, KindNote, KindGap:
		return true
	}
	return false
}

// readLine returns the next line with its newline. Of a line over MaxLine it
// keeps just enough for Parse to refuse it.
func readLine(br *bufio.Reader) ([]byte, error) {
	var line []byte
	for {
		part, err := br.ReadSlice('\n')
		if len(line) <= MaxLine+1 {
			line = append(line, part...)
		}
		if !errors.Is(err, bufio.ErrBufferFull) {
			return line, err
		}
	}
}
