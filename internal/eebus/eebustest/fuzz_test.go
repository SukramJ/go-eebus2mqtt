// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package eebustest

import (
	"bytes"
	"encoding/json"
	"reflect"
	"testing"
)

// FuzzReplayRewrite: the rewrite of a reference changes that number and
// nothing else, whatever else the datagram holds.
func FuzzReplayRewrite(f *testing.F) {
	for _, s := range []string{
		`{"datagram":{"header":{"msgCounter":7,"msgCounterReference":3},"payload":{"cmd":[{"resultData":{"errorNumber":0}}]}}}`,
		`{"datagram":{"header":{"msgCounterReference":18446744073709551615,"unknown":1.50}}}`,
		`{"datagram":{"header":{"msgCounterReference":3}},"extra":[1e400,"<&>"]}`,
		`{"datagram":{"header":{"msgCounter":7}}}`, `{"datagram":[]}`, `[]`, `{} {}`,
	} {
		f.Add([]byte(s), uint64(1)<<53+1)
	}
	tree := func(b []byte) (map[string]any, map[string]any) {
		dec := json.NewDecoder(bytes.NewReader(b))
		dec.UseNumber()
		var v map[string]any
		if dec.Decode(&v) != nil {
			return nil, nil
		}
		d, _ := v["datagram"].(map[string]any)
		h, _ := d["header"].(map[string]any)
		return v, h
	}
	f.Fuzz(func(t *testing.T, msg []byte, counter uint64) {
		out, err := RewriteReference(msg, counter)
		if err != nil {
			return
		}
		want, wantHeader := tree(msg)
		got, gotHeader := tree(out)
		if gotHeader == nil || wantHeader == nil {
			t.Fatalf("%q became %q", msg, out)
		}
		h, err := parseHeader(out)
		if err == nil && (h.Datagram.Header.Reference == nil || *h.Datagram.Header.Reference != counter) {
			t.Fatalf("reference of %q is not %d", out, counter)
		}
		delete(wantHeader, "msgCounterReference")
		delete(gotHeader, "msgCounterReference")
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("%q became %q", msg, out)
		}
	})
}
