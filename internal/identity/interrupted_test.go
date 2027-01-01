// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package identity

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/SukramJ/go-eebus2mqtt/internal/eebus"
)

// newPair is a certificate and key as an operator imports them.
func newPair(t *testing.T) (certPEM, keyPEM []byte, ski string) {
	t.Helper()
	c, err := eebus.NewCertificate("other", "OTHER")
	if err != nil {
		t.Fatal(err)
	}
	if certPEM, keyPEM, err = EncodePEM(c); err != nil {
		t.Fatal(err)
	}
	if ski, err = eebus.SKI(c); err != nil {
		t.Fatal(err)
	}
	return certPEM, keyPEM, ski
}

// An import that fails after the key and the certificate were replaced leaves
// the bridge the identity it runs with.
// Bite: return the error without putting the old files back.
func TestAFailedImportKeepsTheOldIdentity(t *testing.T) { // not parallel: replaceMarker
	o := opts(t)
	first, err := LoadOrCreate(o)
	if err != nil {
		t.Fatal(err)
	}
	cert, key, ski := newPair(t)
	// The last write, the marker's, fails.
	replaceMarker = func(string, marker) error { return errors.New("no space left on device") }
	t.Cleanup(func() { replaceMarker = writeMarker })
	_, err = Import(ImportOptions{
		DataDir: o.DataDir, CertPath: o.CertPath, KeyPath: o.KeyPath,
		CertPEM: cert, KeyPEM: key, ConfirmSKI: ski,
	})
	if err == nil {
		t.Fatal("the import did not fail")
	}
	if copies, _ := filepath.Glob(filepath.Join(o.DataDir, "*"+backupSuffix+"*")); len(copies) != 0 {
		t.Errorf("copies left: %v", copies)
	}
	second, err := LoadOrCreate(o)
	if err != nil {
		t.Fatalf("the next start: %v", err)
	}
	if second.SKI != first.SKI {
		t.Errorf("SKI %s, want the old %s", second.SKI, first.SKI)
	}
}

// A power cut between the two files of an import: the next start puts the old
// pair back from the import's own copies.
// Bite: take no look at the copies.
func TestAnImportCutOffIsUndone(t *testing.T) {
	t.Parallel()
	o := opts(t)
	first, err := LoadOrCreate(o)
	if err != nil {
		t.Fatal(err)
	}
	oldCert, err := os.ReadFile(o.CertPath)
	if err != nil {
		t.Fatal(err)
	}
	cert, key, ski := newPair(t)
	if _, err := Import(ImportOptions{
		DataDir: o.DataDir, CertPath: o.CertPath, KeyPath: o.KeyPath,
		CertPEM: cert, KeyPEM: key, ConfirmSKI: ski,
	}); err != nil {
		t.Fatal(err)
	}
	// What the cut would have left: the new key, the old certificate and the
	// old marker.
	if err := os.WriteFile(o.CertPath, oldCert, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := writeMarker(o.DataDir, marker{SKI: first.SKI, Importing: ski}); err != nil {
		t.Fatal(err)
	}
	second, err := LoadOrCreate(o)
	if err != nil {
		t.Fatalf("the next start: %v", err)
	}
	if second.SKI != first.SKI {
		t.Errorf("SKI %s, want the old %s", second.SKI, first.SKI)
	}
}

// Two imports in one second, as a double click sends them: the second must not
// write its copies over those of the original key.
// Bite: write the copies whatever is there.
func TestASecondImportKeepsTheFirstCopies(t *testing.T) {
	t.Parallel()
	o := opts(t)
	if _, err := LoadOrCreate(o); err != nil {
		t.Fatal(err)
	}
	key, err := os.ReadFile(o.KeyPath)
	if err != nil {
		t.Fatal(err)
	}
	cert, newKey, ski := newPair(t)
	at := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	in := ImportOptions{
		DataDir: o.DataDir, CertPath: o.CertPath, KeyPath: o.KeyPath,
		CertPEM: cert, KeyPEM: newKey, ConfirmSKI: ski, Now: func() time.Time { return at },
	}
	if _, err := Import(in); err != nil {
		t.Fatal(err)
	}
	if _, err := Import(in); err == nil {
		t.Error("the second import was taken")
	}
	if got, err := os.ReadFile(o.KeyPath + ".bak-20270101T120000Z"); err != nil || !bytes.Equal(got, key) {
		t.Errorf("the copy is not the original key (%v)", err)
	}
}

// A full disk while the SHIP id is written again: the recorded one serves.
// Bite: return the error of the write.
func TestARecordedShipIDNeedsNoFile(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "data"), 0o500); err != nil { // nothing can be made in it
		t.Fatal(err)
	}
	if os.WriteFile(filepath.Join(dir, "data", "probe"), nil, 0o600) == nil {
		t.Skip("this user may write everywhere")
	}
	id, drawn, err := shipID(Options{DataDir: filepath.Join(dir, "data")}, "SHIP-1")
	if err != nil || id != "SHIP-1" || !drawn {
		t.Errorf("shipID = %q, %t, %v", id, drawn, err)
	}
}

// Cut off after the certificate and before the marker, the import is complete
// but for its record.
// Bite: compare with the recorded SKI only.
func TestAnImportCutOffLastIsFinished(t *testing.T) {
	t.Parallel()
	o := opts(t)
	first, err := LoadOrCreate(o)
	if err != nil {
		t.Fatal(err)
	}
	cert, key, ski := newPair(t)
	if _, err := Import(ImportOptions{
		DataDir: o.DataDir, CertPath: o.CertPath, KeyPath: o.KeyPath,
		CertPEM: cert, KeyPEM: key, ConfirmSKI: ski,
	}); err != nil {
		t.Fatal(err)
	}
	if err := writeMarker(o.DataDir, marker{SKI: first.SKI, ShipID: first.ShipID, TrustStore: true, Importing: ski}); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		id, err := LoadOrCreate(o)
		if err != nil {
			t.Fatal(err)
		}
		if id.SKI != ski || id.ShipID != first.ShipID || !id.TrustStore {
			t.Errorf("%+v, want the imported SKI and the rest as it was", id)
		}
	}
	if m, err := readMarker(o.DataDir); err != nil || m.SKI != ski || m.Importing != "" {
		t.Errorf("marker %+v, %v", m, err)
	}
}

// The box knows the bridge by its SHIP id too: one that is lost or empty comes
// back as it was.
// Bite: draw a new one.
func TestALostShipIDComesBack(t *testing.T) {
	t.Parallel()
	for name, lose := range map[string]func(path string) error{
		"deleted": os.Remove,
		"empty":   func(path string) error { return os.WriteFile(path, nil, 0o600) },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			o := opts(t)
			first, err := LoadOrCreate(o)
			if err != nil {
				t.Fatal(err)
			}
			if err := lose(filepath.Join(o.DataDir, ShipIDFile)); err != nil {
				t.Fatal(err)
			}
			second, err := LoadOrCreate(o)
			if err != nil {
				t.Fatal(err)
			}
			if second.ShipID != first.ShipID {
				t.Errorf("SHIP id %q, want %q", second.ShipID, first.ShipID)
			}
		})
	}
}

// A first start that cannot write leaves nothing that stops the next one.
// Bite: leave the key where the certificate could not be written.
func TestAFailedFirstStartLeavesNoHalf(t *testing.T) {
	t.Parallel()
	o := opts(t)
	blocked := filepath.Join(o.DataDir, "certs")
	o.CertPath = filepath.Join(blocked, "cert.pem")
	if err := os.MkdirAll(o.DataDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(blocked, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadOrCreate(o); err == nil {
		t.Fatal("the first start did not fail")
	}
	if err := os.Remove(blocked); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadOrCreate(o); err != nil {
		t.Fatalf("the next start: %v", err)
	}
}

// A lone key of a bridge that was never paired may be half a first start or
// half a restore: it is refused, and the message says what to do in each case.
func TestALoneKeyIsRefusedByName(t *testing.T) {
	t.Parallel()
	o := opts(t)
	if err := os.MkdirAll(o.DataDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(o.KeyPath, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := LoadOrCreate(o)
	if !errors.Is(err, ErrIdentityLost) || !strings.Contains(err.Error(), "delete "+o.KeyPath) {
		t.Errorf("err = %v, want one that names %s", err, o.KeyPath)
	}
}
