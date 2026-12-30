// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package eebustest

import (
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/enbility/ship-go/logging"
)

// ShipTraceMark starts every line of a printed trace; the conformance gate
// looks for it in the output of the tests it runs.
const ShipTraceMark = "ship-go trace:"

const (
	shipTraceLines = 1 << 15 // kept, of all connections together
	shipTraceText  = 240     // bytes kept of a line
	shipTraceShown = 200     // printed for one pair, the newest
)

// shipTrace keeps the newest lines ship-go logs. The library has one logger
// for the whole process, so the lines of all tests running at the same time
// are in here.
type shipTrace struct {
	mu    sync.Mutex
	lines []string // a ring once full
	next  int
}

var _ logging.LoggingInterface = (*shipTrace)(nil)

var shipTraceLog = &shipTrace{}

func (s *shipTrace) add(level, text string) {
	text = strings.TrimSuffix(text, "\n")
	if len(text) > shipTraceText {
		text = text[:shipTraceText] + "…"
	}
	line := time.Now().Format("15:04:05.0000 ") + level + " " + text
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.lines) < shipTraceLines {
		s.lines = append(s.lines, line)
		return
	}
	s.lines[s.next] = line
	s.next = (s.next + 1) % shipTraceLines
}

// about returns the newest lines that name one of the parts, oldest first.
func (s *shipTrace) about(parts ...string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []string
	for i := range s.lines {
		line := s.lines[(s.next+i)%len(s.lines)]
		for _, p := range parts {
			if strings.Contains(line, p) {
				out = append(out, line)
				break
			}
		}
	}
	return out[max(0, len(out)-shipTraceShown):]
}

func (s *shipTrace) Trace(args ...any)                 { s.add("trace", fmt.Sprintln(args...)) }
func (s *shipTrace) Tracef(format string, args ...any) { s.add("trace", fmt.Sprintf(format, args...)) }
func (s *shipTrace) Debug(args ...any)                 { s.add("debug", fmt.Sprintln(args...)) }
func (s *shipTrace) Debugf(format string, args ...any) { s.add("debug", fmt.Sprintf(format, args...)) }
func (s *shipTrace) Info(args ...any)                  { s.add("info", fmt.Sprintln(args...)) }
func (s *shipTrace) Infof(format string, args ...any)  { s.add("info", fmt.Sprintf(format, args...)) }
func (s *shipTrace) Error(args ...any)                 { s.add("error", fmt.Sprintln(args...)) }
func (s *shipTrace) Errorf(format string, args ...any) { s.add("error", fmt.Sprintf(format, args...)) }

// ShipTrace is what ship-go logged about the connection between the listener
// and z: the lines that name the SKI or the SHIP port of either. A dial to a
// box whose SKI is not known yet names none when it fails; these lines are
// in it too, also those of other tests. A line of the handshake names the other side's SKI; the states are the numbers of
// ship-go's model.ShipMessageExchangeState.
func (l *SpsListener) ShipTrace(z *SpsRequester) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s listener %s port %d, box %s port %d\n", ShipTraceMark, l.id.ski, l.id.port, z.id.ski, z.id.port)
	const unknownSKI = "connection to  at "
	for _, line := range shipTraceLog.about(l.id.ski, z.id.ski, unknownSKI,
		fmt.Sprintf(":%d/", l.id.port), fmt.Sprintf(":%d/", z.id.port)) {
		fmt.Fprintf(&b, "%s %s\n", ShipTraceMark, line)
	}
	return b.String()
}
