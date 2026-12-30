// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package config

import (
	"fmt"
	"maps"
	"net"
	"os"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// These tests hold the add-on's three files together: the manifest
// (addon/config.yaml), its entrypoint (script/run.sh) and its documentation
// (addon/DOCS.md), against the configuration the daemon reads. The image
// itself runs in test/e2e (TestAddon).

// notInAddon are the configuration keys the add-on does not set, with why.
var notInAddon = map[string]string{
	"HASS_BASE_TOPIC":      "Home Assistant's default prefix",
	"HASS_BIRTH_GRACETIME": "default",
	"WEB_USER":             "Home Assistant's login guards the page",
	"WEB_PASSWORD":         "Home Assistant's login guards the page",
	"WEB_ALLOWED_HOSTS":    "only Ingress opens the page",
	"SHIP_ID":              "generated once, kept in /data",
	"MDNS_PROVIDER":        "avahi needs the host's D-Bus, which the add-on does not have",
	"CERT_FILE":            "in /data",
	"KEY_FILE":             "in /data",
	"DEVICE_VENDOR":        "default",
	"DEVICE_BRAND":         "default",
	"DEVICE_MODEL":         "default",
	"DEVICE_SERIAL":        "default",
	"STATE_INTERVAL":       "default",
	"TEST_LIMIT_TTL":       "default",
	"LIMIT_LOG_RETENTION":  "default",
	"GRID_UPDATE_INTERVAL": "default",
	"TRACE_MAX_SIZE":       "default",
	"TRACE_MAX_FILES":      "default",
}

type addonManifest struct {
	HostNetwork bool           `yaml:"host_network"`
	Ingress     bool           `yaml:"ingress"`
	IngressPort int            `yaml:"ingress_port"`
	PanelAdmin  bool           `yaml:"panel_admin"`
	Ports       map[string]any `yaml:"ports"`
	Options     map[string]any `yaml:"options"`
	Schema      map[string]any `yaml:"schema"`
}

func addonFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile("../../" + path)
	if err != nil {
		t.Fatal(err)
	}
	return strings.ReplaceAll(string(b), "\r\n", "\n")
}

func readManifest(t *testing.T) addonManifest {
	t.Helper()
	var m addonManifest
	if err := yaml.Unmarshal([]byte(addonFile(t, "addon/config.yaml")), &m); err != nil {
		t.Fatal(err)
	}
	return m
}

var (
	shellComment = regexp.MustCompile(`(?m)^\s*#.*$`)
	readsOption  = regexp.MustCompile(`bashio::config(?:\.has_value|\.true)? '(\w+)'`)
	forKeys      = regexp.MustCompile(`(?s)for key in (.*?); do`)
	setsVariable = regexp.MustCompile(`\b` + EnvPrefix + `([A-Z0-9_]+)=`)
	webBind      = regexp.MustCompile(`EEBUS_WEB_BIND="([^"]+)"`)
	docsRow      = regexp.MustCompile("(?m)^\\| `(\\w+)` \\|")
)

// runScript returns the options script/run.sh reads and the configuration
// keys it sets.
func runScript(t *testing.T) (options, keys map[string]bool) {
	t.Helper()
	sh := shellComment.ReplaceAllString(addonFile(t, "script/run.sh"), "")
	options, keys = map[string]bool{}, map[string]bool{}
	for _, m := range readsOption.FindAllStringSubmatch(sh, -1) {
		options[m[1]] = true
	}
	for _, m := range setsVariable.FindAllStringSubmatch(sh, -1) {
		keys[m[1]] = true
	}
	// `for key in …` exports EEBUS_<KEY> under the option's own name.
	for _, m := range forKeys.FindAllStringSubmatch(sh, -1) {
		for key := range strings.FieldsSeq(strings.ReplaceAll(m[1], "\\\n", " ")) {
			options[key] = true
			keys[strings.ToUpper(key)] = true
		}
	}
	return options, keys
}

func sortedKeys[V any](m map[string]V) []string { return slices.Sorted(maps.Keys(m)) }

func TestAddon_OptionsMatchEverywhere(t *testing.T) {
	m := readManifest(t)
	read, _ := runScript(t)
	documented := map[string]bool{}
	for _, r := range docsRow.FindAllStringSubmatch(addonFile(t, "addon/DOCS.md"), -1) {
		documented[r[1]] = true
	}
	want := sortedKeys(m.Schema)
	if len(want) < 20 {
		t.Fatalf("only %d options in the schema", len(want))
	}
	if got := sortedKeys(read); !slices.Equal(got, want) {
		t.Errorf("script/run.sh reads\n%v\nthe schema has\n%v", got, want)
	}
	if got := sortedKeys(documented); !slices.Equal(got, want) {
		t.Errorf("addon/DOCS.md describes\n%v\nthe schema has\n%v", got, want)
	}
	for key := range m.Options {
		if _, ok := m.Schema[key]; !ok {
			t.Errorf("option %s has a default and no schema", key)
		}
	}
	for key, rule := range m.Schema {
		_, preset := m.Options[key]
		if s, _ := rule.(string); !preset && !strings.HasSuffix(s, "?") {
			t.Errorf("option %s is required and has no default: the add-on could not start", key)
		}
	}
}

func TestAddon_SetsKnownKeysOnly(t *testing.T) {
	_, sets := runScript(t)
	known := map[string]bool{}
	for f := range reflect.TypeFor[Config]().Fields() {
		known[f.Tag.Get("yaml")] = true
	}
	for key := range sets {
		if !known[key] && key != "SUPERVISED" { // read by cmd/eebus2mqtt
			t.Errorf("script/run.sh sets %s%s, which nothing reads", EnvPrefix, key)
		}
	}
	for key := range known {
		if _, left := notInAddon[key]; left == sets[key] {
			t.Errorf("%s: set by script/run.sh: %t, listed in notInAddon: %t", key, sets[key], left)
		}
	}
}

// The page is reachable through Ingress and from nowhere else
// (notes/lpc-lpp-facts.md §8).
func TestAddon_PageOnlyThroughIngress(t *testing.T) {
	m := readManifest(t)
	if !m.HostNetwork || !m.Ingress || !m.PanelAdmin || len(m.Ports) != 0 {
		t.Errorf("host_network %t, ingress %t, panel_admin %t, ports %v", m.HostNetwork, m.Ingress, m.PanelAdmin, m.Ports)
	}
	bind := webBind.FindStringSubmatch(addonFile(t, "script/run.sh"))
	want := net.JoinHostPort("172.30.32.1", strconv.Itoa(m.IngressPort))
	if len(bind) != 2 || bind[1] != want {
		t.Errorf("script/run.sh binds %v, the Ingress proxy connects to %s", bind, want)
	}
}

// Untouched options give the daemon's own defaults.
func TestAddon_DefaultsAreTheDaemons(t *testing.T) {
	const required = "CONTRACTUAL_CONSUMPTION_NOMINAL_MAX: 20000\nFAILSAFE_CONSUMPTION_ACTIVE_POWER_LIMIT: 4200\n"
	plain, err := Load(strings.NewReader("MQTT_SERVER: broker\n"+required), nil)
	if err != nil {
		t.Fatal(err)
	}
	// Options whose name or unit differs from the key (script/run.sh).
	unit := map[string][2]string{
		"failsafe_duration_minimum_hours": {"FAILSAFE_DURATION_MINIMUM", "h"},
		"heartbeat_timeout_seconds":       {"HEARTBEAT_TIMEOUT", "s"},
		"grid_timeout_seconds":            {"GRID_TIMEOUT", "s"},
	}
	doc := map[string]any{}
	for key, v := range readManifest(t).Options {
		if u, ok := unit[key]; ok {
			doc[u[0]] = fmt.Sprint(v) + u[1]
		} else if v != "" {
			doc[strings.ToUpper(key)] = v
		}
	}
	doc["MQTT_SERVER"] = "broker"
	// The add-on is for Home Assistant: discovery is on.
	if doc["HASS_ENABLE"] != true {
		t.Error("hass_enable is off by default")
	}
	delete(doc, "HASS_ENABLE")
	b, err := yaml.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	addon, err := Load(strings.NewReader(string(b)+required), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(addon.ShipInterfaces) == 0 {
		addon.ShipInterfaces = plain.ShipInterfaces
	}
	if !reflect.DeepEqual(addon, plain) {
		t.Errorf("add-on defaults\n%+v\ndaemon defaults\n%+v", addon, plain)
	}
}
