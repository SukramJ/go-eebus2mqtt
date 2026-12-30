// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-eebus2mqtt Authors.

package diag

import (
	"reflect"
	"time"

	"github.com/SukramJ/go-bridgeui/diagreport"

	"github.com/SukramJ/go-eebus2mqtt/internal/config"
)

// class says how a configuration key appears in a report.
type class int

const (
	classUnknown class = iota // not classified: shown like a secret
	classPublic               // the value
	classPrivate              // set or unset
	classSecret               // redacted when set
)

// classes names every key of config.Config; a test fails for a missing one, so
// that no key reaches a report unclassified. Paths, topics, SKIs and addresses
// are identifiers the report is for.
var classes = map[string]class{
	"MQTT_PASSWORD": classSecret,
	"WEB_PASSWORD":  classSecret,

	"MQTT_LOGIN": classPrivate,
	"WEB_USER":   classPrivate,

	"MQTT_SERVER":          classPublic,
	"MQTT_PORT":            classPublic,
	"MQTT_TOPIC":           classPublic,
	"MQTT_MAINTENANCE":     classPublic,
	"MQTT_STATS_INTERVAL":  classPublic,
	"MQTT_TLS":             classPublic,
	"MQTT_TLS_INSECURE":    classPublic,
	"MQTT_TLS_CA":          classPublic,
	"HASS_ENABLE":          classPublic,
	"HASS_BASE_TOPIC":      classPublic,
	"HASS_BIRTH_TOPIC":     classPublic,
	"HASS_BIRTH_GRACETIME": classPublic,
	"WEB_ENABLE":           classPublic,
	"WEB_BIND":             classPublic,
	"WEB_ALLOWED_HOSTS":    classPublic,
	"WEB_TRUSTED_PROXIES":  classPublic,
	"WEB_ALLOWED_PEERS":    classPublic,
	"LANGUAGE":             classPublic,
	"DEBUG":                classPublic,
	"SHIP_PORT":            classPublic,
	"SHIP_ID":              classPublic,
	"SHIP_INTERFACES":      classPublic,
	"MDNS_PROVIDER":        classPublic,
	"DATA_DIR":             classPublic,
	"CERT_FILE":            classPublic,
	"KEY_FILE":             classPublic,
	"REMOTE_SKI":           classPublic,
	"REMOTE_IP":            classPublic,
	"PAIRING_SERVICE":      classPublic,
	"DEVICE_VENDOR":        classPublic,
	"DEVICE_BRAND":         classPublic,
	"DEVICE_MODEL":         classPublic,
	"DEVICE_SERIAL":        classPublic,

	"CONTRACTUAL_CONSUMPTION_NOMINAL_MAX":     classPublic,
	"FAILSAFE_CONSUMPTION_ACTIVE_POWER_LIMIT": classPublic,
	"PRODUCTION_NOMINAL_MAX":                  classPublic,
	"FAILSAFE_PRODUCTION_ACTIVE_POWER_LIMIT":  classPublic,
	"FAILSAFE_DURATION_MINIMUM":               classPublic,
	"FAILSAFE_EXIT_AFTER_DURATION":            classPublic,
	"HEARTBEAT_TIMEOUT":                       classPublic,
	"STATE_INTERVAL":                          classPublic,
	"TEST_LIMIT_TTL":                          classPublic,
	"LIMIT_LOG_RETENTION":                     classPublic,

	"GRID_POWER_TOPIC":         classPublic,
	"GRID_ENERGY_TOPIC":        classPublic,
	"GRID_RETURN_ENERGY_TOPIC": classPublic,
	"GRID_CURRENT_L1_TOPIC":    classPublic,
	"GRID_CURRENT_L2_TOPIC":    classPublic,
	"GRID_CURRENT_L3_TOPIC":    classPublic,
	"GRID_VOLTAGE_L1_TOPIC":    classPublic,
	"GRID_VOLTAGE_L2_TOPIC":    classPublic,
	"GRID_VOLTAGE_L3_TOPIC":    classPublic,
	"GRID_ENERGY_UNIT":         classPublic,
	"GRID_POWER_INVERT":        classPublic,
	"GRID_TIMEOUT":             classPublic,
	"GRID_UPDATE_INTERVAL":     classPublic,

	"TRACE_ENABLE":    classPublic,
	"TRACE_MAX_SIZE":  classPublic,
	"TRACE_MAX_FILES": classPublic,
}

// configValues is every configuration key as a report shows it.
func configValues(cfg *config.Config) map[string]any {
	v := reflect.ValueOf(cfg).Elem()
	out := make(map[string]any, v.NumField())
	for i := range v.NumField() {
		key := v.Type().Field(i).Tag.Get("yaml")
		out[key] = configValue(classes[key], v.Field(i))
	}
	return out
}

func configValue(c class, v reflect.Value) any {
	switch {
	case c == classPublic:
		if d, ok := v.Interface().(time.Duration); ok {
			return d.String()
		}
		return v.Interface()
	case v.IsZero():
		return "unset"
	case c == classPrivate:
		return "set"
	}
	return diagreport.Redacted
}
