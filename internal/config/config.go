// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

// Package config holds the daemon's runtime settings: one flat YAML
// document whose keys are the field tags below.
//
// Values flow: YAML file → env overrides (EEBUS_* prefix) → defaults →
// validation. The result is a single typed [Config] the rest of the
// daemon reads from.
//
// The key set is the family keys (MQTT_*, HASS_*, WEB_*, LANGUAGE, DEBUG)
// as in go-mtec2mqtt, plus the eeBUS keys of config-template.yaml.
package config

import (
	"crypto/tls"
	"fmt"
	"path/filepath"
	"time"

	"sukramj.dev/go-mqtt"
)

// Daemon-wide constants: the env-var prefix and the config file lookup.
const (
	EnvPrefix  = "EEBUS_"
	AppDirName = "eebus2mqtt"
	ConfigFile = "config.yaml"
)

// File names below DATA_DIR used when CERT_FILE / KEY_FILE are empty.
const (
	certFileName = "cert.pem"
	keyFileName  = "key.pem"
)

// Config is the validated daemon configuration. Fields are flat to
// match the YAML keys 1:1 — grouping into sub-structs would force a
// custom unmarshaller for what is otherwise a trivial yaml.v3 decode.
//
// Integer time values of the family keys (MQTT_STATS_INTERVAL,
// HASS_BIRTH_GRACETIME) are plain seconds as in go-mtec2mqtt; the eeBUS
// time values are time.Duration, written as Go duration strings ("2h",
// "4s", "15m").
type Config struct {
	// --- MQTT ---
	MQTTServer   string `yaml:"MQTT_SERVER"`
	MQTTPort     int    `yaml:"MQTT_PORT"`
	MQTTLogin    string `yaml:"MQTT_LOGIN"`
	MQTTPassword string `yaml:"MQTT_PASSWORD"`
	// MQTTTopic is the mqtt-smarthome instance name, the first level of
	// every topic this daemon publishes. Defaults to [DefaultMQTTTopic];
	// an explicitly configured value is kept verbatim. It is the ONLY
	// thing that keeps two instances on one broker apart.
	MQTTTopic string `yaml:"MQTT_TOPIC"`
	// MQTTMaintenance enables the mqtt-smarthome maintenance topics. On
	// by default; anyone who may publish on the broker can then use them,
	// so an unsecured broker should run with it off.
	MQTTMaintenance bool `yaml:"MQTT_MAINTENANCE"`
	// MQTTStatsInterval is the period of the maintenance stats topic in
	// seconds. Default 60; 0 switches the topic off.
	MQTTStatsInterval int `yaml:"MQTT_STATS_INTERVAL"`
	// MQTTTLS enables TLS for the broker connection: the daemon dials
	// tls:// instead of tcp:// (default port 8883 instead of 1883, see
	// [Config.MQTTBrokerURL]). Off by default.
	MQTTTLS bool `yaml:"MQTT_TLS"`
	// MQTTTLSInsecure, when true AND MQTTTLS is true, disables broker
	// certificate verification. A dangerous opt-in for self-signed
	// certificates on a broker the operator controls; prefer
	// [Config.MQTTTLSCA]. The two are mutually exclusive.
	MQTTTLSInsecure bool `yaml:"MQTT_TLS_INSECURE"`
	// MQTTTLSCA is the path of a PEM CA bundle the broker certificate is
	// verified against, replacing the system roots. Empty (default)
	// verifies against the system roots. Only takes effect when MQTTTLS
	// is true.
	MQTTTLSCA string `yaml:"MQTT_TLS_CA"`

	// --- Home Assistant ---
	HASSEnable    bool   `yaml:"HASS_ENABLE"`
	HASSBaseTopic string `yaml:"HASS_BASE_TOPIC"`
	// HASSBirthTopic is where Home Assistant announces itself (its MQTT
	// birth message). Empty means the library default; set it only when
	// the birth topic was changed in Home Assistant's MQTT options.
	HASSBirthTopic     string `yaml:"HASS_BIRTH_TOPIC"`
	HASSBirthGracetime int    `yaml:"HASS_BIRTH_GRACETIME"` // seconds

	// --- Web UI (optional status/health dashboard) ---
	// WebEnable toggles the embedded HTTP server. Off by default.
	WebEnable bool `yaml:"WEB_ENABLE"`
	// WebBind is the listen address "host:port". Defaults to
	// 127.0.0.1:8080 — localhost-only.
	WebBind string `yaml:"WEB_BIND"`
	// WebUser / WebPassword enable HTTP Basic auth when both are set.
	WebUser     string `yaml:"WEB_USER"`
	WebPassword string `yaml:"WEB_PASSWORD"`
	// WebAllowedHosts are the names the page is opened by, without a port.
	// Without credentials the page answers its IP address, localhost and
	// these names. A YAML list; the env override is comma-separated,
	// here and in the two keys below.
	WebAllowedHosts []string `yaml:"WEB_ALLOWED_HOSTS"`
	// WebTrustedProxies are the addresses or CIDR prefixes of proxies that
	// sign their users in and may name any host, such as Home Assistant's
	// Ingress; read them through [Config.TrustedProxies].
	WebTrustedProxies []string `yaml:"WEB_TRUSTED_PROXIES"`
	// WebAllowedPeers are the addresses or CIDR prefixes that may connect to
	// the page; empty means every address. Read them through
	// [Config.AllowedPeers].
	WebAllowedPeers []string `yaml:"WEB_ALLOWED_PEERS"`

	// --- Localisation ---
	// Language selects the UI / Home Assistant display language: "en"
	// (default) or "de".
	Language string `yaml:"LANGUAGE"`

	// --- Misc ---
	Debug bool `yaml:"DEBUG"`

	// --- SHIP / mDNS ---
	// ShipPort is the SHIP/WebSocket listen port. Default 4712 (evcc
	// counterpart: eebus `port`).
	ShipPort int `yaml:"SHIP_PORT"`
	// ShipID is the SHIP identifier. Empty means the identity package
	// generates one once and persists it (evcc: eebus `shipid`).
	ShipID string `yaml:"SHIP_ID"`
	// ShipInterfaces restricts mDNS and listening to these network
	// interfaces; empty means all (evcc: eebus `interfaces`). A YAML list;
	// the env override is comma-separated.
	ShipInterfaces []string `yaml:"SHIP_INTERFACES"`
	// MDNSProvider selects the mDNS implementation: "auto" (default),
	// "avahi" or "zeroconf".
	MDNSProvider string `yaml:"MDNS_PROVIDER"`

	// --- Files ---
	// DataDir holds certificate, key, trust store, limitation log and
	// traces. Default "./data".
	DataDir string `yaml:"DATA_DIR"`
	// CertFile / KeyFile are the certificate and private key paths. Empty
	// (default) means <DATA_DIR>/cert.pem and <DATA_DIR>/key.pem; read
	// them through [Config.CertPath] / [Config.KeyPath].
	CertFile string `yaml:"CERT_FILE"`
	KeyFile  string `yaml:"KEY_FILE"`

	// --- Remote (control box) ---
	// RemoteSKI is the SKI of the remote device trusted by configuration
	// (evcc: hems `ski`). Empty or 40 hex digits; spaces, colons and
	// dashes are stripped and the value lower-cased.
	RemoteSKI string `yaml:"REMOTE_SKI"`
	// RemoteIP is an optional address of the remote device, used besides
	// mDNS. Empty or a valid IP address.
	RemoteIP string `yaml:"REMOTE_IP"`
	// PairingService enables the SHIP Pairing Service listener. Default
	// true (evcc: eebus `secret`).
	PairingService bool `yaml:"PAIRING_SERVICE"`

	// --- Device identity ---
	// DeviceVendor / DeviceBrand / DeviceModel / DeviceSerial are the
	// identity this daemon states (evcc: env EEBUS_VENDOR/BRAND/MODEL/
	// SERIAL). Brand and model must not be empty; an empty serial means
	// the SHIP id.
	DeviceVendor string `yaml:"DEVICE_VENDOR"`
	DeviceBrand  string `yaml:"DEVICE_BRAND"`
	DeviceModel  string `yaml:"DEVICE_MODEL"`
	DeviceSerial string `yaml:"DEVICE_SERIAL"`

	// --- Power values (W) ---
	// ContractualConsumptionNominalMax is the grid connection's
	// contractual maximum consumption in W. Required, > 0 (evcc:
	// `contractualconsumptionnominalmax`).
	ContractualConsumptionNominalMax float64 `yaml:"CONTRACTUAL_CONSUMPTION_NOMINAL_MAX"`
	// FailsafeConsumptionActivePowerLimit is the failsafe consumption
	// limit in W. Required, > 0 (evcc:
	// `failsafeconsumptionactivepowerlimit`).
	FailsafeConsumptionActivePowerLimit float64 `yaml:"FAILSAFE_CONSUMPTION_ACTIVE_POWER_LIMIT"`
	// ProductionNominalMax is the installed generator power in W. Default 0:
	// active LPP limits are declined (evcc: `productionnominalmax`).
	ProductionNominalMax float64 `yaml:"PRODUCTION_NOMINAL_MAX"`
	// FailsafeProductionActivePowerLimit is the failsafe production limit
	// in W; nil when unset, which presets ProductionNominalMax
	// (evcc: `failsafeproductionactivepowerlimit`).
	FailsafeProductionActivePowerLimit *float64 `yaml:"FAILSAFE_PRODUCTION_ACTIVE_POWER_LIMIT"`

	// --- Failsafe / timing ---
	// FailsafeDurationMinimum is the failsafe duration minimum preset,
	// 2h..24h, default 2h (evcc: `failsafedurationminimum`).
	FailsafeDurationMinimum time.Duration `yaml:"FAILSAFE_DURATION_MINIMUM"`
	// FailsafeExitAfterDuration ends failsafe after the failsafe duration
	// minimum even without a heartbeat. Default false: failsafe stays until
	// the heartbeat is back, as in evcc.
	FailsafeExitAfterDuration bool `yaml:"FAILSAFE_EXIT_AFTER_DURATION"`
	// HeartbeatTimeout is the local heartbeat timeout, > 2s and <= 60s,
	// default 4s.
	HeartbeatTimeout time.Duration `yaml:"HEARTBEAT_TIMEOUT"`
	// StateInterval is the state-machine tick, default 10s (evcc: hems
	// `interval`).
	StateInterval time.Duration `yaml:"STATE_INTERVAL"`
	// TestLimitTTL is how long a test limit lasts before it ends by itself,
	// default 15m.
	TestLimitTTL time.Duration `yaml:"TEST_LIMIT_TTL"`
	// LimitLogRetention is how long the limitation log is kept, default
	// 26280h (3 years), never below 17520h (2 years).
	LimitLogRetention time.Duration `yaml:"LIMIT_LOG_RETENTION"`

	// --- Grid meter served to the control box ---
	// The bridge can give the control box the home's grid meter values
	// (MGCP, grid connection point). GridPowerTopic switches it on: total
	// active power in W, positive while importing. A payload is a plain
	// number or {"val": n}.
	GridPowerTopic string `yaml:"GRID_POWER_TOPIC"`
	// GridEnergyTopic / GridReturnEnergyTopic are the imported and the
	// exported energy counter, both positive, in GridEnergyUnit. Required
	// with GRID_POWER_TOPIC.
	GridEnergyTopic       string `yaml:"GRID_ENERGY_TOPIC"`
	GridReturnEnergyTopic string `yaml:"GRID_RETURN_ENERGY_TOPIC"`
	// Phase currents in A (positive for consumption) and voltages L-N in
	// V; only a configured phase is announced to the box.
	GridCurrentL1Topic string `yaml:"GRID_CURRENT_L1_TOPIC"`
	GridCurrentL2Topic string `yaml:"GRID_CURRENT_L2_TOPIC"`
	GridCurrentL3Topic string `yaml:"GRID_CURRENT_L3_TOPIC"`
	GridVoltageL1Topic string `yaml:"GRID_VOLTAGE_L1_TOPIC"`
	GridVoltageL2Topic string `yaml:"GRID_VOLTAGE_L2_TOPIC"`
	GridVoltageL3Topic string `yaml:"GRID_VOLTAGE_L3_TOPIC"`
	// GridEnergyUnit is kWh (default) or Wh.
	GridEnergyUnit string `yaml:"GRID_ENERGY_UNIT"`
	// GridPowerInvert is for a source that publishes export as positive.
	GridPowerInvert bool `yaml:"GRID_POWER_INVERT"`
	// GridTimeout without any new input marks every value invalid,
	// default 90s; GridUpdateInterval bounds the updates to the box
	// except the change to invalid and back, default 10s.
	GridTimeout        time.Duration `yaml:"GRID_TIMEOUT"`
	GridUpdateInterval time.Duration `yaml:"GRID_UPDATE_INTERVAL"`

	// --- Trace ---
	// TraceEnable writes the SHIP/SPINE trace file from start. Default
	// false.
	TraceEnable bool `yaml:"TRACE_ENABLE"`
	// TraceMaxSize is the size in MB at which a trace file is rotated,
	// default 50.
	TraceMaxSize int `yaml:"TRACE_MAX_SIZE"`
	// TraceMaxFiles is the number of rotated trace files kept, default 5.
	TraceMaxFiles int `yaml:"TRACE_MAX_FILES"`
}

// GridTopic is one configured input topic of the grid meter.
type GridTopic struct {
	Key   string // the configuration key
	Topic string // "" when not configured
}

// GridTopics lists every GRID_*_TOPIC key with its value.
func (c *Config) GridTopics() []GridTopic {
	return []GridTopic{
		{"GRID_POWER_TOPIC", c.GridPowerTopic},
		{"GRID_ENERGY_TOPIC", c.GridEnergyTopic},
		{"GRID_RETURN_ENERGY_TOPIC", c.GridReturnEnergyTopic},
		{"GRID_CURRENT_L1_TOPIC", c.GridCurrentL1Topic},
		{"GRID_CURRENT_L2_TOPIC", c.GridCurrentL2Topic},
		{"GRID_CURRENT_L3_TOPIC", c.GridCurrentL3Topic},
		{"GRID_VOLTAGE_L1_TOPIC", c.GridVoltageL1Topic},
		{"GRID_VOLTAGE_L2_TOPIC", c.GridVoltageL2Topic},
		{"GRID_VOLTAGE_L3_TOPIC", c.GridVoltageL3Topic},
	}
}

// GridServing reports whether the grid meter is served to the box.
func (c *Config) GridServing() bool { return c.GridPowerTopic != "" }

// CertPath returns CERT_FILE, or <DATA_DIR>/cert.pem when it is empty.
func (c *Config) CertPath() string {
	if c.CertFile != "" {
		return c.CertFile
	}
	return filepath.Join(c.DataDir, certFileName)
}

// KeyPath returns KEY_FILE, or <DATA_DIR>/key.pem when it is empty.
func (c *Config) KeyPath() string {
	if c.KeyFile != "" {
		return c.KeyFile
	}
	return filepath.Join(c.DataDir, keyFileName)
}

// IgnoredTLSKeys returns the TLS-only keys this configuration sets while
// MQTT_TLS is off, where they have no effect. The daemon warns about
// each; it does not refuse them, because a plain-TCP configuration with
// a prepared CA path is a legitimate intermediate state.
func (c *Config) IgnoredTLSKeys() []string {
	if c.MQTTTLS {
		return nil
	}
	var keys []string
	if c.MQTTTLSInsecure {
		keys = append(keys, "MQTT_TLS_INSECURE")
	}
	if c.MQTTTLSCA != "" {
		keys = append(keys, "MQTT_TLS_CA")
	}
	return keys
}

// Warnings returns the start-up warnings for a configuration that loads
// but carries a setting worth pointing out. Nil when there is none.
func (c *Config) Warnings() []string {
	var w []string
	if c.ProductionNominalMax == 0 {
		w = append(w, "PRODUCTION_NOMINAL_MAX is 0: active LPP limits will be declined")
	}
	for _, key := range c.IgnoredTLSKeys() {
		w = append(w, key+" has no effect while MQTT_TLS is false")
	}
	return w
}

// MQTTTLSConfig builds the tls.Config for the broker connection, or
// returns nil when MQTT_TLS is off. The server name is MQTT_SERVER, the
// bare broker host (it is also the host part of [Config.MQTTBrokerURL]).
// An unusable MQTT_TLS_CA — missing, unreadable, no certificate in it —
// is an error naming the file, so the daemon stops at start-up instead
// of failing every handshake later.
func (c *Config) MQTTTLSConfig() (*tls.Config, error) {
	if !c.MQTTTLS {
		return nil, nil //nolint:nilnil // nil config = plain TCP, not an error
	}
	tlsConfig, err := mqtt.NewClientTLSConfigWithCA(c.MQTTServer, c.MQTTTLSCA, c.MQTTTLSInsecure)
	if err != nil {
		return nil, fmt.Errorf("config: MQTT_TLS_CA: %w", err)
	}
	return tlsConfig, nil
}

// mqttDefaultPlainPort / mqttDefaultTLSPort are the IANA-registered
// default ports for plain and TLS MQTT, mirrored by [Config.MQTTBrokerURL]
// so an explicit MQTT_PORT matching the scheme's default stays elidable
// from the broker URL.
const (
	mqttDefaultPlainPort = 1883
	mqttDefaultTLSPort   = 8883
)

// MQTTBrokerURL derives the broker URL the go-mqtt transport dials from
// MQTTServer / MQTTPort / MQTTTLS. The scheme is "tls" when MQTTTLS is
// set, "tcp" otherwise. The port is only appended when it differs from
// the scheme's default (1883 plain / 8883 TLS).
func (c *Config) MQTTBrokerURL() string {
	scheme := "tcp"
	defaultPort := mqttDefaultPlainPort
	if c.MQTTTLS {
		scheme = "tls"
		defaultPort = mqttDefaultTLSPort
	}
	if c.MQTTPort == defaultPort {
		return fmt.Sprintf("%s://%s", scheme, c.MQTTServer)
	}
	return fmt.Sprintf("%s://%s:%d", scheme, c.MQTTServer, c.MQTTPort)
}

// HASSBirthGracetimeDuration returns HASSBirthGracetime as a time.Duration.
func (c *Config) HASSBirthGracetimeDuration() time.Duration {
	return time.Duration(c.HASSBirthGracetime) * time.Second
}

// MQTTStatsIntervalDuration returns MQTTStatsInterval as a time.Duration;
// 0 means off.
func (c *Config) MQTTStatsIntervalDuration() time.Duration {
	return time.Duration(c.MQTTStatsInterval) * time.Second
}
