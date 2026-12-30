// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package config

import (
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"net"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"sukramj.dev/go-mqtt/protocol"
)

// ValidationError is returned by [Validate] when the loaded config
// fails one or more range or shape checks. The Issues slice contains
// human-readable problem descriptions in declaration order, each naming
// the key and the rule, so the caller can log them all in one shot.
type ValidationError struct {
	Issues []string
}

// Error implements the error interface.
func (e *ValidationError) Error() string {
	if len(e.Issues) == 1 {
		return "config: " + e.Issues[0]
	}
	return fmt.Sprintf("config: %d validation issue(s):\n  - %s",
		len(e.Issues), strings.Join(e.Issues, "\n  - "))
}

// allowedLanguages is the set of UI / HA display languages.
var allowedLanguages = map[string]bool{
	"en": true,
	"de": true,
}

// allowedMDNSProviders is the set of MDNS_PROVIDER values.
var allowedMDNSProviders = map[string]bool{
	MDNSProviderAuto:     true,
	MDNSProviderAvahi:    true,
	MDNSProviderZeroconf: true,
}

// Range limits of the eeBUS keys.
const (
	minFailsafeDurationMinimum = 2 * time.Hour
	maxFailsafeDurationMinimum = 24 * time.Hour
	minHeartbeatTimeout        = 2 * time.Second // exclusive
	maxHeartbeatTimeout        = 60 * time.Second
	minLimitLogRetention       = 17520 * time.Hour // 2 years of 365 days
	skiHexLen                  = 40
	maxTXTName                 = 32 // bytes, brand and model in the mDNS TXT record
	maxShipID                  = 63 // bytes
)

// Validate checks the post-defaults config and returns a
// [*ValidationError] aggregating every problem.
func Validate(c *Config) error {
	var issues []string
	add := func(format string, args ...any) {
		issues = append(issues, fmt.Sprintf(format, args...))
	}

	// --- MQTT ---
	if c.MQTTServer == "" {
		add("MQTT_SERVER is required")
	}
	if c.MQTTPort < 1 || c.MQTTPort > 65535 {
		add("MQTT_PORT must be 1..65535, got %d", c.MQTTPort)
	}
	if err := checkInstanceName(c.MQTTTopic); err != nil {
		add("MQTT_TOPIC %q: %v", c.MQTTTopic, err)
	}
	if c.MQTTTLSCA != "" && c.MQTTTLSInsecure {
		// A CA to verify against and "do not verify" contradict each
		// other; refusing beats guessing which one the operator meant.
		add("MQTT_TLS_CA and MQTT_TLS_INSECURE are mutually exclusive: set MQTT_TLS_CA to verify the broker against your CA, or MQTT_TLS_INSECURE to skip verification, not both")
	}
	if c.MQTTStatsInterval < 0 || c.MQTTStatsInterval > 86400 {
		add("MQTT_STATS_INTERVAL must be 0..86400 seconds, got %d", c.MQTTStatsInterval)
	}

	// --- HASS ---
	if c.HASSBirthTopic != "" {
		if err := protocol.ValidateTopicName(c.HASSBirthTopic); err != nil {
			add("HASS_BIRTH_TOPIC %q is not a valid MQTT topic name: %v", c.HASSBirthTopic, err)
		}
	}
	if c.HASSBirthGracetime < 0 || c.HASSBirthGracetime > 600 {
		add("HASS_BIRTH_GRACETIME must be 0..600 seconds, got %d", c.HASSBirthGracetime)
	}

	// --- Web UI ---
	// Only meaningful when the server is enabled; an unused bind address
	// shouldn't block startup of a pure-MQTT deployment.
	if c.WebEnable {
		_, port, err := net.SplitHostPort(c.WebBind)
		if err != nil {
			add("WEB_BIND must be host:port, got %q: %v", c.WebBind, err)
		} else if p, perr := strconv.Atoi(port); perr != nil || p < 1 || p > 65535 {
			add("WEB_BIND port must be 1..65535, got %q", port)
		}
		// Basic auth is all-or-nothing.
		if (c.WebUser == "") != (c.WebPassword == "") {
			add("WEB_USER and WEB_PASSWORD must both be set or both be empty")
		}
		issues = append(issues, webAccessIssues(c)...)
	}

	// --- Localisation ---
	if !allowedLanguages[c.Language] {
		add("LANGUAGE must be one of [de en], got %q", c.Language)
	}

	// --- SHIP / mDNS ---
	if c.ShipPort < 1 || c.ShipPort > 65535 {
		add("SHIP_PORT must be 1..65535, got %d", c.ShipPort)
	}
	if !allowedMDNSProviders[c.MDNSProvider] {
		add("MDNS_PROVIDER must be one of [auto avahi zeroconf], got %q", c.MDNSProvider)
	}

	// --- Remote ---
	if c.RemoteSKI != "" {
		if _, err := hex.DecodeString(c.RemoteSKI); err != nil || len(c.RemoteSKI) != skiHexLen {
			add("REMOTE_SKI must be empty or %d hex digits (spaces, colons and dashes are ignored), got %q", skiHexLen, c.RemoteSKI)
		}
	}
	if c.RemoteIP != "" && net.ParseIP(c.RemoteIP) == nil {
		add("REMOTE_IP must be empty or an IP address, got %q", c.RemoteIP)
	}

	// --- Device identity ---
	if c.DeviceBrand == "" {
		add("DEVICE_BRAND must not be empty")
	}
	if c.DeviceModel == "" {
		add("DEVICE_MODEL must not be empty")
	}
	// The announced TXT record: byte limits of the SHIP test specification
	// V1.0.0 §4.1.1, TC_SHIP_MDNS_001 (notes/transport-ids.md §7.2).
	for _, f := range []struct {
		key, value string
		limit      int
	}{
		{"DEVICE_BRAND", c.DeviceBrand, maxTXTName},
		{"DEVICE_MODEL", c.DeviceModel, maxTXTName},
		{"SHIP_ID", c.ShipID, maxShipID},
	} {
		if len(f.value) > f.limit {
			add("%s must be at most %d bytes, got %d", f.key, f.limit, len(f.value))
		}
	}

	// --- Power values (W) ---
	// Every power value refuses NaN, infinity and negatives first; the
	// key-specific lower bound applies to a finite value only.
	power := func(key string, v float64, positive bool) {
		switch {
		case math.IsNaN(v) || math.IsInf(v, 0):
			add("%s must be a finite number of W, got %v", key, v)
		case v < 0:
			add("%s must not be negative, got %v", key, v)
		case positive && v == 0:
			add("%s is required and must be > 0 W", key)
		}
	}
	power("CONTRACTUAL_CONSUMPTION_NOMINAL_MAX", c.ContractualConsumptionNominalMax, true)
	power("FAILSAFE_CONSUMPTION_ACTIVE_POWER_LIMIT", c.FailsafeConsumptionActivePowerLimit, true)
	power("PRODUCTION_NOMINAL_MAX", c.ProductionNominalMax, false)
	if c.FailsafeProductionActivePowerLimit != nil {
		power("FAILSAFE_PRODUCTION_ACTIVE_POWER_LIMIT", *c.FailsafeProductionActivePowerLimit, false)
	}

	// --- Failsafe / timing ---
	if c.FailsafeDurationMinimum < minFailsafeDurationMinimum || c.FailsafeDurationMinimum > maxFailsafeDurationMinimum {
		add("FAILSAFE_DURATION_MINIMUM must be %s..%s, got %s",
			minFailsafeDurationMinimum, maxFailsafeDurationMinimum, c.FailsafeDurationMinimum)
	}
	if c.HeartbeatTimeout <= minHeartbeatTimeout || c.HeartbeatTimeout > maxHeartbeatTimeout {
		add("HEARTBEAT_TIMEOUT must be > %s and <= %s, got %s",
			minHeartbeatTimeout, maxHeartbeatTimeout, c.HeartbeatTimeout)
	}
	if c.StateInterval <= 0 {
		add("STATE_INTERVAL must be > 0, got %s", c.StateInterval)
	}
	if c.TestLimitTTL <= 0 {
		add("TEST_LIMIT_TTL must be > 0, got %s", c.TestLimitTTL)
	}
	if c.LimitLogRetention < minLimitLogRetention {
		add("LIMIT_LOG_RETENTION must be >= %s (2 years), got %s", minLimitLogRetention, c.LimitLogRetention)
	}

	// --- Grid meter ---
	gridKeys := map[string]string{}
	for _, t := range c.GridTopics() {
		if t.Topic == "" {
			continue
		}
		if !c.GridServing() {
			add("%s needs GRID_POWER_TOPIC", t.Key)
		}
		if err := protocol.ValidateTopicName(t.Topic); err != nil {
			add("%s %q is not a valid MQTT topic name: %v", t.Key, t.Topic, err)
		}
		// evcc/grid/* would hand the box its own values back
		if t.Topic == c.MQTTTopic || strings.HasPrefix(t.Topic, c.MQTTTopic+"/") {
			add("%s %q must not be one of this bridge's own topics (below MQTT_TOPIC)", t.Key, t.Topic)
		}
		if other, ok := gridKeys[t.Topic]; ok {
			add("%s and %s must not name the same topic", other, t.Key)
		}
		gridKeys[t.Topic] = t.Key
	}
	if c.GridServing() {
		if c.GridEnergyTopic == "" {
			add("GRID_ENERGY_TOPIC is required with GRID_POWER_TOPIC")
		}
		if c.GridReturnEnergyTopic == "" {
			add("GRID_RETURN_ENERGY_TOPIC is required with GRID_POWER_TOPIC")
		}
	}
	if c.GridEnergyUnit != "kWh" && c.GridEnergyUnit != "Wh" {
		add("GRID_ENERGY_UNIT must be kWh or Wh, got %q", c.GridEnergyUnit)
	}
	switch {
	case c.GridTimeout <= 0:
		add("GRID_TIMEOUT must be > 0, got %s", c.GridTimeout)
	case c.GridUpdateInterval <= 0:
		add("GRID_UPDATE_INTERVAL must be > 0, got %s", c.GridUpdateInterval)
	case c.GridUpdateInterval >= c.GridTimeout:
		add("GRID_UPDATE_INTERVAL must be < GRID_TIMEOUT, got %s and %s", c.GridUpdateInterval, c.GridTimeout)
	}

	// --- Trace ---
	if c.TraceMaxSize <= 0 {
		add("TRACE_MAX_SIZE must be > 0 MB, got %d", c.TraceMaxSize)
	}
	if c.TraceMaxFiles <= 0 {
		add("TRACE_MAX_FILES must be > 0, got %d", c.TraceMaxFiles)
	}

	if len(issues) > 0 {
		return &ValidationError{Issues: issues}
	}
	return nil
}

// errInvalidInstanceName is wrapped by [checkInstanceName].
var errInvalidInstanceName = errors.New("invalid instance name")

// checkInstanceName refuses an MQTT_TOPIC no topic can be published
// under. It is a port of go-hamqtt v0.45.0 topic.checkName with
// multiLevel = true (topic/smarthome.go:171-202, unsafeRune in
// topic/topic.go:235-247), the check go-mtec2mqtt runs through
// topic.NewSmartHomeMultiLevel; go-hamqtt is not a dependency of this
// module yet. A multi-level name ("home/eebus") is accepted; invalid
// UTF-8, a rune no topic can carry, a leading `$`, wildcards, NUL and
// empty levels are refused.
func checkInstanceName(name string) error {
	if name == "" {
		return fmt.Errorf("%w: empty", errInvalidInstanceName)
	}
	if !utf8.ValidString(name) {
		return fmt.Errorf("%w: %q is not valid UTF-8", errInvalidInstanceName, name)
	}
	for _, r := range name {
		if r != '/' && unsafeTopicRune(r) {
			return fmt.Errorf("%w: %q contains %U, which no topic can carry", errInvalidInstanceName, name, r)
		}
	}
	if strings.HasPrefix(name, "$") {
		return fmt.Errorf("%w: %q starts with $, which MQTT reserves for the broker", errInvalidInstanceName, name)
	}
	if strings.ContainsAny(name, "+#\x00") {
		return fmt.Errorf("%w: %q contains a wildcard or NUL", errInvalidInstanceName, name)
	}
	if strings.Contains(name, "/") && slices.Contains(strings.Split(name, "/"), "") {
		return fmt.Errorf("%w: %q has an empty level", errInvalidInstanceName, name)
	}
	return nil
}

// unsafeTopicRune is go-hamqtt v0.45.0 topic.unsafeRune
// (topic/topic.go:235-247).
func unsafeTopicRune(r rune) bool {
	switch {
	case r == '/', r == '+', r == '#', r == ' ':
		return true
	case unicode.IsControl(r):
		return true
	case r >= 0xFDD0 && r <= 0xFDEF, r&0xFFFE == 0xFFFE:
		return true
	case r == 0x2028, r == 0x2029:
		return true
	}
	return false
}
