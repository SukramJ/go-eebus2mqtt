# Resilience profile

What a resilience audit of this bridge starts from. It is the input of the
owner's `resilience-audit` method, which several repositories share and which
is kept outside this one. The page describes structure, promises and
decisions. It never names an open finding.

go-eebus2mqtt is one process between one control box (EEBUS) and one MQTT
broker with evcc and Home Assistant behind it. It runs as a Home Assistant
add-on, a container or a plain binary; a systemd unit is the user's own. The
profiles of go-mqtt, go-hamqtt and go-bridgeui
(`notes/resilience/audit-profile.md` in each) cover what the libraries keep
and promise; this page does not repeat it. ship-go, spine-go and eebus-go are
forks and have no profile. "Not stated" means that neither the documentation
nor the code answers the question. Read at v0.1.10, brought up to date with the fixes
of the audit of 2027-01-01.

## What a user would lose

The link between the control box and evcc: a limit of the grid operator no
longer reaches the devices, or the failsafe limit holds the house back without
need. On disk the certificate with its key is the worst loss: the box must be
paired again. The limitation log is the user's record and cannot be made again.

## State

All files are in `DATA_DIR`: `/data` in the add-on and the container, `./data`
by default. `CERT_FILE` and `KEY_FILE` can name other places.

| State | Where it is kept | Written when | Can it be recreated | Version mark | Code |
| --- | --- | --- | --- | --- | --- |
| Configuration | add-on: `/data/options.json`, by the Supervisor; container: `/config/eebus2mqtt/config.yaml` or environment | by the user, never by the bridge | by the user | none | `internal/config/load.go`, `script/run.sh` |
| SHIP certificate and key, and the marker with the SKI, the SHIP id and the note that there was a trust store | `cert.pem`, `key.pem`, `identity.json` | at the first start: key, certificate, marker; later only by an import on the pairing page, which keeps the old pair as `.bak-<time>` and is undone or finished when it is cut off; the marker is also brought up to date at a start | no; a new certificate is a new SKI, so a new pairing, new topics and new entities | none | `identity.LoadOrCreate`, `identity.Import` |
| SHIP id | `ship-id` | once | from the marker | none | `shipID` in `internal/identity` |
| Pairing secret, trusted boxes, used pairing digests | `trust.json` | before a pairing or a removal on the page takes effect; what the library did by itself is saved again every 30 s until it succeeds | by pairing again | `version: 1` | `internal/trust/store.go` |
| Failsafe values the box wrote | `failsafe.json` | on a write of the box; a failed save is repeated every 30 s | when the box writes them again | none | `internal/failsafe/store.go` |
| Limitation log | `limitlog/limits-<month>.csv` | on every change of a limit or a state | no | none; header line | `internal/limitlog` |
| Trace and its switch | `trace/trace.jsonl`, `trace/state.json` | while the trace is on | no; not in the add-on backup | none | `internal/trace` |
| Diagnostic reports | `diagreports`, else memory | when a report is kept | no | `diagreport/v1` | `diag.OpenStore` |
| Limit in force, state of LPC and LPP, time of the last heartbeat, test limit | memory | on each message | by the box; after a start the failsafe limit applies first | none | `internal/cs`, `internal/eebus` |
| Status, evcc and HEMS topics, discovery documents, `connected` | broker, retained | on a change and after every connect | yes | topics and `unique_id` carry the SKI | `internal/hass`, `PublishOnline` |
| Failsafe values as Last Will | broker, three guard connections | at each connect of a guard | yes | none | `internal/coordinator/guard.go` |

## Supported upgrades

| From | To | Way back | Where it is promised |
| --- | --- | --- | --- |
| any 0.1.x | any later one | the copy of `DATA_DIR` made before | `README.md`, `addon/DOCS.md` |
| before 0.1.2 | the default failsafe limit for feed-in is another one | not stated | `changelog.md` |
| before 0.1.6 | the web page by host name needs `WEB_ALLOWED_HOSTS` or a password; an own systemd unit needs `EEBUS_SUPERVISED=1` and `Restart=always` | not stated | `changelog.md` |
| before 0.1.7 | the test limit needs a login or Ingress | not stated | `changelog.md` |
| before 0.1.8 | stored failsafe values stay marked as written by the box; since 0.1.9 a button goes back to the configured ones | not stated | `changelog.md` |
| before 0.1.10 | a box with a new certificate and a known SHIP id is refused until the old entry is removed | not stated | `changelog.md` |

From v0.1.0 to v0.1.10 `trust.json` has version 1, and the fields of
`failsafe.json` and the header of the limitation log are the same. Another
version of `trust.json` stops the start.

## Decided by the owner

Decided on 2027-01-01. Where a table on this page says "not stated" on one of these
points, the documentation does not state it yet and this decision counts.

- **Upgrade:** from every release. Versions may be skipped. A step by hand is allowed
  where the documentation names it, for example a renamed option.
- **Way back:** only with a copy made before the update. An older release must not
  silently damage newer data. Ways back that are already documented stay valid.
- **Power cut, full disk, missing peer:** what was confirmed stays, files stay
  readable, and the service goes on without a person or a restart. If the broker
  or the device is missing at start, the bridge waits for it.

## Dependencies

| Needs | If it is gone at start | If it goes while running | Code |
| --- | --- | --- | --- |
| Valid configuration | exit 1 | read at start only | `loadConfig` |
| Identity, trust and failsafe files | a first start creates them; certificate, key or trust store missing later, or an unreadable file, stops the start | not read again | `identity.LoadOrCreate`, `trust.Open`, `internal/failsafe` |
| MQTT broker | tried again after 1 s, growing to 30 s, without end; everything else runs; each subscription is tried again by itself | go-mqtt reconnects, then documents, `connected` and all status go out again; evcc keeps its last limit | `startMQTT`, `PublishOnline`, `internal/coordinator/link.go` |
| Control box | the failsafe limit applies for 120 s, then no limit | heartbeat missing for 120 s: failsafe; ship-go dials again after up to 20 s | `internal/cs`, ship-go `hub` |
| mDNS (avahi or its own) | `MDNS_PROVIDER` chooses; `REMOTE_IP` works without it | avahi: reconnect after 1 s, growing to 30 s | ship-go `mdns` |
| Grid meter topics | the box gets no valid values | invalid after `GRID_TIMEOUT` (90 s) | `internal/coordinator` |
| Home Assistant | nothing waits for evcc's topics | its birth message sends the documents again | `internal/coordinator/discovery.go` |
| Free EEBUS and web ports | EEBUS: an error ends the process; web: tried again, the bridge works without the page | does not apply | `newEEBus`, `internal/web` |
| Supervisor or Docker | the add-on names no watchdog address, the user switches the watchdog on; container: the user's restart policy, no health check | the same | `addon/config.yaml`, `Dockerfile` |

After a restart or a lost heartbeat (`docs/state-machine.md`): a start is the
state `init` with the failsafe limit; heartbeat and a limit end it, 120 s
without them lead to no limit. In `failsafe` the limit stays without an upper
bound, unless `FAILSAFE_EXIT_AFTER_DURATION` is on. When the heartbeat is back
but no limit comes for 120 s, there is no limit. Failsafe values the box wrote
win over the configured ones. On a stop the failsafe values and `connected` 0
go out first; the broker side has 3 s, the add-on 20 s.

## Promises

| Event | What the documentation promises | Where |
| --- | --- | --- |
| The box is silent for 120 s | failsafe limit | `addon/DOCS.md`, "When something stops" |
| The bridge stops or crashes | evcc gets the failsafe limit | the same |
| The bridge starts | failsafe limit until the box sends one; without one no limit after 120 s | the same |
| The broker is down | evcc keeps its last limit; the box is answered, the page and the limitation log work | `docs/evcc.md`, `addon/DOCS.md`, `README.md` |
| The bridge stops while the broker is not reachable | the broker publishes the failsafe values | `README.md` |
| Import of a certificate | the old device turns unavailable; evcc needs the new topics | `docs/evcc.md` |
| Restore of an old backup | a removed box is trusted again | `README.md`, `addon/DOCS.md` |
| `/data` is lost | pair again; so back it up | `README.md` |
| Add-on backup | holds identity, boxes, failsafe values, limitation log and reports, not the trace | `addon/DOCS.md` |
| The limitation log cannot be written | limiting goes on, the page and `cs/limit_log_ok` show it | `docs/commissioning.md` |
| End of the certificate (valid for 10 years) | the page and the log warn 90 days before | `README.md` |
| Power cut, time to recover | not stated | |

## Growth

| What grows with time or use | Limit | Code |
| --- | --- | --- |
| Limitation log | `LIMIT_LOG_RETENTION`, 3 years by default; queue and backlog 1024 rows each | `internal/limitlog` |
| Trace | 50 MB a file, one and five old ones; off after 24 h | `internal/trace` |
| Reports | 20 per kind | go-bridgeui |
| Old certificate pairs, one per import | none, the user deletes them | `identity.Import`, `README.md` |
| Trusted boxes | not stated | `internal/trust` |
| Entities, features, subscriptions and bindings of a box; unknown mDNS peers | bounded in the forks | spine-go, ship-go |

## Checks that already run

| Check | Covers | Does not cover |
| --- | --- | --- |
| `test` job: `TestLostIdentityIsFatal`, `TestReplacedCertificateIsRefused`, `TestSecondStartKeepsTheSKI` | a lost or other certificate or key | other files of `DATA_DIR` that are missing alone |
| `test` job: `TestRestartKeepsTrust`, `TestCorruptStoreIsFatal` | trust over a restart, a broken file | a file of an older release |
| `test` job: `TestWrittenValuesSurviveARestartAndWin`, `TestFailsafeSave_IsRepeated` | failsafe values over a restart and two failed saves | a power cut |
| `test` job: `TestWriteError_BacklogAndGap`, `TestOpen_TornTail`, `TestRetention_ClockJump` | limitation log: write error, torn line, clock jump | a real full disk |
| `test` job: `TestPublishOfflineWritesTheFailsafeRow`, `TestGuardsHoldTheFailsafeRow`, `TestDiscoveryRepublishOnBirth` | what goes out at a stop, in the Last Wills and after a birth message | a real broker |
| `TestGuardWill_RealBroker`, skipped without a broker address | a killed process and its Last Wills | a broker that restarts |
| `make e2e` (`TestChain`), `make e2e-addon` (`TestAddon`), not in CI | restart without new pairing, kill, silent box, hung broker, a new container of the same version | an upgrade from an older release, a restore |
| `test` job: `TestThePageRunsWithoutABroker`, `TestTheGuardsOutliveTheRow`, `TestTheWillsSpeakWhenTheRowCannot` | the whole process without a broker, and its stop with and without one | a real broker |
| `test` job: `TestAFailedImportKeepsTheOldIdentity`, `TestAnImportCutOffIsUndone`, `TestAFailedFirstStartLeavesNoHalf`, `TestALostTrustStoreStopsTheStart`, `TestAFailedSaveIsRepeated` | cut-off imports and first starts, a lost or unsaved trust store | a real full disk, a power cut |
| `fuzz`, `lint`, `build`, `audit` jobs, weekly `macos` | input parsing, static checks, known vulnerabilities | behaviour in an outage |

None loads what an older release left or runs for hours. By hand on 2027-01-01: v0.1.0 and
v0.1.10 each started, then this version, the old one and this one again on the same data and a
real broker; SKI, SHIP id and topics stayed.

## Accepted by decision

| Limit | Where it is recorded |
| --- | --- |
| A lost identity is never made anew; the start is refused | package comment of `internal/identity` |
| Failsafe has no upper bound by default | `docs/state-machine.md` |
| No limit when no box comes within 120 s after a start | `docs/state-machine.md` |
| evcc keeps its last limit while the broker is down | `docs/evcc.md` |
| No watchdog address, because the page can be missing while the bridge works | `addon/config.yaml` |
| The topics under a former SKI or `MQTT_TOPIC`, and the documents after `HASS_ENABLE` off, stay on the broker | `docs/evcc.md`, `README.md` |
| A removed box keeps its topics while `HASS_ENABLE` is off; its `online` reads false from the next start | this page |
| With two trusted boxes the one shown may be the one that does not set the limits | this page |
| A failsafe value of the box is acknowledged before it is stored; the page shows a failed save | `docs/commissioning.md` |
| When the last values cannot go out at a stop, the Wills speak only when the process has ended, up to about 11 s later | this page |
| The log's basis `mqtt` rests on the connection as the bridge knows it; a silent loss shows after about the keep-alive of 60 s | `docs/commissioning.md` |
| A blocked log output holds up the box's traffic | this page |
| The restart command is refused in the add-on | `README.md` |

## Slices

The topic letters are those of the method's catalogue: A upgrade, B backup and
restore, C interrupted and refused writes, D start and stop, E lost
dependencies, F long runs, G locks and callbacks, H load, I notice and repair,
J delivery, L MQTT bridges. The numbers are those of go-keba2mqtt.

| # | Slice (event, process) | Files | Catalogue topics | Last audit |
| --- | --- | --- | --- | --- |
| 1 | Upgrade, downgrade or restore, with the files, options and retained topics of the older version | `internal/identity/`, `internal/trust/`, `internal/failsafe/`, `internal/limitlog/`, `internal/config/`, `internal/hass/`, `script/`, `addon/`, `Dockerfile` | A, B, J, L | 2027-01-01, b162d44 |
| 2 | The broker or Home Assistant goes and comes back, at start or while running | `cmd/eebus2mqtt/main.go`, `internal/coordinator/` | E, I, L | 2027-01-01, b162d44 |
| 3 | The control box goes and comes back, at start or while running, with limits in between | `internal/eebus/`, `internal/cs/`, `internal/trust/`, the forks | E, H, I | 2027-01-01, b162d44 |
| 4 | The bridge starts, stops, crashes or cannot write | `cmd/eebus2mqtt/main.go`, `internal/identity/`, `internal/trust/`, `internal/failsafe/`, `internal/limitlog/`, `internal/trace/`, `internal/diag/` | C, D, I, J | 2027-01-01, b162d44 |
| 5 | Months of running, with many messages and callbacks that wait | `internal/eebus/`, `internal/coordinator/`, `internal/limitlog/`, `internal/web/`, the forks | F, G, H | 2027-01-01, b162d44 |
