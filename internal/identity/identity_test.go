// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package identity

import (
	"crypto/tls"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/SukramJ/go-eebus2mqtt/internal/eebus"
)

func opts(t *testing.T) Options {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "data")
	return Options{
		DataDir:    dir,
		CertPath:   filepath.Join(dir, "cert.pem"),
		KeyPath:    filepath.Join(dir, "key.pem"),
		Brand:      "go-eebus2mqtt",
		DeviceCode: "EEBUS2MQTT_TEST",
	}
}

// The control box trusts the bridge by its SKI, so a restart must present
// the same one. Bite: in LoadOrCreate, send the "both files exist" case to
// create instead of load.
func TestSecondStartKeepsTheSKI(t *testing.T) {
	o := opts(t)
	first, err := LoadOrCreate(o)
	if err != nil {
		t.Fatal(err)
	}
	if !first.Created {
		t.Fatal("first start: Created = false")
	}
	second, err := LoadOrCreate(o)
	if err != nil {
		t.Fatalf("second start: %v", err)
	}
	if second.Created {
		t.Error("second start: Created = true, want the existing identity")
	}
	if second.SKI != first.SKI {
		t.Fatalf("SKI changed across restart: %s → %s", first.SKI, second.SKI)
	}
	if second.ShipID != first.ShipID || second.ShipID == "" {
		t.Fatalf("SHIP id %q → %q, want stable and non-empty", first.ShipID, second.ShipID)
	}
}

func TestKeyIsPrivate(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("file modes")
	}
	o := opts(t)
	if _, err := LoadOrCreate(o); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{o.KeyPath, filepath.Join(o.DataDir, MarkerFile), filepath.Join(o.DataDir, ShipIDFile)} {
		st, err := os.Stat(p)
		if err != nil {
			t.Fatal(err)
		}
		if st.Mode().Perm() != 0o600 {
			t.Errorf("%s mode %o, want 600", filepath.Base(p), st.Mode().Perm())
		}
	}
}

// A lost key must stop the bridge instead of silently pairing under a new
// SKI. Bite: remove the identityExisted check in LoadOrCreate.
func TestLostIdentityIsFatal(t *testing.T) {
	cases := []struct {
		name    string
		prepare func(t *testing.T, o Options)
	}{
		{"key deleted", func(t *testing.T, o Options) {
			t.Helper()
			mustCreate(t, o)
			mustRemove(t, o.KeyPath)
		}},
		{"cert deleted", func(t *testing.T, o Options) {
			t.Helper()
			mustCreate(t, o)
			mustRemove(t, o.CertPath)
		}},
		{"cert and key deleted, marker left", func(t *testing.T, o Options) {
			t.Helper()
			mustCreate(t, o)
			mustRemove(t, o.CertPath)
			mustRemove(t, o.KeyPath)
		}},
		{"trust store without identity", func(t *testing.T, o Options) {
			t.Helper()
			if err := os.MkdirAll(o.DataDir, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(o.DataDir, TrustStoreFile), []byte("{}"), 0o600); err != nil {
				t.Fatal(err)
			}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			o := opts(t)
			tc.prepare(t, o)
			_, err := LoadOrCreate(o)
			if !errors.Is(err, ErrIdentityLost) {
				t.Fatalf("err = %v, want ErrIdentityLost", err)
			}
			for _, p := range []string{o.CertPath, o.KeyPath} {
				if _, serr := os.Stat(p); serr == nil && tc.name == "trust store without identity" {
					t.Errorf("%s was created", filepath.Base(p))
				}
			}
		})
	}
}

func TestReplacedCertificateIsRefused(t *testing.T) {
	o := opts(t)
	mustCreate(t, o)
	other, err := eebus.NewCertificate("x", "y")
	if err != nil {
		t.Fatal(err)
	}
	certPEM, keyPEM, err := EncodePEM(other)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(o.CertPath, certPEM, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(o.KeyPath, keyPEM, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadOrCreate(o); err == nil {
		t.Fatal("a replaced certificate loaded without error")
	}
}

func TestConfiguredShipIDWins(t *testing.T) {
	o := opts(t)
	o.ShipID = "  MY-SHIP-ID "
	id, err := LoadOrCreate(o)
	if err != nil {
		t.Fatal(err)
	}
	if id.ShipID != "MY-SHIP-ID" {
		t.Fatalf("ShipID = %q", id.ShipID)
	}
}

func TestEncodePEMRoundTrip(t *testing.T) {
	o := opts(t)
	id := mustCreate(t, o)
	certPEM, keyPEM, err := EncodePEM(id.Certificate)
	if err != nil {
		t.Fatal(err)
	}
	c, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		t.Fatal(err)
	}
	ski, err := eebus.SKI(c)
	if err != nil {
		t.Fatal(err)
	}
	if ski != id.SKI {
		t.Fatalf("round trip SKI %s, want %s", ski, id.SKI)
	}
}

func mustCreate(t *testing.T, o Options) *Identity {
	t.Helper()
	id, err := LoadOrCreate(o)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func mustRemove(t *testing.T, p string) {
	t.Helper()
	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
}
