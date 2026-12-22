# S11 guard specification — ATC catalog, replay, fuzz (2026-12-22)

> **Specification notice.** The EEBus specifications this note refers to are
> © EEBus Initiative e.V. (Cologne). They are not included in this repository
> and can be obtained from <https://www.eebus.org>. Statements about them are
> **our reading in our own words**; only passages in quotation marks next to a
> document, version and section or requirement id are verbatim. The test ids
> are the specifications'; for the steps, values and verdicts of a test, read
> the test specification itself.

Slice: `test(conformance): ATC catalog, replay, fuzz` (plan §10, row S11; §8 b
and d). **The catalog proves coverage of the ids, not conformance**: the tests
are written from our reading of the test specifications, and no official
tester has run against the bridge (plan §8 b).

Read at: branch `feat/commissioning`, `0e4d814`. HL-LPC, HL-LPP, HL-MGCP,
HL-MPC V1.0.2 (the four documents of `conformance-catalog.md`, read from the
untracked `spec/`); eebus-go v0.8.0-sukramj.2, ship-go v0.7.0-sukramj.1,
spine-go v0.8.0-sukramj.1 in the module cache (the `replace` lines of
`go.mod`); Go 1.27.5 (`cmd/go` source of the toolchain in use);
`notes/s10-guard-spec.md` as it stood untracked on 2026-12-22 (§5 "Trace file
format"). Library paths below are relative to the module root; repository
paths without a directory are in `internal/cs` (`cs.go`, `cs_test.go`) or
`internal/eebus` (`box_test.go`, `grid_test.go`, `events.go`), as the context
says.

Every statement is **measured** (read from the named source or produced by
the named command) unless it is marked *inferred* or *unverified*. Labels:
this note's settled defaults are **D1…D14**, its owner decisions **G1…G6**
(not the `G10…G20` of the S10 note). Findings are **F-a…F-l**.

## 1. Scope and settled defaults

S11 delivers four things: the catalog and coverage files with their gate
(§2, §3), the classification of every id with the tests still to write (§4,
§5), the replayer with one recorded fake-box session (§6), and the fuzz
targets with their CI run (§7, §8).

Settled here (technical; not owner decisions):

- **D1** The catalog is the ids of the four High-Level Test Specifications
  **for the roles the bridge takes**: 167 (§2). Ids of other roles are
  counted in §2 and stay out of the files.
- **D2** An id is bound to a test by a row of `coverage.tsv`, and the gate
  takes its evidence from **a real run without `-race`**: the bound test must
  report `pass`, and neither it nor any of its subtests may report `skip`
  (§3). A name, a comment or a list in another test proves nothing.
- **D3** The name of a bound test contains the id. For LPC and LPP the
  binding evidence is a step sequence on the state machine
  (`internal/cs`, `TestATC_LPC/<id>`, `TestATC_LPP/<id>`); a test through the
  fake box is added as further evidence (`also`) where the wire decides
  (error number, value read back, restart, heartbeat). Whether that is
  enough for an id is G2.
- **D4** A test that ends in `finding()` cannot be evidence: it skips
  without `EEBUS_TEST_FINDINGS` and fails with it (`rig_test.go:183`). An
  accepted finding gets its own test, outside the id's test (B6).
- **D5** Class `library` stays defined and is used by **no** id of the 167:
  every one of them has an observable at the state machine or at the fake
  box, and a library's own unit test is weaker evidence than that. It is the
  class for SHIP and SPINE test ids, should they join the catalog (G5).
- **D6** `TestATC_Coverage` in `internal/eebus` (`grid_test.go:475`) and in
  `internal/coordinator` (`gridmeter_test.go:586`) are replaced by the gate
  and deleted with it; `notApplicableGCP` (`gridmeter_test.go:469-475`)
  moves into `coverage.tsv`.
- **D7** The recorded fake-box session is recorded **in the pipe** as
  `spine` records (S10 §5, item 4 leaves the choice to S11): no SHIP, no
  multicast, a fake clock for `t`. `ShipBox` is not needed by S11.
- **D8** The replayer feeds through `DeviceRemote.HandleShipPayloadMessage`
  of a device set up with `SetupRemoteDevice` (§6.1), rewrites
  `msgCounterReference` (§6.3), drives the controller's clock from `t`
  (§6.4) and compares settled snapshots at the lines the golden names
  (§6.5).
- **D9** The golden writes the bridge's own SKI as `<own>`: the test
  certificate is generated per run (`eebus.NewCertificate`), and a private
  key in `testdata` is not wanted.
- **D10** Fuzz targets live beside the code they fuzz; seeds are inline
  `f.Add` calls plus committed regression inputs under
  `testdata/fuzz/<Name>/`; `go test` always runs the seeds.
- **D11** `make fuzz` runs each target for `FUZZTIME` (default `10s`),
  one target per invocation; whether CI runs it is G4.
- **D12** `make test` gets the CI's `-timeout=120s` (`ci.yml:87`, `:92`;
  `Makefile` has 60 s): the gate compiles and runs three packages inside one
  test.
- **D13** The catalog carries the specification's mark (`m`, `r`, `o`,
  `o/m`) in `status`; what the bridge does about an id is in
  `coverage.tsv` only.
- **D14** Data sets (HL-LPC/HL-LPP §6.11.2, our arithmetic on the declared
  ranges, §4.1) are constants in the test files, with the formula in the
  comment, not computed from configuration at run time.

## 2. Catalog

### 2.1 Counts

Measured on 2026-12-22 by extracting every token of the form
`ATC_<UC>_<grp>_<PT|NT>_<name>_<nnn>` from the text of the four test
specifications and sorting by the actor in the name:

| Specification | Role | Ids | In the catalog |
| --- | --- | --- | --- |
| HL-LPC | Controllable System (`…_CS…`) | **43** | yes |
| HL-LPP | Controllable System | **43** | yes |
| HL-MGCP | Monitoring Appliance (`…_MA…`) | **29** | yes |
| HL-MGCP | Grid Connection Point (`…_GCP…`) | **18** | yes (S9b) |
| HL-MPC | Monitoring Appliance | **34** | yes |
| | **total** | **167** | |
| HL-LPC, HL-LPP | Energy Guard (`…_EG…`) | 8 each | no — the box's role |
| HL-MPC | Monitored Unit (`…_MU…`) | 20 | no — not a role of the bridge; `conformance-catalog.md` does not count them |

The plan's 43 + 43 + 29 + 34 = 149 (§8 b, §10) is the figure before S9b; the
gate pins **167**. Tokens that are not test cases and are left out: the
naming examples (`…_CSExample_…`, `…_MAExample_001`, `…_MAPhaseA_001`) and
one spelling without the actor prefix in each of HL-LPC and HL-LPP
(`ATC_LPC_INS1_PT_Transition1…`; where in the document it stands was not
looked up).

`spec/` now also holds test specifications for SHIP (V1.0.0), SPINE (V1.1.0)
and the SHIP Pairing Service (V1.0.0); `conformance-catalog.md:247-249` says
they were not there. A first extraction finds 33, 32 and 40 distinct tokens
of the form `TC_SHIP_…`, `TC_SPINE_…`, `TC_SPS_…` — **unverified** as a list
of test cases (a pattern count, the documents were not read). See G5.

### 2.2 `internal/conformance/testdata/atc_catalog.tsv`

Tab-separated, UTF-8, `\n`. Lines starting with `#` are comments. The header
comment repeats the specification notice of this note word for word, then:

```
# Summaries are ours, one line each, in our own words. No specification text.
spec	test_id	status	summary
HL-LPC	ATC_LPC_COM_PT_CSHeartbeat_001	m	the system sends its heartbeat at least every 60 s
```

- `spec`: `HL-LPC`, `HL-LPP`, `HL-MGCP`, `HL-MPC`.
- `test_id`: unique in the file; `^ATC_(LPC|LPP|MGCP|MPC)_(COM|INS[12]|SCE[1-7])_(PT|NT)_(CS|MA|GCP)[A-Za-z0-9]+_[0-9]{3}$`.
- `status`: the mark of the specification's applicability table for the
  role (HL-LPC §6.13: the marks of the 43 ids are in §4.2; HL-MGCP §6.13
  Table 11 for the GCP ids, §4.5). For HL-LPP, the MA ids of HL-MGCP and
  HL-MPC the marks are transcribed from the documents by whoever writes the
  file (`conformance-catalog.md` has them per group); they were **not
  re-read per row** for this note.
- `summary`: from `conformance-catalog.md`, at most one sentence, ours.

Rows are generated from the documents the way §2.1 was measured, never typed
from the grouped rows of `conformance-catalog.md` (that note abbreviates id
ranges: only 83 full ids are spelled out in it).

### 2.3 `internal/conformance/testdata/coverage.tsv`

Same conventions and the same header notice.

```
test_id	class	evidence	note
ATC_LPC_COM_NT_CSConnection_001	test	internal/cs:TestATC_LPC/ATC_LPC_COM_NT_CSConnection_001	
ATC_LPC_COM_NT_CSConnection_001	also	internal/eebus:TestBox_ATC_LPC_COM_NT_CSConnection_001	active limit instead of the deactivation
ATC_LPC_COM_PT_CSUnlCntrl_003	not-applicable		the bridge's entity is a CEM
ATC_LPC_COM_PT_CSConnection_009	open		missing: a power cycle of bridge and box over real SHIP
```

| `class` | `evidence` | `note` | Rows per id |
| --- | --- | --- | --- |
| `test` | `<package dir>:<Test>[/<subtest>…]`, the name as `go test -json` prints it; contains `test_id` | free | exactly one of `test`, `library`, `not-applicable`, `open` |
| `library` | `<module>@<version>:<file>:<TestName or Suite.Method>` | what the upstream test asserts, ours | as above |
| `not-applicable` | empty | the reason, at least 20 characters | as above |
| `open` | empty | starts with `missing: ` and names the input | as above |
| `also` | as `test`, the name need not contain the id | what it adds | any number, only beside `test` or `open` |

An `also` row is held to the same run evidence as a `test` row: it must pass
and must not skip. The classes of §4 map as: *covered* and *new* → `test`.

## 3. Gate

Package `internal/conformance`, test files only (plus `doc.go`). No library
import.

### 3.1 How an id is bound to a test that runs

`go test` cannot tell from a name whether a test ran: subtests are created
at run time, and a skipped test still "exists". Measured on this branch,
`go test -json -run ATC ./internal/eebus/ ./internal/coordinator/` without
`-race`: 89 passes and **one skip, `TestBox_ATC_LPC_COM_PT_CSTransition5_001`**
— a test that carries an id in its name and has never passed in any CI run
(F-a). With `-race` — read from the call sites, the race run was not
repeated for this note — all 61 subtests of `TestATC_MGCP_MA` and
`TestATC_MPC_MA`, all 13 of `TestATC_MGCP_GCP` and two box tests skip
(`eebustest.SkipLibraryRace`: `grid_test.go:51`, `gridmeter_test.go:292`,
`box_test.go:273`, `:300`); they run only in the second pass of
`Makefile`/`ci.yml:88-92`.

So the gate runs the bound tests itself:

```
go test -json -count=1 -timeout=100s -run ATC <dirs>
```

from the module root (the directory of `go env GOMOD`), without `-race`,
with the inherited environment. `<dirs>` are the distinct package
directories of the `test` and `also` rows, never `internal/conformance`.
The `go` binary is the one that runs the gate: `cmd/go` puts `$GOROOT/bin`
first in `PATH` for test binaries (`cmd/go/internal/test/test.go:92`,
`:1676`; `cmd/go/internal/base/env.go:29-45`). Every bound top-level test
name must match `ATC`, so one `-run` selects them all.

The output is a stream of events `{"Action","Package","Test"}`. For a row
with evidence `<dir>:<name>`:

1. there is an event `pass` for `<module>/<dir>` and `<name>`;
2. there is no event `skip` or `fail` for `<name>`, for any parent of it, or
   for any test whose name starts with `<name>/`;
3. for a `test` row, `<name>` contains the id.

Rule 2 is what excludes a parent that passes while its children skip, and a
test that always skips.

What the gate **cannot** see: a test that carries the id, runs and asserts
nothing or the wrong thing. That is what §4 is for — every existing test was
read against the test specification — and what the bites of §5 are for.

Cost, measured warm on this machine (14 CPUs): 5.3 s for `internal/eebus`,
0.5 s for `internal/coordinator`. The cold compile of the non-race test
binaries on a CI runner is **unverified**; D12 gives the room. The nested run
competes for CPU with the race pass of the same packages; the box tests wait
with 1–5 s `eventually` timeouts (`box_test.go`, 9 call sites). If the gate
turns out flaky for that reason, the remedy is to run it after the race pass
(a second `go test ./internal/conformance/` step), not to weaken rule 2.

### 3.2 Tests

`gate.go` is not needed; the logic is a pure function in `gate_test.go`,
`check(catalog []Row, coverage []Cov, events []Event) []string`, so that it
can be tested with invented events.

| Test | Stimulus → expected | Source | Bite |
| --- | --- | --- | --- |
| `TestCatalog_Counts` | the catalog file → 43 / 43 / 29 / 18 / 34 ids per specification and actor, 167 in all; ids unique and well-formed; the header carries the notice (the sentence "not included in this repository" and "eebus.org") | §2.1 | delete one catalog row → red |
| `TestCoverage_Classified` | both files → every catalog id has exactly one classifying row; no row for an id outside the catalog; per class the fields of §2.3 | plan §8 b | **the plan's bite: delete one coverage row → red** |
| `TestCoverage_BoundTestsPass` | the nested run of §3.1 → rules 1–3 for every `test` and `also` row; the failure message names the id, the evidence and what was seen (`no event`, `skip`, `fail`) | D2 | put `t.Skip()` at the top of one bound subtest → red |
| `TestCoverage_NoStrayIDs` | the same run → every test or subtest whose name contains an id-shaped token is the evidence of a row for that id | D6 | add a subtest named after an id not in the catalog → red |
| `TestCheck_Rules` | invented events against a two-id catalog: pass → none; `skip` on the test → problem; parent `pass` with a child `skip` → problem; no event → problem; `fail` → problem; evidence name without the id → problem; `not-applicable` with empty note → problem; `open` without `missing: ` → problem; an id with two classifying rows → problem | §2.3, §3.1 | drop rule 2's child check → the "parent passes, child skips" case red |
| `TestCoverage_LibraryRows` | every `library` row → the module directory (`go list -m -f '{{.Dir}}' <module>`) holds the file and the file declares the function. No row today (D5): the test passes with zero rows and is exercised by `TestCheck_Rules`' sibling case with a row pointing at `github.com/enbility/spine-go …spine/heartbeat_manager_test.go:Test_HeartbeatSuccess` | D5 | misspell the function in that case → red |

`TestCoverage_BoundTestsPass` and `TestCoverage_NoStrayIDs` share one nested
run (`sync.OnceValues`). They are **not** skipped under `-race` and not under
`-short`.

## 4. Classification

### 4.1 Conventions

**Classes.** *covered* — an existing test is bound and, read against the
test specification, checks what the id asks; *new* — a test has to be
written or an existing one extended before the id can be bound;
*not-applicable*; *open*. Counts are in §4.7.

**Numbers.** The state-machine tests use `cfg()` of `cs_test.go:31-38`
(failsafe consumption 4200 W, failsafe production 0 W, failsafe duration 2 h,
production nominal max 10000 W) and `t0`; the box tests use the rig
(`rig_test.go`: consumption nominal max 11000 W, production nominal max
10000 W, failsafe consumption 4200 W, failsafe duration 2 h).

**Data sets** (HL-LPC and HL-LPP V1.0.2 §6.11.2, our arithmetic; delta is
5 % of the declared range). Declared ranges: 0 … 11000 W for the consumption
limit, 0 … 10000 W for the production limit (owner,
`s5-s6-guard-spec.md:295-296`).

| Set | LPC (W) | LPP on the wire (W) | LPP magnitude in `cs` |
| --- | --- | --- | --- |
| `_01` | 0 | 0 | 0 |
| `_02` | 550 | −500 | 500 |
| `_03` | 5500 (free choice) | −5000 (free choice) | 5000 |
| `_04` | 10450 | −9500 | 9500 |
| `_05` | 11550 | −10500 | 10500 |
| `_06` (invalid) | −1000 | +1000 | `Limit.Value` −1000 |

The adapter turns the LPP wire value into a magnitude and a positive wire
value into a negative, hence invalid, one (`limitreader.go:96`;
`TestPendingLimit`, `pending_test.go:74-79`). Limit duration: 60 s
(`APCL_DUR_01`) or none (`_02`). Failsafe duration: 1 h 54 min (`_DUR_01`,
below the 2 h minimum), 3 h (`_DUR_02`, our choice), 25 h 12 min (`_DUR_03`,
1.05 × 24 h). Failsafe **limit** values FCAPL/FPAPL `_01…_05` need a declared
range the owner has not given: G1. Until then the rows below use the limit's
range: consumption {0, 550, 5500, 10450, 11550}, production (not negated on
the wire — HL-LPP §6.11: valid values are ≥ 0; `events.go:196-200`)
{0, 500, 5000, 9500, 10500}; invalid −1000 for both.

**Notation** for the state-machine sequences, times in seconds after `t0`:
`HB@10` — `Heartbeat`; `W@20(5500 on, 60 s)` — `ApproveLimit` and, on ACK,
`LimitReceived` (`harness.write`, `cs_test.go:64-71`) with
`Limit{Value: 5500, Active: true, Duration: 60 s, HasDuration: true}`;
`C@30{cons v}` / `{dur d}` — `ApproveConfig` and, on ACK, `SetFailsafe`;
"at +130 FS" — `Status` at that time. States: I init, L limited, UC
unlimited/controlled, FS failsafe, UA unlimited/autonomous. A message shape
of the specification (MSG_01…17) reaches the machine as the merged limit
(`pendingLimit`, `pending.go`; all 17 shapes are tested through the box in
`TestBox_LimitShapes_LPC/_LPP`, `shapes_test.go:48-125`), so a sequence names
the merged limit and the shape it stands for.

Evidence is written `<last path element>:<test>`; `cs:` is `internal/cs`,
`eebus:` `internal/eebus`, `coordinator:` `internal/coordinator`.

### 4.2 HL-LPC, Controllable System (43)

| Id (mark) | Class | Evidence | Existing test, judged | Sequence and expectation (our words) | Bite |
| --- | --- | --- | --- | --- | --- |
| `ATC_LPC_COM_PT_CSHeartbeat_001` (m) | new | `eebus:TestBox_ATC_LPC_COM_PT_CSHeartbeat_001` (rewritten) | `box_test.go:333-336` asserts one heartbeat within 2 min (`HeartbeatSeen`); the id asks for five with no gap above 60 s — **insufficient** (F-d) | B1: the box records the receipt time of every heartbeat notify of the bridge; after five, the longest gap is ≤ 60 s (expected ≈ 2 s: timeout 4 s − 2 s, `spine-go: spine/heartbeat_manager.go:118-126`). `HEARTBEAT_TIMEOUT` ≤ 60 s is already refused above (`config/validate.go:171-173`, `validate_test.go:77`) | `eebus/service.go:104`: pass `0` as heartbeat timeout → no heartbeat is started → red |
| `ATC_LPC_COM_NT_CSConnection_001` (m) | new | `cs:TestATC_LPC/ATC_LPC_COM_NT_CSConnection_001` | `box_test.go:32-53` sends an **active** limit of 6000 and ends in `limited`; the id uses a deactivation (MSG_16) and ends in unlimited/controlled. Same rule, other message and end state → kept as `also` | W@10(5500 off) → NACK `no preceding heartbeat`, I, effective 4200 · HB@20 · W@30(5500 off) → ACK, UC, effective none | `cs.go:208-209`: remove the case → step 2 is ACKed → red |
| `ATC_LPC_COM_PT_CSConnection_002` (m) | new | `cs:TestATC_LPC/ATC_LPC_COM_PT_CSConnection_002` | none by id; `TestApproveConfig` (`cs_test.go:386`) has the not-controlled verdict without the sequence | HB@10 · C@20{cons 5500} → NACK `no heartbeat and limit received` · W@30(5500 off) → ACK, UC · C@40{cons 5500} → ACK; after `SetFailsafe` `Status.Failsafe` = 5500 | `cs.go:268-270`: remove the switch → step 3 ACK → red |
| `ATC_LPC_COM_PT_CSConnection_003` (m) | new | `cs:TestATC_LPC/ATC_LPC_COM_PT_CSConnection_003` | `box_test.go:78-97` writes value + active (MSG_06; the id allows MSG_14 or MSG_16) and stops after step 3: steps 4 and 5 (failsafe limit −1000 W refused, valid one accepted) are **not checked** (F-c). Extended as `also` (B2) | two runs, (−1000 on) for MSG_14 and (−1000 off) for MSG_16: HB@10 · W@20 → NACK `invalid limit`, **UC** · C@30{cons −1000} → NACK `invalid` · C@40{cons 5500} → ACK | `cs.go:214-216`: remove → the NACKed write no longer counts, state stays I → red at step 3 |
| `ATC_LPC_COM_PT_CSConnection_004` (m) | new | `cs:TestATC_LPC/ATC_LPC_COM_PT_CSConnection_004` | none by id | HB@10 · C@20{dur 3 h} → NACK `no heartbeat and limit received` · W@30(5500 off) → ACK, UC | `cs.go:268`: drop the operand `!lpc && !lpp` → step 3 ACK → red |
| `ATC_LPC_COM_PT_CSConnection_005` (m) | covered | `eebus:TestBox_ATC_LPC_COM_PT_CSConnection_005` | `box_test.go:272-292`: NACK 7, the box reads 24 h, 24 h persisted — the second permitted outcome of step 5. **Sufficient.** Deviations that do not touch the checked rule: step 3 is an active limit instead of MSG_16; 25 h instead of FCAPL_DUR_03 = 25 h 12 min. Skips under `-race` | `also` `cs:TestATC_LPC/ATC_LPC_COM_PT_CSConnection_005`: HB@10 · W@20(5500 off) ACK · C@30{dur 25 h 12 min} → NACK `invalid`, `ClampDuration` true | existing: drop the clamp (`events.go:177-182`) → the box reads the old value → red |
| `ATC_LPC_COM_PT_CSConnection_006` (o) | new | `cs:TestATC_LPC/ATC_LPC_COM_PT_CSConnection_006` | none; `box_test.go:20-25` calls it not performable for lack of a limit-constraints setter — **mistaken** (F-e): the id only compares the stated value with the value sent, the range is a declaration (HL-LPC §6.11.2) the owner has made (`s5-s6-guard-spec.md:295-296`) | HB@10 · W@20(11550 on) → ACK, L, `Stored.Value` 11550, no duration, effective 11550 · `also` B3: the box reads 11550 back | `cs.go:235`: do not assign `uc.stored` → stored value differs → red |
| `ATC_LPC_COM_PT_CSConnection_007` (m) | new | `cs:TestATC_LPC/ATC_LPC_COM_PT_CSConnection_007` | none (see _006) | four runs, v ∈ {550, 5500, 10450, 11550}: HB@10 · W@20(5500 off) → ACK, UC · W@30(v on) → ACK, L, `Stored.Value` v, effective v · `also` B3 | `cs.go:511-513` (T9): remove → stays UC → red |
| `ATC_LPC_COM_PT_CSConnection_008` (m) | new | `cs:TestATC_LPC/ATC_LPC_COM_PT_CSConnection_008` | `TestApproveConfig` (`cs_test.go:386`) has the range verdicts, not the values taken over | pre UC · step 1, five runs v ∈ FCAPL_01…05 (G1): C@30{cons v} → ACK, `Status.Failsafe` = v · step 2: C{dur 1 h 54 min} → NACK `invalid`, no clamp; C{dur 3 h} → ACK, `Status.Duration` 3 h; C{dur 25 h 12 min} → NACK `invalid`, `ClampDuration` true | `cs.go:276`: drop `d < MinFailsafeDuration` → 1 h 54 min ACK → red |
| `ATC_LPC_COM_PT_CSConnection_009` (r) | open | — | none | **missing: a power cycle of the deployed bridge and of a box over real SHIP** (plan §8 c or S14). In-process part as `also` (B7): a new controller on the same `DATA_DIR` and a new box; HB, MSG_16 → ACK, UC | — |
| `ATC_LPC_COM_PT_CSInit_001` (m) | new | `cs:TestATC_LPC/ATC_LPC_COM_PT_CSInit_001` | rule in `TestT1StartsInInitWithTheFailsafeLimit` (`cs_test.go:81`), not by id | `New` · at +0 and +119 s: I, effective {active, 4200}, `Stored.Active` false | `cs.go:165`: start in `UnlimitedAutonomous` → red |
| `ATC_LPC_COM_PT_CSInit_002` (m) | new | `cs:TestATC_LPC/ATC_LPC_COM_PT_CSInit_002` | none by id | HB@10 · still I, `Stored.Active` false, `Status.Failsafe` 4200, `Status.Duration` 2 h (the configured presets) · `also` B4: a fresh `DATA_DIR`, the box reads limit inactive, failsafe limit 4200, duration 2 h | B4: `controller.go:148` region, start the machine with a zero preset → red |
| `ATC_LPC_COM_PT_CSInit_003` (r) | covered | `eebus:TestBox_ATC_LPC_COM_PT_CSInit_003` | `box_test.go:235-266`: failsafe limit and duration written, bridge restarted on the same directory, the box reads both back. **Sufficient** for what the id checks (steps 11, 12). Deviations: step 3 is an active limit; steps 9–10 (heartbeat and MSG_16 after the restart) are left out, so the read happens in init | optional hardening: after the restart HB and W(5500 off) → UC, then read | existing: skip `Store.Load` → red |
| `ATC_LPC_COM_NT_CSLimited_001` (m) | new | `cs:TestATC_LPC/ATC_LPC_COM_NT_CSLimited_001` | rule in `TestInvalidLimitIsDeniedButCountsAsWritten` (`cs_test.go:331`), not from `limited` | pre L (HB@10 · W@20(5500 on)) · `Stored.Active` true · two runs W@30(−1000 on) / (−1000 off) → NACK `invalid limit`, L, `Stored` unchanged {5500, on}. The seven shapes differ only in the adapter's merge (`TestPendingLimit`) | `cs.go:202-203`: remove → ACK → red |
| `ATC_LPC_COM_PT_CSLimited_002` (m) | new | `cs:TestATC_LPC/ATC_LPC_COM_PT_CSLimited_002` | `TestLimitWriteWindow` (`cs_test.go:361`) has the verdict, not "stays limited" nor the heartbeat after it (F-h) | HB@10 · W@20(5500 on) → L · HB@30 · W@120(5500 on) → ACK · HB@125 · L at +125 | `cs.go:438`: drop `m.controlled(uc) \|\|` → step 6 NACK → red |
| `ATC_LPC_COM_NT_CSUnlCntrl_001` (m) | new | `cs:TestATC_LPC/ATC_LPC_COM_NT_CSUnlCntrl_001` | none by id | pre UC (HB@10 · W@20(5500 off)) · `Stored.Active` false · W@30(−1000 on) → NACK `invalid limit`, UC | `cs.go:202-203` (as _CSLimited_001) |
| `ATC_LPC_COM_PT_CSUnlCntrl_002` (r) | new | `eebus:TestBox_ATC_LPC_COM_PT_CSUnlCntrl_002` (extended) | `box_test.go:181-194` reads the nominal max with its value (step 2). Step 1 — the *other* characteristic is not offered — is **not checked** | B5: the bridge's ElectricalConnection characteristics hold exactly one nominal-max entry, of type contractual…NominalMax, value 11000; none of type power…NominalMax (`eebus-go: usecases/cs/lpc/public.go:398-400`) | skip `SetConsumptionNominalMax` (existing bite) |
| `ATC_LPC_COM_PT_CSUnlCntrl_003` (r) | not-applicable | — | — | the bridge's entity is a CEM (`eebus/service.go:93`); the id is for a CS that is not one (HL-LPC §8.2.5 Table 39) | — |
| `ATC_LPC_COM_PT_CSFS_001` (m) | new | `cs:TestATC_LPC/ATC_LPC_COM_PT_CSFS_001` | window from unlimited/autonomous only in `TestLimitWriteWindow`; not from failsafe (F-h) | pre FS (HB@10 · W@20(5500 off) · at +130 FS) · HB@200 · W@290(5500 off) → NACK `no preceding heartbeat`, FS · C@291{cons 5500} → NACK · C@291{dur 3 h} → NACK · HB@292 · W@293(5500 off) → ACK, UC · HB@350 · C@460{cons 5500} → ACK | `cs.go:438`: drop `&& now.Sub(m.lastHeartbeat) <= LimitWriteWindow` → step 4 ACK → red |
| `ATC_LPC_COM_PT_CSFS_002` (m) | new | `cs:TestATC_LPC/ATC_LPC_COM_PT_CSFS_002` | rules in `TestT6FailsafeStaysWithoutHeartbeat`, `TestT6bExitAfterDurationSwitch` (`cs_test.go:232`, `:241`) | pre FS since +130 · (a) `ExitAfterDuration` false: at +130 s + 2 h + 1 s FS, effective 4200 · (b) true: at +130 s + 2 h − 1 s FS; at +130 s + 2 h UA, effective none | `cs.go:485-486`: drop the duration comparison → (b) leaves at once → red |
| `ATC_LPC_COM_PT_CSFS_003` (m) | new | `cs:TestATC_LPC/ATC_LPC_COM_PT_CSFS_003` | none by id | pre FS · `Stored.Active` false · HB@200 · C@230{dur 3 h} → NACK `no heartbeat and limit received`, FS | `cs.go:268-270` |
| `ATC_LPC_COM_NT_CSUnlAuto_001` (o/m) | new | `cs:TestATC_LPC/ATC_LPC_COM_NT_CSUnlAuto_001` | `TestLimitWriteWindow` covers step 4's verdict | pre UA (no heartbeat, at +120 UA) · HB@130 · W@220(5500 off) → NACK, UA · C@221{cons 5500} → NACK · HB@222 · W@223(5500 off) → ACK, UC · HB@280 · C@390{cons 5500} → ACK | `cs.go:438` (as _CSFS_001) |
| `ATC_LPC_COM_PT_CSUnlAuto_002` (o) | open | — | none | **missing: the measured consumption of a device that enforces the limit** — the bridge publishes the limit and enforces nothing (facts §5, C2). Step 2 as `also` `cs:TestATC_LPC/ATC_LPC_COM_PT_CSUnlAuto_002`: pre UA · `Stored.Active` false, effective none | — |
| `ATC_LPC_COM_PT_CSTransition1_001` (m) | new | `cs:TestATC_LPC/ATC_LPC_COM_PT_CSTransition1_001` | claimed in the comment of `box_test.go:78` with MSG_06 instead of MSG_14 | HB@10 · W@20(−1000 on) → NACK `invalid limit`, UC | `cs.go:214-216` |
| `ATC_LPC_COM_PT_CSTransition1_002` (m) | new | `cs:TestATC_LPC/ATC_LPC_COM_PT_CSTransition1_002` | rule in `TestT2…` (`cs_test.go:94`) | two runs (5500 off) / (5500 off, 60 s): HB@10 · W@20 → ACK, UC | `cs.go:476`: remove the T2 case → stays I → red |
| `ATC_LPC_COM_PT_CSTransition2_001` (m) | new | `cs:TestATC_LPC/ATC_LPC_COM_PT_CSTransition2_001` | none by id | three runs v ∈ {550, 5500, 10450}: HB@10 · W@20(v on, 60 s) → ACK, L, `Until` = +80 s | `cs.go:511-513` |
| `ATC_LPC_COM_PT_CSTransition3_001` (o/m) | new | `cs:TestATC_LPC/ATC_LPC_COM_PT_CSTransition3_001` | rule in `TestT3InitReleasesAfter120s` (`cs_test.go:127`) | no heartbeat · at +119 I · at +120 and +130 UA, effective none | `cs.go:477`: remove the T3 case → stays I → red |
| `ATC_LPC_COM_PT_CSTransition3_002` (o/m) | new | `cs:TestATC_LPC/ATC_LPC_COM_PT_CSTransition3_002` | as above | HB@10 · at +119 I · at +130 UA | `cs.go:477` |
| `ATC_LPC_COM_PT_CSTransition4_001` (m) | new | `cs:TestATC_LPC/ATC_LPC_COM_PT_CSTransition4_001` | rule in `TestT9T10…` (`cs_test.go:286`) | pre UC · three runs: W@30(v on, 60 s) → ACK, L | `cs.go:511-513` |
| `ATC_LPC_COM_PT_CSTransition5_001` (m) | new | `cs:TestATC_LPC/ATC_LPC_COM_PT_CSTransition5_001` | `box_test.go:299-330` **never passes**: it ends in `finding()` → SKIP without `EEBUS_TEST_FINDINGS`, FAIL with it, SKIP under `-race` (F-a). Split (B6) and kept as `also` | pre UC, last heartbeat +10 · at +129 UC · `NextDeadline(+129)` = +130 · at +130 FS, effective 4200, `Since` +130 | `cs.go:463-471`: remove T4 → stays UC → red |
| `ATC_LPC_COM_PT_CSTransition6_001` (m) | new | `cs:TestATC_LPC/ATC_LPC_COM_PT_CSTransition6_001` | rule in `TestT11DurationExpiry` (`cs_test.go:297`) | pre L (HB@10 · W@20(5500 on)) · W@30(5500 on, 60 s) → ACK, L, `Until` +90 · HB@60 · at +89 L · at +90 UC, `Stored` {5500, off, no duration} (optional step 3), `TakeDeactivations` names LPC | `cs.go:520-523`: remove T11 → stays L → red |
| `ATC_LPC_COM_PT_CSTransition6_002` (m) | new | `cs:TestATC_LPC/ATC_LPC_COM_PT_CSTransition6_002` | rule in `TestT9T10…` | pre L · two runs W@30(5500 off) / (5500 off, 60 s) → ACK, UC | `cs.go:516-517`: remove T10 → stays L → red |
| `ATC_LPC_COM_PT_CSTransition7_001` (m) | new | `cs:TestATC_LPC/ATC_LPC_COM_PT_CSTransition7_001` | rule in `TestT4…` and `TestSetFailsafeAppliesInFailsafe` (`cs_test.go:147`, `:416`) | pre L, last heartbeat +10 · three runs v ∈ FCAPL_02…04 (G1): C@30{cons v} → ACK, `SetFailsafe` · at +129 L · at +130 FS, effective v | `cs.go:298`: do not take the consumption value over → effective 4200 → red |
| `ATC_LPC_COM_PT_CSTransition8_001` (m) | new | `cs:TestATC_LPC/ATC_LPC_COM_PT_CSTransition8_001` | rule in `TestInvalidLimitIsDeniedButCountsAsWritten` | pre FS · HB@200 · two runs W@210(−1000 on) / (−1000 off) → NACK `invalid limit`, UC | `cs.go:214-216` |
| `ATC_LPC_COM_PT_CSTransition8_002` (m) | new | `cs:TestATC_LPC/ATC_LPC_COM_PT_CSTransition8_002` | rule in `TestT2LimitLeavesFailsafe` (`cs_test.go:253`) | pre FS · HB@200 · three runs W@210(v off) → ACK, UC | `cs.go:476` |
| `ATC_LPC_COM_PT_CSTransition9_001` (m) | new | `cs:TestATC_LPC/ATC_LPC_COM_PT_CSTransition9_001` | as above | pre FS · HB@200 · three runs W@210(v on) → ACK, L, effective v | `cs.go:511-513` |
| `ATC_LPC_COM_PT_CSTransition10_001` (o/m) | new | `cs:TestATC_LPC/ATC_LPC_COM_PT_CSTransition10_001` | rules in `TestT6…`, `TestT6b…` | pre UC · C@30{dur 3 h} → ACK, `SetFailsafe` · at +130 FS · (a) exit false: at +130 s + 3 h + 130 s FS · (b) true: at +130 s + 3 h − 1 s FS, at +130 s + 3 h UA | `cs.go:486`: compare with `MinFailsafeDuration` instead of `m.cfg.FailsafeDuration` → (b) leaves after 2 h → red |
| `ATC_LPC_COM_PT_CSTransition10_002` (o/m) | new | `cs:TestATC_LPC/ATC_LPC_COM_PT_CSTransition10_002` | rule in `TestT5HeartbeatBackReleasesAfter120s` (`cs_test.go:178`) | pre FS · (a) one heartbeat, as the id's steps say: HB@200 · at +330 FS (the heartbeat is missing again from +320; staying is a permitted outcome) · (b) heartbeats kept up: HB@200, 250, 300 · at +319 FS · at +320 UA | `cs.go:481-482`: remove T5 → (b) stays FS → red |
| `ATC_LPC_COM_PT_CSTransition11_001` (o/m) | new | `cs:TestATC_LPC/ATC_LPC_COM_PT_CSTransition11_001` | none by id | pre UA · HB@130 · two runs W@140(−1000 on) / (−1000 off) → NACK `invalid limit`, UC | `cs.go:214-216` |
| `ATC_LPC_COM_PT_CSTransition11_002` (o/m) | new | `cs:TestATC_LPC/ATC_LPC_COM_PT_CSTransition11_002` | rule in `TestT7…` (`cs_test.go:271`) | pre UA · HB@130 · W@140(5500 off) → ACK, UC | `cs.go:501`: make the condition always true → stays UA → red |
| `ATC_LPC_COM_PT_CSTransition12_001` (o/m) | new | `cs:TestATC_LPC/ATC_LPC_COM_PT_CSTransition12_001` | `TestT7AutonomousToLimited` | pre UA · HB@130 · three runs W@140(v on) → ACK, L, effective v | `cs.go:501` (as _11_002) |
| `ATC_LPC_INS1_PT_CSTransition1_001` (o) | not-applicable | — | — | the bridge never refuses a valid limit for a reason of its own: its NACKs are an invalid value and a missing heartbeat (`cs.go:201-213`); the id is optional and tests a device-specific refusal | — |
| `ATC_LPC_INS2_PT_CSTransition1_001` (o) | not-applicable | — | — | the id is for a CS that is not on a CEM (HL-LPC §8.4) | — |

### 4.3 HL-LPP, Controllable System (43)

HL-LPP chapter 8 was compared with HL-LPC chapter 8 line by line after
substituting the names: the test cases are the same except for the sign
convention and **one** difference in the data (`CSConnection_007`, P2). Each
row below is its LPC row with kind `cs.LPP`, `ConfigWrite.Production`
instead of `.Consumption`, the magnitudes of §4.1, and the failsafe
production preset 0 W where the LPC row says 4200. An active production
limit is only applied with a production nominal max (`cs.go:206`, `:511`);
`cfg()` has one.

| Id (mark as LPC — not re-read per row, §9) | Class | Evidence | Difference from the LPC row |
| --- | --- | --- | --- |
| `ATC_LPP_COM_PT_CSHeartbeat_001` | new | `eebus:TestBox_ATC_LPP_COM_PT_CSHeartbeat_001` | the same heartbeat: one CEM entity carries both use cases (`eebus/service.go:93`); the test calls the helper of B1 and exists so that the id is bound to a run |
| `ATC_LPP_COM_NT_CSConnection_001` | new | `cs:TestATC_LPP/ATC_LPP_COM_NT_CSConnection_001` | as LPC with kind LPP |
| `ATC_LPP_COM_PT_CSConnection_002` | new | `cs:TestATC_LPP/ATC_LPP_COM_PT_CSConnection_002` | as LPC with kind LPP |
| `ATC_LPP_COM_PT_CSConnection_003` | new | `cs:TestATC_LPP/ATC_LPP_COM_PT_CSConnection_003` | `box_test.go:78-97` has an `/lpp` run under the LPC name; B2 gives it its own name. Wire +1000 W is the invalid limit, −1000 W the invalid failsafe value |
| `ATC_LPP_COM_PT_CSConnection_004` | new | `cs:TestATC_LPP/ATC_LPP_COM_PT_CSConnection_004` | as LPC with kind LPP |
| `ATC_LPP_COM_PT_CSConnection_005` | new | `cs:TestATC_LPP/ATC_LPP_COM_PT_CSConnection_005` | the failsafe duration minimum is one data point for both use cases (`cs.go:264-270`; `Box.WriteFailsafeDuration` has no kind); the existing box test writes it with LPC controlled. cs run with LPP only: HB@10 · W@20(5000 off) ACK · C@30{dur 25 h 12 min} → NACK, clamp. The LPC box test is `also` |
| `ATC_LPP_COM_PT_CSConnection_006` | new | `cs:TestATC_LPP/ATC_LPP_COM_PT_CSConnection_006` | as LPC with kind LPP |
| `ATC_LPP_COM_PT_CSConnection_007` | new | `cs:TestATC_LPP/ATC_LPP_COM_PT_CSConnection_007` | **five** runs: HL-LPP §8.2.2 lists APPL_01…05 for step 4, HL-LPC only APCL_02…05 (P2). Magnitudes {0, 500, 5000, 9500, 10500}; for 0: ACK, L, effective {active, 0} |
| `ATC_LPP_COM_PT_CSConnection_008` | new | `cs:TestATC_LPP/ATC_LPP_COM_PT_CSConnection_008` | as LPC with kind LPP |
| `ATC_LPP_COM_PT_CSConnection_009` | open | — | as LPC |
| `ATC_LPP_COM_PT_CSInit_001` | new | `cs:TestATC_LPP/ATC_LPP_COM_PT_CSInit_001` | as LPC with kind LPP |
| `ATC_LPP_COM_PT_CSInit_002` | new | `cs:TestATC_LPP/ATC_LPP_COM_PT_CSInit_002` | as LPC with kind LPP |
| `ATC_LPP_COM_PT_CSInit_003` | covered | `eebus:TestBox_ATC_LPP_COM_PT_CSInit_003` (the `/lpp` run of `box_test.go:235-266` under its own name) | as LPC; needs the rename of B8, no new assertion |
| `ATC_LPP_COM_NT_CSLimited_001` | new | `cs:TestATC_LPP/ATC_LPP_COM_NT_CSLimited_001` | as LPC with kind LPP |
| `ATC_LPP_COM_PT_CSLimited_002` | new | `cs:TestATC_LPP/ATC_LPP_COM_PT_CSLimited_002` | as LPC with kind LPP |
| `ATC_LPP_COM_NT_CSUnlCntrl_001` | new | `cs:TestATC_LPP/ATC_LPP_COM_NT_CSUnlCntrl_001` | as LPC with kind LPP |
| `ATC_LPP_COM_PT_CSUnlCntrl_002` | new | `eebus:TestBox_ATC_LPP_COM_PT_CSUnlCntrl_002` | `box_test.go:181-194` already reads the production nominal max (10000) in its loop; B5 gives it its own name and the step-1 check (`eebus-go: usecases/cs/lpp/public.go:401-403`) |
| `ATC_LPP_COM_PT_CSUnlCntrl_003` | not-applicable | — | as LPC |
| `ATC_LPP_COM_PT_CSFS_001` | new | `cs:TestATC_LPP/ATC_LPP_COM_PT_CSFS_001` | as LPC with kind LPP |
| `ATC_LPP_COM_PT_CSFS_002` | new | `cs:TestATC_LPP/ATC_LPP_COM_PT_CSFS_002` | as LPC with kind LPP |
| `ATC_LPP_COM_PT_CSFS_003` | new | `cs:TestATC_LPP/ATC_LPP_COM_PT_CSFS_003` | as LPC with kind LPP |
| `ATC_LPP_COM_NT_CSUnlAuto_001` | new | `cs:TestATC_LPP/ATC_LPP_COM_NT_CSUnlAuto_001` | as LPC with kind LPP |
| `ATC_LPP_COM_PT_CSUnlAuto_002` | open | — | missing: the measured production of a device that enforces the limit; step 2 as `also` |
| `ATC_LPP_COM_PT_CSTransition1_001` | new | `cs:TestATC_LPP/ATC_LPP_COM_PT_CSTransition1_001` | as LPC with kind LPP |
| `ATC_LPP_COM_PT_CSTransition1_002` | new | `cs:TestATC_LPP/ATC_LPP_COM_PT_CSTransition1_002` | as LPC with kind LPP |
| `ATC_LPP_COM_PT_CSTransition2_001` | new | `cs:TestATC_LPP/ATC_LPP_COM_PT_CSTransition2_001` | as LPC with kind LPP |
| `ATC_LPP_COM_PT_CSTransition3_001` | new | `cs:TestATC_LPP/ATC_LPP_COM_PT_CSTransition3_001` | as LPC with kind LPP |
| `ATC_LPP_COM_PT_CSTransition3_002` | new | `cs:TestATC_LPP/ATC_LPP_COM_PT_CSTransition3_002` | as LPC with kind LPP |
| `ATC_LPP_COM_PT_CSTransition4_001` | new | `cs:TestATC_LPP/ATC_LPP_COM_PT_CSTransition4_001` | as LPC with kind LPP |
| `ATC_LPP_COM_PT_CSTransition5_001` | new | `cs:TestATC_LPP/ATC_LPP_COM_PT_CSTransition5_001` | as LPC with kind LPP |
| `ATC_LPP_COM_PT_CSTransition6_001` | new | `cs:TestATC_LPP/ATC_LPP_COM_PT_CSTransition6_001` | as LPC with kind LPP |
| `ATC_LPP_COM_PT_CSTransition6_002` | new | `cs:TestATC_LPP/ATC_LPP_COM_PT_CSTransition6_002` | as LPC with kind LPP |
| `ATC_LPP_COM_PT_CSTransition7_001` | new | `cs:TestATC_LPP/ATC_LPP_COM_PT_CSTransition7_001` | as LPC with kind LPP |
| `ATC_LPP_COM_PT_CSTransition8_001` | new | `cs:TestATC_LPP/ATC_LPP_COM_PT_CSTransition8_001` | as LPC with kind LPP |
| `ATC_LPP_COM_PT_CSTransition8_002` | new | `cs:TestATC_LPP/ATC_LPP_COM_PT_CSTransition8_002` | as LPC with kind LPP |
| `ATC_LPP_COM_PT_CSTransition9_001` | new | `cs:TestATC_LPP/ATC_LPP_COM_PT_CSTransition9_001` | as LPC with kind LPP |
| `ATC_LPP_COM_PT_CSTransition10_001` | new | `cs:TestATC_LPP/ATC_LPP_COM_PT_CSTransition10_001` | as LPC with kind LPP |
| `ATC_LPP_COM_PT_CSTransition10_002` | new | `cs:TestATC_LPP/ATC_LPP_COM_PT_CSTransition10_002` | as LPC with kind LPP |
| `ATC_LPP_COM_PT_CSTransition11_001` | new | `cs:TestATC_LPP/ATC_LPP_COM_PT_CSTransition11_001` | as LPC with kind LPP |
| `ATC_LPP_COM_PT_CSTransition11_002` | new | `cs:TestATC_LPP/ATC_LPP_COM_PT_CSTransition11_002` | as LPC with kind LPP |
| `ATC_LPP_COM_PT_CSTransition12_001` | new | `cs:TestATC_LPP/ATC_LPP_COM_PT_CSTransition12_001` | as LPC with kind LPP |
| `ATC_LPP_INS1_PT_CSTransition1_001` | open | — | with `PRODUCTION_NOMINAL_MAX` set the bridge refuses no valid limit. Without it an active limit is NACKed (`cs.go:206-207`, plan C6; `TestActiveLPPLimitWithoutNominalMaxIsDenied`, `cs_test.go:346`) — whether that is one of the refusals the id means was **not determined** (§9) |
| `ATC_LPP_INS2_PT_CSTransition1_001` | not-applicable | — | as LPC |

### 4.4 HL-MGCP, Monitoring Appliance (29)

| Id | Class | Evidence | Judgement and change |
| --- | --- | --- | --- |
| `ATC_MGCP_COM_PT_MAPolling_001` | not-applicable | — | the bridge takes the values by subscription and does not poll at an interval (`notes/s9-guard-spec.md` §5; `grid_test.go:467-471`), so there is no interval to declare (mark r \*1: mandatory only for an appliance that polls or notifies that way) |
| `ATC_MGCP_COM_PT_MANotification_001` | covered | `eebus:TestATC_MGCP_MA/ATC_MGCP_COM_PT_MANotification_001` | `notification` (`grid_test.go:387-400`): use case announced, subscription at the box, five changes of the total power each taken over — sufficient |
| `ATC_MGCP_SCE1_PT_MAPowerLimitFactor_001` | covered | `eebus:TestATC_MGCP_MA/ATC_MGCP_SCE1_PT_MAPowerLimitFactor_001` | `factorTaken`: the id has the single step "value is determined" — sufficient |
| `ATC_MGCP_SCE2_PT_MATotalActivePower_001` | new | `eebus:TestATC_MGCP_MA/ATC_MGCP_SCE2_PT_MATotalActivePower_001` | `pt` (`grid_test.go:182-217`) checks step 1 only: the values are set before the link. Step 2 — a later change arrives — is **missing** (F-f). Extension M1 |
| `ATC_MGCP_SCE2_NT_MATotalActivePower_002` | covered | `eebus:TestATC_MGCP_MA/ATC_MGCP_SCE2_NT_MATotalActivePower_002` | `nt` (`grid_test.go:221-256`): both invalid states, the value is offered and not valid, neighbours and a witness are taken over — sufficient (both signs) |
| `ATC_MGCP_SCE3_PT_MATotalFeedInEnergy_001` | new | `eebus:TestATC_MGCP_MA/ATC_MGCP_SCE3_PT_MATotalFeedInEnergy_001` | `pt` (`grid_test.go:182-217`) checks step 1 only: the values are set before the link. Step 2 — a later change arrives — is **missing** (F-f). Extension M1 |
| `ATC_MGCP_SCE3_NT_MATotalFeedInEnergy_002` | covered | `eebus:TestATC_MGCP_MA/ATC_MGCP_SCE3_NT_MATotalFeedInEnergy_002` | `nt` (`grid_test.go:221-256`): both invalid states, the value is offered and not valid, neighbours and a witness are taken over — sufficient |
| `ATC_MGCP_SCE4_PT_MATotalConsumedEnergy_001` | new | `eebus:TestATC_MGCP_MA/ATC_MGCP_SCE4_PT_MATotalConsumedEnergy_001` | `pt` (`grid_test.go:182-217`) checks step 1 only: the values are set before the link. Step 2 — a later change arrives — is **missing** (F-f). Extension M1 |
| `ATC_MGCP_SCE4_NT_MATotalConsumedEnergy_002` | covered | `eebus:TestATC_MGCP_MA/ATC_MGCP_SCE4_NT_MATotalConsumedEnergy_002` | `nt` (`grid_test.go:221-256`): both invalid states, the value is offered and not valid, neighbours and a witness are taken over — sufficient |
| `ATC_MGCP_SCE5_PT_MAActiveACCurrent_001` | new | `eebus:TestATC_MGCP_MA/ATC_MGCP_SCE5_PT_MAActiveACCurrent_001` | `pt` (`grid_test.go:182-217`) checks step 1 only: the values are set before the link. Step 2 — a later change arrives — is **missing** (F-f). Extension M1 |
| `ATC_MGCP_SCE5_NT_MAActiveACCurrent_002` | new | `eebus:TestATC_MGCP_MA/ATC_MGCP_SCE5_NT_MAActiveACCurrent_002` | `nt` runs with the positive sign only (`phaseCases` passes `bothSigns` false, `grid_test.go:333`); the id lists both energy directions (F-g). Extension M2 |
| `ATC_MGCP_SCE5_PT_MAActiveACCurrent_003` | new | `eebus:TestATC_MGCP_MA/ATC_MGCP_SCE5_PT_MAActiveACCurrent_003` | `pt` (`grid_test.go:182-217`) checks step 1 only: the values are set before the link. Step 2 — a later change arrives — is **missing** (F-f). Extension M1 |
| `ATC_MGCP_SCE5_NT_MAActiveACCurrent_004` | new | `eebus:TestATC_MGCP_MA/ATC_MGCP_SCE5_NT_MAActiveACCurrent_004` | `nt` runs with the positive sign only (`phaseCases` passes `bothSigns` false, `grid_test.go:333`); the id lists both energy directions (F-g). Extension M2 |
| `ATC_MGCP_SCE5_PT_MAActiveACCurrent_005` | new | `eebus:TestATC_MGCP_MA/ATC_MGCP_SCE5_PT_MAActiveACCurrent_005` | `pt` (`grid_test.go:182-217`) checks step 1 only: the values are set before the link. Step 2 — a later change arrives — is **missing** (F-f). Extension M1 |
| `ATC_MGCP_SCE5_NT_MAActiveACCurrent_006` | new | `eebus:TestATC_MGCP_MA/ATC_MGCP_SCE5_NT_MAActiveACCurrent_006` | `nt` runs with the positive sign only (`phaseCases` passes `bothSigns` false, `grid_test.go:333`); the id lists both energy directions (F-g). Extension M2 |
| `ATC_MGCP_SCE6_PT_MAACVoltage_001` | new | `eebus:TestATC_MGCP_MA/ATC_MGCP_SCE6_PT_MAACVoltage_001` | `pt` (`grid_test.go:182-217`) checks step 1 only: the values are set before the link. Step 2 — a later change arrives — is **missing** (F-f). Extension M1 |
| `ATC_MGCP_SCE6_NT_MAACVoltage_002` | covered | `eebus:TestATC_MGCP_MA/ATC_MGCP_SCE6_NT_MAACVoltage_002` | `nt` (`grid_test.go:221-256`): both invalid states, the value is offered and not valid, neighbours and a witness are taken over — sufficient |
| `ATC_MGCP_SCE6_PT_MAACVoltage_003` | new | `eebus:TestATC_MGCP_MA/ATC_MGCP_SCE6_PT_MAACVoltage_003` | `pt` (`grid_test.go:182-217`) checks step 1 only: the values are set before the link. Step 2 — a later change arrives — is **missing** (F-f). Extension M1 |
| `ATC_MGCP_SCE6_NT_MAACVoltage_004` | covered | `eebus:TestATC_MGCP_MA/ATC_MGCP_SCE6_NT_MAACVoltage_004` | `nt` (`grid_test.go:221-256`): both invalid states, the value is offered and not valid, neighbours and a witness are taken over — sufficient |
| `ATC_MGCP_SCE6_PT_MAACVoltage_005` | new | `eebus:TestATC_MGCP_MA/ATC_MGCP_SCE6_PT_MAACVoltage_005` | `pt` (`grid_test.go:182-217`) checks step 1 only: the values are set before the link. Step 2 — a later change arrives — is **missing** (F-f). Extension M1 |
| `ATC_MGCP_SCE6_NT_MAACVoltage_006` | covered | `eebus:TestATC_MGCP_MA/ATC_MGCP_SCE6_NT_MAACVoltage_006` | `nt` (`grid_test.go:221-256`): both invalid states, the value is offered and not valid, neighbours and a witness are taken over — sufficient |
| `ATC_MGCP_SCE6_PT_MAACVoltage_007` | new | `eebus:TestATC_MGCP_MA/ATC_MGCP_SCE6_PT_MAACVoltage_007` | `pt` (`grid_test.go:182-217`) checks step 1 only: the values are set before the link. Step 2 — a later change arrives — is **missing** (F-f). Extension M1 |
| `ATC_MGCP_SCE6_NT_MAACVoltage_008` | covered | `eebus:TestATC_MGCP_MA/ATC_MGCP_SCE6_NT_MAACVoltage_008` | `nt` (`grid_test.go:221-256`): both invalid states, the value is offered and not valid, neighbours and a witness are taken over — sufficient |
| `ATC_MGCP_SCE6_PT_MAACVoltage_009` | new | `eebus:TestATC_MGCP_MA/ATC_MGCP_SCE6_PT_MAACVoltage_009` | `pt` (`grid_test.go:182-217`) checks step 1 only: the values are set before the link. Step 2 — a later change arrives — is **missing** (F-f). Extension M1 |
| `ATC_MGCP_SCE6_NT_MAACVoltage_010` | covered | `eebus:TestATC_MGCP_MA/ATC_MGCP_SCE6_NT_MAACVoltage_010` | `nt` (`grid_test.go:221-256`): both invalid states, the value is offered and not valid, neighbours and a witness are taken over — sufficient |
| `ATC_MGCP_SCE6_PT_MAACVoltage_011` | new | `eebus:TestATC_MGCP_MA/ATC_MGCP_SCE6_PT_MAACVoltage_011` | `pt` (`grid_test.go:182-217`) checks step 1 only: the values are set before the link. Step 2 — a later change arrives — is **missing** (F-f). Extension M1 |
| `ATC_MGCP_SCE6_NT_MAACVoltage_012` | covered | `eebus:TestATC_MGCP_MA/ATC_MGCP_SCE6_NT_MAACVoltage_012` | `nt` (`grid_test.go:221-256`): both invalid states, the value is offered and not valid, neighbours and a witness are taken over — sufficient |
| `ATC_MGCP_SCE7_PT_MAFrequency_001` | new | `eebus:TestATC_MGCP_MA/ATC_MGCP_SCE7_PT_MAFrequency_001` | `pt` (`grid_test.go:182-217`) checks step 1 only: the values are set before the link. Step 2 — a later change arrives — is **missing** (F-f). Extension M1 |
| `ATC_MGCP_SCE7_NT_MAFrequency_002` | covered | `eebus:TestATC_MGCP_MA/ATC_MGCP_SCE7_NT_MAFrequency_002` | `nt` (`grid_test.go:221-256`): both invalid states, the value is offered and not valid, neighbours and a witness are taken over — sufficient |

### 4.5 HL-MGCP, Grid Connection Point (18)

| Id (mark) | Class | Evidence | Judgement and change |
| --- | --- | --- | --- |
| `ATC_MGCP_COM_PT_GCPPolling_001` (r) | covered | `coordinator:TestATC_MGCP_GCP/ATC_MGCP_COM_PT_GCPPolling_001` | five wire reads (`PollServed`), each answer carries the power (`gridmeter_test.go:504-523`) — sufficient |
| `ATC_MGCP_COM_PT_GCPNotification_001` (r) | covered | `coordinator:TestATC_MGCP_GCP/ATC_MGCP_COM_PT_GCPNotification_001` | five changes arrive, the box holds the subscription (`gridmeter_test.go:483-503`) — sufficient |
| `ATC_MGCP_SCE1_PT_GCPPowerLimitFactor_001` (o) | not-applicable | — | not served (owner decision E4; `notApplicableGCP`, `gridmeter_test.go:469-475`) |
| `ATC_MGCP_SCE2_PT_GCPTotalActivePower_001` (m) | covered | `coordinator:TestATC_MGCP_GCP/ATC_MGCP_SCE2_PT_GCPTotalActivePower_001` | consumed and produced value, each a change (`gridmeter_test.go:524-530`) — sufficient |
| `ATC_MGCP_SCE3_PT_GCPTotalFeedInEnergy_001` (m) | new | `coordinator:TestATC_MGCP_GCP/ATC_MGCP_SCE3_PT_GCPTotalFeedInEnergy_001` | the id polls five times while energy is consumed and expects an unchanged value. The test reads the box's cache five times (`stays`, `gridmeter_test.go:415-424`), not the wire, and sets no consuming power (F-i). Extension C1 |
| `ATC_MGCP_SCE3_PT_GCPTotalFeedInEnergy_002` (m) | new | `coordinator:TestATC_MGCP_GCP/ATC_MGCP_SCE3_PT_GCPTotalFeedInEnergy_002` | value and change are checked; the producing direction is not set (F-i). Extension C2 |
| `ATC_MGCP_SCE4_PT_GCPTotalConsumedEnergy_001` (m) | new | `coordinator:TestATC_MGCP_GCP/ATC_MGCP_SCE4_PT_GCPTotalConsumedEnergy_001` | value and change are checked; the consuming direction is not set (F-i). Extension C2 |
| `ATC_MGCP_SCE4_PT_GCPTotalConsumedEnergy_002` (m) | new | `coordinator:TestATC_MGCP_GCP/ATC_MGCP_SCE4_PT_GCPTotalConsumedEnergy_002` | producing power is set; the five reads are cache reads, not wire reads (F-i). Extension C1 |
| `ATC_MGCP_SCE5_PT_GCPActiveACCurrent_001` (r) | covered | `coordinator:TestATC_MGCP_GCP/ATC_MGCP_SCE5_PT_GCPActiveACCurrent_001` | value, change and both signs on the tested phase (`phaseCase`, `gridmeter_test.go:433-457`) — sufficient |
| `ATC_MGCP_SCE5_PT_GCPActiveACCurrent_002` (r) | covered | `coordinator:TestATC_MGCP_GCP/ATC_MGCP_SCE5_PT_GCPActiveACCurrent_002` | value, change and both signs on the tested phase (`phaseCase`, `gridmeter_test.go:433-457`) — sufficient |
| `ATC_MGCP_SCE5_PT_GCPActiveACCurrent_003` (r) | covered | `coordinator:TestATC_MGCP_GCP/ATC_MGCP_SCE5_PT_GCPActiveACCurrent_003` | value, change and both signs on the tested phase (`phaseCase`, `gridmeter_test.go:433-457`) — sufficient |
| `ATC_MGCP_SCE6_PT_GCPACVoltage_001` (r) | covered | `coordinator:TestATC_MGCP_GCP/ATC_MGCP_SCE6_PT_GCPACVoltage_001` | value and change on the tested phase — sufficient |
| `ATC_MGCP_SCE6_PT_GCPACVoltage_002` (r) | covered | `coordinator:TestATC_MGCP_GCP/ATC_MGCP_SCE6_PT_GCPACVoltage_002` | value and change on the tested phase — sufficient |
| `ATC_MGCP_SCE6_PT_GCPACVoltage_003` (r) | covered | `coordinator:TestATC_MGCP_GCP/ATC_MGCP_SCE6_PT_GCPACVoltage_003` | value and change on the tested phase — sufficient |
| `ATC_MGCP_SCE6_PT_GCPACVoltage_004` (o) | not-applicable | — | phase-to-phase voltages are not served (E4) |
| `ATC_MGCP_SCE6_PT_GCPACVoltage_005` (o) | not-applicable | — | phase-to-phase voltages are not served (E4) |
| `ATC_MGCP_SCE6_PT_GCPACVoltage_006` (o) | not-applicable | — | phase-to-phase voltages are not served (E4) |
| `ATC_MGCP_SCE7_PT_GCPFrequency_001` (o) | not-applicable | — | the frequency is not served (E4) |

### 4.6 HL-MPC, Monitoring Appliance (34)

| Id | Class | Evidence | Judgement and change |
| --- | --- | --- | --- |
| `ATC_MPC_COM_PT_MAPolling_001` | not-applicable | — | the bridge takes the values by subscription and does not poll at an interval (`notes/s9-guard-spec.md` §5; `grid_test.go:467-471`), so there is no interval to declare (mark r \*1: mandatory only for an appliance that polls or notifies that way) |
| `ATC_MPC_COM_PT_MANotification_001` | covered | `eebus:TestATC_MPC_MA/ATC_MPC_COM_PT_MANotification_001` | `notification` (`grid_test.go:387-400`): use case announced, subscription at the box, five changes of the total power each taken over — sufficient |
| `ATC_MPC_SCE1_PT_MATotalActivePower_001` | new | `eebus:TestATC_MPC_MA/ATC_MPC_SCE1_PT_MATotalActivePower_001` | `pt` (`grid_test.go:182-217`) checks step 1 only: the values are set before the link. Step 2 — a later change arrives — is **missing** (F-f). Extension M1 |
| `ATC_MPC_SCE1_NT_MATotalActivePower_002` | covered | `eebus:TestATC_MPC_MA/ATC_MPC_SCE1_NT_MATotalActivePower_002` | `nt` (`grid_test.go:221-256`): both invalid states, the value is offered and not valid, neighbours and a witness are taken over — sufficient (both signs) |
| `ATC_MPC_SCE1_PT_MAPhaseActivePower_001` | new | `eebus:TestATC_MPC_MA/ATC_MPC_SCE1_PT_MAPhaseActivePower_001` | `pt` (`grid_test.go:182-217`) checks step 1 only: the values are set before the link. Step 2 — a later change arrives — is **missing** (F-f). Extension M1 |
| `ATC_MPC_SCE1_NT_MAPhaseActivePower_002` | new | `eebus:TestATC_MPC_MA/ATC_MPC_SCE1_NT_MAPhaseActivePower_002` | `nt` runs with the positive sign only (`phaseCases` passes `bothSigns` false, `grid_test.go:333`); the id lists both energy directions (F-g). Extension M2 |
| `ATC_MPC_SCE1_PT_MAPhaseActivePower_003` | new | `eebus:TestATC_MPC_MA/ATC_MPC_SCE1_PT_MAPhaseActivePower_003` | `pt` (`grid_test.go:182-217`) checks step 1 only: the values are set before the link. Step 2 — a later change arrives — is **missing** (F-f). Extension M1 |
| `ATC_MPC_SCE1_NT_MAPhaseActivePower_004` | new | `eebus:TestATC_MPC_MA/ATC_MPC_SCE1_NT_MAPhaseActivePower_004` | `nt` runs with the positive sign only (`phaseCases` passes `bothSigns` false, `grid_test.go:333`); the id lists both energy directions (F-g). Extension M2 |
| `ATC_MPC_SCE1_PT_MAPhaseActivePower_005` | new | `eebus:TestATC_MPC_MA/ATC_MPC_SCE1_PT_MAPhaseActivePower_005` | `pt` (`grid_test.go:182-217`) checks step 1 only: the values are set before the link. Step 2 — a later change arrives — is **missing** (F-f). Extension M1 |
| `ATC_MPC_SCE1_NT_MAPhaseActivePower_006` | new | `eebus:TestATC_MPC_MA/ATC_MPC_SCE1_NT_MAPhaseActivePower_006` | `nt` runs with the positive sign only (`phaseCases` passes `bothSigns` false, `grid_test.go:333`); the id lists both energy directions (F-g). Extension M2 |
| `ATC_MPC_SCE2_PT_MATotalConsumedEnergy_001` | new | `eebus:TestATC_MPC_MA/ATC_MPC_SCE2_PT_MATotalConsumedEnergy_001` | `pt` (`grid_test.go:182-217`) checks step 1 only: the values are set before the link. Step 2 — a later change arrives — is **missing** (F-f). Extension M1 |
| `ATC_MPC_SCE2_NT_MATotalConsumedEnergy_002` | covered | `eebus:TestATC_MPC_MA/ATC_MPC_SCE2_NT_MATotalConsumedEnergy_002` | `nt` (`grid_test.go:221-256`): both invalid states, the value is offered and not valid, neighbours and a witness are taken over — sufficient |
| `ATC_MPC_SCE2_PT_MATotalProducedEnergy_001` | new | `eebus:TestATC_MPC_MA/ATC_MPC_SCE2_PT_MATotalProducedEnergy_001` | `pt` (`grid_test.go:182-217`) checks step 1 only: the values are set before the link. Step 2 — a later change arrives — is **missing** (F-f). Extension M1 |
| `ATC_MPC_SCE2_NT_MATotalProducedEnergy_002` | covered | `eebus:TestATC_MPC_MA/ATC_MPC_SCE2_NT_MATotalProducedEnergy_002` | `nt` (`grid_test.go:221-256`): both invalid states, the value is offered and not valid, neighbours and a witness are taken over — sufficient |
| `ATC_MPC_SCE3_PT_MAActiveACCurrent_001` | new | `eebus:TestATC_MPC_MA/ATC_MPC_SCE3_PT_MAActiveACCurrent_001` | `pt` (`grid_test.go:182-217`) checks step 1 only: the values are set before the link. Step 2 — a later change arrives — is **missing** (F-f). Extension M1 |
| `ATC_MPC_SCE3_NT_MAActiveACCurrent_002` | new | `eebus:TestATC_MPC_MA/ATC_MPC_SCE3_NT_MAActiveACCurrent_002` | `nt` runs with the positive sign only (`phaseCases` passes `bothSigns` false, `grid_test.go:333`); the id lists both energy directions (F-g). Extension M2 |
| `ATC_MPC_SCE3_PT_MAActiveACCurrent_003` | new | `eebus:TestATC_MPC_MA/ATC_MPC_SCE3_PT_MAActiveACCurrent_003` | `pt` (`grid_test.go:182-217`) checks step 1 only: the values are set before the link. Step 2 — a later change arrives — is **missing** (F-f). Extension M1 |
| `ATC_MPC_SCE3_NT_MAActiveACCurrent_004` | new | `eebus:TestATC_MPC_MA/ATC_MPC_SCE3_NT_MAActiveACCurrent_004` | `nt` runs with the positive sign only (`phaseCases` passes `bothSigns` false, `grid_test.go:333`); the id lists both energy directions (F-g). Extension M2 |
| `ATC_MPC_SCE3_PT_MAActiveACCurrent_005` | new | `eebus:TestATC_MPC_MA/ATC_MPC_SCE3_PT_MAActiveACCurrent_005` | `pt` (`grid_test.go:182-217`) checks step 1 only: the values are set before the link. Step 2 — a later change arrives — is **missing** (F-f). Extension M1 |
| `ATC_MPC_SCE3_NT_MAActiveACCurrent_006` | new | `eebus:TestATC_MPC_MA/ATC_MPC_SCE3_NT_MAActiveACCurrent_006` | `nt` runs with the positive sign only (`phaseCases` passes `bothSigns` false, `grid_test.go:333`); the id lists both energy directions (F-g). Extension M2 |
| `ATC_MPC_SCE4_PT_MAACVoltage_001` | new | `eebus:TestATC_MPC_MA/ATC_MPC_SCE4_PT_MAACVoltage_001` | `pt` (`grid_test.go:182-217`) checks step 1 only: the values are set before the link. Step 2 — a later change arrives — is **missing** (F-f). Extension M1 |
| `ATC_MPC_SCE4_NT_MAACVoltage_002` | covered | `eebus:TestATC_MPC_MA/ATC_MPC_SCE4_NT_MAACVoltage_002` | `nt` (`grid_test.go:221-256`): both invalid states, the value is offered and not valid, neighbours and a witness are taken over — sufficient |
| `ATC_MPC_SCE4_PT_MAACVoltage_003` | new | `eebus:TestATC_MPC_MA/ATC_MPC_SCE4_PT_MAACVoltage_003` | `pt` (`grid_test.go:182-217`) checks step 1 only: the values are set before the link. Step 2 — a later change arrives — is **missing** (F-f). Extension M1 |
| `ATC_MPC_SCE4_NT_MAACVoltage_004` | covered | `eebus:TestATC_MPC_MA/ATC_MPC_SCE4_NT_MAACVoltage_004` | `nt` (`grid_test.go:221-256`): both invalid states, the value is offered and not valid, neighbours and a witness are taken over — sufficient |
| `ATC_MPC_SCE4_PT_MAACVoltage_005` | new | `eebus:TestATC_MPC_MA/ATC_MPC_SCE4_PT_MAACVoltage_005` | `pt` (`grid_test.go:182-217`) checks step 1 only: the values are set before the link. Step 2 — a later change arrives — is **missing** (F-f). Extension M1 |
| `ATC_MPC_SCE4_NT_MAACVoltage_006` | covered | `eebus:TestATC_MPC_MA/ATC_MPC_SCE4_NT_MAACVoltage_006` | `nt` (`grid_test.go:221-256`): both invalid states, the value is offered and not valid, neighbours and a witness are taken over — sufficient |
| `ATC_MPC_SCE4_PT_MAACVoltage_007` | new | `eebus:TestATC_MPC_MA/ATC_MPC_SCE4_PT_MAACVoltage_007` | `pt` (`grid_test.go:182-217`) checks step 1 only: the values are set before the link. Step 2 — a later change arrives — is **missing** (F-f). Extension M1 |
| `ATC_MPC_SCE4_NT_MAACVoltage_008` | covered | `eebus:TestATC_MPC_MA/ATC_MPC_SCE4_NT_MAACVoltage_008` | `nt` (`grid_test.go:221-256`): both invalid states, the value is offered and not valid, neighbours and a witness are taken over — sufficient |
| `ATC_MPC_SCE4_PT_MAACVoltage_009` | new | `eebus:TestATC_MPC_MA/ATC_MPC_SCE4_PT_MAACVoltage_009` | `pt` (`grid_test.go:182-217`) checks step 1 only: the values are set before the link. Step 2 — a later change arrives — is **missing** (F-f). Extension M1 |
| `ATC_MPC_SCE4_NT_MAACVoltage_010` | covered | `eebus:TestATC_MPC_MA/ATC_MPC_SCE4_NT_MAACVoltage_010` | `nt` (`grid_test.go:221-256`): both invalid states, the value is offered and not valid, neighbours and a witness are taken over — sufficient |
| `ATC_MPC_SCE4_PT_MAACVoltage_011` | new | `eebus:TestATC_MPC_MA/ATC_MPC_SCE4_PT_MAACVoltage_011` | `pt` (`grid_test.go:182-217`) checks step 1 only: the values are set before the link. Step 2 — a later change arrives — is **missing** (F-f). Extension M1 |
| `ATC_MPC_SCE4_NT_MAACVoltage_012` | covered | `eebus:TestATC_MPC_MA/ATC_MPC_SCE4_NT_MAACVoltage_012` | `nt` (`grid_test.go:221-256`): both invalid states, the value is offered and not valid, neighbours and a witness are taken over — sufficient |
| `ATC_MPC_SCE5_PT_MAFrequency_001` | new | `eebus:TestATC_MPC_MA/ATC_MPC_SCE5_PT_MAFrequency_001` | `pt` (`grid_test.go:182-217`) checks step 1 only: the values are set before the link. Step 2 — a later change arrives — is **missing** (F-f). Extension M1 |
| `ATC_MPC_SCE5_NT_MAFrequency_002` | covered | `eebus:TestATC_MPC_MA/ATC_MPC_SCE5_NT_MAFrequency_002` | `nt` (`grid_test.go:221-256`): both invalid states, the value is offered and not valid, neighbours and a witness are taken over — sufficient |

### 4.7 Counts

| Specification | Ids | covered | new | library | not-applicable | open |
| --- | --- | --- | --- | --- | --- | --- |
| HL-LPC, CS | 43 | 2 | 36 | 0 | 3 | 2 |
| HL-LPP, CS | 43 | 1 | 37 | 0 | 3 | 2 |
| HL-MGCP, MA | 29 | 12 | 16 | 0 | 1 | 0 |
| HL-MGCP, GCP | 18 | 9 | 4 | 0 | 5 | 0 |
| HL-MPC, MA | 34 | 11 | 22 | 0 | 1 | 0 |
| **all** | **167** | **35** | **115** | **0** | **13** | **4** |

"new" is 69 sequences on the state machine (34 + 35, written once as a table
for both kinds), 4 box tests (heartbeat and nominal max, per kind), and 42
extensions of existing subtests (38 by two changes in `grid_test.go`, 4 in
`gridmeter_test.go`).

### 4.8 Findings in existing tests and code

| | Where | What | How to see it |
| --- | --- | --- | --- |
| F-a | `box_test.go:299-330` | `TestBox_ATC_LPC_COM_PT_CSTransition5_001` never passes: it ends in `finding()` | `go test -count=5 -v -run 'TestBox_ATC_LPC_COM_PT_CSTransition5_001' ./internal/eebus/` → SKIP 5 of 5; with `EEBUS_TEST_FINDINGS=1` FAIL ("box still reads a duration"); with `-race` SKIP at `:300` |
| F-b | `grid_test.go:51`, `gridmeter_test.go:292`, `box_test.go:273`, `:300` | 76 id-named tests and subtests skip under `-race`; the id evidence exists only in the non-race pass | `go test -race -json -run ATC ./internal/eebus/ ./internal/coordinator/` and count `skip` (the count here is from the call sites: 61 + 13 + 2) |
| F-c | `box_test.go:78-97` | `…CSConnection_003` checks step 3 only, with a shape the id does not list; steps 4 and 5 are not checked; the comment also claims `…CSTransition1_001`, which needs MSG_14 | read against HL-LPC §8.2.2 Table 25, §8.2.8 Table 45 |
| F-d | `box_test.go:333-336` | `…CSHeartbeat_001` asserts one heartbeat within 2 min, the id five with no gap above 60 s | HL-LPC §8.2.1 Table 22; `eebustest/box.go:551-553` |
| F-e | `box_test.go:20-25`, `s5-s6-guard-spec.md:336-337` | `…CSConnection_006/_007` are declared not performable for lack of a library API. The ids compare the stated limit with the value sent; no constraints setter is involved | HL-LPC §8.2.2 Tables 28, 29; §6.11.2 |
| F-f | `grid_test.go:182-217` | the PT subtests of 13 MGCP and 16 MPC ids check the value present at connection, not the later change the ids' step 2 asks for | HL-MGCP ch. 8 (e.g. Table 33, Table 45); the rig sets every value in the `prepare` callback before the link |
| F-g | `grid_test.go:333` | the NT subtests of the signed phase groups run with one sign; the ids list both energy directions: MGCP `…MAActiveACCurrent_002/_004/_006`, MPC `…MAPhaseActivePower_002/_004/_006`, `…MAActiveACCurrent_002/_004/_006` | HL-MGCP Table 40 ("a sum of 4 test executions"); HL-MPC Table 37 |
| F-h | `cs_test.go` | no test is named by an id (by design: plan §14 moved that to S11). The rules are there; three id sequences are not: the write after 90 s without heartbeat **from failsafe** (`…CSFS_001`), "stays limited" after a write without heartbeat (`…CSLimited_002`), and the failsafe-value writes inside a sequence | `grep -n '^func Test' internal/cs/cs_test.go` |
| F-i | `gridmeter_test.go:531-551` | the two polling ids of the energy counters read the box's cache (`stays`, `:415-424`) instead of polling the bridge; three of the four energy ids do not set the energy direction their variation names | HL-MGCP §7.2.4 Tables 16, 17; §7.2.5 Tables 18, 19 |
| F-j | `events.go:170-187` | *observation, production code:* configuration writes are answered without a `VerdictRecord`; only limit writes are recorded (`events.go:107`). S10 §2 already changes this | read |
| F-k | `cs.go:264-270` | *observation, production code, not a defect by any source read:* the failsafe duration minimum is accepted as soon as **either** use case is controlled. A tester running `ATC_LPP_COM_PT_CSConnection_004` while LPC is already controlled would see its duration write accepted before any LPP limit | `ApproveConfig(ConfigWrite{Duration: …})` after HB and one LPC limit, LPP untouched → accepted. Whether the specifications see one duration per device or per use case was not determined (§9) |
| F-l | `coordinator/gridmeter.go:92`, `:39-45`, `:110` | **defect, production code:** a huge grid meter payload reaches the controller as ±Inf or beyond what the wire number can state | measured, §7: `1e306` on the consumed-energy topic → `FeedGridMeter(energy_consumed, +Inf, true)` |

F-l is the one defect in production code a test of this note turns red on
(`FuzzGridMeterPayload`, §7); F-j and F-k are observations for the owner's
and Fable's judgement.

## 5. Tests to write

The Sonnet `guard` agent writes test code only (`*_test.go`, and helpers in
`internal/eebus/eebustest`, which is test support). It changes no production
file; for a bite it edits the named line, shows the named test red, and
restores the line. Where a row needs a production change it says so and is
the coordinating session's.

### 5.1 State machine: `internal/cs/atc_test.go` (new)

`TestATC_LPC` and `TestATC_LPP`, one `t.Run` per id, the subtest name the
full id, built from **one** table `atcCases(k Kind) []atcCase` so that both
kinds run the same sequences. They use `start`, `at`, `harness.write`,
`harness.want` of `cs_test.go:40-71` and add two helpers: `config(h, w, now)`
(`ApproveConfig`, and on ACK `SetFailsafe` with the written values over the
current ones) and the preconditions `preUC`, `preL`, `preFS`, `preUA` exactly
as the rows of §4.2 spell them (`preFS`: HB@10, W@20(off), state at +130;
`preUA`: no heartbeat, state at +120). Each case states its times as
literals; no case derives a time from `HeartbeatTimeout`, `ReleaseTimeout` or
`LimitWriteWindow` (a changed constant must turn the test red, as
`cs_test.go:13-24` already argues).

Inputs, expectations and one bite per id: §4.2. Runs with several values or
shapes are nested subtests (`…/v=550`, `…/MSG_14`); the gate's rule 2 covers
them. For LPP the table substitutes per §4.3; the two ids that differ are
`ATC_LPP_COM_PT_CSConnection_007` (five values, with 0 W: ACK, L, effective
{active, 0}) and `ATC_LPP_COM_PT_CSConnection_005` (bound here, not to the
box test). The bites of the LPP subtests are the LPC ones — same lines.

Two expectations deserve a word, both **our reading**:

- `…CSFS_001` step 10 and `…CSUnlAuto_001` step 9 allow the failsafe-value
  write up to 120 s after the preceding step. At exactly 120 s after the
  last heartbeat the machine is in failsafe (`cs.go:423-425`: a heartbeat
  counts while *less than* 120 s old) and refuses. The sequences write at
  110 s. Whether "within 120 seconds" includes the 120th is not settled by
  any source read; no test pins the edge.
- `…CSTransition10_002` as written sends one heartbeat and waits 130 s; the
  machine then stays in failsafe (heartbeat missing again), which the id
  permits. Variant (b) keeps the heartbeat up and reaches
  unlimited/autonomous at +120 s (T5, owner decision F1).

### 5.2 Through the fake box: `internal/eebus`

| | Test | Stimulus → expected | Source | Bite |
| --- | --- | --- | --- | --- |
| B1 | `TestBox_ATC_LPC_COM_PT_CSHeartbeat_001` (rewritten), `TestBox_ATC_LPP_COM_PT_CSHeartbeat_001` | new `Box.HeartbeatTimes() []time.Time`: wall-clock receipt of every heartbeat notify of the bridge (a data-change event of `deviceDiagnosisHeartbeatData` on the box's device). Wait for five (≤ 20 s); the longest gap ≤ 60 s | HL-LPC §8.2.1 Table 22; `spine/heartbeat_manager.go:118-143` | `eebus/service.go:104`: heartbeat timeout `0` → red |
| B2 | `TestBox_ATC_LPC_COM_PT_CSConnection_003`, `TestBox_ATC_LPP_…` (two top-level tests over one helper; `also`) | no limit yet, heartbeat on. For `MSG_14` and `MSG_16` of `eebustest.Shapes` with the wire value of set `_06` (−1000 W; LPP +1000 W): result error 7, description `invalid limit`; state unlimited/controlled. Then `WriteFailsafeLimit(k, −1000)` → error 7; `WriteFailsafeLimit(k, 5500)` (LPP 5000) → error 0 and `ReadFailsafeLimit` returns it | HL-LPC §8.2.2 Table 25 | `events.go:176`: answer with `Accept: true` → step 4 red |
| B3 | `TestBox_ATC_LPC_COM_PT_CSConnection_006`, `…_007`, LPP namesakes (`also`) | _006: heartbeat, `MSG_14` with 11550 (LPP −10500) → error 0, state limited, `Box.ReadLimit` = {value as sent, active, no duration}. _007: `MSG_16` with set `_03`, then `MSG_14` with each of `_02…_05` (LPP `_01…_05`) → error 0, limited, value read back as sent | HL-LPC §8.2.2 Tables 28, 29; HL-LPP §8.2.2 | in `approveOrDenyLimit` (`events.go:75-86`) deny a limit above the nominal max → `_05` red |
| B4 | `TestBox_ATC_LPC_COM_PT_CSInit_002`, LPP namesake (`also`) | a rig on an empty directory: the box reads limit inactive, failsafe limit 4200 W (LPP: the rig's production preset), failsafe duration 2 h; `Status` is init with the failsafe limit in force | HL-LPC §8.2.3 Table 33 | start the machine with a zero preset (`controller.go:142-148`) → red |
| B5 | `TestBox_ATC_LPC_COM_PT_CSUnlCntrl_002`, `TestBox_ATC_LPP_…` (extended, split by kind) | as today, plus: the bridge's ElectricalConnection characteristic list has one entry of the contractual nominal-max type with the configured value and none of the power nominal-max type | HL-LPC §8.2.5 Table 38; `usecases/cs/lpc/public.go:398-400`, `cs/lpp/public.go:401-403` | change the local entity type from CEM (`eebus/service.go:93`) → the other characteristic is stated → red |
| B6 | `TestBox_ATC_LPC_COM_PT_CSTransition5_001` (split; `also`) and `TestBox_Finding_StatedDeactivationKeepsDuration` | the id test keeps `box_test.go:301-321`: heartbeat off, clock + 120 s, `Step` → failsafe with the failsafe limit, the box reads the limit inactive, the bridge stores it inactive without duration — and ends there. The `finding()` block (`:322-329`) moves to the second test, unbound | HL-LPC §8.2.12 Table 51; `s5-s6-guard-spec.md` §7 item 2 | skip the flush in `Step` (existing bite) |
| B7 | `TestBox_ATC_LPC_COM_PT_CSConnection_009`, LPP namesake (`also` beside `open`) | a limited session; `Unlink`; a **new** rig on the same directory with a new box; heartbeat, `MSG_16` → error 0, unlimited/controlled. This is the in-process half only | HL-LPC §8.2.2 Table 31, footnote 1 | none of its own: it pins that a restart needs nothing but heartbeat and limit |
| B8 | `TestBox_ATC_LPP_COM_PT_CSInit_003`, `TestBox_ATC_LPC_COM_PT_CSInit_003` | the body of `box_test.go:235-266` becomes a helper taking the kind; two top-level tests call it. No new assertion | D3 | skip `Store.Load` (existing bite) |

### 5.3 Monitoring: `internal/eebus/grid_test.go`

| | Change | Stimulus → expected | Source | Bite |
| --- | --- | --- | --- | --- |
| M1 | `pt` (`:182-217`) gains step 2 | after the existing check: `r.settle()`, set the tested point on the box to `v + step` (step: 100 W, 100 Wh, 0.5 A, 1 V, 0.01 Hz; same sign), `waitGrid` until the snapshot holds it. Covers the 29 PT ids of F-f | HL-MGCP ch. 8, HL-MPC ch. 8: step 2 of every PT case | `events.go:338`: call `updateGrid` only for the first event of a connection (`sync.Once`) → step 2 red, step 1 green |
| M2 | `phaseCases` (`:333`) passes `signed` as `bothSigns` | the NT of a signed phase group runs with the tested value positive and negative, for both invalid states: four executions. Covers the 9 ids of F-g | HL-MGCP Table 40; HL-MPC Table 37 and the current NT cases | in the snapshot builder under `updateGrid` (`events.go:344` ff.), treat a negative value as valid whatever its state → the negative runs red |

### 5.4 Grid connection point: `internal/coordinator/gridmeter_test.go`

| | Change | Stimulus → expected | Source | Bite |
| --- | --- | --- | --- | --- |
| C1 | `…GCPTotalFeedInEnergy_001`, `…GCPTotalConsumedEnergy_002` | power +2000 W (consuming) resp. −2000 W (producing) fed first; the counter fed once; then **five `PollServed` calls**, each answer carrying the counter's item with the same value (−3250 Wh resp. 12500 Wh) | HL-MGCP §7.2.4 Table 16, §7.2.5 Table 19 | `eebus/gridserve.go:155` resp. the consumed-energy line beside it: drop the setter → poll 1 red |
| C2 | `…GCPTotalFeedInEnergy_002`, `…GCPTotalConsumedEnergy_001` | as today, with the power fed first: −2000 W resp. +2000 W | Tables 17, 18 | existing |

## 6. Replayer

### 6.1 Injecting without SHIP (measured)

`DeviceLocal.SetupRemoteDevice(ski, writer)` creates the remote device, a
`Sender` on `writer`, sends the detailed-discovery read and returns the
reader (`spine/device_local.go:131-150`).
`reader.HandleShipPayloadMessage(b)` is the entry SHIP itself uses
(`ship/connection_messaging.go:95`; `spine/device_remote.go:53-57`). The
repository already does this twice: `eebustest/link.go:109-118` (the pipe)
and `spinefix_test.go` (single datagrams with a recording writer). The
replayer is the third caller and follows them.

### 6.2 What the trace must give (S10 §5) and what S11 adds

S10's format carries everything the replayer reads: `k` (`recv`, `send`,
`header`, `gap`), `t`, `n`, the remote `ski`, and the payload as `spine`
(bytes as handed to `HandleShipPayloadMessage`) or as `text`/`b64` (the SHIP
message, unwrapped by the three library steps S10 §5 lists). The replayer
uses `trace.Parse` and no parser of its own.

| Requirement on the trace | Why | Met by S10 |
| --- | --- | --- |
| one record per datagram, order of `n` = order of the calls | the feed order | yes (§5, `n`) |
| `send` records as well as `recv` | the reference map of §6.3 is built from them | yes |
| the remote SKI per record | selects the bridge's side when both ends log (§5 item 3) and names the remote device | yes |
| a `gap` record where records were dropped | a replay across a gap is refused | yes |
| the session's start is in the file | a reply to a request that was never recorded cannot be mapped | not marked; the replayer fails on the first such reply and says so |
| `redacted` records are visible | a replay across one is refused | yes (§5 item 5) |

S11 adds, in `internal/eebus/eebustest`:

- `Recorder`: an option of `LinkPipe` that writes one `spine` record per
  message through `internal/trace`'s writer — `recv` for box → bridge, `send`
  for bridge → box, `ski` the box's, `t` from the rig's `Clock`, `n` counted
  by the recorder. One `header` record first.
- `Replay(tb, ReplayOptions{Local, Clock, Step, Records})`: the replayer.

The bytes of a `spine` record are plain JSON (`HandleSpineMesssage` decodes
them into `model.Datagram`, `spine/device_remote.go:155-160`) — *inferred*
for the SHIP path from the conversion in `ship/connection_messaging.go:25-41`;
S10's `TestTrace_RecvIsLossless` is the measurement.

### 6.3 Addresses, SKIs, message counters (measured unless marked)

- **Destination device address: ignored on receipt.** `ProcessCmd` finds the
  local feature by entity and feature only
  (`spine/device_local.go:326-332`, `:342-344`). The bridge's device address
  need not equal the recording's.
- **Entity and feature addresses must match the recording.** They follow from
  the entity list (`eebus/service.go:93-97`) and the order the use cases are
  added — *inferred* to be stable for the same configuration. A mismatch is
  not silent: the bridge answers `invalid feature address`
  (`spine/device_local.go:409-413`) and the replayer fails on any result
  error the recording did not have at that request.
- **Remote device address:** learned from the recorded discovery reply.
- **SKI:** a map key and an event field (`spine/device_local.go:131-140`).
  The replayer passes the record's `ski`; any consistent value replays.
- **The remote's `msgCounter`:** passed through; the bridge echoes it in
  `msgCounterReference` of its answers (`spine/send.go:207-245`), which is
  what the replayer waits for.
- **The bridge's `msgCounter`: not reproducible.** Each `Sender` counts from
  1 (`spine/send.go:372-376`; a new `Sender` per `SetupRemoteDevice`) and
  every outgoing datagram takes a number — including the heartbeat notify,
  sent by a wall-clock ticker (`spine/heartbeat_manager.go:119-143`). So the
  `msgCounterReference` of a recorded reply or result does not name the same
  request in the replay. What hangs on a match: the response callbacks
  (`spine/feature_local.go:133-147`), by which a subscription or binding the
  bridge asked for is entered locally (`:484-506`, `:610` ff.), and the
  duplicate-request cache (`spine/send.go:156-168`). A reply's data is taken
  over without a match (`:794-838`).
  **Therefore the replayer maps references.** From the `send` records:
  recorded counter → key (classifier, source entity/feature, destination
  entity/feature, the function names of the `cmd` list) and its occurrence
  number. From the replayed bridge's writer: the same key and occurrence →
  the counter of this run. A `recv` record with a reference is held until
  the replayed bridge has sent the mapped request (at most 5 s, then the
  test fails naming the key) and is fed with the reference replaced.
  The replacement edits the decoded JSON tree (`json.Decoder.UseNumber`),
  not `model.Datagram`: a round trip through the model would drop every
  element the model does not know, and a real box's oddities are what a
  replay is for.
- **One connection per replay.** A trace with a reconnect is replayed as
  the line range of one connection. Recognising the boundaries in a trace is
  not performable — missing: a connection marker in the format (the `log`
  records carry the SHIP state lines, `ship/handshake.go:58`, but their text
  is not a contract).

### 6.4 Time (measured)

- The state machine runs on `ControllerOptions.Now` (`controller.go:45-46`,
  `:124`); a heartbeat is stamped with it (`events.go:35-36`), a limit with
  it (`events.go:143`). The replayer sets the clock to a record's `t` before
  it feeds the record.
- Between two records it steps the timer rules: while
  `ctl.Machine().NextDeadline(now)` lies at or before the next `t`, set the
  clock to the deadline and call `ctl.Step` (`controller.go:303`). `Run` is
  not started: it waits on wall time.
- **Wall clock that remains.** (a) A limit's duration: the wire carries a
  relative duration, the model turns it into an absolute end time with
  `time.Now()` and reads it back rounded to the second
  (`model/commondatatypes_additions.go:36-47`, `:50-70`); the value the
  machine gets is the recorded duration as long as less than half a second
  passes in between. The box tests have lived with exactly this since S5
  (`shapes_test.go:66-110` compares 60 s and 300 s durations). (b) The
  heartbeat's own timestamp inside the datagram is not read by the bridge
  (`IsHeartbeatWithinDuration`, `features/internal/devicediagnosis.go:43-59`,
  has no caller in `internal/eebus`). (c) The bridge's heartbeat ticker and
  the approval timeout (`pending.go:53`) affect nothing in the golden.
- **Asynchronous events.** Application-level handlers run in their own
  goroutine (`spine/events.go:108`), so the controller may act on a record
  after `HandleShipPayloadMessage` has returned. The clock therefore moves
  on only when the record's effect is visible (§6.5).

### 6.5 The golden and what makes it deterministic

The test composes as `newGCPRig` does (`gridmeter_test.go:290-340`: real
`eebus.Service` and `Controller`, the coordinator on the stub broker of
`fake_test.go`) with the replay clock, and takes the publishes as
`TestTopicGolden` does (`coordinator_test.go:95-101`: `publishAll`, then
`broker.take()`, one line per publish with topic, QoS, retain, payload).

`testdata/replay/<name>.golden` is a sequence of sections:

```
== line <n>            after record n was fed
== deadline <RFC3339>  after a timer step between two records
<publishes, the bridge's own SKI written as <own>>
```

A section exists only where the snapshot differs from the previous section.

- **Verify** (default): for each section in order — feed the records up to
  `n` (holding and rewriting per §6.3; a record that asks for an answer is
  followed by a wait for the bridge's datagram referencing it), then compare
  `publishAll` with the section until equal, at most 5 s. Records between
  sections are fed without a wait of their own. No sleep, no "quiet period":
  a run passes or fails on content.
- **Record** (`-update`): run the fake-box session live over `LinkPipe`
  with the `Recorder`, then replay it with a quiet period (the snapshot
  unchanged for 250 ms) after every record and write the sections.
  Recording is a developer's act; the committed files are what CI verifies.

Limits, stated so nobody reads more into a green replay: a change that
happens *earlier* than recorded is caught only if it is still wrong at the
next section; a change that comes and goes between two sections is not
caught. Exact timing is §5.1's business; the replay is the regression net
for what a peer sends.

The fixture session (`testdata/replay/fakebox.trace.jsonl`, recorded with
the rig's clock from `t0`): connection and discovery; heartbeat; LPC limit
6000 W active for 1 h; failsafe consumption limit 3000 W; failsafe duration
3 h; LPP limit −5000 W active; LPC deactivation; heartbeats stop; a heartbeat
at +130 s after the last one (so the deadline step into failsafe lies between
two records); a limit after it. No real device data (memory: fixtures only
from our own sessions).

| Test | Stimulus → expected | Source | Bite |
| --- | --- | --- | --- |
| `TestReplay_FakeBoxSession` (`internal/coordinator`) | the fixture → every section matches; acceptance: green 20 times in a row without `-race`, and its behaviour under `-race` is **measured and reported first** — if the library race of `eebustest.SkipLibraryRace` shows, it skips there like the other box tests | plan §8 d, §10 S11 | `events.go:35-36`: drop the `Heartbeat` call → the first heartbeat section never matches → red |
| `TestReplay_ReferenceMap` (`eebustest`, pure) | invented `send` records with counters 1, 2, 5 (5 = a heartbeat notify in between) and a replayed writer with 1, 2, 3 → a reply referencing 5 is rewritten to 3; a reply to an unrecorded counter → error naming it; an element unknown to the model survives the rewrite byte-for-meaning | §6.3 | rewrite through `model.Datagram` → the unknown-element case red |
| `TestReplay_RefusesGapAndRedacted` | records with a `gap`, resp. a `redacted` `recv`, inside the range → the replay fails with that reason before feeding past it | S10 §5 items 5, `gap` | drop the check → red |
| `TestReplay_DeadlineBetweenRecords` | two heartbeats 130 s apart with a controlled machine → a `== deadline` section with state failsafe lies between them | §6.4 | step only at record times → no such section → red |
| `TestReplay_LocalTraces` | every `*.trace.jsonl` with a `.golden` under `EEBUS_REPLAY_DIR`; without the variable the test **skips** and is not bound to any id | G6 | — |

## 7. Fuzz targets

| Target | Where | Exists | Property asserted | Seeds |
| --- | --- | --- | --- | --- |
| `FuzzInvariants` | `internal/cs/fuzz_test.go:28` | **yes** (S4); S10 adds the journal chain | after every step: effective limit ≥ 0; in init/failsafe it is the failsafe limit or a stricter test limit; states change along `allowed`; failsafe is not left on a timer before the duration minimum without heartbeat; a NACKed limit leaves `Stored` alone; after `Tick` no deadline in the past | two inline (`:29-30`) |
| — extended here | same | no | new operations: `ApproveConfig` with consumption and production values (negative, NaN, ±Inf by argument 253…255), `SetFailsafe` with raw values, `ClearTestLimit`, `RestoreDeactivation`; limit values NaN and ±Inf. New checks: a refused `SetFailsafe` or `ApproveConfig` changes neither `Status.Failsafe` nor `Status.Duration`; `Status.Failsafe` is never negative or NaN; `Status.Duration` stays within 2 h … 24 h | plus one per new operation |
| `FuzzLoad` | `internal/config/fuzz_test.go` | no | `Load(bytes, env)` with the bytes as YAML and a second input as the value of one `EEBUS_*` key chosen by a byte from `Config`'s yaml tags: never panics; returns exactly one of config and error; a returned config passes `Validate` again and holds no NaN or ±Inf in any float field (`validate_test.go:133` is the unit test of that rule) | the template the loader test reads (`config_test.go:345`), `minimumYAML` (`validate_test.go`), empty, a non-map root, lower-case keys, keys differing in case, an anchor/alias, `.nan`, a duration without unit |
| `FuzzSetPayload` | `internal/coordinator/fuzz_test.go` | no | any payload on each of `cs/trace`, `cs/test_limit`, `cs/test_limit_lpp` through `onSet` (`command.go:29-54`) with a recording `Source`: never panics; `SetTestLimit` only with a finite w > 0; `ClearTestLimit` only for a number equal to 0; the trace switch only for a boolean payload; any other payload calls nothing | the payloads of `TestCommands` (`coordinator_test.go:233`), `0`, `-1`, `1e400`, `NaN`, `{"val":null}`, `{"val":"4200"}`, `[1]`, empty, `0x10`, `1_000` |
| `FuzzGridMeterPayload` | same file | no | any payload and retain flag through `gridMeterHandler` (`gridmeter.go:83-112`) of each configured input: never panics; `FeedGridMeter` at most once, **only with a finite value whose magnitude is below 2⁶³/10⁴** (what `NewScaledNumberType` can state, `model/commondatatypes_additions.go:357-383`); feed-in energy ≤ 0; `live == !retain`. **Red today** (F-l) | the payloads of `TestGridInput_Payloads` (`gridmeter_test.go:139-170`), `1e306`, `1e17`, `-0` |
| `FuzzWrite` | `internal/web/fuzz_test.go` | no | `adapter.Write` (`adapter.go:252-274`) with any key and value: never panics; `SetTestLimit` only with a finite w > 0; an unknown key is `ErrNotWritable` | `0`, `4200`, `-1`, `NaN`, ` 42 `, `1e400`, empty |
| `FuzzParse` | `internal/trace/fuzz_test.go` | no (S10 has `FuzzRecordRoundTrip` from the writer's side) | any bytes as one line through `trace.Parse`: never panics; a returned record, written again by the recorder's encoder and parsed, is the same record; a line over 1 MiB is an error, not a truncation | every line of `testdata/trace.golden.jsonl` (S10), a line with an unknown `k`, with both `text` and `spine`, with invalid base64 |
| `FuzzReplayRewrite` | `internal/eebus/eebustest/fuzz_test.go` | no | any bytes as a `spine` payload through the reference rewrite of §6.3: never panics; valid JSON in → valid JSON out that decodes to the same tree except the one replaced number | the `recv` payloads of the fixture; `internal/eebus/testdata/spine/*.json` |

"Every `set` payload parser" of plan §8 d is the three MQTT commands and the
web write; pairing requests of the web pages take JSON bodies of fixed shape
(`web/pairing.go:264-283`, `:306`, `:359`) and are credential handling —
not fuzzed in S11, listed for the owner's `hunt` if wanted.

**F-l (measured).** `1e306` published on the consumed-energy topic reaches
`Source.FeedGridMeter` as `+Inf`; `1e17` as 1e20. Seen with a probe test
overlaid into `internal/coordinator` (`go test -overlay`, nothing written to
the repository): `fed: [energy_consumed +Inf live=true]`,
`[energy_consumed 1e+20 live=true]`. Cause: the payload is read unclamped
(`gridmeter.go:92`), then multiplied by 1000 (`:39-45`); `gridServer.feed`
stores it unchecked (`gridserve.go:180-195`). What the box then reads is
*inferred*, not measured: `NewScaledNumberType` converts to `int64`, and Go
leaves the result of an out-of-range conversion to the implementation. The
fix (refuse a value that is not finite or not statable, log once like any
other refused payload) is production code in `internal/coordinator` — the
coordinating session's; `FuzzGridMeterPayload` is its guard, bite: remove
the new refusal.

## 8. Make and CI

- `Makefile`: `test` with `-timeout=120s` on both lines (D12). New target
  `fuzz`: for each `Fuzz…` function found by
  `go test -list '^Fuzz' ./...`, `go test -run '^$' -fuzz '^<Name>$'
  -fuzztime $(FUZZTIME) <package>`; `FUZZTIME ?= 10s`. `go test` accepts one
  fuzz target per invocation, hence the loop.
- The seeds and the files under `testdata/fuzz/` run in every `go test`,
  with and without `-race`, on all three systems — that part costs nothing
  extra and needs no CI change.
- `ci.yml`, per G4: a job `fuzz` on ubuntu only, `make fuzz` with
  `FUZZTIME=10s`: nine targets with S10's two, about 90 s of fuzzing plus one build of five
  packages. A failure writes the input to `testdata/fuzz/<Name>/`; the job
  uploads that directory as an artifact so the input can be committed.
- The gate needs no CI step: it is in `./...` of the first `go test` line
  (`ci.yml:87`) and runs its nested pass itself.
- No sub-agent runs `make check`; the guard agent runs
  `GOMAXPROCS=4 go test -p 2 -count=1 ./internal/<pkg>/` for the package it
  works in.

Acceptance of the slice: `make check` green; `go test -count=1
./internal/conformance/` green with 167 ids classified and no `test` or
`also` row skipping; `TestReplay_FakeBoxSession` green 20 times;
`make fuzz` clean with `FUZZTIME=60s` once before the pull request.

## 9. Not performable, not determined

1. `ATC_LPC/LPP_COM_PT_CSConnection_009` beyond B7 — missing: a power cycle
   of the deployed bridge and a box over real SHIP (plan §8 c, S14).
2. `ATC_LPC/LPP_COM_PT_CSUnlAuto_002` step 1 — missing: the measured power
   of a device that enforces the limit.
3. Conformance itself — missing: a run of an official tester. The gate's
   wording stays "coverage of the ids".
4. A replay of a real box's session — missing: such a session (no real
   device data exists; the owner cannot supply any before commissioning).
5. A replay across a reconnect — missing: a connection marker (§6.3).
6. The SHIP type byte of a `text` record (S10 §5 item 1) — the replayer
   takes "decodes to `ShipData` with a payload" as the criterion, as S10
   says.
7. Not determined: the marks (`m`/`r`/`o`) of the HL-LPP rows and of the MA
   rows individually (§2.2); whether "within 120 seconds" includes the
   120th (§5.1); whether the NACK without production nominal max is a
   refusal `ATC_LPP_INS1_PT_CSTransition1_001` means (§4.3); whether the
   failsafe duration minimum is one value per device or per use case in the
   specifications' sense (F-k); whether eebus-go re-requests a subscription
   whose result did not match a callback (§6.3 — the map makes the question
   moot for the replay); the cold build time of the nested gate run on the
   CI runners (§3.1); what a box reads after F-l.
8. Not read: HL-LPP's applicability table; the SHIP, SPINE and Pairing
   Service test specifications (G5); `internal/evcc` (no input parser in it
   that a fuzz target would reach: `evcc.go` derives values from typed
   arguments).

## 9a. As built (2026-12-22)

Where the slice differs from the sections above, this list holds:

1. **Total 249**, not 167: G5 (b) adds 33 SHIP, 27 SPINE and 22 Pairing
   Service ids (`s11-transport-ids.md` §9; D1 applied, so ids of foreign
   roles stay out). The documents hold 33, 31 and 40 test cases; the 33, 32
   and 40 above were a pattern count.
2. **`library` is used** by 27 transport ids, and `also` stands beside
   `library` too. The gate runs the named upstream tests from the module
   cache (`s11-transport-ids.md` §8) instead of looking up the declaration;
   only on Linux, because some of them hold wall-clock windows of 10 ms.
3. **The gate has its own step** in `make test` and `ci.yml`, without
   `-race` and with a 10 min timeout, and is left out of the `-race` line:
   it compiles and runs upstream packages itself.
4. **Replay**: a repeated identical read or call may come fewer times in the
   replay than in the recording (the library sends no read while the same
   one is unanswered: `spine-go: spine/send.go:156-168`); the recorded answer
   then goes to the last one sent, after 200 ms. A call's key holds its
   content, so that two subscription requests are told apart. The golden
   leaves out `ts`, the publish time, and keeps `lc`. `limit_until` is compared to
   ten seconds, because the library counts it down on the wall clock. After
   each record the replayer waits until no event handler of the library runs
   (LPC and LPP handle one heartbeat on two goroutines). The session writes its
   limits without a stored duration left behind: that counts down on the
   wall clock, which a replay does not reproduce.
   Two orders in spine-go that the test link showed under load; not seen
   with a device, not reported upstream:
   - A read is noted as unanswered only after sending
     (`spine/send.go:188-193`). A faster answer leaves the note behind, and
     every later identical read is dropped. The link therefore takes 5 ms
     per message, and `PollServed` takes the note back.
   - An answer is composed first and sent later without a lock
     (`spine/feature_local.go:786-787`). A value that changes in between goes
     out before the older answer, and the reader keeps the old value until
     the next change. Recorded in eight failures; the grid rig waits for the
     box's first read. With a real box the bridge's served grid values can
     be hit the same way; the next changed value corrects it.
5. **Fuzz targets**: nine, S10's two and `FuzzReplayRewrite` included.
6. **A finding of RTS_005**: a limit write with the number but without the
   scale was judged and logged with scale 0; fixed (`mergeNumber` in
   `internal/eebus/pending.go`).
7. **Fixed after the review of both slices**: answers given before the
   coordinator had registered were missing from the limitation log; the last
   change before a stop could be; a failed save of the failsafe values was
   not repeated; a trace switch whose state could not be saved was reported
   as refused. Known and left: rows written while the clock stood in the past
   (no real-time clock, before NTP) carry that time and are deleted as old.
8. **`ATC_LPP_INS1_PT_CSTransition1_001` is `open`**, because without
   `PRODUCTION_NOMINAL_MAX`, the default, the bridge refuses an active limit.

## 10. Against the plan

- **P1** Plan §8 b and §10 count 149 ids (43 + 43 + 29 + 34). The catalog
  has 167 since S9b; the gate pins 167. The plan's S11 acceptance line
  should say so.
- **P2** `conformance-catalog.md` §2 treats HL-LPP's chapter 8 as HL-LPC's
  after substitution. One case differs: `ATC_LPP_COM_PT_CSConnection_007`
  runs five limit values in step 4, HL-LPC's namesake four.
- **P3** Plan §8 b: "a gate test fails when an id of our tabs has neither a
  test nor an entry in `coverage.tsv`". Read literally, a test *of that
  name* suffices. This note binds through `coverage.tsv` for every id and
  demands a passing run (D2), because one id-named test has never passed
  (F-a) and 76 skip in the main CI pass (F-b).
- **P4** Plan §14 moved "every `cs` row has a test named by its id" from S4
  to S11's gate. It is not a gate matter only: 69 sequences have to be
  written (§5.1).
- **P5** Plan §8 d takes the first recordings "from fake-box runs". A
  pipe-linked run leaves no trace through the libraries' logger (S10 §5
  item 4, P2 there); S11 records in the pipe (D7).
- **P6** Plan §8 b classifies the tester page's SHIP and SPINE ids as
  `library`. They are in no file S11 writes; their test specifications are
  now in `spec/` (§2.1). G5.
- **P7** `conformance-catalog.md` does not mention the 20 Monitored Unit
  ids of HL-MPC. They are outside the bridge's role; one line there would
  close the count.

## 11. Open owner decisions

- **G1 Declared range of the failsafe limits.** The data sets FCAPL/FPAPL
  `_01…_05` are derived from a range the manufacturer declares; the owner
  has declared the limit's range only. (a) the same as the limit: 0 … the
  nominal max of the use case; (b) other bounds, to be named; (c) declare
  none — `…CSConnection_008` step 1 and `…CSTransition7_001` then run with
  one freely chosen value and say so. **Recommended: (a)** — the bridge
  accepts every non-negative value (`cs.go:273`), so the range only fixes
  which numbers the tests send, and (a) keeps one declaration for both.
- **G2 What counts as coverage of an LPC/LPP id.** (a) the step sequence on
  the state machine binds the id; the fake box is added where the wire
  decides (D3) — 69 sequences, 4 box tests, about a dozen `also` box tests; (b) every
  id additionally needs a run through the fake box — about 70 more box
  tests, each a library session (seconds of wall time, skipped under
  `-race` where the library races). **Recommended: (a)** — the shapes, the
  NACK number, the read-back and the restart are already tested through the
  box once each; repeating the state logic there buys timing risk, not
  evidence.
- **G3 `…CSConnection_009` (black start, mark r).** (a) `open` until the
  S12 compose run or the S14 rehearsal power-cycles bridge and box, with B7
  as partial evidence; (b) accept B7 as coverage — the test specification
  lets a tester *simulate* its own black start, not the device's.
  **Recommended: (a).**
- **G4 Fuzzing in CI.** (a) a `fuzz` job on every pull request, ubuntu only,
  10 s per target (about 2 min in all); (b) as (a) plus a weekly scheduled
  run with 5 min per target; (c) no CI fuzzing, `make fuzz` locally before a
  release. **Recommended: (a)** — the seeds already run everywhere; ten
  seconds per target catches the shallow regressions a changed parser
  brings, and a scheduled job is one more thing that fails on a Sunday
  without a pull request to attach it to.
- **G5 SHIP, SPINE and Pairing Service test ids.** Their test
  specifications are now in `spec/` (about 33, 32 and 40 ids by a pattern
  count, unread). (a) not in S11; a later slice reads them and adds them as
  `library` rows, each with the upstream test named; (b) add them in S11.
  **Recommended: (a)** — about 105 ids, each needing a read of the test
  case and of the libraries' tests (Fable work), and none changes what the
  bridge does.
- **G6 A real box's trace as fixture.** Plan §8 d makes the commissioning
  day's recording the regression fixture; a trace holds SKIs, serials,
  addresses and, with MGCP, the household's power (S10 §6). (a) never
  committed: it stays in a git-ignored directory and `TestReplay_LocalTraces`
  replays it where `EEBUS_REPLAY_DIR` points; (b) committed after
  pseudonymising the SKIs (the replay does not depend on their value, §6.3;
  serials and addresses inside the datagrams remain and would need the same
  treatment); (c) committed as recorded. **Recommended: (a)** — the
  repository is public; a local fixture still guards the owner's releases,
  and (b) can follow once somebody has looked at what a real trace holds.

**Owner, 2026-12-22:** G2 (a), G4 (a), G5 (b) — the SHIP, SPINE and Pairing
Service ids join the catalog in S11, classified in `s11-transport-ids.md` —,
G6 (a). G1 (a) and G3 (a) were set by the coordinating session as recommended
and announced to the owner.
