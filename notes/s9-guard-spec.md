# S9 guard specification — grid data from MGCP/MPC (2026-12-21)

> **Specification notice.** The EEBus specifications this note refers to are
> © EEBus Initiative e.V. (Cologne). They are not included in this repository
> and can be obtained from <https://www.eebus.org>. Statements about them are
> **our reading in our own words**; only passages in quotation marks next to a
> document, version and section or requirement id are verbatim.

Read at: eebus-go v0.8.0 and spine-go v0.8.0-sukramj.1 (module cache), evcc
f8b532c8a, go-hamqtt v0.45.0, Home Assistant core 2026.12.0b7-228, and from
the untracked `spec/`: `MGCP TS` and `MPC TS` V1.0.0 (chapter 2, §3.1.8,
§3.2.1.3, §3.4.x.4), `HL-MGCP` and `HL-MPC` V1.0.2 (chapters 5, 6, 8; for
HL-MPC the status table and §6.11.3 only). Not read: the two parameter
sheets (`.xlsx`). Short names as in `lpc-lpp-facts.md`. No device data
exists: every fixture value below is one we choose for the fake grid
connection point; none is from a specification or a device. "Not
performable — missing: X" marks a gap; nothing is filled by convention.

## 1. Seam

| What | Where today | S9 |
| --- | --- | --- |
| Use cases are created and added | `internal/eebus/controller.go:136-143` (LPC, LPP on the CEM entity) | add `ma/mgcp.NewMGCP` and `ma/mpc.NewMPC` on the same entity (plan D6) with their **own** event callback |
| Event switch | `internal/eebus/events.go:25-64`; unknown events return at `:58-59` without `notify` | a second callback for the `ma-mgcp-*` / `ma-mpc-*` events (`eebus-go: usecases/ma/mgcp/types.go:5-60`, `ma/mpc/types.go:5-59`); it updates a grid snapshot and calls `c.notify()` (`controller.go:317-325`), never `flush`/`kick` |
| What the coordinator reads | `Source` (`internal/coordinator/coordinator.go:41-56`), `eebus.BoxState` (`internal/eebus/source.go:14-22`) | a new `Grid()` accessor returning a value snapshot (per key: value, present) beside `Box()`; `BoxState` itself stays comparable |
| Publish | `publishAll`, after the box device block `internal/coordinator/publish.go:57-72`, before the evcc block `:73-78` | raw keys under `<box>/grid`, derived keys under `<own>/evcc/grid` (`hass.GroupGrid`, `GroupEVCCGrid`, `internal/hass/topics.go:31-33`) |
| evcc mapping | `evcc.GridKeys()` only (`internal/evcc/evcc.go:33-40`) | a pure `evcc.Grid(snapshot)` beside `Derive` (`:48-66`): Wh → kWh, feed-in magnitude |
| Command-overlap list | `ownTopics` (`publish.go:196-215`) | plus the `evcc/grid` keys |
| HA box entities | `hass.BoxEntities` (`internal/hass/discovery.go:382-386`), `BoxInfo` (`:99-104`) | grid entities for the offered keys; `syncBox` rebuilds only when `c.box.info != want` (`internal/coordinator/discovery.go:165`), so the offered set must be part of `BoxInfo` and keep it comparable |
| HA availability | every entity `BridgeOnly()` (`discovery.go:309`), bridge topic rewritten to threshold 1 (`:151-160`) | grid entities keep threshold 2 (S7 decision D1: "box entities follow the box") |
| Fake box | `internal/eebus/eebustest/box.go:83-165`, default entity type GridGuard (`:86-88`) | options for a grid connection point (`usecases/gcp/mgcp`) and a monitored unit (`usecases/mu/mpc`), plus raw description/data helpers (§4) |
| Golden | `internal/coordinator/testdata/topics.golden` | new sections |

Two rules read from the library that the adapter must keep:

- The remote entity is taken from the event callback and from
  `LocalDevice().RemoteDevices()`, never from `RemoteEntitiesScenarios()`
  (the race noted in `events.go:221-226`). `IsScenarioAvailableAtEntity`
  is safe (`eebus-go: usecases/usecase/usecase.go:142-151`, `:175-189`).
- The MA use cases react to every remote entity of a compatible **type**,
  whatever the device announces (`ma/mgcp/events.go:13-23`,
  `usecase.go:26-29`): they subscribe and request descriptions, then data
  (`events.go:46-93`, `:118-125`). With a box whose Energy Guard entity is
  of type CEM this happens although it offers no MGCP; the reads then fail
  with "not available" and nothing is published.

## 2. Values

Getter = the library's; "unit, wire" = what the specification's table for
the Monitoring Appliance fixes (MGCP TS §3.2.1.3.1.1, §3.2.1.3.2.1–.6; MPC
TS §3.2.1.3.1.1–.7). The number is `number × 10^scale`, a missing scale is 0
(MGCP TS §3.1.8.1; `spine-go: model/commondatatypes_additions.go:346-355`).
**No getter returns or checks the unit**; a value element without `number`
reads as `0` (`:347-349`).

**MGCP** — `eebus-go: usecases/ma/mgcp/public.go`

| # | Value (scenario) | Getter | Scope / key | Unit, wire | Event |
| --- | --- | --- | --- | --- | --- |
| G1 | PV feed-in power limitation factor (1) | `PowerLimitationFactor` `:21` | key `pvCurtailmentLimitFactor`, scaled number | `pct`, 0…100 | `DataUpdatePowerLimitationFactor` |
| G2 | total active power (2) | `Power` `:62` | `acPowerTotal` | `W` | `DataUpdatePower` |
| G3 | total feed-in energy (3) | `EnergyFeedIn` `:99` | `gridFeedIn` | `Wh` | `DataUpdateEnergyFeedIn` |
| G4 | total consumed energy (4) | `EnergyConsumed` `:138` | `gridConsumption` | `Wh` | `DataUpdateEnergyConsumed` |
| G5 | current per phase (5) | `CurrentPerPhase` `:178` | `acCurrent`; a, b, c | `A` | `DataUpdateCurrentPerPhase` |
| G6 | voltage per phase (6) | `VoltagePerPhase` `:199` | `acVoltage`; a, b, c, ab, bc, ac | `V` | `DataUpdateVoltagePerPhase` |
| G7 | frequency (7) | `Frequency` `:221` | `acFrequency` | `Hz` | `DataUpdateFrequency` |

**MPC** — `eebus-go: usecases/ma/mpc/public.go`

| # | Value (scenario) | Getter | Scope | Unit, wire | Event |
| --- | --- | --- | --- | --- | --- |
| P1 | total active power (1) | `Power` `:21` | `acPowerTotal` | `W` | `DataUpdatePower` |
| P2 | power per phase (1) | `PowerPerPhase` `:55` | `acPower`; a, b, c | `W` | `DataUpdatePowerPerPhase` |
| P3 | consumed energy (2) | `EnergyConsumed` `:78` | `acEnergyConsumed` | `Wh` | `DataUpdateEnergyConsumed` |
| P4 | produced energy (2) | `EnergyProduced` `:121` | `acEnergyProduced` | `Wh` | `DataUpdateEnergyProduced` |
| P5 | current per phase (3) | `CurrentPerPhase` `:167` | `acCurrent` | `A` | `DataUpdateCurrentsPerPhase` |
| P6 | voltage per phase (4) | `VoltagePerPhase` `:188` | `acVoltage` | `V` | `DataUpdateVoltagePerPhase` |
| P7 | frequency (5) | `Frequency` `:210` | `acFrequency` | `Hz` | `DataUpdateFrequency` |

MGCP has no power per phase (MGCP TS Table 1). "At least one of the
Scenarios 2, 3 or 4 SHALL be supported by the Actor Monitoring Appliance."
(MGCP TS V1.0.0 §2.4) — we read all seven.

**Unit.** Read per measurement id from the description:
`client.NewMeasurement` → `GetDescriptionsForFilter(…).Unit`
(`eebus-go: features/client/measurement.go:22`,
`features/internal/measurement.go:82-97`); for G1 the key value
description's `Unit`.

- Energy (G3, G4, P3, P4): unit `Wh` → value ÷ 1000 → kWh for
  `evcc/grid/energy` and `returnenergy` (plan §10). Any other or a missing
  unit: not published, one warning naming the unit (plan §10, facts §1).
- Every other value with a unit other than the table's, or none: the plan
  is silent — **owner decision D4**. Not performable without it — missing:
  the unit of the number.

**Sign.** Defined on the wire by the load convention: positive is
consumption, negative is production, for total power, both energies and the
phase currents (MGCP TS §2.6.1 `[MGCP-001]`, §3.4.2.4; MPC TS §2.5.1
`[MPC-001]`); voltages carry no direction (`[MGCP-002]`). The convention is
tied to `positiveEnergyDirection = "consume"`, which the use case fixes
(§3.4.2.4); the library returns no power and no currents when a device
states another direction (`usecases/internal/measurement.go:64-77`) but
does not check it for the energies (`ma/mgcp/public.go:99-126`).

- `grid/power`, `evcc/grid/power`, currents: as sent — positive = import.
  evcc passes them on the same way (`evcc: meter/eebus.go:232-234`,
  `:261-263`).
- `evcc/grid/returnenergy`: magnitude of G3 (wire: negative). A feed-in
  energy that arrives positive contradicts `[MGCP-001]` — **D7**.
- `grid/energy_feed_in` (raw): as sent, i.e. negative.

**valueState.** Invalid = the element is set and is not `normal`:
`outOfRange` or `error` (MGCP TS §2.6.2 `[MGCP-003]`; MPC TS §2.5.2
`[MPC-003]`); absent counts as normal (MGCP TS §3.1.8.1, value state rules).
"A client SHALL always consider the content of valueState, if set." (MGCP TS
V1.0.0 §3.1.8.1). The library returns `ErrDataInvalid` for it
(`ma/mgcp/public.go:121-123`, `:160-162`, `:243-245`;
`internal/measurement.go:81-83`). G1 has no value state (MGCP TS Table 14).

- An invalid value publishes nothing; so do `ErrDataNotAvailable`,
  `ErrMetadataNotAvailable` and `ErrNoCompatibleEntity` (evcc maps the same
  set, `meter/eebus.go:193-200`).
- A value-only notify after an `error` keeps the stored state (facts §1,
  SPINE IG §3.3); the state is read from the stored item, not the notify.
- Whether the retained value of before stays or is cleared: **no source
  decides it.** HL-MGCP V1.0.2 §8.2.3 only says the MA "discards it". **D1, D2.**

**Phases.** Only the connected phases are delivered (MGCP TS §2.4.6.1,
note \*1; `[MGCP-TS-006/7]`). A phase without a value has no topic; nothing
is padded with 0 (evcc pads, `meter/eebus.go:256`,
`eebus_mgcp_test.go:153-161` — not taken over: its custom meter would read a
real 0). The library getter is all-or-nothing per scope: one invalid item
makes the whole map an error (`internal/measurement.go:79-83`), so an
invalid A–B voltage would also suppress `voltage_l1..3` — **D5**.
C–A arrives as phase `c` referenced to `a` (MGCP TS Table 19); the library
names it `ac` (`internal/measurement.go:159-160`, `gcp/mgcp/usecase.go:41-50`).

**No MGCP.** No compatible entity, or none of its descriptions: the
snapshot is empty, no `grid/*` and no `evcc/grid/*` topic exists, the box
document carries `connected` only. A key is *offered* once its description
(and, for phase keys, its parameter description) is known with the
table's unit; its topic appears with the first valid value, its entity
with the offer.

**Disconnect.** The library removes the device's entities from the use
case and raises `UseCaseSupportUpdate` with a nil entity
(`usecases/usecase/usecase.go:229-238`, `events.go:26-34`); evcc drops its
entity references so that no orphaned value is served
(`evcc: meter/eebus_events.go:15-33`). Ours: the snapshot is emptied, nothing
more is published, `<name>/connected` goes to 1 (`publish.go:33-36`), the
grid entities become unavailable (threshold 2). The retained values: **D1,
D2**. On trust removal the box prefix is evicted (`discovery.go:189-198`);
`<own>/evcc/grid/*` is not under that prefix and must be evicted with it.

## 3. Topics and entities (plan §6, unchanged)

| Topic | Value | Unit | From |
| --- | --- | --- | --- |
| `…/status/<own>/evcc/grid/power` | number, positive = import | W | G2 |
| `…/status/<own>/evcc/grid/current_l1..3`, `voltage_l1..3` | number | A, V | G5, G6 (a, b, c) |
| `…/status/<own>/evcc/grid/energy`, `returnenergy` | number | kWh | G4 ÷ 1000, magnitude of G3 ÷ 1000 |
| `…/status/<own>/evcc/grid/power_l1..3` | number | W | plan: "only from MPC" — see F1 |
| `…/status/<box>/grid/power`, `power_limitation_factor`, `frequency`, `current_l1..3`, `voltage_l1..3`, `energy_consumed`, `energy_feed_in` | number | W, —, Hz, A, V, as sent | G2, G1, G7, G5, G6, G4, G3; each only once received |

Box device entities: grid power, currents, voltages, frequency, energies,
limitation factor — sensor; `power` W, `current` A, `voltage` V,
`frequency` Hz, `energy` (unit as received, `total_increasing`), factor
none. The `evcc/…` keys get no entities.

Disagreements with the plan, flagged, layout not changed here:

- **F1** `evcc/grid/power_l1..3` "only from MPC": MPC reports the power of
  a *Monitored Unit* — a compressor, EVSE, inverter, sub-meter … (MPC TS
  §3.2.2.1.1; `ma/mpc/usecase.go:25-34`) — not of the grid connection
  point. Publishing it as the grid meter's phase power would be a wrong
  value. And no row gives P1, P3–P7 a topic. **D3.**
- **F2** "every MGCP value, raw" lists `voltage_l1..3` only; G6 also has
  A–B, B–C, C–A, which the catalog (§3) sends "to the raw box topics".
  No key exists. **D6.**
- **F3** limitation factor "—" / "factor none": the wire unit is `pct`,
  range 0…100 (MGCP TS Table 14). **D9.**
- **F4** raw energies "as sent" / "unit as received" (§6) against "another
  or no unit is not published" (§10). Read here as one rule: only `Wh` is
  published, so the unit received is always Wh. Part of **D4**.
- **F5** plan §5 lists three `currents` and `voltages`; with fewer
  connected phases the other topics never exist. `docs/evcc.md` must say:
  list the phases the box delivers.
- **F6** plan §8 names `gcp/mgcp` for the fake box; MPC needs
  `usecases/mu/mpc` (present at the tag) and both need an entity type the
  MA accepts (`ma/mgcp/usecase.go:26-29`), which GridGuard is not.

## 4. Tests

Fixture: our fake box, both sides real eebus-go services on the pipe link
(`internal/eebus/rig_test.go`, `eebustest/link.go:109`). New in
`eebustest`: a grid connection point on an entity of type
`GridConnectionPointOfPremises` (pattern `evcc: server/eebus/gcp.go:79-101`)
with all six configs and `Update(UpdateData…(value, ts, state))`
(`gcp/mgcp/public.go:150-496`); a monitored unit on `SubMeterElectricity`
(`mu/mpc/usecase.go:48`, `public.go:160-614`); raw helpers that rewrite a
measurement description (unit, none) and the connection description
(`positiveEnergyDirection`) and send a data item without `valueState`.
"Taken over" = the adapter snapshot holds the value. A subtest carries the
specification's id as its name (as `evcc: meter/eebus_mgcp_test.go:51`);
S11's gate must match subtest names. `inv` = both `outOfRange` and `error`
(HL-MGCP §6.11.2), `c/p` = consume and produce (§6.11.4).

**Catalog — `eebus.TestATC_MGCP_MA` (27 ids, catalog §3)**

| Subtest | Stimulus → expected | Bite |
| --- | --- | --- |
| `ATC_MGCP_COM_PT_MANotification_001` | five power changes → five snapshots; the bridge holds a Measurement subscription | drop `AddUseCase` of MGCP |
| `ATC_MGCP_SCE1_PT_MAPowerLimitFactor_001` | factor 70 → G1 = 70 | drop the `DataUpdatePowerLimitationFactor` case |
| `ATC_MGCP_SCE2_PT_MATotalActivePower_001` | c/p: +4200, −3100 W → G2 as sent | negate G2 |
| `ATC_MGCP_SCE2_NT_MATotalActivePower_002` | inv × c/p → G2 not taken over | drop the value-state check |
| `ATC_MGCP_SCE3_PT_MATotalFeedInEnergy_001` | −3250 Wh → G3 = −3250 | drop the `DataUpdateEnergyFeedIn` case |
| `ATC_MGCP_SCE3_NT_MATotalFeedInEnergy_002` | inv → not taken over | drop the value-state check |
| `ATC_MGCP_SCE4_PT_MATotalConsumedEnergy_001`, `_NT_…_002` | 12500 Wh → G4; inv → not | as SCE3 |
| `ATC_MGCP_SCE5_PT_MAActiveACCurrent_001`, `_003`, `_005` | c/p per phase a, b, c → that phase | swap two phase keys |
| `ATC_MGCP_SCE5_NT_MAActiveACCurrent_002`, `_004`, `_006` | inv on one phase → that phase not taken over; the other two: per D5 | drop the per-item state check |
| `ATC_MGCP_SCE6_PT_MAACVoltage_001`, `_003`, `_005`, `_007`, `_009`, `_011` | a, b, c, ab, bc, ac → that key | drop the pair naming (`ac`) |
| `ATC_MGCP_SCE6_NT_MAACVoltage_002`, `_004`, `_006`, `_008`, `_010`, `_012` | inv on one → that one not; others per D5 | drop the per-item state check |
| `ATC_MGCP_SCE7_PT_MAFrequency_001`, `_NT_…_002` | 50.02 Hz → G7; inv → not | drop the value-state check |

**Catalog — `eebus.TestATC_MPC_MA` (32 ids, catalog §4)**, fake monitored
unit, same shape and bites: `COM_PT_MANotification_001`;
`SCE1_PT/NT_MATotalActivePower_001/_002`;
`SCE1_PT_MAPhaseActivePower_001/_003/_005`, `_NT_…_002/_004/_006`;
`SCE2_PT/NT_MATotalConsumedEnergy_001/_002`;
`SCE2_PT/NT_MATotalProducedEnergy_001/_002` (produced: negative);
`SCE3_…MAActiveACCurrent_001…006`; `SCE4_…MAACVoltage_001…012`;
`SCE5_PT/NT_MAFrequency_001/_002`. They assert the snapshot only (D3).

**Beyond the catalog**

| Test | Stimulus → expected | Source | Bite |
| --- | --- | --- | --- |
| `eebus.TestGrid_EnergyUnit` | G4 12500 with unit `Wh` → `evcc/grid/energy` 12.5; description rewritten to `kWh`, then to no unit → no energy topic, one warning | plan §10; MGCP TS Table 17 | **drop the unit check** |
| `evcc.TestGrid_Sign` | G2 −1500 → `power` −1500; G3 −3250 Wh → `returnenergy` 3.25 | `[MGCP-001]`; plan §6 | drop the magnitude; negate the power |
| `eebus.TestGrid_InvalidPublishesNothing` | valid, then `error` → no further publish of that key; the retained value per D1/D2; explicit `normal` → published again | `[MGCP-003]` | **drop the value-state check** |
| `eebus.TestGrid_ValueOnlyNotifyAfterError` | `error`, then a data item without `valueState` → **measured and reported first**, asserted afterwards | facts §1 (SPINE IG §3.3); §5 item 3 | read the state from the notify |
| `eebus.TestGrid_OtherUnitNotPublished` | power description with unit `VA` or none → per D4 | D4 | drop the unit check for non-energy |
| `eebus.TestGrid_DirectionProduce` | connection description `produce` → no power, no currents | `internal/measurement.go:64-77` | drop the direction check |
| `eebus.TestGrid_PartialPhases` | only phase a configured → `current_l1`, `voltage_l1`; no l2/l3 key, no 0 | MGCP TS §2.4.6.1 \*1 | pad to three phases |
| `eebus.TestGrid_NoMGCP` | box without a grid connection point; and a box whose guard entity is CEM without measurement → empty snapshot | §2 | publish zero values for an empty snapshot |
| `eebus.TestGrid_Disconnect` | values, `Unlink` → snapshot empty; relink → values again | `usecase.go:229-238`; `evcc: eebus_events.go:15-33` | drop the reset on the nil-entity event |
| `coordinator.TestGridGolden` | `topics.golden`: sections "grid" (all keys), "grid invalid", "grid disconnected" | plan §6 | remove one key |
| `coordinator.TestGridTopicsOnlyOnceReceived` | fake source with power only → exactly `grid/power` and `evcc/grid/power` | plan §6 | publish absent keys |
| `coordinator.TestGridEvictedWithTheBox` | box replaced → old `<box>/grid/*` and `<own>/evcc/grid/*` cleared | `discovery.go:189-198` | drop the evcc eviction |
| `coordinator.TestOwnTopicsIncludeGrid` | `ownTopics` contains every `evcc.GridKeys()` topic | `publish.go:196-215` | drop the loop |
| `hass.TestBoxGridEntities` | offered keys → sensor, class, unit, `state_class` (`measurement`; energies `total_increasing`), availability threshold 2; `connected` stays at 1; no offer → `connected` only | plan §6; S7 D1 | rewrite grid availability to 1 |
| `hass.TestDiscoveryGolden` | box document with grid entities | plan §6 | drop one entity |
| `coordinator.TestDiscoveryTopicsArePublished` (extended) | full fake grid → every grid `state_topic` was published | S7 spec §4 | stop publishing `frequency` |
| `evcc.TestDocsGridKeys` (extends `docs_test.go`) | the snippet's grid topics ⊆ `GridKeys()`; the "not published yet" sentence is gone | `docs/evcc.md:83-84` | — |
| `eebus.TestATC_Coverage` | the subtest names equal the 27 + 32 ids listed in the test | catalog §3, §4 | delete one row |

## 5. Not performable, not applicable

1. `ATC_MGCP_COM_PT_MAPolling_001`, `ATC_MPC_COM_PT_MAPolling_001`:
   **not applicable** — the library requests once and subscribes
   (`ma/mgcp/events.go:77-91`, `:118-125`); we declare no polling interval.
2. The 120 s bound of the notification and `PT` tests (HL-MGCP §6.7): a
   bound on the sender and the tester's clock; in process we assert arrival.
   Not performable as a property of the MA — missing: a tester.
3. Whether a data item sent without `valueState` after an `error` clears
   the stored state at the fake's server and at our client (the server
   update is partial, `features/server/measurement.go:118`; evcc sends nil
   for "normal", `server/eebus/gcp.go:168-173`): **unverified** — measured
   by `TestGrid_ValueOnlyNotifyAfterError` before anything is asserted.
4. The parameter-sheet declarations (supported scenarios and phases, when a
   change is notified; HL-MGCP §6.7, §6.13 notes \*2–\*4): not performable —
   missing: our filled sheet; the sheets were not read.
5. What a real control box offers (MGCP at all, entity type, units, value
   states, phases): not performable — missing: a box (facts U10). An
   official tester has not run against the bridge either.
6. A real Monitored Unit: none exists here; MPC is proven on the fake only.
7. Rendered Jinja and evcc reading the topics: as S7 (HA dev instance) and
   S12.
8. A running Home Assistant ignores an empty payload on a numeric sensor
   (`core: components/mqtt/sensor.py:310-311`, `:325-326`) and a running
   evcc ignores it too (`evcc: plugin/mqtt/client.go:503`): clearing a
   retained topic reaches new subscribers only. Read, not run.

Further findings: evcc's own tests run against mocks of the getter
interface (`meter/eebus_mgcp_test.go:24-38`) — no value state or unit is
exercised on the wire — and its meter hands the consumed energy on
unconverted (`meter/eebus.go:238-240`) although its interface is kWh
(`api/api.go:17`): evcc is no reference for the unit. The library's MA
announces scenarios 2–4 as mandatory (`ma/mgcp/usecase.go:36-59`); the
specification asks for one of them.

## 6. Owner decisions

- **D1 Raw box topic when its value turns invalid.** (a) leave the retained
  value, publish nothing; (b) clear the retained topic — **recommended**;
  a running Home Assistant keeps showing the last value either way (§5.8).
- **D2 `evcc/grid/*` when a value turns invalid or the box disconnects.**
  (a) leave the retained value (family: no `timeout`); (b) clear it — only
  a restarted evcc notices; (c) publish the literal `ErrNotAvailable`,
  which evcc reads as "not available" (`plugin/mqtt_handler.go:28`,
  `plugin/helper.go:30`) — a non-object payload on these topics —
  **recommended**.
- **D3 MPC values.** (a) read and tested in the adapter, no topic in S9,
  `evcc/grid/power_l1..3` never published — **recommended**; (b) own raw
  topics `<device>/mpc/*` with entities (layout change); (c) as the plan:
  a monitored unit's phase power as `evcc/grid/power_l1..3`.
- **D4 A value whose unit is not the specification's (W, A, V, Hz, pct;
  raw energies: Wh), or has none.** (a) not published, one warning —
  **recommended**; (b) published as sent.
- **D5 Phase values.** (a) the adapter reads item by item (value, state,
  unit, phase), so one invalid phase hides only itself — **recommended**;
  (b) the library's group getters: one invalid current or voltage hides
  all of that kind.
- **D6 Phase-to-phase voltages.** (a) new raw keys `voltage_l1_l2`,
  `voltage_l2_l3`, `voltage_l3_l1` with entities — **recommended**;
  (b) adapter only, no topic.
- **D7 A feed-in energy that arrives positive.** (a) `returnenergy` is the
  magnitude whatever the sign, one warning — **recommended**; (b) not
  published.
- **D8 A grid connection point on a trusted device that is not the box.**
  (a) only the box's is read, others are logged — **recommended**;
  (b) any device's, raw topics under its SKI.
- **D9 Limitation factor.** (a) published as sent (0…100), HA unit `%` —
  **recommended**; (b) as the plan: no unit.

## Owner decisions, 2026-12-21

All nine as recommended:

- **D1** (b): a raw box topic is cleared (empty retained payload) when its value turns invalid.
- **D2** (c): `evcc/grid/*` gets the literal payload `ErrNotAvailable` when a value turns invalid or the box disconnects. This is the one exception to the `{"val","ts","lc"}` format. Verified by the coordinating session: evcc checks the raw payload against `knownErrors` *before* the jq pipeline (`evcc f8b532c8a: plugin/mqtt_handler.go:28-30`, `plugin/helper.go:23-33`), so `jq: .val` never sees it.
- **D3** (a): MPC is read and tested in the adapter. No topic in S9, and `evcc/grid/power_l1..3` is dropped from the plan.
- **D4** (a): a value with a unit other than the specification's, or with none, is not published; one warning per key.
- **D5** (a): phase values are read item by item.
- **D6** (a): new raw keys `voltage_l1_l2`, `voltage_l2_l3`, `voltage_l3_l1`, each with an entity.
- **D7** (a): `evcc/grid/returnenergy` is the magnitude whatever the sign; a positive wire value logs one warning. The raw `grid/energy_feed_in` stays as sent (§2).
- **D8** (a): only the box's grid connection point is read; any other device's is logged.
- **D9** (a): the limitation factor is published as sent (0…100), HA unit `%`.
