# S7 + S8 guard specification — discovery, trust, pairing, web (2026-12-21)

Read at: eebus-go v0.8.0, ship-go v0.7.0, go-hamqtt v0.45.0, go-bridgeui
v0.7.0 (module cache), evcc f8b532c8a, go-keba2mqtt d865f2b, Home Assistant
core checkout 2026.12.0b7-228. No device data exists: every expectation is
from these sources or a session we run. Statements about the EEBus
specifications are taken from `notes/lpc-lpp-facts.md` §6 and are our
reading (© EEBus Initiative e.V., not included, obtainable from eebus.org).
"Not performable — missing: X" marks a gap; nothing is filled by convention.

## 1. S7 — discovery (`internal/hass`, `internal/coordinator`)

**Constructs, as keba** (`go-keba2mqtt: internal/hass/hass.go`): an `Entity`
embedding `hamodel.Basic` with `PlatformFields` and `BuildDiscovery`
(`:157-169`); a `RenderContext` embedding `discovery.StdContext{Layout,
Namespace, Lang, Enc: discovery.StatusObjectEncoding}` overriding `UniqueID`
and `ObjectID` (`:172-209`); `discovery.Render(ctx, dev, entities, origin)`
then `discovery.CheckBundleAvailability` (`:251-261`);
`publisher.BundleConfigTopic(prefix, discovery.NodeID(dev))` (`:265-267`).
Bool entities carry `discovery.BinarySensorFields` / `SwitchFields` with
`PayloadTrue/PayloadFalse` (`:271-274`), numbers `discovery.NumberFields{Mode:
"box"}` with `Min/Max/Step` and no state class (`:353-357`), enum sensors
`desc.Options` plus keba's `EnumValueTemplate` (`:310-322`, unknown → `None`).

**Two devices, two documents.**

| | Bridge | Box |
| --- | --- | --- |
| `Identity.IDs` | `{Value: <own SKI>}`, no namespace (keba `:38-43`: the UID is the topic's address level) | `{Value: <box SKI>}` |
| `Via` | nil | `&bridge.Identity` (`go-hamqtt: model/device.go:202-203`) |
| name / manufacturer / model | `DEVICE_BRAND DEVICE_MODEL` / `DEVICE_VENDOR` / `DEVICE_MODEL`; `SerialNumber` = SHIP id; `SWVersion` = build | `BoxState.Brand/Model/Serial` when announced, else "EEBus control box" |
| config topic | `<prefix>/device/<own>/config` | `<prefix>/device/<box>/config` |
| `unique_id` | `eebus_<own>_<key>` | `eebus_<box>_<key>` |
| object id | `eebus_<key>` | `eebus_box_<key>` |

Entity keys are unique per device, so the group is part of the key:
`lpc_state`, `lpp_limit`, `cs_paired`, … (the slot stays `group/key`).

**Bridge entities** (state topic = `hass.StateTopic(root, own, group, key)`):

| Key(s) | Platform | device_class / unit / state_class | Category |
| --- | --- | --- | --- |
| `lpc_state`, `lpp_state` | sensor | `enum`; options = the five states of `internal/cs/cs.go:63-67` | — |
| `{lpc,lpp}_effective_limit`, `_limit` | sensor | `power`, W, `measurement` | — |
| `{lpc,lpp}_failsafe_limit`, `_nominal_max` | sensor | `power`, W | diagnostic |
| `{lpc,lpp}_limit_active`, `cs_test_limit_active` | binary_sensor | — | — |
| `cs_heartbeat_ok` | binary_sensor | `connectivity` | diagnostic |
| `cs_paired` | binary_sensor | — | diagnostic |
| `{lpc,lpp}_limit_until`, `cs_heartbeat_last` | sensor | `timestamp` | — |
| `cs_failsafe_duration_minimum` | sensor | `duration`, s | diagnostic |
| `lpp_curtailed_percent` | sensor | %, `measurement`; only when `PRODUCTION_NOMINAL_MAX > 0` (`coordinator/publish.go:135-140`) | — |
| `{lpc,lpp}_last_verdict` | sensor | — | diagnostic |
| `cs_trace` | switch, read+write | — | config |
| `cs_test_limit`, `cs_test_limit_lpp` | number, min 0, max nominal max, step 1 | `power`, W | config — see decision D2 |

`lpp_failsafe_limit` and `*_last_verdict` are declared although their topic
appears only once a value exists (`publish.go:124-134`); HA shows "unknown".
The `evcc/…` keys get no entities (plan §6).

**Box entity in S7:** `connected` (binary_sensor, `connectivity`) on
`<box>/device/connected`. Grid entities come with their topics in S9.

**Value templates.** Default `{"val"}` reading is the library's
(`discovery.StatusValueTemplate`, `StatusBoolValueTemplate`,
`discovery/render.go:131-138`). Timestamp sensors need their own: the
coordinator publishes `""` for "none" (`publish.go:172-177`), which HA logs
as "Invalid state message" on every publish (`core:
homeassistant/components/mqtt/sensor.py:346-352`), while the literal `None`
is the clean unknown (`:320-322`). Template:
`{% if value_json is defined and value_json.val %}{{ value_json.val }}{% else %}None{% endif %}`.

**Availability — differs from keba on purpose.** `StdContext` renders the
bridge level as "available at 2" (`discovery/context.go:213-215`,
`ConnectedOperational`), and the zero `Availability` adds a device topic
`<name>/status/<uid>/online` (`model/description.go:126`,
`topic/smarthome.go:282-288`) that this bridge does not publish. Here
`connected` is 1 whenever no box is linked (`coordinator/publish.go:33-36`)
— exactly when `failsafe`/`init` must be readable. So every entity of both
devices states `hamodel.BridgeOnly()` and `RenderContext.Availability`
returns `discovery.ConnectedAvailability(layout.Bridge(),
discovery.ConnectedBroker)` (override pattern: `go-unifi2mqtt:
internal/hass/hamqtt.go:327-345`; threshold 1 is foreseen by
`context.go:399-403`). `PublishesAvailabilityTopic` accepts
`hass.ConnectedTopic(root)` only. Decision D1.

**When published** (keba `coordinator.go`): birth subscription and
`onBirth` clearing `discoverySent` (`:356-362`, `:650-657`); the grace wait
(`:433-439`); `buildBundle` + `publishDiscovery` through
`Runtime.PublishBundle` (`:528-572`); `discoveryRepublisher` (`:661-674`);
`PublishOnline` clearing the flag on every connect (`:694-695`). All behind
`HASS_ENABLE`.

- Bridge document: at start, before any pairing.
- Box document: as soon as a box SKI is known — `BoxState.SKI`, in S8 also
  a trusted identity carrying an SKI. Rebuilt when brand/model/serial change.
- Disconnect: nothing is retracted; `connected` goes false.
- Another box SKI, or trust removed (S8): `Runtime.Retract` of the old
  config topic (`go-hamqtt: publisher/publisher.go:1682`) and
  `StatePublisher.EvictPrefix` of `<name>/status/<old>/`
  (`publisher/state.go:799`).

## 2. S8 — trust and pairing (`internal/trust`; coordinating session)

**File.** `<DATA_DIR>/trust.json` (`identity.TrustStoreFile`), mode 0600,
written with `identity.WriteFileAtomic` (`identity.go:289`). Content:
`version`; `secret` (32 hex = 16 bytes from `crypto/rand`, as `evcc:
server/eebus/types.go:77-84`; `PairingSecret.IsValidLength` is 16,
`ship-go: api/shippairing.go:354-355`); `identities` —
`shipapi.ServiceIdentity` with its own JSON tags (`api/service_identity.go:20-57`)
plus `source` (`manual`, `accepted`, `pairing-service`) and `added`;
`ring_buffer {entries, next_index}` (`evcc: server/eebus/pairing.go:54-57`).

- Created only **after** `identity.LoadOrCreate` succeeded: `trust.json`
  alone makes the next start `ErrIdentityLost` (`identity.go:195-203`).
- Unreadable or unparsable is a start-up error, never an empty store (an
  empty store would mint a new secret and drop every pairing).
- The secret is created once and kept even while `PAIRING_SERVICE: false`.
- The store implements `shipapi.RingBufferPersistence`; no data is
  `(nil, 0, nil)` (`api/shippairing.go:207-209`); listener mode without
  persistence is refused (`hub/hub.go:129-133`).

**Sources.** `REMOTE_SKI` is registered on every start, listed as
"configured", never written to the store, not removable in the UI
(decision D6). `cs/paired` becomes `REMOTE_SKI != "" || len(identities) > 0`
(today `box.SKI != ""`, `publish.go:41`).

**Service wiring** (`internal/eebus/service.go:85-92` passes `nil, nil`
today): with `PAIRING_SERVICE` on,
`NewPairingConfig(PairingModeListener, secret)` and the store
(`evcc: pairing.go:36-47`, `eebus.go:203-218`); always
`UserIsAbleToApproveOrCancelPairingRequests(true)` before `Setup`
(`evcc: eebus.go:247-249`); stored identities registered before `Start`
(`evcc: eebus.go:345-355`).

**Operations** (persist first, then act; a failed save fails the action):

| Action | Library call | Effect read in ship-go |
| --- | --- | --- |
| add SKI (+IP) | `RegisterRemoteService(NewServiceIdentity(ski,"",""))`, `IPv4` set | marks trusted, drops retry backoff, approves a pending handshake of that SKI (`hub/hub_pairing.go:117-170`) |
| accept pending | the same with the pending identity | `conn.ApprovePendingHandshake()` (`:165-170`) |
| deny pending | `CancelPairing` | aborts the handshake, untrusted (`:232-247`) |
| remove | `UnregisterRemoteService` | untrusts, removes the entry, closes with 4500; for a pairing-service identity the listener reopens (`:188-216`) |

**Callbacks** (the service reader moves from `cmd/eebus2mqtt/source.go:113-150`
into the trust manager):

- `ServicePairingDetailUpdate` with `ConnectionStateReceivedPairingRequest`
  → pending map by SKI (identity, first seen); any other state or
  `RemoteServiceDisconnected` removes it. The update arrives 500 ms late
  (`hub/hub_shipconnection.go:164-169`). Brand/model come from
  `VisibleRemoteMdnsServicesUpdated`.
- `ServiceUpdated` → upsert when it matches a stored identity (`evcc:
  eebus.go:665-672`); pairing-service identities start without SKI
  (`api/service_identity.go:15-20`).
- `ServiceAutoTrusted` → upsert as `pairing-service`, then register (`evcc:
  eebus.go:701-722`). The library trusts before the callback
  (`hub_pairing.go:584-608`); a failed save is an error log and a health problem.
- `ServiceAutoTrustRemoved` → delete and save (`evcc: eebus.go:728-738`).

**"Unknown SKI stays pending."** The hello phase is "ready" only when the
SKI is trusted, auto-accept is on, or we are the client
(`ship/handshake.go:141-143`); we dial trusted services only
(`hub/hub_connections_retry.go:61-63`). Pending is kept alive by
prolongation while `AllowWaitingForTrust` is true (`ship/hs_hello.go:146-155`,
`eebus-go: service/service_hub.go:55-60`); with it false the request is
aborted. Must stay off: `SetAutoAccept(true)` — it also announces
`register=true` (`mdns/mdns.go:722`), which the specification forbids (facts
§6). The one automatic trust is the Pairing Service, authenticated by the
secret. No pending entry is ever registered without a web action.

**QR.** `Service.QRCodeText()` after `Setup` (`eebus-go: api/api.go:65-71`):
with a secret `…FPH256:<fp>;SPSEC:<HEX>;ENDSHIP;`, without it the standard
form (`ship-go: hub/hub_pairing.go:662-714`).

**D9.** The command router knows `cs/trace`, `cs/test_limit`,
`cs/test_limit_lpp` only (`coordinator/command.go:36-45`); the coordinator
gets a read-only `Paired() bool`.

**Certificate export (D7).** evcc reads `eebus: {port, shipid, certificate:
{public, private}, secret}` (`evcc: server/eebus/types.go:39-51`) with
`tls.X509KeyPair` (`eebus.go:198`); PEM blocks `CERTIFICATE` and
`EC PRIVATE KEY` (`certificate.go:38-60`; ours: `identity.EncodePEM`,
`identity.go:178-194`); `shipid` becomes evcc's SHIP identifier
(`eebus.go:192-195`, `:228`); `hems: type: eebus` takes the box's `ski`
(`evcc: hems/eebus/eebus.go:107`). Export = an `evcc.yaml` fragment with
port, shipid, public certificate and the box SKI; the private key and the
secret only when the request asks.

**Import** (decision D5): validate with `tls.X509KeyPair`, ECDSA key,
`eebus.SKI`; show old and new SKI; require the new SKI typed; keep the old
files as 0600 backups; write key, certificate, marker (`identity.go:140-143`
refuses a mismatch otherwise); keep the trust store (the box's SKI is
unchanged; only what the box trusts changes); then stop for a restart —
the certificate is fixed at `NewConfiguration`.

## 3. S8 — web (`internal/web`)

As keba (`internal/web/web.go:66-83`, `cmd/keba2mqtt/main.go:328-342`):
`bridgeui.New(bridgeui.Options{Bind, User, Password, Realm, Logger,
Language, Layout, Translations, Routes}, adapter)` beside `c.Run` in an
errgroup, behind `WEB_ENABLE`. `bridgeui.Backend` = `Snapshot, Health,
Config, Items, Write, Changes` (`go-bridgeui: model.go:16-37`); `Changes`
from `bridgeui.Notifier` fed by `Source.OnChange`.

- **Dashboard.** `Layout.Sections`: `lpc`, `lpp` (the published keys as
  `Entry{Group, Key, Value, Unit, Tone}`; state toned ok/warn/err), `cs`,
  and a `Table` of trusted boxes. `Items`: `cs_trace` (switch),
  `cs_test_limit`, `cs_test_limit_lpp` (number, `Confirm`); `Write` calls
  the handlers of `onSet`; unknown key → `bridgeui.ErrNotWritable`.
  `Health.Status`: `ok` with box and heartbeat, else `degraded`.
- **Pairing page.** `Layout.Links` → `pairing.html` + `pairing.js` served
  through `Options.Routes` (`server.go:53-59`, `model.go:224-236`). No
  inline script: CSP is `default-src 'self'` (`server.go:295`). Content of
  plan §9 from `GET /api/pairing`: SKI plain and grouped, SHIP id, port,
  addresses per interface, fingerprint, QR text, trusted list with source,
  pending list.
- **Mutating routes**, each in `bridgeui.SameOrigin` (JSON body, same origin;
  `server.go:215-287`): `POST /api/pairing/{trust,accept,deny,remove}`,
  `POST /api/pairing/export`, `POST /api/pairing/import`. Hence PEM import
  is JSON, not a multipart upload. Export answers `Cache-Control: no-store`.
- **Auth.** Basic auth covers the whole mux, own routes included, when
  `WEB_USER`/`WEB_PASSWORD` are set (`server.go:95`, `:194-212`); without
  them there is none. Decision D4.
- **Ingress.** The SPA is relative-URL (`server.go:29-33`); own pages must
  be too. Bind and manifest are S13 (facts §8; keba binds `0.0.0.0:8080`,
  `script/run.sh:112`).

Commissioning page, limitation log and trace: S10.

## 4. Tests

Source column: where the expectation comes from. Bite = the production
line whose removal must fail the test.

**S7**

| Test | Setup → stimulus → expected | Source | Bite |
| --- | --- | --- | --- |
| `hass.TestDiscoveryGolden` | fixed SKIs, `en`; both documents against `testdata/discovery.golden` | plan §6, this §1 | drop `Via` on the box device |
| `hass.TestIdentityStrings` | every component: `unique_id`, `default_entity_id`, state/command topic equal the topic functions | keba `hass_test.go:59-92` | change `uniqueIDPrefix` |
| `hass.TestBundleAvailabilityIsPublished` | render calls `CheckBundleAvailability` with `connected` only | `discovery/availability_check.go:126` | replace `BridgeOnly()` by the zero value on one entity |
| `hass.TestAvailableWithoutBox` | each component has one availability entry with `discovery.ConnectedTemplate(ConnectedBroker)` | `context.go:392-415` | remove the `Availability` override |
| `hass.TestEnumOptionsAreTheStates` | options of `*_state` = `cs.States()` (to be exported) | `cs.go:63-67` | delete one option |
| `hass.TestTimestampTemplate` | the three timestamp sensors carry the `None` template | core `sensor.py:320-352` | drop the template |
| `coordinator.TestDiscoveryTopicsArePublished` | fake broker, fake box: limit, verdict, LPP failsafe, nominal max → every `state_topic` of both documents was published; every `command_topic` is routed | `publish.go`, `command.go` | stop publishing `limit_until` |
| `coordinator.TestDiscoveryBeforePairing` | no box → bridge document retained, no box document | plan §6 | gate `buildBundle` on `Box().Connected` |
| `coordinator.TestDiscoveryRepublishOnBirth` | birth payload on the birth topic → document sent again | keba `:650-674` | remove the flag reset in `onBirth` |
| `coordinator.TestBoxDocumentFollowsTheBox` | box A, then box B → A's config topic gets an empty retained payload, B's document has `via_device` = own | this §1 | drop the `Retract` |

Rendered Jinja behaviour: **not performable in Go — missing: a Jinja
engine**; asserted textually, proven in the HA dev instance (plan S7).

**S8 — store and manager** (temp dir; `Service` seam = a fake recording calls)

| Test | Setup → stimulus → expected | Source | Bite |
| --- | --- | --- | --- |
| `trust.TestRestartKeepsTrust` | add an identity; reopen → listed; file mode 0600 | plan S8 | skip the save in `Add` |
| `trust.TestSecretCreatedOnce` | two opens → the same 16 bytes | `types.go:77-84` | drop "load existing" |
| `trust.TestCorruptStoreIsFatal` | garbage file → error | §2 | return an empty store on a parse error |
| `trust.TestRingBufferRoundTrip` | save, reopen, load equal; empty = `(nil,0,nil)` | `shippairing.go:198-240` | skip the save |
| `trust.TestAcceptPersistsThenRegisters` | pending via `ServicePairingDetailUpdate`; accept → stored, `Register` recorded; read-only dir → error and no `Register` | `hub_pairing.go:165-170` | register before saving |
| `trust.TestDenyCancels` / `TestRemoveUnregisters` | → `CancelPairing` / `UnregisterRemoteService`, store updated | `:188-247` | drop the call |
| `trust.TestAutoTrustedIsPersisted` | `ServiceAutoTrusted` → stored + registered; `…Removed` → gone | evcc `:701-738` | drop the upsert |
| `trust.TestConfiguredSKIIsNotStored` | `REMOTE_SKI` → registered, file unchanged, remove refused | §2 | write it |
| `coordinator.TestNoTrustOverMQTT` | `set/<own>/cs/{accept,trust,pair}` → rejected, store unchanged; the coordinator's trust interface has no mutator (reflect) | D9 | add a mutator |

**S8 — SHIP level** (a SHIP-only peer, decision D3)

| Test | Stimulus → expected | Source | Bite |
| --- | --- | --- | --- |
| `eebus.TestShipPeer_Connects` | harness proof with a pre-trusted SKI; if it fails, stop and report | — | — |
| `eebus.TestSHIP_UnknownSKIStaysPending` | peer dials → pending listed; after 5 s no connection, store empty | `handshake.go:141-143` | `SetAutoAccept(true)` in `eebus.New` |
| `eebus.TestSHIP_AcceptPending` | accept → connected; new service on the same `DATA_DIR` → connects with no action | plan S8 | skip the save |
| `eebus.TestSHIP_ManualSKI` | SKI added first → connects, never pending | `hub_pairing.go:117-170` | drop `RegisterRemote` in `Add` |
| `eebus.TestSHIP_DenyAndRemove` | deny → peer not connected; remove → connection closed | `:188-247` | drop the call |
| `eebus.TestQR_SPSECWithServiceOn` | `Setup` only: on → contains `SPSEC:`+upper-hex secret and `FPH256:`; off → none | `hub_pairing.go:662-714`; evcc `pairing_test.go:144-145` | pass `nil` as pairing config |

**S8 — web** (`httptest` on `Server.Handler()`)

| Test | Stimulus → expected | Source | Bite |
| --- | --- | --- | --- |
| `web.TestExportHasNoKeyUnlessAsked` | export `{}` → no `PRIVATE KEY`, no secret; `{"private_key":true}` → `tls.X509KeyPair` of the answer gives our SKI; `no-store` | D7; evcc `eebus.go:198` | ignore the flag |
| `web.TestMutatingRoutesAreSameOrigin` | `text/plain` → 415; `Sec-Fetch-Site: cross-site` → 403, for every POST route | `server.go:236-252` | unwrap one route |
| `web.TestCredentialRoutesNeedAuth` | per D4 | D4 | remove the check |
| `web.TestSecretStaysOnThePairingPage` | `/api/status`, `/api/config`, `/api/items` never contain the secret | §2 | add it to a tile |
| `web.TestImportNeedsTheTypedSKI` | wrong confirmation → 400, files untouched; right → new marker, backups, trust kept | D5 | skip the comparison |
| `web.TestSnapshotPerUseCase` | entries equal `Source.Status`; `Write` of an unknown key → `ErrNotWritable` | `model.go:16-51` | — |
| `web.TestPagesHaveNoInlineScript` | embedded pages: no inline script, no `on*=` | `server.go:295` | add one |

## 5. Owner decisions

- **D1 Availability threshold.** (a) bridge and box entities available from
  `connected` ≥ 1 — **recommended**; (b) family default 2: every entity
  "unavailable" while no box is linked, failsafe state included.
- **D2 Test-limit entities.** HA numbers need a state. (a) two new status
  topics `cs/test_limit`, `cs/test_limit_lpp` (W, 0 = none) — **recommended**
  (a topic-layout change); (b) optimistic numbers without state; (c) no HA
  entity, web only.
- **D3 SHIP-level tests.** The pipe link has no handshake, and
  eebus-go keeps its hub private, so the fake box cannot dial without mDNS.
  (a) a SHIP-only peer in `eebustest` on `hub.NewHub` (`ship-go:
  hub/hub.go:120-127`) with a stub mDNS, fed by `Hub.ReportMdnsEntries`
  (`hub_mdns.go:16`) with `127.0.0.1:<port>` — **recommended**, in CI only
  if `TestShipPeer_Connects` passes there; (b) these five tests behind
  `EEBUS_TEST_MDNS=1` only.
- **D4 Pairing page without `WEB_USER`.** (a) secret, QR, mutating routes
  and key export answer 403 unless auth is set or `WEB_BIND` is loopback or
  the ingress gateway — **recommended**; (b) refuse to start; (c) open, as
  the family dashboards.
- **D5 Certificate import.** (a) web import as §2 — **recommended** (add-on
  users cannot reach `/data`); (b) files only: place `cert.pem`/`key.pem`,
  delete `identity.json` (`identity.go:133-139` then records the SKI);
  (c) export only in S8.
- **D6 `REMOTE_SKI`.** (a) configuration only, not removable in the UI —
  **recommended**; (b) copied into the store on first start.
- **D7 QR image.** evcc draws it in the browser with an npm package
  (`package.json:37`); we have no build step. (a) a Go QR encoder as a new
  dependency, served as SVG (license gate) — **recommended**; (b) QR text
  only in S8, image later.
- **D8 More than one trusted box.** (a) allowed, the page warns (the limit
  server takes one binding, plan §11) — **recommended**; (b) adding
  replaces the previous one.

## 6. Open / unverified, ranked

1. Whether `Service.Start` and the D3 peer work without multicast (CI):
   unverified until `TestShipPeer_Connects` runs.
2. Pairing Service end to end: **not performable in CI — missing:
   multicast** (a devZ needs `StartAnnouncementTo` over mDNS); evcc skips
   its test (`pairing_test.go:113`). Covered here: QR, persistence,
   callbacks at the seam.
3. How long a real box waits in "pending" before giving up (`tHelloInit`
   60 s plus prolongation, `ship/types.go:22-35`): **not performable —
   missing: a box**. The page must say "accept promptly"; pre-trust by SKI
   stays the primary path.
4. evcc accepting our export: only `tls.X509KeyPair` and the SKI are
   checked; an evcc start with it is S12.
5. Home Assistant was read at 2026.12.0b7-228, go-hamqtt cites 2026.12.2.
6. `last_verdict` reasons against HA's 255-character state limit
   (`sensor.py:338-345`): reason lengths not read.
7. Box availability topic `<box>/online` for the S9 grid entities.
8. `HASS_ENABLE` switched off after documents were retained: keba has no
   retraction for it; not specified here.

## Owner decisions, 2026-12-21

- **D1** (a): bridge entities available from `connected` ≥ 1 (`BridgeOnly()` +
  `ConnectedAvailability(…, ConnectedBroker)`); box entities follow the box.
- **D2** (a): new status topics `cs/test_limit` and `cs/test_limit_lpp` (W,
  `0` = none) — plan §6 updated; the HA number entities read them.
- **D3** (a): SHIP-only peer with stub mDNS in `eebustest`; the pairing tests
  run in CI only if its harness test passes there, otherwise locally — and
  that is reported.
- **D4** (a): without `WEB_USER`, the secret, the QR code, every mutating
  route and the key export answer 403 unless the request comes from loopback
  or the add-on ingress gateway; viewing stays open.
- **D5** (a): web import with the new SKI typed as confirmation, backups of
  the old files, trust store kept, then restart.
- **D6** (a): `REMOTE_SKI` is configuration only — not stored, not removable
  in the UI.
- **D7** (a): QR as SVG from a pure-Go encoder; the library is named to the
  owner and passes `make licenses` before it is added.
- **D8** (a): more than one trusted box allowed, with a warning in the UI.
- Box HA device appears once a box SKI is trusted (configured or paired);
  retracted when it is removed or changes.
