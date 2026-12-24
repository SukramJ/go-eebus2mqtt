// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

// Package failsafe keeps the failsafe values the control box writes, so they
// survive a restart. The configured values are presets: once the box has
// written a value, the written value wins (plan C3; facts §9 C3 — the LPC
// specification recommends that a CS keeps them across a restart, evcc does
// not).
package failsafe

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"time"
)

// File is the store's file name inside the data directory.
const File = "failsafe.json"

// Bounds of the failsafe duration minimum (plan §7, FAILSAFE_DURATION_MINIMUM).
const (
	MinDuration = 2 * time.Hour
	MaxDuration = 24 * time.Hour
)

// Values are the failsafe settings in force. ProductionLimit is nil when
// no failsafe production limit is known.
type Values struct {
	ConsumptionLimit float64
	ProductionLimit  *float64
	DurationMinimum  time.Duration
}

// Written holds what the box wrote; a nil field was never written.
type Written struct {
	ConsumptionLimit *float64 `json:"consumption_limit_w,omitempty"`
	ProductionLimit  *float64 `json:"production_limit_w,omitempty"`
	// DurationMinimum is stored in seconds.
	DurationMinimum *int64    `json:"duration_minimum_s,omitempty"`
	Updated         time.Time `json:"updated"`
}

// Resolve returns the values in force: each written value replaces its preset.
func Resolve(preset Values, w Written) Values {
	v := preset
	if w.ConsumptionLimit != nil {
		v.ConsumptionLimit = *w.ConsumptionLimit
	}
	if w.ProductionLimit != nil {
		p := *w.ProductionLimit
		v.ProductionLimit = &p
	}
	if w.DurationMinimum != nil {
		v.DurationMinimum = time.Duration(*w.DurationMinimum) * time.Second
	}
	return v
}

// Store reads and writes File in a data directory.
type Store struct {
	path string
}

// NewStore returns the store of dataDir.
func NewStore(dataDir string) *Store {
	return &Store{path: filepath.Join(dataDir, File)}
}

// Path is the store's file.
func (s *Store) Path() string { return s.path }

// Load returns what the box wrote. A missing file means nothing was
// written. A file that does not parse or holds an invalid value is an
// error: the bridge must not start on a failsafe value it cannot trust.
func (s *Store) Load() (Written, error) {
	b, err := os.ReadFile(s.path)
	if errors.Is(err, fs.ErrNotExist) {
		return Written{}, nil
	}
	if err != nil {
		return Written{}, fmt.Errorf("failsafe: read %s: %w", s.path, err)
	}
	var w Written
	if err := json.Unmarshal(b, &w); err != nil {
		return Written{}, fmt.Errorf("failsafe: parse %s: %w", s.path, err)
	}
	if err := w.validate(); err != nil {
		return Written{}, fmt.Errorf("failsafe: %s: %w", s.path, err)
	}
	return w, nil
}

// Save replaces the file atomically.
func (s *Store) Save(w Written) error {
	if err := w.validate(); err != nil {
		return fmt.Errorf("failsafe: %w", err)
	}
	if w.Updated.IsZero() {
		w.Updated = time.Now().UTC()
	}
	b, err := json.MarshalIndent(w, "", "  ")
	if err != nil {
		return err
	}
	if err := writeFileAtomic(s.path, append(b, '\n'), 0o600); err != nil {
		return fmt.Errorf("failsafe: write %s: %w", s.path, err)
	}
	return nil
}

func (w Written) validate() error {
	for name, p := range map[string]*float64{
		"consumption_limit_w": w.ConsumptionLimit,
		"production_limit_w":  w.ProductionLimit,
	} {
		if p != nil && (math.IsNaN(*p) || math.IsInf(*p, 0) || *p < 0) {
			return fmt.Errorf("%s: %v is not a non-negative number of watts", name, *p)
		}
	}
	if w.DurationMinimum != nil {
		d := time.Duration(*w.DurationMinimum) * time.Second
		if d < MinDuration || d > MaxDuration {
			return fmt.Errorf("duration_minimum_s: %s is outside %s..%s", d, MinDuration, MaxDuration)
		}
	}
	return nil
}

// writeFileAtomic writes data to a temporary file in path's directory and
// renames it over path, so a crash leaves the old or the new file, never a
// torn one. The same steps as identity.WriteFileAtomic; a copy, because
// identity imports internal/eebus, which imports this package.
func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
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
