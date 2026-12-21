// SPDX-License-Identifier: MIT
// Copyright (C) 2026 SukramJ

// Command eebus2mqtt bridges eeBUS devices to an MQTT broker.
//
// This is the project scaffold: it parses its flags, sets up logging and
// prints the build banner. The eeBUS (SHIP/SPINE) side and the MQTT side
// are not implemented yet.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strconv"

	"github.com/SukramJ/go-eebus2mqtt/internal/version"
)

// errNotImplemented is returned while the bridge itself does not exist yet.
var errNotImplemented = errors.New("the eeBUS bridge is not implemented yet")

func main() {
	if err := run(os.Args[1:], os.Stdout, os.Stderr); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return
		}
		fmt.Fprintln(os.Stderr, "eebus2mqtt:", err)
		os.Exit(1)
	}
}

// run is main without the process exit, so tests can drive it.
func run(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("eebus2mqtt", flag.ContinueOnError)
	fs.SetOutput(stderr)
	showVersion := fs.Bool("version", false, "print the build banner and exit")
	debug := fs.Bool("debug", envBool("EEBUS_DEBUG"), "enable debug logging (env EEBUS_DEBUG)")
	if err := fs.Parse(args); err != nil {
		return err
	}

	if *showVersion {
		_, err := fmt.Fprintln(stdout, version.String())
		return err
	}

	level := slog.LevelInfo
	if *debug {
		level = slog.LevelDebug
	}
	log := slog.New(slog.NewTextHandler(stderr, &slog.HandlerOptions{Level: level}))
	log.Info("eebus2mqtt.boot", "version", version.Version, "commit", version.Commit, "built", version.BuildDate)

	return errNotImplemented
}

// envBool reads a boolean environment variable; unset or unparsable is false.
func envBool(key string) bool {
	v, err := strconv.ParseBool(os.Getenv(key))
	return err == nil && v
}
