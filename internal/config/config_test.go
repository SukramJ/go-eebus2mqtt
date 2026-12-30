// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package config

import (
	"errors"
	"net/netip"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

// fakeEnv is a deterministic [Env] for tests.
type fakeEnv struct{ vars map[string]string }

func (f fakeEnv) LookupEnv(k string) (string, bool) {
	v, ok := f.vars[k]
	return v, ok
}

func (f fakeEnv) Environ() []string {
	out := make([]string, 0, len(f.vars))
	for k, v := range f.vars {
		out = append(out, k+"="+v)
	}
	return out
}

// minimumYAML is the smallest valid config — every non-defaulted field
// gets a real value. Reused across happy-path tests.
const minimumYAML = `
MQTT_SERVER: localhost
MQTT_PORT: 1883
CONTRACTUAL_CONSUMPTION_NOMINAL_MAX: 11000
FAILSAFE_CONSUMPTION_ACTIVE_POWER_LIMIT: 4200
`

func mustLoad(t *testing.T, yaml string, env map[string]string) *Config {
	t.Helper()
	var e Env
	if env != nil {
		e = fakeEnv{vars: env}
	}
	c, err := Load(strings.NewReader(yaml), e)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	return c
}

func TestLoadAppliesDefaultsWhenAbsent(t *testing.T) {
	t.Parallel()
	c := mustLoad(t, minimumYAML, nil)
	checks := []struct {
		key       string
		got, want any
	}{
		{"MQTT_TOPIC", c.MQTTTopic, DefaultMQTTTopic},
		{"MQTT_MAINTENANCE", c.MQTTMaintenance, DefaultMQTTMaintenance},
		{"MQTT_STATS_INTERVAL", c.MQTTStatsInterval, DefaultMQTTStatsInterval},
		{"HASS_BASE_TOPIC", c.HASSBaseTopic, DefaultHASSBaseTopic},
		{"HASS_BIRTH_GRACETIME", c.HASSBirthGracetime, DefaultHASSBirthGracetime},
		{"WEB_BIND", c.WebBind, DefaultWebBind},
		{"LANGUAGE", c.Language, DefaultLanguage},
		{"SHIP_PORT", c.ShipPort, 4712},
		{"SHIP_ID", c.ShipID, ""},
		{"SHIP_INTERFACES", len(c.ShipInterfaces), 0},
		{"MDNS_PROVIDER", c.MDNSProvider, "auto"},
		{"DATA_DIR", c.DataDir, "./data"},
		{"CERT_FILE", c.CertFile, ""},
		{"KEY_FILE", c.KeyFile, ""},
		{"REMOTE_SKI", c.RemoteSKI, ""},
		{"REMOTE_IP", c.RemoteIP, ""},
		{"PAIRING_SERVICE", c.PairingService, true},
		{"DEVICE_VENDOR", c.DeviceVendor, "SukramJ"},
		{"DEVICE_BRAND", c.DeviceBrand, "go-eebus2mqtt"},
		{"DEVICE_MODEL", c.DeviceModel, "HEMS"},
		{"DEVICE_SERIAL", c.DeviceSerial, ""},
		{"PRODUCTION_NOMINAL_MAX", c.ProductionNominalMax, 0.0},
		{"FAILSAFE_PRODUCTION_ACTIVE_POWER_LIMIT", c.FailsafeProductionActivePowerLimit == nil, true},
		{"FAILSAFE_DURATION_MINIMUM", c.FailsafeDurationMinimum, 2 * time.Hour},
		{"FAILSAFE_EXIT_AFTER_DURATION", c.FailsafeExitAfterDuration, false},
		{"HEARTBEAT_TIMEOUT", c.HeartbeatTimeout, 4 * time.Second},
		{"STATE_INTERVAL", c.StateInterval, 10 * time.Second},
		{"TEST_LIMIT_TTL", c.TestLimitTTL, 15 * time.Minute},
		{"LIMIT_LOG_RETENTION", c.LimitLogRetention, 26280 * time.Hour},
		{"TRACE_ENABLE", c.TraceEnable, false},
		{"TRACE_MAX_SIZE", c.TraceMaxSize, 50},
		{"TRACE_MAX_FILES", c.TraceMaxFiles, 5},
	}
	for _, ck := range checks {
		if ck.got != ck.want {
			t.Errorf("%s default = %v, want %v", ck.key, ck.got, ck.want)
		}
	}
	if c.CertPath() != filepath.Join("data", "cert.pem") || c.KeyPath() != filepath.Join("data", "key.pem") {
		t.Errorf("CertPath/KeyPath = %q/%q", c.CertPath(), c.KeyPath())
	}
}

// Where the zero value is a value Validate must see, key presence — not
// the zero value — decides whether the default applies.
func TestLoadKeepsExplicitZeroWherePresenceDecides(t *testing.T) {
	t.Parallel()
	c := mustLoad(t, minimumYAML+`
MQTT_MAINTENANCE: false
MQTT_STATS_INTERVAL: 0
HASS_BIRTH_GRACETIME: 0
PAIRING_SERVICE: false
DEVICE_VENDOR: ""
`, nil)
	if c.MQTTMaintenance || c.MQTTStatsInterval != 0 || c.HASSBirthGracetime != 0 || c.PairingService || c.DeviceVendor != "" {
		t.Errorf("explicit zero overwritten: maintenance=%v stats=%d grace=%d pairing=%v vendor=%q",
			c.MQTTMaintenance, c.MQTTStatsInterval, c.HASSBirthGracetime, c.PairingService, c.DeviceVendor)
	}
	// Same through the env, the add-on's and Docker's only channel.
	c = mustLoad(t, minimumYAML, map[string]string{
		"EEBUS_PAIRING_SERVICE":      "false",
		"EEBUS_HASS_BIRTH_GRACETIME": "0",
	})
	if c.PairingService || c.HASSBirthGracetime != 0 {
		t.Errorf("env zero overwritten: pairing=%v grace=%d", c.PairingService, c.HASSBirthGracetime)
	}
	// An explicit zero that is illegal is refused, not replaced — also
	// under a lower-case key, which Load turns into upper case.
	for _, yaml := range []string{"SHIP_PORT: 0\n", "ship_port: 0\n", "TRACE_MAX_SIZE: 0\n", "STATE_INTERVAL: 0s\n", "DEVICE_BRAND: \"\"\n"} {
		_, err := Load(strings.NewReader(minimumYAML+yaml), nil)
		key := strings.ToUpper(strings.TrimSpace(strings.SplitN(yaml, ":", 2)[0]))
		if _, ok := errors.AsType[*ValidationError](err); !ok || !strings.Contains(err.Error(), key) {
			t.Errorf("%q: err = %v, want a validation error naming %s", yaml, err, key)
		}
	}
}

func TestEnvOverrides(t *testing.T) {
	t.Parallel()
	c := mustLoad(t, minimumYAML, map[string]string{
		"EEBUS_SHIP_PORT":                              " 4713",
		"EEBUS_SHIP_INTERFACES":                        " eth0, wlan0 ,,",
		"EEBUS_HASS_ENABLE":                            "true",
		"EEBUS_HEARTBEAT_TIMEOUT":                      " 10s ",
		"EEBUS_FAILSAFE_DURATION_MINIMUM":              "24h",
		"EEBUS_LIMIT_LOG_RETENTION":                    "17520h",
		"EEBUS_CONTRACTUAL_CONSUMPTION_NOMINAL_MAX":    "22000.5",
		"EEBUS_FAILSAFE_PRODUCTION_ACTIVE_POWER_LIMIT": "0",
		"EEBUS_MQTT_PASSWORD":                          "007",
		"EEBUS_DEVICE_SERIAL":                          "0042",
		"EEBUS_SHIP_ID":                                " 1e5 ",
		"EEBUS_REMOTE_SKI":                             "AB:CD:EF:01:23:45:67:89:AB:CD:EF:01:23:45:67:89:AB:CD:EF:01",
		"UNRELATED_VAR":                                "ignored",
		"EEBUS_":                                       "empty key, ignored",
	})
	if c.ShipPort != 4713 {
		t.Errorf("SHIP_PORT = %d", c.ShipPort)
	}
	if !slices.Equal(c.ShipInterfaces, []string{"eth0", "wlan0"}) {
		t.Errorf("SHIP_INTERFACES = %q", c.ShipInterfaces)
	}
	if !c.HASSEnable {
		t.Error("HASS_ENABLE bool coercion failed")
	}
	if c.HeartbeatTimeout != 10*time.Second || c.FailsafeDurationMinimum != 24*time.Hour || c.LimitLogRetention != 17520*time.Hour {
		t.Errorf("durations: heartbeat=%s failsafe=%s retention=%s", c.HeartbeatTimeout, c.FailsafeDurationMinimum, c.LimitLogRetention)
	}
	if c.ContractualConsumptionNominalMax != 22000.5 {
		t.Errorf("CONTRACTUAL_CONSUMPTION_NOMINAL_MAX = %v", c.ContractualConsumptionNominalMax)
	}
	if c.FailsafeProductionActivePowerLimit == nil || *c.FailsafeProductionActivePowerLimit != 0 {
		t.Errorf("FAILSAFE_PRODUCTION_ACTIVE_POWER_LIMIT = %v, want a set 0", c.FailsafeProductionActivePowerLimit)
	}
	if c.MQTTPassword != "007" || c.DeviceSerial != "0042" || c.ShipID != "1e5" {
		t.Errorf("string fields coerced: password=%q serial=%q shipid=%q", c.MQTTPassword, c.DeviceSerial, c.ShipID)
	}
	if c.RemoteSKI != "abcdef0123456789abcdef0123456789abcdef01" {
		t.Errorf("REMOTE_SKI = %q", c.RemoteSKI)
	}
	// An empty list value is no interface restriction.
	c = mustLoad(t, minimumYAML+"SHIP_INTERFACES: [eth0]\n", map[string]string{"EEBUS_SHIP_INTERFACES": ""})
	if len(c.ShipInterfaces) != 0 {
		t.Errorf("empty EEBUS_SHIP_INTERFACES: %q", c.ShipInterfaces)
	}
}

func TestShipInterfacesFromYAML(t *testing.T) {
	t.Parallel()
	c := mustLoad(t, minimumYAML+"SHIP_INTERFACES:\n  - eth0\n  - \" br0 \"\n", nil)
	if !slices.Equal(c.ShipInterfaces, []string{"eth0", "br0"}) {
		t.Errorf("SHIP_INTERFACES = %q", c.ShipInterfaces)
	}
}

// The keys that say who may open the page load from the file and from the
// environment; a bare address is a prefix of one address, and unset means none.
func TestWebAccessKeys(t *testing.T) {
	t.Parallel()
	prefixes := func(in ...string) []netip.Prefix {
		out := make([]netip.Prefix, 0, len(in))
		for _, s := range in {
			out = append(out, netip.MustParsePrefix(s))
		}
		return out
	}
	yaml := "WEB_ENABLE: true\nWEB_ALLOWED_HOSTS: [nas.local, \" bridge \"]\n" +
		"WEB_TRUSTED_PROXIES: [172.30.32.2, \"2001:db8::/64\"]\nWEB_ALLOWED_PEERS: [127.0.0.0/8, \"::ffff:192.0.2.1\"]\n"
	env := map[string]string{
		"EEBUS_WEB_ENABLE": "true", "EEBUS_WEB_ALLOWED_HOSTS": "nas.local, bridge",
		"EEBUS_WEB_TRUSTED_PROXIES": "172.30.32.2,2001:db8::/64", "EEBUS_WEB_ALLOWED_PEERS": "127.0.0.0/8 , 192.0.2.1",
	}
	for name, c := range map[string]*Config{"file": mustLoad(t, minimumYAML+yaml, nil), "env": mustLoad(t, minimumYAML, env)} {
		if !slices.Equal(c.WebAllowedHosts, []string{"nas.local", "bridge"}) {
			t.Errorf("%s: hosts %q", name, c.WebAllowedHosts)
		}
		if got := c.TrustedProxies(); !slices.Equal(got, prefixes("172.30.32.2/32", "2001:db8::/64")) {
			t.Errorf("%s: proxies %v", name, got)
		}
		if got := c.AllowedPeers(); !slices.Equal(got, prefixes("127.0.0.0/8", "192.0.2.1/32")) {
			t.Errorf("%s: peers %v", name, got)
		}
	}
	if c := mustLoad(t, minimumYAML, nil); c.WebAllowedHosts != nil || c.TrustedProxies() != nil || c.AllowedPeers() != nil {
		t.Errorf("unset: %q %v %v", c.WebAllowedHosts, c.TrustedProxies(), c.AllowedPeers())
	}
}

// The template lists the keys.
func TestWebAccessKeysInTheTemplate(t *testing.T) {
	t.Parallel()
	b, err := os.ReadFile("../../config-template.yaml")
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"WEB_ALLOWED_HOSTS", "WEB_TRUSTED_PROXIES", "WEB_ALLOWED_PEERS"} {
		if !strings.Contains(string(b), "\n# "+key+":") {
			t.Errorf("config-template.yaml lacks %s", key)
		}
	}
}

func TestDurationsMustCarryAUnit(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		yaml string
		env  map[string]string
	}{
		{"yaml int", "STATE_INTERVAL: 10\n", nil},
		{"yaml quoted number", "STATE_INTERVAL: \"10\"\n", nil},
		{"yaml garbage", "STATE_INTERVAL: soon\n", nil},
		{"yaml null", "STATE_INTERVAL:\n", nil},
		{"env number", "", map[string]string{"EEBUS_STATE_INTERVAL": "10"}},
		{"env zero", "", map[string]string{"EEBUS_STATE_INTERVAL": "0"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, err := Load(strings.NewReader(minimumYAML+tc.yaml), fakeEnv{vars: tc.env})
			if _, ok := errors.AsType[*ValidationError](err); !ok || !strings.Contains(err.Error(), "STATE_INTERVAL") {
				t.Fatalf("err = %v, want a validation error naming STATE_INTERVAL", err)
			}
		})
	}
	c := mustLoad(t, minimumYAML+"state_interval: \" 30s \"\n", nil)
	if c.StateInterval != 30*time.Second {
		t.Errorf("lower-case quoted duration = %s", c.StateInterval)
	}
}

func TestRemoteSKINormalisation(t *testing.T) {
	t.Parallel()
	want := "0123456789abcdef0123456789abcdef01234567"
	for _, in := range []string{
		want,
		"0123456789ABCDEF0123456789ABCDEF01234567",
		"01 23 45 67 89 ab cd ef 01 23 45 67 89 ab cd ef 01 23 45 67",
		"01:23:45:67:89:AB:CD:EF:01:23:45:67:89:AB:CD:EF:01:23:45:67",
		"0123-4567-89ab-cdef-0123-4567-89ab-cdef-0123-4567",
	} {
		c := mustLoad(t, minimumYAML+"REMOTE_SKI: \""+in+"\"\n", nil)
		if c.RemoteSKI != want {
			t.Errorf("REMOTE_SKI %q -> %q, want %q", in, c.RemoteSKI, want)
		}
	}
}

func TestCertAndKeyPath(t *testing.T) {
	t.Parallel()
	c := mustLoad(t, minimumYAML+"DATA_DIR: state/eebus\n", nil)
	if c.CertPath() != filepath.Join("state", "eebus", "cert.pem") || c.KeyPath() != filepath.Join("state", "eebus", "key.pem") {
		t.Errorf("derived paths: %q %q", c.CertPath(), c.KeyPath())
	}
	if c.CertFile != "" || c.KeyFile != "" {
		t.Error("CertPath/KeyPath must not mutate the config")
	}
	c = mustLoad(t, minimumYAML+"CERT_FILE: /ssl/c.pem\nKEY_FILE: /ssl/k.pem\n", nil)
	if c.CertPath() != "/ssl/c.pem" || c.KeyPath() != "/ssl/k.pem" {
		t.Errorf("explicit paths: %q %q", c.CertPath(), c.KeyPath())
	}
}

func TestWarnings(t *testing.T) {
	t.Parallel()
	c := mustLoad(t, minimumYAML+"MQTT_TLS_CA: /ssl/ca.crt\n", nil)
	got := c.Warnings()
	want := []string{
		"PRODUCTION_NOMINAL_MAX is 0: active LPP limits will be declined",
		"MQTT_TLS_CA has no effect while MQTT_TLS is false",
	}
	if !slices.Equal(got, want) {
		t.Errorf("Warnings = %q, want %q", got, want)
	}
	c = mustLoad(t, minimumYAML+"PRODUCTION_NOMINAL_MAX: 9000\n", nil)
	if w := c.Warnings(); w != nil {
		t.Errorf("Warnings = %q, want none", w)
	}
}

// When an EEBUS_* env override cannot decode into its field, the error
// names the applied EEBUS_* keys.
func TestLoadWrapsDecodeErrorWithAppliedEnvKeys(t *testing.T) {
	t.Parallel()
	_, err := Load(strings.NewReader(minimumYAML), fakeEnv{vars: map[string]string{"EEBUS_SHIP_PORT": "not-a-number"}})
	if err == nil || !strings.Contains(err.Error(), "EEBUS_SHIP_PORT") {
		t.Fatalf("err = %v, want it to name EEBUS_SHIP_PORT", err)
	}
}

func TestLoadAggregatesValidationErrors(t *testing.T) {
	t.Parallel()
	_, err := Load(strings.NewReader("SHIP_PORT: 99999\nMQTT_PORT: 0\n"), nil)
	v, ok := errors.AsType[*ValidationError](err)
	if !ok {
		t.Fatalf("expected *ValidationError, got %T (%v)", err, err)
	}
	// SHIP_PORT, MQTT_PORT, MQTT_SERVER and the two required power values.
	if len(v.Issues) != 5 {
		t.Fatalf("got %d issues, want 5: %v", len(v.Issues), v.Issues)
	}
}

func TestLocateFindsCWDFirst(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, ConfigFile)
	if err := os.WriteFile(target, []byte("dummy"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	got, ok := Locate(fakeEnv{})
	if !ok || got != target {
		t.Errorf("Locate = %q, %v, want %q", got, ok, target)
	}
}

func TestLocateFallsBackToXDGOrHome(t *testing.T) {
	dir := t.TempDir()
	xdg := filepath.Join(dir, "xdg")
	target := filepath.Join(xdg, AppDirName, ConfigFile)
	if err := os.MkdirAll(filepath.Dir(target), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte("dummy"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir) // CWD has no config.yaml — Locate must keep walking.
	cfgHomeVar := "XDG_CONFIG_HOME"
	if runtime.GOOS == "windows" {
		cfgHomeVar = "APPDATA"
	}
	got, ok := Locate(fakeEnv{vars: map[string]string{cfgHomeVar: xdg}})
	if !ok || got != target {
		t.Errorf("Locate = %q, %v, want %q", got, ok, target)
	}
}

func TestLocateMissReturnsFalse(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	// Point HOME at the empty temp dir too, so a real install on the
	// developer's machine cannot be hit.
	t.Setenv("HOME", dir)
	if _, ok := Locate(fakeEnv{vars: map[string]string{"XDG_CONFIG_HOME": filepath.Join(dir, "nope")}}); ok {
		t.Fatal("expected miss, got hit")
	}
}

// The shipped config-template.yaml must load out of the box and mention
// every key of Config, so a new field cannot land undocumented.
func TestTemplateLoadsAndDocumentsEveryKey(t *testing.T) {
	t.Parallel()
	bs, err := os.ReadFile("../../config-template.yaml")
	if err != nil {
		t.Fatal(err)
	}
	c, err := Load(strings.NewReader(string(bs)), nil)
	if err != nil {
		t.Fatalf("template does not load: %v", err)
	}
	if c.MQTTTopic != DefaultMQTTTopic || c.ShipPort != DefaultShipPort || c.FailsafeDurationMinimum != DefaultFailsafeDurationMinimum {
		t.Errorf("template values drifted: topic=%q ship=%d failsafe=%s", c.MQTTTopic, c.ShipPort, c.FailsafeDurationMinimum)
	}
	text := string(bs)
	n := 0
	for f := range reflect.TypeFor[Config]().Fields() {
		tag, _, _ := strings.Cut(f.Tag.Get("yaml"), ",")
		if tag == "" || tag == "-" {
			continue
		}
		n++
		if !strings.Contains(text, tag+":") {
			t.Errorf("config-template.yaml does not document %s", tag)
		}
	}
	if n < 40 {
		t.Errorf("only %d yaml tags found — reflection broken?", n)
	}
}

func TestMQTTBrokerURL(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		tls  bool
		port int
		want string
	}{
		{"plain default port omitted", false, 1883, "tcp://localhost"},
		{"plain custom port appended", false, 1884, "tcp://localhost:1884"},
		{"tls default port omitted", true, 8883, "tls://localhost"},
		{"tls custom port appended", true, 8884, "tls://localhost:8884"},
	}
	for _, tc := range cases {
		c := &Config{MQTTServer: "localhost", MQTTPort: tc.port, MQTTTLS: tc.tls}
		if got := c.MQTTBrokerURL(); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestHASSBaseTopicIsNormalisedAtTheBoundary(t *testing.T) {
	t.Parallel()
	cases := []struct{ in, want string }{
		{"homeassistant", "homeassistant"},
		{"homeassistant/", "homeassistant"},
		{"ha/disc//", "ha/disc"},
		{"", DefaultHASSBaseTopic},
		{"/", DefaultHASSBaseTopic},
	}
	for _, tc := range cases {
		if got := NormalizeHASSBaseTopic(tc.in); got != tc.want {
			t.Errorf("NormalizeHASSBaseTopic(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
	c := mustLoad(t, minimumYAML+"HASS_BASE_TOPIC: homeassistant/\n", nil)
	if c.HASSBaseTopic != "homeassistant" {
		t.Errorf("loaded HASS_BASE_TOPIC = %q", c.HASSBaseTopic)
	}
}

func TestMQTTTopicDefaultAndVerbatim(t *testing.T) {
	t.Parallel()
	if c := mustLoad(t, minimumYAML, nil); c.MQTTTopic != "eebus" {
		t.Errorf("MQTT_TOPIC unset: %q, want eebus", c.MQTTTopic)
	}
	if c := mustLoad(t, minimumYAML+"MQTT_TOPIC: home/EEBUS\n", nil); c.MQTTTopic != "home/EEBUS" {
		t.Errorf("explicit MQTT_TOPIC not kept verbatim: %q", c.MQTTTopic)
	}
	if c := mustLoad(t, minimumYAML, map[string]string{"EEBUS_MQTT_TOPIC": "0055"}); c.MQTTTopic != "0055" {
		t.Errorf("EEBUS_MQTT_TOPIC mangled: %q", c.MQTTTopic)
	}
}

func TestHASSBirthTopic(t *testing.T) {
	t.Parallel()
	if c := mustLoad(t, minimumYAML, nil); c.HASSBirthTopic != "" {
		t.Errorf("unset: %q", c.HASSBirthTopic)
	}
	if c := mustLoad(t, minimumYAML+"HASS_BIRTH_TOPIC: \" ha/birth \"\n", nil); c.HASSBirthTopic != "ha/birth" {
		t.Errorf("trimmed: %q", c.HASSBirthTopic)
	}
}

// yaml.v3 matches keys to yaml tags exactly, so a lower-case key must be
// canonicalised before the decode, or it is dropped while still counting
// as present for the defaults.
func TestLowerCaseKeysAreBound(t *testing.T) {
	t.Parallel()
	c := mustLoad(t, minimumYAML+"ship_port: 4713\nPairing_Service: false\n", map[string]string{"EEBUS_trace_max_files": "7"})
	if c.ShipPort != 4713 || c.PairingService || c.TraceMaxFiles != 7 {
		t.Errorf("lower-case keys dropped: ship=%d pairing=%v files=%d", c.ShipPort, c.PairingService, c.TraceMaxFiles)
	}
	_, err := Load(strings.NewReader(minimumYAML+"ship_port: 4713\nSHIP_PORT: 4714\n"), nil)
	if _, ok := errors.AsType[*ValidationError](err); !ok || !strings.Contains(err.Error(), "SHIP_PORT is set more than once") {
		t.Errorf("duplicate-case key: err = %v", err)
	}
}
