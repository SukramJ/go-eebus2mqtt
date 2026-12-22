# LPC / LPP / MGCP / MPC, heartbeat, failsafe, pairing — fact note

> **Specification notice.** The EEBus specifications cited in this note are
> © EEBus Initiative e.V. (Cologne). They are not included in this repository
> and can be obtained from <https://www.eebus.org>. Statements about them are
> **our reading in our own words**, not the specification text; only passages
> in quotation marks next to a document, version and section or requirement
> id are verbatim. Requirement ids in square brackets (`[LPC-911]`) are the
> specifications' own.

Read on 2026-12-21 for the plan (`2026-12-21-plan.md`). Every row names its
source; what was not read from a source is in the last section, in the word
**unverified**. A second read on the same day checked the rows against the
EEBus specifications the owner placed in the untracked `spec/` directory:
rows now carry the specification source beside the evcc or library source,
and a row where the two disagree is marked **CONFLICT** with both readings
and a verdict (list in §9).

Sources and how they are cited:

| Short | What | State |
| --- | --- | --- |
| `eebus-go:` | `github.com/enbility/eebus-go` | tag `v0.8.0` = `986d623` (2026-11-30) |
| `spine-go:` | `github.com/enbility/spine-go` | tag `v0.8.0` = `726b2fa` (2026-11-30) |
| `ship-go:` | `github.com/enbility/ship-go` | tag `v0.7.0` = `53143f9` (2026-11-30) |
| `evcc:` | `/Users/markus/Documents/GitHub/evcc` | HEAD `f8b532c8a` (2026-12-20) |
| `supervisor:` | `/Users/markus/Documents/GitHub/supervisor` | HEAD `e56442fa7` (2026-12-21) |
| `ATC` | the test list of the EEBUS Tester, <https://eebustester.com/eebus-tester-tests/>, fetched 2026-12-21; one-line summaries only, extracted per tab into `atc_catalog.tsv` (scratchpad of the planning session; slice 11 regenerates it into `testdata/`) | — |

Specifications, read from `spec/` (text extracted with `pdftotext -layout`
into the session scratchpad; page and line numbers are not cited, sections
and requirement ids are):

| Short | Document | Version |
| --- | --- | --- |
| `LPC TS` | EEBus UC Technical Specification — Limitation of Power Consumption | V1.0.0, 2022-10-14 |
| `LPP TS` | EEBus UC Technical Specification — Limitation of Power Production | V1.0.0, 2022-12-22 |
| `MGCP TS` | EEBus UC Technical Specification — Monitoring of Grid Connection Point | V1.0.0, 2022-12-22 |
| `MPC TS` | EEBus UC Technical Specification — Monitoring of Power Consumption | V1.0.0, 2022-12-22 |
| `LPC IG` | EEBus UC Implementation Guide — Limitation of Power Consumption | V1.1.0, 2026-07-16 |
| `LPP IG` | EEBus UC Implementation Guide — Limitation of Power Production | V1.0.0, 2026-07-16 |
| `UC IG` | EEBus UC Implementation Guide — General Guidelines | V1.0.0, 2026-07-16 |
| `SPINE IG` | EEBus SPINE Implementation Guide — Protocol and Resource Guidelines | V1.0.0, 2026-07-16 |
| `SHIP IG` | EEBus SHIP Implementation Guide — Transport and Connectivity | V1.0.0, 2026-07-16 |
| `SPINE` | EEBus SPINE Technical Specification — Protocol Specification | V1.3.0 |
| `SRIP` | EEBus Technical Specification — SHIP Requirements for Installation Process | V1.1.0, 2025-10-10 |
| `SPS` | EEBus SHIP Pairing Service Technical Specification | V1.0.0, 2025-12-03 |
| `HL-LPC`, `HL-LPP`, `HL-MGCP`, `HL-MPC` | EEBus Test Specifications (High-Level) of the four use cases | V1.0.2, 2026-07-17 |

How much of each was read: LPC TS chapters 2 and 3 as far as they concern
the Controllable System; LPC IG whole; LPP TS/IG by comparison with LPC (the
normalised texts differ in sign and wording in the parts compared — the IG
comparison was not carried to the end); HL-LPC chapters 5, 6 and 8; HL-LPP by
comparison of the CS test sections; MGCP TS and MPC TS chapter 2 and the unit
tables; HL-MGCP/HL-MPC the test lists and status tables; SRIP chapters 1–3
and both annexes; SPS chapter 4; SPINE IG §2.3, §2.6, §2.7, §3.3; SHIP IG
chapter 2; UC IG §2.2; SPINE V1.3.0 §7.3.1, §7.3.6, §7.4.1 and the response
delay rules. The SHIP specification itself, the SPINE resource specification
and the VDE FNN documents were **not** read (the last are not in `spec/`).

The library clones are in the planning session's scratchpad
(`…/scratchpad/src/enbility_*`); line numbers are those of the tags. evcc
builds against forks of eebus-go and spine-go (`evcc: go.mod:267-269`), whose
difference to the tags is `fork-diff-facts.md`; nothing in this note depends
on the fork except where it says so.

The state machine the plan mirrors is evcc's. The specification read
confirmed it in every transition checked; the differences are the six
CONFLICT rows of §9.

## 1. Roles and what the library announces

| Fact | Source | Consequence for us |
| --- | --- | --- |
| CS LPC accepts as its counterpart the actor `EnergyGuard` on a remote entity of type `GridGuard` or `CEM` | `eebus-go: usecases/cs/lpc/usecase.go:44-48` | a control box exposing LPC on a `GridGuard` entity is matched; evcc guards that with `TestControlBoxGridGuardHeartbeat` (`evcc: server/eebus/test/gridguard_test.go:14-53`) — we take the same test. Spec: the Energy Guard's entity types are CEM and GridGuard (LPC TS §3.2.1.1.1); a control box should use GridGuard, an energy manager uses CEM (LPC IG §3.2) |
| CS LPC announces use case `limitationOfPowerConsumption` version `1.0.0`, scenarios 1–4 all mandatory, scenario 3 with a `DeviceDiagnosis` server feature | `eebus-go: usecases/cs/lpc/usecase.go:49-81` | nothing to configure; the heartbeat server is part of the use case. Spec: for the CS, scenarios 1–3 are mandatory and scenario 4 (nominal max) is recommended (LPC TS Table 2) — the library announcing 4 as mandatory is stricter than the specification, see the nominal-max row |
| Local server features created by CS LPC: `LoadControl` (limit description + limit data, limit data writable), `DeviceConfiguration` (key/value data writable), `DeviceDiagnosis` (heartbeat), `ElectricalConnection` (characteristics) | `eebus-go: usecases/cs/lpc/usecase.go:229-365` | — |
| Initial local limit: value `0`, `isLimitChangeable true`, `isLimitActive false`; initial failsafe limit `0` W, initial failsafe duration `0` | `eebus-go: usecases/cs/lpc/usecase.go:264-276`, `:309-339` | the bridge must set failsafe limit and duration right after construction, as evcc does (`evcc: hems/eebus/eebus.go:168-203`) |
| With local device type `EnergyManagementSystem` (or none) the nominal-max characteristic is `contractualConsumptionNominalMax`, otherwise `powerConsumptionNominalMax`; LPP alike with `contractualProductionNominalMax` | `eebus-go: usecases/cs/lpc/public.go:391-404`, `usecases/cs/lpp/public.go:395-403` | device type `EnergyManagementSystem` in `NewConfiguration`, as evcc (`evcc: server/eebus/eebus.go:210-218`); Spec: the contractual value is for a CS on a CEM only, the device value for any other CS (LPC TS §2.6.4.1 `[LPC-041]`, `[LPC-042]`); for a CEM `ATC_LPC_COM_PT_CSUnlCntrl_002` is mandatory and `_003` is not run (HL-LPC §6.13 note 4) |
| `SetConsumptionNominalMax` writes the characteristic the use case created; evcc calls it only when the configured value is > 0, and calls `SetProductionNominalMax` always | `eebus-go: usecases/cs/lpc/public.go:364-389`; `evcc: hems/eebus/eebus.go:170-189`. The use case creates the characteristic **without a value** (`eebus-go: usecases/cs/lpc/usecase.go:340-362`) | **CONFLICT C5** (§9): with evcc's condition an unset value leaves the characteristic empty, while the test `ATC_LPC_COM_PT_CSUnlCntrl_002` expects a CEM to offer it with a value (HL-LPC §8.2.5). Ours: `CONTRACTUAL_CONSUMPTION_NOMINAL_MAX` is required > 0 and always stated |
| MA MGCP accepts the actor `GridConnectionPoint` on a remote entity of type `CEM` or `GridConnectionPointOfPremises` | `eebus-go: usecases/ma/mgcp/usecase.go:25-29` | grid data arrives only if the box exposes such an entity; a box with only a `GridGuard` entity gives none. Spec: GCP entity types are CEM and GridConnectionPointOfPremises (MGCP TS §3.2.2.1.1); see "Direction of MGCP" below |
| MA MPC accepts the actor `MonitoredUnit` on entity types Compressor, ElectricalImmersionHeater, EVSE, HeatPumpAppliance, Inverter, SmartEnergyAppliance, SubMeterElectricity | `eebus-go: usecases/ma/mpc/usecase.go:25-34` | a control box is none of these: MPC will normally stay empty; it is registered because the owner chose it, at no cost. Spec: the same seven entity types (MPC TS §3.2.2.1.1) |
| MGCP getters: `PowerLimitationFactor`, `Power`, `EnergyFeedIn`, `EnergyConsumed`, `CurrentPerPhase`, `VoltagePerPhase`, `Frequency`; **no per-phase power**. MPC has `PowerPerPhase` | `eebus-go: usecases/ma/mgcp/public.go:21,62,99,138,178,199,221`; `usecases/ma/mpc/public.go:55` | `evcc/grid/power_l1..3` can only come from MPC; from a box they are normally absent and are then not published (never derived from U·I). Spec: MGCP has seven scenarios — limitation factor, total power, feed-in energy, consumed energy, phase currents, voltages, frequency — and none for power per phase (MGCP TS Table 1); MPC's power scenario includes the phases (MPC TS Table 1 and Table 2) |
| MGCP `Power`: positive = consumption, negative = production; `EnergyFeedIn` is documented as "negative values are used for production", `EnergyConsumed` positive | `eebus-go: usecases/ma/mgcp/public.go:52-58`, `:90-93`, `:128-131` | `Power` has evcc's grid sign as is; `returnenergy` is the magnitude. Spec: passive sign convention for total power, both energies and the phase currents — positive is consumption, negative is production (MGCP TS §2.6.1 `[MGCP-001]`); voltages carry no direction (`[MGCP-002]`). Library and specification agree |
| The energy getters return the raw scaled number of the measurement; the description's `unit` is not read | `eebus-go: usecases/ma/mgcp/public.go:138-164` | the adapter reads the unit from the measurement description and converts; without a unit the energy is not published. Spec (resolves U7): the unit of both energies is `Wh`, power `W`, current `A`, voltage `V`, frequency `Hz`, limitation factor `pct`; a missing `scale` means 0 (MGCP TS chapter 3, the measurement description tables; MPC TS likewise). So Wh → kWh for evcc; any other unit is not published and logged |
| A measurement whose `valueState` is set and not `normal` yields `ErrDataInvalid` | `eebus-go: usecases/ma/mgcp/public.go:159-162` | publish nothing for that value. Spec: a value whose state is "out of range" or "error" shall be ignored by the MA (MGCP TS §2.6.2 `[MGCP-003]`); the `NT` tests of HL-MGCP send exactly that. With partial notifications a stored "error" state stays in force until a "normal" one arrives (SPINE IG §3.3) — the library merges, so the stored state is what the getter sees; one `ma` test covers a value-only notify after an error state |
| eebus-go v0.8.0 also ships the other sides: `usecases/eg/lpc`, `eg/lpp` (Energy Guard) and `usecases/gcp/mgcp` (grid connection point server) | directory listing of the tag | the in-process fake control box needs no second library |
| **Direction of MGCP (spec only).** The CS should let the Energy Guard see the actual consumption; where the CS is a CEM this is done with MGCP, the **CS acting as Grid Connection Point and the Energy Guard as Monitoring Appliance** (our reading of LPC TS §2.2 and §2.7.2; MPC is the alternative for a CS that is a single device, §2.7.3) | LPC TS V1.0.0 §2.2, §2.7.2, §2.7.3. evcc implements this direction too: `evcc: server/eebus/gcp.go:51-104` (own entity of type `GridConnectionPointOfPremises`, `usecases/gcp/mgcp`), fed from its grid meter (`evcc: cmd/setup.go:1073-1100`) — besides its MA MGCP meter | a control box is therefore most likely an MGCP **client** that wants grid data from us, not a source. The plan's "grid meter from the box" may stay empty on site; whether the bridge should serve MGCP from MQTT data is owner decision R1 (plan, "Changes from spec reading"). What a real box does: U10 |

## 2. Limit writes

| Fact | Source | Consequence for us |
| --- | --- | --- |
| A remote write needs a binding of the remote feature to the local server feature, else `write denied due to missing binding` | `spine-go: spine/device_local.go:439-441` | a box whose binding request failed cannot limit us — see `fork-diff-facts.md` §4. Spec: the client shall bind before it writes (LPC TS §3.3.3) |
| A local server feature accepts one remote binding; a second one fails with "the server feature already has a binding". Bindings and subscriptions of a remote device are removed when it disconnects | `spine-go: spine/binding_manager.go:58-64`; `spine/device_local.go:187-199`. Spec: "Only one binding partner is allowed to write the data specified in this Scenario." (LPC TS V1.0.0 §3.4.1.1); with SPINE 1.4 at most one binding per feature (LPC IG §3.5); a server may deny a further binding (SPINE V1.3.0 §7.3.1) | exactly one Energy Guard can limit us at a time. A rehearsal controlbox that is still **connected** blocks the real box's binding: remove its trust and stop it before the appointment (plan §11). Whether a binding survives a short disconnect of the box is the library's choice (removed), not the specification's (should be kept, SPINE V1.3.0 §7.3.1) — the box has to bind again after every reconnect, which the pre-scenario requires anyway (LPC TS §3.3) |
| Entity layout: the client and server features of the use case belong to the same entity; with several Energy Guard entities on one device the CS delays its heartbeat subscription until the LoadControl and DeviceConfiguration bindings came from one entity | LPC IG V1.1.0 §3.3, §3.8; `eebus-go: usecases/cs/lpc/events.go:69-142` (the "KEO workaround" of §4 is this rule) | supports plan D6 (one entity) |
| A write to the limit of the use case raises `LimitWriteApprovalRequired`; a write that does not touch this use case's limit id is approved by the use case itself | `eebus-go: usecases/cs/lpc/usecase.go:139-180` | LPC and LPP share the `LoadControl` feature; each approves the other's writes |
| With more than one approval callback on a feature, every callback must approve before the write is applied; one denial ends it | `spine-go: spine/feature_local.go:215-250` | both use cases must answer every write; evcc answers each on its own interface (`evcc: hems/eebus/events.go:38-46`, `:87-95`) |
| A write not approved within the write timeout is answered with the error "write not approved in time by application"; the timeout is `defaultMaxResponseDelay` = 10 s | `spine-go: spine/feature_local.go:46`, `:198-205`; `spine/feature_remote.go:14` | the approval path must never block on MQTT or the web UI. Spec: the default maximum response delay is 10 s (SPINE V1.3.0, rules on "maximum response delay"; SPINE IG §2.6.1 note) |
| Denial is sent as result error number `7` with the reason as description; approval as `0` | `eebus-go: usecases/cs/lpc/usecase.go:121-133`. Spec: a NACK is a result with error number 7 (LPC TS §3.4.1.4); an ACK states that the CS **will follow** the limit, not that it received it (LPC IG §2.4); ACK when the write is valid and applicable, even if nothing changes, NACK otherwise (LPC IG §2.16) | the verdict is a promise on behalf of whatever enforces the limit — for us evcc, which the bridge cannot see. Owner decision R2 |
| `PendingConsumptionLimits` reports a pending write with missing fields defaulted (`Value 0`, `IsActive false`, `Duration 0`) | `eebus-go: usecases/cs/lpc/public.go:97-142` | decide on the pending write, store on the following `DataUpdateLimit` (evcc: `events.go:186-187`) |
| After an applied write the use case raises `DataUpdateLimit` | `spine-go: spine/feature_local.go:872-905`; `eebus-go: usecases/cs/lpc/events.go:40-56`, `:145-157` | — |
| A remote write **without** partial/delete filter replaces the stored list ("just set the data"); with a filter it is merged | `spine-go: spine/function_data.go:55-80` | a full-list write that omits `value` leaves the stored limit without a value. Spec: partial writes are mandatory for the limit list and the key/value list (LPC TS §3.2.2.2 Table 21) and only the elements present are overwritten (§3.4.1.4); in a **full** transfer the mandatory elements — number and scale of a value among them — shall be present, in a partial one an absent element means "unchanged" (SPINE IG §3.3). A full-list write without value is thus outside the specification; a partial write without value is regular (HL-LPC §6.11.4 lists such message shapes) — see `fork-diff-facts.md` §3 |
| `ConsumptionLimit()` returns `ErrDataNotAvailable` when the stored limit has no `value`, whatever `isLimitActive` says | `eebus-go: usecases/cs/lpc/public.go:39-42`; LPP `usecases/cs/lpp/public.go:25ff` | with the upstream reader a value-less deactivation is invisible; our own reader handles it (`fork-diff-facts.md` §2) |
| A limit's `timePeriod.endTime` sent as a relative duration is converted to an absolute time on receipt and returned as the **remaining** duration on every read; an elapsed one reads as `0` | `spine-go: model/commondatatypes_additions.go:36-47`, `:50-72`, `:87-98` | `LoadLimit.Duration` is remaining time; the state machine restarts its clock on every received limit (evcc: `hems/eebus/events.go:124-135`). Spec: the duration is optional and runs from receipt, also while the limit is deactivated (LPC TS §2.6.1.1 `[LPC-004]`); at 0 the CS deactivates the limit and may remove the duration (`[LPC-007]`) |
| A limit read with a set end time and remaining duration `0` is reported inactive | `eebus-go: usecases/cs/lpc/public.go:47-55`. Spec: an activation written with duration 0 is to be accepted and the limit deactivated — no NACK for that reason (LPC IG §2.2) | library and specification agree on the read side; the verdict side needs its own `cs` test (the pending write reports a missing duration as `0` too, row above, so the adapter must tell "absent" from "0" before it calls `cs`) |
| `SetConsumptionLimit` writes value, active and changeable flags, deletes the time period and notifies subscribers | `eebus-go: usecases/cs/lpc/public.go:61-94` | how the CS states "my limit is no longer active" to the box (evcc: `hems/eebus/eebus.go:440-469`) |
| LPP limits are negative watts on the wire; evcc rejects a positive one and reports positive watts to its consumers | `evcc: hems/eebus/events.go:174-178`, `:227-228`; `hems/eebus/eebus.go:570-577`. Spec: the production limit is ≤ 0 (LPP TS §2.8.1 `[LPP-001]`), a limit > 0 W shall be rejected (LPP TS §2.2); the failsafe production limit and the nominal max are ≥ 0 (`[LPP-010]`). LPC: limit ≥ 0 (`[LPC-001]`), < 0 W rejected (LPC TS §2.2), failsafe limit and nominal max ≥ 0 (`[LPC-010]`) | MQTT carries the feed-in limit as positive watts. Note the asymmetry: the LPP limit is negative, the LPP **failsafe** limit is positive |
| evcc stores a consumption limit above the nominal max as sent | `evcc: hems/eebus/events.go:163-164` | mirrored. Spec (resolves U3): the limit may exceed what the CS can consume; the CS may alter it only if it is too large to be stored (LPC TS §2.2); `ATC_LPC_COM_PT_CSConnection_006` and `_007` expect the stated limit to equal the value sent (HL-LPC §8.2.2). The tester page's "adjusts value" meant no more. evcc and specification agree |

## 3. Failsafe values (device configuration)

| Fact | Source | Consequence for us |
| --- | --- | --- |
| `SetFailsafeDurationMinimum` refuses values outside 2 h … 24 h | `eebus-go: usecases/cs/lpc/public.go:250-253` | config validation uses the same range; default 2 h as evcc (`evcc: hems/eebus/eebus.go:112-114`). Spec: preconfigured, 2 h … 24 h (LPC TS §2.6.2.1 `[LPC-022/1]`, §3.2.2.2 Table 25); the failsafe limit is preconfigured as well (`[LPC-021/1]`) and used whenever the Energy Guard never changed it or the data was lost (`[LPC-903]`) |
| The failsafe duration is one key for LPC and LPP (added once); LPC and LPP both ask for approval of a write to it | `eebus-go: usecases/cs/lpc/usecase.go:296-307`, `:201-227` | one stored duration; both interfaces must be answered (evcc: `events.go:263-340`). Spec: one data point shared by LPC and LPP (LPC TS §2.7.1); with both use cases a write to it is accepted if **either** state machine permits it and rejected if neither does (LPC IG §2.9) — evcc's `configsControlled` does exactly that |
| evcc denies a configuration write unless the heartbeat is present and the Energy Guard controls the use case; denies a negative failsafe limit; denies a duration outside 2 h … 24 h and, for one above 24 h, sets its own value to 24 h | `evcc: hems/eebus/events.go:271-321`, `:353-361` | mirrored 1:1; `ATC_LPC_COM_PT_CSConnection_002/_004/_005/_008`, `CSFS_003`. Spec: in init, failsafe and unlimited/autonomous only a heartbeat followed by a limit write opens the door for other writes; before that they are NACKed (LPC TS §2.2 `[LPC-003/2]`; LPC IG §2.11); values < 0 are NACKed (LPC IG §3.6), out-of-range ones too (§3.1); the CS shall support writes to both failsafe values (§2.15); above its maximum the CS may reject and then sets its own maximum (LPC TS `[LPC-022/4]`, `[LPC-022/5]`). evcc and specification agree |
| evcc takes over an accepted failsafe limit / duration on the `DataUpdateFailsafe…` events | `evcc: hems/eebus/events.go:363-423` | **CONFLICT C3** (§9). evcc: the values the box wrote replace the configured ones until restart (memory only). Spec (resolves U4): "The Controllable System SHOULD store changed values of this Scenario persistently." (LPC TS V1.0.0 §2.6.2.1); `ATC_LPC_COM_PT_CSInit_003` (recommended) reads them back after a reboot; once the Energy Guard changed a value it should no longer be user-configurable, or only with a clear warning (LPC TS §2.6.2.1). Ours: persist both values in `DATA_DIR`; a persisted value wins over the config value, visibly, with a reset on the pairing page |
| evcc states a configured failsafe consumption limit only when > 0, and warns otherwise that failsafe does not limit | `evcc: hems/eebus/eebus.go:175-181` | we make the limit mandatory (> 0): the value is also what evcc gets when the bridge dies |
| evcc's `fnn-eebus` template marks both failsafe powers as required and renders the keys `contractualconsumptionnominalmax`, `failsafeconsumptionactivepowerlimit`, `productionnominalmax`, `failsafeproductionactivepowerlimit`, `failsafedurationminimum` | `evcc: templates/definition/hems/fnn-eebus.yaml:22-25`, `:41-44`, `:78-85` | our config keys carry the same names in the family's spelling |

## 4. Heartbeat

| Fact | Source | Consequence for us |
| --- | --- | --- |
| On connect, CS LPC subscribes to the `DeviceDiagnosis` server of the one compatible remote entity and requests the heartbeat; with several candidates it subscribes to the entity that binds to the local `LoadControl` server ("KEO workaround") | `eebus-go: usecases/cs/lpc/events.go:69-142` | nothing to do; the fake box must cover both shapes |
| A heartbeat notify raises `DataUpdateHeartbeat` | `eebus-go: usecases/cs/lpc/events.go:35-38`; `usecases/internal/heartbeat.go:10-22` | the state machine's only heartbeat input |
| `IsHeartbeatWithinDuration()` checks 2 minutes | `eebus-go: usecases/cs/lpc/public.go:317-323` | same 120 s as evcc's own timer (`evcc: hems/eebus/eebus.go:148`). Spec: failsafe when no heartbeat arrived for 120 s since the last one (LPC TS §2.2 `[LPC-911]`, `[LPC-912]`); every heartbeat starts its own 120 s (LPC IG §2.3) |
| The local heartbeat is sent at once and then every `timeout − 2 s` (for a timeout > 2 s) | `spine-go: spine/heartbeat_manager.go:119-150` | evcc configures 4 s for device and CS entity, i.e. a heartbeat every 2 s (`evcc: server/eebus/eebus.go:216`, `:298-300`). Spec (resolves U5): both sides send a heartbeat at least every 60 s (LPC TS §2.6.3.1 `[LPC-005]`, `[LPC-006]`) and the stated heartbeat timeout is at most 60 s (§3.2.2.2.4); `ATC_LPC_COM_PT_CSHeartbeat_001`. 4 s is inside the rule; `HEARTBEAT_TIMEOUT` is validated ≤ 60 s. The receiver need not check the counter or the stated timeout (LPC IG §3.7) |
| The heartbeat notify reaches only subscribers | `spine-go: spine/heartbeat_manager.go:131-146` (via `SetData`) | a box whose subscription request was rejected gets no heartbeat from us — `fork-diff-facts.md` §4 |

## 5. evcc's state machine (the one we mirror) against the specification

One state per use case (LPC, LPP), a shared heartbeat
(`evcc: hems/eebus/types.go:5-31`). "Controlled" below is evcc's `StatusNormal`,
which covers the specification's "limited" and "unlimited/controlled". The
specification column is our reading of LPC TS V1.0.0 §2.2/§2.3 and LPC IG
V1.1.0 chapter 2; LPP TS V1.0.0 uses the same numbers with `LPP`.

| Fact (evcc) | evcc source | Specification (our reading) | Verdict |
| --- | --- | --- | --- |
| Start: both use cases enter `init` and the failsafe limits apply; a heartbeat received before the first run counts | `eebus.go:280-290` | after a restart the CS is in init and limited by the failsafe limit (`[LPC-901/1]`); the stated limit is inactive in every state but limited (§2.3.2 `[LPC-009/1]`, `[LPC-009/2]`); `CSInit_001/_002` | agree |
| A disconnect changes nothing in the state machine; `init` is entered at start only | `eebus.go:215-221`, `:286-288` | a connection loss shall not put the state machine back to init; init follows only a (re)start of the CS (LPC IG §2.17) | agree. For us: a restart of the bridge process **is** a restart (→ init); a SHIP reconnect is not |
| Heartbeat timeout 120 s; when it is missing the "heartbeat returned" and "heartbeat since" marks are cleared | `eebus.go:148`, `:272-278` | `[LPC-911]`, `[LPC-912]`; LPC IG §2.3 | agree |
| `init` or failsafe → controlled: a heartbeat and a limit write of **this** use case received after the first heartbeat since it was last missing | `eebus.go:319-346`, `:519-523`; `types.go:14-15` | in init, failsafe and unlimited/autonomous a limit write is evaluated only if it follows a heartbeat within 60 s (LPC TS §2.2, the rule stated after `[LPC-913]`; LPC IG §2.11, §2.14); accepted and active → limited (`[LPC-904]`, `[LPC-919]`), accepted and inactive → unlimited/controlled (`[LPC-905]`, `[LPC-920]`) | agree |
| `init` → autonomous: 120 s after entering `init` without that | `eebus.go:66-68`, `:326-329` | permitted, not required (`[LPC-906]` is a MAY); `CSTransition3_001/_002` accept both | agree |
| controlled → failsafe: heartbeat missing; the failsafe limit applies and the stored limit is marked deactivated (and stated so to the box) | `eebus.go:310-317`, `:425-438`, `:440-469` | `[LPC-911]`, `[LPC-912]`; stated limit inactive in failsafe (`[LPC-009/2]`); `CSTransition5_001`, `7_001` | agree on the rule; timing is **CONFLICT C4** |
| The loop runs every `interval` (10 s) and at once on a limit write; the failsafe transition is taken on a loop run | `eebus.go:115`, `:246-263`, `:501-509` | failsafe is due when 120 s have passed since the last heartbeat; `CSTransition5_001` expects the state within 120 s of the interruption (HL-LPC §8.2.12) | **CONFLICT C4** (§9): with a 10 s loop the transition can come up to 10 s late. Ours: the state machine reports its next deadline and the coordinator wakes it then |
| failsafe → autonomous: 120 s after the heartbeat **returned** without a limit write | `eebus.go:292-294`, `:330-333` | permitted (`[LPC-921]`, a MAY); the CS may also stay (LPC IG §2.3); `CSTransition10_002` accepts both | agree |
| failsafe without heartbeat: stays, with no upper bound — the failsafe duration minimum is stated to the box but never used as a timer | `eebus.go:330-331`; `failsafeDuration` is only assigned and stated (`eebus.go:42`, `:154`, `:196-202`; `events.go:409`, `:422`); test `TestRun_FailsafeStaysOnMissingHeartbeat` (`eebus_test.go:123`) | the CS shall stay in failsafe for at least the failsafe duration minimum (LPC TS §2.1); after that: "The Controllable System MAY leave the "failsafe state" after expiry of the Failsafe Duration Minimum (see [LPC-022]) and switch into "unlimited/autonomous" state ([LPC-922])." (LPC TS V1.0.0 §2.2). `CSFS_002` and `CSTransition10_001` accept either outcome. The overview table of LPC TS §2.2 (Table 1) describes the expired case as not limited | agree — **U2 resolved: leaving is permitted, not required.** Plan D4 (stay by default, leave behind a switch) is inside the specification with either setting |
| autonomous → controlled: heartbeat and a following limit write; a missing heartbeat in autonomous is no failsafe cause | `eebus.go:354-362`; `types.go:11` | `[LPC-916]`, `[LPC-918]`–`[LPC-920]`; failsafe is entered from limited and unlimited/controlled only (`[LPC-911]`, `[LPC-912]`) | agree |
| In controlled: an active limit applies; an inactive one releases; a duration > 0 that elapsed releases and the limit is stated deactivated; a limit without duration does not expire | `eebus.go:367-388` (LPC), `:390-416` (LPP) | `[LPC-908]`, `[LPC-909]`, `[LPC-007]`; `CSTransition4_001`, `6_001`, `6_002` | agree |
| A limit write is evaluated while controlled, whatever the heartbeat's age | `eebus.go:525-530` | `CSLimited_002`: accepted 90 s after the last heartbeat | agree |
| Outside controlled a limit write is evaluated only within **65 s** after a heartbeat (once one was seen); otherwise it is denied "no preceding heartbeat" | `eebus.go:70-72` (`60*time.Second + 5*time.Second`), `:532-536`; `events.go:200-217` | the window is **60 s** (LPC TS §2.2; LPC IG §2.11); a write outside it is NACKed without evaluation and the state is kept (LPC IG §2.14); `CSFS_001` and `NT_CSUnlAuto_001` probe it at 90 s | **CONFLICT C1** (§9): 5 s more than the specification. Ours: keep 65 s |
| An invalid limit (negative for LPC, positive for LPP, NaN/Inf) is denied; if it would have been evaluated it still counts as "written" for leaving `init`/failsafe | `events.go:191-198`, `:225-240`; `eebus.go:511-517` | a limit that is not accepted in init, failsafe or unlimited/autonomous leads to unlimited/controlled (`[LPC-902]`, `[LPC-916]`, `[LPC-918]`; note in LPC TS §3.4.1.4); `CSConnection_003`, `CSTransition1_001`, `8_001`, `11_001`. In limited and unlimited/controlled a rejected write keeps the state (`[LPC-907/1]`, `[LPC-907/2]`; `NT_CSLimited_001`, `NT_CSUnlCntrl_001`) | agree |
| An active LPP limit is denied while no production nominal max is configured; a deactivating one is accepted | `events.go:229-231` | the reasons for which a CS on a CEM may reject a valid production limit are legal or regulatory ones and producers it cannot control (LPP TS §2.2); a missing configuration value is not among them. On the other hand an ACK promises that the limit will be followed (LPC IG §2.4), and NACK is the answer when a write cannot be applied (LPC IG §2.16; the LPP IG matched the LPC IG in the parts compared) | **CONFLICT C6** (§9). Ours: keep the NACK, and warn at start-up when LPP is on without `PRODUCTION_NOMINAL_MAX` |
| What evcc reports: consumption limit = `nil` before the first run or connect, `0` when no limit applies, else the failsafe limit in `init`/failsafe or the box's limit; curtailed percent = `min(int(limit / productionNominalMax · 100), 100)`, `100` without an active limit, `nil` without a nominal max | `eebus.go:561-632` | "The CS SHALL NOT consume more than the according nominal maximum value." (LPC TS V1.0.0 §2.2); `CSUnlAuto_002` (optional) compares the real consumption with the nominal max in unlimited/autonomous. With an energy manager the limit concerns the controllable loads' sum under §14a EnWG, not the whole building (LPC IG §4.1); for production it is the net feed-in of the plant (LPP IG §4.1.3) | **CONFLICT C2** (§9): evcc reports "no limit" (`0`) when unlimited, not the nominal max. Ours: keep `0` |

What the tester page's summaries seemed to ask beyond evcc, and what the test
specification says (our reading of HL-LPC V1.0.2 §8.2):

| Test | Summary on the tester page | Test specification | Open? |
| --- | --- | --- | --- |
| `ATC_LPC_COM_PT_CSTransition10_001` | "CS changes state after Failsafe Duration expiry." | unlimited/autonomous or still failsafe | no — evcc's "stays" passes |
| `ATC_LPC_COM_PT_CSFS_002` | "CS stays in failsafe for minimum duration." | as above | no |
| `ATC_LPC_COM_PT_CSConnection_006` | "CS accepts APCL > max and adjusts value." | the stated limit equals the value sent | no — evcc stores as sent |
| `ATC_LPC_COM_PT_CSUnlAuto_002` | "CS limits consumption to nominal max (APCL deactivated)." | real consumption ≤ nominal max; stated limit inactive | CONFLICT C2; the test is optional |
| `ATC_LPC_COM_PT_CSInit_003` | "CS stores FCAPL and Failsafe Duration Minimum" | values written by the box survive a reboot (recommended) | CONFLICT C3; we persist |

## 6. SHIP: identity, trust, pairing, discovery

| Fact | Source | Consequence for us |
| --- | --- | --- |
| `NewConfiguration(vendor, brand, model, serial, categories, deviceType, entityTypes, port, certificate, heartbeatTimeout, pairingConfig, ringBufferPersistence)` | `eebus-go: api/configuration.go:123-136` | upstream v0.8.0 already has the pairing-service parameters; evcc's call compiles against it (`evcc: server/eebus/eebus.go:210-218`) |
| evcc: port default 4712; category `EnergyManagementSystem`; device type `EnergyManagementSystem`; entity type `CEM`; mDNS provider "all" (avahi if available, else Go zeroconf); `SetInterfaces` from config | `evcc: server/eebus/eebus.go:185-187`, `:210-229`; `ship-go: mdns/mdns.go:27-33` | same defaults. Spec: an energy manager uses entity type CEM (LPC IG §3.2, §4.1). mDNS TXT record: `brand` and `model` shall be set, `type` and `serial` should, and the device category `cat` shall be set — category 2 is the energy management system, 1 the grid-connection-point hub, i.e. the control box (SRIP §2.2 `[SRIP-220/15]`–`[SRIP-220/23]`). ship-go v0.7.0 writes `brand`, `model`, `type`, `register`, and `serial`/`cat` when set (`ship-go: mdns/mdns.go:719-732`) — so `DEVICE_BRAND`, `DEVICE_MODEL` and the category must never be empty. IPv4 by DHCP first, link-local as fallback (SRIP §2.1 `[SRIP-210/1]`–`[SRIP-210/4]`); the node announces itself as long as a further connection is possible (SRIP §2.3 `[SRIP-230/1]`) |
| SHIP id format (spec only): newly manufactured devices shall use the form `i:<IANA enterprise number>_u:<unique id>`; other forms have to be tolerated by peers | SRIP V1.1.0 §2.2 `[SRIP-220/5]`–`[SRIP-220/9]`. Which form eebus-go/evcc generate was not read: **unverified** | the project has no IANA enterprise number; the SHIP id stays a generated, persisted string. A box that insists on the new form is a commissioning risk we cannot test (plan §12) |
| The SKI is the certificate's Subject Key Identifier, hex | `evcc: server/eebus/certificate.go:62-77` | a new certificate is a new SKI; certificate and key are persisted and never regenerated silently |
| `cert.CreateCertificate(ou, o, c, cn)` creates a self-signed ECDSA P-256 certificate | `ship-go: cert/cert.go:27-36` | used once, on first start |
| A stored certificate with an SKI the stricter validation rejects makes `Setup` fail with `ErrInvalidSKI`; evcc tells §14a users not to regenerate on the production system because the new SKI must be accepted by the metering point operator, "this can take weeks" | `evcc: server/eebus/eebus.go:251-268` | start-up must fail loudly with the same advice, never regenerate |
| Trust by SKI: `RegisterRemoteService(identity)`; an optional IPv4 address in the identity is used for the connection besides mDNS | `eebus-go: api/api.go:82`; `evcc: server/eebus/eebus.go:516-522`; `ship-go: hub/hub_mdns.go:77-79` | `REMOTE_SKI` (+ optional `REMOTE_IP`) |
| A pairing request from an unknown SKI stays pending when `UserIsAbleToApproveOrCancelPairingRequests(true)` is set; it shows up as `ServicePairingDetailUpdate` with state `ConnectionStateReceivedPairingRequest`; registering the identity approves a handshake pending trust; `CancelPairing` denies | `eebus-go: api/api.go:94-103`, `:170`; `ship-go: api/connectionstate.go:15`; `evcc: server/eebus/eebus.go:247-249`, `:677-697`, `:720-721` | the web UI's "accept pending request" is `RegisterRemoteService` + persist. Spec: trust given by the user before the connection is accepted ("pre-trust") is the preferred way; "auto accept" should not be implemented (SRIP §2.4, §2.5) and "devices SHALL NOT use "auto accept" at any time." (SHIP IG V1.0.0 §2.3), which includes never announcing `register=true`. Supports plan D9 and the S8 guard "unknown SKI stays pending" |
| SHIP Pairing Service: `NewPairingConfig(PairingModeListener, secret)` with a 16-byte secret, plus a `RingBufferPersistence` (load/save of replay-protection digests); the callbacks `ServiceAutoTrusted`, `ServiceAutoTrustFailed`, `ServiceAutoTrustRemoved`; `ServiceUpdated` delivers the identity learned in the handshake, which must be persisted and re-registered on start | `ship-go: api/pairing_config.go:8-21`, `api/shippairing.go:198ff`, `:301`; `hub/hub_pairing.go:683-690`; `eebus-go: api/api.go:165`, `:177-184`; `evcc: server/eebus/pairing.go:17-79`, `server/eebus/eebus.go:345-355`, `:662-738` | trust store = `{identities, ring buffer, secret}` in the data directory. Spec: a control unit of the metering point operator shall implement the Pairing Service role "devZ" (it announces the pairing request), and a consumer node implementing LPC or LPP shall implement "devA" (it listens for and evaluates the request) (SRIP §2.5); ship-go names the roles the same way — listener = devA (`ship-go: api/shippairing.go:62-65`). The box's administrator needs our SHIP id, our certificate fingerprint and our secret (SPS §4.1); after accepting one request devA stops processing further ones, and resumes on its own only after 15 minutes without message exchange with the paired box (SPS §4.2, §4.3). The listener therefore is **required**, not optional, for a device that claims the installation-process specification — `PAIRING_SERVICE` stays `true` by default |
| `QRCodeText()`: without pairing secret the standard form `SHIP;SKI:…;ID:…;…ENDSHIP;`, with a secret the pairing-service form (contains `SPSEC:`) | `ship-go: hub/hub_pairing.go:662-702`; `evcc: server/eebus/test/pairing_test.go:144-145` | the pairing page renders this text as QR. Spec: the QR text shall contain SHIP id and SKI, the SKI in groups of four; with the Pairing Service the fingerprint (`FPH256`) and the secret (`SPSEC`) shall be present; a QR code that carries the secret should not be easy to get at — not on the housing, only for the installer (SRIP §3.1 `[SRIP-310/4]`, `[SRIP-310/9]`, `[SRIP-310/15/2]`, `[SRIP-310/16]`; SPS §4.1 note 3). ship-go writes `BRAND`, `TYPE`, `MODEL`, `SERIAL`, `CAT`, `FPH256`, `SPSEC` (`ship-go: hub/hub_pairing.go:709-738`); the optional `NOMINALPOWER` key of SRIP §3.1 is not written. For us: the pairing page shows the QR with the secret only behind the web UI's login/ingress and says so |
| evcc's own pairing-service test is skipped in CI as flaky ("SHIP mDNS/pairing races, see evcc #31617 and ship-go #89") | `evcc: server/eebus/test/pairing_test.go:113` | the pairing-service path is the least proven one; manual SKI exchange is the primary path on site |
| evcc's in-process tests find the peer through real mDNS (the fake box only registers the SKI) | `evcc: server/eebus/test/controlbox.go:37-47`; `cs_test.go:49` | our harness first tries without multicast (U9) |
| andig/controlbox: MIT, Go, built on **upstream** eebus-go v0.8.0 / ship-go v0.7.0 / spine-go v0.8.0, actors EG LPC, EG LPP, MA MPC, MA MGCP, `SetAutoAccept(true)`, heartbeat timeout 10 s, usage `controlbox <port>`, a Vite front end on :7081, no Dockerfile | <https://github.com/andig/controlbox> (`go.mod:6-8`, `controlbox.go:144-170`, `main.go:20-52`, README), read 2026-12-21 | the E2E slice builds its own image from a pinned commit; it monitors **us** (MPC/MGCP client), it is no source of grid data |

## 7. evcc as the consumer (`hems: type: custom`, `relay`, MQTT plugin)

| Fact | Source | Consequence for us |
| --- | --- | --- |
| `custom` keys: `maxconsumptionpower` (float getter), `curtailedpercent` (int getter), `productionnominalmax`, `interval` (default 10 s); at least one getter; `curtailedpercent` needs `productionnominalmax` ≠ 0 | `evcc: hems/custom/custom.go:45-80` | the YAML in `docs/evcc.md` |
| `maxconsumptionpower`: W, `0` = no limit, negative = error | `custom.go:130-139`, `:180-188` | — |
| `curtailedpercent`: allowed feed-in in percent, 0…100, `100` = not curtailed; the int getter truncates a float | `custom.go:155-170`; `evcc: plugin/getter.go:42-54` | publish an integer |
| The first read happens synchronously in the constructor; an error fails the HEMS configuration (`failed configuring hems`) | `custom.go:92-95`; `evcc: cmd/setup.go:890-892`, `cmd/root.go:392-394` | every topic evcc reads must be retained and present before the box is ever paired |
| On a failed read the previous limit is kept | `custom.go:123-133`, `:148-158` | an error can never make evcc safe: the **value** must change when the bridge dies |
| MQTT getter without `timeout`: the last received payload is returned for ever, an error only before the first message; with `timeout`: `ErrOutdated` once the last message is older | `evcc: plugin/mqtt.go:36`, `:111-132`; `util/monitor.go:78-117` | no `timeout` in the snippet (the family publishes on change); staleness is handled by a Last Will that rewrites the value (plan §5) |
| `relay` keys: `limit` (bool getter), `maxpower` (mandatory, > 0), `passthrough`, `interval`; the bool is parsed with `cast.ToBoolE` | `evcc: hems/relay/relay.go:39-91`; `plugin/getter.go:58-70` | the relay fallback carries no watt value: evcc dims to its own `maxpower` |
| The HEMS limit reaches the circuits (`limit > 0` lowers the circuit's maximum) and the dim decision | `evcc: core/circuit/circuit.go:237`; `core/site_circuits.go:162-190` | — |
| A `custom` meter takes `power`, `energy`, `returnenergy`, `currents`, `voltages`, `powers` | `evcc: meter/meter.go:23`, `:66`, `:163-165` | the grid part of the snippet, in go-mtec2mqtt's layout (`go-mtec2mqtt: docs/evcc.md`) |
| evcc documents: every limitation request is logged, the log can be downloaded as CSV, and the operator "muss das Protokoll mindestens zwei Jahre aufbewahren" | <https://docs.evcc.io/de/external-limit>, fetched 2026-12-21 | the limitation log with CSV export; retention default 2 years (the legal basis of the two years is U8) |

## 8. Home Assistant add-on: ingress on the host network

| Fact | Source | Consequence for us |
| --- | --- | --- |
| For an app with `host_network`, the Supervisor takes the hassio network's gateway as the app's address, and the ingress proxy connects to `http://<that address>:<ingress_port>/` | `supervisor: supervisor/docker/app.py:191-194`; `supervisor/api/ingress.py:125-127` | ingress works with `host_network: true` if the web UI listens where the gateway address reaches it |
| The gateway is the second address of `172.30.32.0/23` | `supervisor: supervisor/docker/network.py:183-185`; `supervisor/const.py:71` | bind the web UI to `172.30.32.1:<port>` in the add-on, not to `0.0.0.0` (which would expose it on the LAN without ingress authentication) |
| `ingress_port: 0` lets the Supervisor pick a port | `supervisor: supervisor/apps/app.py:1196-1203`; `supervisor/apps/validate.py:294-311` | a fixed port is simpler on the host network; a port clash is a start-up error to report |
| With `panel_admin: true` the Ingress proxy itself refuses users who are no administrators | `supervisor: supervisor/api/ingress.py:191` at `4774881` | nothing to check in the daemon; whether older Supervisor versions do the same was not read |
| The watchdog restarts an app that ended, also after a clean exit, but only while the user has it switched on | `supervisor: supervisor/apps/app.py:2231-2255` at `4774881` | DOCS ask for it; a certificate import ends the daemon and relies on it |
| `backup_exclude` patterns are matched against the full path on the host | `supervisor: supervisor/apps/app.py:1818-1835` at `4774881` | `*/trace/*` keeps the trace out; the rest of `/data` is in the backup |

## 9. CONFLICT rows — specification against evcc, with verdict

Every difference found between the specification read and the evcc behaviour
the plan mirrors. "Verdict" is the planning model's; C2 and C5 touch what the
owner configures and are repeated in the plan's "Changes from spec reading".

| # | Topic | Specification (our reading) | evcc | Verdict for the bridge |
| --- | --- | --- | --- | --- |
| C1 | Window for a limit write after a heartbeat in init, failsafe, unlimited/autonomous | 60 s; later writes are NACKed unevaluated (LPC TS §2.2; LPC IG §2.11, §2.14) | 65 s (`hems/eebus/eebus.go:70-72`) | **Keep 65 s.** Heartbeat and write are time-stamped on receipt in two paths; a box that writes at the end of its 60 s must not be turned away by our jitter, and a wrongly rejected write leaves the house in failsafe while a wrongly accepted one only obeys the box. The tests probe at 90 s. Deliberate, documented, one constant |
| C2 | Consumption while no limit is in force | never above the nominal max (LPC TS §2.2, sentence quoted in §5); `CSUnlAuto_002` (optional) | reports `0` = no limit | **Keep `0`.** Publishing the contractual maximum as `maxconsumptionpower` would make evcc treat the site as dimmed for ever (`core/site_circuits.go:162-190`, §7). The contractual maximum is the grid connection's and is kept by the fuse and by evcc's own circuit limits; `docs/evcc.md` says so. Catalog row `open`, with this reason |
| C3 | Failsafe values written by the box, across a restart | should be stored persistently (LPC TS §2.6.2.1, quoted in §3); test `CSInit_003` recommended | memory only | **Persist** (S3/S5): `DATA_DIR/failsafe.json`, written on the `DataUpdateFailsafe…` events, loaded before the use cases are set up; the persisted value wins over the config value and the web UI shows which is in force |
| C4 | Moment of the failsafe transition | 120 s after the last heartbeat; `CSTransition5_001` expects it within 120 s of the interruption | on the next loop run, up to 10 s later | **Deadline-driven** (S4/S6): `cs` returns the next instant at which a timer rule can fire; the coordinator wakes it then, the tick remains as a safety net |
| C5 | Contractual consumption nominal max | recommended scenario for the CS; for a CEM the test `CSUnlCntrl_002` is mandatory and wants a value | stated only if configured > 0; otherwise the characteristic has no value | **Required > 0** (S3). Changes a config default the owner saw as optional |
| C6 | Active production limit without a configured production nominal max | not one of the permitted rejection reasons (LPP TS §2.2) | NACK | **Keep the NACK**: without the nominal max the bridge cannot give evcc a `curtailedpercent`, so an ACK would promise what nothing enforces (LPC IG §2.4). Start-up warning; the LPP catalog rows run with the value set |

No conflict, but evcc is stricter or looser than it must be — recorded so
that nobody "fixes" it: the heartbeat interval (2 s against "at least every
60 s"); staying in failsafe without bound (permitted); denying a failsafe
duration above 24 h and setting 24 h (one of the two permitted answers).

## Unverified

Resolved by the specification read: **U1** (requirement ids, §5), **U2**
(leaving failsafe after the duration is permitted, not required, §5), **U3**
(§2 last row, §5), **U4** (§3, C3), **U5** (§4), **U7** (§1).

| # | Statement | Why it is still open |
| --- | --- | --- |
| U6 | Any statement of the VDE FNN notes (control box behaviour, single HEMS counterpart, SKI hand-over through the metering point operator, the installer's tool) | the FNN documents are not in `spec/`. What the EEBus side says about "one counterpart": only one binding partner may write the LPC data (§2), and several energy managers for one managed device are advised against (UC IG §2.2) |
| U8 | The legal source of the two-year retention of the limitation log | not an EEBus matter; LPC IG §4.1.5 only says that ACK/NACK serve as proof and that an energy manager whose ACK rests on something other than its devices' ACKs must log that basis |
| U9 | Whether a ship-go hub can be started with an in-memory mDNS provider through eebus-go's public API (`MdnsProviderSelectionTestSetup` exists at `ship-go: mdns/mdns.go:33`, `:335-338`, `:807-809`; a way to reach `SetMdnsProvider` from `service.NewService` was not looked for) | library question, first task of S5 |
| U10 | What a real control box does: whether it offers a `GridConnectionPoint` entity at all (the specification suggests it is the MGCP client, §1), whether it reads MGCP from us, what it does on reconnect (early bind/subscribe), whether it sends full-list writes without value | vendor unknown; no specification can answer it |
| U11 | Whether a failing HEMS configuration stops evcc or only disables the HEMS (`cmd/root.go:392-394` wraps the error; the handling after that was not read) | evcc code not read further |
| U12 | Price and availability of the EEBUS Tester and of the installer's tool | the test page states neither |
| U13 | The LPP TS and LPP IG beyond the parts compared with their LPC counterparts; the SHIP specification itself (auto accept, hello phase, access methods); the SPINE resource specification; the test specifications behind the tester page's `SHIP_…`/`SPINE_…` ids | not read, or not in `spec/` |
| U14 | The form of the SHIP id eebus-go generates, and whether a box rejects an id that is not in the form of SRIP §2.2 | library not read for it; box unknown |
| U15 | Whether evcc offers anything on MQTT from which the bridge could tell that evcc is alive and reading the limit topics | needed for owner decision R2 (plan); evcc's MQTT publisher was not read |
