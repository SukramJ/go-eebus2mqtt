# S11 transport ids — SHIP, SPINE and SHIP Pairing Service test cases (2026-12-22)

> **Specification notice.** The EEBus specifications this note refers to are
> © EEBus Initiative e.V. (Cologne). They are not included in this repository
> and can be obtained from <https://www.eebus.org>. Statements about them are
> **our reading in our own words**; only passages in quotation marks next to a
> document, version and section or requirement id are verbatim. The test ids
> are the specifications'; for the steps, values and verdicts of a test, read
> the test specification itself.

Companion to `s11-guard-spec.md` (G5, decision (b): the transport ids join the
catalog in S11). It classifies every test case id of three test
specifications and settles how the gate treats a `library` row. **The catalog
proves coverage of the ids, not conformance** (as in `s11-guard-spec.md`).

Read at: branch `feat/commissioning`, `3a16b3a` (our files are cited from
`git show HEAD:`; the working tree was being edited by another session).
Documents, from the untracked `spec/`, text extracted with `pdftotext`
outside the repository:

| Short name | Document | Version |
| --- | --- | --- |
| TS-SHIP | EEBus SHIP Test Specification | V1.0.0 |
| TS-SPINE | EEBus SPINE Test Specification | V1.1.0 |
| TS-SPS | EEBus SHIP Pairing Service Test Specification | V1.0.0 |

Library source: the module cache, as `go list -m` resolves the `replace`
lines of `go.mod`. Short names used in the evidence columns:

| Short | Module in the catalog's evidence form |
| --- | --- |
| `ship` | `github.com/SukramJ/ship-go@v0.7.0-sukramj.1` (import path `github.com/enbility/ship-go`) |
| `spine` | `github.com/SukramJ/spine-go@v0.8.0-sukramj.1` (import path `github.com/enbility/spine-go`) |
| `eebus` | `github.com/SukramJ/eebus-go@v0.8.0-sukramj.2` |

Go 1.27.5, host with 5 CPUs. Every statement is **measured** (read in the
named file, or run) unless marked *inferred* or *unverified*. A summary in a
table is our reading of the test case in our own words, never its text.

## 1. Result

| Document | ids | `test` | `new` | `library` | `not-applicable` | `open` |
| --- | --- | --- | --- | --- | --- | --- |
| TS-SHIP | 33 | 0 | 0 | 15 | 1 | 17 |
| TS-SPINE | 31 | 1 | 1 | 3 | 5 | 21 |
| TS-SPS | 40 | 2 | 0 | 9 | 18 | 11 |
| Sum | 104 | 3 | 1 | 27 | 24 | 49 |

`new` counts ids whose class becomes `test` once the test exists; two further
new tests cover only our share of an id and are listed as `also` (§7). The
three `test` rows name existing tests that lack the id in their name — the
gate needs a rename or a wrapper (§7.4).

Catalog total, two readings (§9.3): **249** if ids of roles the bridge does
not take stay out of the files, as `s11-guard-spec.md` D1 does for the
use-case documents (167 + 33 + 27 + 22); **271** if every id of the three
documents gets a row (167 + 104). Recommended: 249.

## 2. How the ids were measured

Three counts per document, which agree: the numbered headings of the test
case chapters, the lines that start a test case with its id, and the rows of
the overview table.

| Document | Test cases | Headings | Id lines | Overview table | Pattern count and why it differs |
| --- | --- | --- | --- | --- | --- |
| TS-SHIP | **33** | §4.1.1–§4.11.4 | 33 | Table 3 (§3.2), 33 rows | 34 distinct `TC_SHIP_…` tokens: one is the bare prefix in the naming rule |
| TS-SPINE | **31** | §4.1.1–§4.9.3 | 31 | Table 4 (§3.2), 31 rows | 32 tokens: the bare prefix `TC_SPINE_` in the naming rule; `TC_SPINE_BIND_001` is also used there as the example and is a real test case |
| TS-SPS | **40** | §4 (35) and §5, parallel requests (5) | 40 (the label is spelled "Test Case ID") | table of §3.2, 40 rows | 40 |

`s11-guard-spec.md` §2.1 says "33, 32 and 40" for these documents; that was
the pattern count. TS-SPINE has 31 test cases.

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

Class criteria, as the task set them and as applied here:

- `library` only when the named upstream tests were **opened** and assert
  every expected result of the id at the library's seam. A unit seam (state
  machine, parser, hub with mocks) instead of a black box is noted, not
  disqualifying. One expected result without an assertion means `open`.
- `open` notes start with `missing: `; upstream tests that cover part are
  listed as partial evidence (they would be `also` rows, §9.2).
- Not opened is not covered: where a candidate test exists but its body was
  not read, the note says so and the class is `open`.
- Whether a cited upstream test is part of the upstream tag or of the
  SukramJ fork was not checked per test; `fork-diff-facts.md:297-298` says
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
| TC_SHIP_MDNS_001 | S | the announced TXT record has the mandatory keys with the allowed values and lengths, optional brand, model and type within their length limit (§4.1.1) | open | new, as `also`: §7.2 | missing: a test that asserts the announced TXT record. The record is built in `mdns/mdns.go:714-733`; upstream tests pass `mock.Anything` for it. Our inputs are unchecked: `internal/config/validate.go:139-143` only refuses an empty brand or model — finding F1 |
| TC_SHIP_CONN_001 | S&C | two connections to the same peer: the older one is closed, the newest kept, in time (§4.2.1) | library | `hub/hub_connections_doubleconn_conn001_test.go`: `TestDoubleConn_TC_SHIP_CONN_001_IncomingDuringInflightDial`, `…_IncomingAfterEstablished`, `…_ClosesBeforeHandshakeCompletes` | asserts connection A closed, B kept and continued, one connection left; the third closes A before B's TLS handshake ends |
| TC_SHIP_ROLE_001 | S | as server: CMI exchange, then hello | open | partial: `ship/hs_init_server_test.go`: `InitServerSuite.Test_ServerWait`; ours `internal/eebus/pairing_test.go:108` `TestShipPeer_Connects` | missing: an assertion on the hello message and the wait of the test case. Our test completes a handshake between two ship-go ends, which shows self-consistency only |
| TC_SHIP_ROLE_002 | C | as client: CMI exchange, then hello | open | partial: `ship/hs_init_client_test.go`: `InitClientSuite.Test_Start`, `Test_ClientWait` | missing: as ROLE_001; none of our tests has the bridge dial |
| TC_SHIP_ROLE_003 | S&C | server and client at the same time towards two peers, hello on both | open | partial: `hub/hub_connections_doubleconn_rolescope_test.go:19` `TestDoubleConn_DistinctPeersBothSurvive` | missing: the hello on both connections; the test asserts both connections stay and CMI on both |
| TC_SHIP_SEC_001 | S\|C | certificate whose SKI does not match its public key is rejected in TLS, no pairing before | library | `hub/hub_connections_sec_test.go:237` `TestSpoofedServerCertificateAbortsTlsHandshake` (subtest `sec_001_no_prior_pairing`); server side `hub/hub_connections_unit_test.go:46` `TestVerifyPeerCertificate` (subtest `spoofed_certificate`) | client role: rejected with the SKI error, no HTTP request reaches the peer; server role at the verify hook |
| TC_SHIP_SEC_002 | S\|C | the same with the SKI of an already trusted peer forged | library | as SEC_001, subtest `sec_002_forged_trusted_ski` | as SEC_001 |
| TC_SHIP_MSG_001 | S\|C | a frame with an empty message value is ignored or the connection closed; the DUT stays usable | open | partial: `ship/connection_messaging_coverage_test.go:139` (`…Test_HandleIncomingWebsocketMessage_EdgeCases`) | missing: an assertion beyond "does not panic" |
| TC_SHIP_MSG_002 | S\|C | a frame with an unknown message type likewise | open | partial: as MSG_001; `ship/hs_access_test.go:475` covers an unknown JSON root, not an unknown type byte | missing: as MSG_001 |
| TC_SHIP_MSG_003 | S\|C | JSON with space, tab, line feed and carriage return between tokens is parsed | library | `ship/helper_test.go:39` `TestJsonFromEEBUSJsonWhitespace`; `ship/hs_access_test.go:346` `AccessSuite.Test_AccessMethodsRequest_WithSpaces` | the converter test covers the four kinds; `parseMessage` uses it (`ship/connection_serialization.go:133-148`); the suite test answers a request with spaces |
| TC_SHIP_CMI_001 | S | invalid CMI message type: the server answers and closes | library | `ship/hs_init_server_test.go:105` `InitServerSuite.Test_ServerWait_InvalidMsgType` | state error and the last message is the CMI reply; the close is `endHandshakeWithError` (`ship/handshake.go:258-272`), delivery before close in `ws/websocket_close_flush_test.go:22` |
| TC_SHIP_CMI_002 | C | invalid CMI message type: the client closes without a message | library | `ship/hs_init_client_test.go:118` `InitClientSuite.Test_ClientWait_InvalidMsgType` | state error, nothing sent |
| TC_SHIP_CMI_003 | S | CMI timeout: still open early, closed after the timeout | open | partial: `InitServerSuite.Test_ServerWait_Timeout` (`:127`) | missing: an assertion on the duration; the test sets the timeout flag. `ship/types.go:20` has 10 s; the test file that would pin timer values is behind a build tag |
| TC_SHIP_CMI_004 | C | the same as client | open | partial: `InitClientSuite.Test_ClientWait_Timeout` (`:107`) | missing: as CMI_003 |
| TC_SHIP_CMI_005 | S | CMI head other than zero | library | `ship/hs_init_server_test.go:116` `InitServerSuite.Test_ServerWait_InvalidData` | state error with the reply sent |
| TC_SHIP_CMI_006 | C | the same as client | library | `ship/hs_init_client_test.go:127` `InitClientSuite.Test_ClientWait_InvalidData` | state error |
| TC_SHIP_HELLO_001 | S | hello ready on both sides, then the next phase | open | partial: `ship/hs_hello_server_test.go`: `HelloSuite.Test_InitialState` (`:93`), `Test_ReadyListen_Ok` (`:128`) | missing: the last expected result. Our reading of the test case has the server DUT send the protocol handshake message; the library's server waits for the client's (`ship/hs_prot.go:14-24`). How a tester judges that step is *unverified* — finding F2 |
| TC_SHIP_HELLO_002 | S | prolongation requests are granted | open | partial: `HelloSuite.Test_ReadyListen_Prolongation_IncreasesTimer` (`:246`), `…FirstTwoAcceptedWithoutWaitingForTrust` (`:269`) | missing: as HELLO_001 for the final step |
| TC_SHIP_HELLO_003 | S | the waiting value is in the allowed range and the DUT aborts after it | open | partial: `HelloSuite.Test_ReadyListen_Timeout` (`:148`) | missing: an assertion on the waiting value and on the abort message's content; `ship/types.go:22` has 60 s |
| TC_SHIP_HELLO_004 | S | a pending hello without a prolongation request is ignored while ready | open | partial: `HelloSuite.Test_ReadyListen_Ignore` (`:159`) | missing: as HELLO_001 for the final step |
| TC_SHIP_PROT_001 | S | protocol handshake as server, JSON-UTF8 | open | partial: `ship/hs_prot_server_test.go`: `ProServerSuite.Test_ListenProposal` (`:111`), `Test_ListenConfirm` (`:170`); ours `TestShipPeer_Connects` | missing: an assertion on the content of the select message (the test checks state and a non-nil message) |
| TC_SHIP_PROT_002 | C | the same as client | open | partial: `ship/hs_prot_client_test.go`: `ProClientSuite.Test_Init` (`:99`), `Test_ListenChoice` (`:109`) | missing: as PROT_001 for the announce message |
| TC_SHIP_PROT_003 | S | no protocol handshake in time: error "timeout" and close | library | `ship/hs_prot_server_test.go:161` `ProServerSuite.Test_ListenProposal_Timeout` | error value 1; the 10 s are not measured by the test |
| TC_SHIP_PROT_004 | C | the same as client | library | `ship/hs_prot_client_test.go:177` `ProClientSuite.Test_ListenChoice_Timeout` | error value 1 |
| TC_SHIP_PROT_005 | S | another message instead of the protocol handshake: error "unexpected message" and close | library | `ship/hs_prot_server_test.go:138` `ProServerSuite.Test_ListenProposal_Failure` | error value 2; the stimulus is a select, the test case sends a hello — `ship/hs_prot.go:44-59` answers every message that is not an announce the same way |
| TC_SHIP_PROT_006 | C | the same as client | library | `ship/hs_prot_client_test.go:189` `ProClientSuite.Test_ListenChoice_UnexpectedMessage` | error value 2; stimulus is an announce |
| TC_SHIP_PIN_001 | S\|C | PIN state "none", then access methods | open | partial: `ship/hs_pin_test.go`: `PinSuite.Test_Init` (`:90`), `Test_CheckListen_None` (`:118`) | missing: an assertion on the PIN state sent (the test checks a non-nil message); `ship/hs_pin.go:13-28` sends "none" |
| TC_SHIP_TERM_001 | S\|C, if the DUT can close on its own | after trust is revoked the DUT announces the close with a reason and a maximum time and closes within it | open | partial: `ship/connection_lifecycle_test.go`: `ConnectionLifecycleSuite.TestCloseConnection_DataExchange_AnnouncesTermination` (`:65`), `TestValidCloseReason` (`:86`); ours `internal/eebus/pairing_test.go:214` `TestSHIP_DenyAndRemove/remove` | missing: an assertion that the connection is closed within the announced time. Ours shows the close within 5 s after `trust.Remove`, not the announcement |
| TC_SHIP_AM_001 | S\|C | the access methods carry the SHIP id of the announcement | library | `ship/hs_access_test.go:568` `AccessSuite.Test_Complete_AnswersAccessMethodsRequest` | reply id equals the local SHIP id; that the announced id is the same value is ours: `internal/eebus/service.go:114-116` |
| TC_SHIP_AMDATA_001 | S\|C | data, an access methods request and data again are all answered | library | `ship/hs_access_test.go:492` `AccessSuite.Test_TC_SHIP_AMDATA_001_SpineProcessingEnabledWithOwnAccessMethodsRequest` | id-tagged upstream |
| TC_SHIP_AMDATA_002 | S\|C, if the DUT asks for access methods | the same while the DUT's own request is answered late | library | `ship/hs_access_test.go:539` `AccessSuite.Test_TC_SHIP_AMDATA_002_DelayedAccessMethodsResponseCompletesHandshakeOnce` | applies: the library sends its own request on entering data exchange |
| TC_SHIP_AMDATA_003 | S\|C, if the DUT reads detailed discovery | an access methods request is answered while a SPINE reply is outstanding | open | — | missing: an upstream or own test with a delayed SPINE reply; none found by name or id |
| TC_SHIP_AMDATA_004 | S\|C, if the DUT does **not** ask for access methods | no access methods request from the DUT | not-applicable | — | the pinned ship-go always sends its own access methods request, so the test case's condition is false for the bridge |

## 5. TS-SPINE V1.1.0 — 31 ids

Role column: the DUT actor of Table 4 (§3.2). All marks are `M`. Evidence
paths are relative to `spine`, package directory `spine/`.

| id | Actor | Summary (ours) | Class | Evidence | Note |
| --- | --- | --- | --- | --- | --- |
| TC_SPINE_COMP_001 | Any | a read of an unknown function is answered with an error result | open | partial: `spine/feature_local_unknown_function_test.go:15` `TestFeatureLocal_UnknownFunction_ErrorCode6`, `:68` | missing: a test at datagram level against NodeManagement; the tests assert error 6 at a feature |
| TC_SPINE_COMP_002 | Any | a higher minor specification version in the header is accepted | open | partial: `spine/rts_forward_compat_test.go:69` (its fixture carries such a version) | missing: a read with a higher version that is answered. No version check was found in `spine/device_local.go`, `device_remote.go` (grep; *inferred* tolerant) |
| TC_SPINE_COMP_003 | Any, if the DUT reads detailed discovery | unknown elements in a discovery reply are ignored, no result is sent | open | partial: as COMP_002 | missing: an assertion that nothing is sent. The condition holds: `spine/device_local.go:145` |
| TC_SPINE_COMP_004 | Any, same condition | an invalid reply is not answered with an error | open | — | missing: any test; none found |
| TC_SPINE_COMP_005 | Any | every version string the DUT publishes has the three-part form; use cases carry a sub-revision | open | — | missing: a test over the bridge's discovery and use-case data. Feasible as an observation through `TestPipe_Discovers`' harness, but no line of ours produces the strings (`spine/const.go:5`, eebus-go use cases), so it has no bite and is not proposed as `new` |
| TC_SPINE_COMP_006 | Any | malformed version strings in the header are rejected or tolerated | open | — | missing: any test; behaviour *inferred* tolerant (as COMP_002) |
| TC_SPINE_DATA_001 | Any | message counters of consecutive messages ascend | library | `spine/msgcounter_property_test.go:16` `TestProperty_MsgCounter_AlwaysAscending`; `spine/send_test.go:72` `TestSender_Reply_MsgCounter` | seam: the sender's counter; the first test asserts non-decreasing only, the second one that a sent reply has the next counter |
| TC_SPINE_DATA_002 | Any | skipped counters of the peer are accepted | open | partial: `spine/msgcounter_integration_test.go:70` `MsgCounterIntegrationSuite.Test_IncomingMsgCounter_Extraction` | missing: a test with a forward gap in a sequence |
| TC_SPINE_DATA_003 | Any | a counter reset of the peer is accepted | library | `spine/msgcounter_integration_test.go:132` `MsgCounterIntegrationSuite.Test_DeviceReset_Detection_Gap` | 100…102, then 1: processed without error; that the counters after the reset count from there is not asserted |
| TC_SPINE_DATA_004 | Any | a reply references the counter of its request | open | partial: `MsgCounterIntegrationSuite.Test_MsgCounterReference_Correlation` (`:191`) — the incoming direction | missing: an assertion on the reference in a reply the library sends |
| TC_SPINE_DATA_005 | Any, if the DUT subscribes | a notify that asks for an acknowledgement gets a positive result | open | partial: `spine/nodemanagement_detaileddiscovery_test.go:384` `NodeManagementSuite.TestDetailedDiscovery_RecvFullNotifyWithoutChange`, `:420` | missing: the heartbeat notify of the test case; the id-tagged upstream tests use a discovery notify |
| TC_SPINE_DATA_006 | Any | a result is not answered | open | partial: `spine/feature_local_test.go:549` `LocalFeatureTestSuite.Test_Result` | missing: an assertion that nothing is sent |
| TC_SPINE_DATA_007 | Any | a read that asks for an acknowledgement gets the reply and no extra result | open | partial: `NodeManagementSuite.TestDetailedDiscovery_SendReplyWithAcknowledge` (`:236`) | missing: the "no result" part (a comment, not an assertion) |
| TC_SPINE_DATA_008 | Any, if the DUT reads detailed discovery | a result in answer to the DUT's read: silence or disconnect | open | — | missing: any test; none found |
| TC_SPINE_FC_001 | Any | a NodeManagement call to a destination that is not the NodeManagement feature is refused | open | partial: `NodeManagementSuite.TestSubscriptionRequestCall_InvalidAddress` (`:357`) — a wrong client device, another case | missing: the wrong-destination case |
| TC_SPINE_DDISC_001 | Any, if the DUT reads detailed discovery | the DUT reads the peer's detailed discovery in time | open | — | missing: a test with a time bound. `spine/device_local.go:145` sends the read when the remote device is set up |
| TC_SPINE_DDISC_002 | Any, if the DUT implements the initial timeout | disconnect or retry when the peer stays silent | not-applicable | — | no such timer in the pinned spine-go (grep over `spine/`, *inferred*; ship-go and eebus-go were not searched), so the condition is false |
| TC_SPINE_BIND_001 | Any | a binding to NodeManagement is refused and not listed | library | `spine/binding_manager_test.go:293` `BindingManagerSuite.Test_Bindings_RejectNodeManagement` | id-tagged; error and no binding at the manager, which the binding data is built from |
| TC_SPINE_BIND_002 | CS | after the binding is deleted a limit write is refused, no entry left | open | — | missing: a test with a binding delete followed by a write. `eebustest.Box` has no unbind; with one, this is a candidate for an own test (the refusal is the library's, the effect on the §14a state is ours) |
| TC_SPINE_SUBS_001 | Any | a subscription to NodeManagement is accepted and listed | open | partial: `spine/nodemanagement_subscription_test.go:15` `TestNodemanagement_SubscriptionCalls` | missing: NodeManagement as the server feature; the test subscribes to another feature |
| TC_SPINE_SUBS_002 | Any | deleting it twice leaves no entry | open | partial: as SUBS_001 (one delete, then an empty list) | missing: the second delete |
| TC_SPINE_ENTITY_001 | EG | — | not-applicable | — | DUT actor Energy Guard; the bridge is the Controllable System (§3) |
| TC_SPINE_ENTITY_002 | CS | after a reconnect with a shifted guard entity the CS subscribes again in time | open | — | missing: a reconnect test with changed entity addresses; not cheap with the present fake box |
| TC_SPINE_RTC_001 | EG | — | not-applicable | — | DUT actor Energy Guard (§3) |
| TC_SPINE_RTC_002 | EG | — | not-applicable | — | DUT actor Energy Guard (§3) |
| TC_SPINE_RTC_003 | EG | — | not-applicable | — | DUT actor Energy Guard (§3); `eebus: usecases/usecase/events_test.go:69` is the EG side |
| TC_SPINE_RTS_001 | CS | a known but unexpected client feature type at the guard does not stop commissioning | open | partial: `spine/rts_forward_compat_test.go:49` `RTSSuite.TestRTS001_DiscoveryReply_ArbitraryKnownClientType` | missing: the scenario after discovery (binding, subscription, heartbeat); the test asserts the discovery reply is taken |
| TC_SPINE_RTS_002 | CS | an unknown future feature type likewise | open | partial: `spine/rts_forward_compat_test.go:69` `RTSSuite.TestRTS002_DiscoveryReply_UnknownFutureClientType` | missing: as RTS_001 |
| TC_SPINE_RTS_003 | CS | with two guard entities the CS subscribes to the heartbeat of the one that bound only | test | `internal/eebus`: `box_test.go` `TestBox_TwoGuardEntities_HeartbeatAfterBinding` | covers the subscription at the binding entity and none at the other, checked once instead of over the window; the name lacks the id (§7.4) |
| TC_SPINE_RTS_004 | CS | an unknown element in a limit write is ignored and the write acknowledged | open | — | missing: a raw write with an unknown element; `eebustest.Box` writes typed data only |
| TC_SPINE_RTS_005 | CS | a partial limit write without a scale is taken with the stored scale | new | §7.1 | finding F3: `internal/eebus/pending.go:135` computes the value of the written item alone, so a number without scale counts as scale 0 |

## 6. TS-SPS V1.0.0 — 40 ids

The document has no M/O column. Evidence paths are relative to `ship`.

### 6.1 devA — 22 ids, the bridge's role

| id | Summary (ours) | Class | Evidence | Note |
| --- | --- | --- | --- | --- |
| TC_SPS_TXT_002 | a request with the keys in another order is accepted | open | partial: `mdns/mdns_pairing_processor_test.go:38` `PairingProcessorSuite.Test_processPairingEntry_ValidEntry` (a map, so no order) | missing: a test from a reordered TXT array. Side fact: the leading-key check is switched off and its test skips (`mdns/helper.go:7-12`, `mdns/helper_test.go:10`) |
| TC_SPS_TXT_003 | a request that lacks one mandatory key is rejected, for each key | open | partial: `api/shippairing_txt_test.go:69` `ShipPairingTXTTestSuite.TestTXTRecordValidation_MissingMandatoryFields` (all 11 keys, at `FromMap`); `PairingProcessorSuite.Test_processPairingEntry_MissingMandatoryField` (`:77`, one key) | missing: all keys at the receiving path, which has its own list (`mdns/mdns.go:992-998`) |
| TC_SPS_TXT_004 | malformed keys or values, digest over the correct input: rejected | open | partial: `api/shippairing_format_test.go:38` (value formats) | missing: the malformed-key rows and the rejection by digest with the real calculator |
| TC_SPS_TXT_005 | unknown extra keys are ignored | open | — | missing: any test with an extra key; none found |
| TC_SPS_TXT_006 (if devA lacks a curve) | a request with an unsupported curve leads to no connection | library | `pairing/listener_test.go:357` `ListenerTestSuite.TestValidatePairingRequest_UnsupportedTrustCurve` | applies: only secp256r1 is supported (`pairing/listener.go:219`). Rejected before the digest is checked, failure reported, no trust; "no connection" follows from no trust (*inferred*) |
| TC_SPS_TXT_007 | a duplicated key must not get an attacker's fingerprint trusted | library | `mdns/helper_test.go:42` `TestParseTXT` | duplicates, also in other case, make the record invalid; both providers drop it (`mdns/zeroconf.go:310-315`, `mdns/avahi.go:480`) |
| TC_SPS_TXT_009 | malformed values with a digest that matches them: rejected by format | library | `api/shippairing_format_test.go:38` `TestShipPairingTXTValidate_MalformedValues` | id-tagged, 74 cases; samples the shortened lengths instead of all. The listener validates first (`pairing/listener.go:197-201`) |
| TC_SPS_DIGEST_001 | valid digests accepted, invalid ones rejected | open | partial: `pairing/hmac_test.go:25` `HMACTestSuite.TestHMACCalculation_SpecificationTestVectors` (one valid vector); `ListenerTestSuite.TestValidatePairingRequest_InvalidHMAC` (`:210`, mocked calculator) | missing: a rejection with the real calculator. Not opened: `pairing/integration_spec_test.go:449`, `:495` |
| TC_SPS_DIGEST_002 | the digest history holds at least the required number, blocks a replay and overwrites the oldest | library | `pairing/ring_buffer_security_test.go:417` `RingBufferSecurityTestSuite.TestRingBufferMinimumSize`, `:26` `TestRingBufferReplayAttackProtection`; `pairing/ring_buffer_persistence_test.go:257` `TestRingBufferHistoryProviderPersistenceIntegration` (subtest `RingBufferWrapAround`); `ListenerTestSuite.TestValidatePairingRequest_ReplayAttack` (`:251`) | minimum of 10 enforced, seen digest reported, the eleventh entry overwrites the first, the listener rejects a seen digest |
| TC_SPS_DIGEST_003 | the history survives a power cycle | test | `internal/trust`: `trust_test.go:114` `TestRingBufferRoundTrip`; also `pairing/ring_buffer_persistence_test.go:257` (subtest `RoundTripPersistence`) | the persistence is ours (the trust store); upstream shows the provider reloads from a persistence. The name lacks the id (§7.4) |
| TC_SPS_PROC_001 | no second request is accepted while a control unit is paired | library | `hub/hub_pairing_test.go:3021` `EnablePairingListenerTestSuite.TestRegisterRemoteService_AfterStart_TrustedAddCu_StopsListener`, `:2971` `TestStartPairingService_TrustedAddCuPresent_ListenerNotStarted`; `pairing/listener_test.go:136` `ListenerTestSuite.TestValidatePairingRequest_ValidHMAC` | listener stopped on acceptance and on registration, not started at boot with a trusted unit. Our share — the stored entry keeps its pairing type over a restart — is the `also` test of §7.3 |
| TC_SPS_PROC_002 | not within the waiting time after the connection is lost | open | partial: `hub/addcu_replacement_tracker_test.go:43` (15 min default); `hub/hub_connections_registry_test.go:355` asserts nothing, by its own comment | missing: an assertion that the listener stays off during the window after a loss |
| TC_SPS_PROC_003 | accepted after the waiting time without a connection | library | `hub/hub_pairing_test.go:2914` `EnablePairingListenerTestSuite.TestOnPairingSuccess_NoConnection_TimerFiresAndReactivatesListener`; `hub/addcu_replacement_tracker_test.go:43` `AddCuReplacementTrackerSuite.TestAddCuReplacementTracker_NewTracker` | the timer's expiry restarts the listener (with a 30 ms timer); the default is 15 min; acceptance is then the normal path |
| TC_SPS_PROC_004 | a corrected request after an invalid one is accepted | library | `mdns/mdns_pairing_processor_test.go:291` `PairingProcessorSuite.Test_processPairingEntry_SameNameChangedContent_ReDelivers`; `ListenerTestSuite.TestValidatePairingRequest_InvalidHMAC` (`:210`) | changed content under the same name is delivered again (the test case uses another name); the listener keeps listening after a failure |
| TC_SPS_PROC_006 | of two requests at the same time exactly one is accepted | open | partial: `ListenerTestSuite.TestValidatePairingRequest_ValidHMAC` (the listener stops after the first) | missing: a test with two concurrent valid requests. Not opened: `pairing/hub_integration_test.go:232` |
| TC_SPS_PROC_009 | the re-opened listening ends when the first control unit reconnects | open | partial: `hub/hub_test.go:1269` (the timer is stopped on a completed handshake) | missing: an assertion that the listener is stopped (`hub/hub_pairing.go:377-388`) |
| TC_SPS_TRUST_001 | a connection is made in time after an accepted request | open | partial: `hub/hub_pairing_test.go:1412` `OnPairingSuccessTestSuite.TestOnPairingSuccess_MdnsRequestTriggered` | missing: the connection itself; the test asserts the mDNS lookup is requested |
| TC_SPS_TRUST_002 | trust in the previous control unit is removed | library | `hub/hub_pairing_test.go:931` `OnPairingSuccessTestSuite.TestOnPairingSuccess_AddCuReplacementScenario`; also ours `internal/trust`: `trust_test.go:211` `TestAutoTrustedIsPersisted` | the old service is gone, the new one trusted; ours removes the stored entry on the library's removal callback |
| TC_SPS_QR_001 | the QR text has the id, the certificate fingerprint and the secret in their formats | test | `internal/eebus`: `pairing_test.go:252` `TestQR_SPSECWithServiceOn`; also `hub/hub_pairing_test.go:1587` `HubPairingQRTestSuite.TestGeneratePairingQR_ValidSecret` | ours: the secret of our store, a fingerprint and our SHIP id are in the text, and absent with the service off; upstream: the formats. The optional fingerprints of further certificates do not apply. The name lacks the id (§7.4) |
| TC_SPS_FP_002 | a wrong fingerprint in a request with a consistent digest leads to no connection | library | `hub/hub_connections_sec_test.go:237` `TestSpoofedServerCertificateAbortsTlsHandshake` (subtest `ship_pairing_impostor_announcing_trusted_ship_id`) | the client connection fails on the fingerprint; the accepting direction was not looked for |
| TC_SPS_PARA_001 (if devA does not announce pairing) | devA announces no pairing service | open | — | missing: an explicit assertion. The condition holds (listener mode); the strict mDNS mocks of `pairing/listener_test.go` would fail on an announcement (*inferred*) |
| TC_SPS_PARA_004 | devA never connects to the port of a pairing announcement | open | — | missing: any test; none found |

### 6.2 devZ — 18 ids, not the bridge's role

`TC_SPS_DISC_001`–`009`, `TC_SPS_TXT_001`, `TC_SPS_TXT_008`,
`TC_SPS_PROC_005`, `TC_SPS_PROC_007`, `TC_SPS_PROC_008`, `TC_SPS_FP_001`,
`TC_SPS_PARA_002`, `TC_SPS_PARA_003`, `TC_SPS_PARA_005`: DUT devZ in the
table of §3.2. Class `not-applicable`, each with the note "DUT is devZ; the
bridge is devA and never announces a pairing request (§3)". They test the
announcing side: discovery of devA, the content of the announcement, its
lifetime and withdrawal.

## 7. Own tests

### 7.1 New test, class `new`: `TC_SPINE_RTS_005`

Name `TestATC_TC_SPINE_RTS_005_PartialWriteWithoutScale`, `internal/eebus`
(`box_test.go`, the harness of `TestBox_LimitShapes_LPC`). Implemented in the
coordinating session (eeBUS semantics).

- Stimulus: the fake box writes the consumption limit partially with number
  42, scale 2, active; then partially with number 30 and **no** scale. Needs
  a box helper that sends a given `LoadControlLimitDataType` partially
  (`WriteLimit` builds the value with `model.NewScaledNumberType`,
  `eebustest/box.go:387-392`).
- Expected: both writes acknowledged; after the second the limit the state
  machine got, the published effective limit and the box's read-back are
  3000 W.
- Expected **red today** (*inferred*, not run): `pendingLimit` takes
  `item.Value.GetValue()` (`pending.go:135`), which is 30 for a value
  without scale. Whether spine-go's partial merge keeps the stored scale in
  the feature data is *unverified*; `limitOf` (`limitreader.go:76`) reads
  what is stored.
- Bite, once fixed: the line of `pendingLimit` that applies the stored scale
  to a value without one.

### 7.2 New test, `also` for `TC_SHIP_MDNS_001`

Name `TestATC_TC_SHIP_MDNS_001_IdentityLengths`, `internal/config`
(`validate_test.go`, beside `TestValidationRules`).

- Stimulus: a configuration with `DEVICE_BRAND` of 33 bytes; one with
  `DEVICE_MODEL` of 33 bytes; one with `SHIP_ID` of 64 bytes; the same with
  32, 32 and 63 bytes; one multi-byte value that is 32 characters but more
  bytes.
- Expected: a validation issue naming the variable for the long ones, none
  for the limits.
- Needs a production rule first: `internal/config/validate.go:139-143` has
  none (F1). The generated SHIP id is 27 bytes (`internal/identity/
  identity.go:228`); a configured one is taken as it is.
- Bite: remove the new length rule.
- The id stays `open`: the keys the library fills in (version, path, SKI,
  register) have no asserting test.

### 7.3 New test, `also` for `TC_SPS_PROC_001`

Name `TestATC_TC_SPS_PROC_001_RestartKeepsControlUnit`, `internal/trust`
(`trust_test.go`, beside `TestAutoTrustedIsPersisted`).

- Stimulus: `ServiceAutoTrusted` with an identity of pairing type addCu; a
  new manager on the same directory; `Attach` with the fake service.
- Expected: the identity registered at the service carries pairing type
  addCu (ship-go then keeps the listener off at start,
  `hub/hub_pairing_test.go:2971`).
- Bite: clear the pairing type where the store returns identities
  (`internal/trust/store.go`, `Identities`). Whether the field is written
  today was not read — *unverified*; the test settles it.

### 7.4 Existing tests that need the id in their name

`s11-guard-spec.md` §3.1 binds a `test` row to a test whose name contains
the id. Rename, or add a subtest-free wrapper of the same body:

| id | Today | Proposed | Change beside the name |
| --- | --- | --- | --- |
| TC_SPINE_RTS_003 | `TestBox_TwoGuardEntities_HeartbeatAfterBinding` | `TestATC_TC_SPINE_RTS_003_HeartbeatOnlyAtBindingEntity` | hold the "no subscription at the other entity" check over a short window instead of once |
| TC_SPS_DIGEST_003 | `TestRingBufferRoundTrip` | `TestATC_TC_SPS_DIGEST_003_RingBufferSurvivesRestart` | none |
| TC_SPS_QR_001 | `TestQR_SPSECWithServiceOn` | `TestATC_TC_SPS_QR_001_QRText` | assert 32 hex digits after `SPSEC:`, 64 after `FPH256:` and the `ID:` key |

## 8. The gate and a `library` row

### 8.1 Decision

`TestCoverage_LibraryRows` runs the named upstream tests; a declaration
check alone is not enough. Three measured reasons:

- A declared test can skip unconditionally: `ship: mdns/helper_test.go:9`
  `TestValidateTxtversOrder` is declared and its first statement is a skip.
- A declared test can fail under our toolchain: `ship: cert`
  `TestCreateCertificate_ErrorPaths/RandInt_Error` fails with Go 1.27.5 on
  this host (cause not looked at).
- A misspelled suite method selects nothing and `go test` still exits 0
  (tried: one unknown method name among three, no event for it, exit 0).

### 8.2 Does it work from our module — measured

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
   -run '<anchored alternation of the run names>' <import path>`, with the
   `GOMAXPROCS` and `-p` share of `s11-guard-spec.md` §3.1, without `-race`.
4. Each cited run name needs a `pass` event, and no `skip` or `fail` event
   on it, its parents or its children — the rules of §3.1 there. A package
   whose run ends without a final `pass` for the package is red for all its
   rows.
5. Timeout of the nested runs together: 300 s (the 100 s of §3.1 do not
   cover a cold build). The test is skipped under `-short` and is part of
   the second, race-free `go test ./internal/conformance/` step that
   `s11-guard-spec.md` §3.1 already names.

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

### 8.4 Guard row

| Guard | Stimulus | Expectation | Bite |
| --- | --- | --- | --- |
| `TestCoverage_LibraryRows_RunsTheEvidence` | a fixture coverage file with three library rows: (a) `…ship-go@v0.7.0-sukramj.1:mdns/helper_test.go:TestValidateTxtversOrder`, declared and skipping; (b) `…:ship/hs_init_server_test.go:InitServerSuite.Test_NoSuchMethod`; (c) `…:ship/hs_init_server_test.go:InitServerSuite.Test_ServerWait_InvalidMsgType` | (a) reported with "skip", (b) with "not declared" by step 2, (c) green; with (b) spelled as a declared method of another suite's file: "no pass event" | drop steps 3–4 (declaration only): (a) turns green. Drop step 2's method lookup: (b) reaches the run and must still be red by step 4 |

## 9. What the gate pins

### 9.1 Columns and ids

- `spec` column, three new values: `TS-SHIP`, `TS-SPINE`, `TS-SPS`.
- `status` column: `M` for every TS-SHIP and TS-SPINE row (the documents'
  upper-case mark); empty for TS-SPS, which has no mark. If the file format
  of `s11-guard-spec.md` §2.2 refuses an empty field, `-`.
- `test_id`: `^TC_(SHIP|SPINE|SPS)_[A-Z]+_[0-9]{3}$`, beside the existing
  `^ATC_…` pattern. All 104 measured ids match; the bare prefixes of the
  naming rules do not.
- Group names that occur (for a typo check, optional): SHIP — MDNS, CONN,
  ROLE, SEC, MSG, CMI, HELLO, PROT, PIN, TERM, AM, AMDATA; SPINE — COMP,
  DATA, FC, DDISC, BIND, SUBS, ENTITY, RTC, RTS; SPS — DISC, TXT, DIGEST,
  PROC, TRUST, QR, FP, PARA.

### 9.2 Rules of `s11-guard-spec.md` that have to change

| Where | Today | Needed |
| --- | --- | --- |
| §2.1 | "33, 32 and 40" | 33, 31 and 40 test cases (§2) |
| §2.3, D5 | `library` is defined and used by no id | used by 27 ids |
| §2.3 | `also` only beside `test` or `open` | also beside `library`; an `also` row may carry library-shaped evidence (several upstream tests per id, or upstream beside ours), checked by §8.3 |
| §3.1 | nested run `-run ATC`, a bound top-level name must match `ATC` | unchanged, if the transport tests are named `TestATC_<id>_…` (§7); a name that starts with `TestTC_SHIP_…` would not be selected |
| §3.2 | `TestCoverage_LibraryRows` checks the declaration; its example `…heartbeat_manager_test.go:Test_HeartbeatSuccess` is a suite method, not a function | §8.3; write the example as `HeartBeatManagerSuite.Test_HeartbeatSuccess` |
| §3.1 | "14 CPUs" | this host has 5; the share is computed, not a constant |

### 9.3 Counts and total

`s11-guard-spec.md` D1 keeps ids of roles the bridge does not take out of
the files (the Monitored Unit ids of HL-MPC). The same rule here removes the
4 Energy Guard ids of TS-SPINE and the 18 devZ ids of TS-SPS; ids that are
ours by role but excluded by a condition stay in, as `not-applicable`
(`TC_SHIP_AMDATA_004`, `TC_SPINE_DDISC_002`).

| | TS-SHIP | TS-SPINE | TS-SPS | Transport | Catalog total |
| --- | --- | --- | --- | --- | --- |
| Recommended (D1 applied) | 33 | 27 | 22 | 82 | **249** |
| Every id a row | 33 | 31 | 40 | 104 | 271 |

Classes of the 82: `test` 3, `new` 1 (enters as `open` until built),
`library` 27, `not-applicable` 2, `open` 49. The gate pins the count per
`spec` value and the total. This is the one point where this note and the
task that produced it differ from D1; the owner or the coordinating session
decides, and the tables above carry the rows for both.

## 10. Findings

- **F1** (measured). Brand, model and SHIP id go into the announcement
  unchecked for length: `internal/config/validate.go:139-143`. Our reading
  of TC_SHIP_MDNS_001 (TS-SHIP V1.0.0 §4.1.1) gives byte limits for them.
  Fix with §7.2.
- **F2** (*unverified*). Our reading of TC_SHIP_HELLO_001, _002 and _004
  ends with a protocol handshake message from a server DUT, while
  TC_SHIP_PROT_001 has the server wait for the client's; the pinned ship-go
  waits. Either the reading is wrong or a tester has to interpret the step.
  No code change proposed; kept as the reason these three stay `open`.
- **F3** (*inferred*, not run). A partial limit write without a scale is
  valued with scale 0 in `internal/eebus/pending.go:135`, where our reading
  of TC_SPINE_RTS_005 expects the stored scale. It matters only after a
  write with a scale other than 0. Fix and test: §7.1, in the coordinating
  session.
- **F4** (measured). The pinned ship-go does not check that the version key
  leads a TXT record (`mdns/helper.go:7-12`, switched off with a comment
  about avahi). Not an id of the bridge's roles by itself; recorded because
  a later re-activation changes TC_SPS_TXT_002's ground.

## 11. Not determined

- Whether each cited upstream test exists at the upstream tag as well as in
  the fork (§3).
- The cause of the `ship-go/cert` failure and whether the `ship-go/mdns`
  panic occurs on the CI runner (no avahi there, *inferred*).
- Candidate upstream tests that were listed but not opened, so their ids
  stayed `open`: `pairing/integration_spec_test.go:449` and `:495`
  (TC_SPS_DIGEST_001), `pairing/hub_integration_test.go:232`
  (TC_SPS_PROC_006), `spine/binding_manager_test.go:358`,
  `spine/subscription_manager_test.go:240` (TC_SPINE_RTS_001),
  `spine/nodemanagement_binding_test.go:15` (TC_SPINE_BIND_002),
  `hub/addcu_replacement_tracker_test.go:314` (TC_SPS_PROC_002).
- TS-SPINE's conditions rest on the manufacturer's declaration; the values
  assumed here (the bridge reads detailed discovery and subscribes; no
  initial timeout) are read from the library, not from a filled-in sheet.
- The ring buffer size the bridge ends up with, and whether the trust store
  writes the pairing type (§7.3).
- The cold-cache cost of the nested upstream run on the CI runner (§8.2).
