# Security audit profile

What a security audit of this bridge starts from. It is the input of the
owner's `security-audit` method, which several repositories share and which is
kept outside this one. The page describes structure, assumptions and decisions.
It never names an open finding. Report a vulnerability privately to the owner,
not in an issue.

go-eebus2mqtt is the home's side of a §14a EnWG installation: a grid operator's
control box connects over eeBUS (SHIP/SPINE), sets power limits, and the bridge
publishes the limit in force over MQTT for evcc and Home Assistant.

## What is worth protecting

1. **The limit in force and the failsafe state.** A forged limit throttles the
   home or its generation; a suppressed one breaks the owner's duty to the grid
   operator.
2. **The bridge's identity**: private key, certificate and pairing secret. Whoever
   has them can pose as the bridge; losing them means pairing again.
3. **The list of trusted boxes.** Only a trusted box may set limits.
4. **The limitation log**, the owner's evidence, kept for years.
5. **Credentials** of the MQTT broker and the web page.
6. **Availability**: without the bridge no limit reaches the home.

## Attackers

| Attacker | Has | In scope |
| --- | --- | --- |
| Device on the LAN | reaches the SHIP port and mDNS; the web page where it is bound to the network | yes, the reference attacker |
| Pairing or trusted box that misbehaves | a SHIP connection, SPINE messages | yes: crash, resource use, values out of range |
| Client on the MQTT broker | may publish below the topic root and on the grid meter topics | yes, for what goes beyond the documented commands |
| Web page in the operator's browser | cross-site requests, DNS rebinding, framing | yes |
| Reader of a published report or trace | the file | yes |
| Other add-on or container on the host | the hassio network | yes |
| Local user on the host | files of the data directory | yes for permissions |
| Operator | configuration | no |

## Entry points

| Entry point | Default | Protection | Code |
| --- | --- | --- | --- |
| SHIP listener (WebSocket over TLS), `SHIP_PORT` | on, all interfaces | client certificate, its SKI must be trusted before SPINE data flows | `internal/eebus/service.go`, ship-go fork |
| mDNS announcements of other devices | on | none by protocol; shown as names on the pairing page | `internal/trust/manager.go`, ship-go fork |
| Pending pairing request | on | waits for Accept on the pairing page | `Manager` in `internal/trust/manager.go` |
| SHIP Pairing Service | on (`PAIRING_SERVICE`) | the pairing secret, replay store | `Options.Pairing` in `internal/eebus/service.go`, ship-go fork |
| SPINE messages of a trusted box: limits, failsafe values, heartbeat | on | value checks and the state machine | `internal/eebus/`, `internal/cs/`, spine-go and eebus-go forks |
| `<name>/set/<ski>/cs/...`: trace switch, test limit | on | the broker's access control; a test limit only tightens and expires | `onSet` in `internal/coordinator/command.go` |
| `<name>/maintenance/set/...` | on (`MQTT_MAINTENANCE`) | the broker's access control | go-hamqtt `publisher` |
| Grid meter topics | off (`GRID_POWER_TOPIC`) | number parsing, timeout | `internal/coordinator/gridmeter.go`, `grid.go` |
| Web page and its API | standalone off and bound to loopback; add-on on, Ingress only | go-bridgeui: Basic auth, Host, peer and same-origin checks | `internal/web/web.go` |
| Pairing API: trust, key export and import | with the page | additionally `access`: password, Ingress, or this computer as localhost | `internal/web/pairing.go` |
| Commissioning API: trace switch, return to the configured failsafe values, downloads | with the page | the same | `internal/web/commissioning.go` |
| `POST /api/write` of the dashboard: test limit | with the page | the same | `AuthorizeWrite` in `internal/web/web.go`, `check` in `internal/web/pairing.go` |
| Files of the data directory, imported key files | on | permissions, parsing | `internal/identity/`, `internal/trust/store.go`, `internal/failsafe/` |

## Outbound connections

| To | Trust | Code |
| --- | --- | --- |
| MQTT broker | plain by default; TLS verified unless `MQTT_TLS_INSECURE` | `MQTTTLSConfig` in `internal/config/config.go` |
| Control box | SHIP over TLS, identity is the SKI | ship-go fork |

## Expected from libraries

| Module | Expectation |
| --- | --- |
| ship-go fork | no SPINE data from an untrusted SKI; frame sizes, handshake time and open connections are limited; a peer cannot panic the process |
| spine-go, eebus-go forks | a malformed or missing field is an error, never a panic; a write reaches the bridge only from the bound box |
| go-bridgeui | no route answers without the password when one is set; a foreign page cannot trigger a write; no registered secret in a report |
| go-hamqtt, go-mqtt | retained commands are not executed; packet sizes are limited |

## Checks that already run

| Check | Covers | Does not cover |
| --- | --- | --- |
| gosec through golangci-lint, CodeQL (Go), govulncheck, go-licenses | data flow in Go, advisories | page scripts, shell scripts |
| Fuzz tests in `cs`, `coordinator`, `config`, `web`, `trace`, `limitlog`, `eebustest` | the bridge's own parsers | the forks' decoders on their own |
| `internal/conformance` | requirements of the EEBus specifications | hostile peers beyond them |
| `access_test.go`, `web_test.go` | who may use the pairing and commissioning API | a real browser, a real Supervisor |
| Workflow lint | none | `.github/` |

## Accepted by decision

| Decision | Where it is recorded |
| --- | --- |
| Whoever may publish on the broker can use the commands and the maintenance topics | `MQTTMaintenance` in `internal/config/config.go`, `command.go` |
| Without credentials the page is readable to every permitted peer; pairing, commissioning and the dashboard's write additionally need `access` | `access` in `internal/web/pairing.go` |
| A proxy that names localhost as the host and adds no header is not recognised | `docs/commissioning.md` |
| Failed logins are not throttled, plain HTTP | go-bridgeui's audit profile |

## Slices

Topic letters are those of the method's catalogue: A authentication, B
authorization, C browsers, D network position, E parsers, F injection, G files,
I secrets, J concurrency, K supply chain, L MQTT bridges.

| # | Slice | Files | Topics | Last audit |
| --- | --- | --- | --- | --- |
| 1 | SHIP listener, pairing and trust | `internal/eebus/service.go`, `internal/trust/`, `internal/identity/`, the ship-go fork | A, D, E, I, J | 2026-12-30, `08f849e` |
| 2 | SPINE messages, limits, state machine | `internal/eebus/`, `internal/cs/`, `internal/failsafe/`, `internal/limitlog/`, the spine-go and eebus-go forks | B, E, J | 2026-12-30, `08f849e` |
| 3 | Web page, reports, trace, MQTT | `internal/web/`, `internal/diag/`, `internal/trace/`, `internal/coordinator/`, `internal/hass/`, `internal/evcc/`, `internal/config/`, `cmd/` | A, B, C, F, G, I, L | 2026-12-30, `08f849e` |
| 4 | Delivery | `.github/`, `script/`, `addon/`, `Dockerfile`, `Makefile` | K | 2026-12-30, `08f849e` |
