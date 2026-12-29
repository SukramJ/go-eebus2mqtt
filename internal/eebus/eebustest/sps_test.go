// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package eebustest

import (
	"encoding/hex"
	"testing"
)

// The digest the pairing tests expect is the one of the example of the SHIP
// Pairing Service specification V1.0.0 (© EEBus Initiative e.V.), Annex A.3.
func TestSpsDigest(t *testing.T) {
	t.Parallel()
	secret, err := hex.DecodeString("7A37DCF81BDB50F8E92CFA4160CCB3DE")
	if err != nil {
		t.Fatal(err)
	}
	got, err := SpsDigest(secret, map[string]string{
		"txtvers": "1", "parType": "fpSha256", "type": "addCu", "alg": "hmacSha256", "trustCurve": "secp256r1",
		"forId":      "i:983327_u:C8277H008F-3",
		"forPar":     "C74B7855D3479415F62CC01E5F6D9A93EBC676057D85417ADA16FD1384338943",
		"trustId":    "i:46925_u:43652bk-2-gt1",
		"trustPar":   "2CC72E781F7A7D2A08D50196C50FEDF0F7BA583F43F76C8C0DDEC9EEF0D005B4",
		"trustNonce": "BDCEE427FA7208DF3C1F2A749BA6F4D4",
	})
	if want := "BCBB62B2176DA2CEE545784CEB1F2A55E049451B12A549C98E8CA213F001DA25"; err != nil || got != want {
		t.Fatalf("digest %s, %v; want %s", got, err, want)
	}
}
