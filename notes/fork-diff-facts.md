# evcc's eeBUS forks against upstream, and ours

> **Specification notice.** The EEBus specifications cited in this note are
> © EEBus Initiative e.V. (Cologne). They are not included in this repository
> and can be obtained from <https://www.eebus.org>. Statements about them are
> **our reading in our own words**, not the specification text; only passages
> in quotation marks next to a document, version and section are verbatim.
> Document short names and versions are those of `lpc-lpp-facts.md`.

Read on 2026-12-21; §3 and §4 were checked against the specifications in the
untracked `spec/` directory. The question: the bridge builds on upstream `enbility/eebus-go v0.8.0`, `ship-go v0.7.0`,
`spine-go v0.8.0`; evcc replaces two of them with forks. What do the forks
carry that upstream lacks, and does our scope (CS LPC/LPP, MA MGCP/MPC,
pairing) need it?

## 1. What was measured

evcc HEAD `f8b532c8a`, `go.mod`:

```
29   github.com/enbility/eebus-go v0.8.0
30   github.com/enbility/ship-go v0.7.0
31   github.com/enbility/spine-go v0.8.0
267  replace github.com/enbility/spine-go => github.com/andig/spine-go v0.7.1-0.20261130230853-fbddb744aaa2
269  replace github.com/enbility/eebus-go => github.com/andig/eebus-go v0.7.1-0.20261130230853-d7357e5e38b1
```

ship-go is not replaced. evcc's `main` on GitHub carried the same three lines
on 2026-12-21 (`gh api repos/evcc-io/evcc/contents/go.mod`).

The pinned commits (andig/eebus-go, branch `rollup/dev-inactive-limit`;
andig/spine-go, branch `rollup/evcc`) and the upstream tags were compared with `git diff --stat <tag> <pin>` (the tree
difference, so merge commits cannot hide anything) and
`git log --no-merges <tag>..<pin>`.

| Module | Pin | Upstream tag | Tag is ancestor of pin | Upstream commits missing in pin |
| --- | --- | --- | --- | --- |
| eebus-go | `d7357e5e38b1483ae5cc3049e8d7e421e6c3fecf` (2026-11-30) | `v0.8.0` = `986d623` | yes | 0 |
| spine-go | `fbddb744aaa2f85354f65a8dd1f95db0a5621f78` (2026-11-30) | `v0.8.0` = `726b2fa` (a release merge; its second parent `1628072` is the upstream `dev` head the pin is based on) | no, but `git log --no-merges fbddb74..v0.8.0` is empty | 0 |

Tree difference **eebus-go** `v0.8.0..d7357e5` — 10 files, +256 −54:

| Files | Commits | Content |
| --- | --- | --- |
| `usecases/{cs,eg}/{lpc,lpp}/public.go` (+14 −… each) and their `public_test.go` | `7e1f121`, `f8d6395` (cherry-pick of the same), `194fe70` (tests) | "Don't require a value for inactive load control limits" |
| `.github/workflows/default.yml`, `.golangci.yml` | `afed325` | upstream's own `dev` commit after the tag ("Fix Go 1.25 lint in CI"); no code |

Tree difference **spine-go** `v0.8.0..fbddb74` — 10 files, +460 −50, of which
159 added lines outside tests:

| Files | Commits | Content |
| --- | --- | --- |
| `spine/nodemanagement.go` (+127), `spine/device_local.go` (+8), `spine/nodemanagement_detaileddiscovery.go` (+4), tests and fixtures | `668005b`, `f9663e2`, `e23ab85`, `3757d61` | "defer subscription and binding requests received before discovery (#98)" |
| `spine/device_remote.go` (+20), test | `cf9c890` | "keep unchanged features on repeated detailed discovery" (Fixes #112) |

## 2. evcc's fork bumps, one by one

The subjects are evcc's commits that moved the `replace` lines.

| evcc commit | Subject | In upstream v0.8.0? | Evidence | Our scope |
| --- | --- | --- | --- | --- |
| `82a3f643a` (2026-07-07) | fix GridGuard entity type removed from LPC/LPP | **yes** | `eebus-go v0.8.0: usecases/cs/lpc/usecase.go:45-48` lists `GridGuard` and `CEM` | needed, and present |
| `5215bb9e3` (2026-07-25) | OHPCF re-boost fix (spine) | **yes, by exclusion** — the only fork-only spine changes are the two rows above; the commit itself was not traced | tree diff §1 | not in scope (OHPCF) |
| `a0a06606a` (2026-09-30) | persist full-list writes to the remote cache | **yes** | upstream `baa3a07` "Persist full-list writes to the remote feature cache (#261)" is in `git log v0.8.0`; PR enbility/eebus-go#261 merged 2026-09-30 | client side (EG/CEM writing to a remote); not our side, and present |
| `b06324e15` (2026-11-29) | GCP-actor MGCP | **yes** | upstream `305ed90` "announce GCP actor as GridConnectionPoint (#265)" in `git log v0.8.0`; `usecases/ma/mgcp/usecase.go:25` expects `GridConnectionPoint` | needed for MA MGCP, and present |
| `408f9a056` (2026-07-25) | accept an inactive §14a limit without a value (eebus-go) | **no** | fork-only `7e1f121`; upstream PRs enbility/eebus-go#255 and #271 closed unmerged, the latter on 2026-12-13 with "Fixed in the evcc fork: evcc-io/eebus-go#2" | see §3 — handled without the fork |
| `c7c7ae3fe` (2026-08-04) | deferred early subscribe/bind requests (spine) | **no** | fork-only `668005b`…; upstream issue enbility/spine-go#98 **open**; PR #107 closed unmerged 2026-12-13 ("Fixed in the evcc fork: evcc-io/spine-go#1") | see §4 — **in scope, no way around the library** |
| (no own evcc commit found for it; part of the pin since 2026-11-30) | keep unchanged features on repeated detailed discovery (spine `cf9c890`) | **no** | upstream issue enbility/spine-go#112 closed "not planned" 2026-12-13, PR #113 closed unmerged ("Fixed in the evcc fork: evcc-io/spine-go#2") | see §5 — touches MA MGCP/MPC only |

## 3. eebus-go `7e1f121`: inactive limit without a value

What it changes: `ConsumptionLimit()` / `ProductionLimit()` of CS and EG no
longer return `ErrDataNotAvailable` when the stored limit has no `value` but
`isLimitActive` is false; they report `IsActive false, Value 0`. An **active**
limit without value still errors.

Upstream v0.8.0, CS side:

- `usecases/cs/lpc/public.go:39-42` — `value.Value == nil` → return with
  `resultErr = api.ErrDataNotAvailable` (set at `:32`).
- A remote write without a partial filter replaces the stored list
  (`spine-go v0.8.0: spine/function_data.go:59-63`), so a full-list write
  `[{limitId, isLimitActive:false}]` leaves the limit without value. A
  partial write is merged and keeps the earlier value (`:65-79`).
- The local limit starts with value `0` (`usecases/cs/lpc/usecase.go:264-270`),
  so the case needs a remote full-list write.

Effect on a bridge that reads through the upstream getter (as evcc's
`updateConsumptionLimit` does, `evcc: hems/eebus/events.go:148-165`): the
deactivation is logged as an error and **not stored**; a limit that was
active stays in force until its duration ends (for ever without a duration),
and in `init`/failsafe the write does not count as "limit written".

Is it legal on the wire? Disputed. andig cites the LPP specification
(Table 23: with `isLimitActive false` the "value Elements SHALL be ignored")
and the LPC test specification's list of valid messages; upstream's
maintainer answers "The EG is not allowed to delete value or send a full
write without value set … The changes to the CS usecases, though, I think are
wrong in general" (enbility/eebus-go#255, comments of 2026-07-28). The device
that triggered the change was a heat pump acting as CS read by evcc as EG
(the EG-side getters), not a control box.

What the specifications say (our reading, 2026-12-21):

- The limit list is written with the partial option, which a CS must
  support (LPC TS V1.0.0 §3.2.2.2, Table 21); in a partial write only the
  elements present are overwritten (§3.4.1.4). A deactivation that carries
  `isLimitActive` alone is therefore regular and **leaves the stored value
  in place** — the test specification lists such message shapes
  (HL-LPC V1.0.2 §6.11.4).
- In the limit data the value is marked as changeable, not as something the
  client may create or delete (LPC TS §3.2.2.2, Table 23, with the meaning
  of the mark in §3.1.3); and a **full** transfer has to carry the mandatory
  elements of a value, number and scale (SPINE IG V1.0.0 §3.3). A full-list
  write without `value` is thus outside what the specifications describe —
  upstream's maintainer reads them correctly on the wire format.
- With `isLimitActive` false the limit's time period and value are to be
  ignored by the receiver (LPC TS and LPP TS, Table 23) — andig reads the
  receiver's duty correctly: a reader that fails on a missing value of an
  **inactive** limit is stricter than the rule.

So both sides are right about their half: the write is malformed, and the
reader should still not trip over it. A tolerant reader is the conforming
choice for a receiver and costs nothing. Whether any control box sends such
a write remains **unverified**.

**Our scope:** affected in principle (CS LPC and LPP getters), probability
unknown (the box vendor is unknown). **No fork needed**: the adapter reads
the limit itself through the exported server helper —
`server.NewLoadControl(localEntity)`, `GetLimitDescriptionsForFilter`,
`GetLimitDataForId` (the three calls the upstream getter makes,
`usecases/cs/lpc/usecase.go:94-119`, `public.go:34-39`) — and applies the
fork's rule: inactive without value is `IsActive false, Value 0`; active
without value is an error. About 30 lines, covered by a fake-box test that
sends the value-less full-list write as a raw SPINE write
(`spineapi.SenderInterface.Write`, `spine-go: api/sender.go:34`). The
partial shapes of HL-LPC §6.11.4 are sent through the same helper, so the
reader is also proven on the regular case (stored value kept, flag changed).

## 4. spine-go `668005b`: requests that arrive before discovery

Upstream v0.8.0: a `nodeManagementSubscriptionRequestCall` or
`nodeManagementBindingRequestCall` that arrives before the sending device's
detailed-discovery **reply** was processed fails in `addressDetails` with
`invalid addresses` (`spine/util.go:47-78`): the remote device has no address
and no features yet. Nothing retries it. After a reconnect the remote device
object is created anew, so a peer that re-subscribes or re-binds at once runs
into it (enbility/spine-go#98, with a recorded evcc trace and a confirmation
of the fix by the reporter on 2026-08-04).

The fork queues such a request per SKI (at most 32), processes it when the
discovery reply has built the device, answers then, and answers with a
timeout error after `defaultMaxResponseDelay` (10 s)
(`andig/spine-go fbddb74: spine/nodemanagement.go:137-238`,
`spine/device_local.go:448-452`, `spine/nodemanagement_detaileddiscovery.go:71-73`).

**Our scope: directly affected, on the side we cannot control.** We are the
server; the box is the client that must

- bind to our `LoadControl` and `DeviceConfiguration` servers — without the
  binding every limit write is refused (`spine/device_local.go:439-441`), and
- subscribe to our `DeviceDiagnosis` server to receive our heartbeat.

If a box sends these early — typically after **our** restart (add-on update,
host reboot), when it still knows our addresses — upstream rejects them. What
follows depends on the box (retry, reconnect, give up): **unverified**. On our
side the state machine would see heartbeats but never a limit, go
`init → unlimited/autonomous` after 120 s and report "no limit" while the
grid operator believes it can dim. There is no application-level workaround:
the rejection happens inside `DeviceLocal.ProcessCmd`.

What the specifications say (our reading, 2026-12-21): the pre-scenario
steps — discovery, binding, subscription — are to be performed again after
every reconnection (LPC TS V1.0.0 §3.3), the client binds before it writes
(§3.3.3), and both partners have to cope with messages arriving in another
order than the specification's sequence shows (§3.1.7). Subscriptions are
to be kept persistently by both partners and bindings should be (SPINE
V1.3.0 §7.4.1, §7.3.1), which makes a peer that re-uses addresses it already
knows plausible. As soon as the SHIP connection is in data exchange, an
incoming SPINE message has to be processed without waiting for anything
else (SHIP IG V1.0.0 §2.1 — written about access-method requests, not about
discovery). **None of the passages read says that a server must hold a
binding or subscription request until it has read the requester's discovery
data, or that it may reject it** — the specification is silent on the exact
case, so the fork's queue is a robustness measure, consistent with §3.1.7,
not a requirement. SPINE IG §2.6 recommends that a peer whose request went
unanswered retries after delays (30 s, 5 min, 15 min as examples) before it
resets the connection — but that is for a timeout; a request answered with
an error is a completed exchange that "SHALL NOT trigger a retry mechanism"
(SPINE IG V1.0.0 §2.6.1). Our inference, not a statement of the guide: a
box that follows it and gets `invalid addresses` as an error result has no
reason to retry, which makes the fix more important, not less. What a real
box does stays **unverified**.

Whether a first connection can hit it: a peer needs our feature addresses to
address the request, which it normally has only after reading our discovery
data; the order relative to **its** reply to our read is the peer's choice.
Not excluded, **unverified**.

## 5. spine-go `cf9c890`: repeated detailed-discovery reply

Upstream v0.8.0: a detailed-discovery reply for a known entity removes all
its remote features and creates new ones
(`spine/device_remote.go:240-241`); their cached function data is gone and no
event tells the use cases (enbility/spine-go#112). The trigger seen in the
field (a discovery notify without `lastStateChange`, rejected, then re-read)
is gone in v0.8.0, which contains `44f5386` "accept unchanged and
lastStateChange-less discovery notifies (#109)"; the data loss on any other
repeated reply remains.

**Our scope:** the cached remote data we use is the box's measurement
descriptions and values (MGCP/MPC). The LPC/LPP heartbeat is taken from the
notify payload itself (`eebus-go: usecases/internal/heartbeat.go:10-22`), and
limits live in our **local** server features, so LPC/LPP do not depend on
it. Effect if hit: grid values "not available" until reconnect. Useful, not
critical.

## 6. What the bridge builds on

Each library is a fork of the upstream tag plus fixes, pinned with a `replace`
in `go.mod`. `replace` works because this repository is the main module of a
binary. The forks keep upstream's licence.

| Module | Pin | Beyond the upstream tag |
| --- | --- | --- |
| spine-go | `SukramJ/spine-go` `v0.8.0-sukramj.5` | the deferral of early requests (§4) and the kept features (§5): `668005b f9663e2 e23ab85 3757d61 cf9c890`; three fixes of our own (§10, §12), and the changes of §13 and §16 |
| ship-go | `SukramJ/ship-go` `v0.7.0-sukramj.6` | a copy-on-write fix of an mDNS entry (§7), two fixes of the Pairing Service (§11), and the changes of §13 to §16 |
| eebus-go | `SukramJ/eebus-go` `v0.8.0-sukramj.3` | four fixes (§8) and the changes of §16; not the change of evcc's fork, which the bridge's own limit reader replaces (§3) |

`internal/eebus/spinefix_test.go` feeds early requests through a local device
and fails with `invalid addresses` without the spine-go fork;
`internal/eebus/service_test.go` holds the three versions. When upstream
releases an equivalent of a fix, its `replace` can go and the test stays.

## 7. ship-go: race on an mDNS entry

`processShipMdnsEntry` changes the `*api.MdnsEntry` held in `m.entries` without
`m.mux` (`mdns/mdns.go:1220-1232` at v0.7.0) while `copyMdnsEntries` copies it
under the lock (`:867-879`), reached from `Hub.RegisterRemoteService`
(`hub/hub_pairing.go:184`). It hits the bridge when a box is trusted while mDNS
updates a known entry. The fork has a fix (`82e4727`) with a `-race` test.

## 8. eebus-go: the four fixes

Upstream lines at v0.8.0:

| Defect | Effect on the bridge | Upstream |
| --- | --- | --- |
| Two concurrent removals of one remote device use stale indices (`usecases/usecase/usecase.go:229-258`): `slice bounds out of range` | the process ends; reproduced on v0.8.0 with the upstream report's test, not seen in the bridge | enbility/eebus-go#274 (fix by its author) |
| `RemoteEntitiesScenarios()` returns the internal slice (`:127-132`) | data race; the bridge no longer calls it | #401, PR #402 |
| `useCaseDataUpdate` sorts the use case's own `ServerFeatures` slice (`usecases/usecase/events.go:109`, `:118`) | data race whenever a box connects | #403, PR #404 |
| With several DeviceDiagnosis servers at the box, CS LPC/LPP never subscribe the heartbeat if the binding event is handled before the device connected event (`usecases/cs/lpc/events.go:40-49`, `:119-141`; same in `cs/lpp`) | no heartbeat, so failsafe although the box is alive; `TestBox_TwoGuardEntities_HeartbeatAfterBinding` failed 109 of 2160 times under load, 0 of 2160 with the fix | #405, PR #406 |

## 9. Known behaviour, and what was reported upstream

| Behaviour | Bridge | Upstream |
| --- | --- | --- |
| ship-go mDNS entry race (§7) | fork | enbility/ship-go#250, fix PR #251 |
| spine-go: unfiltered notify data is shared with asynchronous handlers (`spine/function_data.go:59-63`, `spine/feature_local.go:839-856`) | the tests that hit it skip under `-race`; whether the bridge's side can hit it is **unverified** | enbility/spine-go#190 |
| eebus-go: no `DataUpdateLimit` for a write without a value | the bridge re-reads the limit after such a write (`limitWatcher`) | not reported; the write itself was discussed in enbility/eebus-go#255 |
| spine-go: the notify after a partial write drops the delete filter (`spine/feature_local.go:372-378`, `spine/function_data_cmd.go:46-53`) | the box reads a stated deactivation with its old duration, as with evcc | not reported |
| spine-go: the incoming `specificationVersion` is not compared (`spine/device_remote.go`, `HandleSpineMesssage`) | malformed versions are answered, `TC_SPINE_COMP_006` | not reported |
| spine-go: a partial notify or write without `cmd.function` is refused with error 7 (`spine/device_local.go`, `ProcessCmd`) | a box that leaves it out can't write a limit; whether one does is **unverified** | not reported |
| spine-go: a detailed-discovery read that stays unanswered is not repeated (a TODO in `SetupRemoteDevice`) | the box stays unknown until the next connection | not reported |

## 10. spine-go: incomplete discovery entries, errors for replies

Measured on 2026-12-29 at `v0.8.0-sukramj.1` with a peer below SHIP
(`internal/eebus/rawpeer_test.go`); fixed in `v0.8.0-sukramj.2`, not reported
upstream (the owner's decision).

- A discovery entry of a feature without a role, a type or a number panicked
  in `unmarshalFeature` (`spine/device_remote.go`). Over SHIP the read pump
  recovers and closes the connection (`ship-go: ws/websocket.go:183-203`,
  read, not measured). Such an entry is ignored now, the rest is used.
- A `reply` whose content failed a check was answered with an error result.
  Our reading of the SPINE Protocol Specification V1.3.0, 5.2.4: for a reply
  only the transmission is acknowledged. No error is sent now.

`TestATC_TC_SPINE_COMP_003_UnknownElementsInDiscovery` and
`TestATC_TC_SPINE_COMP_004_InvalidReply` (its second case) fail without them.

## 11. ship-go: a waiting box and simultaneous pairing requests

Found on 2026-12-29 by the pairing tests at `v0.7.0-sukramj.1`, fixed in
`v0.7.0-sukramj.2`. Both concern the Pairing Service (the QR code), not a box
trusted by its SKI.

- A box that connected before its request was accepted was trusted but never
  connected, watched for 330 s: `OnPairingSuccess` did not approve the waiting
  handshake. Test: `TestATC_TC_SPS_TRUST_001_ConnectionAfterRequest`, subtest
  `ours_box_dials_first`.
- Two requests at the same instant were both accepted in some rounds. Test:
  `TestATC_TC_SPS_PROC_006_SameInstant`.

The faults found and not reported are collected in
[`upstream-findings.md`](upstream-findings.md).

## 12. spine-go: a lost subscription or binding

Found on 2026-12-29 by a failed CI run of
`TestATC_TC_SPINE_SUBS_002_DeletedTwice` at `v0.8.0-sukramj.2`: the peer's
subscription was acknowledged and not listed. `AddSubscription`, `AddBinding`
and both removals read the entries, change a copy and store it without a lock.
The bridge adds its own subscriptions while the box's arrive, so one could
overwrite the other. Fixed with a lock in `v0.8.0-sukramj.3`
(`spine/manager_lost_update_test.go`). Whether it ever hit a real box is
**unverified**; a box whose subscription to our DeviceDiagnosis is lost would
get no heartbeat notifications (inferred).

## Unverified

- Whether any control box sends a full-list limit write without value
  (§3). Which reading of the specification is right is resolved there: the
  write is malformed, the tolerant reader is still correct.
- What a real control box does after an `invalid addresses` result, and
  whether it sends early requests at all (§4).
- That evcc users run the pinned spine tree against real control boxes
  without the §4 failure: plausible from the dates (in evcc since
  2026-08-04), not measured.
- The OHPCF commit `5215bb9e3` was located by exclusion only (§2).
- The tree of `evcc-io/spine-go` / `evcc-io/eebus-go` was not diffed; only
  their pull-request lists and branch names were read.

## 13. spine-go `v0.8.0-sukramj.4` and ship-go `v0.7.0-sukramj.3`

Behaviour of our own, not reported upstream; every change is listed in the
fork's `FORK.md`. What the bridge relies on:

- spine-go: a write without a message counter is refused; approvals are counted
  per write; a refused write leaves the stored entries as they are; times with
  an offset are read, and a duration that `time.Duration` can't hold is an
  error; one device address belongs to one connected device, and a device
  changes its own bindings and subscriptions only.
- ship-go: a trusted box is always connected, whatever waits for trust; a box
  of the Pairing Service gets its SKI from its certificate, first carried by
  `RemoteServiceConnected`; `UnregisterRemoteService` ends every entry, dial
  and connection of a box, also of one without a SKI; what is kept about
  announced services is limited to 128 entries, a chosen number.

`TestATC_TC_SPS_TXT_005_UnknownKeys` missed its connection under load once in
320 runs with ship-go `v0.7.0-sukramj.2`, in none of 320 with
`v0.7.0-sukramj.3` (2026-12-30, the two side by side), and once before that with
the newer code; `TestATC_TC_SPS_DIGEST_001_ValidAndInvalidDigest` did in CI. §14
fixes a cause that fits; there is no trace that proves it was this one.

## 14. ship-go `v0.7.0-sukramj.4`

Behaviour of our own, not reported upstream; `FORK.md` describes it.

- The first SHIP message could be lost when it arrived before the handshake had
  started, in upstream too. The connection then failed or both sides waited 10 s
  for their timeout, and it came after another attempt. Measured on 2026-12-30
  under load with the race detector, both versions alternating: 24 hangs in
  159,779 handshakes with `v0.7.0-sukramj.3`, none in 159,012 with this one.
- A failed connection attempt is always followed by another one, and one attempt
  runs per SKI at a time. An approval and a prolongation request are ready for
  the answer before they are sent. Neither gap was ever seen without forcing it.
- Without a waiting time from the other side the wait for a prolongation reply is
  66 s; it was 66 µs. The bridge does not reach this path, it allows waiting for
  trust all the time.

## 15. ship-go `v0.7.0-sukramj.5`

Behaviour of our own, not reported upstream; `FORK.md` describes it. The hello
phase follows SHIP TS 1.1.0 §13.4.4.1.3 more closely.

- After the user accepts a box, the bridge sends "ready" and waits for the
  "ready" of the box, 60 s and longer if the box asks for it. Before, it went on
  at once, and pairing failed when the box still waited for its own user.
- A box that is ready and announces 1 s to 30 s of waiting no longer ends the
  connection.
- While the bridge waits for the user, messages, timers and the approval are
  handled one after the other. More than 16 waiting messages end the connection;
  the number is chosen.
- Left as it is: a hello that crosses our "ready" ends the connection with error
  2, which §13.4.4.2.3 and TC_SHIP_PROT_005 require. Another attempt follows.

Tested with the library on both ends, not with a real box.

## 16. ship-go `v0.7.0-sukramj.6`, spine-go `v0.8.0-sukramj.5`, eebus-go `v0.8.0-sukramj.3`

Behaviour of our own, not reported upstream; `FORK.md` of each fork describes it
and names what is chosen and what a specification asks for. What the bridge sees:

- ship-go: a failed connection ends at once. A SHIP id is checked before it is
  stored: a box with a new certificate under its old SHIP id is refused until the
  old entry is removed; the Pairing Service replaces it itself. A pairing request
  that contradicts a known service changes nothing, and one within the 15 minute
  window is evaluated when the window ends. One connection attempt runs per SKI.
  Nothing is announced during a shutdown.
- spine-go: a verdict counts for the write it was given for, and a second write
  with the message counter of one that waits is ignored. No lock is held while
  handlers run. What one remote device can register is limited.
- eebus-go: remote data with missing elements is accepted, and a write is decided
  on with everything it changes.

Tested with the library on both ends, not with a real box.
