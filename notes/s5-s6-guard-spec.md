# S5 + S6 — adapter, fake control box and guard spec (2026-12-21)

> **Specification notice.** The EEBus specifications cited here are
> © EEBus Initiative e.V. (Cologne), not included in this repository,
> obtainable from <https://www.eebus.org>. Statements about them are **our
> reading in our own words**; document short names and versions are those of
> `lpc-lpp-facts.md`.

For `impl` and `guard`. **No real eeBUS data exists.** Every shape and
expected value comes from (a) the specification, (b) the libraries at the
pinned tags, (c) evcc `f8b532c8a`, or (d) a session we run ourselves; a value
without a source is marked *not performable*. A red test whose expectation is
sourced here is a **finding to report**, not a reason to change it.

Citations: `eg:` eebus-go v0.8.0 · `sp:` SukramJ/spine-go v0.8.0-sukramj.1
(the tree `go.mod` builds; line numbers are this tree's, not upstream's) ·
`sh:` ship-go v0.7.0 · `ev:` evcc · `plan §`, `facts §`, `fork §`,
`catalog §` the notes beside this file.

## 1. Adapter `internal/eebus` (S5)

### Files and exported API

| File | Content |
| --- | --- |
| `service.go` (exists) | add `(*Service).Entity()` = `LocalDevice().EntityForType(model.EntityTypeTypeCEM)` (pattern `ev: server/eebus/test/controlbox.go:85`), `AddUseCase`, `LocalDevice()` (for `eebustest` only), `RegisterRemote(ski, ipv4 string)` = `RegisterRemoteService(shipapi.NewServiceIdentity(ski,"",""))` with `identity.IPv4` (`ev: server/eebus/eebus.go:517-521`). `Options.HeartbeatTimeout` replaces the constant (config `HEARTBEAT_TIMEOUT`) |
| `controller.go` | `type Controller`, `type ControllerOptions{Service *Service; Store *failsafe.Store; Preset failsafe.Values; ConsumptionNominalMax, ProductionNominalMax float64; ExitAfterDuration bool; StateInterval time.Duration; Now func() time.Time; Log *slog.Logger}`, `NewController(ControllerOptions) (*Controller, error)`, `Run(ctx) error`, `Step(now time.Time)`, `Status(cs.Kind) cs.Status`, `Machine() *cs.Machine`, `Box() BoxState`, `OnChange(func())`, `OnVerdict(func(VerdictRecord))`, `SetTestLimit(k, w, ttl) bool`, `ClearTestLimit(k)` (wrap the machine with `Now()`) |
| `events.go` | the one `api.EntityEventCallback` for both use cases |
| `pending.go` | capture of raw pending writes; pure `pendingLimit` |
| `limitreader.go` | tolerant reader `readLimit(entity, kind) (cs.Limit, error)` |
| `failsafe.go` | stating, taking over and persisting failsafe values |

`NewController`, in this order: `Store.Load()` → `failsafe.Resolve(Preset, w)`
→ `cs.New(cs.Config{…}, Now())` → `lpc.NewLPC(entity, cb)`, `lpp.NewLPP(entity, cb)`
(`eg: usecases/cs/lpc/usecase.go:43`, `cs/lpp/usecase.go:43`) → `AddUseCase`
each → `SetConsumptionNominalMax` **always** (C5; `eg: cs/lpc/public.go:364`),
`SetProductionNominalMax` always (`ev: hems/eebus/eebus.go:184`),
`SetFailsafeConsumptionActivePowerLimit(v, true)`,
`SetFailsafeProductionActivePowerLimit(*p, true)` if set,
`SetFailsafeDurationMinimum(d, true)` on both (`ev: …/eebus.go:170-203`; the
library starts all three at 0, `eg: cs/lpc/usecase.go:309-339`) → register the
capture callback (below). A `Store.Load` error is a start-up error.

### Events (`eg: usecases/cs/lpc/types.go:9-54`, `cs/lpp/types.go:9-54`)

| Event (LPC and LPP namesake) | Action |
| --- | --- |
| `DataUpdateHeartbeat` | `m.Heartbeat(Now())`; raised from the DeviceDiagnosis heartbeat notify (`eg: cs/lpc/events.go:35-38`). Both use cases raise it for one notify — harmless |
| `LimitWriteApprovalRequired` | approve/deny, below |
| `DataUpdateLimit` | `readLimit` → `m.LimitReceived(kind, l, Now())`; on reader error log, no call |
| `ConfigurationWriteApprovalRequired` | `PendingDeviceConfigurations()` oldest msgCounter first (`ev: hems/eebus/events.go:284-285`) → `cs.ConfigWrite` (a duration key without readable value = `0`, `ev: …:338-351`) → `m.ApproveConfig` → `ApproveOrDenyDeviceConfiguration(msg, v.Accept, v.Reason)` on **the interface that raised it** (both raise, both must answer, facts §3); `ClampDuration` → `SetFailsafeDurationMinimum(24h, true)` on both (`ev: …:304-309`) and take over as below |
| `DataUpdateFailsafeConsumptionActivePowerLimit`, `…ProductionActivePowerLimit`, `DataUpdateFailsafeDurationMinimum` | read the getter (`eg: cs/lpc/public.go:166`, `:215`; `cs/lpp/public.go:168`), drop invalid values (`ev: …/events.go:363-423`), merge into `failsafe.Written`, `Store.Save`, then `m.SetFailsafe(…)` with all three values in force (C3) |
| `UseCaseSupportUpdate` | `BoxState` only |

After every event and every `Step`: flush deactivations, then signal
`OnChange`. Callbacks run on a dispatcher goroutine fed by a 1-slot channel —
**never on the approval path** (10 s write timeout,
`sp: spine/feature_local.go:46`, `:198-205`).

### Approving a limit write

The upstream pending getter is insufficient: `PendingConsumptionLimits`
returns `LoadLimit` with absent fields defaulted to `Value 0`,
`IsActive false`, `Duration 0` (`eg: cs/lpc/public.go:121-137`), and the raw
message map is private (`eg: cs/lpc/usecase.go:23`). `cs.Limit.HasDuration`
(absent vs. explicit `0`, needed for F8) cannot be filled from it.

So the adapter registers a third write-approval callback on the LoadControl
server feature: `entity.FeatureOfTypeAndRole(LoadControl, Server).AddWriteApprovalCallback(capture)`
(`sp: api/feature.go:35`, `:56`). `capture` stores the `*spineapi.Message` by
`(ski, msgCounter)`, closes its ready channel and approves its own share with
`ApproveOrDenyWrite(msg, model.ErrorType{ErrorNumber: 0})` — it never denies.
All callbacks must approve, one denial ends the write
(`sp: spine/feature_local.go:215-263`); callbacks run as goroutines (`:183-185`),
so the event handler waits on the ready channel (≤ 2 s; then falls back to the
upstream pending value with `HasDuration = Duration > 0` and logs a warning —
design decision).

`pendingLimit(item, partial, deletesPeriod, stored)` (pure, table-tested):

| Field | Present in the item | Absent, partial write | Absent, full write |
| --- | --- | --- | --- |
| value | item (LPP: magnitude = −wire, so a positive wire value is negative = invalid) | stored | inactive: `0`; active: `NaN` → `cs` NACKs "invalid limit" |
| active | item | stored | `false` |
| duration | `HasDuration true`, `GetDuration()` | stored, unless the delete filter names `timePeriod` → none | none |

Rule source: only elements present are overwritten in a partial write (LPC TS
§3.4.1.4, facts §2); a full write replaces the list (`sp: spine/function_data.go:59-63`).
The `NaN` row is a design decision: a full transfer without value is outside
the specification (fork §3).

Verdict: `v := m.ApproveLimit(kind, l, Now())` →
`ApproveOrDenyConsumptionLimit(msg, v.Accept, v.Reason)` /
`ApproveOrDenyProductionLimit`. The library sends error number `0` or `7`
with the reason as description (`eg: cs/lpc/usecase.go:121-133`; LPC TS
§3.4.1.4: NACK = errorNumber 7).

A mutex `stateMu` is held around {`ApproveLimit` + `ApproveOrDeny…`} and
around the flush, so a statement cannot overwrite a limit just ACKed
(evcc's `publishMu`, `ev: hems/eebus/events.go:200-217`, `eebus.go:443-444`).

### Tolerant reader

`server.NewLoadControl(entity)` → `GetLimitDescriptionsForFilter` (filter of
`eg: cs/lpc/usecase.go:102-107`; LPP direction `Produce`, `cs/lpp/usecase.go:101-106`)
→ `GetLimitDataForId`. Upstream returns `ErrDataNotAvailable` whenever
`value` is nil (`eg: cs/lpc/public.go:39-42`). Ours: nil value and not active →
`{Active false, Value 0}`; nil value and active → error; else as upstream
`:44-55`, plus `HasDuration = TimePeriod != nil && EndTime != nil`. LPP value
negated. `Duration` is the library's **remaining wall-clock** time (facts §2).

### Stating deactivated limits

`for k, v := range m.TakeDeactivations()`: LPC
`SetConsumptionLimit(ucapi.LoadLimit{Value: v, IsChangeable: true})`, LPP
`SetProductionLimit(… Value: -v …)` — inactive, time period deleted
(`eg: cs/lpc/public.go:61-94`; `ev: hems/eebus/eebus.go:442-469`). On error
`m.RestoreDeactivation(k)`.

### Tick loop

`Step(now)` = `m.Tick(now)` + flush + signal. `Run`: `d, ok := m.NextDeadline(Now())`;
timer = `min(d − Now(), StateInterval)` (`StateInterval` alone if `!ok`);
select on timer, a wake channel written by every event, and `ctx`; then
`Step(Now())`. Tests call `Step` with a fake clock; one test uses `Run`. Deviation from
plan §3 ("coordinator owns the tick"): the loop lives here because the
statement must follow each tick; the coordinator starts it.

### Single box, GridGuard

One binding per server feature is the library's rule
(`sp: spine/binding_manager.go:58-64`); a write without binding gets
`ErrorNumberTypeBindingIsNecessaryForThisCommand` (`sp: spine/device_local.go:441-445`).
The adapter adds nothing. `GridGuard` and `CEM` are the accepted entity types
(`eg: cs/lpc/usecase.go:45-48`); with exactly one such entity carrying a
DeviceDiagnosis server the use case subscribes on connect
(`eg: cs/lpc/events.go:102-116`).

## 2. Fake control box `internal/eebus/eebustest`

Model: `ev: server/eebus/test/controlbox.go:49-93` — `api.NewConfiguration`
(category `GridConnectionHub`, device type `ElectricitySupplySystem`, one
`GridGuard` entity, heartbeat 60 s), `service.NewService`, `Setup`, then
`eg/lpc.NewLPC` + `eg/lpp.NewLPP` on the GridGuard entity; a per-instance
serial (`:64-65`).

**U9 — measured, answer no.** `MdnsProviderSelectionTestSetup` exists
(`sh: mdns/mdns.go:33`, `:335-338`) but needs `MdnsManager.SetMdnsProvider`
(`:809`), and `service.Service` keeps the manager in a private field with no
accessor (`eg: service/service.go:140`, `:155`). The hub dials only from mDNS
entries (`sh: hub/hub_mdns.go:85` is the sole caller of
`coordinateConnectionInitations`); `ServiceIdentity.IPv4` merely patches such
an entry (`:78-82`). **Real SHIP without mDNS: not performable — missing: a
public way to inject a provider or dial an address.**

Therefore two links:

| Link | How | Use |
| --- | --- | --- |
| `LinkPipe(bridge, box)` | after `Setup`, no `Start`: `a.LocalDevice().SetupRemoteDevice(skiB, w)` both ways (`sp: api/device.go:27`), each writer feeding the other side's returned reader in a goroutine per direction. Existing callers: `internal/eebus/spinefix_test.go`, `eg: integration_tests/helper_test.go:28`. `Unlink` = `RemoveRemoteDeviceConnection(ski)` (`sp: api/device.go:35`) | every test of §3; no sockets, no multicast |
| `LinkSHIP` | `Start` both, `RegisterRemoteService` both ways, free ports, real mDNS — as `ev: …/controlbox.go:37-47`, `cs_test.go:49-62`, `pairing_test.go:22-31` | one smoke test `TestSHIP_ConnectHeartbeat`, skipped unless `EEBUS_TEST_MDNS=1` (evcc skips its mDNS-racy test in CI, `ev: …/pairing_test.go:113`) |

That two back-to-back `DeviceLocal`s complete discovery over the pipe is
**unverified** — first task of S5 (`TestPipe_Discovers`); if it fails,
everything runs on `LinkSHIP`.

API: `New(t, Options{EntityType, Entities int, NoHeartbeat bool})`,
`Heartbeat(on bool)` (`eg: eg/lpc/public.go:242`, `:249`),
`WriteLimit(kind, Write) Result` — `Write{Value *float64; Active *bool; Duration *time.Duration; DeleteDuration DeleteForm}`
sent through `client.LoadControl.WriteLimitData(data, selectors, elements)`
(always partial, `eg: features/client/loadcontrol.go:65-121`);
`WriteFullList(kind, item)` through `Sender().Write` without filter
(`sp: api/sender.go:34`); `WriteFailsafeLimit`, `WriteFailsafeDuration`
(`eg: eg/lpc/public.go:134`, `:199`); `ReadLimit`, `ReadNominalMax`
(`:29`, `:271`), `HeartbeatSeen()` (`:258`). `Result` = error number +
description from the response callback (`eg: usecases/internal/loadcontrol.go:194-203`).
`type Clock` (manual). `var Shapes [17]Shape`.

`DeleteForm`: `DeleteEndTime` = elements `timePeriod{endTime}` — the form in
the specification's example (LPC TS §3.4.1.4); `DeleteTimePeriod` = elements
`timePeriod{}` — what eebus-go's own EG sends
(`eg: usecases/internal/loadcontrol.go:181-188`). Delete shapes run in both.

## 3. S5 tests (package `eebus_test`, pipe link, fake clock)

Common set-up `S`: bridge with `CONTRACTUAL…NOMINAL_MAX 11000`,
failsafe consumption `4200`, production nominal max `10000`, temp `DataDir`;
box linked; heartbeat on. The numbers are **our test data**; the
specification's `APCL_01…05` depend on a maker-declared range — *not
performable — missing: the declared [APCLmin, APCLmax] of the bridge*. The
invalid values are sourced: −1000 W (LPC), +1000 W (LPP) (HL-LPC §6.11.2;
catalog §2).

| Test | Stimulus → expected | Source | Bite |
| --- | --- | --- | --- |
| `TestPipe_Discovers` | link → both sides report the other's use case | (d) | — |
| `TestBox_ATC_LPC_COM_NT_CSConnection_001` | `NoHeartbeat`; write 6000 W active → error 7 "no preceding heartbeat", state `init`; heartbeat on; same write → 0, `OnChange`, state `limited`, stored and effective 6000 | catalog §1; plan §4 verdicts; `eg: cs/lpc/usecase.go:128-131` | drop the `Heartbeat` call |
| `TestBox_ValuelessFullListDeactivation_Releases` | from `limited`: `WriteFullList({limitId, isLimitActive:false})` → 0; stored inactive, value 0; `unlimited_controlled` | fork §3 | **read with upstream `ConsumptionLimit()`** → stays `limited` |
| `TestBox_LimitShapes_LPC`, `_LPP` | table below | HL-LPC §6.11.3, §6.11.4; LPC TS §3.4.1.4 | make `pendingLimit` ignore `stored`; skip `HasDuration` |
| `TestBox_ATC_LPC_COM_PT_CSConnection_003` (also `…CSTransition1_001`), LPP namesake | `init`, heartbeat, write −1000 W active (LPP +1000) → 7 "invalid limit"; state `unlimited_controlled`; stored unchanged | catalog §1/§2; `ev: hems/eebus/events.go:191-198` | pass the wire sign to `cs` unchanged for LPP |
| `TestBox_GridGuardOnly_Heartbeat` | box with one GridGuard entity → `Status(LPC).Heartbeat` non-zero within 10 s | `ev: server/eebus/test/gridguard_test.go:14-53` | `Options.EntityType` = a type outside `eg: cs/lpc/usecase.go:45-48` |
| `TestBox_TwoGuardEntities_HeartbeatAfterBinding` | `Entities: 2` → heartbeat only after the LoadControl binding | `eg: cs/lpc/events.go:119-141` | — |
| `TestBox_ATC_LPC_COM_PT_CSUnlCntrl_002`, LPP namesake | `ReadNominalMax` = 11000 (10000), no error | catalog §1; C5 | skip `SetConsumptionNominalMax` |
| `TestBox_SecondBoxCannotBind` | box 2 linked while box 1 is; its write → `ErrorNumberTypeBindingIsNecessaryForThisCommand`, no verdict recorded, stored unchanged; after `Unlink(box1)` + relink of box 2 its write → 0 | `sp: spine/binding_manager.go:58-64`, `spine/device_local.go:195-201`, `:441-445` | — (library rule; the test pins it) |
| `TestBox_ATC_LPC_COM_PT_CSInit_003`, LPP namesake | controlled; write failsafe limit 3000 and duration 3 h → 0; new `Controller` on the same `DataDir`: `Status.Failsafe` 3000, `Duration` 3 h, box reads the same | catalog §1; C3 | skip `Store.Load` |
| `TestBox_ATC_LPC_COM_PT_CSConnection_005` | duration 25 h → 7; box then reads 24 h | catalog §1; `ev: …/events.go:301-309` | drop the clamp |
| `TestBox_ATC_LPC_COM_PT_CSTransition5_001` | `limited`; heartbeat off; clock +120 s; `Step` → `failsafe`, effective 4200; box reads the limit inactive, no duration | catalog §1; plan T4 | skip the flush |
| `TestBox_ATC_LPC_COM_PT_CSHeartbeat_001` | `HeartbeatSeen()` true | catalog §1 | — (library) |
| `TestBox_ApprovalWithinDeadline` | write → result within 2 s wall time | facts §2 | block the verdict → no result in 2 s (library answers after 10 s, `sp: feature_local.go:198-205`) |
| `TestRun_FiresAtDeadline` | real clock, `StateInterval` 1 h, test limit with a 50 ms TTL → `OnChange` and the limit gone within 1 s. The 120 s rules through `Run`: *not performable in a unit test — missing: an injectable `cs.HeartbeatTimeout`* (covered in `cs`, S4) | `cs.NextDeadline` (`internal/cs/cs.go:383`) | ignore `NextDeadline` in `Run` |

### The 17 shapes

Source of the list: HL-LPC V1.0.2 §6.11.4 (Table 11, `MSG_01…17`); duration
value 60 s and "delete": §6.11.3. HL-LPP is taken as identical (catalog §2).
The specification states no per-shape result; the prediction is the partial
rule applied to a baseline `(V0, A0, D0)`. `V1` = 6000.

| MSG | carries | predicted stored (value, active, duration) |
| --- | --- | --- |
| 01 | V | V1, A0, D0 |
| 02 | on | V0, true, D0 |
| 03 | off | V0, false, D0 |
| 04 | del | V0, A0, none |
| 05 | D | V0, A0, 60 s |
| 06 / 07 | V + on / off | V1, true / false, D0 |
| 08 / 09 | V + del / D | V1, A0, none / 60 s |
| 10 / 11 | on + del / D | V0, true, none / 60 s |
| 12 / 13 | off + del / D | V0, false, none / 60 s |
| 14 / 15 | V + on + del / D | V1, true, none / 60 s |
| 16 / 17 | V + off + del / D | V1, false, none / 60 s |

Each shape runs from two baselines — `B1 = (4200, true, 300 s)`,
`B2 = (4200, false, none)` — and every delete shape in both `DeleteForm`s.
Assert: result 0; the tolerant reader and `Status.Stored` equal the
prediction (durations: within 2 s below the stated value, wall clock);
state `limited` iff predicted active. MSG_04 sends a key-only item
(`WriteLimitData` refuses empty data, `eg: …/loadcontrol.go:70-72`); whether
the library applies it and raises `DataUpdateLimit` is **measured here, not
known**.

## 4. S6 contract and guards

The coordinator consumes, and nothing else of `internal/eebus`:

```go
type Source interface {
    SKI() string
    Status(cs.Kind) cs.Status          // at the controller's clock
    Box() eebus.BoxState               // Connected, SKI, UseCases
    OnChange(func())                   // coalesced; re-read Status
    OnVerdict(func(eebus.VerdictRecord)) // Kind, At, Verdict, Limit — for the log
    SetTestLimit(k cs.Kind, w float64, ttl time.Duration) bool
    ClearTestLimit(cs.Kind)
    Run(ctx context.Context) error
}
```

Topic layout: plan §5/§6 and the coordinating session — not designed here.

| Guard | Set-up → expected | Bite |
| --- | --- | --- |
| Topic golden | fake `Source` stepping through the five states of plan §5 → recorded publishes equal `testdata/topics.golden` | change one topic function |
| Docs contract | every `topic:` of the `docs/evcc.md` blocks is published by the profile; no `timeout`; each `jq: .val` (pattern `go-keba2mqtt: internal/evcc/docs_test.go:25`) | rename a key in the docs |
| `TestEvccTopicsExistBeforePairing` | coordinator started, **no box linked** → the three `evcc/hems/*` topics retained with the `init` row of plan §5 | publish only on `Box().Connected` |
| `TestFakeBoxToTopics` | pipe-linked box, limit 6000 → `maxconsumptionpower` 6000, `limit` true | drop `OnChange` |
| `TestGuardWill_RealBroker` | broker from `EEBUS_E2E_MOSQUITTO`, skipped unless `EEBUS_E2E_REQUIRE=1` — the scheme of `go-mqtt: e2e/e2e_test.go:36-51`, `:124-141`, image pinned as `go-mqtt: Makefile:160-164`. The test re-executes its own binary as a child that starts main + guard connections, publishes the unlimited row and prints `ready`; parent sends SIGKILL, then reads retained `maxconsumptionpower` = failsafe value, `limit` = true | remove the Will → value stays `0` (plan §5) |

Unverified for S6, read before writing: go-mqtt's connection API and that
several clients with their own `Will` (`go-mqtt: options.go:261`) run in one
process; how soon mosquitto publishes a Will after SIGKILL — the test waits
up to 1.5 × keep-alive + 5 s.

## 5. Open, ranked

1. **Pipe link unproven** (§2). Blocks the test design; fallback `LinkSHIP`.
2. **Third approval callback**: that three approvals work and waiting on the
   capture never exceeds the 10 s budget — `TestBox_ApprovalWithinDeadline`.
3. **Delete forms and MSG_04** in the library's merge (§3) — a red result is
   a conformance finding against the box-facing behaviour.
4. **`APCL` range undeclared** — owner input if the catalog's value tests
   (`CSConnection_006/_007`) are to use specification values.
5. Clamp of the failsafe duration: persisted like a box-written value —
   design decision, no source.
6. Wall-clock durations inside spine vs. the injected clock: duration expiry
   is tested in `cs` only; `TestRun_FiresAtDeadline` is partial.
7. U10 (what a real box sends) is untouched by all of the above.

## 6. Owner decisions, 2026-12-21

- **Link:** the pipe link (§2) carries every acceptance test; `LinkSHIP` with
  real mDNS is one smoke test behind `EEBUS_TEST_MDNS=1` (run locally and in
  S12, not in CI). If `TestPipe_Discovers` fails, stop and report — no silent
  fallback.
- **APCL range:** the bridge declares 0 … `CONTRACTUAL_CONSUMPTION_NOMINAL_MAX`
  for LPC and 0 … `PRODUCTION_NOMINAL_MAX` for LPP. `CSConnection_006/_007`
  test these bounds. Where eebus-go v0.8.0 offers no way to state the range,
  that is reported as *not performable — missing: library API*, not built
  around.
- **Clamped failsafe duration:** the 24 h actually in force is persisted, like
  a value the box wrote (§5 item 5 closed).

## 7. Findings of the implementation and owner decisions, 2026-12-21

Measured in the S5 tests (pipe link, eebus-go v0.8.0, spine-go fork
v0.8.0-sukramj.1); library lines as read by the implementer.

1. **Value-less writes raise no `DataUpdateLimit`** (eebus-go
   `features/internal/loadcontrol.go:44-52`): a deactivation without a value
   would never reach `cs`. The adapter adds `limitWatcher` (`events.go`), a
   local SPINE handler that re-reads the limit after a remote LimitListData
   write with a value-less item. **Owner: keep.** Bite: drop the subscription
   → `TestBox_ValuelessFullListDeactivation_Releases` stays `limited`.
2. **The box keeps the old `timePeriod` after the bridge states a
   deactivation**: the notify after `SetConsumptionLimit` carries only the
   partial filter, the delete filter is dropped (spine-go
   `feature_local.go:372-378`, `function_data_cmd.go:46-53`). The box reads
   the limit inactive with its old remaining duration; evcc behaves the same.
   **Owner: accept, as evcc.** The duration check in
   `CSTransition5_001` is a marked finding (`EEBUS_TEST_FINDINGS=1`).
3. **Data race in spine-go's notify path**: an unfiltered notify/reply stores
   the received object, which is also handed to the async event handlers
   (`function_data.go:59-63`, `feature_local.go:839-856`). Caught by `-race`
   on the box side in `CSConnection_005` and `CSTransition5_001`; both skip
   under `-race` unless `EEBUS_TEST_FINDINGS=1`. Whether the bridge side can
   hit it after a full-list write of the box is **unverified**. **Owner:
   accept the skip.**
4. **Heartbeat within 10 s not testable**: the box notifies every 58 s and
   `cs` counts notifies only; `GridGuardOnly` and `TwoGuardEntities` assert
   the heartbeat subscription instead (and GridGuardOnly one notify reaching
   the machine). In operation the first heartbeat may arrive up to 58 s after
   connect, as with evcc. **Owner: adopt.**
5. The EG side never records its own bindings (`HasBinding()` false); tests
   check bindings in the bridge's BindingManager.

`CSConnection_006/_007` were first called not performable for lack of a
limit-constraints setter. That was wrong: the ids compare the stated limit
with the value sent (`s11-guard-spec.md` F-e); S11 has the tests.
