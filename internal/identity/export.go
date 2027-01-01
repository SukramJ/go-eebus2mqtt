// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package identity

import (
	"crypto/ecdsa"
	"crypto/tls"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/SukramJ/go-eebus2mqtt/internal/atomicfile"
	"github.com/SukramJ/go-eebus2mqtt/internal/eebus"
)

// ExportOptions describe an evcc export.
type ExportOptions struct {
	Port   int    // SHIP_PORT
	BoxSKI string // the trusted box's SKI, for hems: type: eebus; may be empty
	// WithKey adds the private key and the pairing secret. Without it the
	// fragment is not enough for evcc to run (evcc f8b532c8a:
	// server/eebus/types.go:54-56 needs both PEM blocks) — on purpose: the
	// key leaves only by an explicit request.
	WithKey bool
	Secret  string // hex pairing secret, only written WithKey
}

// ExportEVCC renders the evcc.yaml fragment that lets evcc's own
// `hems: type: eebus` take over with the bridge's SKI: evcc's eebus
// settings (server/eebus/types.go:39-51: port, shipid,
// certificate.public/private, secret) and the hems block with the box's
// ski (hems/eebus/eebus.go:107).
func ExportEVCC(id *Identity, o ExportOptions) ([]byte, error) {
	certPEM, keyPEM, err := EncodePEM(id.Certificate)
	if err != nil {
		return nil, err
	}
	cert := map[string]string{"public": string(certPEM)}
	ee := map[string]any{"port": o.Port, "shipid": id.ShipID, "certificate": cert}
	if o.WithKey {
		cert["private"] = string(keyPEM)
		if o.Secret != "" {
			ee["secret"] = o.Secret
		}
	}
	doc := map[string]any{"eebus": ee}
	if o.BoxSKI != "" {
		doc["hems"] = map[string]any{"type": "eebus", "ski": o.BoxSKI}
	}
	b, err := yaml.Marshal(doc)
	if err != nil {
		return nil, fmt.Errorf("identity: export: %w", err)
	}
	head := fmt.Sprintf("# go-eebus2mqtt identity for evcc, SKI %s\n", id.SKI)
	if !o.WithKey {
		head += "# without the private key: not enough for evcc to start (export with the key to hand over)\n"
	}
	return append([]byte(head), b...), nil
}

// ImportOptions describe a certificate import.
type ImportOptions struct {
	DataDir, CertPath, KeyPath string
	CertPEM, KeyPEM            []byte
	// ConfirmSKI is the new SKI as the operator typed it; it must equal the
	// SKI of the imported certificate.
	ConfirmSKI string
	Now        func() time.Time
}

// ErrConfirmation is returned when ConfirmSKI does not match.
var ErrConfirmation = errors.New("identity: the typed SKI does not match the imported certificate")

// Inspect validates a certificate and key pair (an ECDSA key, as evcc's
// and ours) and returns its SKI without writing anything.
func Inspect(certPEM, keyPEM []byte) (string, error) {
	c, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		return "", fmt.Errorf("identity: import: %w", err)
	}
	if _, ok := c.PrivateKey.(*ecdsa.PrivateKey); !ok {
		return "", fmt.Errorf("identity: import: unsupported private key type %T", c.PrivateKey)
	}
	return eebus.SKI(c)
}

// Import replaces the bridge's certificate and key: validated, the new
// SKI typed as confirmation, the old files kept as 0600 backups, the marker
// rewritten. When it fails, the old files are in place again. The trust store is kept (the box's SKI does not change; what
// changes is the SKI the box must trust). The running service still uses
// the old certificate — the caller restarts.
func Import(o ImportOptions) (string, error) {
	ski, err := Inspect(o.CertPEM, o.KeyPEM)
	if err != nil {
		return "", err
	}
	if !strings.EqualFold(strings.TrimSpace(o.ConfirmSKI), ski) {
		return "", ErrConfirmation
	}
	// One at a time: two would mix their files.
	importing.Lock()
	defer importing.Unlock()
	now := time.Now
	if o.Now != nil {
		now = o.Now
	}
	// The marker names both SKIs while the files are replaced, so the next
	// start can tell an import that was cut off from a lost identity.
	old, err := readMarker(o.DataDir)
	if err != nil {
		return "", err
	}
	if old == nil {
		old = &marker{Created: now().UTC()}
	}
	suffix := backupSuffix + now().UTC().Format("20060102T150405Z")
	// A copy of this very second is of the identity before the last import.
	if there, err := exists(o.KeyPath + suffix); err != nil {
		return "", err
	} else if there {
		return "", errors.New("identity: import: another import has just been made")
	}
	var kept []string // the files with a copy
	for _, p := range []string{o.KeyPath, o.CertPath} {
		b, err := os.ReadFile(p) // #nosec G304 -- the configured CERT_FILE / KEY_FILE
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err == nil {
			err = atomicfile.Write(p+suffix, b, 0o600)
		}
		if err != nil {
			dropCopies(kept, suffix)
			return "", fmt.Errorf("identity: import: back up %s: %w", p, err)
		}
		kept = append(kept, p)
	}
	if old.SKI == "" && len(kept) == 2 {
		old.SKI = pairSKI(o.CertPath, o.KeyPath)
	}
	during, after := *old, *old
	during.Importing = ski
	after.SKI, after.Importing = ski, ""
	if old.SKI != "" {
		if err := writeMarker(o.DataDir, during); err != nil {
			dropCopies(kept, suffix)
			return "", fmt.Errorf("identity: import: %w", err)
		}
	}
	// Key first, as create does.
	err = atomicfile.Write(o.KeyPath, o.KeyPEM, 0o600)
	if err == nil {
		err = atomicfile.Write(o.CertPath, o.CertPEM, 0o644)
	}
	if err == nil {
		err = replaceMarker(o.DataDir, after)
	}
	if err == nil {
		return ski, nil
	}
	err = fmt.Errorf("identity: import: %w", err)
	// The running service goes on with the old certificate, and so must the
	// next start. A rename needs no room on a full disk. The key goes last:
	// by its copy the next start finds what is not back yet.
	for _, p := range slices.Backward(kept) {
		if merr := atomicfile.Move(p+suffix, p); merr != nil {
			err = errors.Join(err, fmt.Errorf("the old file stays at %s: %w", p+suffix, merr))
		}
	}
	if old.SKI != "" {
		// Importing may stay: with the old files it means nothing.
		_ = writeMarker(o.DataDir, *old)
	}
	return "", err
}

var importing sync.Mutex

// pairSKI is the SKI of the certificate in place, "" when it and the key are
// no pair.
func pairSKI(certPath, keyPath string) string {
	cert, err := os.ReadFile(certPath) // #nosec G304 -- the configured CERT_FILE
	if err != nil {
		return ""
	}
	key, err := os.ReadFile(keyPath) // #nosec G304 -- the configured KEY_FILE
	if err != nil {
		return ""
	}
	ski, err := Inspect(cert, key)
	if err != nil {
		return ""
	}
	return ski
}

// replaceMarker writes the marker of a finished import. A var so a test can
// have it fail.
var replaceMarker = writeMarker

// backupSuffix is followed by the time of the import.
const backupSuffix = ".bak-"

func dropCopies(paths []string, suffix string) {
	for _, p := range paths {
		_ = os.Remove(p + suffix)
	}
}

// undoImport puts back the newest certificate and key with this SKI that an
// import has kept, and names the key's copy; "" when there are none. Only the
// key is missing when the import was cut off before the certificate.
func undoImport(certPath, keyPath, ski string) (string, error) {
	copies, _ := filepath.Glob(keyPath + backupSuffix + "*")
	slices.Sort(copies) // the time sorts as text
	for _, keyCopy := range slices.Backward(copies) {
		key, err := os.ReadFile(keyCopy) // #nosec G304 -- beside the configured KEY_FILE
		if err != nil {
			continue
		}
		for _, certFrom := range []string{certPath, certPath + strings.TrimPrefix(keyCopy, keyPath)} {
			cert, err := os.ReadFile(certFrom) // #nosec G304 -- the configured CERT_FILE or its copy
			if err != nil {
				continue
			}
			if got, err := Inspect(cert, key); err != nil || !strings.EqualFold(got, ski) {
				continue
			}
			if err := atomicfile.Write(keyPath, key, 0o600); err != nil {
				return "", fmt.Errorf("the certificate and key from before an import are in %s, not put back: %w", keyCopy, err)
			}
			if certFrom != certPath {
				if err := atomicfile.Write(certPath, cert, 0o644); err != nil {
					return "", fmt.Errorf("the certificate and key from before an import are in %s, not put back: %w", keyCopy, err)
				}
			}
			return keyCopy, nil
		}
	}
	return "", nil
}
