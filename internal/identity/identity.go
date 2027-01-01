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

	"github.com/SukramJ/go-eebus2mqtt/internal/atomicfile"
	"github.com/SukramJ/go-eebus2mqtt/internal/eebus"
)

// File names inside the data directory.
const (
	// MarkerFile records that an identity was created, with its SKI. Its
	// presence without the certificate or key is a start-up error.
	MarkerFile = "identity.json"
	// TrustStoreFile is the trust store of internal/trust; its presence also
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
	// TrustStore is true when this identity has had a trust store
	// (RecordTrustStore): one that is missing now was lost.
	TrustStore bool
	// Notes say what the load repaired or could not complete, for the log.
	Notes []string
}

// NotAfter is the end of the certificate's validity, zero when it does not
// parse.
func (id *Identity) NotAfter() time.Time {
	if id == nil || len(id.Certificate.Certificate) == 0 {
		return time.Time{}
	}
	leaf, err := x509.ParseCertificate(id.Certificate.Certificate[0])
	if err != nil {
		return time.Time{}
	}
	return leaf.NotAfter
}

// marker is the content of MarkerFile. Releases before 0.1.11 write and know
// the first two fields only.
type marker struct {
	SKI     string    `json:"ski"`
	Created time.Time `json:"created"`
	// ShipID is the generated SHIP id, in case ShipIDFile is lost.
	ShipID string `json:"ship_id,omitempty"`
	// TrustStore records that the trust store was created.
	TrustStore bool `json:"trust_store,omitempty"`
	// Importing is the SKI of an import that is replacing the files.
	Importing string `json:"importing,omitempty"`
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
	for _, p := range []string{
		opts.CertPath, opts.KeyPath, filepath.Join(opts.DataDir, MarkerFile),
		filepath.Join(opts.DataDir, TrustStoreFile), filepath.Join(opts.DataDir, ShipIDFile),
	} {
		atomicfile.RemoveLeftovers(p)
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
	var m *marker
	switch {
	case certExists && keyExists:
		id, m, err = load(opts)
	case certExists || keyExists:
		lost, lerr := identityExisted(opts.DataDir)
		if lerr != nil {
			return nil, lerr
		}
		err = fmt.Errorf("%w (cert present: %t, key present: %t)", ErrIdentityLost, certExists, keyExists)
		if !lost {
			lone := opts.KeyPath
			if certExists {
				lone = opts.CertPath
			}
			err = fmt.Errorf("%w; no identity was recorded here: if this is not half a restored backup, "+
				"the first start was cut off, then delete %s and start again", err, lone)
		}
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
	if err := id.complete(opts, m); err != nil {
		return nil, err
	}
	return id, nil
}

// complete reads or draws the SHIP id and brings the marker up to date. m is
// the marker that was found, nil for none.
func (id *Identity) complete(opts Options, m *marker) error {
	want := marker{Created: time.Now().UTC()}
	if m != nil {
		want = *m
	}
	want.SKI, want.Importing = id.SKI, ""
	id.TrustStore = want.TrustStore
	var drawn bool
	var err error
	if id.ShipID, drawn, err = shipID(opts, want.ShipID); err != nil {
		return err
	}
	if strings.TrimSpace(opts.ShipID) == "" {
		switch {
		case !drawn:
		case id.ShipID == want.ShipID:
			id.Notes = append(id.Notes, ShipIDFile+" was missing or empty; the SHIP id recorded in "+MarkerFile+" is used")
		case !id.Created:
			id.Notes = append(id.Notes, ShipIDFile+" was missing: the bridge has a new SHIP id; restore the file from a backup if the control box does not connect any more")
		}
		want.ShipID = id.ShipID
	}
	if m != nil && *m == want {
		return nil
	}
	if err := writeMarker(opts.DataDir, want); err != nil {
		if m == nil {
			return err
		}
		id.Notes = append(id.Notes, "not recorded, tried again at the next start: "+err.Error())
	}
	return nil
}

func load(opts Options) (*Identity, *marker, error) {
	m, err := readMarker(opts.DataDir)
	if err != nil {
		return nil, nil, err
	}
	var notes []string
	c, err := tls.LoadX509KeyPair(opts.CertPath, opts.KeyPath)
	if err != nil && m != nil {
		// Two files that do not belong together are an import that was cut
		// off; its copies have what the marker names.
		if from, uerr := undoImport(opts.CertPath, opts.KeyPath, m.SKI); uerr != nil {
			return nil, nil, fmt.Errorf("identity: load certificate and key: %w; %w", err, uerr)
		} else if from != "" {
			notes = append(notes, "an import of a certificate was cut off; the certificate and key from before it are back, from "+from)
			c, err = tls.LoadX509KeyPair(opts.CertPath, opts.KeyPath)
		}
	}
	if err != nil {
		return nil, nil, fmt.Errorf("identity: load certificate and key: %w", err)
	}
	ski, err := eebus.SKI(c)
	if err != nil {
		return nil, nil, err
	}
	// Without a marker this is an identity from before the marker, or one
	// restored from a backup without it: complete records it.
	if m != nil && !strings.EqualFold(m.SKI, ski) && !strings.EqualFold(m.Importing, ski) {
		return nil, nil, fmt.Errorf("identity: certificate SKI %s differs from the recorded SKI %s in %s; "+
			"the certificate was replaced — restore the original or delete %s deliberately", ski, m.SKI, MarkerFile, MarkerFile)
	}
	return &Identity{Certificate: c, SKI: ski, Notes: notes}, m, nil
}

// RecordTrustStore notes in the marker that this identity has a trust store.
func RecordTrustStore(dataDir string) error {
	m, err := readMarker(dataDir)
	if err != nil {
		return err
	}
	if m == nil || m.TrustStore {
		return nil
	}
	m.TrustStore = true
	return writeMarker(dataDir, *m)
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
		// This call made the key a moment ago, and nobody knows it: alone it
		// would only stop the next start.
		_ = os.Remove(opts.KeyPath)
		return nil, err
	}
	return &Identity{Certificate: c, SKI: ski, Created: true}, nil
}

// EncodePEM encodes the certificate and its ECDSA key in the PEM form evcc
// keeps in its `eebus.certificate` settings (evcc f8b532c8a:
// server/eebus/certificate.go:22-60), so the identity can be handed to evcc.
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

func writeMarker(dir string, m marker) error {
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	if err := atomicfile.Write(filepath.Join(dir, MarkerFile), append(b, '\n'), 0o600); err != nil {
		return fmt.Errorf("identity: write %s: %w", MarkerFile, err)
	}
	return nil
}

// shipID is the configured SHIP id, else the one of ShipIDFile. When the file
// is missing or empty it is written again, with the recorded id or, without
// one, a new one; drawn reports that.
func shipID(opts Options, recorded string) (id string, drawn bool, err error) {
	if s := strings.TrimSpace(opts.ShipID); s != "" {
		return s, false, nil
	}
	path := filepath.Join(opts.DataDir, ShipIDFile)
	b, err := os.ReadFile(path) // #nosec G304 -- inside the operator-configured DATA_DIR
	if err == nil {
		if s := strings.TrimSpace(string(b)); s != "" {
			return s, false, nil
		}
		if recorded == "" {
			return "", false, fmt.Errorf("identity: %s is empty", path)
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return "", false, fmt.Errorf("identity: read %s: %w", path, err)
	}
	if id = recorded; id == "" {
		r := make([]byte, 8)
		if _, err := rand.Read(r); err != nil {
			return "", false, err
		}
		// Shaped like evcc's "EVCC-<hex>" (evcc f8b532c8a: server/eebus/types.go:72-75).
		id = "EEBUS2MQTT-" + hex.EncodeToString(r)
	}
	// A recorded id works without its file, which the next start writes again.
	if err := atomicfile.Write(path, []byte(id+"\n"), 0o600); err != nil && recorded == "" {
		return "", false, fmt.Errorf("identity: write %s: %w", path, err)
	}
	return id, true, nil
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

// writeNew creates path with data, whole or not at all, and refuses to
// replace an existing file.
func writeNew(path string, data []byte, perm os.FileMode) error {
	switch there, err := exists(path); {
	case err != nil:
		return err
	case there:
		return fmt.Errorf("identity: create %s: %w", path, fs.ErrExist)
	}
	if err := atomicfile.Write(path, data, perm); err != nil {
		return fmt.Errorf("identity: create %s: %w", path, err)
	}
	return nil
}
