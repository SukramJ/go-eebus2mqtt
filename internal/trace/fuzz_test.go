// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package trace

import (
	"bytes"
	"os"
	"reflect"
	"testing"
)

// FuzzParse: any line is a record or an error; a record written again and
// read again is the same record.
func FuzzParse(f *testing.F) {
	golden, err := os.ReadFile("testdata/trace.golden.jsonl")
	if err != nil {
		f.Fatal(err)
	}
	for line := range bytes.Lines(golden) {
		f.Add(line)
	}
	f.Add([]byte(`{"t":"2026-12-21T10:00:00Z","n":1,"k":"other"}`))
	f.Add([]byte(`{"t":"2026-12-21T10:00:00Z","n":1,"k":"recv","text":"a","spine":"{}"}`))
	f.Add([]byte(`{"t":"2026-12-21T10:00:00Z","n":1,"k":"recv","b64":"%%"}`))
	f.Fuzz(func(t *testing.T, line []byte) {
		rec, err := Parse(line)
		if err != nil {
			return
		}
		again, err := Encode(rec)
		if err != nil {
			t.Fatalf("%+v does not encode: %v", rec, err)
		}
		got, err := Parse(again)
		if err != nil {
			t.Fatalf("%s does not parse: %v", again, err)
		}
		if !got.T.Equal(rec.T) {
			t.Fatalf("time %s, want %s", got.T, rec.T)
		}
		got.T = rec.T
		if !reflect.DeepEqual(got, rec) {
			t.Fatalf("got %+v\nwant %+v", got, rec)
		}
	})
}
