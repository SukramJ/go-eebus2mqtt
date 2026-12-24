// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package eebus

import (
	"os"
	"strings"
	"testing"

	eebusapi "github.com/enbility/eebus-go/api"
	shipapi "github.com/enbility/ship-go/api"
	"github.com/enbility/ship-go/mdns"
)

// nopReader satisfies the service reader; the events arrive in later slices.
type nopReader struct{}

var _ eebusapi.ServiceReaderInterface = nopReader{}

func (nopReader) RemoteServiceConnected(eebusapi.ServiceInterface, shipapi.ServiceIdentity)    {}
func (nopReader) RemoteServiceDisconnected(eebusapi.ServiceInterface, shipapi.ServiceIdentity) {}
func (nopReader) VisibleRemoteMdnsServicesUpdated(eebusapi.ServiceInterface, []shipapi.RemoteMdnsService) {
}
func (nopReader) ServiceUpdated(shipapi.ServiceIdentity) {}
func (nopReader) ServicePairingDetailUpdate(shipapi.ServiceIdentity, *shipapi.ConnectionStateDetail) {
}
func (nopReader) ServiceAutoTrusted(eebusapi.ServiceInterface, shipapi.ServiceIdentity) {}
func (nopReader) ServiceAutoTrustFailed(eebusapi.ServiceInterface, shipapi.ServiceIdentity, error) {
}

func (nopReader) ServiceAutoTrustRemoved(eebusapi.ServiceInterface, shipapi.ServiceIdentity, string) {
}

func TestNewReportsTheCertificatesSKI(t *testing.T) {
	c, err := NewCertificate("go-eebus2mqtt", "EEBUS2MQTT_TEST")
	if err != nil {
		t.Fatal(err)
	}
	want, err := SKI(c)
	if err != nil {
		t.Fatal(err)
	}
	if len(want) != 40 {
		t.Fatalf("SKI %q: want 40 hex digits", want)
	}

	s, err := New(Options{
		Identity:    Identity{Vendor: "SukramJ", Brand: "go-eebus2mqtt", Model: "Bridge", Serial: "0001"},
		Certificate: c,
		Mdns:        mdns.MdnsProviderSelectionTestSetup,
	}, nopReader{})
	if err != nil {
		t.Fatal(err)
	}
	if s.SKI() != want {
		t.Fatalf("SKI() = %q, want %q", s.SKI(), want)
	}
}

func TestNewRefusesAMissingCertificate(t *testing.T) {
	if _, err := New(Options{}, nopReader{}); err == nil {
		t.Fatal("New without certificate: want error")
	}
}

// The eeBUS modules are pinned on purpose (notes/fork-diff-facts.md §6): a
// `go get -u` must not move them unnoticed, and the spine-go fix must stay
// in place. Bite: change any of the lines below in go.mod.
func TestEEBUSModulesArePinned(t *testing.T) {
	b, err := os.ReadFile("../../go.mod")
	if err != nil {
		t.Fatal(err)
	}
	gomod := string(b)
	for _, line := range []string{
		"github.com/enbility/eebus-go v0.8.0",
		"github.com/enbility/ship-go v0.7.0",
		"github.com/enbility/spine-go v0.8.0",
		"replace github.com/enbility/spine-go => github.com/SukramJ/spine-go v0.8.0-sukramj.1",
		// the disconnect panic and heartbeat fixes (notes/fork-diff-facts.md, owner 2026-12-21)
		"replace github.com/enbility/eebus-go => github.com/SukramJ/eebus-go v0.8.0-sukramj.2",
		// the mDNS entry race fix (notes/fork-diff-facts.md, owner 2026-12-21)
		"replace github.com/enbility/ship-go => github.com/SukramJ/ship-go v0.7.0-sukramj.1",
	} {
		if !strings.Contains(gomod, line) {
			t.Errorf("go.mod lacks %q", line)
		}
	}
}
