# Findings in the enbility libraries, not reported

A collection to report from, if the owner decides to. As of 2026-12-29 none of
the entries below is reported upstream by us; what is, stands in
[`fork-diff-facts.md`](fork-diff-facts.md) §8 and §9. Lines are those of the
upstream tags `spine-go v0.8.0`, `ship-go v0.7.0` and `eebus-go v0.8.0`.

> The EEBus specifications named here are © EEBus Initiative e.V., are not
> included in this repository and can be obtained from <https://www.eebus.org>.
> What is said about them is our reading.

**Measured** means a test or a run showed it; **read** means it follows from
the source only. Before a report: check the upstream `dev` branch and its
issues for the same subject; that was not done for these entries.

## Bugs

### B1 spine-go: a discovery entry without role, type or number panics

- **Where**: `spine/device_remote.go:295` (`unmarshalFeature`) dereferences the
  feature number, type and role unchecked; `:226` the entity type, `:244` the
  feature description.
- **Trigger**: a `nodeManagementDetailedDiscoveryData` reply with one feature
  that lacks `role`.
- **Effect**: nil pointer panic, measured. Over SHIP the read pump recovers and
  closes the connection (`ship-go: ws/websocket.go:183-203`), read.
- **Fix**: ignore the entry; SukramJ/spine-go `25a5bfe`, with
  `spine/lenient_discovery_test.go`.

### B2 spine-go: the content of a reply is answered with an error result

- **Where**: `spine/device_local.go:450-452` and `:373`.
- **Trigger**: a discovery reply without `deviceInformation`.
- **Effect**: a result with error 1, measured. SPINE Protocol Specification
  V1.3.0, 5.2.4: for a reply only the transmission is acknowledged
  (`TC_SPINE_COMP_004`).
- **Fix**: as B1, same commit.

### B3 ship-go: a device that connects before its pairing request stays pending

- **Where**: `hub/hub_pairing.go:616` (`OnPairingSuccess`) trusts the device but
  does not approve its waiting handshake; `RegisterRemoteService` does (`:168`).
- **Trigger**: the control box dials, then announces its request (SHIP Pairing
  Service, listener mode).
- **Effect**: trusted, never connected: watched for 330 s, twice, measured. A
  box that gives up and dials again was not measured.
- **Fix**: `ApprovePendingHandshake` there; SukramJ/ship-go `v0.7.0-sukramj.2`.

### B4 ship-go: two pairing requests at the same instant are both accepted

- **Where**: `pairing/listener.go:191-283`: nothing is held between the check
  and `stopListeningInternal`, and after a start `evaluateCurrentEntries`
  (`:103`) runs beside the mDNS callback.
- **Trigger**: two valid requests on two goroutines; the hub does it itself
  when the trusted unit is removed while requests are announced.
- **Effect**: measured, in 49 of 200 rounds with two deliveries, in 3 of 200 on
  the hub's own path. `TC_SPS_PROC_006` wants exactly one.
- **Fix**: evaluate one request at a time; as B3.

### B5 ship-go: a report of an older mDNS state can cancel a dial

- **Where**: `hub/hub_mdns.go:124-144` (`cleanupRemovedMdnsEntries`) cancels the
  attempt for every SKI missing from the reported entries, also when a newer
  report had it.
- **Trigger**: the box's SHIP record arrives right after its pairing request.
- **Effect**: rare. 300 rounds: one logged cancel, and two boxes not connected
  after 4.5 s, one of them without a logged cancel and unexplained.
- **Fix**: none; the tests announce the box first.

### B6 spine-go: a reply can overtake a newer notify

- **Where**: `spine/feature_local.go:786-787` (`processRead`): the data is copied
  before the reply is sent, without a lock over both.
- **Effect**: the peer can end with the older value. Read; that it was ever
  measured is not on record here.
- **Fix**: none. The owner decided against a report on 2026-12-22.

### B7 spine-go: the request cache is filled after sending

- **Where**: `spine/send.go:188-191` (`Sender.Request`).
- **Effect**: an answer that arrives before `addMsgCounterHashToCache` finds no
  entry; the entry added afterwards stays, and the next equal request is not
  sent (`:163-166`). Read.
- **Fix**: none. Decision as B6.

### B8 spine-go: the notify after a partial write drops the delete filter

- **Where**: `spine/feature_local.go:372-378`, `spine/function_data_cmd.go:46-53`.
- **Effect**: a box reads a deactivated limit with its old duration.
- **Fix**: none.

### B9 eebus-go: no `DataUpdateLimit` for a write without a value

- **Effect**: the application misses the change; the bridge re-reads the limit
  (`limitWatcher`). The write itself was discussed in enbility/eebus-go#255.

### B10 spine-go: concurrent subscriptions or bindings overwrite each other

- **Where**: `spine/subscription_manager.go:27` (`AddSubscription`) and `:79`,
  the same in `spine/binding_manager.go` (`AddBinding`, `RemoveBinding`): the
  entries are read, a copy is changed and stored, without a lock over the three.
- **Trigger**: the device subscribes on its own goroutine while a request of the
  peer arrives, as both do after the discovery.
- **Effect**: an acknowledged entry is lost, or a removed one stays. Measured:
  once in a CI run of the bridge, and in the first round of a test with eight
  goroutines.
- **Fix**: a lock, released before the events are published; SukramJ/spine-go
  `5fcaa1d`, with `spine/manager_lost_update_test.go`.

## Deviations and oddities

Harmless for the bridge so far; candidates for a question rather than a bug.

| # | What | Where |
| --- | --- | --- |
| O1 | an unanswered detailed-discovery read is not repeated | spine-go `spine/device_local.go:148`, a TODO; no retry seen in 1.5 s |
| O2 | the incoming `specificationVersion` is not checked, malformed ones are answered; tolerated by `TC_SPINE_COMP_006` | spine-go `spine/device_remote.go:155` |
| O3 | a partial notify or write without `cmd.function` is refused with error 7; the check is deliberate | spine-go `spine/device_local.go:360-373` |
| O4 | the subscription data lists the own subscription to the peer's NodeManagement; `TC_SPINE_SUBS_002` can be read as wanting no such entry | spine-go `spine/subscription_manager.go:245-260` |
| O5 | a removed trust is announced with the reason `unspecific`, although SHIP has `removedConnection` | ship-go `hub/hub_pairing.go:188-216`, `ship/connection_lifecycle.go:15-23` |
| O6 | the connection is closed 100 ms after the announce, the announced 500 ms are not used | ship-go `ship/connection_lifecycle.go:76-126` |
| O7 | the client returns a select it builds itself, not the received one | ship-go `ship/hs_prot.go:166-169` |
| O8 | the server's select is always 1.0 and JSON-UTF8, whatever was announced | ship-go `ship/hs_prot.go:40-75` |
| O9 | brand, model, type and serial are cut at 32 bytes, also inside a UTF-8 character | ship-go `mdns/mdns.go:148-153` |
| O10 | the check that `txtvers` leads a TXT record is switched off | ship-go `mdns/helper.go:7-21` |
| O11 | application handlers get every event on a goroutine of its own, so two messages can be seen in the wrong order; measured: a limit write before the heartbeat ahead of it, up to 9 of 450 runs under load. The bridge waits (`settle` in `internal/eebus/events.go`) | spine-go `spine/events.go`, `Publish` |

O5 to O10 are read, except the reason and the 100 ms, which
`TestATC_TC_SHIP_TERM_001_TrustRemoved` logs.
