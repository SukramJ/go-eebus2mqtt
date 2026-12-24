// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

// Package identity owns the bridge's SHIP identity: the certificate, its
// private key, the SKI derived from it and the SHIP id. The control box
// trusts the bridge by its SKI, so the identity is created exactly once and
// never regenerated: a lost key means a new SKI and a new pairing with the
// grid operator's box. Everything here fails closed.
package identity

import (
	"crypto/ecdsa"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/SukramJ/go-eebus2mqtt/internal/eebus"
)

// File names inside the data directory.
const (
	// MarkerFile records that an identity was created, with its SKI. Its
	// presence without the certificate or key is a start-up error.
	MarkerFile = "identity.json"
	// TrustStoreFile is the trust store of slice S8; its presence also
	// proves that a pairing may exist.
	TrustStoreFile = "trust.json"
	// ShipIDFile holds the generated SHIP id.
	ShipIDFile = "ship-id"
)

// ErrIdentityLost is returned when the certificate or key is missing while
// the data directory shows that an identity existed. Regenerating would
// change the SKI and silently break the pairing with the control box.
var ErrIdentityLost = errors.New("identity: certificate or key missing for an existing identity; " +
	"refusing to create a new one (the SKI would change and the control box would no longer trust this bridge) — " +
	"restore cert/key from a backup, or delete " + MarkerFile + " and " + TrustStoreFile + " to start a new pairing")

// Options locate and describe the identity.
type Options struct {
	DataDir  string
	CertPath string
	KeyPath  string
	// Brand and DeviceCode go into a new certificate (organisation and
	// common name), as evcc does (evcc f8b532c8a: server/eebus/certificate.go:16-18).
	Brand      string
	DeviceCode string
	// ShipID is the configured SHIP id; empty means generated once and kept
	// in ShipIDFile.
	ShipID string
}

// Identity is the loaded SHIP identity.
type Identity struct {
	Certificate tls.Certificate
	SKI         string
	ShipID      string
	// Created is true on the one start that created the certificate.
	Created bool
}

type marker struct {
	SKI     string    `json:"ski"`
	Created time.Time `json:"created"`
}

// LoadOrCreate loads the identity, or creates it when the data directory has
// never held one. It never overwrites an existing file.
func LoadOrCreate(opts Options) (*Identity, error) {
	if opts.DataDir == "" || opts.CertPath == "" || opts.KeyPath == "" {
		return nil, errors.New("identity: data directory, certificate and key path are required")
	}
	if err := os.MkdirAll(opts.DataDir, 0o700); err != nil {
		return nil, fmt.Errorf("identity: data directory: %w", err)
	}

	certExists, err := exists(opts.CertPath)
	if err != nil {
		return nil, err
	}
	keyExists, err := exists(opts.KeyPath)
	if err != nil {
		return nil, err
	}

	var id *Identity
	switch {
	case certExists && keyExists:
		id, err = load(opts)
	case certExists || keyExists:
		return nil, fmt.Errorf("%w (cert present: %t, key present: %t)", ErrIdentityLost, certExists, keyExists)
	default:
		if lost, lerr := identityExisted(opts.DataDir); lerr != nil {
			return nil, lerr
		} else if lost {
			return nil, ErrIdentityLost
		}
		id, err = create(opts)
	}
	if err != nil {
		return nil, err
	}

	if id.ShipID, err = shipID(opts); err != nil {
		return nil, err
	}
	return id, nil
}

func load(opts Options) (*Identity, error) {
	c, err := tls.LoadX509KeyPair(opts.CertPath, opts.KeyPath)
	if err != nil {
		return nil, fmt.Errorf("identity: load certificate and key: %w", err)
	}
	ski, err := eebus.SKI(c)
	if err != nil {
		return nil, err
	}
	m, err := readMarker(opts.DataDir)
	if err != nil {
		return nil, err
	}
	switch {
	case m == nil:
		// An identity from before the marker, or restored from a backup
		// without it: record it now.
		if err := writeMarker(opts.DataDir, ski); err != nil {
			return nil, err
		}
	case !strings.EqualFold(m.SKI, ski):
		return nil, fmt.Errorf("identity: certificate SKI %s differs from the recorded SKI %s in %s; "+
			"the certificate was replaced — restore the original or delete %s deliberately", ski, m.SKI, MarkerFile, MarkerFile)
	}
	return &Identity{Certificate: c, SKI: ski}, nil
}

func create(opts Options) (*Identity, error) {
	c, err := eebus.NewCertificate(opts.Brand, opts.DeviceCode)
	if err != nil {
		return nil, fmt.Errorf("identity: create certificate: %w", err)
	}
	ski, err := eebus.SKI(c)
	if err != nil {
		return nil, err
	}
	certPEM, keyPEM, err := EncodePEM(c)
	if err != nil {
		return nil, err
	}
	// Key first: a crash between the two writes leaves the key alone,
	// which the next start refuses instead of pairing with a new SKI.
	if err := writeNew(opts.KeyPath, keyPEM, 0o600); err != nil {
		return nil, err
	}
	if err := writeNew(opts.CertPath, certPEM, 0o644); err != nil {
		return nil, err
	}
	if err := writeMarker(opts.DataDir, ski); err != nil {
		return nil, err
	}
	return &Identity{Certificate: c, SKI: ski, Created: true}, nil
}

// EncodePEM encodes the certificate and its ECDSA key in the PEM form evcc
// keeps in its `eebus.certificate` settings (evcc f8b532c8a:
// server/eebus/certificate.go:22-60), so the identity can be handed to evcc
// (plan D7).
func EncodePEM(c tls.Certificate) (certPEM, keyPEM []byte, err error) {
	if len(c.Certificate) == 0 {
		return nil, nil, errors.New("identity: empty certificate")
	}
	k, ok := c.PrivateKey.(*ecdsa.PrivateKey)
	if !ok {
		return nil, nil, fmt.Errorf("identity: unsupported private key type %T", c.PrivateKey)
	}
	der, err := x509.MarshalECPrivateKey(k)
	if err != nil {
		return nil, nil, fmt.Errorf("identity: marshal key: %w", err)
	}
	certPEM = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: c.Certificate[0]})
	keyPEM = pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: der})
	return certPEM, keyPEM, nil
}

func identityExisted(dir string) (bool, error) {
	for _, name := range []string{MarkerFile, TrustStoreFile} {
		ok, err := exists(filepath.Join(dir, name))
		if err != nil || ok {
			return ok, err
		}
	}
	return false, nil
}

func readMarker(dir string) (*marker, error) {
	b, err := os.ReadFile(filepath.Join(dir, MarkerFile)) // #nosec G304 -- inside the operator-configured DATA_DIR
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil //nolint:nilnil // no marker is a valid state
	}
	if err != nil {
		return nil, fmt.Errorf("identity: read %s: %w", MarkerFile, err)
	}
	var m marker
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, fmt.Errorf("identity: parse %s: %w", MarkerFile, err)
	}
	return &m, nil
}

func writeMarker(dir, ski string) error {
	b, err := json.MarshalIndent(marker{SKI: ski, Created: time.Now().UTC()}, "", "  ")
	if err != nil {
		return err
	}
	return WriteFileAtomic(filepath.Join(dir, MarkerFile), append(b, '\n'), 0o600)
}

func shipID(opts Options) (string, error) {
	if s := strings.TrimSpace(opts.ShipID); s != "" {
		return s, nil
	}
	path := filepath.Join(opts.DataDir, ShipIDFile)
	b, err := os.ReadFile(path) // #nosec G304 -- inside the operator-configured DATA_DIR
	if err == nil {
		if s := strings.TrimSpace(string(b)); s != "" {
			return s, nil
		}
		return "", fmt.Errorf("identity: %s is empty", path)
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return "", fmt.Errorf("identity: read %s: %w", path, err)
	}
	r := make([]byte, 8)
	if _, err := rand.Read(r); err != nil {
		return "", err
	}
	// Shaped like evcc's "EVCC-<hex>" (evcc f8b532c8a: server/eebus/types.go:72-75).
	id := "EEBUS2MQTT-" + hex.EncodeToString(r)
	if err := writeNew(path, []byte(id+"\n"), 0o600); err != nil {
		return "", err
	}
	return id, nil
}

func exists(path string) (bool, error) {
	_, err := os.Stat(path)
	switch {
	case err == nil:
		return true, nil
	case errors.Is(err, fs.ErrNotExist):
		return false, nil
	default:
		return false, fmt.Errorf("identity: %w", err)
	}
}

// writeNew creates path with data and refuses to replace an existing file.
func writeNew(path string, data []byte, perm os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("identity: %w", err)
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm) // #nosec G304 -- operator-configured DATA_DIR / CERT_FILE / KEY_FILE
	if err != nil {
		return fmt.Errorf("identity: create %s: %w", path, err)
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return fmt.Errorf("identity: write %s: %w", path, err)
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return fmt.Errorf("identity: sync %s: %w", path, err)
	}
	return f.Close()
}

// WriteFileAtomic replaces path with data through a temporary file and a
// rename, so a crash never leaves a half-written file behind.
func WriteFileAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer func() { _ = os.Remove(name) }()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(name, perm); err != nil {
		return err
	}
	return os.Rename(name, path)
}
