# Version 0.2.0 (2027-01-01)

## Changed

- **Without the MQTT broker the web page and the control box work.** The page
  starts first and says that the broker is missing; the answers to the box are
  written to the limitation log. `/api/health` stays at `200`.
- **Limitation log:** the new basis `mqtt_unreachable` marks a limit accepted
  while the broker was not connected.
- Another program on the web page's port no longer ends the bridge. It logs the
  error and tries again.
- **A missing `trust.json` stops the start**, instead of silently forgetting every
  control box, once this version has run. The message says how to restore it or to
  pair again.
- **Home Assistant:** every device has a new item `online`. After the import of
  another certificate the old device turns unavailable. Entity ids and history
  stay. evcc needs the new topics then (`docs/evcc.md`).
- Library updates: go-bridgeui v0.13.0, go-hamqtt v0.47.0,
  go-mqtt v1.10.1, go-ha-catalog v0.6.3.

## Fixed

- A stop while the broker is not reachable, or one cut short, no longer leaves
  evcc with the last limit: the broker publishes the failsafe values.
- One subscription the broker refuses no longer keeps every value back. It is
  made again.
- Values of a removed box, or of a grid meter value that ended, are cleared as soon
  as the broker takes it.
- A control box that pairs while the disk is full is stored as soon as there is
  room, and the page says that it is not stored yet.
- The import of a certificate that fails half-way leaves the old one in place. One
  cut off by a power cut is undone or finished at the next start.
- A lost or empty `ship-id` comes back from `identity.json`.
- A first start cut off by a full disk no longer stops the next one.
- A confirmed pairing is on the disk before the page confirms it, so a power cut
  right after it does not undo it.
- Files of the limitation log written before the clock was set are not deleted.
- **The add-on waits for Home Assistant's MQTT service** when `mqtt_server` is
  empty and the service is not there yet, as after a power cut. It used to go on
  with `core-mosquitto` and no login until somebody restarted it.

## Added

- The page and the log warn in the last 90 days of the certificate.
- The log names settings the bridge does not know, and says when the control box
  has written no failsafe values.
- `README.md`: backup, update and way back.

# Version 0.1.10 (2026-12-31)

## Changed

- Failsafe values are taken only from the control box that sets the limits.
  Writes of another trusted device are refused with error 7 and logged as
  `config_nack`. The order in which a box connects to limits and configuration
  does not matter (`docs/state-machine.md`).
- A write of failsafe values that does not say clearly what it changes is refused
  with error 7 and logged as `config_nack`: a value given twice, a selector for
  another value than the entry, an entry without an id, a write without entries, a
  deletion.
- **You may have to act on this.** A control box that got a new certificate but
  kept its SHIP id is refused until you remove its old entry on the
  commissioning page. A box paired by the QR code replaces the old entry itself
  (ship-go v0.7.0-sukramj.6).
- A pairing request by QR code that arrives within 15 minutes after the
  connection to the paired box was lost is evaluated when that time is over, and
  is no longer lost (ship-go v0.7.0-sukramj.6).
- One device can register 256 entities, 1024 features, 1024 subscriptions and
  1024 bindings (spine-go v0.8.0-sukramj.5).

## Fixed

- The end of a connection is noticed at once, also when a message could not be
  sent, and the bridge connects again sooner (ship-go v0.7.0-sukramj.6).
- Two devices that announce themselves under the same name are both found
  (ship-go v0.7.0-sukramj.6).
- Stopping the bridge while a connection ends no longer risks a crash (ship-go
  v0.7.0-sukramj.6).
- A device that leaves out optional elements in its data no longer disturbs the
  bridge (eebus-go v0.8.0-sukramj.3).
- A connection that ends while a write is answered no longer blocks later writes
  (spine-go v0.8.0-sukramj.5).
- The limitation log states the failsafe value that is in force after a partial
  write of a number without a scale; the scale of the stored value was left out.
  For a limit written that way with a selector, the log applied a scale that is
  not in force.

# Version 0.1.9 (2026-12-30)

## Added

- The commissioning page returns the failsafe values the control box wrote to the
  configured ones: "Use the configured failsafe values", also in the Home
  Assistant add-on. They apply at once, without a restart, and the box sees them.
  It is meant for a replaced box and for values kept from version 0.1.7 or
  earlier. If the box set its values on purpose, changing them may breach your
  agreement with the grid operator or energy supplier; the page says so before it
  acts. The limitation log gets rows of the new kind `config_reset`
  (`docs/commissioning.md`).
- The commissioning page says so when the failsafe values in force could not be
  saved.

## Fixed

- Pairing works whichever side confirms first. When you accepted the box in the
  bridge before somebody confirmed the bridge at the box, the attempt failed; now
  the bridge waits for the box.

# Version 0.1.8 (2026-12-30)

## Fixed

- A failsafe value counts as written by the control box only when the box wrote
  it. Until now one accepted write marked all three of them, and a later change
  of the other two in the configuration had no effect. The commissioning page now
  names the source of each value. Values stored by version
  0.1.7 or earlier are kept, because they can't be told apart. To return to the
  configured ones, stop the bridge, delete `failsafe.json` in `DATA_DIR` and start
  it again (`docs/state-machine.md`); the Home Assistant add-on offers no way to
  do this yet.

# Version 0.1.7 (2026-12-30)

## Changed

- **You may have to act on this.** Without `WEB_USER` and `WEB_PASSWORD` the test
  limit on the dashboard can be set and cleared on the computer itself as
  `localhost` and through Home Assistant's Ingress only, as pairing already was;
  other visitors get a 403. Set both credentials to use it from the network.
  MQTT is not affected.
- A limit write in a form the bridge does not follow is refused and logged as
  `nack` (`docs/state-machine.md`). Error 8, valid but not supported: an entry
  without a limit id, for the selected limit or for all; a write that only
  deletes the end of a limit; a deletion for a limit the write has no entry for.
  Error 7, contradictory, incomplete or not allowed by the use case: entries with and without an id, one limit
  twice, a selector for another limit than the entry, an unknown limit, a whole
  write without an id or without `isLimitActive`, a deletion of anything but the
  period. Until now all of these but a write without entries were acknowledged.
  Without an id the limit in force stayed as it was, and a whole write without
  `isLimitActive` was taken as a deactivation.
- Only the heartbeat of the control box that holds the limit binding counts.
  With a second trusted device the failsafe could fail to come when the box fell
  silent. When a box takes the place of another one, the bridge can go to the
  failsafe until the new box has sent its next heartbeat, at most 60 s later, and
  written its limit again.

## Fixed

- When a control box reconnects within half a minute and counts its messages anew,
  its limit is no longer decided on and logged with the values of an earlier
  write with the same number.
- A write of the whole list of limits that leaves out one of the two limits, or
  the mark that a limit can be changed, is completed by the bridge. Until now the
  box could no longer read the omitted limit, though it stayed in force, and
  without the mark every later change of a single limit was refused with error 1
  and logged as `ack`. The same holds for the failsafe values.
- A write that carries both limits and is refused for one of them is logged as
  `nack` for both; the other one was logged as `ack`. A write counts as `ack`
  only when it has been stored; that is not checked if its raw message did not
  reach the bridge in time.
- An active limit with a start time was acknowledged and then treated as expired,
  and so were later limits written without a period. It now applies at once.
- An active limit whose end can't be read was treated as expired. It now
  applies until the box changes it.
- A write of a failsafe limit without a readable value is refused; it was
  acknowledged without effect.
- A limit write without a message counter no longer ends the program.
- The pairing page no longer lists the request of a device that has left again.
- A control box paired by the SHIP Pairing Service can be removed on the pairing
  page, and the page shows when it is connected. Its SKI is stored when it
  connects; if you had also typed that SKI, the two entries become one, and
  removing it ends the trust for good.
- A trusted control box is connected also when many other devices wait for trust,
  and what is kept about announced devices is limited (ship-go
  v0.7.0-sukramj.3).
- Removing a control box also ends a connection attempt in progress (ship-go
  v0.7.0-sukramj.3).
- A connection to a control box could take 10 s longer or more, or fail and need
  another attempt, when the first message arrived too early, mostly on a busy
  computer. After a failed attempt another one always follows (ship-go
  v0.7.0-sukramj.4).
- An end of a limit with a UTC offset (`+01:00`) is read. Limit writes that wait
  for a decision at the same time no longer make each other time out (spine-go
  v0.8.0-sukramj.4).
- A device can change its own bindings and subscriptions only. A device that
  reports the address of another connected one is refused until it connects
  again (spine-go v0.8.0-sukramj.4).

# Version 0.1.6 (2026-12-30)

## Added

- `WEB_ALLOWED_HOSTS`, `WEB_TRUSTED_PROXIES` and `WEB_ALLOWED_PEERS` say who may
  open the web page (README). All three are empty by default.

## Changed

- **You may have to act on this.** Without `WEB_USER` and `WEB_PASSWORD` the web
  page answers its IP address and `localhost` only. If you open it by a name or
  through a reverse proxy, put the name into `WEB_ALLOWED_HOSTS` or set both
  credentials; until then it answers 403. The add-on needs nothing.
- **You may have to act on this.** Without credentials the QR code, the trust
  buttons, the key export, the event log and the downloads work on the computer
  itself only when the page is opened as `localhost` or by a loopback address,
  not through a reverse proxy there. Set both credentials to use a proxy. Home
  Assistant's Ingress is not affected.
- The add-on's page answers Home Assistant's Ingress only, no other add-on and
  no other program of the Home Assistant computer.
- **You may have to act on this.** If the bridge runs as a systemd unit of your
  own, the MQTT command `maintenance/set/restart` is accepted only with
  `Environment=EEBUS_SUPERVISED=1`; the unit also needs `Restart=always`.
- The public form of a stored report also hides the names in
  `WEB_ALLOWED_HOSTS`, host names in connection errors, and more forms of
  addresses and identifiers.
- Library updates: go-bridgeui v0.11.0, go-hamqtt v0.46.0, go-mqtt v1.10.0.

# Version 0.1.5 (2026-12-30)

## Changed

- The pairing and the commissioning page look and work like the dashboard, with
  its navigation. Open pairing requests come first, accepting and refusing look
  different, every action says how it ended, and the pages fit a phone.

## Fixed

- The pairing and the commissioning page were unreadable in dark mode, in Home
  Assistant and on their own (go-bridgeui v0.9.0).

# Version 0.1.4 (2026-12-29)

## Fixed

- When the control box and the bridge subscribed or bound at the same moment,
  one of the entries could be lost although it had been acknowledged; a box
  could so miss the bridge's heartbeat or its values. All earlier versions are
  affected (spine-go v0.8.0-sukramj.3).
- A limit sent right after a heartbeat, or failsafe values right after a limit,
  could be refused when the bridge processed them in the wrong order. It now
  waits up to 200 ms before it refuses for that reason.

# Version 0.1.3 (2026-12-29)

## Added

- `docs/evcc-control.md`: what evcc needs to act on a limit with a wallbox and
  an inverter, tried with evcc 0.321.1 and a real inverter.
- 42 more test cases of the EEBus test specifications for SHIP, SPINE and the
  Pairing Service are bound to tests; 7 of these three documents stay open
  (`notes/transport-ids.md`).
- `notes/upstream-findings.md` collects faults found in the eeBUS libraries.

## Fixed

- Pairing with the QR code: a control box that connected before its pairing
  request was accepted was trusted but never connected, and of two requests at
  the same instant both could be accepted (ship-go v0.7.0-sukramj.2).
- A control box that describes one of its features without a role, a type or a
  number no longer ends the connection, and an incomplete reply of a box is no
  longer answered with an error (spine-go v0.8.0-sukramj.2).
- The dashboard names the states of the limits in words that fit their tiles
  (go-bridgeui v0.8.0).

# Version 0.1.2 (2026-12-29)

## Added

- The add-on's configuration page names every option in English and German,
  with its unit; the add-on has an icon and a logo.
- `notes/rehearsal-protocol.md`: the rehearsal on Home Assistant OS with a
  simulated control box on a second computer.

## Changed

- Without `FAILSAFE_PRODUCTION_ACTIVE_POWER_LIMIT` the failsafe feed-in limit is
  `PRODUCTION_NOMINAL_MAX`. Until now the control box read 0 W, although the
  bridge limited nothing. evcc still gets 100 %, no curtailment.

## Fixed

- An open dashboard stayed on its old values after a restart of the add-on and
  still said "Connected" (go-bridgeui v0.7.2). It now connects again within
  seconds.

# Version 0.1.1 (2026-12-24)

## Changed

- The heads of the files name "The go-eebus2mqtt Authors" (`AUTHORS`), and the
  work a file has portions of; `THIRD-PARTY-NOTICES.md` lists the works;
  `docs/provenance.md` has the rules and `script/headercheck` checks them.
- `docs/state-machine.md` describes the states, transitions and answers.
- Comments and pages: statements about evcc, the libraries and this bridge
  checked against the lines they describe, and corrected.
- The release archives and the images carry `THIRD-PARTY-NOTICES.md` and
  `licenses/`; the images carry `LICENSE` as well.
- Library updates: go-bridgeui v0.7.1: a diagnostic report that could not be
  written to disk opens all the same, and the page gives the right advice for a
  command the bridge cannot route and for a finished recording;
  go-hamqtt v0.45.1, go-ha-catalog v0.6.2, go-mqtt v1.9.2.

# Version 0.1.0 (2026-12-22)

First release. It has been tested against a simulated control box, not against
a real one.

## Added

- **Project scaffold**: module `github.com/SukramJ/go-eebus2mqtt`, the
  `eebus2mqtt` entry point (`--version`, `--debug` / `EEBUS_DEBUG`), the
  build, release and add-on tooling and the CI workflows.
- **eeBUS libraries**: enbility eebus-go v0.8.0, ship-go v0.7.0 and
  spine-go v0.8.0, with spine-go replaced by `SukramJ/spine-go`
  v0.8.0-sukramj.1 — upstream v0.8.0 plus the fix that defers subscription
  and binding requests arriving before discovery instead of refusing them
  (`notes/fork-diff-facts.md`). `internal/eebus` sets up the local
  Energy Management System device.
- **Configuration** (`internal/config`, `config-template.yaml`): flat
  YAML keys with `EEBUS_*` overrides, the family's MQTT, Home Assistant,
  web and evcc keys and the eeBUS/§14a keys, named after evcc's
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
  after the table in `docs/state-machine.md`. Timer rules fire at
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
- **Limitation log** (`internal/limitlog`, `docs/commissioning.md`): one CSV
  row per change of the limit in force and per answer to the box, one file
  per month, kept for `LIMIT_LOG_RETENTION`. New status topic
  `cs/limit_log_ok`.
- **Trace** (`internal/trace`): everything the eeBUS libraries log,
  including every SHIP message, as JSON Lines. Switched on the page or with
  `cs/trace`, off by itself after 24 hours; pairing secrets and PINs are
  withheld.
- **Commissioning page and report** (`internal/web`, `internal/diag`): state
  of the box and both use cases, the last answers, the CSV and trace
  downloads and a ZIP report without passwords and keys.
- **Stored reports** (`internal/diag`, `docs/commissioning.md`): the bridge
  keeps a report of every start, of the first contact with the box and of
  every outage of 120 seconds or more, with a diagnosis. The dashboard's
  diagnostics section lists them; the public form for an issue replaces
  identifiers by hashes.
- **Conformance gate** (`internal/conformance`): all 249 test ids of our
  roles from the EEBus test specifications (LPC, LPP, MGCP, MPC, SHIP, SPINE,
  Pairing Service) are listed with the test that covers them, the reason they
  do not apply, or what is missing. It shows coverage of the ids, not
  conformance.
- **Replay and fuzzing**: a recorded session with the fake control box is
  replayed against the bridge in every test run; `make fuzz` and a CI job run
  the fuzz targets.
- **End-to-end check** (`test/e2e`, `make e2e`): the bridge's image together
  with the control box simulator andig/controlbox, mosquitto and evcc 0.321.1
  in containers, from the pairing to the limit in evcc, including a stopped
  bridge, a power cut and a silent box. `make e2e-up` leaves the set-up
  running for a rehearsal (`docs/rehearsal.md`).
- **Home Assistant add-on** (`addon/`): runs on the host's network, so that
  the box finds it. The web page opens through Ingress only, for
  administrators only, and is always on. On a stop the add-on gets up to 20
  seconds, so that evcc's failsafe values still go out when the broker hangs.
  The base images are pinned. `make e2e-addon` runs the image with a stand-in
  for the Supervisor.
- **Docker image**: `/data` is a volume that belongs to the daemon's user and
  is the default for `DATA_DIR`.

## Changed

- **Length limits**: `DEVICE_BRAND` and `DEVICE_MODEL` take at most 32 bytes,
  `SHIP_ID` at most 63. A longer value stops the start with an error.

## Fixed

- **Limit written without a scale**: when a box changed only the number of a
  limit, the bridge judged and logged the value without the stored scale, for
  example 30 W instead of 3000 W. The limit in force was right.
- **Box identity**: brand, model, serial number and SHIP id of the box are now
  read; their topics stayed empty before.
- **Grid meter values** too large to be stated to the box are refused; they
  went on as infinite or wrong numbers.
- **Failsafe values** the box writes are no longer saved on the library's
  event goroutine, which could hold up messages.
- **Disconnected box**: `<box>/device/connected` now goes to `false` when the
  box disconnects; it stayed `true` before.
- **eebus-go** is replaced by `SukramJ/eebus-go` v0.8.0-sukramj.2, upstream
  v0.8.0 plus fixes for a crash when a box disconnects twice at once, for a
  heartbeat that was never subscribed on a box with several guard entities,
  and for two data races (`notes/fork-diff-facts.md`).
