// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

// Package trust is the bridge's trust store: the control boxes it trusts,
// the SHIP Pairing Service secret and the pairing replay ring buffer, kept
// in <DATA_DIR>/trust.json.
//
// The store fails closed: a file that cannot be read or parsed is an
// error, never an empty store — an empty store would mint a new secret
// and forget every pairing.
package trust

import (
	"cmp"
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

	"github.com/SukramJ/go-eebus2mqtt/internal/atomicfile"
	"github.com/SukramJ/go-eebus2mqtt/internal/identity"
)

// Sources of a stored identity. REMOTE_SKI is "configured" and never
// stored.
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
	// unsaved is why the file does not hold the list yet, nil when it does.
	unsaved error
}

// ErrStoreLost is returned when the trust store is missing although the
// identity has had one.
var ErrStoreLost = errors.New("trust: the list of trusted control boxes is missing")

var _ shipapi.RingBufferPersistence = (*Store)(nil)

// CheckPresent refuses a data directory whose trust store is gone: Open would
// make an empty one in its place, and no box would be trusted any more.
func CheckPresent(dataDir string) error {
	path := filepath.Join(dataDir, identity.TrustStoreFile)
	if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
		return nil // what Open cannot read it reports itself
	}
	return fmt.Errorf("%w: restore %s from a backup, or delete %s to pair every control box again "+
		"(the certificate and the SKI stay)", ErrStoreLost, path, filepath.Join(dataDir, identity.MarkerFile))
}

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

// sameBox reports whether two identities are one box, by what a certificate
// proves: the SKI where both have it, else the fingerprint. known is false when
// they have neither in common. A box of the Pairing Service has no SKI before it
// connects (ship-go: api/service_identity.go:15-20).
func sameBox(a, b shipapi.ServiceIdentity) (same, known bool) {
	switch {
	case a.SKI != "" && b.SKI != "":
		return strings.EqualFold(a.SKI, b.SKI), true
	case a.Fingerprint != "" && b.Fingerprint != "":
		return strings.EqualFold(a.Fingerprint, b.Fingerprint), true
	}
	return false, false
}

// complete fills what id does not say from what is known of the same box.
func complete(id, known shipapi.ServiceIdentity) shipapi.ServiceIdentity {
	id.SKI = strings.ToLower(cmp.Or(id.SKI, known.SKI))
	id.ShipID = cmp.Or(id.ShipID, known.ShipID)
	id.Fingerprint = cmp.Or(id.Fingerprint, known.Fingerprint)
	id.PairingType = cmp.Or(id.PairingType, known.PairingType)
	return id
}

// take removes the entries of box id from the list, and those that are the same
// box as one of them, and returns them. With shipID the SHIP id decides where
// neither SKI nor fingerprint can: good enough to end trust, not to join two
// entries, because a device states its SHIP id itself. Callers hold mu.
func (s *Store) take(id shipapi.ServiceIdentity, shipID bool) []Entry {
	var out []Entry
	for look := []shipapi.ServiceIdentity{id}; len(look) > 0; look = look[1:] {
		var rest []Entry
		for _, x := range s.f.Identities {
			same, known := sameBox(x.ServiceIdentity, look[0])
			if same || shipID && !known && x.ShipID != "" && x.ShipID == look[0].ShipID {
				out = append(out, x)
				look = append(look, x.ServiceIdentity)
			} else {
				rest = append(rest, x)
			}
		}
		s.f.Identities = rest
	}
	return out
}

// Upsert stores e in place of the entries of the same box, keeping what they
// know of it and e does not, and saves. An IPv4 address typed anew or left
// empty on the pairing page replaces the old one. A failed save leaves the
// store as it was.
func (s *Store) Upsert(e Entry) error {
	return s.upsert(e, false)
}

// upsert is Upsert; with keep a failed save keeps the change, see keepOr.
func (s *Store) upsert(e Entry, keep bool) error {
	if e.SKI == "" && e.ShipID == "" {
		return errors.New("trust: identity without SKI and SHIP id")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	old := slices.Clone(s.f.Identities)
	e.SKI = strings.ToLower(e.SKI)
	for _, x := range s.take(e.ServiceIdentity, false) {
		e.ServiceIdentity = complete(e.ServiceIdentity, x.ServiceIdentity)
		if e.Source != SourceManual {
			e.IPv4 = cmp.Or(e.IPv4, x.IPv4)
		}
		if e.Added.IsZero() {
			e.Added = x.Added
		}
	}
	s.f.Identities = append(s.f.Identities, e)
	return s.keepOr(old, keep)
}

// Learn completes the stored entry of box id with what its connection has
// shown, and makes several entries of the box one. It adds no box. It reports
// whether the store has changed; a failed save keeps the change.
func (s *Store) Learn(id shipapi.ServiceIdentity) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	old := slices.Clone(s.f.Identities)
	found := s.take(id, false)
	if len(found) == 0 {
		s.f.Identities = old
		return false, nil
	}
	e := found[0]
	for _, x := range found[1:] {
		e.ServiceIdentity = complete(e.ServiceIdentity, x.ServiceIdentity)
		e.IPv4 = cmp.Or(e.IPv4, x.IPv4)
	}
	e.ServiceIdentity = complete(e.ServiceIdentity, id)
	if len(found) == 1 && e == found[0] {
		s.f.Identities = old
		return false, nil
	}
	s.f.Identities = append(s.f.Identities, e)
	return true, s.keepOr(old, true)
}

// Remove deletes every entry of box id and saves; it returns them, none when
// the box is not stored.
func (s *Store) Remove(id shipapi.ServiceIdentity) ([]Entry, error) {
	return s.remove(id, false)
}

// remove is Remove; with keep a failed save keeps the change, see keepOr.
func (s *Store) remove(id shipapi.ServiceIdentity, keep bool) ([]Entry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	old := slices.Clone(s.f.Identities)
	removed := s.take(id, true)
	if len(removed) == 0 {
		s.f.Identities = old
		return nil, nil
	}
	if err := s.keepOr(old, keep); err != nil {
		if keep {
			return removed, err
		}
		return nil, err
	}
	return removed, nil
}

// keepOr saves. When that fails, a change the user asked for is undone, and
// they get the error. One the library has made already is in force whatever
// the disk does: it stays, and every later save holds it (Flush). Callers
// hold mu.
func (s *Store) keepOr(old []Entry, keep bool) error {
	err := s.save()
	switch {
	case err == nil:
	case keep:
		s.unsaved = err
	default:
		s.f.Identities = old
	}
	return err
}

// Flush saves what an earlier save could not, and returns why it still can't.
func (s *Store) Flush() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.unsaved == nil {
		return nil
	}
	if err := s.save(); err != nil {
		s.unsaved = err
	}
	return s.unsaved
}

// Unsaved is why the file does not hold the trusted boxes as they are in
// force, nil when it does.
func (s *Store) Unsaved() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.unsaved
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
	b, err := json.MarshalIndent(s.f, "", "  ") // #nosec G117 -- the pairing secret is persisted on purpose
	if err != nil {
		return fmt.Errorf("trust: encode: %w", err)
	}
	if err := atomicfile.Write(s.path, append(b, '\n'), 0o600); err != nil {
		return fmt.Errorf("trust: save %s: %w", s.path, err)
	}
	s.unsaved = nil
	return nil
}
