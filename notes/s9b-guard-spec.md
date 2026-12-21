# S9b guard specification — serve MGCP to the box (2026-12-21)

> **Specification notice.** The EEBus specifications this note refers to are
> © EEBus Initiative e.V. (Cologne). They are not included in this repository
> and can be obtained from <https://www.eebus.org>. Statements about them are
> **our reading in our own words**; only passages in quotation marks next to a
> document, version and section or requirement id are verbatim.

Slice: `feat(gcp): serve MGCP to the box` (plan §14 R1 and the owner's answer
under it). The bridge takes the actor *Grid Connection Point* of MGCP, the box
reads; the values come from a grid meter on MQTT. S9 is the other direction
and stays as built.

Read at: eebus-go v0.8.0 (`usecases/gcp/mgcp`, `usecases/usecase`,
`usecases/internal`, `features/server`, `cs/lpc`), spine-go
v0.8.0-sukramj.1 (the `replace` of `go.mod:33`), go-mqtt v1.9.1, go-hamqtt
v0.45.0, evcc f8b532c8a, go-mtec2mqtt 118eb31 (`docs/evcc.md` only), this
branch at 5763ff7, and from the untracked `spec/`: `MGCP TS` V1.0.0 (§2.3,
§2.4 Table 1, §2.6, §3.1.8, §3.2.2, §3.3.3–3.3.5, §3.4.2.3–.4), `HL-MGCP`
V1.0.2 (chapters 5, 6 and 7), `LPC TS` V1.0.0 (§2.2, §2.4 Figure 4 text,
§2.7.2, §2.7.3), `LPC IG` V1.1.0 (§3.4; a search for MGCP and MPC finds
nothing else there). Not read: the MGCP parameter sheet (`.xlsx`), the forks
evcc builds against (`evcc: go.mod:267-269`), `script/run.sh` and
`addon/config.yaml`. Short names as in `lpc-lpp-facts.md`. No device data
exists: every fixture value is one we choose. "Not performable — missing: X"
marks a gap; nothing is filled by convention. Decisions are numbered E1–E11
(S9 used D1–D9).

## 1. Why, and what the sources fix

| Fact | Source |
| --- | --- |
| The Energy Guard should monitor the consumption and "The Controllable System SHOULD provide its actual power consumption." A CS on a CEM does that with MGCP, as the actor Grid Connection Point; the Energy Guard is the Monitoring Appliance | LPC TS V1.0.0 §2.2 (quote), §2.7.2 |
| The example constellation has the CEM pass the grid connection point's values on to the control box; how it does that is declared out of scope | LPC TS §2.4, text under Figure 4 |
| LPC IG says nothing about MGCP beyond the abbreviation list | LPC IG V1.1.0, full-text search |
| Scenarios of the Grid Connection Point: 2 (total power), 3 (feed-in energy), 4 (consumed energy) mandatory; 5 (phase currents) recommended; 1 (PV limitation factor), 6 (voltages), 7 (frequency) optional | MGCP TS Table 1 |
| Permitted entity types of the actor: `CEM` and `GridConnectionPointOfPremises`. On a CEM the actor is a surrogate that copies the values of the real grid connection point | MGCP TS §3.2.2.1.1 and its note |
| Units and scopes of the server: `W`/`acPowerTotal`, `Wh`/`gridFeedIn`, `Wh`/`gridConsumption`, `A`/`acCurrent`, `V`/`acVoltage`, `Hz`/`acFrequency`; factor `pct`, 0…100; `positiveEnergyDirection` fixed to `consume` | MGCP TS Tables 23, 25, 28; §3.4.2.4 |
| Per data item: `value.number` mandatory, `scale` optional, `timestamp` optional, `valueSource` one of measured / calculated / empirical, `valueState` recommended; only the newest value | MGCP TS Table 27 |
| A value that is not available: "Otherwise, the whole list entry SHALL be omitted or the Element valueState SHALL be set to "error"." | MGCP TS V1.0.0 §3.1.8.1, [Measurement value rules] |
| The server sets `valueState` whenever it is not `normal`; absent means normal | MGCP TS §3.1.8.1, [Value state rules]; §2.6.2 `[MGCP-003]` |
| Load convention: power, both energies and the phase currents positive for consumption, negative for production; voltages without direction | MGCP TS §2.6.1 `[MGCP-001]`, `[MGCP-002]` |
| The feed-in energy counts fed-in energy only, the consumed energy consumed energy only; the tests expect the feed-in energy negative and the consumed energy positive in both energy directions | MGCP TS §2.4.3.1 `[MGCP-007]`, §2.4.4.1 `[MGCP-008]`; HL-MGCP §7.2.4, §7.2.5 |
| The server supports subscriptions and notifies a change of its data; partial notifies are supported | MGCP TS §3.3.4, §3.4.2.3 |
| "A server SHOULD NOT add or remove Entities and Features used within this Use Case during runtime in the detailed discovery." | MGCP TS V1.0.0 §3.1.8.3 |
| No rule says how often the grid connection point updates. The test specification asks for a change to be on the wire within 120 s and calls that best practice | HL-MGCP §6.7; §7.2.1 note \*1 |

## 2. Seam

| What | Where today | S9b |
| --- | --- | --- |
| Local entities | one CEM, `internal/eebus/service.go:94`; accessor `Entity()` `:135-137` | per **E1**: a second entity type in the same list, created by the library at set-up (`eebus-go: service/service.go:131-137`), and an accessor beside `Entity()`; or the CEM |
| Use cases are created | `internal/eebus/controller.go:143-161` (LPC, LPP, then MA MGCP, MA MPC) | after them `gcp/mgcp.NewMGCP(entity, cb, nil, power, energy, current, voltage, frequency)` (`eebus-go: usecases/gcp/mgcp/usecase.go:68-77`) through `Service.AddUseCase` (`service.go:140`), **only when serving is configured**, and before `Start` (`cmd/eebus2mqtt/source.go:110-134`) |
| Options | `ControllerOptions` `controller.go:31-45`, filled at `cmd/eebus2mqtt/source.go:110-122` | which values are served (from the configured topics), the timeout |
| Feeding values | — | a new method on the controller, e.g. `SetGridMeter(sample)`, in a new `internal/eebus/gridserve.go`; it calls `MGCP.Update(UpdateData…)` (`gcp/mgcp/public.go:150-194`) |
| Clock of the staleness rule | `Step` `controller.go:285-289`, `Run` `:295-316`, injected `Now` `:43` | the deadline joins `Run`'s wait as the machine's does (`:299-303`); `Step` restates the values as invalid. Never `flush` (`events.go:149`) |
| What the coordinator calls | `Source` `internal/coordinator/coordinator.go:41-61` | plus the feeding method and a small status accessor (E10) |
| Subscribing a foreign topic | the only direct subscription is the birth topic: `c.deps.MQTT.Subscribe(ctx, topic, mqtt.QoS1, handler)` inside `retryWithBackoff`, `coordinator.go:310-316`; handler shape `func(*mqtt.Message)`, `discovery.go:241`. The client re-subscribes after a reconnect (`go-mqtt: adapter_tcp.go:1136-1179`) and marks a retained delivery (`client.go:77-80`) | one subscription per configured `GRID_*_TOPIC`, in `installInbound` (`coordinator.go:308-331`); **not** through the command router (`:232-239`, `command.go:29`) — these are not `set` topics |
| Reading a payload | `publisher.ParseSet` reads a plain value and `{"val": …}` as the same text (`go-hamqtt: publisher/set.go:55-97`); `SetValue.Number` refuses non-decimal, NaN and Inf (`:117-128`); used unclamped at `command.go:67-73` | the same two calls (E2) |
| Configuration | keys `internal/config/config.go:176-183`, defaults `defaults.go:194-196`, rules `validate.go:171-180` | the `GRID_*` keys of §4; the add-on mapping (`script/run.sh`, `addon/config.yaml`) was not read here |
| Status topics | `publishAll` `publish.go:23-88`; own-topic list `ownTopics` `:197-219`; overlap check `coordinator.go:336-342` | per E10: a new group in `internal/hass/topics.go:26-34`, items after the grid block (`publish.go:73`), keys added to `ownTopics` |
| HA | bridge entities `internal/hass/discovery.go` | per E10 |
| Fake box | options `eebustest/box.go:41-60`; LPC/LPP on the first entity `:156-164`; an MA that reads a GCP exists only as a test helper, `eebustest/grid_test.go:72-114` | a box option that adds `ma/mgcp.NewMGCP(b.entity, cb)` (`eebus-go: usecases/ma/mgcp/usecase.go:24`) with getters for the test, pattern `evcc: server/eebus/test/gcp_test.go:26-79` |

Library rules the adapter must keep:

1. **Power and both energies are not optional in the library.** `NewMGCP`
   fails without a power and an energy configuration (`usecase.go:78-84`) and
   `AddFeatures` without both energy value sources (`:338-340`, `:377-379`).
   Scenarios 2, 3 and 4 are always announced (`:97-122`), 1, 5, 6, 7 only
   with their configuration (`:89-95`, `:124-155`).
2. **Never build an update for a group that was not configured.**
   `UpdateDataCurrentPhaseA` reads `m.currentConfig.ValueSourcePhaseA`
   (`public.go:297-312`); with no current configuration that is a nil
   dereference. The same holds for the voltage and frequency setters and for
   `PowerLimitationFactor()` (`:21-34`). evcc guards it with two booleans
   (`evcc: server/eebus/gcp.go:27`, `:193`, `:201`).
3. **One unsupported entry fails the whole `Update`** (`public.go:154-162`
   returns for any type that is not a measurement or configuration update);
   filter on `Supported()` first (`evcc: gcp.go:209-215`).
4. **An update is a merge.** `UpdateDataForIds` is a partial update
   (`eebus-go: features/server/measurement.go:78-139`), and the merge copies
   only non-nil fields (`spine-go: model/update.go:1203-1240`). A data item
   stored with `valueState: error` therefore keeps that state when the next
   update carries no `valueState`; the setter adds the element only when it
   is given one (`gcp/mgcp/update_helper.go:80-82`). **Recovery must send
   `normal` explicitly.** evcc sends nil for a good value
   (`evcc: gcp.go:168-173`) and has no test that a value recovers after its
   error state (`server/eebus/gcp_test.go:67-89`, `test/gcp_test.go:141-182`)
   — evcc is no reference here; whether its forks merge differently was not
   read. Read from source, not yet run: §6 measures it first.
5. **No value can be withdrawn through the use case.** Every setter sets a
   value (`update_helper.go:66-73`). Deleting an entry needs
   `server.Measurement.UpdateDataForFilters` with a delete selector
   (`features/server/measurement.go:97-139`).
6. **A feature is shared per type and role on an entity**
   (`spine-go: spine/entity_local.go:65-86`), and `AddFunctionType` only ever
   adds rights (`spine/feature_local.go:70-93`): on a shared entity the
   failsafe keys stay writable although the GCP registers the same function
   read-only (`gcp/mgcp/usecase.go:193-194`; `cs/lpc/usecase.go:279-280`).
7. **CS LPC and LPP look at the entity's measurement server.** The limit
   description's `measurementId` is the id of the one `acPowerTotal`/`W`
   description on the entity, else 50 (`eebus-go: usecases/internal/measurement.go:14-15`,
   `:94-117`; `cs/lpc/usecase.go:247`, `cs/lpp/usecase.go:246`), and the
   nominal-max characteristic takes its connection and parameter id the same
   way (`usecases/internal/electricalConnection.go:11-58`;
   `cs/lpc/usecase.go:351-352`). On a shared entity the result depends on
   the order of `AddUseCase`. LPC IG §3.4 asks for a `measurementId` that no
   measurand of the entity uses when the CS has none to link.

**The bridge cannot read itself.** SPINE data events are raised for messages
of a remote feature only (`spine-go: spine/feature_local.go:806-818`,
`:844-856`, `:890-900`); a local `UpdateData` notifies subscribers and
raises none (`:350-382`). The MA use case drops an event without a
compatible remote entity (`eebus-go: usecases/ma/mgcp/events.go:13-18`), and
S9's reader takes the box's remote device only (`internal/eebus/events.go:337-343`).
The GCP use case in turn tracks remote entities that announce the MA actor
(`gcp/mgcp/usecase.go:86`, `:157-169`; `usecases/usecase/events.go:45-130`).
The loop that *can* be built is on MQTT: an input topic that points at the
bridge's own `evcc/grid/*` would hand the box its own values back. evcc
refuses the same loop (`evcc: cmd/setup.go:1086-1088`). Ours: validation
refuses an input topic under `<MQTT_TOPIC>/` (§4).

**How evcc does it** (reference for behaviour, never above the
specification): its own entity of type `GridConnectionPointOfPremises` at
address 4, "separate from the CS entity since both register
DeviceConfiguration and ElectricalConnection server features"
(`server/eebus/gcp.go:19-21`, `:79-81`); added while the service runs
(`:95-101`); announced only if the meter has both energies (`:38-49`,
`:55-57`); currents and voltages L–N only if the meter has them (`:61-77`);
no factor, no frequency (`:83-90`); value source `measuredValue` (`:59`);
timestamp = now (`:164-165`); kWh × 1000, feed-in negated (`:184-191`);
fed once per site cycle from the site's grid measurement (`:143-160`;
`cmd/setup.go:1075-1100`); after 3 × the interval without a measurement
(`cmd/setup.go:1099`, default interval 30 s `:70`) all last values are
restated once with `error` (`gcp.go:130-141`, `:166-173`), and a value
missing from a measurement likewise (`:106-128`, `:222-237`).

## 3. Values on the wire

| # | Value (scenario, Table 1) | Setter (`gcp/mgcp/public.go`) | Unit, wire | Sign, wire | Proposal |
| --- | --- | --- | --- | --- | --- |
| V1 | total active power (2, M) | `UpdateDataPowerTotal` `:225` | `W` | positive = import (`[MGCP-001]`) | served; required |
| V2 | total feed-in energy (3, M) | `UpdateDataEnergyFeedIn` `:248` | `Wh` | negative (HL-MGCP §7.2.4) | served; required (E3) |
| V3 | total consumed energy (4, M) | `UpdateDataEnergyConsumed` `:273` | `Wh` | positive (HL-MGCP §7.2.5) | served; required (E3) |
| V4 | current per phase (5, R) | `UpdateDataCurrentPhaseA/B/C` `:297-352` | `A` | load convention (`[MGCP-001]`) | per configured phase (E4, E9) |
| V5 | voltage L–N (6, O) | `UpdateDataVoltagePhaseA/B/C` `:359-414` | `V` | none (`[MGCP-002]`) | per configured phase (E4) |
| V6 | voltage L–L (6, O) | `…PhaseAToB/BToC/CToA` `:419-474` | `V` | none | E4 |
| V7 | frequency (7, O) | `UpdateDataFrequency` `:481` | `Hz` | none | E4 |
| V8 | PV feed-in limitation factor (1, O) | `UpdateDataPowerLimitationFactor` `:199` | `pct`, 0…100 | — | E4; a value the installer or user configures (MGCP TS §2.4.1.2), not a meter reading |

The library writes the units and `positiveEnergyDirection: consume` itself
(`usecase.go:223-226`, `:299-304`, `:342-347`, `:381-386`, `:439-444`,
`:510-515`, `:550-555`); the adapter cannot send another unit. The value is
sent as `number × 10^scale` by `model.NewScaledNumberType`
(`update_helper.go:72`); the scale it picks is not asserted, the value the
MA reads back is.

Only connected phases are delivered (MGCP TS §2.4.6.1 note \*1, HL-MGCP
`[MGCP-TS-006/7]`): a phase is announced only if its topic is configured.
The library accepts a subset (`usecase.go:434-437`, `:505-508`), although
its comment calls the three current sources not optional (`config.go:30-32`).

Proposals with a source, no owner decision needed unless objected to:

- `valueSource` = `measuredValue`: Table 27 permits three values; evcc
  uses this one for a copied meter reading (`gcp.go:59`). Our reading.
- `timestamp` = the bridge's clock when it accepted the message, as evcc
  (`gcp.go:164-165`). The `ts` of a status object is another host's clock
  and is not used.
- Entity and features exist before `Start` (MGCP TS §3.1.8.3), unlike evcc.
- Serving is off unless `GRID_POWER_TOPIC` is set. Off means: no entity, no
  use case, no subscription — the S5/S9 discovery data is unchanged.

## 4. Input from MQTT — proposals; layout and names are the owner's

Natural sources: a family bridge's evcc profile — `…/evcc/grid/power` in W,
positive while importing, `energy` and `returnenergy` in kWh, both positive,
as `{"val", "ts", "lc"}` (`go-mtec2mqtt: docs/evcc.md:27-30`, `:23`) — and
evcc's own MQTT API, which publishes plain values under
`<root>/site/grid/…` with the field names `power`, `energy`,
`returnEnergy`, `currents/1..3`, `voltages/1..3`
(`evcc: server/mqtt.go:99-160`, `:346`; `core/types/types.go:10-20`), energy
in kWh (`evcc: api/api.go:17`, as cited in the S9 note). evcc's `mqtt`
plugin, the reader's counterpart, takes per value a topic, a `timeout`, a
`scale` and a jq/regex pipeline (`evcc: plugin/mqtt.go:21-39`).

| Key (proposed) | Default | Meaning | Decided by |
| --- | --- | --- | --- |
| `GRID_POWER_TOPIC` | empty = serving off | total active power, W, positive = import | E3 |
| `GRID_ENERGY_TOPIC` | empty | imported energy, counter | E3, E5 |
| `GRID_RETURN_ENERGY_TOPIC` | empty | exported energy, counter, positive | E3, E5, E9 |
| `GRID_CURRENT_L1_TOPIC` … `_L3_TOPIC` | empty | phase current, A | E4, E9 |
| `GRID_VOLTAGE_L1_TOPIC` … `_L3_TOPIC` | empty | voltage L–N, V | E4 |
| `GRID_ENERGY_UNIT` | `kWh` | unit of both energy topics: `kWh` or `Wh` | E5 |
| `GRID_POWER_INVERT` | `false` | the source publishes export as positive | E9 |
| `GRID_TIMEOUT` | `90s` | without input for this long the values are restated invalid | E6 |
| `GRID_UPDATE_INTERVAL` | `10s` | at most one update to the box per interval | E11 |

Validation (each with key and rule, `validate.go` style): a `GRID_*` topic
without `GRID_POWER_TOPIC`; a missing energy topic (E3); a topic with `+`
or `#`; the same topic for two keys; a topic under `<MQTT_TOPIC>/` (the
loop of §2); `GRID_ENERGY_UNIT` other than `kWh`/`Wh`; `GRID_TIMEOUT` and
`GRID_UPDATE_INTERVAL` not > 0; `GRID_UPDATE_INTERVAL` ≥ `GRID_TIMEOUT`.

Payload (E2): `publisher.ParseSet` then `Number`. Accepted: `1234.5`,
`{"val": 1234.5, …}`. Rejected, logged once per topic and cause, value
unchanged: empty, `{"val": null}`, text (also evcc's `ErrNotAvailable`,
which S9 itself publishes), a boolean, NaN, Inf, an object without `val`.
A rejected message does not count as input for `GRID_TIMEOUT`.

Conversion: energy × 1000 with `kWh`; feed-in = −|x|; power × −1 with
`GRID_POWER_INVERT`; everything else as received.

## 5. Staleness, and values never received

No source gives a timeout for an MQTT source. Not performable / owner
decision — missing: how the owner's meter source publishes (periodically or
on change, at which interval), **E6**. What the sources do give:

- the two permitted forms of "no value": leave the entry out, or state it
  with `valueState: error` (§1);
- evcc's rule: 3 × its cycle, by default 90 s, then every last value once
  with `error` (§2);
- family bridges write a status item only when it changes
  (`go-mtec2mqtt: docs/evcc.md:40-44`; ours: `publish.go:20-22`) and read
  energy counters every 300 s. A timeout **per topic** would therefore turn
  the feed-in counter invalid every night. Hence the proposal: one liveness
  for the whole input — any accepted, non-retained message on any `GRID_*`
  topic renews it.

Proposed behaviour (E6–E8):

| Situation | What the box sees |
| --- | --- |
| serving on, a value never received | its descriptions (measurement, electrical connection, parameter), **no data entry** — the first form of §1; nothing is sent as 0 |
| input live | every known value with `valueState: normal`, explicitly (§2 rule 4) |
| no accepted live message for `GRID_TIMEOUT` | every known value restated once with `valueState: error`, value = the last one (ignored by the reader, MGCP TS §3.1.8.1) |
| the bridge loses the broker | the same, by the same timeout; no separate path |
| input returns | values with `normal` again |
| a retained message after (re)subscribe | sets the value, does not renew liveness (E8): a plain number carries no age |
| the box disconnects and returns | it reads the stored state; the bridge keeps feeding its server while no box is connected |
| bridge stops | nothing is sent; the SHIP connection ends |

## 6. Interaction with LPC and LPP

None. `internal/cs` has no grid input: its events are heartbeat, tick,
limit approval and receipt, configuration approval, failsafe values and the
test limit (`internal/cs/cs.go:171-345`). The specification states the
monitoring as a SHOULD beside the limitation (LPC TS §2.2); the parts read
here (§2.2, §2.7.2) tie no behaviour of the CS to it. `CSUnlAuto_002` compares real
consumption with the nominal max; it stays `open` (facts C2) — the grid
power is not fed into the machine in this slice. The served values must
never touch `flush`, `kick` or the approval path; `TestServeGrid_CSUnchanged`
guards that. With E1 (b) the shared features of §2 rules 6 and 7 are the
one technical contact.

## 7. Topics and entities — proposals (E10)

The served values are already on the broker, on the source topics;
repeating them under the bridge's root adds nothing. Proposed: a group
`gcp` under the own SKI with two items and two diagnostic entities on the
bridge device:

| Topic | Value | From |
| --- | --- | --- |
| `…/status/<own>/gcp/state` | `off`, `waiting` (no value yet), `live`, `stale` | §5 |
| `…/status/<own>/gcp/reader` | bool: the connected box announces MGCP as Monitoring Appliance | the GCP use case's support event (`gcp/mgcp/types.go:5-10`; `usecases/usecase/usecase.go:192-226`); an announcement, not proof of a subscription |

HA: `gcp/state` sensor (enum, diagnostic), `gcp/reader` binary_sensor
(diagnostic); availability as the other bridge entities. With serving off
neither topic nor entity exists.

## 8. Tests

Fixture: our fake box and the bridge, both real eebus-go services on the
pipe link (`internal/eebus/rig_test.go:56`, `eebustest/link.go`). New in
`eebustest`: the box as Monitoring Appliance (§2). "Arrives" = the box's
MA getter (`eebus-go: usecases/ma/mgcp/public.go:21-221`) returns the
value; "invalid" = it returns `ErrDataInvalid`. Input in the `eebus`
package is the feeding method directly; in the `coordinator` package it is
an MQTT message to the recording fake (`fake_test.go`). A fake clock
drives `GRID_TIMEOUT`. `c/p` = consume and produce (HL-MGCP §6.11.4).

**Catalog — `eebus.TestATC_MGCP_GCP`.** HL-MGCP lists 18 ids for the grid
connection point as device under test (§6.13 Table 11, chapter 7).
`notes/conformance-catalog.md` names them in one sentence only
(`:170-172`) and has no rows; they are listed here and move into the
catalog with this slice (S11's count grows by 18). Status in brackets is
Table 11's.

| Subtest | Stimulus → expected | Bite |
| --- | --- | --- |
| `ATC_MGCP_COM_PT_GCPNotification_001` (r → m) | five power samples → five values arrive; the box holds a Measurement subscription | drop the `Update` call |
| `ATC_MGCP_COM_PT_GCPPolling_001` (r) | the box reads `measurementListData` five times → each answer carries the power | drop the `AddUseCase` of the GCP |
| `ATC_MGCP_SCE2_PT_GCPTotalActivePower_001` (m) | c/p: +4200, −3100 W → as fed | negate the power |
| `ATC_MGCP_SCE3_PT_GCPTotalFeedInEnergy_001` (m) | consuming: counter 3.25 kWh, five reads → −3250 Wh each, unchanged | drop the negation |
| `ATC_MGCP_SCE3_PT_GCPTotalFeedInEnergy_002` (m) | producing: 3.25 → 3.5 kWh → −3250, then −3500 Wh | drop the × 1000 |
| `ATC_MGCP_SCE4_PT_GCPTotalConsumedEnergy_001` (m) | consuming: 12.5 → 12.75 kWh → 12500, 12750 Wh | drop the × 1000 |
| `ATC_MGCP_SCE4_PT_GCPTotalConsumedEnergy_002` (m) | producing: 12.5 kWh, five reads → 12500 Wh, unchanged | negate the consumed energy |
| `ATC_MGCP_SCE5_PT_GCPActiveACCurrent_001`, `_002`, `_003` (r) | c/p on phase A, B, C → that phase, as fed | swap two phase setters |
| `ATC_MGCP_SCE6_PT_GCPACVoltage_001`, `_002`, `_003` (r) | 231, 232, 233 V on A–N, B–N, C–N → that key | swap two phase setters |
| `ATC_MGCP_SCE6_PT_GCPACVoltage_004`, `_005`, `_006` (o) | A–B, B–C, C–A: per E4; if not served, `not-applicable` in `coverage.tsv` | per E4 |
| `ATC_MGCP_SCE7_PT_GCPFrequency_001` (o) | per E4; else `not-applicable` | per E4 |
| `ATC_MGCP_SCE1_PT_GCPPowerLimitFactor_001` (o) | per E4; else `not-applicable` | per E4 |

**Beyond the catalog**

| Test | Stimulus → expected | Source | Bite |
| --- | --- | --- | --- |
| `eebus.TestServeGrid_Off` | no `GRID_POWER_TOPIC` → the bridge's entities, features and use-case announcement equal S9's | §3 | add the use case unconditionally |
| `eebus.TestServeGrid_EntityLayout` | **measured and reported first**: the GCP's entity type and address, the LPC and LPP limit descriptions' `measurementId`, the nominal-max characteristics' ids, the CEM's feature list — then asserted per E1 | §2 rules 6, 7; MGCP TS §3.2.2.1.1 | move the GCP to the other entity |
| `eebus.TestServeGrid_Descriptions` | the box reads units, scopes, `consume`, phases of every configured value; one phase configured → one description | MGCP TS Tables 25, 28; §2.4.6.1 \*1 | announce three phases always |
| `eebus.TestServeGrid_NeverReceived` | serving on, only the power fed → energies: description present, **no data entry**, getter `ErrDataNotAvailable`; no 0 | [Measurement value rules] | initialise unknown values with 0 |
| `eebus.TestServeGrid_Stale` | values, clock + `GRID_TIMEOUT` → every value invalid at the box, stored value = the last one, restated once; one more tick → no second notify | E6, E7; `evcc: gcp.go:130-141` | drop the invalidate in `Step` |
| `eebus.TestServeGrid_RecoversWithNormal` | **measured first**: stale, then a sample fed with a nil state → state at the box; then asserted: after a sample the value arrives again | §2 rule 4 | send nil instead of `normal` |
| `eebus.TestServeGrid_LivenessIsInputWide` | energies silent for 2 × `GRID_TIMEOUT`, power flowing → energies stay valid | §5 | a deadline per key |
| `eebus.TestServeGrid_NoNilDereference` | currents not configured, a current sample fed → ignored, no panic, the rest of the sample arrives | §2 rules 2, 3 | drop the "configured" check |
| `eebus.TestServeGrid_NoSelfRead` | serving on, box without a GCP → `Controller.Grid()` empty; box with a GCP (other values) → `Grid()` holds the box's, the box reads ours | §2 | read the local device in `updateGrid` |
| `eebus.TestServeGrid_Reconnect` | values, `Unlink`, a new value, relink → the box reads the new value | §5 | clear the server data on disconnect |
| `eebus.TestServeGrid_Coalesced` | ten samples within one `GRID_UPDATE_INTERVAL` → one notify with the last values; the next interval → one more | E11 | call `Update` per sample |
| `eebus.TestServeGrid_CSUnchanged` | serving on: a limit write is ACKed and stored, a failsafe write is stored, the heartbeat runs; a stale transition causes no statement of a limit | §6; §2 rule 6 | call `flush` from the grid path |
| `eebus.TestServeGrid_ReaderFlag` | box with the MA → `gcp/reader` true; box without → false; unlink → false | E10 | drop the event callback |
| `coordinator.TestGridInput_Subscribes` | every configured topic is subscribed once, none without configuration, none through the command router | `coordinator.go:310-316` | drop one key from the list |
| `coordinator.TestGridInput_Payloads` | table of §4: accepted forms set the value; each rejected form leaves it and logs once | `set.go:55-128`; E2 | ignore the parse error |
| `coordinator.TestGridInput_Units` | `kWh` 12.5 → 12500; `Wh` 12500 → 12500; return energy 3.25 → −3250; return energy −3.25 → −3250 and one warning; `GRID_POWER_INVERT` | §4; E5, E9 | drop the unit switch |
| `coordinator.TestGridInput_Retained` | a retained message alone → value set, state `stale`/`waiting` per E8; a live one → `live` | `go-mqtt: client.go:77-80`; E8 | ignore `msg.Retain` |
| `coordinator.TestGridInput_RejectedIsNotLive` | only rejected payloads for `GRID_TIMEOUT` → stale | §4 | renew liveness before parsing |
| `coordinator.TestGCPGolden` | `topics.golden`: sections "gcp off", "gcp waiting", "gcp live", "gcp stale" | E10 | remove one key |
| `coordinator.TestOwnTopicsIncludeGCP` | `ownTopics` holds the `gcp` keys | `publish.go:197-219` | drop them |
| `config.TestValidate_Grid` | one row per rule of §4, each naming key and rule; a complete set passes | §4 | drop the rule |
| `config.TestTemplate_GridKeys` | the template lists every `GRID_*` key with its default | plan §7 | remove one |
| `hass.TestBridgeGCPEntities` | serving on → two diagnostic entities; off → none | E10 | emit them always |
| `eebus.TestATC_Coverage` (extended) | the subtest names equal the listed GCP ids that apply | this section | delete one row |

## 9. Not performable, not applicable

1. The 120 s bounds of chapter 7 (HL-MGCP §6.6: a timeout of the tester):
   in process we assert arrival. Missing: a tester.
2. What a real box does — whether it reads MGCP, which entity type it
   looks for, whether it subscribes or polls, which scenarios it uses:
   missing: a box (facts U10). The owner asks the metering point operator
   (plan §11 item 6); the answer changes none of the tests.
3. The parameter-sheet statements (supported scenarios and measurands,
   when a change is notified, how a value change is triggered for the
   test; HL-MGCP §6.7, §6.13 \*3–\*5): missing: our filled sheet; the sheet
   was not read.
4. How the owner's meter source behaves (publish rhythm, sign of the phase
   currents, energy unit): missing: the source. The bridge states its
   contract in the configuration instead (§4); nothing is inferred from
   payloads.
5. `GCPPolling_001` as written: five requests at the tester's interval. We
   send five reads back to back.
6. Whether evcc's GCP recovers after its error state on its forks:
   **unverified**, forks not read (§2 rule 4).
7. Deleting a data entry as the stale form (E7 b): the receiver side of a
   delete notify is not proven in any test read here.
8. Whether a box accepts a GCP on a second entity of an EMS device, or
   expects it on the CEM that carries LPC: missing: a box. Both are
   permitted (§1); E1.
9. The scale the library chooses for a value (`NewScaledNumberType`): not
   asserted; the round trip is.

Further findings: the library announces scenario 4 as not mandatory for
the GCP (`gcp/mgcp/usecase.go:115-122`) while Table 1 has it mandatory —
without effect, the scenario is always there. evcc cites the test
specification's ids for the mandatory scenarios (`gcp.go:37`); the rule is
MGCP TS Table 1.

## 10. Against the plan

- **P1** D6 gives as reason for one entity that "evcc's split exists for
  its EVSE use cases". For the grid connection point evcc states another
  reason that applies to us: shared DeviceConfiguration and
  ElectricalConnection server features with the CS (`gcp.go:19-21`). E1.
- **P2** R1 speaks of "a grid-meter topic". Table 1 and the library need
  three values at least (power, both energies). E3.
- **P3** §7 has no `GRID_*` key, and §6 knows no inbound topic outside
  `<name>/set/…` and the HA birth topic. New input path.
- **P4** §3 and §8 give the fake box the roles EG and GCP; S9b needs it as
  Monitoring Appliance too.
- **P5** §8 and catalog §3 count 29 MGCP ids and leave the 18 GCP ids out
  ("only if the bridge took that role"). It takes it now.
- **P6** §5's snippet has a grid meter from the bridge "only if the box
  offers MGCP data". With S9b the usual flow is the other way; `docs/evcc.md`
  must say that the two do not feed each other (§2, the MQTT loop).
- **P7** R1's recommendation was to ask the metering point operator first.
  The slice is built before the answer; it is off by default.

## 11. Open questions for the owner

- **E1 Which local entity carries the grid connection point.** (a) its own
  entity of type `GridConnectionPointOfPremises`, as evcc; the CEM with LPC
  and LPP stays exactly as S5 proved it — **recommended**; (b) the CEM
  (plan D6; the specification describes the CEM as surrogate), features
  shared with the CS, the id links of §2 rule 7 measured and pinned by a
  test.
- **E2 Payload of an input topic.** (a) a plain number or `{"val": n}`,
  with the parser the commands already use — **recommended**; (b) plus a
  dotted path per topic for foreign JSON; (c) a jq expression per topic
  (new dependency, license to be checked).
- **E3 Which input is required.** (a) power and both energy topics;
  anything less is a configuration error naming the key — **recommended**
  (MGCP TS Table 1; evcc does not announce without both energies);
  (b) power alone suffices, the energies are announced and never carry
  data.
- **E4 Which optional values are served.** (a) phase currents and L–N
  voltages, each phase only if its topic is set; no frequency, no L–L
  voltages, no limitation factor — **recommended** (evcc's scope);
  (b) plus the frequency (`GRID_FREQUENCY_TOPIC`); (c) plus L–L voltages
  and the limitation factor as a configured constant.
- **E5 Unit of the energy topics.** (a) `GRID_ENERGY_UNIT`, default `kWh`
  (the family's evcc profile and evcc's own topics) — **recommended**;
  (b) the key is required, no default; (c) fixed `Wh`.
- **E6 When the input counts as stale.** (a) one liveness for the whole
  input, `GRID_TIMEOUT` default 90 s (evcc: 3 × 30 s) — **recommended**;
  (b) the same with default 300 s (the family's slowest refresh);
  (c) a timeout per topic; (d) never. Note for (a): a source that writes
  only on change and whose power stands still for 90 s would be taken for
  dead.
- **E7 What the box gets for a stale value.** (a) the last value with
  `valueState: error`, restated once — **recommended** (evcc; the library
  has the path); (b) the entry is deleted.
- **E8 A retained input message.** (a) sets the value, does not count as
  live — **recommended**; (b) counts as live; (c) is ignored.
- **E9 Signs of the input.** (a) power positive = import, switchable with
  `GRID_POWER_INVERT`; return energy is a positive counter and is sent
  negative, a negative one is sent by magnitude with one warning (as S9
  D7); currents are passed as received and `docs` says they must carry the
  load convention — **recommended**; (b) as (a), but currents are not
  served at all; (c) currents take the sign of the total power.
- **E10 Status topics and entities.** (a) `gcp/state` and `gcp/reader`
  under the own SKI with two diagnostic entities, no echo of the values —
  **recommended**; (b) additionally every served value under `gcp/*`;
  (c) none, log only.
- **E11 How often the box is updated.** (a) samples are collected and sent
  at most once per `GRID_UPDATE_INTERVAL`, default 10 s (our
  `STATE_INTERVAL`; a design value, no source) — **recommended**;
  (b) every accepted message at once; (c) as evcc, once per 30 s.

## Owner decisions, 2026-12-21

E1–E11 as recommended, option (a) each:

- **E1** an own entity `GridConnectionPointOfPremises`; the CEM is unchanged.
- **E2** payload: a plain number or `{"val": n}`.
- **E3** power and both energy topics are required once the slice is on.
- **E4** optional: phase currents and L–N voltages per configured topic; nothing else.
- **E5** `GRID_ENERGY_UNIT`, default `kWh`.
- **E6** one liveness for the whole input, `GRID_TIMEOUT` default 90 s.
- **E7** a stale value is restated once with `valueState: error`; recovery sends an explicit `normal`.
- **E8** a retained message sets the value and does not count as live.
- **E9** power positive = import, `GRID_POWER_INVERT`; return energy sent negative, a negative input by magnitude with one warning; currents as received.
- **E10** `gcp/state` and `gcp/reader` under the own SKI with two diagnostic entities; no value echo.
- **E11** at most one update per `GRID_UPDATE_INTERVAL`, default 10 s (design value, no source).
