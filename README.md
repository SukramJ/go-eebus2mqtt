# go-eebus2mqtt

[![ci](https://github.com/SukramJ/go-eebus2mqtt/actions/workflows/ci.yml/badge.svg)](https://github.com/SukramJ/go-eebus2mqtt/actions/workflows/ci.yml)
[![codeql](https://github.com/SukramJ/go-eebus2mqtt/actions/workflows/codeql.yml/badge.svg)](https://github.com/SukramJ/go-eebus2mqtt/actions/workflows/codeql.yml)

Pure-Go bridge from **eeBUS** devices to an **MQTT** broker, with Home
Assistant MQTT auto-discovery. Single static binary, no CGo.

> **Status: not released yet.** The bridge runs and is tested against a
> simulated control box, not against a real one.

It is the home's side of a German §14a EnWG installation: it takes the limits
of the grid operator's control box and hands them to evcc and Home Assistant.

- [evcc](docs/evcc.md)
- [Grid meter values for the control box](docs/grid-meter.md)
- [Commissioning and the limitation log](docs/commissioning.md)
- [Rehearsal with a simulated control box](docs/rehearsal.md)

## Build

```sh
make setup   # developer tooling + git hooks (blocks direct commits on main)
make build   # bin/eebus2mqtt
make check   # vet + fmt-check + lint + test
```

`make help` lists every target.

## Packaging

- **Binary** archives for linux/amd64, linux/arm64 and darwin/arm64 on each
  GitHub release (`make release`).
- **Docker image** `ghcr.io/sukramj/go-eebus2mqtt` (distroless).
- **Home Assistant add-on** in [`addon/`](addon/): add this repository under
  Settings → Apps → Install app → Repositories.

## Reporting issues

Use the issue forms and attach the raw data; see [AI_POLICY.md](AI_POLICY.md)
and [AGENTS.md](AGENTS.md).

## License

MIT — see [LICENSE](LICENSE).
