// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package trace

import (
	"bytes"
	"encoding/base64"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

// The golden file is the contract its readers rely on: every record form of
// notes/s10-guard-spec.md §5 the daemon writes, produced by the recorder.
func TestFormat_Golden(t *testing.T) {
	const bridge, box = "00112233445566778899aabbccddeeff00112233", "ffeeddccbbaa99887766554433221100ffeeddcc"
	dir := t.TempDir()
	clock := &fakeClock{}
	r := Open(Options{
		Dir: dir, MaxSize: 4000, Always: true, Now: clock.now,
		Header: Record{
			App: "go-eebus2mqtt", Version: "0.1.0", Commit: "0e4d814", SKI: bridge,
			Libs: map[string]string{"github.com/enbility/ship-go": "v0.7.0"},
		},
		Withhold: func(text string) string {
			switch {
			case strings.Contains(text, "connectionPinInput"):
				return "pin"
			case strings.Contains(text, "s3cret"):
				return "secret"
			}
			return ""
		},
	})
	step := func(f func()) {
		clock.advance(time.Millisecond)
		f()
	}
	big := strings.Repeat("y", 3000)
	step(func() { _ = r.Set(false, SourceWeb) })
	step(func() { _ = r.Set(true, SourceMQTT) })
	step(func() { r.Message(KindRecv, box, `{"data":[{"payload":"<a>&`+"\u2028"+`"}]}`) })
	step(func() { r.Message(KindSend, box, `{"data":[]}`) })
	step(func() { r.Message(KindRecv, box, "\xff\x00") })
	step(func() { r.Message(KindRecv, box, `{"connectionPinInput":[]}`) })
	step(func() { r.Message(KindSend, box, "s3cret") })
	step(func() { r.Line("debug", "read 7") })
	step(func() { r.Line("error", strings.Repeat("z", MaxLine)) }) // too long for a line
	step(func() { flush(t, r) })
	step(func() { r.Message(KindRecv, box, big) }) // takes the file past its size
	step(func() { closeRecorder(t, r) })

	rotatedFile := filepath.Join(dir, "trace", "trace-20261222T101530Z.jsonl")
	got := append(readFile(t, rotatedFile), readFile(t, current(dir))...)
	want := bytes.ReplaceAll(readFile(t, "testdata/trace.golden.jsonl"), []byte("BIG"), []byte(big))
	if !bytes.Equal(got, want) {
		t.Fatalf("the files differ from testdata/trace.golden.jsonl:\n%s", bytes.ReplaceAll(got, []byte(big), []byte("BIG")))
	}

	parsed, err := ReadAll(bytes.NewReader(want))
	if err != nil {
		t.Fatal(err)
	}
	ms := func(n int) time.Time { return t0.Add(time.Duration(n) * time.Millisecond) }
	text := func(s string) *string { return &s }
	header := func(at int, n uint64) Record {
		return Record{
			T: ms(at), N: n, K: KindHeader, V: 1, App: "go-eebus2mqtt", Version: "0.1.0",
			Commit: "0e4d814", SKI: bridge, Libs: map[string]string{"github.com/enbility/ship-go": "v0.7.0"},
		}
	}
	note := func(at int, n uint64, event, source, msg string) Record {
		return Record{T: ms(at), N: n, K: KindNote, Event: event, Source: source, Msg: msg}
	}
	records := []Record{
		header(0, 1),
		note(0, 2, EventStart, SourceConfig, ""),
		note(1, 3, EventOff, SourceWeb, ""),
		header(2, 4),
		note(2, 5, EventOn, SourceMQTT, ""),
		{T: ms(3), N: 6, K: KindRecv, SKI: box, Text: text(`{"data":[{"payload":"<a>&` + "\u2028" + `"}]}`)},
		{T: ms(4), N: 7, K: KindSend, SKI: box, Text: text(`{"data":[]}`)},
		{T: ms(5), N: 8, K: KindRecv, SKI: box, B64: text("/wA=")},
		{T: ms(6), N: 9, K: KindRecv, SKI: box, Redacted: "pin", Len: 25},
		{T: ms(7), N: 10, K: KindSend, SKI: box, Redacted: "secret", Len: 6},
		{T: ms(8), N: 11, K: KindLog, Lvl: "debug", Msg: "read 7"},
		{T: ms(9), N: 12, K: KindGap, Lost: 1, From: ms(9), Msg: "record too long"},
		header(11, 13),
		note(11, 14, EventRotated, "", "continues trace-20261222T101530Z.jsonl"),
		{T: ms(11), N: 15, K: KindRecv, SKI: box, Text: &big},
		note(12, 16, EventStop, "", ""),
	}
	if len(parsed) != len(records) {
		t.Fatalf("%d records parsed, want %d", len(parsed), len(records))
	}
	for i := range records {
		if !reflect.DeepEqual(parsed[i], records[i]) {
			t.Errorf("record %d:\n got %+v\nwant %+v", i, parsed[i], records[i])
		}
	}
}

func FuzzRecordRoundTrip(f *testing.F) {
	f.Add([]byte(`{"data":[]}`), "0011")
	f.Add([]byte("\xff\xfe broken"), "")
	f.Add([]byte("a\u2028b\u2029\n<&>\x00"), "<ski>")
	f.Add(bytes.Repeat([]byte{0x01}, 100<<10), "0011")
	f.Fuzz(func(t *testing.T, message []byte, ski string) {
		if len(message) > 100<<10 || len(ski) > 100 {
			t.Skip("beyond what a SHIP message and an SKI can be")
		}
		text := string(message)
		line, err := Encode(Record{T: t0, N: 1, K: KindRecv, SKI: ski, Text: &text})
		if err != nil {
			t.Fatal(err)
		}
		if bytes.IndexByte(line, '\n') != len(line)-1 {
			t.Fatalf("not one line: %q", line)
		}
		rec, err := Parse(line)
		if err != nil {
			t.Fatal(err)
		}
		got, spine, ok := rec.Payload()
		if !ok || spine || !bytes.Equal(got, message) {
			t.Fatalf("payload %q (spine %v, ok %v), want %q; b64 %s",
				got, spine, ok, message, base64.StdEncoding.EncodeToString(got))
		}
		if utf8.ValidString(ski) && rec.SKI != ski {
			t.Fatalf("ski %q, want %q", rec.SKI, ski)
		}
	})
}
