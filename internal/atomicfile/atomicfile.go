// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

// Package atomicfile replaces files so that a crash or a power cut leaves the
// old or the new one, never a torn one.
package atomicfile

import (
	"os"
	"path/filepath"
)

// Write replaces path with data through a temporary file and a rename, and
// has the directory written too: without that a power cut can bring the old
// file back after Write has returned.
func Write(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, pattern(path))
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
	if err := os.Rename(name, path); err != nil {
		return err
	}
	syncDir(dir)
	return nil
}

// Move renames from to path, on the same file system, and has the directory
// written.
func Move(from, path string) error {
	if err := os.Rename(from, path); err != nil {
		return err
	}
	syncDir(filepath.Dir(path))
	return nil
}

// RemoveLeftovers deletes the temporary files a killed Write left beside
// path. Call it before anything writes path.
func RemoveLeftovers(path string) {
	left, _ := filepath.Glob(filepath.Join(filepath.Dir(path), pattern(path)))
	for _, name := range left {
		_ = os.Remove(name)
	}
}

// pattern is the name of path's temporary files, for CreateTemp and Glob.
func pattern(path string) string { return "." + filepath.Base(path) + ".*" }

// syncDir is best effort: the file is in place, and not every system can sync
// a directory.
func syncDir(dir string) {
	d, err := os.Open(dir) //nolint:gosec // the directory of a file the caller names
	if err != nil {
		return
	}
	_ = d.Sync()
	_ = d.Close()
}
