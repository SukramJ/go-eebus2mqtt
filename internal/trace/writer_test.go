// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package trace

import (
	"bytes"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestRotate(t *testing.T) {
	const maxSize, maxFiles, messages = 1024, 3, 60
	dir := t.TempDir()
	clock := &fakeClock{}
	r := Open(Options{Dir: dir, MaxSize: maxSize, MaxFiles: maxFiles, Always: true, Now: clock.now})
	renamed := func() []string {
		t.Helper()
		names, err := filepath.Glob(filepath.Join(dir, "trace", "trace-*.jsonl"))
		if err != nil {
			t.Fatal(err)
		}
		slices.Sort(names)
		return names
	}

	var oldest string
	for i := range messages {
		clock.advance(time.Second)
		r.Message(KindRecv, "ski", fmt.Sprintf("%02d %s", i, strings.Repeat("x", 200)))
		flush(t, r)
		names := renamed()
		if len(names) > maxFiles {
			t.Fatalf("%d renamed files, want at most %d", len(names), maxFiles)
		}
		if oldest == "" && len(names) > 0 {
			oldest = names[0]
		}
	}
	closeRecorder(t, r)

	names := renamed()
	if len(names) != maxFiles {
		t.Fatalf("%d renamed files, want %d", len(names), maxFiles)
	}
	if slices.Contains(names, oldest) {
		t.Errorf("the oldest file %s is still there", oldest)
	}
	var texts []string
	for _, path := range append(names, current(dir)) {
		b := readFile(t, path)
		if len(b) > maxSize || !bytes.HasSuffix(b, []byte("\n")) {
			t.Errorf("%s: %d bytes, complete last line %v", path, len(b), bytes.HasSuffix(b, []byte("\n")))
		}
		recs := records(t, path) // fails on a split record
		if recs[0].K != KindHeader {
			t.Errorf("%s starts with %s, not a header", path, recs[0].K)
		}
		for _, rec := range ofKind(recs, KindRecv) {
			texts = append(texts, (*rec.Text)[:2])
		}
	}
	// The files kept hold the newest messages without a hole.
	for i, text := range texts {
		if want := fmt.Sprintf("%02d", messages-len(texts)+i); text != want {
			t.Fatalf("message %s where %s is expected", text, want)
		}
	}
}
