// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package web

import (
	"net/http"
	"strings"
	"testing"

	shipapi "github.com/enbility/ship-go/api"
)

// A box of the Pairing Service has no SKI before it connects; the page names
// it by its SHIP id, which is taken as it is.
func TestRemoveBoxWithoutSKI(t *testing.T) {
	r := newRig(t, rigOpts{})
	r.mgr.ServiceAutoTrusted(nil, shipapi.ServiceIdentity{ShipID: "i:1_Box-A", Fingerprint: "ab12", PairingType: shipapi.PairingTypeAddCu})
	if rec := r.do(http.MethodPost, "/api/pairing/remove", fromLoopback, `{"ski":"","ship_id":"i:1_Box-A"}`); rec.Code != http.StatusOK {
		t.Errorf("remove: %d %s", rec.Code, rec.Body)
	}
	if r.mgr.Paired() {
		t.Error("the box is still trusted")
	}
	js, err := assetsFS.ReadFile("assets/pairing.js")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(js), "ship_id: box.ship_id") {
		t.Error("pairing.js does not send the SHIP id")
	}
}
