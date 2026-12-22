# Conformance catalog — seed (2026-12-21)

> **Specification notice.** The EEBus specifications this note refers to are
> © EEBus Initiative e.V. (Cologne). They are not included in this repository
> and can be obtained from <https://www.eebus.org>. Everything below is **our
> reading in our own words**, not the specification text: the test ids are the
> specifications', the summaries are ours and deliberately short. For the
> steps, values and verdicts of a test, read the test specification itself.

Sources (read on 2026-12-21 from the owner's untracked `spec/` directory):

| Short | Document | Version |
| --- | --- | --- |
| HL-LPC | EEBus Test Specification — Limitation of Power Consumption (High-Level) | V1.0.2, 2026-07-17 |
| HL-LPP | EEBus Test Specification — Limitation of Power Production (High-Level) | V1.0.2, 2026-07-17 |
| HL-MGCP | EEBus Test Specification — Monitoring of Grid Connection Point (High-Level) | V1.0.2, 2026-07-17 |
| HL-MPC | EEBus Test Specification — Monitoring of Power Consumption (High-Level) | V1.0.2, 2026-07-17 |

The fact rows behind the "applies" and "planned test" columns are in
[`lpc-lpp-facts.md`](lpc-lpp-facts.md) (*facts §n*); the slices are those of
[`2026-12-21-plan.md`](2026-12-21-plan.md) §10.

Reading aids, all our reading of HL-LPC §6 and §8:

- **Status** is the test specification's own mark for the device under test:
  `m` mandatory, `r` recommended, `o` optional. `o/m` is optional as long as
  a Controllable System (CS) does not implement the state
  unlimited/autonomous and mandatory once it does — we implement it, so every
  `o/m` row counts as mandatory for us.
- A test's steps carry time limits relative to an earlier step; "in time"
  below means within 60 s after the heartbeat unless stated.
- "Limit" is the active power consumption (LPC) or production (LPP) limit;
  "failsafe limit" and "failsafe duration" are the two failsafe values.
- The limit writes come in 17 message shapes (value only, activation only,
  deactivation only, duration, deletion of the duration and combinations;
  HL-LPC §6.11.4). A test names the shapes it may be run with. **The fake box
  must therefore be able to send every shape**, including partial writes
  without a value (facts §2).
- **Applies**: `yes` = our role and we implement the behaviour; `yes (lib)` =
  our role, behaviour owned by eebus-go/spine-go, we keep one check through
  the fake box; `no` = not our role or device kind.
- **Planned test**: `cs` = unit test of `internal/cs` (S4); `box` = fake
  control box test through the adapter (S5); `ma` = fake grid connection
  point / monitored unit through the MA adapter (S9); `cfg` = config
  validation (S3). The S11 gate checks that every id below has a test of that
  name or a `coverage.tsv` entry.

## 1. LPC — Controllable System as device under test (43 ids)

Spec column: HL-LPC section. Ids are written as in the specification
(`ATC_LPC_…`); the EEBUS Tester page drops the use-case part (`ATC_COM_…`).

| Test ID | Spec | Applies to us | Short summary (own words) | Planned test (slice) |
| --- | --- | --- | --- | --- |
| `ATC_LPC_COM_PT_CSHeartbeat_001` (m) | §8.2.1 | yes (lib) | our heartbeats reach the box no more than 60 s apart | box: heartbeat arrives, interval ≤ 60 s (S5); `cfg`: `HEARTBEAT_TIMEOUT` ≤ 60 s (S3) |
| `ATC_LPC_COM_NT_CSConnection_001` (m) | §8.2.2 | yes | in init a limit write before any heartbeat is rejected; after a heartbeat the same write is accepted and init is left | cs + box (S4, S5) |
| `ATC_LPC_COM_PT_CSConnection_002` (m) | §8.2.2 | yes | in init a failsafe-limit write after a heartbeat but before the first limit write is rejected; after the limit write it is accepted | cs + box |
| `ATC_LPC_COM_PT_CSConnection_003` (m) | §8.2.2 | yes | a negative limit is rejected **and still ends init** (→ unlimited/controlled); a negative failsafe limit is rejected with a NACK; a valid one is then accepted | cs + box (raw write) |
| `ATC_LPC_COM_PT_CSConnection_004` (m) | §8.2.2 | yes | in init a failsafe-duration write after a heartbeat but before the first limit write is rejected with a NACK | cs + box |
| `ATC_LPC_COM_PT_CSConnection_005` (m) | §8.2.2 | yes | a failsafe duration above our maximum: either accept and store it, or reject it and set our own value to our maximum | cs + box; we do the second (24 h) |
| `ATC_LPC_COM_PT_CSConnection_006` (o) | §8.2.2 | yes | a limit above what we can consume is accepted, we become limited, and the limit we state afterwards equals the value sent | cs + box |
| `ATC_LPC_COM_PT_CSConnection_007` (m) | §8.2.2 | yes | limits near the lower end, in the middle, near the upper end and above the range are each accepted and stated back unchanged | cs (table) + box |
| `ATC_LPC_COM_PT_CSConnection_008` (m) | §8.2.2 | yes | while controlled: failsafe limits across and beyond the range are accepted and stored; a failsafe duration below 2 h is rejected, one in range accepted, one above the maximum as in `_005` | cs (table) + box |
| `ATC_LPC_COM_PT_CSConnection_009` (r; m if black-start capable) | §8.2.2 | yes | after both sides lose power and return, we reconnect on our own and accept heartbeat + limit again | box: restart of both services (S5); rehearsal (S14) |
| `ATC_LPC_COM_PT_CSInit_001` (m) | §8.2.3 | yes | after a factory reset we start limited to the preconfigured failsafe limit, with our stated limit deactivated | cs + box |
| `ATC_LPC_COM_PT_CSInit_002` (m) | §8.2.3 | yes | after a factory reset the stated limit is deactivated and the failsafe limit and duration equal the declared presets | cs + `cfg` (the presets are the config values) |
| `ATC_LPC_COM_PT_CSInit_003` (r) | §8.2.3 | yes | a failsafe limit and duration written by the box are still in force after our restart | box: write, restart the bridge with the same data directory, read back (S5; persistence from S3) |
| `ATC_LPC_COM_NT_CSLimited_001` (m) | §8.2.4 | yes | while limited the stated limit is active; a negative limit is rejected and we stay limited | cs + box (raw write) |
| `ATC_LPC_COM_PT_CSLimited_002` (m) | §8.2.4 | yes | while limited a limit write is accepted although the last heartbeat is 90 s old; we stay limited | cs |
| `ATC_LPC_COM_NT_CSUnlCntrl_001` (m) | §8.2.5 | yes | while unlimited/controlled the stated limit is inactive; a negative limit is rejected and the state is kept | cs + box (raw write) |
| `ATC_LPC_COM_PT_CSUnlCntrl_002` (r; **m for a CEM**) | §8.2.5 | yes | as a CEM we state the contractual consumption nominal max (≥ 0; the tester may warn on 0) and do not offer the device-level nominal max | box: characteristic present with a value (S5); `cfg`: value required (S3) |
| `ATC_LPC_COM_PT_CSUnlCntrl_003` (not run for a CEM) | §8.2.5 | no — we are a CEM | the counterpart of `_002` for a device that is not a CEM | `not-applicable` |
| `ATC_LPC_COM_PT_CSFS_001` (m) | §8.2.6 | yes | in failsafe, writes of limit, failsafe limit and failsafe duration 90 s after a heartbeat are rejected and failsafe is kept; heartbeat + limit write in time ends failsafe; a later failsafe-limit write is accepted | cs + box |
| `ATC_LPC_COM_PT_CSFS_002` (m) | §8.2.6 | yes | failsafe is held for the failsafe duration; afterwards **either** unlimited/autonomous **or** still failsafe passes | cs: both settings of `FAILSAFE_EXIT_AFTER_DURATION` |
| `ATC_LPC_COM_PT_CSFS_003` (m) | §8.2.6 | yes | in failsafe the stated limit is inactive, and a failsafe-duration write after a heartbeat alone is rejected | cs + box |
| `ATC_LPC_COM_NT_CSUnlAuto_001` (o/m) | §8.2.7 | yes | as `CSFS_001`, starting from unlimited/autonomous | cs + box |
| `ATC_LPC_COM_PT_CSUnlAuto_002` (o) | §8.2.7 | partly | in unlimited/autonomous the real consumption stays at or below the nominal max, and the stated limit is inactive | cs: stated limit inactive. The consumption half is outside the bridge (evcc and the grid connection) — `coverage.tsv`: `open`, see facts §5 CONFLICT C2 |
| `ATC_LPC_COM_PT_CSTransition1_001` (m) | §8.2.8 | yes | init → unlimited/controlled on a heartbeat followed by a **rejected** (negative) active limit | cs + box (raw write) |
| `ATC_LPC_COM_PT_CSTransition1_002` (m) | §8.2.8 | yes | init → unlimited/controlled on a heartbeat followed by an accepted deactivation | cs + box |
| `ATC_LPC_COM_PT_CSTransition2_001` (m) | §8.2.9 | yes | init → limited (with duration) on a heartbeat followed by an accepted activation, for three values | cs + box |
| `ATC_LPC_COM_PT_CSTransition3_001` (o/m) | §8.2.10 | yes | init with neither heartbeat nor limit for 130 s: unlimited/autonomous or still init | cs: we go autonomous at 120 s |
| `ATC_LPC_COM_PT_CSTransition3_002` (o/m) | §8.2.10 | yes | init with a heartbeat but no limit for 130 s: unlimited/autonomous or still init | cs |
| `ATC_LPC_COM_PT_CSTransition4_001` (m) | §8.2.11 | yes | unlimited/controlled → limited on an accepted activation | cs + box |
| `ATC_LPC_COM_PT_CSTransition5_001` (m) | §8.2.12 | yes | unlimited/controlled → failsafe when the connection is cut; the state is reached within 120 s of the interruption | cs: transition **at** last heartbeat + 120 s, not at the next tick; box: heartbeat stop |
| `ATC_LPC_COM_PT_CSTransition6_001` (m) | §8.2.13 | yes | limited → unlimited/controlled when the limit's duration ends; afterwards the stated duration is gone or 0 | cs + box |
| `ATC_LPC_COM_PT_CSTransition6_002` (m) | §8.2.13 | yes | limited → unlimited/controlled on an accepted deactivation | cs + box |
| `ATC_LPC_COM_PT_CSTransition7_001` (m) | §8.2.14 | yes | limited → failsafe after the connection has been cut for 130 s, with three freshly written failsafe limits | cs + box: the failsafe limit in force is the one the box wrote |
| `ATC_LPC_COM_PT_CSTransition8_001` (m) | §8.2.15 | yes | failsafe → unlimited/controlled on a heartbeat followed by a **rejected** (negative) limit, in eight message shapes | cs + box (raw write) |
| `ATC_LPC_COM_PT_CSTransition8_002` (m) | §8.2.15 | yes | failsafe → unlimited/controlled on a heartbeat followed by an accepted deactivation | cs + box |
| `ATC_LPC_COM_PT_CSTransition9_001` (m) | §8.2.16 | yes | failsafe → limited on a heartbeat followed by an accepted activation | cs + box |
| `ATC_LPC_COM_PT_CSTransition10_001` (o/m) | §8.2.17 | yes | failsafe after 130 s without connection; once the failsafe duration has passed: unlimited/autonomous **or** still failsafe | cs: both settings of `FAILSAFE_EXIT_AFTER_DURATION` |
| `ATC_LPC_COM_PT_CSTransition10_002` (o/m) | §8.2.17 | yes | failsafe, heartbeat back but no limit for 130 s: unlimited/autonomous or still failsafe | cs: we go autonomous at 120 s |
| `ATC_LPC_COM_PT_CSTransition11_001` (o/m) | §8.2.18 | yes | unlimited/autonomous → unlimited/controlled on a heartbeat followed by a rejected (negative) limit | cs + box (raw write) |
| `ATC_LPC_COM_PT_CSTransition11_002` (o/m) | §8.2.18 | yes | unlimited/autonomous → unlimited/controlled on a heartbeat followed by an accepted deactivation | cs + box |
| `ATC_LPC_COM_PT_CSTransition12_001` (o/m) | §8.2.19 | yes | unlimited/autonomous → limited on a heartbeat followed by an accepted activation | cs + box |
| `ATC_LPC_INS1_PT_CSTransition1_001` (o) | §8.3 | yes, as "never" | a CS on a CEM may reject a valid limit for the reasons the use case permits; the maker declares how to provoke it | cs: a valid limit is never rejected for such a reason (we have none) — `coverage.tsv`: `not-applicable` with that sentence |
| `ATC_LPC_INS2_PT_CSTransition1_001` (o) | §8.4 | no — not a CEM | the same for a CS that is not a CEM | `not-applicable` |

The remaining abstract test cases of HL-LPC (`…_EGHeartbeat_001`,
`…_EGConnection_001…003`, `…_EGMessages_001…004`) test the Energy Guard. They
do not apply to the bridge; they describe what the **fake box** must be able
to do.

## 2. LPP — Controllable System as device under test (43 ids)

Measured: HL-LPP lists the same 43 CS ids as HL-LPC with `LPP` in place of
`LPC`, with the same status marks (the two status tables are identical after
that substitution), and a word-level comparison of the CS test sections
showed only the sign and wording differences below. So each LPP id has the
row of its LPC namesake in §1, read with these substitutions:

| LPC | LPP |
| --- | --- |
| consumption limit, ≥ 0 | production limit, ≤ 0 on the wire (HL-LPP §6.11) |
| invalid limit: negative | invalid limit: **positive** (+1000 W in the test data) |
| failsafe consumption limit ≥ 0; invalid: negative | failsafe production limit; invalid: negative (−1000 W in the test data) |
| contractual consumption nominal max | contractual production nominal max |
| "consume" | "produce" |

| Test ID | Spec | Applies to us | Short summary (own words) | Planned test (slice) |
| --- | --- | --- | --- | --- |
| `ATC_LPP_COM_PT_CSHeartbeat_001` | HL-LPP §8.2.1 | yes (lib) | as the LPC row; the heartbeat is the same one | one box test for both use cases |
| `ATC_LPP_COM_NT_CSConnection_001`, `_PT_CSConnection_002` … `_009` | HL-LPP §8.2.2 | yes | as the LPC rows, production side | cs (the same table tests, second instance) + box |
| `ATC_LPP_COM_PT_CSInit_001` … `_003` | HL-LPP §8.2.3 | yes | as the LPC rows | cs + box; `_003` with the same persistence |
| `ATC_LPP_COM_NT_CSLimited_001`, `_PT_CSLimited_002` | HL-LPP §8.2.4 | yes | as the LPC rows | cs + box |
| `ATC_LPP_COM_NT_CSUnlCntrl_001`, `_PT_CSUnlCntrl_002` | HL-LPP §8.2.5 | yes | as the LPC rows; `_002` asks for the contractual production nominal max | cs + box; `cfg`: `PRODUCTION_NOMINAL_MAX` |
| `ATC_LPP_COM_PT_CSUnlCntrl_003` | HL-LPP §8.2.5 | no — we are a CEM | — | `not-applicable` |
| `ATC_LPP_COM_PT_CSFS_001` … `_003` | HL-LPP §8.2.6 | yes | as the LPC rows | cs + box |
| `ATC_LPP_COM_NT_CSUnlAuto_001` | HL-LPP §8.2.7 | yes | as the LPC row | cs + box |
| `ATC_LPP_COM_PT_CSUnlAuto_002` | HL-LPP §8.2.7 | partly | as the LPC row, for production | `open`, as LPC |
| `ATC_LPP_COM_PT_CSTransition1_001`, `1_002`, `2_001`, `3_001`, `3_002`, `4_001`, `5_001`, `6_001`, `6_002`, `7_001`, `8_001`, `8_002`, `9_001`, `10_001`, `10_002`, `11_001`, `11_002`, `12_001` | HL-LPP §8.2.8–§8.2.19 | yes | as the LPC rows | cs + box |
| `ATC_LPP_INS1_PT_CSTransition1_001` | HL-LPP §8.3 | yes, as "never" | as the LPC row | `open`: whether the refusal without `PRODUCTION_NOMINAL_MAX` is one the id means |
| `ATC_LPP_INS2_PT_CSTransition1_001` | HL-LPP §8.4 | no — not a CEM | — | `not-applicable` |

One LPP particularity the LPC tests do not have and the catalog cannot
decide: evcc rejects an **active** production limit while no production
nominal max is configured (facts §5). With `PRODUCTION_NOMINAL_MAX` unset the
LPP rows `CSConnection_006/_007`, `CSTransition2/4/9/12` would fail. The LPP
rows are therefore run with a nominal max configured, and the unset case has
its own test outside the catalog.

## 3. MGCP — Monitoring Appliance as device under test (29 ids)

The bridge is a Monitoring Appliance (MA) only if the paired device offers a
grid connection point. Our reading of the LPC technical specification is that
a control box is normally the MA and the energy manager the data source
(facts §1, "Direction of MGCP"); these rows then have nothing to run against
on site and are proven with the fake grid connection point only.

Status marks, our reading of HL-MGCP §6.13: the two communication tests are
recommended and become mandatory for whichever of polling or notification
the device uses; at least one of total power, feed-in energy and consumed
energy must be supported; every other data point is optional and its tests
count once it is supported. A positive test (`PT`) sends a valid value and
expects the MA to have taken it over; a negative test (`NT`) sends the value
with the state "error" or "out of range" and expects the MA to discard it.

| Test ID | Spec | Applies to us | Short summary (own words) | Planned test (slice) |
| --- | --- | --- | --- | --- |
| `ATC_MGCP_COM_PT_MAPolling_001` (r) | HL-MGCP §8 | no — we subscribe, we do not poll | an MA that polls keeps its declared interval | `not-applicable` |
| `ATC_MGCP_COM_PT_MANotification_001` (r → m) | HL-MGCP §8 | yes (lib) | an MA that relies on notifications subscribes and takes the notified values | ma: subscription exists, a notify reaches the topic (S9) |
| `ATC_MGCP_SCE1_PT_MAPowerLimitFactor_001` (o) | HL-MGCP §8 | yes | the power limitation factor is taken over | ma |
| `ATC_MGCP_SCE2_PT_MATotalActivePower_001`, `_NT_…_002` (r) | HL-MGCP §8 | yes | total power: valid value taken over with its sign; invalid state discarded | ma: value + sign; invalid publishes nothing |
| `ATC_MGCP_SCE3_PT_MATotalFeedInEnergy_001`, `_NT_…_002` (o) | HL-MGCP §8 | yes | feed-in energy (negative on the wire); invalid state discarded | ma: magnitude and unit conversion; invalid publishes nothing |
| `ATC_MGCP_SCE4_PT_MATotalConsumedEnergy_001`, `_NT_…_002` (o) | HL-MGCP §8 | yes | consumed energy; invalid state discarded | ma |
| `ATC_MGCP_SCE5_PT_MAActiveACCurrent_001`, `_003`, `_005`; `_NT_…_002`, `_004`, `_006` (o) | HL-MGCP §8 | yes | phase currents A, B, C: valid taken over, invalid discarded, each phase on its own | ma: one sub-test per phase |
| `ATC_MGCP_SCE6_PT_MAACVoltage_001`, `_003`, `_005`, `_007`, `_009`, `_011`; `_NT_…_002`, `_004`, `_006`, `_008`, `_010`, `_012` (o) | HL-MGCP §8 | yes | voltages A-N, B-N, C-N, A-B, B-C, C-A: valid taken over, invalid discarded | ma: one sub-test per voltage; the phase-to-phase three go to the raw box topics only |
| `ATC_MGCP_SCE7_PT_MAFrequency_001`, `_NT_…_002` (o) | HL-MGCP §8 | yes | frequency: valid taken over, invalid discarded | ma |

The `…_GCP…` ids of HL-MGCP (18) test a grid connection point as device
under test. The bridge takes that role since S9b; they are in §3a.

## 3a. MGCP — Grid Connection Point as device under test (18 ids)

The bridge serves the home's grid meter to the box on its own entity of type
`GridConnectionPointOfPremises` (S9b, `s9b-guard-spec.md`; owner decisions
E1–E11, 2026-12-21). Status marks are those of HL-MGCP §6.13 Table 11, our
reading: a data point's tests count once it is supported. The ids are
written as in the specification. Every id is one positive test (`PT`); the
Spec column is HL-MGCP chapter 7 unless stated. The tests run through the
whole path: an MQTT message on a `GRID_*_TOPIC`, the coordinator, the real
controller, the pipe link and the fake box as Monitoring Appliance; the box
reads with the library's getters (`coordinator.TestATC_MGCP_GCP`, the list in
`internal/conformance/testdata/coverage.tsv`).

| Test ID | Spec | Applies to us | Short summary (own words) | Planned test (slice) |
| --- | --- | --- | --- | --- |
| `ATC_MGCP_COM_PT_GCPNotification_001` (r → m) | HL-MGCP §7 | yes | a changed power value reaches a box that subscribed to the measurement | gcp: five samples arrive, the box holds a subscription (S9b) |
| `ATC_MGCP_COM_PT_GCPPolling_001` (r) | HL-MGCP §7 | yes | a box that reads the measurement list gets the power in each answer | gcp: five reads (back to back, not at the tester's interval) |
| `ATC_MGCP_SCE1_PT_GCPPowerLimitFactor_001` (o) | HL-MGCP §7 | no — not served | the PV feed-in limitation factor is offered | `not-applicable` (E4) |
| `ATC_MGCP_SCE2_PT_GCPTotalActivePower_001` (m) | HL-MGCP §7 | yes | total power, positive consumed, negative produced | gcp: +4200 W, −3100 W as fed |
| `ATC_MGCP_SCE3_PT_GCPTotalFeedInEnergy_001`, `_002` (m) | HL-MGCP §7 | yes | feed-in energy, negative on the wire, while consuming and while producing | gcp: counter in kWh arrives in Wh, negative |
| `ATC_MGCP_SCE4_PT_GCPTotalConsumedEnergy_001`, `_002` (m) | HL-MGCP §7 | yes | consumed energy, positive, while consuming and while producing | gcp: counter in kWh arrives in Wh |
| `ATC_MGCP_SCE5_PT_GCPActiveACCurrent_001`, `_002`, `_003` (r) | HL-MGCP §7 | yes | phase currents A, B, C, consumed and produced | gcp: one sub-test per phase |
| `ATC_MGCP_SCE6_PT_GCPACVoltage_001`, `_002`, `_003` (r) | HL-MGCP §7 | yes | voltages A-N, B-N, C-N | gcp: one sub-test per phase |
| `ATC_MGCP_SCE6_PT_GCPACVoltage_004`, `_005`, `_006` (o) | HL-MGCP §7 | no — not served | voltages A-B, B-C, C-A | `not-applicable` (E4) |
| `ATC_MGCP_SCE7_PT_GCPFrequency_001` (o) | HL-MGCP §7 | no — not served | the frequency | `not-applicable` (E4) |

Not performable here: the 120 s bounds of the chapter 7 steps are a timeout
of the tester (HL-MGCP §6.6); in process the tests assert arrival. The
parameter-sheet statements (which scenarios the device declares) need our
filled sheet, which was not read.

## 4. MPC — Monitoring Appliance as device under test (34 ids)

Applies only against a device that acts as Monitored Unit; a control box is
none (facts §1). Kept because the owner chose MPC; proven with a fake
monitored unit only. Status marks and `PT`/`NT` as in §3, with total power
mandatory.

| Test ID | Spec | Applies to us | Short summary (own words) | Planned test (slice) |
| --- | --- | --- | --- | --- |
| `ATC_MPC_COM_PT_MAPolling_001` (r) | HL-MPC §8 | no — we subscribe | as MGCP | `not-applicable` |
| `ATC_MPC_COM_PT_MANotification_001` (r → m) | HL-MPC §8 | yes (lib) | as MGCP | ma |
| `ATC_MPC_SCE1_PT_MATotalActivePower_001`, `_NT_…_002` (m) | HL-MPC §8 | yes | total power: valid taken over, invalid discarded | ma |
| `ATC_MPC_SCE1_PT_MAPhaseActivePower_001`, `_003`, `_005`; `_NT_…_002`, `_004`, `_006` (o) | HL-MPC §8 | yes | power per phase A, B, C | ma: the only source of `evcc/grid/power_l1..3` |
| `ATC_MPC_SCE2_PT_MATotalConsumedEnergy_001`, `_NT_…_002` (o) | HL-MPC §8 | yes | consumed energy | ma |
| `ATC_MPC_SCE2_PT_MATotalProducedEnergy_001`, `_NT_…_002` (o) | HL-MPC §8 | yes | produced energy | ma |
| `ATC_MPC_SCE3_PT_MAActiveACCurrent_001`, `_003`, `_005`; `_NT_…_002`, `_004`, `_006` (r) | HL-MPC §8 | yes | phase currents | ma |
| `ATC_MPC_SCE4_PT_MAACVoltage_001`, `_003`, `_005`, `_007`, `_009`, `_011`; `_NT_…_002`, `_004`, `_006`, `_008`, `_010`, `_012` (o) | HL-MPC §8 | yes | the six voltages | ma |
| `ATC_MPC_SCE5_PT_MAFrequency_001`, `_NT_…_002` (o) | HL-MPC §8 | yes | frequency | ma |

## 5. Comparison with the EEBUS Tester page

`atc_catalog.tsv` is the extraction of 2026-12-21 from
<https://eebustester.com/eebus-tester-tests/> (464 rows; planning
scratchpad). Compared by id after adding the use-case part the page omits:

| Page tab | ATC ids on the page | Ids in the test specification (our role) | Difference |
| --- | --- | --- | --- |
| LPC Server | 37 | 43 | the page lacks `NT_CSLimited_001`, `NT_CSUnlCntrl_001`, `PT_CSConnection_003`, `PT_CSTransition1_001`, `PT_CSTransition8_001`, `PT_CSTransition11_001` — the six tests built on a rejected (negative) limit |
| LPP Server | 43 | 43 | none |
| MGCP client | 27 | 29 | the page lacks `MAPolling_001`, `MANotification_001` |
| MPC client | 32 | 34 | the same two |

Consequences:

- The S11 catalog is generated from the test specifications' id lists, not
  from the page; the page stays a cross-check. Plan §8 is corrected
  accordingly (counts 43 / 43 / 29 / 34). With S9b the 18 grid connection
  point ids of §3a join them.
- The page's one-line summaries were misleading in two places that drove
  plan decisions: "adjusts value" for `CSConnection_006` (the test expects
  the value **as sent**) and "changes state after Failsafe Duration expiry"
  for `CSTransition10_001` (the test accepts staying in failsafe). Both are
  resolved in facts §5.
- The page's `SHIP_…` and `SPINE_…` ids have no counterpart in the four
  use-case test specifications. The SHIP, SPINE and Pairing Service test
  specifications have been read since; their ids for our roles are in
  [`s11-transport-ids.md`](s11-transport-ids.md).
- HL-MPC also has 20 ids for the Monitored Unit, which is not a role of the
  bridge; they are not in the catalog.
- `ATC_LPP_COM_PT_CSConnection_007` runs five limit values in step 4, its
  HL-LPC namesake four (`s11-guard-spec.md` P2).
- Not compared: whether the page's ids for the tabs outside our role
  ("LPC client", "MGCP server", …) match the specifications.
