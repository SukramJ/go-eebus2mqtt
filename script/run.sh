#!/usr/bin/with-contenv bashio
# SPDX-License-Identifier: MIT
# Copyright (C) 2026 The go-eebus2mqtt Authors.
# Home Assistant add-on entrypoint for go-eebus2mqtt.
#
# Reads the user's add-on options (/data/options.json) via bashio, maps them
# onto the daemon's EEBUS_* environment variables and finally exec's the
# binary in its own process: s6-overlay stays PID 1 and hands it the
# container's SIGTERM (S6_CMD_RECEIVE_SIGNALS, addon/Dockerfile). The image
# ships no config file — every setting is supplied through EEBUS_* env here
# (config-template.yaml documents each key).
#
# Every `bashio::config` read is assigned to a plain variable BEFORE it is
# exported. `export VAR="$(cmd)"` in one step discards the exit status of
# the command substitution (SC2155) — a failing bashio call would silently
# produce an empty value instead of aborting the script.
set -euo pipefail

bashio::log.info "Starting go-eebus2mqtt add-on..."

# --- MQTT ---
# Zero-config: when mqtt_server is left empty, borrow the broker the
# Supervisor already knows about (the HA MQTT integration / core-mosquitto
# add-on) via the mqtt service. An explicit mqtt_server always wins.
# Until the service is offered the add-on waits.
if bashio::config.has_value 'mqtt_server'; then
  EEBUS_MQTT_SERVER="$(bashio::config 'mqtt_server')"
  EEBUS_MQTT_PORT="$(bashio::config 'mqtt_port')"
  EEBUS_MQTT_LOGIN="$(bashio::config 'mqtt_login')"
  EEBUS_MQTT_PASSWORD="$(bashio::config 'mqtt_password')"
  export EEBUS_MQTT_SERVER EEBUS_MQTT_PORT EEBUS_MQTT_LOGIN EEBUS_MQTT_PASSWORD
else
  # After a power cut this add-on can start before the broker's.
  waited=0
  until bashio::services.available 'mqtt'; do
    if [ $((waited % 60)) -eq 0 ]; then
      bashio::log.warning "mqtt_server is empty and Home Assistant offers no MQTT service yet; waiting for it. For a broker of your own set mqtt_server."
    fi
    waited=$((waited + 5))
    sleep 5
  done
  bashio::log.info "mqtt_server empty; using the Home Assistant MQTT service."
  EEBUS_MQTT_SERVER="$(bashio::services 'mqtt' 'host')"
  EEBUS_MQTT_PORT="$(bashio::services 'mqtt' 'port')"
  EEBUS_MQTT_LOGIN="$(bashio::services 'mqtt' 'username')"
  EEBUS_MQTT_PASSWORD="$(bashio::services 'mqtt' 'password')"
  export EEBUS_MQTT_SERVER EEBUS_MQTT_PORT EEBUS_MQTT_LOGIN EEBUS_MQTT_PASSWORD
fi

# --- MQTT TLS ---
# mqtt_tls switches to tls:// for an explicit mqtt_server; the auto-detected
# Home Assistant MQTT service turns it on by itself when it reports ssl.
if bashio::config.true 'mqtt_tls'; then
  export EEBUS_MQTT_TLS=true
elif ! bashio::config.has_value 'mqtt_server' \
  && bashio::services.available 'mqtt' \
  && [[ "$(bashio::services 'mqtt' 'ssl')" == "true" ]]; then
  bashio::log.info "The Home Assistant MQTT service reports TLS; connecting via tls://."
  export EEBUS_MQTT_TLS=true
fi
if bashio::config.true 'mqtt_tls_insecure'; then
  bashio::log.warning "mqtt_tls_insecure is on: the broker certificate is NOT verified. Prefer mqtt_tls_ca."
  export EEBUS_MQTT_TLS_INSECURE=true
fi
if bashio::config.has_value 'mqtt_tls_ca'; then
  EEBUS_MQTT_TLS_CA="$(bashio::config 'mqtt_tls_ca')"
  export EEBUS_MQTT_TLS_CA
fi

EEBUS_MQTT_TOPIC="$(bashio::config 'mqtt_topic')"
EEBUS_MQTT_MAINTENANCE="$(bashio::config 'mqtt_maintenance')"
EEBUS_MQTT_STATS_INTERVAL="$(bashio::config 'mqtt_stats_interval')"
export EEBUS_MQTT_TOPIC EEBUS_MQTT_MAINTENANCE EEBUS_MQTT_STATS_INTERVAL
# A clean exit stops an add-on rather than restarting it, so the MQTT
# restart command would be a stop. Refuse it; restart the add-on from HA.
export EEBUS_SUPERVISED=0

# --- Home Assistant discovery ---
EEBUS_HASS_ENABLE="$(bashio::config 'hass_enable')"
export EEBUS_HASS_ENABLE
if bashio::config.has_value 'hass_birth_topic'; then
  EEBUS_HASS_BIRTH_TOPIC="$(bashio::config 'hass_birth_topic')"
  export EEBUS_HASS_BIRTH_TOPIC
fi

# --- eeBUS / §14a ---
# Certificate, key, SHIP id, trust store, failsafe values and the limitation
# log live on the add-on's /data volume, which survives restarts and updates
# and is part of the add-on backup. Losing it means a new SKI and a new
# pairing with the control box.
export EEBUS_DATA_DIR="/data"
EEBUS_SHIP_PORT="$(bashio::config 'ship_port')"
EEBUS_PAIRING_SERVICE="$(bashio::config 'pairing_service')"
export EEBUS_SHIP_PORT EEBUS_PAIRING_SERVICE
for key in remote_ski remote_ip ship_interfaces; do
  if bashio::config.has_value "${key}"; then
    value="$(bashio::config "${key}")"
    if [[ "${key}" == "ship_interfaces" ]]; then
      # A list option arrives one entry per line; the daemon reads commas.
      value="$(echo "${value}" | paste -sd, -)"
    fi
    export "EEBUS_${key^^}=${value}"
  fi
done
# The two limits are required and have no default on purpose: the daemon
# refuses to start without them, naming the missing key.
for key in contractual_consumption_nominal_max failsafe_consumption_active_power_limit \
  production_nominal_max failsafe_production_active_power_limit; do
  if bashio::config.has_value "${key}"; then
    value="$(bashio::config "${key}")"
    export "EEBUS_${key^^}=${value}"
  fi
done
EEBUS_FAILSAFE_DURATION_MINIMUM="$(bashio::config 'failsafe_duration_minimum_hours')h"
EEBUS_FAILSAFE_EXIT_AFTER_DURATION="$(bashio::config 'failsafe_exit_after_duration')"
EEBUS_HEARTBEAT_TIMEOUT="$(bashio::config 'heartbeat_timeout_seconds')s"
EEBUS_TRACE_ENABLE="$(bashio::config 'trace_enable')"
export EEBUS_FAILSAFE_DURATION_MINIMUM EEBUS_FAILSAFE_EXIT_AFTER_DURATION EEBUS_HEARTBEAT_TIMEOUT EEBUS_TRACE_ENABLE

# --- Grid meter served to the control box (off without grid_power_topic) ---
for key in grid_power_topic grid_energy_topic grid_return_energy_topic \
  grid_current_l1_topic grid_current_l2_topic grid_current_l3_topic \
  grid_voltage_l1_topic grid_voltage_l2_topic grid_voltage_l3_topic; do
  if bashio::config.has_value "${key}"; then
    value="$(bashio::config "${key}")"
    export "EEBUS_${key^^}=${value}"
  fi
done
EEBUS_GRID_ENERGY_UNIT="$(bashio::config 'grid_energy_unit')"
EEBUS_GRID_POWER_INVERT="$(bashio::config 'grid_power_invert')"
EEBUS_GRID_TIMEOUT="$(bashio::config 'grid_timeout_seconds')s"
export EEBUS_GRID_ENERGY_UNIT EEBUS_GRID_POWER_INVERT EEBUS_GRID_TIMEOUT

# --- Web UI through Ingress ---
# On the host's network. 172.30.32.1 is the hassio network's gateway, where the
# Ingress proxy connects to a host-network add-on; 0.0.0.0 would serve the page
# to the LAN without Home Assistant's login. The port is ingress_port of
# addon/config.yaml.
export EEBUS_WEB_ENABLE=true
export EEBUS_WEB_BIND="172.30.32.1:8471"
# 172.30.32.2 is the Supervisor, from which the Ingress proxy connects
# (internal/web/pairing.go, IngressProxy). It may pass on any host name, and
# nothing else on this computer is served.
export EEBUS_WEB_TRUSTED_PROXIES="172.30.32.2/32"
export EEBUS_WEB_ALLOWED_PEERS="172.30.32.2/32"

# --- Misc ---
EEBUS_LANGUAGE="$(bashio::config 'language')"
EEBUS_DEBUG="$(bashio::config 'debug')"
export EEBUS_LANGUAGE EEBUS_DEBUG

bashio::log.info "Configuration prepared; MQTT server: ${EEBUS_MQTT_SERVER}:${EEBUS_MQTT_PORT} (TLS: ${EEBUS_MQTT_TLS:-false}), SHIP port: ${EEBUS_SHIP_PORT}"

exec /usr/bin/eebus2mqtt
