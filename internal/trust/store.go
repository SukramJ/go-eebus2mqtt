// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

// Package trust is the bridge's trust store: the control boxes it trusts,
// the SHIP Pairing Service secret and the pairing replay ring buffer, kept
// in <DATA_DIR>/trust.json (notes/s7-s8-guard-spec.md §2).
//
// The store fails closed: a file that cannot be read or parsed is an
// error, never an empty store — an empty store would mint a new secret
// and forget every pairing.
package trust

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	shipapi "github.com/enbility/ship-go/api"

	"github.com/SukramJ/go-eebus2mqtt/internal/identity"
)

// Sources of a stored identity. REMOTE_SKI is "configured" and never
// stored (owner decision D6).
const (
	SourceConfigured     = "configured"
	SourceManual         = "manual"          // SKI typed on the pairing page
	SourceAccepted       = "accepted"        // a pending request accepted on the pairing page
	SourcePairingService = "pairing-service" // trusted by the SHIP Pairing Service
)

const (
	formatVersion = 1
	// secretBytes is the SHIP pairing secret length
	// (ship-go v0.7.0: api/shippairing.go:354-355; evcc f8b532c8a:
	// server/eebus/types.go:77-84).
	secretBytes = 16
)

// Entry is one trusted identity.
type Entry struct {
	shipapi.ServiceIdentity
	Source string    `json:"source"`
	Added  time.Time `json:"added"`
}

type ringBuffer struct {
	Entries   []shipapi.DigestEntry `json:"entries"`
	NextIndex int                   `json:"next_index"`
}

type file struct {
	Version    int        `json:"version"`
	Secret     string     `json:"secret"`
	Identities []Entry    `json:"identities"`
	RingBuffer ringBuffer `json:"ring_buffer"`
}

// Store is the trust store. It is safe for concurrent use; it implements
// shipapi.RingBufferPersistence.
type Store struct {
	path string
	mu   sync.Mutex
	f    file
}

var _ shipapi.RingBufferPersistence = (*Store)(nil)

// Open loads <dataDir>/trust.json or, when it does not exist, creates it
// with a new secret. Call it only after identity.LoadOrCreate succeeded: a
// trust store without the key it belongs to is identity.ErrIdentityLost on
// the next start.
func Open(dataDir string) (*Store, error) {
	s := &Store{path: filepath.Join(dataDir, identity.TrustStoreFile)}
	b, err := os.ReadFile(s.path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		secret := make([]byte, secretBytes)
		if _, err := rand.Read(secret); err != nil {
			return nil, fmt.Errorf("trust: secret: %w", err)
		}
		s.f = file{Version: formatVersion, Secret: hex.EncodeToString(secret)}
		if err := s.save(); err != nil {
			return nil, err
		}
		return s, nil
	case err != nil:
		return nil, fmt.Errorf("trust: read %s: %w", s.path, err)
	}
	if err := json.Unmarshal(b, &s.f); err != nil {
		return nil, fmt.Errorf("trust: %s does not parse: %w", s.path, err)
	}
	if s.f.Version != formatVersion {
		return nil, fmt.Errorf("trust: %s has version %d, want %d", s.path, s.f.Version, formatVersion)
	}
	if sec, err := hex.DecodeString(s.f.Secret); err != nil || len(sec) != secretBytes {
		return nil, fmt.Errorf("trust: %s holds no valid pairing secret", s.path)
	}
	return s, nil
}

// Path is the store's file.
func (s *Store) Path() string { return s.path }

// Secret is the SHIP Pairing Service secret, created once and kept even
// while PAIRING_SERVICE is off.
func (s *Store) Secret() shipapi.PairingSecret {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, _ := hex.DecodeString(s.f.Secret) // validated in Open
	return shipapi.PairingSecret(b)
}

// Identities returns a copy of the stored identities.
func (s *Store) Identities() []Entry {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.f.Identities)
}

// key identifies an entry: its SKI, or its SHIP id while a pairing-service
// identity has no SKI yet (ship-go: api/service_identity.go:15-20).
func key(id shipapi.ServiceIdentity) string {
	if id.SKI != "" {
		return "ski:" + strings.ToLower(id.SKI)
	}
	return "ship:" + id.ShipID
}

// Upsert stores e (replacing an entry with the same SKI or SHIP id) and
// saves. A failed save leaves the store as it was.
func (s *Store) Upsert(e Entry) error {
	if key(e.ServiceIdentity) == "ship:" {
		return errors.New("trust: identity without SKI and SHIP id")
	}
	e.SKI = strings.ToLower(e.SKI)
	s.mu.Lock()
	defer s.mu.Unlock()
	old := slices.Clone(s.f.Identities)
	i := slices.IndexFunc(s.f.Identities, func(x Entry) bool { return key(x.ServiceIdentity) == key(e.ServiceIdentity) })
	if i >= 0 {
		if e.Added.IsZero() {
			e.Added = s.f.Identities[i].Added
		}
		s.f.Identities[i] = e
	} else {
		s.f.Identities = append(s.f.Identities, e)
	}
	if err := s.save(); err != nil {
		s.f.Identities = old
		return err
	}
	return nil
}

// Remove deletes the entry matching id and saves; it reports whether one
// was stored.
func (s *Store) Remove(id shipapi.ServiceIdentity) (Entry, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := slices.IndexFunc(s.f.Identities, func(x Entry) bool {
		return key(x.ServiceIdentity) == key(id) ||
			(id.ShipID != "" && x.ShipID == id.ShipID) || (id.SKI != "" && strings.EqualFold(x.SKI, id.SKI))
	})
	if i < 0 {
		return Entry{}, false, nil
	}
	old := slices.Clone(s.f.Identities)
	e := s.f.Identities[i]
	s.f.Identities = slices.Delete(s.f.Identities, i, i+1)
	if err := s.save(); err != nil {
		s.f.Identities = old
		return Entry{}, false, err
	}
	return e, true, nil
}

// LoadRingBuffer implements shipapi.RingBufferPersistence: no data is
// (nil, 0, nil) (ship-go: api/shippairing.go:207-209).
func (s *Store) LoadRingBuffer() ([]shipapi.DigestEntry, int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.f.RingBuffer.Entries), s.f.RingBuffer.NextIndex, nil
}

// SaveRingBuffer implements shipapi.RingBufferPersistence; atomic.
func (s *Store) SaveRingBuffer(entries []shipapi.DigestEntry, nextIndex int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	old := s.f.RingBuffer
	s.f.RingBuffer = ringBuffer{Entries: slices.Clone(entries), NextIndex: nextIndex}
	if err := s.save(); err != nil {
		s.f.RingBuffer = old
		return err
	}
	return nil
}

// save writes the file atomically with mode 0600; callers hold mu (or own s).
func (s *Store) save() error {
	// The secret belongs in this 0600 file; it is the store's purpose.
	b, err := json.MarshalIndent(s.f, "", "  ") // #nosec G117 -- the pairing secret is persisted on purpose (spec §2)
	if err != nil {
		return fmt.Errorf("trust: encode: %w", err)
	}
	if err := identity.WriteFileAtomic(s.path, append(b, '\n'), 0o600); err != nil {
		return fmt.Errorf("trust: save %s: %w", s.path, err)
	}
	return nil
}
