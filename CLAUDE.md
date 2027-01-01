# CLAUDE.md — AI Assistant Guide for go-eebus2mqtt

## Project Overview

**go-eebus2mqtt** is a pure-Go daemon that is to bridge **eeBUS** devices to
an **MQTT broker**, with optional **Home Assistant** MQTT auto-discovery. It
is a member of the `go-*2mqtt` bridge family (go-mtec2mqtt, go-keba2mqtt,
go-zendure2mqtt, …) and follows its conventions; go-mtec2mqtt is the
reference for the repository setup (CI, release, add-on, issue forms).

**Purpose** (owner, 2026-12-21): the home's side of a German §14a EnWG
installation. The bridge is the *Controllable System* for LPC and LPP towards
the grid operator's control box (the box is the *Energy Guard*), the
*Monitoring Appliance* for MGCP/MPC, owns the §14a state machine (heartbeat,
failsafe) and publishes the *effective* limit — for Home Assistant and for
evcc's `hems: type: custom`. It replaces evcc's own `hems: type: eebus`.

**Libraries**: the choice is enbility eebus-go / ship-go / spine-go, each pinned to a
SukramJ fork that is the upstream tag plus fixes, per [`notes/fork-diff-facts.md`](notes/fork-diff-facts.md).

## Key Characteristics

- **Language**: Go 1.27+ (see `go.mod` / CI `GO_VERSION`).
- **Module path**: `github.com/SukramJ/go-eebus2mqtt`.
- **License**: MIT ([LICENSE](./LICENSE)); every Go source file starts with:
  ```go
  // SPDX-License-Identifier: MIT
  // Copyright (C) 2026 The go-eebus2mqtt Authors.
  ```
  A file with portions of another project names it on the second line
  ([`docs/provenance.md`](docs/provenance.md)); `script/headercheck` holds it.
- **Deployment**: a static binary (`CGO_ENABLED=0`), a Docker image
  (distroless runtime) and a Home Assistant add-on (`addon/`).
- **Dependencies** are added deliberately; `make licenses` rejects
  forbidden, restricted and reciprocal (GPL/AGPL/LGPL/MPL) licenses.
- **Environment**: settings are read from `EEBUS_*` variables;
  the add-on's `script/run.sh` maps its
  options onto them.

## Reference facts

A statement about eeBUS (SHIP/SPINE) behaviour, a device's behaviour or
Home Assistant discovery that lands in this repo — a comment, a docstring,
a `changelog.md` line — is cited later as fact. It comes from the
specification, a recorded device exchange or the library source, with the
source named; anything else is labelled unverified.

The reference sources of this repository, strongest first:

1. **The EEBus specifications** in `spec/` (LPC, LPP, MGCP, MPC use-case and
   test specifications, SHIP, SPINE, the SHIP Pairing Service). Licensed
   from the EEBus Initiative e.V. and **git-ignored**; see
   [EEBus specifications: terms of use](#eebus-specifications-terms-of-use).
2. **The library source** at its tag: enbility eebus-go v0.8.0, ship-go
   v0.7.0, spine-go v0.8.0 (and the fixes pinned in the SukramJ forks).
3. **evcc** (`evcc-io/evcc`), named with the commit it was read at — the
   reference for behaviour against real control boxes, never above the
   specification.
4. **A recorded device exchange** (a SHIP/SPINE trace), once one exists.

The fact notes [`notes/lpc-lpp-facts.md`](notes/lpc-lpp-facts.md) and
[`notes/fork-diff-facts.md`](notes/fork-diff-facts.md) hold what was read
from these, with the source per row; a comment or `changelog.md` line cites
the fact note or the source directly.

### EEBus specifications: terms of use

The specifications are © EEBus Initiative e.V. (Cologne) and used under its
Terms of Use (eebus.org). Binding for every session and every agent:

- Using the information and building this bridge on it is allowed.
- The files in `spec/` are **never** committed, uploaded, attached, pasted
  into an issue or pull request, or sent to any external service.
- Nothing from them is published changed, edited or as a distorting
  extract: a quote is verbatim, short (one requirement sentence at most),
  in quotation marks, with document, version and section or requirement ID.
  Everything else is written in our own words and marked as our reading.
- A note that rests on the specifications says so at the top: the
  specifications are © EEBus Initiative e.V., not included here, obtainable
  from eebus.org, and the note is our reading.

## Which model does which work

The family's split applies unchanged: go-mtec2mqtt's `CLAUDE.md`,
[Which model does which work](https://github.com/SukramJ/go-mtec2mqtt/blob/main/CLAUDE.md#which-model-does-which-work),
set by the owner on 2026-10-10 and re-cut on 2026-11-15. Read here:
"`registers.yaml`, a recorded device response or go-hamqtt" becomes "the
EEBus specifications, the library source at its tag, evcc at its commit, a
recorded device exchange or go-hamqtt at its tag". **Fable** plans, reads
the reference and judges; **Opus** coordinates, implements and reviews;
**Sonnet** does what a test or formatter checks at once; **Haiku** returns
lists. Every reference statement comes from Fable.

## Sub-Agent Delegation

As in go-mtec2mqtt. The agents in `.claude/agents/` carry the defaults:

| Agent | Default model | Use for |
|---|---|---|
| `impl` | Opus | scoped implementation with a stated acceptance command |
| `guard` | Sonnet | tests from a caller-written guard spec, plus the bite proof |
| `sweep` | Haiku | read-only inventories and grep sweeps, high fan-out |
| `hunt` | Fable | adversarial read-only defect hunt, ranked candidates |

Never delegated to an agent, implemented in the coordinating session: the
eeBUS semantics (the §14a state machine in `internal/cs`, the use-case
mapping of LPC, LPP, MGCP and MPC), the topic layout (mqtt-smarthome 2.0,
openccu-loom ADR 0083, and the evcc profile), and credential handling (certificate,
private key, trust store, MQTT and web passwords). *Which* guard gets built
is Fable's. CPU-bound fan-out is sized from the host and pinned
(`GOMAXPROCS=<share> go test -p <share> …`); no sub-agent runs `make check`.

## Repository Structure

```
cmd/eebus2mqtt/        daemon entry point (main.go)
notes/                 fact notes: specifications, forks, test ids; library findings not reported; rehearsal protocol
spec/                  EEBus specifications — local only, git-ignored, never published
.claude/agents/        impl, guard, sweep, hunt (adapted from go-mtec2mqtt)
docs/                  evcc.md, evcc-control.md, grid-meter.md, commissioning.md, rehearsal.md, state-machine.md, provenance.md
internal/cs/           §14a state machine (LPC, LPP) with its journal of changes
internal/eebus/        eeBUS service, controller, library logger; eebustest/ holds the fake control box and the replayer
internal/coordinator/  MQTT: status topics, commands, evcc guards, grid meter input
internal/hass/, evcc/  Home Assistant discovery; evcc topics
internal/web/          dashboard, pairing and commissioning pages
internal/limitlog/     limitation log (monthly CSV files)
internal/trace/        trace file (JSON Lines) of everything the libraries log
internal/diag/         commissioning view, ZIP report, stored reports (start, connection)
internal/conformance/  test ids of the EEBus test specifications and the gate that binds them to tests
internal/config/, identity/, trust/, failsafe/   configuration; certificate and SHIP id; trusted boxes; stored failsafe values
internal/atomicfile/   replaces files so that a crash leaves the old or the new one
internal/version/      build-info package (Version/Commit/BuildDate, set via ldflags)
test/e2e/              the whole chain in containers: controlbox simulator, bridge, mosquitto, evcc; the add-on's image (addon.yaml)
addon/                 Home Assistant add-on packaging (Dockerfile, config.yaml, DOCS.md, CHANGELOG.md)
script/                run.sh (add-on entrypoint), extract-release-notes.sh, headercheck/ (heads, notices, labels)
.github/workflows/     ci.yml, codeql.yml, docker-build-push.yml, addon-image.yml, release-on-tag.yml, dependabot-auto-merge.yml, issue-guard.yml
```

## Development Commands

All defined in the `Makefile` (`make help` lists them):

```sh
make build          # build bin/eebus2mqtt
make run            # build, then run with --debug
make test           # -race over all packages, then what skips under -race, then the conformance gate
make e2e            # the chain in containers (Docker, ~5 min; not in make check); e2e-up / e2e-down
make e2e-addon      # the add-on's image with a stand-in for the Supervisor (Docker, ~1 min)
make fuzz           # every fuzz target for FUZZTIME (10s)
make vet / fmt / fmt-check / lint
make vuln           # govulncheck ./...
make licenses       # go-licenses check
make check          # vet + fmt-check + lint + test — the local gate; no hook runs it
make version-check  # internal/version, addon/config.yaml and changelog.md agree
make release        # cross-compile archives into dist/
make setup          # install tooling + git hooks
```

The local guard set before a pull request is `make check` plus
`make build`, `make version-check`, `make vuln`, `make licenses` and `make fuzz` —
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
- **Release bookkeeping — four files move together.** A version bump
  touches `internal/version/version.go` and `addon/config.yaml`, and every
  `changelog.md` entry is mirrored into `addon/CHANGELOG.md` (keep the two
  changelog files identical). Tags are `vX.Y.Z`; the tag workflows refuse a
  tag that disagrees with these files.
