# SPDX-License-Identifier: MIT
# Copyright (C) 2026 The go-eebus2mqtt Authors.
# Multi-stage build for go-eebus2mqtt.
#
# CGO is disabled so the resulting binary is statically linked against
# Go's net package — that means the runtime image can be distroless,
# carrying no shell, no package manager and no userland to attack.

# ---------- Stage 1: build ----------
FROM golang:1.27.5-alpine AS builder
WORKDIR /src

# Cache go.mod / go.sum separately so unrelated source edits don't
# bust the dependency-download layer.
COPY go.mod go.sum ./
RUN go mod download

COPY . .

ARG VERSION=dev
ARG COMMIT=none
ARG BUILD_DATE=unknown

ENV CGO_ENABLED=0
RUN go build -trimpath \
      -ldflags="-s -w \
        -X github.com/SukramJ/go-eebus2mqtt/internal/version.Version=${VERSION} \
        -X github.com/SukramJ/go-eebus2mqtt/internal/version.Commit=${COMMIT} \
        -X github.com/SukramJ/go-eebus2mqtt/internal/version.BuildDate=${BUILD_DATE}" \
      -o /out/eebus2mqtt ./cmd/eebus2mqtt \
    && mkdir /out/data

# ---------- Stage 2: runtime ----------
FROM gcr.io/distroless/static-debian12:nonroot
WORKDIR /app

COPY --from=builder /out/eebus2mqtt /app/
COPY LICENSE THIRD-PARTY-NOTICES.md /app/
COPY licenses/ /app/licenses/

# /config is the canonical mount point for the operator's configuration
# (/config/eebus2mqtt/config.yaml). /data holds the certificate, the key and
# the trusted boxes: losing it means pairing again. It belongs to the user the
# daemon runs as, and a new named volume takes that over.
COPY --from=builder --chown=nonroot:nonroot /out/data /data
VOLUME ["/config", "/data"]
ENV XDG_CONFIG_HOME=/config \
    EEBUS_DATA_DIR=/data

USER nonroot:nonroot
ENTRYPOINT ["/app/eebus2mqtt"]
