// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package config

import (
	"strings"
	"time"
)

// Default values applied when the YAML omits a field. Changing one changes
// the behaviour of every configuration that omits it. The eeBUS values are
// explained at the fields of [Config].
const (
	// DefaultMQTTTopic is the instance name when MQTT_TOPIC is unset.
	DefaultMQTTTopic = "eebus"

	// DefaultMQTTMaintenance and DefaultMQTTStatsInterval are the
	// mqtt-smarthome 2.0 §7 defaults: maintenance on, stats every 60 s.
	DefaultMQTTMaintenance   = true
	DefaultMQTTStatsInterval = 60

	DefaultMQTTLogin    = ""
	DefaultMQTTPassword = ""

	// DefaultMQTTTLS / DefaultMQTTTLSInsecure / DefaultMQTTTLSCA: TLS is
	// opt-in, and with TLS on, verification stays on unless explicitly
	// changed. All three equal their zero value, so applyDefaults does not
	// assign them — the constants document the keys' defaults.
	DefaultMQTTTLS         = false
	DefaultMQTTTLSInsecure = false
	DefaultMQTTTLSCA       = ""

	DefaultHASSEnable         = false
	DefaultHASSBaseTopic      = "homeassistant"
	DefaultHASSBirthGracetime = 15

	// DefaultWebBind binds the optional UI to localhost only.
	DefaultWebBind = "127.0.0.1:8080"

	// DefaultLanguage is the fallback UI / HA display language.
	DefaultLanguage = "en"

	DefaultShipPort       = 4712
	DefaultMDNSProvider   = MDNSProviderAuto
	DefaultDataDir        = "./data"
	DefaultPairingService = true

	DefaultDeviceVendor = "SukramJ"
	DefaultDeviceBrand  = "go-eebus2mqtt"
	DefaultDeviceModel  = "HEMS"

	DefaultProductionNominalMax = 0.0

	DefaultFailsafeDurationMinimum   = 2 * time.Hour
	DefaultFailsafeExitAfterDuration = false
	DefaultHeartbeatTimeout          = 4 * time.Second
	DefaultStateInterval             = 10 * time.Second
	DefaultGridTimeout               = 90 * time.Second // evcc f8b532c8a: cmd/setup.go:1099, 3 × 30 s
	DefaultGridUpdateInterval        = 10 * time.Second
	DefaultGridEnergyUnit            = "kWh"
	DefaultTestLimitTTL              = 15 * time.Minute
	DefaultLimitLogRetention         = 26280 * time.Hour // 3 years of 365 days

	DefaultTraceEnable   = false
	DefaultTraceMaxSize  = 50 // MB
	DefaultTraceMaxFiles = 5
)

// MDNS_PROVIDER values.
const (
	MDNSProviderAuto     = "auto"
	MDNSProviderAvahi    = "avahi"
	MDNSProviderZeroconf = "zeroconf"
)

// rawHasKey reports whether raw contains key, compared case-
// insensitively. [Load] already upper-cases every raw key (see
// [canonicalKeys]: yaml.v3 itself matches keys to yaml tags exactly), so
// the case-insensitive compare is a second line, kept so a caller that
// passes a raw map of its own cannot have an explicit value treated as
// absent and silently replaced by the default.
func rawHasKey(raw map[string]any, key string) bool {
	for k := range raw {
		if strings.EqualFold(k, key) {
			return true
		}
	}
	return false
}

// applyDefaults fills in any field whose YAML+env round left it unset
// with the documented default, and normalises the string fields whose
// spelling does not matter (trimming, SKI separators).
//
// For fields where the zero value is itself a value [Validate] must see —
// a legal setting (MQTT_MAINTENANCE: false, MQTT_STATS_INTERVAL: 0,
// HASS_BIRTH_GRACETIME: 0, PAIRING_SERVICE: false) or an illegal one that
// must be refused rather than replaced (SHIP_PORT: 0, a duration of 0,
// TRACE_MAX_SIZE: 0, an empty DEVICE_BRAND) — key presence in raw, not
// the zero value, decides whether the default applies. raw is the merged
// file+env key set; presence is checked case-insensitively via
// [rawHasKey]. Fields without a default — the mandatory values — are left
// at zero and caught by [Validate].
func applyDefaults(c *Config, raw map[string]any) {
	// --- MQTT ---
	if c.MQTTTopic == "" {
		c.MQTTTopic = DefaultMQTTTopic
	}
	if !rawHasKey(raw, "MQTT_PORT") {
		// The scheme's IANA port: 8883 with MQTT_TLS, 1883 without. Only
		// when the key is absent — an explicit value, even a wrong one,
		// is the operator's and goes to Validate.
		c.MQTTPort = mqttDefaultPlainPort
		if c.MQTTTLS {
			c.MQTTPort = mqttDefaultTLSPort
		}
	}
	if !rawHasKey(raw, "MQTT_MAINTENANCE") {
		c.MQTTMaintenance = DefaultMQTTMaintenance
	}
	if !rawHasKey(raw, "MQTT_STATS_INTERVAL") {
		// An explicit 0 switches the stats off and must survive.
		c.MQTTStatsInterval = DefaultMQTTStatsInterval
	}

	// --- HASS ---
	c.HASSBaseTopic = NormalizeHASSBaseTopic(c.HASSBaseTopic)
	// Compared byte for byte with what Home Assistant publishes; stray
	// spaces from YAML or an env var would never match. Empty stays empty.
	c.HASSBirthTopic = strings.TrimSpace(c.HASSBirthTopic)
	if !rawHasKey(raw, "HASS_BIRTH_GRACETIME") {
		// An explicit 0 disables the startup grace wait.
		c.HASSBirthGracetime = DefaultHASSBirthGracetime
	}

	// --- Web / localisation ---
	if c.WebBind == "" {
		c.WebBind = DefaultWebBind
	}
	c.WebAllowedHosts = normalizeList(c.WebAllowedHosts)
	c.WebTrustedProxies = normalizeList(c.WebTrustedProxies)
	c.WebAllowedPeers = normalizeList(c.WebAllowedPeers)
	if c.Language == "" {
		c.Language = DefaultLanguage
	}

	// --- SHIP / mDNS ---
	if !rawHasKey(raw, "SHIP_PORT") {
		c.ShipPort = DefaultShipPort
	}
	c.ShipID = strings.TrimSpace(c.ShipID)
	c.ShipInterfaces = normalizeList(c.ShipInterfaces)
	c.MDNSProvider = strings.ToLower(strings.TrimSpace(c.MDNSProvider))
	if c.MDNSProvider == "" {
		c.MDNSProvider = DefaultMDNSProvider
	}

	// --- Files ---
	c.DataDir = strings.TrimSpace(c.DataDir)
	if c.DataDir == "" {
		c.DataDir = DefaultDataDir
	}
	c.CertFile = strings.TrimSpace(c.CertFile)
	c.KeyFile = strings.TrimSpace(c.KeyFile)

	// --- Remote ---
	c.RemoteSKI = NormalizeSKI(c.RemoteSKI)
	c.RemoteIP = strings.TrimSpace(c.RemoteIP)
	if !rawHasKey(raw, "PAIRING_SERVICE") {
		c.PairingService = DefaultPairingService
	}

	// --- Device identity ---
	// Presence decides: an explicitly empty DEVICE_BRAND or DEVICE_MODEL
	// is refused by Validate instead of being replaced by the default.
	if !rawHasKey(raw, "DEVICE_VENDOR") {
		c.DeviceVendor = DefaultDeviceVendor
	}
	if !rawHasKey(raw, "DEVICE_BRAND") {
		c.DeviceBrand = DefaultDeviceBrand
	}
	if !rawHasKey(raw, "DEVICE_MODEL") {
		c.DeviceModel = DefaultDeviceModel
	}
	c.DeviceVendor = strings.TrimSpace(c.DeviceVendor)
	c.DeviceBrand = strings.TrimSpace(c.DeviceBrand)
	c.DeviceModel = strings.TrimSpace(c.DeviceModel)
	c.DeviceSerial = strings.TrimSpace(c.DeviceSerial)

	// --- Failsafe / timing ---
	// A duration of 0 is out of range for every one of these keys, so an
	// explicit 0 must reach Validate rather than become the default.
	durations := []struct {
		key string
		dst *time.Duration
		def time.Duration
	}{
		{"FAILSAFE_DURATION_MINIMUM", &c.FailsafeDurationMinimum, DefaultFailsafeDurationMinimum},
		{"HEARTBEAT_TIMEOUT", &c.HeartbeatTimeout, DefaultHeartbeatTimeout},
		{"STATE_INTERVAL", &c.StateInterval, DefaultStateInterval},
		{"GRID_TIMEOUT", &c.GridTimeout, DefaultGridTimeout},
		{"GRID_UPDATE_INTERVAL", &c.GridUpdateInterval, DefaultGridUpdateInterval},
		{"TEST_LIMIT_TTL", &c.TestLimitTTL, DefaultTestLimitTTL},
		{"LIMIT_LOG_RETENTION", &c.LimitLogRetention, DefaultLimitLogRetention},
	}
	for _, d := range durations {
		if !rawHasKey(raw, d.key) {
			*d.dst = d.def
		}
	}

	// --- Grid meter ---
	for _, t := range []*string{
		&c.GridPowerTopic, &c.GridEnergyTopic, &c.GridReturnEnergyTopic,
		&c.GridCurrentL1Topic, &c.GridCurrentL2Topic, &c.GridCurrentL3Topic,
		&c.GridVoltageL1Topic, &c.GridVoltageL2Topic, &c.GridVoltageL3Topic,
	} {
		*t = strings.TrimSpace(*t)
	}
	c.GridEnergyUnit = strings.TrimSpace(c.GridEnergyUnit)
	if c.GridEnergyUnit == "" {
		c.GridEnergyUnit = DefaultGridEnergyUnit
	}

	// --- Trace ---
	if !rawHasKey(raw, "TRACE_MAX_SIZE") {
		c.TraceMaxSize = DefaultTraceMaxSize
	}
	if !rawHasKey(raw, "TRACE_MAX_FILES") {
		c.TraceMaxFiles = DefaultTraceMaxFiles
	}
}

// normalizeList trims every entry and drops the empty ones; an empty
// result is nil.
func normalizeList(in []string) []string {
	var out []string
	for _, s := range in {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}

// NormalizeSKI strips spaces, colons and dashes from s and lower-cases
// it, so a SKI copied as "AB:CD:…" or "ab cd …" compares equal to its
// plain hex spelling. It does not check the result; [Validate] does.
func NormalizeSKI(s string) string {
	s = strings.Map(func(r rune) rune {
		switch r {
		case ' ', '\t', ':', '-':
			return -1
		}
		return r
	}, s)
	return strings.ToLower(s)
}

// NormalizeHASSBaseTopic trims a trailing slash off the Home Assistant
// discovery prefix and applies [DefaultHASSBaseTopic] to an empty value.
//
// HASS_BASE_TOPIC is a PREFIX and every consumer appends "/<something>"
// to it, so a value written "homeassistant/" would produce a double slash
// in any spelling that does not trim it (go-mtec2mqtt's
// NormalizeHASSBaseTopic records the defect this prevents). Normalising
// at the boundary leaves nothing for a second spelling downstream to
// disagree about.
func NormalizeHASSBaseTopic(s string) string {
	s = strings.TrimRight(s, "/")
	if s == "" {
		return DefaultHASSBaseTopic
	}
	return s
}

// Defaults is a configuration in which nothing was set.
func Defaults() *Config {
	c := &Config{}
	applyDefaults(c, map[string]any{})
	return c
}
