// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package limitlog

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

var t0 = time.Date(2026, 12, 22, 10, 15, 30, 123e6, time.UTC)

func clock(at time.Time) func() time.Time { return func() time.Time { return at } }

// faultFile fails or blocks the writes of a real file.
type faultFile struct {
	File
	fail  *atomic.Bool
	block <-chan struct{}
}

func (f faultFile) Write(b []byte) (int, error) {
	if f.block != nil {
		<-f.block
	}
	if f.fail != nil && f.fail.Load() {
		return 0, syscall.ENOSPC
	}
	return f.File.Write(b)
}

// failingWhile opens real files whose writes fail while fail is set.
func failingWhile(fail *atomic.Bool) OpenFunc {
	return func(path string) (File, error) {
		f, err := openFile(path)
		return faultFile{File: f, fail: fail}, err
	}
}

func numbered(i int) Record {
	return Record{Time: t0, UseCase: "lpc", Kind: KindLimit, Reason: fmt.Sprintf("r%d", i)}
}

func monthFile(dir, month string) string {
	return filepath.Join(dir, "limitlog", "limits-"+month+".csv")
}

func readLines(t *testing.T, path string) []string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	s, ok := strings.CutSuffix(string(b), "\n")
	if !ok {
		t.Fatalf("%s does not end in a line break: %q", path, b)
	}
	return strings.Split(s, "\n")
}

func closeLog(t *testing.T, l *Log) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := l.Close(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestAppend_SurvivesReopen(t *testing.T) {
	dir := t.TempDir()
	l := Open(Options{Dir: dir, Now: clock(t0)})
	for i := range 3 {
		l.Append(numbered(i))
	}
	closeLog(t, l)
	first := readLines(t, monthFile(dir, "2026-12"))

	l = Open(Options{Dir: dir, Now: clock(t0)})
	l.Append(numbered(3))
	closeLog(t, l)
	all := readLines(t, monthFile(dir, "2026-12"))
	if len(first) != 4 || len(all) != 5 || strings.Join(all[:4], "\n") != strings.Join(first, "\n") {
		t.Fatalf("before the reopen %q, after %q", first, all)
	}
}

func TestAppend_NeverBlocks(t *testing.T) {
	block := make(chan struct{})
	l := Open(Options{Dir: t.TempDir(), Now: clock(t0), Open: func(path string) (File, error) {
		f, err := openFile(path)
		return faultFile{File: f, block: block}, err
	}})
	returned := make(chan struct{})
	t.Cleanup(func() {
		close(block)
		select {
		case <-returned:
			closeLog(t, l)
		default: // an Append that hangs holds the log: closing would hang too
		}
	})

	go func() {
		defer close(returned)
		for i := range 5000 {
			l.Append(numbered(i))
		}
	}()
	select {
	case <-returned:
	case <-time.After(time.Second):
		t.Fatal("5000 appends did not return within 1 s on a blocked disk")
	}
	if l.Lost() == 0 {
		t.Fatal("no row counted as lost")
	}
}

func TestWriteError_BacklogAndGap(t *testing.T) {
	for _, tc := range []struct{ rows, written, lost int }{{5, 5, 0}, {2000, 1024, 976}} {
		t.Run(fmt.Sprintf("%d rows", tc.rows), func(t *testing.T) {
			dir := t.TempDir()
			var fail atomic.Bool
			fail.Store(true)
			l := Open(Options{Dir: dir, Now: clock(t0), Open: failingWhile(&fail)})
			for i := range tc.rows {
				l.Append(numbered(i))
				// Empty the queue before it is full: only the backlog
				// may lose rows here.
				if i%500 == 499 || i == tc.rows-1 {
					if err := l.Flush(context.Background()); err == nil {
						t.Fatal("flush on a full disk reported no error")
					}
				}
			}
			if h := l.Health(); h.OK || h.Error == "" || h.Lost != tc.lost {
				t.Fatalf("while failing: %+v, want failing with %d lost", h, tc.lost)
			}

			fail.Store(false)
			if err := l.Flush(context.Background()); err != nil {
				t.Fatal(err)
			}
			if h := l.Health(); !h.OK || h.Error != "" {
				t.Fatalf("after recovery: %+v", h)
			}
			closeLog(t, l)

			lines := readLines(t, monthFile(dir, "2026-12"))
			want := 1 + tc.written
			if tc.lost > 0 {
				want++
			}
			if len(lines) != want {
				t.Fatalf("%d lines, want %d", len(lines), want)
			}
			for i, line := range lines[1 : 1+tc.written] {
				if r, err := parseLine([]byte(line)); err != nil || r.Reason != fmt.Sprintf("r%d", i) {
					t.Fatalf("row %d: %q %v", i, line, err)
				}
			}
			if tc.lost > 0 {
				gap, err := parseLine([]byte(lines[len(lines)-1]))
				if err != nil || gap.Kind != KindGap || !strings.HasPrefix(gap.Reason, fmt.Sprintf("%d rows lost; ", tc.lost)) {
					t.Fatalf("last line %q, want a gap row naming %d", lines[len(lines)-1], tc.lost)
				}
			}
		})
	}
}

func TestOpen_UnusableDirNeverFails(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "limitlog"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	l := Open(Options{Dir: dir, Now: clock(t0)})
	if l == nil {
		t.Fatal("Open returned no log")
	}
	if h := l.Health(); h.OK || h.Error == "" {
		t.Fatalf("health %+v, want failing", h)
	}
	l.Append(numbered(0))
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := l.Close(ctx); err == nil {
		t.Fatal("Close reported no error for a row it could not write")
	}
}

func TestRecent(t *testing.T) {
	dir := t.TempDir()
	var fail atomic.Bool
	fail.Store(true)
	l := Open(Options{Dir: dir, Now: clock(t0), Open: failingWhile(&fail)})
	for i := range 60 {
		l.Append(numbered(i))
	}
	newestTen := func(l *Log) {
		t.Helper()
		got := make([]string, 0, 10)
		for _, r := range l.Recent(10) {
			got = append(got, r.Reason)
		}
		if want := "r59 r58 r57 r56 r55 r54 r53 r52 r51 r50"; strings.Join(got, " ") != want {
			t.Fatalf("Recent(10) = %q, want %s", got, want)
		}
	}
	newestTen(l) // nothing is on the disk

	fail.Store(false)
	closeLog(t, l)
	l = Open(Options{Dir: dir, Now: clock(t0)})
	defer closeLog(t, l)
	newestTen(l) // preloaded from the file
}
