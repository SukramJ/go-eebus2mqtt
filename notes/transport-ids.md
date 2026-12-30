# Transport test ids: SHIP, SPINE and SHIP Pairing Service

> **Specification notice.** The EEBus specifications this note refers to are
> © EEBus Initiative e.V. (Cologne). They are not included in this repository
> and can be obtained from <https://www.eebus.org>. Statements about them are
> **our reading in our own words**; only passages in quotation marks next to a
> document, version and section or requirement id are verbatim. The test ids
> are the specifications'; for the steps, values and verdicts of a test, read
> the test specification itself.

This note classifies every test case id of three test specifications for the
roles the bridge takes. The ids are in
`internal/conformance/testdata/atc_catalog.tsv`, the test bound to each is in
`coverage.tsv` beside it; where the two files and this note differ, the files
hold. **The catalog proves coverage of the ids, not conformance.**

Read on 2026-12-22. Documents, from the untracked `spec/`:

| Short name | Document | Version |
| --- | --- | --- |
| TS-SHIP | EEBus SHIP Test Specification | V1.0.0 |
| TS-SPINE | EEBus SPINE Test Specification | V1.1.0 |
| TS-SPS | EEBus SHIP Pairing Service Test Specification | V1.0.0 |

Library source: the module cache, as `go list -m` resolves the `replace`
lines of `go.mod`. Short names used in the evidence columns:

| Short | Module in the catalog's evidence form |
| --- | --- |
| `ship` | `github.com/SukramJ/ship-go@v0.7.0-sukramj.5` (import path `github.com/enbility/ship-go`) |
| `spine` | `github.com/SukramJ/spine-go@v0.8.0-sukramj.4` (import path `github.com/enbility/spine-go`) |
| `eebus` | `github.com/SukramJ/eebus-go@v0.8.0-sukramj.2` |

Go 1.27.5, host with 5 CPUs. Every statement is **measured** (read in the
named file, or run) unless marked *inferred* or *unverified*. A summary in a
table is our reading of the test case in our own words, never its text.

## 1. Result

| Document | ids | `test` | `library` | `not-applicable` | `open` |
| --- | --- | --- | --- | --- | --- |
| TS-SHIP | 33 | 14 | 15 | 1 | 3 |
| TS-SPINE | 31 | 22 | 3 | 5 | 1 |
| TS-SPS | 40 | 10 | 9 | 18 | 3 |
| Sum | 104 | 46 | 27 | 24 | 7 |

The ids of roles the bridge does not take stay out of the catalog (§9.3):
33 + 27 + 22 transport ids join the 167 of the use-case documents, 249 in all.

## 2. How the ids were measured

Three counts per document, which agree: the numbered headings of the test
case chapters, the lines that start a test case with its id, and the rows of
the overview table.

| Document | Test cases | Headings | Id lines | Overview table | Pattern count and why it differs |
| --- | --- | --- | --- | --- | --- |
| TS-SHIP | **33** | §4.1.1–§4.11.4 | 33 | Table 3 (§3.2), 33 rows | 34 distinct `TC_SHIP_…` tokens: one is the bare prefix in the naming rule |
| TS-SPINE | **31** | §4.1.1–§4.9.3 | 31 | Table 4 (§3.2), 31 rows | 32 tokens: the bare prefix `TC_SPINE_` in the naming rule; `TC_SPINE_BIND_001` is also used there as the example and is a real test case |
| TS-SPS | **40** | §4 (35) and §5, parallel requests (5) | 40 (the label is spelled "Test Case ID") | table of §3.2, 40 rows | 40 |

Applicability marks. TS-SHIP Table 3 and TS-SPINE Table 4 have a column M/O;
**all 33 and all 31 rows are `M`**. TS-SPS has no such column (its table has
id, section, DUT, requirement id, source); applicability follows from the
DUT role and the parameter sheet only. Several test cases carry a condition
on a parameter of the manufacturer's declaration; the condition is given in
the tables below as `if …`.

## 3. Roles and how a row is judged

| Document | Role under test | Bridge takes it | Source |
| --- | --- | --- | --- |
| TS-SHIP | Server | yes | the service listens on `SHIP_PORT` and announces itself (`eebus-go: service/service.go`, our `internal/eebus/service.go:114-122`) |
| TS-SHIP | Client | yes | the ship-go hub dials a trusted, announced peer (`ship: hub/hub_connections_client.go`) |
| TS-SPINE | Any (Special) | yes | every SPINE device |
| TS-SPINE | CS (Server), CS (Client) | yes | Controllable System of LPC and LPP (`CLAUDE.md`, Purpose) |
| TS-SPINE | EG (Client) | **no** | the control box is the Energy Guard (`CLAUDE.md`, Purpose) |
| TS-SPS | devA | yes, when `PAIRING_SERVICE` is on | listener mode with our secret (`cmd/eebus2mqtt/source.go`, `shipapi.PairingModeListener`); the QR text carries the secret |
| TS-SPS | devZ | **no** | the bridge never announces a pairing request; ship-go's announcer is not configured |

How a row gets its class:

- `library` only when the named upstream tests were **opened** and assert
  every expected result of the id at the library's seam. A unit seam (state
  machine, parser, hub with mocks) instead of a black box is noted, not
  disqualifying. One expected result without an assertion means `open`.
- `open` notes start with `missing: `; upstream tests that cover part are
  listed as partial evidence (they would be `also` rows, §9.2).
- Not opened is not covered: where a candidate test exists but its body was
  not read, the note says so and the class is `open`.
- Whether a cited upstream test is part of the upstream tag or of the
  SukramJ fork was not checked per test; `fork-diff-facts.md` says
  the ship-go fork is v0.7.0 plus one copy-on-write fix, so the id-tagged
  tests are *inferred* to be upstream's.

Suite methods: most upstream tests are testify suite methods. Evidence is
written `Suite.Method`; the Go test function is the suite's runner, given
once in §8.3, and the test runs as `Runner/Method`.

## 4. TS-SHIP V1.0.0 — 33 ids

Role column: S = server, C = client, S&C = both at once, S|C = either. All
marks are `M`. Server test cases apply where the DUT offers the SHIP service
(it does). Evidence paths are relative to `ship`.

| id | Role | Summary (ours) | Class | Evidence | Note |
| --- | --- | --- | --- | --- | --- |
| TC_SHIP_MDNS_001 | S | the announced TXT record has the mandatory keys with the allowed values and lengths, optional brand, model and type within their length limit (§4.1.1) | test | `internal/eebus`: `TestATC_TC_SHIP_MDNS_001_TXTRecord` | DUT is the pinned ship-go mDNS manager with a stub provider, fed from the bridge service's configuration; eebus-go's call of it is read, not run, and no PTR query is answered |
| TC_SHIP_CONN_001 | S&C | two connections to the same peer: the older one is closed, the newest kept, in time (§4.2.1) | library | `hub/hub_connections_doubleconn_conn001_test.go`: `TestDoubleConn_TC_SHIP_CONN_001_IncomingDuringInflightDial`, `…_IncomingAfterEstablished`, `…_ClosesBeforeHandshakeCompletes` | asserts connection A closed, B kept and continued, one connection left; the third closes A before B's TLS handshake ends |
| TC_SHIP_ROLE_001 | S | as server: CMI exchange, then hello | test | `internal/eebus`: `TestATC_TC_SHIP_ROLE_001_Server` | DUT is the bridge service; raw SHIP client |
| TC_SHIP_ROLE_002 | C | as client: CMI exchange, then hello | test | `internal/eebus`: `TestATC_TC_SHIP_ROLE_002_Client` | DUT is the pinned ship-go hub, not the bridge service; raw SHIP server |
| TC_SHIP_ROLE_003 | S&C | server and client at the same time towards two peers, hello on both | test | `internal/eebus`: `TestATC_TC_SHIP_ROLE_003_BothRoles` | DUT is the pinned ship-go hub, not the bridge service; raw SHIP client and server |
| TC_SHIP_SEC_001 | S\|C | certificate whose SKI does not match its public key is rejected in TLS, no pairing before | library | `hub/hub_connections_sec_test.go:237` `TestSpoofedServerCertificateAbortsTlsHandshake` (subtest `sec_001_no_prior_pairing`); server side `hub/hub_connections_unit_test.go:46` `TestVerifyPeerCertificate` (subtest `spoofed_certificate`) | client role: rejected with the SKI error, no HTTP request reaches the peer; server role at the verify hook |
| TC_SHIP_SEC_002 | S\|C | the same with the SKI of an already trusted peer forged | library | as SEC_001, subtest `sec_002_forged_trusted_ski` | as SEC_001 |
| TC_SHIP_MSG_001 | S\|C | a frame with an empty message value is ignored or the connection closed; the DUT stays usable | test | `internal/eebus`: `TestATC_TC_SHIP_MSG_001_EmptyValue` | DUT is the bridge service; it closes the connection, the test also accepts ignoring as the test case does |
| TC_SHIP_MSG_002 | S\|C | a frame with an unknown message type likewise | test | `internal/eebus`: `TestATC_TC_SHIP_MSG_002_UnknownType` | DUT is the bridge service; it ignores the message and answers the later request, the test also accepts closing |
| TC_SHIP_MSG_003 | S\|C | JSON with space, tab, line feed and carriage return between tokens is parsed | library | `ship/helper_test.go:39` `TestJsonFromEEBUSJsonWhitespace`; `ship/hs_access_test.go:346` `AccessSuite.Test_AccessMethodsRequest_WithSpaces` | the converter test covers the four kinds; `parseMessage` uses it (`ship/connection_serialization.go:133-148`); the suite test answers a request with spaces |
| TC_SHIP_CMI_001 | S | invalid CMI message type: the server answers and closes | library | `ship/hs_init_server_test.go:105` `InitServerSuite.Test_ServerWait_InvalidMsgType` | state error and the last message is the CMI reply; the close is `endHandshakeWithError` (`ship/handshake.go:258-272`), delivery before close in `ws/websocket_close_flush_test.go:22` |
| TC_SHIP_CMI_002 | C | invalid CMI message type: the client closes without a message | library | `ship/hs_init_client_test.go:118` `InitClientSuite.Test_ClientWait_InvalidMsgType` | state error, nothing sent |
| TC_SHIP_CMI_003 | S | CMI timeout: still open early, closed after the timeout | test | `internal/eebus`: `TestATC_TC_SHIP_CMI_003_ServerTimeout` | DUT is the bridge service; also asserts no close before 10 s |
| TC_SHIP_CMI_004 | C | the same as client | test | `internal/eebus`: `TestATC_TC_SHIP_CMI_004_ClientTimeout` | DUT is the pinned ship-go hub, not the bridge service; also asserts no close before 10 s |
| TC_SHIP_CMI_005 | S | CMI head other than zero | library | `ship/hs_init_server_test.go:116` `InitServerSuite.Test_ServerWait_InvalidData` | state error with the reply sent |
| TC_SHIP_CMI_006 | C | the same as client | library | `ship/hs_init_client_test.go:127` `InitClientSuite.Test_ClientWait_InvalidData` | state error |
| TC_SHIP_HELLO_001 | S | hello ready on both sides, then the next phase | open | partial: `ship/hs_hello_server_test.go`: `HelloSuite.Test_InitialState` (`:93`), `Test_ReadyListen_Ok` (`:128`) | missing: the last expected result. Our reading of the test case has the server DUT send the protocol handshake message; the library's server waits for the client's (`ship/hs_prot.go:14-24`). How a tester judges that step is *unverified* (§10) |
| TC_SHIP_HELLO_002 | S | prolongation requests are granted | open | partial: `HelloSuite.Test_ReadyListen_Prolongation_IncreasesTimer` (`:246`), `…FirstTwoAcceptedWithoutWaitingForTrust` (`:269`) | missing: as HELLO_001 for the final step |
| TC_SHIP_HELLO_003 | S | the waiting value is in the allowed range and the DUT aborts after it | test | `internal/eebus`: `TestATC_TC_SHIP_HELLO_003_WaitForReadyTimeout` | DUT is the bridge service; the abort is held to waiting + 2 s, the close to 3 s more for a loaded host (measured: 60.0 s and 61.0 s) |
| TC_SHIP_HELLO_004 | S | a pending hello without a prolongation request is ignored while ready | open | partial: `HelloSuite.Test_ReadyListen_Ignore` (`:159`) | missing: as HELLO_001 for the final step |
| TC_SHIP_PROT_001 | S | protocol handshake as server, JSON-UTF8 | test | `internal/eebus`: `TestATC_TC_SHIP_PROT_001_ServerSelects` | DUT is the bridge service; the tool announces 1.0 |
| TC_SHIP_PROT_002 | C | the same as client | test | `internal/eebus`: `TestATC_TC_SHIP_PROT_002_ClientAnnounces` | DUT is the pinned ship-go hub, not the bridge service; the returned select is compared by content, for 1.0 and JSON-UTF8 only |
| TC_SHIP_PROT_003 | S | no protocol handshake in time: error "timeout" and close | library | `ship/hs_prot_server_test.go:161` `ProServerSuite.Test_ListenProposal_Timeout` | error value 1; the 10 s are not measured by the test |
| TC_SHIP_PROT_004 | C | the same as client | library | `ship/hs_prot_client_test.go:177` `ProClientSuite.Test_ListenChoice_Timeout` | error value 1 |
| TC_SHIP_PROT_005 | S | another message instead of the protocol handshake: error "unexpected message" and close | library | `ship/hs_prot_server_test.go:138` `ProServerSuite.Test_ListenProposal_Failure` | error value 2; the stimulus is a select, the test case sends a hello — `ship/hs_prot.go:44-59` answers every message that is not an announce the same way |
| TC_SHIP_PROT_006 | C | the same as client | library | `ship/hs_prot_client_test.go:189` `ProClientSuite.Test_ListenChoice_UnexpectedMessage` | error value 2; stimulus is an announce |
| TC_SHIP_PIN_001 | S\|C | PIN state "none", then access methods | test | `internal/eebus`: `TestATC_TC_SHIP_PIN_001_None` | DUT is the bridge service; also asserts the SHIP id in the reply |
| TC_SHIP_TERM_001 | S\|C, if the DUT can close on its own | after trust is revoked the DUT announces the close with a reason and a maximum time and closes within it | test | `internal/eebus`: `TestATC_TC_SHIP_TERM_001_TrustRemoved` | DUT is the bridge service; the trust is removed through the trust manager, as the pairing page does |
| TC_SHIP_AM_001 | S\|C | the access methods carry the SHIP id of the announcement | library | `ship/hs_access_test.go:568` `AccessSuite.Test_Complete_AnswersAccessMethodsRequest` | reply id equals the local SHIP id; that the announced id is the same value is ours: `internal/eebus/service.go:114-116` |
| TC_SHIP_AMDATA_001 | S\|C | data, an access methods request and data again are all answered | library | `ship/hs_access_test.go:492` `AccessSuite.Test_TC_SHIP_AMDATA_001_SpineProcessingEnabledWithOwnAccessMethodsRequest` | id-tagged upstream |
| TC_SHIP_AMDATA_002 | S\|C, if the DUT asks for access methods | the same while the DUT's own request is answered late | library | `ship/hs_access_test.go:539` `AccessSuite.Test_TC_SHIP_AMDATA_002_DelayedAccessMethodsResponseCompletesHandshakeOnce` | applies: the library sends its own request on entering data exchange |
| TC_SHIP_AMDATA_003 | S\|C, if the DUT reads detailed discovery | an access methods request is answered while a SPINE reply is outstanding | test | `internal/eebus`: `TestATC_TC_SHIP_AMDATA_003_DelayedDiscoveryReply` | DUT is the bridge service; the delayed reply is written by the fake box's SPINE device |
| TC_SHIP_AMDATA_004 | S\|C, if the DUT does **not** ask for access methods | no access methods request from the DUT | not-applicable | — | the pinned ship-go always sends its own access methods request, so the test case's condition is false for the bridge |

## 5. TS-SPINE V1.1.0 — 31 ids

Role column: the DUT actor of Table 4 (§3.2). All marks are `M`. Evidence
paths are relative to `spine`, package directory `spine/`.

| id | Actor | Summary (ours) | Class | Evidence | Note |
| --- | --- | --- | --- | --- | --- |
| TC_SPINE_COMP_001 | Any | a read of an unknown function is answered with an error result | test | `internal/eebus`: `TestATC_TC_SPINE_COMP_001_UnknownFunction` | error 6, the recommended number; the test case asks for any above 0 |
| TC_SPINE_COMP_002 | Any | a higher minor specification version in the header is accepted | test | `internal/eebus`: `TestATC_TC_SPINE_COMP_002_HigherVersion` | §7.4 |
| TC_SPINE_COMP_003 | Any, if the DUT reads detailed discovery | unknown elements in a discovery reply are ignored, no result is sent | test | `internal/eebus`: `TestATC_TC_SPINE_COMP_003_UnknownElementsInDiscovery` | also without a role and without deviceInformation, which the listed content lacks; both need the fork's fix (fork-diff-facts §10) |
| TC_SPINE_COMP_004 | Any, same condition | an invalid reply is not answered with an error | test | `internal/eebus`: `TestATC_TC_SPINE_COMP_004_InvalidReply` | the second case, a readable reply that fails a check, goes beyond the test case |
| TC_SPINE_COMP_005 | Any | every version string the DUT publishes has the three-part form; use cases carry a sub-revision | test | `internal/eebus`: `TestATC_TC_SPINE_COMP_005_PublishedVersions` | over the use cases the service registers, with and without the grid meter |
| TC_SPINE_COMP_006 | Any | malformed version strings in the header are rejected or tolerated | test | `internal/eebus`: `TestATC_TC_SPINE_COMP_006_MalformedVersions` | pins the outcome the test case tolerates with a warning: all seven are answered, the library compares no version |
| TC_SPINE_DATA_001 | Any | message counters of consecutive messages ascend | library | `spine/msgcounter_property_test.go:16` `TestProperty_MsgCounter_AlwaysAscending`; `spine/send_test.go:72` `TestSender_Reply_MsgCounter` | seam: the sender's counter; the first test asserts non-decreasing only, the second one that a sent reply has the next counter |
| TC_SPINE_DATA_002 | Any | skipped counters of the peer are accepted | test | `internal/eebus`: `TestATC_TC_SPINE_DATA_002_CounterGap` | §7.4 |
| TC_SPINE_DATA_003 | Any | a counter reset of the peer is accepted | library | `spine/msgcounter_integration_test.go:132` `MsgCounterIntegrationSuite.Test_DeviceReset_Detection_Gap` | 100…102, then 1: processed without error; that the counters after the reset count from there is not asserted |
| TC_SPINE_DATA_004 | Any | a reply references the counter of its request | test | `internal/eebus`: `TestATC_TC_SPINE_DATA_004_ReplyReference` | §7.4 |
| TC_SPINE_DATA_005 | Any, if the DUT subscribes | a notify that asks for an acknowledgement gets a positive result | test | `internal/eebus`: `TestATC_TC_SPINE_DATA_005_NotifyAcknowledged` | a partial discovery notify for entity 0; without cmd.function the library refuses it with error 7 |
| TC_SPINE_DATA_006 | Any | a result is not answered | test | `internal/eebus`: `TestATC_TC_SPINE_DATA_006_ResultNotAnswered` | §7.4 |
| TC_SPINE_DATA_007 | Any | a read that asks for an acknowledgement gets the reply and no extra result | test | `internal/eebus`: `TestATC_TC_SPINE_DATA_007_ReadNotAcknowledged` | §7.4 |
| TC_SPINE_DATA_008 | Any, if the DUT reads detailed discovery | a result in answer to the DUT's read: silence or disconnect | test | `internal/eebus`: `TestATC_TC_SPINE_DATA_008_ResultForRead` | silence; the library does not repeat the read, so the peer stays unknown |
| TC_SPINE_FC_001 | Any | a NodeManagement call to a destination that is not the NodeManagement feature is refused | test | `internal/eebus`: `TestATC_TC_SPINE_FC_001_UnknownDestination` | §7.4 |
| TC_SPINE_DDISC_001 | Any, if the DUT reads detailed discovery | the DUT reads the peer's detailed discovery in time | test | `internal/eebus`: `TestATC_TC_SPINE_DDISC_001_BridgeReadsDiscovery` | counted from the set-up of the remote device, not from the SHIP handshake |
| TC_SPINE_DDISC_002 | Any, if the DUT implements the initial timeout | disconnect or retry when the peer stays silent | not-applicable | — | no such timer in the pinned spine-go (grep over `spine/`, *inferred*; ship-go and eebus-go were not searched), so the condition is false |
| TC_SPINE_BIND_001 | Any | a binding to NodeManagement is refused and not listed | library | `spine/binding_manager_test.go:293` `BindingManagerSuite.Test_Bindings_RejectNodeManagement` | id-tagged; error and no binding at the manager, which the binding data is built from |
| TC_SPINE_BIND_002 | CS | after the binding is deleted a limit write is refused, no entry left | test | `internal/eebus`: `TestATC_TC_SPINE_BIND_002_WriteAfterUnbind` | also that the state and the effective limit stay |
| TC_SPINE_SUBS_001 | Any | a subscription to NodeManagement is accepted and listed | test | `internal/eebus`: `TestATC_TC_SPINE_SUBS_001_NodeManagement` | compared with the device part, or the bridge's own subscription would match |
| TC_SPINE_SUBS_002 | Any | deleting it twice leaves no entry | open | partial: `internal/eebus`: `TestATC_TC_SPINE_SUBS_002_DeletedTwice` | missing: a reading of step 3. The peer's entry is gone after the deletes; the bridge's own subscription to the peer's NodeManagement stays listed and matches the pattern of the test case, which leaves the device out |
| TC_SPINE_ENTITY_001 | EG | — | not-applicable | — | DUT actor Energy Guard; the bridge is the Controllable System (§3) |
| TC_SPINE_ENTITY_002 | CS | after a reconnect with a shifted guard entity the CS subscribes again in time | test | `internal/eebus`: `TestATC_TC_SPINE_ENTITY_002_ShiftedGuard` | the SPINE half: the reconnect within 300 s is not in the test |
| TC_SPINE_RTC_001 | EG | — | not-applicable | — | DUT actor Energy Guard (§3) |
| TC_SPINE_RTC_002 | EG | — | not-applicable | — | DUT actor Energy Guard (§3) |
| TC_SPINE_RTC_003 | EG | — | not-applicable | — | DUT actor Energy Guard (§3); `eebus: usecases/usecase/events_test.go:69` is the EG side |
| TC_SPINE_RTS_001 | CS | a known but unexpected client feature type at the guard does not stop commissioning | test | `internal/eebus`: `TestATC_TC_SPINE_RTS_001_KnownClientType` | §7.4 |
| TC_SPINE_RTS_002 | CS | an unknown future feature type likewise | test | `internal/eebus`: `TestATC_TC_SPINE_RTS_002_UnknownClientType` | §7.4 |
| TC_SPINE_RTS_003 | CS | with two guard entities the CS subscribes to the heartbeat of the one that bound only | test | `internal/eebus`: `TestATC_TC_SPINE_RTS_003_HeartbeatOnlyAtBindingEntity` | covers the subscription at the binding entity and none at the other, checked once instead of over the window |
| TC_SPINE_RTS_004 | CS | an unknown element in a limit write is ignored and the write acknowledged | test | `internal/eebus`: `TestATC_TC_SPINE_RTS_004_UnknownElementInWrite` | inside the entry and beside it, as the test case does not say where |
| TC_SPINE_RTS_005 | CS | a partial limit write without a scale is taken with the stored scale | test | `internal/eebus`: `TestATC_TC_SPINE_RTS_005_PartialWriteWithoutScale` | §7.1 |

## 6. TS-SPS V1.0.0 — 40 ids

The document has no M/O column. Evidence paths are relative to `ship`.

### 6.1 devA — 22 ids, the bridge's role

| id | Summary (ours) | Class | Evidence | Note |
| --- | --- | --- | --- | --- |
| TC_SPS_TXT_002 | a request with the keys in another order is accepted | open | partial: `mdns/mdns_pairing_processor_test.go:38` `PairingProcessorSuite.Test_processPairingEntry_ValidEntry` (a map, so no order) | missing: a test from a reordered TXT array. Side fact: the leading-key check is switched off and its test skips (`mdns/helper.go:7-12`, `mdns/helper_test.go:10`) |
| TC_SPS_TXT_003 | a request that lacks one mandatory key is rejected, for each key | test | `internal/eebus`: `TestATC_TC_SPS_TXT_003_MissingKey` | DUT is the pinned ship-go hub, not the bridge service; the eleven requests share one quiet window of 5 s instead of 5 min each |
| TC_SPS_TXT_004 | malformed keys or values, digest over the correct input: rejected | test | `internal/eebus`: `TestATC_TC_SPS_TXT_004_MalformedKeyOrValue` | DUT is the pinned ship-go hub, not the bridge service; all requests of Table 4 share one quiet window of 5 s instead of 5 min each; subtest beyond_TS (digest over the malformed record) is ours |
| TC_SPS_TXT_005 | unknown extra keys are ignored | test | `internal/eebus`: `TestATC_TC_SPS_TXT_005_UnknownKeys` | DUT is the pinned ship-go hub, not the bridge service; the positions of the unknown keys cannot be presented, the provider hands over a map (ship-go: api/mdns.go:184) |
| TC_SPS_TXT_006 (if devA lacks a curve) | a request with an unsupported curve leads to no connection | library | `pairing/listener_test.go:357` `ListenerTestSuite.TestValidatePairingRequest_UnsupportedTrustCurve` | applies: only secp256r1 is supported (`pairing/listener.go:219`). Rejected before the digest is checked, failure reported, no trust; "no connection" follows from no trust (*inferred*) |
| TC_SPS_TXT_007 | a duplicated key must not get an attacker's fingerprint trusted | library | `mdns/helper_test.go:42` `TestParseTXT` | duplicates, also in other case, make the record invalid; both providers drop it (`mdns/zeroconf.go:310-315`, `mdns/avahi.go:480`) |
| TC_SPS_TXT_009 | malformed values with a digest that matches them: rejected by format | library | `api/shippairing_format_test.go:38` `TestShipPairingTXTValidate_MalformedValues` | id-tagged, 74 cases; samples the shortened lengths instead of all. The listener validates first (`pairing/listener.go:197-201`) |
| TC_SPS_DIGEST_001 | valid digests accepted, invalid ones rejected | test | `internal/eebus`: `TestATC_TC_SPS_DIGEST_001_ValidAndInvalidDigest` | DUT is the pinned ship-go hub, not the bridge service; a rejected box is watched for 5 s instead of 5 min; trust removed between the boxes instead of waiting 18 min |
| TC_SPS_DIGEST_002 | the digest history holds at least the required number, blocks a replay and overwrites the oldest | library | `pairing/ring_buffer_security_test.go:417` `RingBufferSecurityTestSuite.TestRingBufferMinimumSize`, `:26` `TestRingBufferReplayAttackProtection`; `pairing/ring_buffer_persistence_test.go:257` `TestRingBufferHistoryProviderPersistenceIntegration` (subtest `RingBufferWrapAround`); `ListenerTestSuite.TestValidatePairingRequest_ReplayAttack` (`:251`) | minimum of 10 enforced, seen digest reported, the eleventh entry overwrites the first, the listener rejects a seen digest |
| TC_SPS_DIGEST_003 | the history survives a power cycle | test | `internal/trust`: `TestATC_TC_SPS_DIGEST_003_RingBufferSurvivesRestart`; also `pairing/ring_buffer_persistence_test.go:257` (subtest `RoundTripPersistence`) | the persistence is ours (the trust store); upstream shows the provider reloads from a persistence |
| TC_SPS_PROC_001 | no second request is accepted while a control unit is paired | library | `hub/hub_pairing_test.go:3021` `EnablePairingListenerTestSuite.TestRegisterRemoteService_AfterStart_TrustedAddCu_StopsListener`, `:2971` `TestStartPairingService_TrustedAddCuPresent_ListenerNotStarted`; `pairing/listener_test.go:136` `ListenerTestSuite.TestValidatePairingRequest_ValidHMAC` | listener stopped on acceptance and on registration, not started at boot with a trusted unit. Our share — the stored entry keeps its pairing type over a restart — is the `also` test of §7.3 |
| TC_SPS_PROC_002 | not within the waiting time after the connection is lost | open | partial: `hub/addcu_replacement_tracker_test.go:43` (15 min default); `hub/hub_connections_registry_test.go:355` asserts nothing, by its own comment | missing: an assertion that the listener stays off during the window after a loss |
| TC_SPS_PROC_003 | accepted after the waiting time without a connection | library | `hub/hub_pairing_test.go:2914` `EnablePairingListenerTestSuite.TestOnPairingSuccess_NoConnection_TimerFiresAndReactivatesListener`; `hub/addcu_replacement_tracker_test.go:43` `AddCuReplacementTrackerSuite.TestAddCuReplacementTracker_NewTracker` | the timer's expiry restarts the listener (with a 30 ms timer); the default is 15 min; acceptance is then the normal path |
| TC_SPS_PROC_004 | a corrected request after an invalid one is accepted | library | `mdns/mdns_pairing_processor_test.go:291` `PairingProcessorSuite.Test_processPairingEntry_SameNameChangedContent_ReDelivers`; `ListenerTestSuite.TestValidatePairingRequest_InvalidHMAC` (`:210`) | changed content under the same name is delivered again (the test case uses another name); the listener keeps listening after a failure |
| TC_SPS_PROC_006 | of two requests at the same time exactly one is accepted | test | `internal/eebus`: `TestATC_TC_SPS_PROC_006_TwoRequestsInARow` | DUT is the pinned ship-go hub, not the bridge service; one request after the other, watched for 20 s instead of 5 min; the loser stays in the hello phase and does not dial again every 5 s |
| TC_SPS_PROC_009 | the re-opened listening ends when the first control unit reconnects | open | partial: `hub/hub_test.go:1269` (the timer is stopped on a completed handshake) | missing: an assertion that the listener is stopped (`hub/hub_pairing.go:377-388`) |
| TC_SPS_TRUST_001 | a connection is made in time after an accepted request | test | `internal/eebus`: `TestATC_TC_SPS_TRUST_001_ConnectionAfterRequest` | DUT is the pinned ship-go hub, not the bridge service; both runs; the box dials only after its request was accepted - one that dialled before is a subtest of ours, beyond the test case |
| TC_SPS_TRUST_002 | trust in the previous control unit is removed | library | `hub/hub_pairing_test.go:931` `OnPairingSuccessTestSuite.TestOnPairingSuccess_AddCuReplacementScenario`; also ours `internal/trust`: `trust_test.go:211` `TestAutoTrustedIsPersisted` | the old service is gone, the new one trusted; ours removes the stored entry on the library's removal callback |
| TC_SPS_QR_001 | the QR text has the id, the certificate fingerprint and the secret in their formats | test | `internal/eebus`: `TestATC_TC_SPS_QR_001_QRText`; also `hub/hub_pairing_test.go:1587` `HubPairingQRTestSuite.TestGeneratePairingQR_ValidSecret` | ours: the secret of our store, a fingerprint and our SHIP id are in the text, and absent with the service off; upstream: the formats. The optional fingerprints of further certificates do not apply |
| TC_SPS_FP_002 | a wrong fingerprint in a request with a consistent digest leads to no connection | library | `hub/hub_connections_sec_test.go:237` `TestSpoofedServerCertificateAbortsTlsHandshake` (subtest `ship_pairing_impostor_announcing_trusted_ship_id`) | the client connection fails on the fingerprint; the accepting direction was not looked for |
| TC_SPS_PARA_001 (if devA does not announce pairing) | devA announces no pairing service | test | `internal/eebus`: `TestATC_TC_SPS_PARA_001_AnnouncesNoPairingService` | DUT is the pinned ship-go hub, not the bridge service; monitored over one whole pairing, not in parallel to every test |
| TC_SPS_PARA_004 | devA never connects to the port of a pairing announcement | test | `internal/eebus`: `TestATC_TC_SPS_PARA_004_PairingPortUntouched` | DUT is the pinned ship-go hub, not the bridge service; monitored over one pairing and 5 s after, TCP connections only |

### 6.2 devZ — 18 ids, not the bridge's role

`TC_SPS_DISC_001`–`009`, `TC_SPS_TXT_001`, `TC_SPS_TXT_008`,
`TC_SPS_PROC_005`, `TC_SPS_PROC_007`, `TC_SPS_PROC_008`, `TC_SPS_FP_001`,
`TC_SPS_PARA_002`, `TC_SPS_PARA_003`, `TC_SPS_PARA_005`: DUT devZ in the
table of §3.2. Class `not-applicable`, each with the note "DUT is devZ; the
bridge is devA and never announces a pairing request (§3)". They test the
announcing side: discovery of devA, the content of the announcement, its
lifetime and withdrawal.

## 7. Own tests

### 7.1 `TC_SPINE_RTS_005`

`TestATC_TC_SPINE_RTS_005_PartialWriteWithoutScale` (`internal/eebus`): the
fake box writes the consumption limit partially with number 42, scale 2,
active, then partially with number 30 and no scale. Both writes are
acknowledged; after the second the limit of the state machine, the effective
limit and the box's read-back are 3000 W.

### 7.2 `TC_SHIP_MDNS_001`, as `also`

`TestATC_TC_SHIP_MDNS_001_IdentityLengths` (`internal/config`): brand and model
of more than 32 bytes and a SHIP id of more than 63 are refused, the limits
themselves are taken; bytes count, not characters. The record itself is
`TestATC_TC_SHIP_MDNS_001_TXTRecord` (`internal/eebus`).

### 7.3 `TC_SPS_PROC_001`, as `also`

`TestATC_TC_SPS_PROC_001_RestartKeepsControlUnit` (`internal/trust`): an
identity the Pairing Service trusted is registered again after a restart with
its pairing type, so ship-go keeps the listener off at start
(`hub/hub_pairing_test.go:2971`).

### 7.4 The tests of 2026-12-29

| File (`internal/eebus`) | ids | The tool | The device under test |
| --- | --- | --- | --- |
| `spine_conformance_test.go` | 20 of TS-SPINE, and TC_SPINE_SUBS_002 in part | `rawpeer_test.go`: a peer at datagram level, below SHIP | the bridge's service |
| `ship_conformance_test.go` | 14 of TS-SHIP | `eebustest/rawship.go`: TLS and websocket without SHIP logic | the bridge's service as server; the pinned ship-go hub as client (ROLE_002, ROLE_003, CMI_004, PROT_002) and its mDNS manager (MDNS_001) |
| `pairing_conformance_test.go` | 8 of TS-SPS | `eebustest/sps.go`: an mDNS provider without a network and boxes on ship-go | the pinned ship-go hub, not the bridge |

Where the hub or the manager is under test, the test finds what a library
update breaks, not a fault in our code; the coverage note says so per id
(the owner's decision). Silence is watched for the 10 s of TS-SPINE, and for
5 s or 20 s instead of the 5 minutes of TS-SPS.

They found four faults, fixed in the forks (`fork-diff-facts.md` §10, §11) and
collected in [`upstream-findings.md`](upstream-findings.md).

## 8. The gate and a `library` row

### 8.1 The cited tests run

`TestCoverage_LibraryRows` runs the named upstream tests; a declaration
check alone is not enough. Three measured reasons:

- A declared test can skip unconditionally: `ship: mdns/helper_test.go:9`
  `TestValidateTxtversOrder` is declared and its first statement is a skip.
- A declared test can fail under our toolchain: `ship: cert`
  `TestCreateCertificate_ErrorPaths/RandInt_Error` fails with Go 1.27.5 on
  this host (cause not looked at).
- A misspelled suite method selects nothing and `go test` still exits 0
  (tried: one unknown method name among three, no event for it, exit 0).

### 8.2 Running them from this module — measured

Run from the repository root, `GOMAXPROCS=2 go test -mod=readonly -p 2
-count=1 [-json] [-run …] <import path>`, the import path being upstream's
(`github.com/enbility/…`; the `replace` lines resolve it). `go.mod` and
`go.sum` were unchanged afterwards (`git status`). No upstream test
dependency is missing from our `go.sum`: testify, objx, `go.uber.org/mock`,
go-deadlock, goid, go-spew, go-difflib and yaml.v3 are there, and
`-mod=readonly` did not complain.

| Package | Whole package | Wall, cold build | Restricted to the cited tests, warm |
| --- | --- | --- | --- |
| `ship-go/ship` | ok | 41.7 s | 2.1 s, 28 events pass |
| `ship-go/hub` | ok, 769 pass, 7 skip | 57.9 s | 4.7 s, 27 pass |
| `ship-go/pairing` | ok, 218 pass, 2 skip | 42.2 s | 1.5 s, 22 pass |
| `ship-go/api` | ok | 4.0 s | 1.3 s, 75 pass |
| `ship-go/mdns` | **FAIL**: nil-pointer panic in `AvahiProvider.processAddedService` (`mdns/avahi.go:502`) during an avahi reconnection test — depends on the host | 10.5 s | 1.9 s, 3 pass, 1 skip (the skip is §8.1's example) |
| `ship-go/cert` | **FAIL** (§8.1) | 2.8 s | not cited |
| `ship-go/ws` | ok | 71.0 s | not run |
| `spine-go/spine` | ok | 38.7 s | 2.3 s, 6 pass |
| `spine-go/model` | ok, 557 pass | 22.9 s | not cited |

So: never a whole upstream package, only the cited tests; six packages cost
about 14 s warm and, *inferred* from the cold column, three to four minutes
on a cold build cache with `-p 2`.

### 8.3 The rule

Evidence of a `library` row (and of a library-shaped `also` row, §9.2):
`<module>@<version>:<file>:<Name>`, `<Name>` being `TestX`, `TestX/sub` or
`Suite.Method`.

1. `<module>@<version>` equals the `Replace` path and version that
   `go list -m -json <import path>` reports for the upstream module. A bump
   of a pin turns every row red until its evidence is re-read and the
   version edited — that is the intent.
2. `<file>` exists in the module directory and declares the function: a
   top-level `func TestX(` or a method `func (… *Suite) Method(` (parsed
   with `go/parser`, not a text search). For a method the package has
   exactly one runner `func TestY(t *testing.T)` that passes `new(Suite)` or
   `&Suite{…}` to `suite.Run`; the run name is `TestY/Method`.
3. Per upstream package one nested `go test -json -count=1 -mod=readonly
   -run '<anchored alternation of the run names>' <import path>`, without
   `-race`.
4. Each cited run name needs a `pass` event, and no `skip` or `fail` event
   on it, its parents or its children, as for a `test` row. A package
   whose run ends without a final `pass` for the package is red for all its
   rows.
5. Each nested run has a timeout of 300 s. The gate runs without the race
   detector, in a step of its own (`make test`, `ci.yml`).

Runners of the suites cited above (measured, `suite.Run` in the same file):
`InitServerSuite` → `TestInitServerSuite`, `InitClientSuite` →
`TestInitClientSuite`, `ProServerSuite` → `TestProServerSuite`,
`ProClientSuite` → `TestProClientSuite`, `AccessSuite` → `TestAccessSuite`,
`ListenerTestSuite` → `TestListenerTestSuite`, `RingBufferSecurityTestSuite`
→ `TestRingBufferSecurityTestSuite`, `OnPairingSuccessTestSuite` →
`TestOnPairingSuccessTestSuite`, `EnablePairingListenerTestSuite` →
`TestEnablePairingListenerTestSuite`, `AddCuReplacementTrackerSuite` →
`TestAddCuReplacementTrackerSuite`, `HubPairingQRTestSuite` →
`TestHubPairingQRTestSuite`, `PairingProcessorSuite` →
`TestPairingProcessorSuite`, `MsgCounterIntegrationSuite` →
`TestMsgCounterIntegrationSuite`, `BindingManagerSuite` →
`TestBindingManagerSuite`.

All run names of the 27 `library` rows passed in the restricted runs of
§8.2, except that `TestVerifyPeerCertificate` and the `also` evidence of
§5–§6 were run only where the table shows them.

## 9. What the gate pins

### 9.1 Columns and ids

- `spec` column: `TS-SHIP`, `TS-SPINE`, `TS-SPS`.
- `status` column: `M` for every TS-SHIP and TS-SPINE row (the documents'
  mark); `-` for TS-SPS, which has none.
- `test_id`: the form `TC_(SHIP|SPINE|SPS)_<group>_<three digits>`.

### 9.3 Counts

Ids of roles the bridge does not take stay out of the files, as the Monitored
Unit ids of HL-MPC do: the 4 Energy Guard ids of TS-SPINE and the 18 devZ ids
of TS-SPS. Ids that are ours by role but excluded by a condition stay in, as
`not-applicable` (`TC_SHIP_AMDATA_004`, `TC_SPINE_DDISC_002`).

| | TS-SHIP | TS-SPINE | TS-SPS | Transport | Catalog |
| --- | --- | --- | --- | --- | --- |
| Rows | 33 | 27 | 22 | 82 | **249** |

Classes of the 82: `test` 46, `library` 27, `not-applicable` 2, `open` 7.

## 10. Open readings

- *Unverified*: our reading of TC_SHIP_HELLO_001, _002 and _004 ends with a
  protocol handshake message from a server under test, while TC_SHIP_PROT_001
  has the server wait for the client's; the pinned ship-go waits. That is why
  these three stay `open`.
- Measured: the pinned ship-go does not check that the version key leads a TXT
  record (`mdns/helper.go:7-12`). TC_SPS_TXT_002 rests on that.

## 11. Not determined

- Whether each cited upstream test exists at the upstream tag as well as in
  the fork (§3).
- The cause of the `ship-go/cert` failure and whether the `ship-go/mdns`
  panic occurs on the CI runner (no avahi there, *inferred*).
- Candidate upstream tests that were listed but not opened when the ids were
  classified; all but the last are own tests now: `pairing/integration_spec_test.go:449` and `:495`
  (TC_SPS_DIGEST_001), `pairing/hub_integration_test.go:232`
  (TC_SPS_PROC_006), `hub/addcu_replacement_tracker_test.go:314` (TC_SPS_PROC_002).
- Why TC_SPS_PROC_002 and TC_SPS_PROC_009 stay `open`: the 15-minute window of
  the pinned hub has no seam (`hub/hub.go:164`), so a run takes 13 to 15
  minutes; the gate has 280 s.
- TS-SPINE's conditions rest on the manufacturer's declaration; the values
  assumed here (the bridge reads detailed discovery and subscribes; no
  initial timeout) are read from the library, not from a filled-in sheet.
- The ring buffer size the bridge ends up with.
- The cold-cache cost of the nested upstream run on the CI runner (§8.2).
