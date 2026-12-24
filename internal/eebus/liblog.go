// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package eebus

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/enbility/ship-go/logging"
)

// LogSink takes what the eeBUS libraries log; *trace.Recorder is the
// implementation. It is called on the libraries' goroutines — the read pump
// before a message is handled, the write pump, and inside a connection's
// mutex (ship-go: ws/websocket.go:141-146, :227-230; ship/handshake.go:53-58)
// — and must never block.
type LogSink interface {
	// Enabled is asked first for every line.
	Enabled() bool
	// Message is a SHIP message, dir "recv" or "send", as the library logs
	// it: without its type byte.
	Message(dir, ski, text string)
	// Line is any other line; level is "trace", "debug", "info" or "error".
	Line(level, msg string)
}

// InstallLogging makes the bridge the logger of ship-go, spine-go and
// eebus-go, which share one package-level logger (ship-go:
// logging/log.go:32-52). Call it once, before New. Whether the trace is on
// is asked per line, so the logger is never swapped at run time. Errors of
// the libraries also reach log at Warn, the same text at most once a minute,
// and their Info lines at Debug.
func InstallLogging(sink LogSink, log *slog.Logger) {
	if log == nil {
		log = slog.Default()
	}
	logging.SetLogging(&libLogger{sink: sink, log: log, now: time.Now, warned: map[string]time.Time{}})
}

const (
	libErrorEvery = time.Minute
	libErrorTexts = 256 // bound of the texts remembered
)

type libLogger struct {
	sink LogSink
	log  *slog.Logger
	now  func() time.Time

	mu     sync.Mutex
	warned map[string]time.Time
}

var _ logging.LoggingInterface = (*libLogger)(nil)

func sprint(args []any) string { return strings.TrimSuffix(fmt.Sprintln(args...), "\n") }

func (l *libLogger) line(level string, text func() string) {
	if l.sink != nil && l.sink.Enabled() {
		l.sink.Line(level, text())
	}
}

// Trace carries the SHIP messages: exactly "Recv:" or "Send:", the remote
// SKI and the text (ship-go: ws/websocket.go:146, :228).
func (l *libLogger) Trace(args ...any) {
	if l.sink == nil || !l.sink.Enabled() {
		return
	}
	if len(args) == 3 {
		tag, _ := args[0].(string)
		ski, okSKI := args[1].(string)
		text, okText := args[2].(string)
		if okSKI && okText {
			switch tag {
			case "Recv:":
				l.sink.Message("recv", ski, text)
				return
			case "Send:":
				l.sink.Message("send", ski, text)
				return
			}
		}
	}
	l.sink.Line("trace", sprint(args))
}

func (l *libLogger) Tracef(format string, args ...any) {
	l.line("trace", func() string { return fmt.Sprintf(format, args...) })
}

func (l *libLogger) Debug(args ...any) {
	l.line("debug", func() string { return sprint(args) })
}

func (l *libLogger) Debugf(format string, args ...any) {
	l.line("debug", func() string { return fmt.Sprintf(format, args...) })
}

func (l *libLogger) Info(args ...any)                 { l.info(sprint(args)) }
func (l *libLogger) Infof(format string, args ...any) { l.info(fmt.Sprintf(format, args...)) }

func (l *libLogger) Error(args ...any)                 { l.error(sprint(args)) }
func (l *libLogger) Errorf(format string, args ...any) { l.error(fmt.Sprintf(format, args...)) }

func (l *libLogger) info(msg string) {
	l.line("info", func() string { return msg })
	l.log.LogAttrs(context.Background(), slog.LevelDebug, "eebus.lib", slog.String("msg_lib", msg))
}

func (l *libLogger) error(msg string) {
	l.line("error", func() string { return msg })
	now := l.now()
	l.mu.Lock()
	last, seen := l.warned[msg]
	due := !seen || now.Sub(last) >= libErrorEvery
	if due {
		if len(l.warned) >= libErrorTexts {
			clear(l.warned)
		}
		l.warned[msg] = now
	}
	l.mu.Unlock()
	if due {
		l.log.LogAttrs(context.Background(), slog.LevelWarn, "eebus.lib", slog.String("msg_lib", msg))
	}
}
