// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package eebus

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"strings"

	"github.com/enbility/ship-go/ship"
)

// The reasons a SHIP message is withheld from the trace.
const (
	WithheldPIN    = "pin"
	WithheldSecret = "secret"
)

// pinInput is the member of a SHIP message that carries a PIN (EEBus SHIP
// Technical Specification V1.0.1, TransferProtocol.xsd, element of that
// name; its content is ship-go's model/model.go:111-115). ship-go never sends one; a peer's is logged
// before it is handled (ws/websocket.go:227-230).
const pinInput = "connectionPinInput"

// Withhold returns the check the trace asks before it keeps the text of a
// SHIP message: "" to keep it, else the reason to withhold the content
// (notes/s10-guard-spec.md §6, G14). secret is the Pairing Service secret;
// empty means none.
func Withhold(secret []byte) func(text string) string {
	secretHex := hex.EncodeToString(secret)
	raw := string(secret)
	return func(text string) string {
		if len(secret) > 0 && (strings.Contains(text, raw) || strings.Contains(strings.ToLower(text), secretHex)) {
			return WithheldSecret
		}
		if carriesPIN(text) {
			return WithheldPIN
		}
		return ""
	}
}

// carriesPIN reports whether the message has the PIN member at its top
// level, or names it and cannot be read. The word inside a datagram is no
// PIN. Member names compare as encoding/json matches them, without regard
// to case; an escape may hide the name from a plain search.
func carriesPIN(text string) bool {
	named := strings.Contains(strings.ToLower(text), strings.ToLower(pinInput))
	if !named && !strings.Contains(text, `\u`) {
		return false
	}
	var top map[string]json.RawMessage
	if err := json.Unmarshal(ship.JsonFromEEBUSJson(bytes.Clone([]byte(text))), &top); err != nil {
		return named
	}
	for k := range top {
		if strings.EqualFold(k, pinInput) {
			return true
		}
	}
	return false
}
