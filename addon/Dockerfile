# SPDX-License-Identifier: MIT
# Copyright (C) 2026 The go-eebus2mqtt Authors.
# Home Assistant add-on Dockerfile (local-build FALLBACK path).
#
# PREFERRED PATH: do not build this file at all. Instead let the Supervisor
# pull the pre-built multi-arch image referenced by `image:` in
# addon/config.yaml (ghcr.io/sukramj/go-eebus2mqtt-addon-{arch}). Those images
# are produced by .github/workflows/addon-image.yml. addon/README.md
# has the command for a build from a clone.
#
# FALLBACK PATH (this file): a self-contained multi-stage build that compiles
# the Go binary itself and lands it on a Home Assistant base image so bashio is
# available to script/run.sh.
#
# IMPORTANT — BUILD CONTEXT ASSUMPTION:
#   The Go sources live at the REPOSITORY ROOT, not inside addon/. The builder
#   stage below therefore assumes the Docker build context is the repository
#   root (so `COPY . .` brings in go.mod, cmd/ and internal/).
#   Home Assistant's local add-on builder normally uses the add-on directory
#   (addon/) as the build context, which would NOT contain the Go sources — so
#   this Dockerfile cannot be built by the stock local-add-on flow. It IS
#   buildable manually with the repo root as context, e.g.:
#
#     docker build --build-arg BUILD_ARCH=amd64 \
#       -f addon/Dockerfile -t go-eebus2mqtt-addon .
#
#   For Home Assistant installs, use the PREFERRED GHCR image path instead.

# BUILD_ARCH (amd64, aarch64) picks the runtime base. Both are pinned by tag
# and digest, so a rebuild of a tag gives the same base (go-ha2fabric:
# addon/Dockerfile). An ARG used in a FROM is declared before the first FROM.
ARG BUILD_ARCH=amd64

# ---------- The per-arch Home Assistant base images ----------
FROM ghcr.io/home-assistant/amd64-base:3.24-2026.11.1@sha256:d4d8bc2b0b4b6158a2c8c863f2a4d20e84d98f829724bf34c3b165f8e3cee33f AS base-amd64
FROM ghcr.io/home-assistant/aarch64-base:3.24-2026.11.1@sha256:c1c5c5d83c7b5e75489c0751da127b07314fcf1984c99e24d0dbbe5f1184b4e5 AS base-aarch64

# ---------- Stage 1: build the Go binary ----------
# Pinned to match the project's Go toolchain (see go.mod / root Dockerfile).
FROM golang:1.27.5-alpine AS builder
WORKDIR /src

# Cache module downloads independently of source changes.
COPY go.mod go.sum ./
RUN go mod download

# Repo-root build context: brings in cmd/ and internal/.
COPY . .

ARG VERSION=addon
ARG COMMIT=none
ARG BUILD_DATE=unknown

# Static, CGO-free binary so it runs unmodified on the HA base image.
ENV CGO_ENABLED=0
RUN go build -trimpath \
      -ldflags="-s -w \
        -X github.com/SukramJ/go-eebus2mqtt/internal/version.Version=${VERSION} \
        -X github.com/SukramJ/go-eebus2mqtt/internal/version.Commit=${COMMIT} \
        -X github.com/SukramJ/go-eebus2mqtt/internal/version.BuildDate=${BUILD_DATE}" \
      -o /out/eebus2mqtt ./cmd/eebus2mqtt

# ---------- Stage 2: Home Assistant add-on runtime ----------
FROM base-${BUILD_ARCH}

COPY --from=builder /out/eebus2mqtt /usr/bin/eebus2mqtt
COPY LICENSE THIRD-PARTY-NOTICES.md /usr/share/licenses/go-eebus2mqtt/
COPY licenses/ /usr/share/licenses/go-eebus2mqtt/licenses/
WORKDIR /app

# Add-on entrypoint: reads /data/options.json and exec's the daemon.
COPY script/run.sh /run.sh
RUN chmod +x /run.sh

# The container's SIGTERM goes to the daemon at once. Without this s6-overlay
# ends it last and kills it after 3 s, while it still writes the failsafe
# values for evcc. The forwarder s6-overlay installs for it calls `kill` with a
# `--` that the base's busybox refuses ("sh: invalid number '--'"); the sed
# drops it, and the grep fails the build should the forwarder change
# (both from go-ha2fabric: addon/Dockerfile).
ENV S6_CMD_RECEIVE_SIGNALS=1
RUN cmdsig=/package/admin/s6-overlay/etc/s6-linux-init/skel/CMDSIG \
 && sed -i 's/ -- "\$pid"/ "$pid"/' "$cmdsig" \
 && grep -qF 'kill -s "${0##*/SIG}" "$pid"' "$cmdsig"

# Add-on image labels.
ARG BUILD_ARCH
ARG BUILD_VERSION=0.0.0
LABEL \
  io.hass.version="${BUILD_VERSION}" \
  io.hass.type="addon" \
  io.hass.arch="${BUILD_ARCH}"

CMD ["/run.sh"]
