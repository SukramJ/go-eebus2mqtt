// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package trace

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

// stateFile keeps the switch across a restart, inside the trace directory.
const stateFile = "state.json"

// savedState is the content of stateFile. Until is absent when the trace is
// off or TRACE_ENABLE holds it on.
type savedState struct {
	On     bool      `json:"on"`
	Until  time.Time `json:"until,omitzero"`
	Source string    `json:"source"`
}

// loadState reads the state file; a missing one means off.
func loadState(dir string) (savedState, error) {
	path := filepath.Join(dir, stateFile)
	b, err := os.ReadFile(path) //nolint:gosec // a fixed name in the data directory
	if errors.Is(err, fs.ErrNotExist) {
		return savedState{}, nil
	}
	if err != nil {
		return savedState{}, fmt.Errorf("trace: read state: %w", err)
	}
	var s savedState
	if err := json.Unmarshal(b, &s); err != nil {
		return savedState{}, fmt.Errorf("trace: parse %s: %w", path, err)
	}
	return s, nil
}

func saveState(dir string, s savedState) error {
	s.Until = s.Until.Round(0)
	b, err := json.Marshal(s)
	if err != nil {
		return fmt.Errorf("trace: encode state: %w", err)
	}
	if err := writeFileAtomic(filepath.Join(dir, stateFile), append(b, '\n'), 0o600); err != nil {
		return fmt.Errorf("trace: write state: %w", err)
	}
	return nil
}

// writeFileAtomic is the copy of failsafe's function of that name: a crash
// leaves the old or the new file, never a torn one.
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
