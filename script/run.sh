#!/usr/bin/with-contenv bashio
# SPDX-License-Identifier: MIT
# Home Assistant add-on entrypoint for go-eebus2mqtt.
#
# Reads the user's add-on options (/data/options.json) via bashio, maps them
# onto the daemon's EEBUS_* environment variables and finally exec's the
# binary so it becomes PID 1 and receives signals directly.
#
# Every `bashio::config` read is assigned to a plain variable BEFORE it is
# exported. `export VAR="$(cmd)"` in one step discards the exit status of
# the command substitution (SC2155) — a failing bashio call would silently
# produce an empty value instead of aborting the script.
set -euo pipefail

bashio::log.info "Starting go-eebus2mqtt add-on..."

EEBUS_DEBUG="$(bashio::config 'debug')"
export EEBUS_DEBUG

exec /usr/bin/eebus2mqtt
