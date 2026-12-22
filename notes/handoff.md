# Handoff — resume here (2026-12-22)

Work moves to another machine. Delete this note, and its link in `CLAUDE.md`,
in the pull request that finishes S10 and S11.

## State

- `main` holds S1–S9b (last slice: PR #11). No pull request of ours is open.
- Branch `feat/commissioning` holds notes only: the S10 and S11 guard specs
  with the owner's decisions, the plan row S10b, this note. **No Go code of
  S10 or S11 exists yet, and no test of either spec has been run.**
- Next: one pull request for S10 + S11, with auto-merge.

| Read | For |
| --- | --- |
| `2026-12-21-plan.md` §9, §10, §14 | what S10–S14 deliver |
| `s10-guard-spec.md` | limitation log, trace, report, page; decisions at the end of §12 |
| `s11-guard-spec.md` | catalog, gate, replay, fuzz; decisions at the end of §11 |
| `fork-diff-facts.md` | the three forks, upstream reports |

## Steps

1. **Transport ids** (Fable, writes `notes/s11-transport-ids.md`). Started
   and stopped on 2026-12-22 before it wrote anything; start it afresh.
   The owner wants the SHIP, SPINE and Pairing Service test ids in S11 (G5 b).
   For every id in the three test specifications (`spec/EEBus_SHIP_TestSpecification_V1.0.0.zip`,
   `spec/EEBus_SPINE_TestSpecification_V1.1.0.zip`,
   `spec/EEBus_SHIP_Pairing_Service_TestSpec_V1.0.0.zip`): the role, a summary in our own words,
   and a class — covered by our test, new test, `library` with the exact
   upstream test and what it asserts, `not-applicable` with the reason, or
   `open` with the missing input. No upstream test found means `open`, never
   `library`. Also: how the gate checks a `library` row. The earlier 33/32/40
   is a pattern count, not a measured number.
2. **S10**, in this order: the journal in `internal/cs` and the verdict
   record (coordinating session, never delegated), `internal/limitlog`,
   `internal/trace` with the library logger, the page and the report.
   S10 §10 first measures whether `eebustest.ShipBox` links without
   multicast; the recorded replay session depends on it.
3. **S11**: catalog and gate, the tests of its §5, the replayer, fuzz targets.
4. Guard tests by the `guard` agent, each with its bite; then the gates below,
   push, pull request, `gh pr merge --auto --squash`.

## Defects to fix in the same pull request

| Defect | Where | Status |
| --- | --- | --- |
| Brand, model, serial and SHIP id of the box are never set, so their topics stay empty and Home Assistant shows a fallback name | `internal/eebus/events.go`, `updateBox`; S10 X1 | read from source |
| A huge grid-meter value (`1e306` kWh) goes on as `+Inf`, `1e17` as 1e20 | `internal/coordinator/gridmeter.go`, `gridMeterHandler`; S11 F-l | reproduced by the spec agent; what the box then reads is not measured |
| `TestBox_ATC_LPC_COM_PT_CSTransition5_001` always skips: spine-go drops the delete filter, the box keeps reading the old duration. The owner accepted the library behaviour (`fork-diff-facts.md`); the test must state the deviation and still count what passes | `internal/eebus/box_test.go`; S11 F-a | reproduced, 2 of 2 runs |
| Several tests check less than their id asks | S11 §4.8, F-b … F-i | read by the spec agent |
| `failsafe.json` is saved with fsync on the library's event goroutine | `internal/eebus/failsafe.go`; S10 X2 | inferred |

## Rules that are not in `CLAUDE.md`

- Every question or decision goes to the owner as a wizard
  (`AskUserQuestion`), in German, with a recommended first option. Settled
  decisions are not asked again.
- At most one open pull request per repository; bundle slices, no stacked
  branches, auto-merge on opening.
- The owner has no real eeBUS data. Fixtures come from the specification,
  the libraries, evcc or our own fake-box sessions.
- Upstream: ask before reporting; short, plain texts with the raw data.
- No attribution lines in commits or pull requests.

## Upstream, open on 2026-12-22

ship-go #251; eebus-go #402, #404, #406 (none reviewed or commented). Issue
spine-go #190. When a release carries a fix, drop that fork's `replace` in
`go.mod` and adapt `TestEEBUSModulesArePinned`.

## Setting up the machine

1. Go as in `go.mod` (used so far: 1.27.5), golangci-lint v2 (used: 2.15.0),
   `gh auth login`. `make setup` installs the other tools and the git hooks.
2. `git clone`, `git switch feat/commissioning`, set `user.name` and
   `user.email` for commits.
3. Put the licensed specifications into `spec/`. They are git-ignored, never
   committed or uploaded, © EEBus Initiative e.V., obtainable from
   <https://www.eebus.org>. S11 cannot be finished without them.
4. Global rules and memory of the assistant are private and travel outside
   this repository.
5. Check: `make check && make build && make version-check && make vuln && make licenses`.
   The tests need no hardware and no broker.
6. Start with: "Lies notes/handoff.md und mach mit S10 + S11 weiter".
