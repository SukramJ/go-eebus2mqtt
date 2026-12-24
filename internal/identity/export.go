// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package identity

import (
	"crypto/ecdsa"
	"crypto/tls"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/SukramJ/go-eebus2mqtt/internal/eebus"
)

// ExportOptions describe an evcc export (plan D7).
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

// ImportOptions describe a certificate import (owner decision D5).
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

// Import replaces the bridge's certificate and key (D5): validated, the new
// SKI typed as confirmation, the old files kept as 0600 backups, the marker
// rewritten. The trust store is kept (the box's SKI does not change; what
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
	now := time.Now
	if o.Now != nil {
		now = o.Now
	}
	suffix := ".bak-" + now().UTC().Format("20060102T150405Z")
	for _, p := range []string{o.KeyPath, o.CertPath} {
		b, err := os.ReadFile(p) // #nosec G304 -- the configured CERT_FILE / KEY_FILE
		switch {
		case errors.Is(err, os.ErrNotExist):
			continue
		case err != nil:
			return "", fmt.Errorf("identity: import: back up %s: %w", p, err)
		}
		if err := WriteFileAtomic(p+suffix, b, 0o600); err != nil {
			return "", fmt.Errorf("identity: import: back up %s: %w", p, err)
		}
	}
	// Key first, as create does.
	if err := WriteFileAtomic(o.KeyPath, o.KeyPEM, 0o600); err != nil {
		return "", fmt.Errorf("identity: import: %w", err)
	}
	if err := WriteFileAtomic(o.CertPath, o.CertPEM, 0o644); err != nil {
		return "", fmt.Errorf("identity: import: %w", err)
	}
	if err := writeMarker(o.DataDir, ski); err != nil {
		return "", err
	}
	return ski, nil
}
