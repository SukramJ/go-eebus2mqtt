# SPDX-License-Identifier: MIT
# Copyright (C) 2026 The go-eebus2mqtt Authors.
# andig/controlbox (MIT, https://github.com/andig/controlbox) as a container:
# the control box simulator of the E2E set-up and of the rehearsal
# (docs/rehearsal.md). Upstream has no Dockerfile. Nothing of it is part of
# go-eebus2mqtt; the source is fetched at the commit below while building.
#
# Targets: `box` (the simulator, web socket on 7080) and `ui` (its web page,
# static, which opens ws://<host of the page>:7080/ws).
ARG CONTROLBOX_COMMIT=e5f8b6f563f115e937284d852f1b4ecae4809b16

FROM golang:1.27.5-alpine@sha256:8a75a689dd0c842764e6df05ff6d8a06fd2c2824f3668352f747bef28e6b39fa AS build-box
ARG CONTROLBOX_COMMIT
ADD https://github.com/andig/controlbox.git#${CONTROLBOX_COMMIT} /src
WORKDIR /src
RUN CGO_ENABLED=0 go build -trimpath -o /out/controlbox .

FROM node:24-alpine@sha256:deb5d6677935319519001805859a80efb24b45a7e9e291f574809f3b938eba6f AS build-ui
ARG CONTROLBOX_COMMIT
ADD https://github.com/andig/controlbox.git#${CONTROLBOX_COMMIT} /src
WORKDIR /src/frontend
# Upstream ignores its lock file; this one pins the versions. vue-tsc, a type
# check this build does not run, is left out: its minimatch has known
# vulnerabilities.
COPY package-lock.json ./
RUN npm pkg delete devDependencies.vue-tsc && npm ci --ignore-scripts --no-audit --no-fund && npx --no-install vite build

FROM busybox:1.37@sha256:5b0da975d434fb4475a57a353c505122dffbe8b066b7414a3a4391e20bc41028 AS ui
COPY --from=build-ui /src/frontend/dist /www
USER nobody
CMD ["httpd", "-f", "-p", "7081", "-h", "/www"]

FROM gcr.io/distroless/static-debian12:nonroot@sha256:1b7b9f0f0e0a1d2155f531db587cc48ec26aaf97ab64364225f5bf18a054e66a AS box
# The box writes its certificate to .env in the working directory, so it
# keeps its SKI until the container is removed.
WORKDIR /home/nonroot
COPY --from=build-box /out/controlbox /controlbox
ENTRYPOINT ["/controlbox"]
CMD ["4712"]
