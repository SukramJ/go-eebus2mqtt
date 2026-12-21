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
- **Configuration** (`internal/config`, `config-template.yaml`): flat
  YAML keys with `EEBUS_*` overrides, the family's MQTT, Home Assistant,
  web and evcc keys and the eeBUS/§14a keys of the plan, named after evcc's
  where evcc has one. `CONTRACTUAL_CONSUMPTION_NOMINAL_MAX` and
  `FAILSAFE_CONSUMPTION_ACTIVE_POWER_LIMIT` are required. Keys are matched
  regardless of case; a key given twice in different case is refused.
- **Identity** (`internal/identity`): certificate, key (mode 0600) and
  SHIP id are created once in `DATA_DIR` and never regenerated. A missing
  key or certificate for an identity that existed, a trust store without
  an identity, or a replaced certificate stops the start instead of
  presenting a new SKI to the control box.
- **Failsafe values** (`internal/failsafe`): the values the control box
  writes are stored in `DATA_DIR` and win over the configured presets
  after a restart.
- **Controllable System adapter** (`internal/eebus`): CS LPC and LPP feed
  the §14a state machine, answer limit and failsafe writes with its
  verdicts, persist failsafe values the box writes and state deactivated
  limits back. Tested against a fake control box over a SHIP-less link,
  including the 17 limit-write shapes of HL-LPC §6.11.4.
- **Add-on**: options for the eeBUS keys; data in `/data`.
- **§14a state machine** (`internal/cs`): LPC and LPP as Controllable
  System — init, limited, unlimited/controlled, failsafe,
  unlimited/autonomous — with the verdicts on limit and failsafe writes,
  after the table in `notes/2026-12-21-plan.md` §4. Timer rules fire at
  their deadline. Without heartbeat, failsafe is held at least for the
  failsafe duration minimum and, by default, until the heartbeat returns;
  with the heartbeat back but no limit it is released after 120 s, as
  evcc does.
- **MQTT and evcc** (`internal/coordinator`, `docs/evcc.md`): state of
  both use cases as retained status objects, the evcc `hems` topics from the
  first start (always on, no `EVCC_ENABLE`), one guard connection per evcc
  topic whose Last Will writes the failsafe value, and the commands
  `cs/test_limit`, `cs/test_limit_lpp` and `cs/trace`.
- **Daemon wiring**: the daemon loads or creates its identity (a lost key
  stops it before eeBUS and the broker), starts the eeBUS service, trusts
  `REMOTE_SKI` and runs the controller under the MQTT coordinator.
- **Home Assistant discovery** (`internal/hass`, `HASS_ENABLE`): a device
  document for the bridge from the first start and one for the box once its
  SKI is known, available from `connected` ≥ 1 so the failsafe state stays
  readable; new status topics `cs/test_limit` and `cs/test_limit_lpp`.
- **Web dashboard and pairing page** (`internal/web`, `WEB_ENABLE`): both use
  cases, the trusted boxes and the test limits; a pairing page with SKI, QR
  code (SVG), accept/deny/trust/remove, evcc export and certificate import.
  Without `WEB_USER` only loopback and Ingress may see the QR code or act.
- **Grid data from the box** (`internal/eebus`): if the box offers its grid
  connection point (MGCP), its values appear raw under `<box>/grid/*` with
  Home Assistant sensors and converted under `evcc/grid/*` for evcc's
  grid meter. A value with a wrong or missing unit is not published; an invalid
  one or a disconnect clears the raw topic and sets the evcc topic to
  `ErrNotAvailable`.
- **Grid meter for the box** (`GRID_*`, `docs/grid-meter.md`): the bridge can
  serve power, energies, phase currents and voltages from MQTT topics to the
  box (MGCP grid connection point). Off by default; without input for
  `GRID_TIMEOUT` the box sees the values as invalid.

## Fixed

- **Disconnected box**: `<box>/device/connected` now goes to `false` when the
  box disconnects; it stayed `true` before.
- **eebus-go** is replaced by `SukramJ/eebus-go` v0.8.0-sukramj.2, upstream
  v0.8.0 plus fixes for a crash when a box disconnects twice at once, for a
  heartbeat that was never subscribed on a box with several guard entities,
  and for two data races (`notes/fork-diff-facts.md`).
