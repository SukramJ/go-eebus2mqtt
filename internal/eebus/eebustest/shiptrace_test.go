// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package eebustest

import (
	"fmt"
	"net"
	"strings"
	"testing"
)

// A port served on 127.0.0.1 only is not free for a SHIP service, although
// macOS allows the wildcard bind.
func TestProbePort_ServedOnLoopback(t *testing.T) {
	t.Parallel()
	var lc net.ListenConfig
	l, err := lc.Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := l.Addr().String()
	if port, err := probePort(address); err == nil {
		t.Errorf("port %d is served and reported as free", port)
	}
	_ = l.Close()
	if _, err := probePort(address); err != nil {
		t.Errorf("the port is no longer served: %v", err)
	}
}

func TestShipTrace_KeepsTheNewestLines(t *testing.T) {
	t.Parallel()
	s := &shipTrace{}
	for i := range shipTraceLines + 10 {
		s.Debug("line", i, map[bool]string{true: "even", false: "odd"}[i%2 == 0])
	}
	if len(s.lines) != shipTraceLines {
		t.Fatalf("%d lines kept, want %d", len(s.lines), shipTraceLines)
	}
	got := s.about("even")
	if len(got) != shipTraceShown {
		t.Fatalf("%d lines, want %d", len(got), shipTraceShown)
	}
	if want := fmt.Sprintf("line %d even", shipTraceLines+8); !strings.HasSuffix(got[len(got)-1], want) {
		t.Errorf("last line %q, want %q", got[len(got)-1], want)
	}
	s.Trace(strings.Repeat("x", 1000))
	if len(s.about("xxx")[0]) > shipTraceText+40 {
		t.Error("a long line is not cut")
	}
}
