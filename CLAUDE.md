# CLAUDE.md — AI Assistant Guide for go-eebus2mqtt

## Project Overview

**go-eebus2mqtt** is a pure-Go daemon that is to bridge **eeBUS** devices to
an **MQTT broker**, with optional **Home Assistant** MQTT auto-discovery. It
is a member of the `go-*2mqtt` bridge family (go-mtec2mqtt, go-keba2mqtt,
go-zendure2mqtt, …) and follows its conventions; go-mtec2mqtt is the
reference for the repository setup (CI, release, add-on, issue forms).

**Status:** scaffold, set up on 2026-12-21. Only `cmd/eebus2mqtt` (flags,
logging, build banner) and `internal/version` exist. The eeBUS stack, the
MQTT side and the configuration are not implemented yet; no choice of an
eeBUS library has been made.

## Key Characteristics

- **Language**: Go 1.27+ (see `go.mod` / CI `GO_VERSION`).
- **Module path**: `github.com/SukramJ/go-eebus2mqtt`.
- **License**: MIT ([LICENSE](./LICENSE)); every Go source file starts with:
  ```go
  // SPDX-License-Identifier: MIT
  // Copyright (C) 2026 SukramJ
  ```
- **Deployment**: a static binary (`CGO_ENABLED=0`), a Docker image
  (distroless runtime) and a Home Assistant add-on (`addon/`).
- **Dependencies** are added deliberately; `make licenses` rejects
  forbidden, restricted and reciprocal (GPL/AGPL/LGPL/MPL) licenses.
- **Environment**: settings are read from `EEBUS_*` variables
  (so far only `EEBUS_DEBUG`); the add-on's `script/run.sh` maps its
  options onto them.

## Reference facts

A statement about eeBUS (SHIP/SPINE) behaviour, a device's behaviour or
Home Assistant discovery that lands in this repo — a comment, a docstring,
a `changelog.md` line — is cited later as fact. It comes from the
specification, a recorded device exchange or the library source, with the
source named; anything else is labelled unverified. The model split and the
sub-agent rules of the family (go-fabric's and go-mtec2mqtt's `CLAUDE.md`)
apply here as well.

## Repository Structure

```
cmd/eebus2mqtt/        daemon entry point (main.go)
internal/version/      build-info package (Version/Commit/BuildDate, set via ldflags)
addon/                 Home Assistant add-on packaging (Dockerfile, config.yaml, DOCS.md, CHANGELOG.md)
script/                run.sh (add-on entrypoint), extract-release-notes.sh
.github/workflows/     ci.yml, codeql.yml, docker-build-push.yml, addon-image.yml, release-on-tag.yml, dependabot-auto-merge.yml, issue-guard.yml
```

## Development Commands

All defined in the `Makefile` (`make help` lists them):

```sh
make build          # build bin/eebus2mqtt
make run            # build, then run with --debug
make test           # go test -race -count=1 -timeout=60s ./...
make vet / fmt / fmt-check / lint
make vuln           # govulncheck ./...
make licenses       # go-licenses check
make check          # vet + fmt-check + lint + test — the pre-commit/pre-push gate
make version-check  # internal/version, addon/config.yaml and changelog.md agree
make release        # cross-compile archives into dist/
make setup          # install tooling + git hooks
```

The local guard set before a pull request is `make check` plus
`make build`, `make version-check`, `make vuln` and `make licenses` —
together what the jobs of `.github/workflows/ci.yml` run.

## Code Conventions

- **No CGo** in the default build; CGo is only re-enabled for the race
  detector in `make test` and CI.
- **`golangci-lint` v2** config (`.golangci.yaml`), formatting with
  `gofumpt` + `goimports -local github.com/SukramJ/go-eebus2mqtt`.
- **Structured logging** with `log/slog` (enforced by `sloglint`).
- **Git hooks**: `make setup` (or `make hooks`) blocks direct commits on
  `main`/`master`. Work on a branch and open a pull request.
- **Commit style**: Conventional Commits with a scope, e.g.
  `feat(eebus): …`, `fix(addon): …`, `chore(deps): …`.
- **Release bookkeeping — three files move together.** A version bump
  touches `internal/version/version.go` and `addon/config.yaml`, and every
  `changelog.md` entry is mirrored into `addon/CHANGELOG.md` (keep the two
  changelog files identical). Tags are `vX.Y.Z`; the tag workflows refuse a
  tag that disagrees with these files.
