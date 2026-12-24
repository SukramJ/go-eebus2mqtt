// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package identity

import (
	"bytes"
	"crypto/tls"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/SukramJ/go-eebus2mqtt/internal/eebus"
)

func newIdentity(t *testing.T, dir string) (*Identity, Options) {
	t.Helper()
	o := Options{DataDir: dir, CertPath: filepath.Join(dir, "cert.pem"), KeyPath: filepath.Join(dir, "key.pem"), Brand: "b", DeviceCode: "d"}
	id, err := LoadOrCreate(o)
	if err != nil {
		t.Fatal(err)
	}
	return id, o
}

type evccDoc struct {
	EEBus struct {
		Port        int    `yaml:"port"`
		ShipID      string `yaml:"shipid"`
		Secret      string `yaml:"secret"`
		Certificate struct {
			Public  string `yaml:"public"`
			Private string `yaml:"private"`
		} `yaml:"certificate"`
	} `yaml:"eebus"`
	HEMS struct {
		Type string `yaml:"type"`
		SKI  string `yaml:"ski"`
	} `yaml:"hems"`
}

// D7: the key and the secret leave only when asked; with them evcc's
// tls.X509KeyPair (server/eebus/eebus.go:198) yields our SKI.
func TestExportHasNoKeyUnlessAsked(t *testing.T) {
	t.Parallel()
	id, _ := newIdentity(t, t.TempDir())
	plain, err := ExportEVCC(id, ExportOptions{Port: 4712, BoxSKI: "ab", Secret: "00ff"})
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(plain, []byte("PRIVATE KEY")) || bytes.Contains(plain, []byte("00ff")) {
		t.Fatalf("export without the flag carries the key or the secret:\n%s", plain)
	}
	full, err := ExportEVCC(id, ExportOptions{Port: 4712, BoxSKI: "ab", Secret: "00ff", WithKey: true})
	if err != nil {
		t.Fatal(err)
	}
	var d evccDoc
	if err := yaml.Unmarshal(full, &d); err != nil {
		t.Fatal(err)
	}
	c, err := tls.X509KeyPair([]byte(d.EEBus.Certificate.Public), []byte(d.EEBus.Certificate.Private))
	if err != nil {
		t.Fatal(err)
	}
	ski, err := eebus.SKI(c)
	if err != nil || ski != id.SKI {
		t.Fatalf("exported SKI %s %v, want %s", ski, err, id.SKI)
	}
	if d.EEBus.Port != 4712 || d.EEBus.ShipID != id.ShipID || d.EEBus.Secret != "00ff" || d.HEMS.Type != "eebus" || d.HEMS.SKI != "ab" {
		t.Fatalf("fragment %+v", d)
	}
}

// D5: a wrong confirmation changes nothing; the right one installs the new
// identity with backups, and the next start loads it.
func TestImportNeedsTheTypedSKI(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	old, o := newIdentity(t, dir)
	other, _ := newIdentity(t, t.TempDir())
	certPEM, keyPEM, err := EncodePEM(other.Certificate)
	if err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(o.CertPath)
	io := ImportOptions{
		DataDir: dir, CertPath: o.CertPath, KeyPath: o.KeyPath, CertPEM: certPEM, KeyPEM: keyPEM,
		ConfirmSKI: old.SKI, Now: func() time.Time { return time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC) },
	}
	if _, err := Import(io); !errors.Is(err, ErrConfirmation) {
		t.Fatalf("wrong confirmation: %v", err)
	}
	if after, _ := os.ReadFile(o.CertPath); !bytes.Equal(before, after) {
		t.Fatal("a refused import changed the certificate")
	}
	io.ConfirmSKI = strings.ToUpper(other.SKI)
	ski, err := Import(io)
	if err != nil || ski != other.SKI {
		t.Fatalf("import: %s %v", ski, err)
	}
	for _, p := range []string{o.CertPath, o.KeyPath} {
		if _, err := os.Stat(p + ".bak-20261221T120000Z"); err != nil {
			t.Errorf("no backup of %s: %v", p, err)
		}
	}
	again, err := LoadOrCreate(o)
	if err != nil || again.SKI != other.SKI || again.Created {
		t.Fatalf("next start: %+v %v", again, err)
	}
}

func TestImportRefusesAMismatchedPair(t *testing.T) {
	t.Parallel()
	a, _ := newIdentity(t, t.TempDir())
	b, _ := newIdentity(t, t.TempDir())
	ca, _, _ := EncodePEM(a.Certificate)
	_, kb, _ := EncodePEM(b.Certificate)
	if _, err := Inspect(ca, kb); err == nil {
		t.Fatal("a certificate with another key was accepted")
	}
}
