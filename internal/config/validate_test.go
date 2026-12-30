// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package config

import (
	"errors"
	"strings"
	"testing"
)

// noRequired is minimumYAML without the two required power values.
const noRequired = `
MQTT_SERVER: localhost
MQTT_PORT: 1883
`

// TestValidationRules has one row per rule: the extra YAML breaks
// exactly that rule, and the error must name the key (and, where it
// helps, a fragment of the rule).
func TestValidationRules(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		base string
		yaml string
		want string
	}{
		// --- family keys ---
		{"MQTT_SERVER required", "", "MQTT_SERVER: \"\"\nCONTRACTUAL_CONSUMPTION_NOMINAL_MAX: 1\nFAILSAFE_CONSUMPTION_ACTIVE_POWER_LIMIT: 1\n", "MQTT_SERVER is required"},
		{"MQTT_PORT range", strings.Replace(minimumYAML, "MQTT_PORT: 1883", "MQTT_PORT: 70000", 1), "", "MQTT_PORT must be 1..65535"},
		{"MQTT_TOPIC wildcard", minimumYAML, "MQTT_TOPIC: \"eebus/#\"\n", "MQTT_TOPIC"},
		{"MQTT_TOPIC plus", minimumYAML, "MQTT_TOPIC: \"a+b\"\n", "MQTT_TOPIC"},
		{"MQTT_TOPIC dollar", minimumYAML, "MQTT_TOPIC: \"$SYS\"\n", "MQTT_TOPIC"},
		{"MQTT_TOPIC empty level", minimumYAML, "MQTT_TOPIC: \"home//eebus\"\n", "MQTT_TOPIC"},
		{"MQTT_TOPIC space", minimumYAML, "MQTT_TOPIC: \"my eebus\"\n", "MQTT_TOPIC"},
		{"MQTT_TLS_CA with INSECURE", minimumYAML, "MQTT_TLS: true\nMQTT_TLS_INSECURE: true\nMQTT_TLS_CA: /ssl/ca.crt\n", "MQTT_TLS_CA and MQTT_TLS_INSECURE are mutually exclusive"},
		{"MQTT_STATS_INTERVAL range", minimumYAML, "MQTT_STATS_INTERVAL: -1\n", "MQTT_STATS_INTERVAL must be 0..86400"},
		{"HASS_BIRTH_TOPIC topic name", minimumYAML, "HASS_BIRTH_TOPIC: \"ha/+/status\"\n", "HASS_BIRTH_TOPIC"},
		{"HASS_BIRTH_GRACETIME range", minimumYAML, "HASS_BIRTH_GRACETIME: 601\n", "HASS_BIRTH_GRACETIME must be 0..600"},
		{"WEB_BIND host:port", minimumYAML, "WEB_ENABLE: true\nWEB_BIND: nope\n", "WEB_BIND must be host:port"},
		{"WEB_BIND port", minimumYAML, "WEB_ENABLE: true\nWEB_BIND: 127.0.0.1:99999\n", "WEB_BIND port"},
		{"WEB auth paired", minimumYAML, "WEB_ENABLE: true\nWEB_USER: admin\n", "WEB_USER and WEB_PASSWORD"},
		{"WEB_ALLOWED_HOSTS port", minimumYAML, "WEB_ENABLE: true\nWEB_ALLOWED_HOSTS: [\"nas.local:8080\"]\n", `WEB_ALLOWED_HOSTS takes names without scheme, port or wildcard, got "nas.local:8080"`},
		{"WEB_ALLOWED_HOSTS URL", minimumYAML, "WEB_ENABLE: true\nWEB_ALLOWED_HOSTS: [\"http://nas.local\"]\n", `got "http://nas.local"`},
		{"WEB_ALLOWED_HOSTS wildcard", minimumYAML, "WEB_ENABLE: true\nWEB_ALLOWED_HOSTS: [\"*.local\"]\n", `got "*.local"`},
		{"WEB_TRUSTED_PROXIES name", minimumYAML, "WEB_ENABLE: true\nWEB_TRUSTED_PROXIES: [127.0.0.1, proxy.lan]\n", `WEB_TRUSTED_PROXIES takes addresses and CIDR prefixes such as 192.0.2.10 or 192.0.2.0/24, got "proxy.lan"`},
		{"WEB_ALLOWED_PEERS prefix", minimumYAML, "WEB_ENABLE: true\nWEB_ALLOWED_PEERS: [192.0.2.0/33]\n", `WEB_ALLOWED_PEERS takes addresses and CIDR prefixes such as 192.0.2.10 or 192.0.2.0/24, got "192.0.2.0/33"`},
		{"LANGUAGE allowed", minimumYAML, "LANGUAGE: fr\n", "LANGUAGE must be one of"},

		// --- SHIP / mDNS ---
		{"SHIP_PORT low", minimumYAML, "SHIP_PORT: 0\n", "SHIP_PORT must be 1..65535"},
		{"SHIP_PORT high", minimumYAML, "SHIP_PORT: 65536\n", "SHIP_PORT must be 1..65535"},
		{"MDNS_PROVIDER allowed", minimumYAML, "MDNS_PROVIDER: bonjour\n", "MDNS_PROVIDER must be one of"},

		// --- Remote ---
		{"REMOTE_SKI length", minimumYAML, "REMOTE_SKI: \"abcd\"\n", "REMOTE_SKI must be empty or 40 hex digits"},
		{"REMOTE_SKI hex", minimumYAML, "REMOTE_SKI: \"zz23456789abcdef0123456789abcdef01234567\"\n", "REMOTE_SKI must be empty or 40 hex digits"},
		{"REMOTE_IP", minimumYAML, "REMOTE_IP: 192.168.1.300\n", "REMOTE_IP must be empty or an IP address"},

		// --- Device identity ---
		{"DEVICE_BRAND empty", minimumYAML, "DEVICE_BRAND: \"  \"\n", "DEVICE_BRAND must not be empty"},
		{"DEVICE_MODEL empty", minimumYAML, "DEVICE_MODEL: \"\"\n", "DEVICE_MODEL must not be empty"},

		// --- Power values ---
		{"CONTRACTUAL required", noRequired, "FAILSAFE_CONSUMPTION_ACTIVE_POWER_LIMIT: 4200\n", "CONTRACTUAL_CONSUMPTION_NOMINAL_MAX is required"},
		{"CONTRACTUAL zero", noRequired, "CONTRACTUAL_CONSUMPTION_NOMINAL_MAX: 0\nFAILSAFE_CONSUMPTION_ACTIVE_POWER_LIMIT: 4200\n", "CONTRACTUAL_CONSUMPTION_NOMINAL_MAX is required"},
		{"CONTRACTUAL negative", noRequired, "CONTRACTUAL_CONSUMPTION_NOMINAL_MAX: -1\nFAILSAFE_CONSUMPTION_ACTIVE_POWER_LIMIT: 4200\n", "CONTRACTUAL_CONSUMPTION_NOMINAL_MAX must not be negative"},
		{"CONTRACTUAL NaN", noRequired, "CONTRACTUAL_CONSUMPTION_NOMINAL_MAX: .nan\nFAILSAFE_CONSUMPTION_ACTIVE_POWER_LIMIT: 4200\n", "CONTRACTUAL_CONSUMPTION_NOMINAL_MAX must be a finite number"},
		{"FAILSAFE_CONSUMPTION required", noRequired, "CONTRACTUAL_CONSUMPTION_NOMINAL_MAX: 11000\n", "FAILSAFE_CONSUMPTION_ACTIVE_POWER_LIMIT is required"},
		{"FAILSAFE_CONSUMPTION negative", noRequired, "CONTRACTUAL_CONSUMPTION_NOMINAL_MAX: 11000\nFAILSAFE_CONSUMPTION_ACTIVE_POWER_LIMIT: -5\n", "FAILSAFE_CONSUMPTION_ACTIVE_POWER_LIMIT must not be negative"},
		{"FAILSAFE_CONSUMPTION Inf", noRequired, "CONTRACTUAL_CONSUMPTION_NOMINAL_MAX: 11000\nFAILSAFE_CONSUMPTION_ACTIVE_POWER_LIMIT: .inf\n", "FAILSAFE_CONSUMPTION_ACTIVE_POWER_LIMIT must be a finite number"},
		{"PRODUCTION_NOMINAL_MAX negative", minimumYAML, "PRODUCTION_NOMINAL_MAX: -1\n", "PRODUCTION_NOMINAL_MAX must not be negative"},
		{"PRODUCTION_NOMINAL_MAX Inf", minimumYAML, "PRODUCTION_NOMINAL_MAX: -.inf\n", "PRODUCTION_NOMINAL_MAX must be a finite number"},
		{"FAILSAFE_PRODUCTION negative", minimumYAML, "FAILSAFE_PRODUCTION_ACTIVE_POWER_LIMIT: -1\n", "FAILSAFE_PRODUCTION_ACTIVE_POWER_LIMIT must not be negative"},
		{"FAILSAFE_PRODUCTION NaN", minimumYAML, "FAILSAFE_PRODUCTION_ACTIVE_POWER_LIMIT: .nan\n", "FAILSAFE_PRODUCTION_ACTIVE_POWER_LIMIT must be a finite number"},

		// --- Failsafe / timing ---
		{"FAILSAFE_DURATION_MINIMUM low", minimumYAML, "FAILSAFE_DURATION_MINIMUM: 119m\n", "FAILSAFE_DURATION_MINIMUM must be 2h0m0s..24h0m0s"},
		{"FAILSAFE_DURATION_MINIMUM high", minimumYAML, "FAILSAFE_DURATION_MINIMUM: 24h1s\n", "FAILSAFE_DURATION_MINIMUM must be 2h0m0s..24h0m0s"},
		{"HEARTBEAT_TIMEOUT low", minimumYAML, "HEARTBEAT_TIMEOUT: 2s\n", "HEARTBEAT_TIMEOUT must be > 2s and <= 1m0s"},
		{"HEARTBEAT_TIMEOUT high", minimumYAML, "HEARTBEAT_TIMEOUT: 61s\n", "HEARTBEAT_TIMEOUT must be > 2s and <= 1m0s"},
		{"STATE_INTERVAL positive", minimumYAML, "STATE_INTERVAL: -1s\n", "STATE_INTERVAL must be > 0"},
		{"TEST_LIMIT_TTL positive", minimumYAML, "TEST_LIMIT_TTL: 0s\n", "TEST_LIMIT_TTL must be > 0"},
		{"LIMIT_LOG_RETENTION minimum", minimumYAML, "LIMIT_LOG_RETENTION: 17519h\n", "LIMIT_LOG_RETENTION must be >= 17520h0m0s"},
		{"duration unit", minimumYAML, "TEST_LIMIT_TTL: 15\n", "TEST_LIMIT_TTL must be a duration with a unit"},

		// --- Trace ---
		{"TRACE_MAX_SIZE positive", minimumYAML, "TRACE_MAX_SIZE: 0\n", "TRACE_MAX_SIZE must be > 0"},
		{"TRACE_MAX_FILES positive", minimumYAML, "TRACE_MAX_FILES: -1\n", "TRACE_MAX_FILES must be > 0"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, err := Load(strings.NewReader(tc.base+tc.yaml), nil)
			v, ok := errors.AsType[*ValidationError](err)
			if !ok {
				t.Fatalf("err = %v (%T), want *ValidationError", err, err)
			}
			if len(v.Issues) != 1 {
				t.Errorf("want exactly one issue, got %q", v.Issues)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error %q does not contain %q", err, tc.want)
			}
		})
	}
}

// The edges of every range are accepted.
func TestValidationAcceptsRangeEdges(t *testing.T) {
	t.Parallel()
	for _, yaml := range []string{
		"SHIP_PORT: 1\n",
		"SHIP_PORT: 65535\n",
		"FAILSAFE_DURATION_MINIMUM: 2h\n",
		"FAILSAFE_DURATION_MINIMUM: 24h\n",
		"HEARTBEAT_TIMEOUT: 2001ms\n",
		"HEARTBEAT_TIMEOUT: 60s\n",
		"LIMIT_LOG_RETENTION: 17520h\n",
		"STATE_INTERVAL: 1ns\n",
		"PRODUCTION_NOMINAL_MAX: 0\n",
		"FAILSAFE_PRODUCTION_ACTIVE_POWER_LIMIT: 0\n",
		"REMOTE_IP: \"fe80::1\"\n",
		"REMOTE_IP: 192.168.1.30\n",
		"MDNS_PROVIDER: Avahi\n",
		"MDNS_PROVIDER: zeroconf\n",
		"MQTT_TOPIC: home/eebus\n",
		"DEVICE_SERIAL: \"\"\n",
		"WEB_ENABLE: false\nWEB_BIND: garbage\n",
		"WEB_ENABLE: false\nWEB_ALLOWED_PEERS: [garbage]\n",
		"WEB_ENABLE: true\nWEB_ALLOWED_HOSTS: [nas.local, bridge, \"2001:db8::1\"]\n",
	} {
		if _, err := Load(strings.NewReader(minimumYAML+yaml), nil); err != nil {
			t.Errorf("%q refused: %v", yaml, err)
		}
	}
}

func TestFloatEnvOverridesRefuseNaNAndInf(t *testing.T) {
	t.Parallel()
	for _, v := range []string{"NaN", "Inf", "-Inf", "-1"} {
		_, err := Load(strings.NewReader(minimumYAML), fakeEnv{vars: map[string]string{"EEBUS_FAILSAFE_CONSUMPTION_ACTIVE_POWER_LIMIT": v}})
		if err == nil || !strings.Contains(err.Error(), "FAILSAFE_CONSUMPTION_ACTIVE_POWER_LIMIT") {
			t.Errorf("EEBUS_FAILSAFE_CONSUMPTION_ACTIVE_POWER_LIMIT=%s: err = %v", v, err)
		}
	}
}

// The announced name parts and the SHIP id keep the byte limits of the SHIP
// test specification V1.0.0 §4.1.1. Our share of TC_SHIP_MDNS_001 only: the
// keys the library fills in are not checked here.
// Bite: remove the length rule in Validate.
func TestATC_TC_SHIP_MDNS_001_IdentityLengths(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		key   string
		limit int
	}{{"DEVICE_BRAND", 32}, {"DEVICE_MODEL", 32}, {"SHIP_ID", 63}} {
		for name, c := range map[string]struct {
			value string
			ok    bool
		}{
			"at the limit":    {strings.Repeat("a", tc.limit), true},
			"one byte over":   {strings.Repeat("a", tc.limit+1), false},
			"bytes not runes": {strings.Repeat("a", tc.limit-1) + "ü", false},
		} {
			_, err := Load(strings.NewReader(minimumYAML+tc.key+": \""+c.value+"\"\n"), nil)
			switch {
			case c.ok && err != nil:
				t.Errorf("%s, %s: refused: %v", tc.key, name, err)
			case !c.ok && (err == nil || !strings.Contains(err.Error(), tc.key+" must be at most")):
				t.Errorf("%s, %s: err = %v, want a length issue", tc.key, name, err)
			}
		}
	}
}
