// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package e2e

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/SukramJ/go-eebus2mqtt/internal/hass"
)

// TestAddon runs the add-on's image as the Supervisor would: on its
// host's network, with the options of addon/config.yaml, reached through
// Ingress. The control box sits on the host's other network and finds it by
// mDNS. Not covered: the real Supervisor, Home Assistant OS and a second
// machine.
func TestAddon(t *testing.T) {
	if os.Getenv(envE2E) != "addon" {
		t.Skip("make e2e-addon")
	}
	port := addonEnv(t)
	t.Setenv("COMPOSE_FILE", "addon.yaml")
	bridgeURL = "http://127.0.0.1:18081/ingress"
	mustCompose(t, "down", "--volumes")
	t.Cleanup(func() {
		dump(t)
		if _, err := compose("down", "--volumes"); err != nil {
			t.Error(err)
		}
	})
	mustCompose(t, "up", "--detach", "--build")

	s := &stack{mqtt: watch(t)}
	t.Cleanup(s.box.close)
	_ = t.Run("the page through Ingress", func(t *testing.T) {
		s.own = ingressSKI(t)
		// the pairing secret: Ingress sees it, another add-on does not
		if err := bridgeCall(http.MethodGet, "/api/pairing/qr.svg", nil, nil); err != nil {
			t.Error(err)
		}
		qr := "http://172.30.32.1:" + port + "/api/pairing/qr.svg"
		if out, err := compose("exec", "-T", "mosquitto", "wget", "-q", "-O", "-", qr); err == nil {
			t.Errorf("another add-on reads the QR code: %.80s", out)
		} else if !strings.Contains(err.Error(), "403") {
			t.Errorf("another add-on gets no 403: %v", err)
		}
	}) &&
		t.Run("the LAN does not reach the page", func(t *testing.T) { onlyOnHassio(t, port) }) &&
		t.Run("a box on another network finds the add-on and limits", func(t *testing.T) {
			s.box.dial(t)
			s.box.readSKI(t)
			s.pair(t)
			s.limit(t, limitA, true)
		}) &&
		t.Run("a stop is clean", func(t *testing.T) {
			start := time.Now()
			mustCompose(t, "stop", "addon")
			out, err := exec.Command("docker", "inspect", "--format={{.State.ExitCode}}", "eebus2mqtt-addon-addon-1").Output()
			if code := strings.TrimSpace(string(out)); err != nil || code != "0" {
				t.Errorf("exit code %q after %s (%v), want 0", code, time.Since(start), err)
			}
			if err := s.mqtt.want(s.topic(hass.GroupEVCCHEMS, "maxconsumptionpower"), failsafe)(); err != nil {
				t.Error(err)
			}
		}) &&
		t.Run("an update keeps identity and pairing", func(t *testing.T) {
			since := time.Now()
			mustCompose(t, "up", "--detach", "--force-recreate", "--no-deps", "addon")
			if ski := ingressSKI(t); ski != s.own {
				t.Fatalf("SKI %s, was %s", ski, s.own)
			}
			s.connected(t, since)
		}) &&
		t.Run("a stop with a hung broker is not cut short", func(t *testing.T) {
			// Without S6_CMD_RECEIVE_SIGNALS (addon/Dockerfile) s6-overlay kills
			// the daemon after 3 s, before its last line.
			mustCompose(t, "pause", "mosquitto")
			defer mustCompose(t, "unpause", "mosquitto")
			mustCompose(t, "stop", "addon")
			out, err := compose("logs", "--no-color", "addon")
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(out, "msg=coordinator.stopped") {
				t.Error("the daemon did not finish its shutdown")
			}
		})
}

// addonEnv hands addon.yaml what the Supervisor takes from the manifest: the
// options, the ingress port and the stop timeout. It returns the port.
func addonEnv(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile("../../addon/config.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var m struct {
		IngressPort int            `yaml:"ingress_port"`
		Timeout     int            `yaml:"timeout"`
		Options     map[string]any `yaml:"options"`
	}
	if err := yaml.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	// What the user has to fill in, and the two networks of addon.yaml.
	m.Options["contractual_consumption_nominal_max"] = 20000
	m.Options["failsafe_consumption_active_power_limit"] = failsafe
	m.Options["ship_interfaces"] = []string{"lan", "hassio"}
	options, err := json.Marshal(m.Options)
	if err != nil {
		t.Fatal(err)
	}
	port := strconv.Itoa(m.IngressPort)
	// The base image has to be the one of Docker's own architecture.
	arch, err := exec.Command("docker", "version", "--format={{.Server.Arch}}").Output()
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(arch)) == "arm64" {
		t.Setenv("ADDON_ARCH", "aarch64")
	}
	t.Setenv("ADDON_OPTIONS", string(options))
	t.Setenv("ADDON_URL", "http://172.30.32.1:"+port)
	t.Setenv("ADDON_TIMEOUT", strconv.Itoa(m.Timeout))
	return port
}

func ingressSKI(t *testing.T) string {
	t.Helper()
	var p pairingState
	eventually(t, 60*time.Second, "pairing page through Ingress", func() error {
		if err := bridgeCall(http.MethodGet, "/api/pairing", nil, &p); err != nil {
			return err
		}
		if p.SKI == "" {
			return errors.New("no SKI")
		}
		return nil
	})
	return p.SKI
}

// onlyOnHassio reads where the page listens on the host's network.
func onlyOnHassio(t *testing.T, port string) {
	t.Helper()
	out, err := compose("exec", "-T", "host", "netstat", "-ltn")
	if err != nil {
		t.Fatal(err)
	}
	var at []string
	for _, f := range strings.Fields(out) {
		if strings.HasSuffix(f, ":"+port) {
			at = append(at, f)
		}
	}
	if want := "172.30.32.1:" + port; !slices.Equal(at, []string{want}) {
		t.Errorf("the page listens on %v, want %s only\n%s", at, want, out)
	}
}
