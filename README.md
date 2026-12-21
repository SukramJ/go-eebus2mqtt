# go-eebus2mqtt

[![ci](https://github.com/SukramJ/go-eebus2mqtt/actions/workflows/ci.yml/badge.svg)](https://github.com/SukramJ/go-eebus2mqtt/actions/workflows/ci.yml)
[![codeql](https://github.com/SukramJ/go-eebus2mqtt/actions/workflows/codeql.yml/badge.svg)](https://github.com/SukramJ/go-eebus2mqtt/actions/workflows/codeql.yml)

Pure-Go bridge from **eeBUS** devices to an **MQTT** broker, with Home
Assistant MQTT auto-discovery. Single static binary, no CGo.

> **Status: scaffold.** The repository, the build and release tooling and
> the CI are in place; the eeBUS (SHIP/SPINE) side and the MQTT side are not
> implemented yet. `eebus2mqtt --version` works, everything else exits with
> "not implemented yet".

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
