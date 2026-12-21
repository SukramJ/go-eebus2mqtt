# Version 0.0.0 (2026-12-21)

## Added

- **Project scaffold**: module `github.com/SukramJ/go-eebus2mqtt`, the
  `eebus2mqtt` entry point (`--version`, `--debug` / `EEBUS_DEBUG`), the
  build, release and add-on tooling and the CI workflows. The eeBUS and
  MQTT sides are not implemented yet; this version is not released.
- **eeBUS libraries**: enbility eebus-go v0.8.0, ship-go v0.7.0 and
  spine-go v0.8.0, with spine-go replaced by `SukramJ/spine-go`
  v0.8.0-sukramj.1 — upstream v0.8.0 plus the fix that defers subscription
  and binding requests arriving before discovery instead of refusing them
  (`notes/fork-diff-facts.md`). A first `internal/eebus` service sets up the
  local Energy Management System device; it is not started by the daemon
  yet.
