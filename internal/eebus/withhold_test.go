// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package eebus_test

import (
	"encoding/hex"
	"strings"
	"testing"

	"github.com/SukramJ/go-eebus2mqtt/internal/eebus"
)

// What the trace keeps of a SHIP message (notes/s10-guard-spec.md §6). The
// secret and the PIN are invented.
func TestWithhold(t *testing.T) {
	secret := []byte("\xde\xad\xbe\xef\x01\x23\x45\x67\x89\xab\xcd\xef\xfe\xdc\xba\x98")
	lower := hex.EncodeToString(secret)
	upper := strings.ToUpper(lower)
	mixed := upper[:8] + lower[8:]
	datagram := func(v string) string {
		return `{"data":[{"header":[{"protocolId":"ee1.0"}]},{"payload":{"datagram":[{"note":"` + v + `"}]}}]}`
	}
	for _, tc := range []struct {
		name, text, want string
	}{
		{"PIN member at the top level", `{"connectionPinInput":[{"pin":"1234"}]}`, eebus.WithheldPIN},
		{"other letter case", `{"CONNECTIONPININPUT":[{"pin":"1234"}]}`, eebus.WithheldPIN},
		{"name hidden by an escape", `{"connection\u0050inInput":[{"pin":"1234"}]}`, eebus.WithheldPIN},
		{"unparsable text naming it", `{"connectionPinInput":[{"pin":"1234"`, eebus.WithheldPIN},
		{"the word inside a datagram", datagram("connectionPinInput"), ""},
		{"an ordinary datagram", datagram("heartbeat"), ""},
		{"secret in lower hex", datagram(lower), eebus.WithheldSecret},
		{"secret in upper hex", datagram(upper), eebus.WithheldSecret},
		{"secret in mixed hex", datagram(mixed), eebus.WithheldSecret},
		{"secret as raw bytes", datagram(string(secret)), eebus.WithheldSecret},
	} {
		if got := eebus.Withhold(secret)(tc.text); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}

	for _, empty := range [][]byte{nil, {}} {
		for _, text := range []string{"", datagram("heartbeat"), datagram(lower)} {
			if got := eebus.Withhold(empty)(text); got != "" {
				t.Errorf("empty secret, %q: %q, want it kept", text, got)
			}
		}
	}
}
