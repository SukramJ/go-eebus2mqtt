# S10 guard specification — commissioning page, limitation log, trace (2026-12-22)

> **Specification notice.** The EEBus specifications this note refers to are
> © EEBus Initiative e.V. (Cologne). They are not included in this repository
> and can be obtained from <https://www.eebus.org>. Statements about them are
> **our reading in our own words**; only passages in quotation marks next to a
> document, version and section or requirement id are verbatim.

Slice: `feat(web): commissioning page, limitation log, trace` (plan §9, §10
row S10). Four parts: the limitation log (`internal/limitlog`), the trace
(`internal/trace` and a logger adapter in `internal/eebus`), the diagnostic
report (`internal/diag`) and the page with its routes (`internal/web`).

Read at: this branch at 0e4d814; ship-go v0.7.0-sukramj.1, spine-go
v0.8.0-sukramj.1, eebus-go v0.8.0-sukramj.2 (the `replace` lines of
`go.mod:33-37`, module cache); go-bridgeui v0.7.0 (module cache); evcc
f8b532c8a and go-keba2mqtt d865f2b (local clones). From `spec/`: nothing was
read in this session; what is said about the specifications is taken from
`notes/2026-12-21-plan.md` and `notes/lpc-lpp-facts.md` and cited as such.
Not read: go-mqtt's and go-hamqtt's log lines, the zeroconf and go-avahi
modules, the SHIP specification. No device data exists: every fixture comes
from the library source, evcc, or a session of our fake box. "Measured" =
read from the named source or produced by a command in this session;
"inferred" = our conclusion from sources named; "unverified" = neither.
"Not performable — missing: X" marks a gap; nothing is filled by convention.
Settled technical defaults are numbered G1–G24, owner decisions F1–F6 (§12).

## 1. What exists, and what the sources fix

| Fact | Source | Status |
| --- | --- | --- |
| The libraries log through one package-level logger of ship-go; the default discards everything. `SetLogging` and `Log` share one mutex; `SetLogging(nil)` is ignored | `ship-go: logging/log.go:19-52` | measured |
| eebus-go's `Service.SetLogging` only forwards to it; spine-go and eebus-go log through the same package | `eebus-go: service/service.go:240-245`, `api/api.go:38`; `grep "ship-go/logging"` over spine-go: 10 files | measured |
| No call site keeps the logger: every one is `logging.Log().X(…)` | `grep -rn "= logging.Log()"` over the three modules without tests, mocks, examples: empty | measured |
| **Today the bridge logs nothing of the libraries**: `SetLogging` and `logging.` occur nowhere in `internal/` or `cmd/`, tests included | `grep -rn "SetLogging\|logging\." internal cmd` | measured |
| Call sites outside tests, mocks and examples: Trace 26, Debug 230, Info 16, Error 95 | `grep -rn "logging\.Log()\.<Level>"` | measured |
| A **received** SHIP message is logged at Trace as three arguments `"Recv:"`, the remote SKI, `text`, after the read and **before** it is handled, on the read pump | `ship-go: ws/websocket.go:227-230` | measured |
| A **sent** SHIP message is logged at Trace as `"Send:"`, the remote SKI, `text`, after the write returned, on the write pump | `ws/websocket.go:141-146` | measured |
| `text` is `string(msg[1:])` for a message longer than two bytes — the SHIP type byte `msg[0]` is cut off and logged nowhere; the two-byte init message is the literal `ship init`, anything else `unknown single byte` | `ws/websocket.go:234-243`; type bytes `model/model.go:6-9`, init `model/types.go:70` | measured |
| The receive path routes on `msg[0] == 2`, then turns `msg[1:]` from EEBus JSON into JSON (`JsonFromEEBUSJson`), unmarshals `ShipData` and hands `Data.Payload` (a `json.RawMessage`) to the SPINE reader | `ship/connection_messaging.go:25-41`, `:63-95`; `ship/connection_serialization.go:133-148`; `ship/helper.go:12` | measured |
| SPINE itself logs a one-line overview per datagram at Debug (`Send: <device> <classifier> <counter> <function>` / `Recv: <device>:<feature> to <feature> …`), never the datagram | `spine-go: spine/send.go:82`, `spine/device_local.go:419`, `model/datagram_additions.go:7-52` | measured |
| An incoming message is at most 100 KiB | `ship-go: ws/types.go:18-20`, applied `hub/hub_connections_server.go:186`, `hub/hub_connections_registry.go:184` | measured |
| A state change of the SHIP handshake is logged at Trace **while the connection's mutex is held** | `ship/handshake.go:53-58` | measured |
| evcc installs itself as the logger once and maps Trace/Debug/Info/Error to its own levels with `Println`/`Print` | `evcc: server/eebus/eebus.go:245`, `:742-792` | measured |
| Our in-process link bypasses SHIP: `LinkPipe` hands SPINE payloads from writer to reader, so `ws/websocket.go` never runs | `internal/eebus/eebustest/link.go:96-116` | measured |
| A SHIP-only peer without multicast exists (hub + stub mDNS); it drops SPINE | `eebustest/ship.go:18-25`, `:144-148`, `:179-247` | measured |
| A bridge's own route cannot stream: only `/api/events` is exempt from the 30 s response write deadline | `go-bridgeui: server.go:53-59`, `:312`, `:319-330` | measured |
| Own routes sit behind the server's Basic auth and security headers; a mutating route is wrapped in `bridgeui.SameOrigin` by the bridge | `server.go:86-96`, `:124-126`, `:194-212`, `:219-287`, `:294-303` | measured |
| The pairing page is the existing caller: files through `revalidating`, POST routes `SameOrigin(credential(h))`, `privileged` = Basic auth on, or loopback, or the Ingress proxy; bodies capped at 64 KiB; polling every 3 s | `internal/web/pairing.go:46`, `:60-114`, `:463-469`; `assets/pairing.js:215` | measured |
| The family keeps recent log records in memory, redacted at the source, with `diagreport.Capture` | `go-keba2mqtt: cmd/keba2mqtt/main.go:79-82`, `:124`; `go-bridgeui: diagreport/capture.go:88`, `:261-270`; `diagreport/redact.go:20-38`, `:120-138` | measured |
| Our daemon's logger is a plain text handler on stderr, no capture, no redactor | `cmd/eebus2mqtt/main.go:75-79` | measured |
| `cs/trace` is accepted over MQTT and published, but switches nothing (TODO S10); the limitation log is a TODO in `onVerdict` | `internal/coordinator/command.go:56-65`, `coordinator.go:192-193`, `:233`, `:452-469`, `publish.go:115` | measured |
| The keys exist: `LIMIT_LOG_RETENTION` (default 26280 h, refused below 17520 h), `TRACE_ENABLE`, `TRACE_MAX_SIZE` 50, `TRACE_MAX_FILES` 5 | `internal/config/config.go:184-186`, `:217-225`; `defaults.go:63-67`; `validate.go:58`, `:181-182`, `:226-232` | measured |
| The add-on maps `trace_enable` only; the other three keep their defaults there. It has no web option yet | `script/run.sh:110`; `addon/config.yaml:55`, `:100`; `grep -i web script/run.sh addon/config.yaml`: empty | measured |
| The machine keeps no history: a transition is only visible as a difference between two `Status` reads, which are coalesced | `internal/cs/cs.go:116-131`, `:441-457`; `internal/eebus/controller.go:374-415` | measured |
| A verdict record carries kind, time, verdict and the written limit — no box SKI, no state; configuration writes produce no record | `internal/eebus/source.go:24-30`; `events.go:88-109`, `:170-187` | measured |
| Every limitation is to be logged and kept for at least two years; evcc documents that for its own log. The legal source is open (facts U8) | `notes/lpc-lpp-facts.md:201`, `:240` | as recorded there |
| An ACK that rests on something other than the devices' ACKs has to be logged with its basis; owner: log "published to MQTT" with every verdict | plan §14 R2 and the owner's answer (`notes/2026-12-21-plan.md:632`, `:638-639`) | as recorded there |
| evcc's own limitation log is a session table (created, finished, type, grid power, limit), exported as comma CSV with a UTF-8 BOM, times as `2006-01-02 15:04:05` without zone. evcc writes it with `hems: type: custom` too | `evcc: hems/smartgrid/types.go:9-33`; `util/export/csv/csv.go:26-46`; `hems/custom/custom.go:141`, `:172` | measured (resolves plan §13 "evcc's CSV columns") |

## 2. Seams

| What | Where today | S10 |
| --- | --- | --- |
| Library logger | none | new `internal/eebus/liblog.go`: a type with the eight methods of `logging.LoggingInterface`, installed **once** by `eebus.InstallLogging(sink, slog)` → `logging.SetLogging`. Called in `cmd/eebus2mqtt/source.go` before `eebus.New` (`:92`), so the set-up lines (`eebus-go: service/service.go:96`) are seen. `internal/eebus` stays the only package importing the libraries |
| Trace sink | none | new `internal/trace`: `Recorder` (switch, queue, writer goroutine, rotation, state file), `Record`, `Parse`. No library import |
| Trace switch | `Coordinator.trace` (`coordinator.go:192-193`), set at `:233` and `command.go:63`, read at `publish.go:115` | the atomic goes; `Deps.Trace` is an interface `{Enabled() bool; Set(on bool, source string) error; OnChange(func())}`; `setTrace` calls `Set(on, "mqtt")`; the recorder's `OnChange` wakes the coordinator |
| Machine journal | none | `internal/cs`: `Change` and `Machine.TakeChanges()` (§3). **Implemented in the coordinating session** (CLAUDE.md, never delegated) |
| Verdict record | `eebus.VerdictRecord` (`source.go:25-30`), filled at `events.go:107` | plus `SKI` (the `ski` of `approveLimits`, `events.go:88`), `State` and `Effective` (read from the machine inside the `stateMu` section, `events.go:93-102`), `Config bool`; `approveConfigs` (`events.go:170-187`) records one per answered write |
| Delivery | `OnVerdict`, `dispatch` (`controller.go:276-280`, `:391-415`) | plus `OnLimitChange(func(eebus.LimitChange))`; `notify` (`:374-382`) drains `m.TakeChanges()` into the dispatcher's batch, each with the box SKI of `c.box` at that moment. A batch delivers verdicts, then changes, then `onChange` |
| Coordinator | `onVerdict` (`coordinator.go:452-469`), `Source` (`:41-66`) | `Source` gains `OnLimitChange`; `Deps.LimitLog` is `interface{ Append(limitlog.Record) }`, nil allowed; both callbacks build a record and call `Append` — nothing else |
| Daemon logger | `main.go:75-79` | as keba (`main.go:79-82`, `:124`): a `diagreport.Redactor`, a console handler with it, `diagreport.NewCapture` around it; `AddSecret` after the configuration and the trust store are loaded |
| Composition | `main.go:97`, `:213-237`; `source.go:55-146` | limit log and trace are opened in `newEEBus`'s caller **before** the `!cfg.WebEnable` return (`main.go:213-215`): both run without the web server. Closed in the deferred stop with the 3 s pattern of `main.go:201-210` |
| Web | `web.New` (`web.go:98-126`), `Deps` (`:59-80`), `layout.Links` (`:93`), `pairing.register` (`pairing.go:60-76`) | `Deps` gains `LimitLog`, `Trace`, `Events func(int) []diagreport.LogRecord`, `Report func(io.Writer) error`; a `commissioning` type beside `pairing` with its own `register`; `Routes` registers both; one more link. The comment of `adapter.go:234-236` is corrected |
| Fake box | pipe link and SHIP-only peer (`eebustest/link.go`, `ship.go`) | `eebustest.ShipBox`: the peer of `ship.go` whose `SetupRemoteService` returns `box.svc.LocalDevice().SetupRemoteDevice(ski, writer)` instead of `dropReader` — what eebus-go's service does (`service/service_hub.go:31-33`) — with a writer wrapper that records every SPINE message the box sends. **Inferred, not run**: §10 measures first whether it links |

## 3. Limitation log

**Journal in `internal/cs` (G1).** Diffing `Status` reads cannot give "one row
per change": the reads are coalesced (`controller.go:398-403`), and T10
(limit written inactive) and T11 (duration elapsed) leave the same picture —
`limited` → `unlimited_controlled`, nothing in force (`cs.go:514-524`). So the
machine records, under its own mutex, a `Change` whenever the pair (state,
effective limit) of a use case differs from the last one recorded: at the end
of `evaluate` (`cs.go:441-457`), in `SetTestLimit` and `ClearTestLimit`
(`:308-323`), and once per use case in `New` (`:162-168`).

`Change{Kind, At, From, To State, Before, After Effective, Stored Limit, Cause, Rule}`:

| Cause | When | `Rule` | `At` |
| --- | --- | --- | --- |
| `init` | `New` | `T1` | the start time |
| `failsafe` | state becomes `failsafe`; or the failsafe value in force changed while in `init`/`failsafe` (`SetFailsafe`, `cs.go:291-303`) | `T4` / `failsafe-value` | `uc.since` — for T4 last heartbeat + 120 s, not the evaluation time (`cs.go:463-468`) |
| `limit` | state is `limited` afterwards and the box's limit in force is new or changed | `T2`, `T7`, `T9`, or `value` | `uc.since`, or the evaluation time when the state did not change |
| `expired` | T11 | `T11` | evaluation time |
| `release` | state becomes `unlimited_controlled` or `unlimited_autonomous` by any other rule | `T2`, `T3`, `T5`, `T6b`, `T7`, `T10` | `uc.since` |
| `test` | state unchanged, the limit in force without the test limit unchanged, the effective limit changed (test limit set, cleared, run out) | `test` | evaluation time; `testUntil` when it ran out |

Priority when several apply: state change first, then the box's or the
failsafe value, then `test`. The buffer is bounded (256; overflow drops the
oldest and counts) because the fuzz and unit tests never drain it.

**Record and columns (G2).** One row per `Change` and per verdict. Header,
fixed, in every file:

`time,use_case,kind,value_w,active,duration_s,state_before,state_after,effective_w,box_ski,reason,basis`

| Column | Change row | Verdict row |
| --- | --- | --- |
| `time` | `Change.At` | `VerdictRecord.At` |
| `use_case` | `lpc` / `lpp` (`cs.Kind.String`, `cs.go:50-55`) | the same; for a configuration write the use case whose interface answered — a duration write is raised and answered on both (`events.go:45-50`), so it gives two rows |
| `kind` | the cause | `ack`, `nack`; `config_ack`, `config_nack` |
| `value_w` | the stored limit's value, empty before any limit | the written value, as written (may be negative, `NaN`, `Inf`); for a configuration write the failsafe limit of that use case, if written |
| `active` | stored limit active | written flag; empty for a configuration write |
| `duration_s` | stored duration, empty without one | stated duration, empty without one; for a configuration write the failsafe duration, if written |
| `state_before`, `state_after` | `From`, `To` | both the state at the verdict |
| `effective_w` | `After`, empty when no limit is in force | the limit in force at the verdict |
| `box_ski` | the connected or last known box (`source.go:16`), may be empty | the writer's SKI |
| `reason` | `Rule` | the NACK reason (`cs.go:90-96`), empty for an ACK |
| `basis` | empty | `mqtt` on `ack` (plan R2 (a)), else empty |

One more kind, `gap`: rows that could not be written — `reason` holds the
count, the first lost time and the error text; all other columns empty.
Feed-in values are positive watts, as in `cs` and on the topics
(`cs.go:14-15`).

**Time (G3).** UTC, RFC 3339 with milliseconds and `Z`
(`2026-12-22T10:15:30.123Z`), from the controller's clock — the convention of
`coordinator/publish.go:172-177` and `web/adapter.go:287-294`. No local-time
column: a local time is ambiguous for one hour each autumn. Rows are in write
order; `time` is the event time and may step back by less than
`STATE_INTERVAL` between a verdict and a change evaluated on another
goroutine.

**CSV rules (G4).** `encoding/csv`, comma, `\n`, UTF-8 without BOM, one row
per line. Numeric columns come from `strconv.FormatFloat(v, 'f', -1, 64)` or
are one of `NaN`, `Inf`, `-Inf` — a fixed alphabet that cannot form a
formula. Enum columns come from closed sets. The three free columns
(`box_ski`, `reason`, and anything added later) pass `safe()`: line breaks
and tabs become a space, and a value that then begins with `=`, `+`, `-` or
`@` gets a leading `'` (OWASP "CSV Injection" — cited from memory, not fetched
in this session: **unverified** as a quotation; the rule itself is ours).

**Files, rotation against retention (G5).** `<DATA_DIR>/limitlog/limits-YYYY-MM.csv`,
the month of the row's `time` in UTC; directory 0700, files 0600 (as
`failsafe/store.go:110`, `:140`). Rotation is the calendar, never a size:
retention deletes whole files, so no row is ever rewritten and the log stays
append-only. A file is deleted when the first instant of the following month
is older than `max(LIMIT_LOG_RETENTION, 17520 h)`; the floor is a constant of
`limitlog`, repeated on purpose beside `config/validate.go:58`. A row
therefore lives between the retention and the retention plus one month.
Pruning runs at open and once a day; it touches only names matching
`limits-\d{4}-\d{2}\.csv`. **Clock guard:** if at open the newest log file's
modification time is more than 400 days before the clock, nothing is pruned
in this process run and a warning is logged; the same holds when the newest
log file is that far from the one before it, so a file the wrong clock
already wrote does not switch the guard off (`limitlog/files.go`, `jumped`).
The reason: a host without a battery-backed
clock that starts decades ahead would otherwise delete the whole log.

**Crash safety and concurrency (G6).** One writer goroutine owns the file
(`O_APPEND|O_CREATE|O_WRONLY`). It drains its queue, writes each row with one
`Write` of the complete line, then one `Sync` per batch. Nothing is ever
truncated or renamed. At open, a file that does not end in `\n` gets one, so
the torn fragment of an unclean stop stays as its own short line, and a `gap`
row follows; a reader skips lines whose field count is not 12. Lost on a
power cut: at most the batch not yet synced. Two daemons on one `DATA_DIR`
are not guarded against (the SHIP port collides first — inferred).

**Full disk, unwritable directory (G7).** `Append` never blocks and never
returns an error: it puts the record into a buffered channel (1024) or, when
that is full, counts it as lost. A write or open error keeps the unwritten
rows in a backlog of at most 1024, logs once per distinct error text and then
hourly, and retries with the next row or after 30 s. On recovery the backlog
is written in order, followed by one `gap` row if rows were lost. `limitlog.Open` never fails the
start: with an unusable directory it returns a log in the failing state. The
state (`ok`, error text, rows lost, since when) is shown on the commissioning
page and as a `Problem` of the dashboard (`go-bridgeui: model.go:152`,
`:172-178`); beyond that see F4. `Append` runs on the controller's dispatcher
goroutine, never on the approval path (`controller.go:265-267`).

**Recent rows (G8).** The log keeps the last 50 records in memory, preloaded
from the tail of the current file at open (best effort), whatever the disk
does; the page's "last ten verdicts" are the newest ten of kind `ack`,
`nack`, `config_ack`, `config_nack`.

**Download (G9).** `GET api/commissioning/limitlog.csv[?from=YYYY-MM&to=YYYY-MM]`:
after a bounded flush (2 s) the header once and then the data lines of the
files in order, **byte for byte as stored**. `text/csv; charset=utf-8`,
`attachment; filename="eebus2mqtt-limitlog-<from>_<to>.csv"`, `no-store`.

## 4. Trace

**Install once, gate inside (G10).** The logger is installed at start and
never swapped; every method first reads an `atomic.Bool`. Swapping at run
time would be race-free too (`logging/log.go:37-52`), but a caller that
fetched the old logger just before the swap still calls it afterwards, so the
sink must tolerate a late call either way; one logger with a gate has no such
window. Off costs one atomic load per call; the library builds `text` before
it calls (`ws/websocket.go:145`, `:227`), as it does today.

**Never block the caller (G11).** The logger runs on the SHIP read pump
before the message is handled, on the write pump, and inside the connection's
mutex (§1). It therefore only stamps the record (clock, sequence number),
checks it (G14) and offers it to a bounded queue (4096 records and 8 MiB,
whichever fills first); a full queue drops and counts. File work is the
writer goroutine's. A write error is handled as in G7; the lost count goes
into a `gap` record.

**What is recorded (G12).** While on: every call of every level. `Recv:` and
`Send:` are recognised **by shape** — exactly three arguments, the first the
string `Recv:` or `Send:`, the other two strings — which is what
`ws/websocket.go:146` and `:228` pass; everything else is a `log` record with
`fmt.Sprintln(args...)` minus the final newline, or `fmt.Sprintf` for the
`…f` methods (evcc prints the same way, `eebus.go:742-748`). A library bump
that changes the shape turns the guard of §10 red instead of silently
producing `log` lines. Two library lines are malformed and stay as they
come: `Errorf` without a verb (`spine-go: spine/device_remote.go:55`) and
`Debug` with one (`ship-go: mdns/mdns.go:763`).

**Outside the trace (G13).** Whether the trace is on or off, a library
`Error` line also goes to the daemon's log at Warn (`eebus.lib`), the same
text at most once a minute, and an `Info` line at Debug. Today both are lost
(§1). Trace and Debug lines exist in the trace only.

**Files (G15).** `<DATA_DIR>/trace/trace.jsonl` is the current file, 0600 in
a 0700 directory. When the next record would take it past `TRACE_MAX_SIZE`
(read as MiB, `1<<20`; the key says "MB", `config.go:221-223`) it is closed
and renamed `trace-<UTC of its first record, 20060102T150405Z>.jsonl`; at
most `TRACE_MAX_FILES` renamed files are kept, the oldest goes. Upper bound
on disk: (`TRACE_MAX_FILES` + 1) × `TRACE_MAX_SIZE` = 300 MiB by default. A
record is never split across files. Switching off closes the file and keeps
it; switching on appends, starting with a new header. "The last trace file"
is `trace.jsonl` if it has records, else the newest renamed one.

**State across a restart:** F2. The state file is
`<DATA_DIR>/trace/state.json` (`{"on": bool, "until": time, "source": string}`),
written atomically like `failsafe/store.go:138-164`. `TRACE_ENABLE: true`
means on from start and never switched off by a timer.

**Size.** Not performable — missing: the message cadence of a real box. The
only fixed input is our own heartbeat every `HEARTBEAT_TIMEOUT` − 2 s
(`notes/lpc-lpp-facts.md:129`). §10 measures the bytes per minute of a
fake-box SHIP session with heartbeats only and writes the number into the
commissioning docs; until then no hours-per-file figure is stated anywhere.

## 5. Trace file format

Version 1. JSON Lines: UTF-8, one JSON object per line, `\n`, no BOM, written
with `encoding/json` and `SetEscapeHTML(false)`. A line is at most 1 MiB
(100 KiB message, `ws/types.go:20`, times the worst JSON escaping); a reader
must not use a 64 KiB line buffer. Unknown keys and unknown `k` values are
skipped by a reader, so the format can grow.

Common keys of every record:

| Key | Type | Meaning |
| --- | --- | --- |
| `t` | string | our clock at the logger call, UTC, RFC 3339 with nanoseconds |
| `n` | integer | sequence number, assigned at the logger call, strictly increasing within one process run; a jump means dropped records |
| `k` | string | `header`, `recv`, `send`, `log`, `note`, `gap` |

| `k` | Further keys | Written by |
| --- | --- | --- |
| `header` | `v` (1), `app`, `version`, `commit`, `ski` (the bridge's own), `libs` (module → version, only if the build information carries them — **unverified** for test binaries; absent rather than guessed) | first record of every file and after every switch-on; may recur mid-file |
| `recv`, `send` | `ski`: the **remote** SKI as the library logged it. Exactly one of: `text` — the logged string, i.e. the SHIP message without its type byte, when it is valid UTF-8; `b64` — the same bytes in standard base64 when it is not; `spine` — a SPINE payload as handed to `HandleShipPayloadMessage`, for writers that sit below SHIP; `redacted` — `pin` or `secret`, with `len`, when the content was withheld (G14). Optional `mt`: the SHIP type byte 0–3, **never written by the daemon** (see below) | the daemon (`text`/`b64`/`redacted`); `eebustest` may write `spine` |
| `log` | `lvl` (`trace`, `debug`, `info`, `error`), `msg` | the daemon |
| `note` | `event` (`trace_on`, `trace_off`, `rotated`, `start`, `stop`), `source` (`config`, `web`, `mqtt`, `timer`), `msg` | the daemon |
| `gap` | `lost` (count), `from` (time of the first lost record), `msg` | the daemon |

Examples (values invented by us):

```
{"t":"2026-12-22T10:15:30.000000001Z","n":1,"k":"header","v":1,"app":"go-eebus2mqtt","version":"0.1.0","commit":"0e4d814","ski":"<40 hex>"}
{"t":"2026-12-22T10:15:30.120000000Z","n":2,"k":"recv","ski":"<40 hex>","text":"{\"data\":[{\"header\":[{\"protocolId\":\"ee1.0\"}]},{\"payload\":{\"datagram\":[…]}}]}"}
{"t":"2026-12-22T10:15:30.121000000Z","n":3,"k":"log","lvl":"debug","msg":"Recv: d:_i:… read 7 nodeManagementDetailedDiscoveryData"}
```

**Recovering a received SPINE datagram** — the library's own steps, nothing
else: take `text` (or the decoded `b64`) of a `recv` record as bytes `B`;
`J = ship.JsonFromEEBUSJson(B)` (`ship/helper.go:12`); unmarshal `J` into
`model.ShipData`; `Data.Payload` are the bytes the live path gave to
`DeviceRemote.HandleShipPayloadMessage` (`ship/connection_messaging.go:25-41`,
`:89-95`; `spine-go: spine/device_remote.go:53-57`). A record with `spine`
carries those bytes directly. Because `B` is stored byte-exact and the steps
are deterministic functions of `B`, the datagram is recovered losslessly;
§10 guards both halves (byte-exact storage; equality with what the box sent).

**What the format cannot carry.**

1. The SHIP type byte. Not performable — missing: `msg[0]`, which the
   library cuts off before logging (`ws/websocket.go:234-243`). The live path
   routes on it (`connection_messaging.go:67`); a replayer cannot. A reader
   that takes "unmarshals into `ShipData` with a payload" as the criterion
   applies the check the library makes *after* routing (`:29-39`) and differs
   from the live path only for a peer that sends a `data` object under
   another type byte. `mt` is reserved for a source that has the byte (a
   fork patch of the two Trace calls, or `ShipBox`); none is built in S10.
2. Messages of at most two bytes: logged as one of two literals (§1). They
   are not SPINE datagrams. A longer message whose content equals one of the
   literals is indistinguishable from them.
3. Which of several processes logged a line. The logger is package-global:
   in a test with bridge and box in one process, both sides' pumps write
   into the same recorder. The bridge's received messages are the `recv`
   records whose `ski` is the **box's** SKI; those with the bridge's SKI are
   the box's.
4. Pipe-linked sessions (`LinkPipe`) produce no `recv`/`send` at all (§1).
   A recorded fake-box session needs `ShipBox`, or a recorder in the pipe
   writing `spine` records. Which one S11 uses is S11's.
5. Withheld records (`redacted`): flagged, never silently altered. A replay
   across one is incomplete and can see it.

## 6. Secrets and personal data

Every secret the four sources can hold, and how it stays out of the event
log, the trace and the report:

| Secret | Lives in | Kept out by |
| --- | --- | --- |
| `MQTT_PASSWORD` (also the Supervisor's MQTT service password and the add-on option) | `config.go:51`; `script/run.sh:34-36`; `addon/config.yaml:35`, `:66` | class `secret` in the report's key table (G18); known to the redactor (`AddSecret`), which scrubs the console, the event log and every `log` record of the trace |
| `WEB_PASSWORD` | `config.go:96` | the same |
| `MQTT_LOGIN`, `WEB_USER` — not secrets, names | `config.go:50`, `:95` | class `private`: the report states set/unset only (as keba: "never a password, an address or a name", `internal/diag/env.go:69-71`) |
| Process environment (`EEBUS_*` copies of the above; `SUPERVISOR_TOKEN` in an add-on, `go-keba2mqtt: internal/diag/env.go:41-44`) | the process | the report never reads the environment |
| Private key | `KEY_FILE` / `<DATA_DIR>/key.pem` (`config.go:261-266`); `identity.Identity.Certificate.PrivateKey` (`identity.go:64-70`); import backups `*.bak-<time>` (`identity/export.go:108`) | the report takes SKI, SHIP id and the **leaf certificate's** fingerprint, subject and validity only; it opens no file of `DATA_DIR` except the last trace file and never lists the directory. The libraries have no log call that prints key material (all call sites of `hub/`, `cert/`, `ship/`, `ws/` read: §1 grep) |
| Pairing Service secret | `trust.json` `secret` (`trust/store.go:61-66`, `:116-121`); `Deps.Secret` (`web.go:66-68`); the QR text (`ship-go: hub/hub_pairing.go:703-713`) | the report takes the identities from `Trust.Trusted()`/`Pending()`, never the file; known to the redactor in lower and upper hex. In the libraries: `PairingSecret.String()` is `[REDACTED]` (`api/shippairing.go:324-326`); the QR text is only returned, and no log call of `hub/`, `pairing/`, `mdns/` passes the secret or the QR text (call sites listed by the grep of §1, read one by one) — **measured for the pinned versions** |
| Pairing replay digests | `trust.json` `ring_buffer` (`trust/store.go:56-59`) | not in the report. In a trace they appear with nonce at Debug for every pairing announcement seen (`mdns/mdns.go:1018`, `:1050-1052`) — content of an mDNS record, readable on the LAN anyway; that a 16-byte random secret (`trust/store.go:46`, `:87-91`) cannot be found from nonce and digest is **our inference** |
| A SHIP PIN | nowhere on our side: ship-go always states `pinState: none` and ends the handshake on any other state (`ship/hs_pin.go:13-28`, `:39-51`); it never sends a `connectionPinInput` (the type is defined at `model/model.go:111-115` and referenced nowhere else in the module — grep, measured) | a **peer's** message is logged before it is handled (`ws/websocket.go:227-230`), so a `connectionPinInput` a peer sends would be in the trace: G14 withholds it. Whether any box sends one: not performable — missing: a box |
| TLS session keys | the Go runtime | never logged |

**Withholding in the trace (G14).** Before a record is queued: (a) a `recv`
or `send` whose text contains `connectionPinInput` is parsed
(`JsonFromEEBUSJson`, top-level keys); if that key is at top level, or the
text does not parse, the record is written with `redacted: "pin"` and without
content; if the word only occurs inside a datagram it is kept. (b) a `recv`
or `send` containing the pairing secret (hex, either case, or the raw bytes)
is written with `redacted: "secret"`. (c) every `log` and `note` message
passes `Redactor.Text` (`diagreport/redact.go:120-138`). The redactor's
generic patterns are **not** applied to wire text: `token: …` or
`password=…` rules (`redact.go:34-38`) could match inside a datagram and
would break losslessness for nothing.

**Not secrets, but personal:** SKIs, SHIP ids, serials, IP addresses and
host names — in the trace also those of every other EEBus device the host
sees by mDNS (`mdns/mdns.go:1197-1284`) — and, with MGCP, the household's
grid power and energy. They are in the trace and so in the report. Who may
fetch them is F1; what the trace keeps is F3.

## 7. Diagnostic report

`GET api/commissioning/report.zip`, built in memory and on the fly, nothing
stored (G16); `application/zip`, `attachment`, `no-store`. Members:

| Member | Content | From |
| --- | --- | --- |
| `report.json` | schema `go-eebus2mqtt.commissioning/v1`, generation time, build (`internal/version`), install kind | — |
| … `config` | every key of `config.Config` by its `yaml` tag with its value, `[redacted]` for class `secret` when set, set/unset for class `private` | reflection over the struct and a class table in `internal/diag` (G18) |
| … `identity` | SKI, SHIP id, certificate fingerprint, subject, not-before, not-after | `identity.Identity`, leaf only (`web/pairing.go:232-245`) |
| … `trust` | trusted (SKI, SHIP id, IPv4, source, added) and pending identities; `pairing_service` on/off | `Trust.Trusted()`, `Pending()` |
| … `state` | both `cs.Status`, `BoxState` with the announced use cases, heartbeat age, failsafe values in force and whether the box wrote them, grid-serve status, limit-log and trace state, the interfaces | `Source`, `failsafe.Written` (values only, `failsafe/store.go:40-46`) |
| … `verdicts` | the last ten (G8) | limit log |
| … `events` | the newest 500 daemon log records, redacted at capture | `Capture.Records(500)` |
| `trace.jsonl` | the last trace file (G15), as on disk; absent when there is none, and `report.json` says so | `internal/trace` |

The limitation log is not a member: it has its own download and a longer
life than a support case needs.

**G18 — every configuration key is classified.** `internal/diag` holds
`map[key]class` with `public`, `private`, `secret`; a test fails for a `yaml`
tag of `config.Config` that is missing from it, so a key added later cannot
reach a report unclassified. `secret`: `MQTT_PASSWORD`, `WEB_PASSWORD`.
`private`: `MQTT_LOGIN`, `WEB_USER`. Everything else at 0e4d814 is `public`
(60 tags in `config.go`, counted with `grep -c 'yaml:"' internal/config/config.go`):
paths, topics, SKIs and addresses are identifiers the report is for.

## 8. Page and routes

`commissioning.html`, `.js`, `.css` in `internal/web/assets`, hand-written, no
inline script (CSP `default-src 'self'`, `go-bridgeui: server.go:295`),
relative URLs, labels by `data-i18n` from the merged bundle — all as the
pairing page (`pairing.go:30-36`, `assets/pairing.html:9-10`).

| Route | Guard | Notes |
| --- | --- | --- |
| `GET commissioning.html`, `.js`, `.css` | server auth | `revalidating` (`pairing.go:66-69`) |
| `GET api/commissioning` | server auth | the view; for a request that is not privileged (F1) `locked: true` and no `events`, as `handleState` does with the QR text (`pairing.go:200-212`) |
| `POST api/commissioning/trace` `{"on": bool}` | `SameOrigin(credential(h))` | → `Trace.Set(on, "web")`; logged at Info |
| `GET api/commissioning/limitlog.csv` | `credential` | G9 |
| `GET api/commissioning/trace.jsonl` | `credential` | the last trace file, cut at the last complete line present when the handler opened it |
| `GET api/commissioning/report.zip` | `credential` | §7 |

Authentication and CSRF compared with the existing routes: identical
mechanisms, nothing new. With `WEB_USER` set, go-bridgeui's Basic auth
covers the whole mux (`server.go:86-96`, `:194-212`) and `credential` passes
(`pairing.go:93-96`). Without it, `credential` admits loopback and the
Ingress proxy only (F1). The one mutating route is `SameOrigin` like every
pairing POST (`pairing.go:73-75`). The downloads are GET and change nothing —
the report is not stored (G16) — so a cross-site request can at most start a
download in the owner's own browser; it cannot read the response (no CORS
header is ever sent, `server.go:262-266`).

**Write deadline (G17).** A download can outlast the 30 s deadline set before
the handler runs (`server.go:312`, `:327`). Each download handler sets
`http.NewResponseController(w).SetWriteDeadline(now + 30 s)` again before
every chunk of at most 1 MiB, the way `/api/events` does per frame
(`go-bridgeui: api.go:187`, and the `send` closure below it). That a second
call replaces the first is `net/http` behaviour — **inferred**, not run
against go-bridgeui; the guard checks that the calls happen.

**Live event log (G19).** Not a stream (§1): the page polls
`api/commissioning` every 3 s (`assets/pairing.js:215`) and shows `events`,
the newest 200 records of the capture. Heartbeat age is computed in the
browser from `heartbeat.last` and the view's `now`, so it runs between polls.

View (`GET api/commissioning`), every time in UTC RFC 3339:
`now`, `locked`, `paired`, `box` {`connected`, `ski`, `brand`, `model`,
`serial`, `ship_id`, `use_cases`}, `heartbeat` {`last`, `ok`}, `use_cases`
[{`kind`, `state`, `since`, `effective_w`, `stored` {`value_w`, `active`,
`until`}, `failsafe_w`, `test_limit_w`}], `failsafe` {`duration_s`,
`written_by_box`}, `verdicts` (≤ 10, newest first), `limitlog` {`ok`,
`error`, `lost`, `since`}, `trace` {`on`, `until`, `source`, `bytes`,
`failing`, `dropped`}, `events`. "Use cases announced by the box" are the
names of `BoxState.UseCases` (`events.go:240-248`): the actor and the
scenarios are not kept there, so the page shows names only. `brand`, `model`,
`serial` and `ship_id` are empty today — defect X1, §11.

## 9. Settled defaults not covered above

- **G20** Both sinks take a clock and an opener (`func(path string) (io.WriteCloser with Sync, error)`); production passes `os.OpenFile`. The tests block and fail through the opener.
- **G21** Shutdown: `Close(ctx)` of both sinks writes what is queued, syncs and returns at the latest when `ctx` ends; a trace `note` `stop` is the last record.
- **G22** `cs/trace` on MQTT and the Home Assistant switch (`hass/discovery.go:379`) now state `Recorder.Enabled()`. Anyone on the broker can switch the trace, as plan §6 has it; the size bound of G15 is what limits the effect.
- **G23** No new configuration key. `TRACE_MAX_SIZE`, `TRACE_MAX_FILES` and `LIMIT_LOG_RETENTION` stay unmapped in the add-on (S13).
- **G24** Tests that install the library logger must not run in parallel and restore `&logging.NoLogging{}` in their cleanup (`SetLogging(nil)` is ignored, `logging/log.go:38-40`).

## 10. Guards

Fixture: the fake box on the pipe link (`internal/coordinator/fakebox_test.go`,
`internal/eebus/rig_test.go`), the SHIP peer (`eebustest/ship.go`) and the new
`ShipBox`; a fake clock; the opener of G20. One bite per row: the production
line to remove or change — the test of that row then fails.

**`internal/limitlog`**

| Test | Stimulus → expected | Bite |
| --- | --- | --- |
| `TestAppend_SurvivesReopen` | three rows, `Close`, `Open`, one row → four data rows, the first three byte-identical | open with `O_TRUNC` instead of `O_APPEND` (plan S10: "truncate on start") |
| `TestOpen_TornTail` | a file ending in half a row → after `Open` and one `Append`: the fragment alone on its line, a `gap` row, the new row with 12 fields | drop the newline repair |
| `TestAppend_NeverBlocks` | an opener whose `Write` blocks for ever; 5000 `Append` calls return within 1 s in total; `Lost() > 0` | write in `Append` instead of queueing |
| `TestWriteError_BacklogAndGap` | `Write` fails with `ENOSPC` for five rows, then works → all five in order and no `gap` row; with 2000 failed rows → 1024 written, then a `gap` row naming 976; health `failing` then `ok` | drop the backlog on error |
| `TestOpen_UnusableDirNeverFails` | `DATA_DIR/limitlog` is a regular file → `Open` returns a log, health `failing`, `Append` returns | return the error from `Open` |
| `TestRetention_Floor` | retention option 1 h, a file one month old → kept | remove the `max(…, 17520 h)` |
| `TestRetention_EndOfMonth` | clock 2029-01-15, retention 17520 h: `limits-2026-12.csv` deleted, `limits-2027-01.csv` kept (its month ends 2027-02-01) | measure from the first day of the file's month |
| `TestRetention_ClockJump` | newest file modified 2026-12, clock 2096 → nothing deleted, one warning | remove the 400-day check |
| `TestRetention_ForeignFiles` | `notes.txt`, `limits-2020-01.csv.bak` in the directory, both old → untouched | match `limits-*` |
| `TestMonthRollover` | rows at 2026-12-31T23:59:59.999Z and 2027-01-01T00:00:00Z, process zone Europe/Berlin → December and January file; each with the header | use the local month, or the wall clock instead of the row time |
| `TestCSV_Header` | the header equals the constant of §3; `testdata/rows.golden` holds one row per kind | swap two columns |
| `TestCSV_Injection` | `reason` = `=cmd\|' /C calc'!A0`, `+1`, `-1`, `@SUM(1)`, a tab first, a value with comma, quote and line break; `box_ski` = `=1` → read back with `encoding/csv`: 12 fields, one line each, the first five begin with `'` | remove `safe()` |
| `TestCSV_Numbers` | `value_w` −4200, `NaN`, `+Inf`, 4200.5 → `-4200`, `NaN`, `Inf`, `4200.5` | format with `%v` |
| `FuzzRow` | any strings and floats → exactly one line, 12 fields on reading back | drop the line-break replacement |
| `TestFileModes` | directory 0700, file 0600 | 0o644 |
| `TestRecent` | 60 appended, disk failing → `Recent(10)` are the newest ten; after reopen on a good disk the tail is preloaded | read `Recent` from the file only |

**`internal/cs`**

| Test | Stimulus → expected | Bite |
| --- | --- | --- |
| `TestJournal_Rules` | one subtest per row of the cause table in §3 (T1, T2 with and without an active limit, T3, T4, T5, T6b, T7, T9, T10, T11, a changed value while limited, a failsafe value changed in `failsafe`, test limit set / cleared / run out) → exactly the expected `Change`s with cause, rule, states, effective before and after | remove the recording call at the end of `evaluate` |
| `TestJournal_T4Time` | heartbeat at t0, first evaluation at t0 + 300 s → `At` = t0 + 120 s | use the evaluation time |
| `TestJournal_T10VersusT11` | limit written inactive → `release`/`T10`; the same limit run out → `expired`/`T11` | set the cause from the target state alone |
| `TestJournal_Bounded` | 10 000 changes, never taken → at most 256 kept, `Dropped` > 0 | remove the bound |
| fuzz target of `internal/cs/fuzz_test.go`, extended | after every step: the journal is a chain (`From`/`Before` of each change equal `To`/`After` of the previous one of that use case) and its end equals `Status` | skip the recording in `ClearTestLimit` |

**`internal/eebus`**

| Test | Stimulus → expected | Bite |
| --- | --- | --- |
| `TestVerdictRecord_SKIAndState` | fake box: a refused and an accepted limit write → both records carry the box's SKI, the state and the limit in force | drop the `SKI` assignment |
| `TestConfigVerdict_Recorded` | the box writes a failsafe limit (accepted) and a duration of 1 h (refused) → records with `Config`, the second with the reason `invalid` (`cs.go:95`) | drop the record in `approveConfigs` |
| `TestLimitChange_AfterItsVerdict` | accepted active limit → the `ack` verdict is delivered before the `limit` change; the change carries the box's SKI | deliver changes before verdicts in `dispatch` |
| `TestLibLog_Shape` | bridge started, `ShipPeer` dials, trace on → at least one `recv` and one `send` record with `ski` = the peer's SKI whose text, through `JsonFromEEBUSJson`, is a JSON object; trace off → no record | match `"Recv"` without the colon |
| `TestLibLog_ShipBoxLinks` | **measured and reported first**: does `ShipBox` reach a SPINE connection without multicast (the bridge's `Box().Connected`) and how long does it take. If not: the next row is not performable — missing: a SPINE peer over SHIP without mDNS — and is run under `EEBUS_TEST_MDNS=1` with `LinkSHIP` (`ship_test.go:21-25`) | — |
| `TestTrace_RecvIsLossless` | `ShipBox` session with heartbeat and one limit write. For every SPINE message the box's writer recorded, in order: the trace has a `recv` record with the box's SKI whose payload, recovered by the steps of §5, is JSON-equal to it; counts match. The same for the bridge's `send` against what the box's reader received | build the text with `fmt.Sprint(args...)` and cut it out again |
| `TestTrace_BytesPerMinute` | the same session, heartbeats only, 20 s of wall time, run only with `EEBUS_TEST_MEASURE=1` (`make test` has a 60 s timeout, `Makefile:100`) → the bytes per minute are logged and written into the docs (§4, "Size") | — (a measurement, not a guard). 2026-12-22, two runs: 16792 and 27869 bytes in 20 s |
| `TestLibLog_ToggleRace` (`-race`) | four goroutines call `Set(on/off)`, four log 10 000 lines each through the installed logger → no race report; every line of the file parses; `n` strictly increasing | replace the `atomic.Bool` by a plain `bool` |
| `TestLibLog_ErrorsReachSlog` | an `Error` line twice within a minute, trace off → one Warn record `eebus.lib`; an `Info` line → one Debug record | drop the forward |

**`internal/trace`**

| Test | Stimulus → expected | Bite |
| --- | --- | --- |
| `TestFormat_Golden` | `testdata/trace.golden.jsonl` — one line per record form of §5, written by the recorder from fixed inputs — equals the file; `Parse` returns the expected records. **This file is the contract S11 reads** | rename a key |
| `FuzzRecordRoundTrip` | any bytes as text, any SKI → written and parsed back: the same bytes; seeds include invalid UTF-8, `\u2028`, `<`, a 100 KiB message | drop the `utf8.ValidString` branch (invalid bytes come back as U+FFFD) |
| `TestRotate` | size bound 1 KiB (byte option for tests), 3 files → never more than 3 renamed files plus the current one; every file starts with a header; no record split; the oldest name is gone | keep `MaxFiles + 1`; or rotate after writing instead of before |
| `TestNeverBlocks` | blocking opener, 100 000 records → the callers return within 1 s; a `gap` record with the count once the opener works | write on the caller's goroutine |
| `TestPIN_Withheld` | `recv` text `{"connectionPinInput":[{"pin":"12345678"}]}` → `redacted: "pin"`, the file does not contain `12345678`; a `data` message with the word inside a string value → kept byte-exact; unparsable text with the word → withheld | remove check (a); for the second half: decide by substring alone |
| `TestSecret_Withheld` | the pairing secret in lower hex in a `log` line, in upper hex in a `recv` text → absent from the file; the `recv` flagged `redacted: "secret"` | remove check (b) |
| `TestWireTextNotPatternRedacted` | a datagram containing `"token":"abc123456"` → kept byte-exact | run `Redactor.Text` over wire text |
| `TestState` | per F2: `Set(true,"web")` → state file; a new recorder on the directory → on, with a header and a `note`; clock past `until` → off, `note` with source `timer`; with `TRACE_ENABLE` → on, no `until` | skip reading the state file |
| `TestFileModes` | 0700 / 0600 | 0o644 |

**`internal/coordinator`**

| Test | Stimulus → expected | Bite |
| --- | --- | --- |
| `TestLimitLog_EndToEnd` | fake box, fake clock: start, heartbeat, limit 4200 W for 60 s, expiry, a negative limit, heartbeat stop + 120 s → the rows equal `testdata/limitlog.golden` (kinds `init`, `init`, `ack`, `limit`, `expired`, `nack`, `failsafe`, …), `box_ski` set, `basis` `mqtt` on the `ack` | drop `Append` in `onVerdict` |
| `TestSlowDiskDoesNotDelayTheBox` | both sinks on a blocking opener, trace on → a limit write is acknowledged within 1 s and `lpc/effective_limit` is published | make either sink synchronous |
| `TestCommands` (extended, `coordinator_test.go:233`) | `set/<own>/cs/trace` `true` → the recorder is on and `cs/trace` is `true`; `false` → off | store the flag without calling `Set` |
| `TestTopicGolden` | per F4 | per F4 |

**`internal/web`, `internal/diag`, `cmd/eebus2mqtt`**

| Test | Stimulus → expected | Bite |
| --- | --- | --- |
| `TestMutatingRoutesAreSameOrigin`, `TestCredentialRoutesNeedAuth` (`web_test.go:229`, `:245`) | `postRoutes` gains `/api/commissioning/trace`; the credential list gains the three downloads → the existing assertions hold for them | register the trace route without `SameOrigin`; a download without `credential` |
| `TestCommissioningView` | fake source and log → every field of §8; twelve verdicts in the log → ten, newest first; from the LAN without auth: `locked`, no `events` | return `Recent` unfiltered |
| `TestLimitLogDownloadMatchesLog` | two month files and one queued row → body = header + both files' data lines, the queued row included | skip the flush; or re-encode the rows |
| `TestDownloadsRenewTheDeadline` | a `ResponseWriter` that records `SetWriteDeadline`; a 3 MiB trace → at least three calls with increasing times | set it once |
| `TestDownloadHeaders` | the three downloads → content type, `attachment`, `no-store` | drop `no-store` |
| `TestTraceDownload_CompleteLines` | a file whose last line is still being written → the body ends in `\n` after the last complete record | copy to end of file |
| `TestPagesHaveNoInlineScript` (`:529`), `TestTranslations` (`:593`) | extended to `commissioning.html`; every `data-i18n` key of the page is in both bundles | add an inline handler; remove a key |
| `TestSecretStaysOnThePairingPage` (`:300`) | the path list gains `/api/commissioning` and every member of `report.zip` | put `Deps.Secret()` into the view |
| `diag.TestReport_NoSecret` | sentinels as `MQTT_PASSWORD`, `WEB_PASSWORD`, the pairing secret, a generated key; a log record `password=<sentinel>`; a trace with a PIN message; `DATA_DIR` holding `key.pem`, `key.pem.bak-…`, `trust.json` → no member contains a sentinel, the secret in either hex case, `PRIVATE KEY`, or the first 40 characters of the key's base64 body. Positive control: the same scan over the raw inputs finds each one | remove `MQTT_PASSWORD` from the class table |
| `diag.TestConfigKeysClassified` | every `yaml` tag of `config.Config` is in the table, and the table has no key that is not a tag | delete one row |
| `diag.TestReport_Members` | two renamed trace files and a current one → `trace.jsonl` is the current one; no trace → no member and `report.json` says so | take the oldest file |
| `main.TestLoggerRedacts` | a record with the MQTT password as an attribute value and inside a message → the console output and `Capture.Records` do not contain it | skip `AddSecret` |

## 11. Findings in existing code; not performable

**X1 — the box's identity is never filled (defect, read from source, not
run).** `BoxState.Brand`, `Model`, `Serial` and `ShipID` (`internal/eebus/source.go:18-21`)
have no writer: the only assignment to `c.box` is `updateBox`, which sets
`Connected`, `SKI` and `UseCases` (`events.go:236-257`; `grep "c\.box\b" internal/eebus`).
Their readers publish nothing for an empty string (`coordinator/publish.go:57-70`),
so `…/status/<box>/device/brand`, `model`, `serial`, `ship_id` never appear,
the box's Home Assistant device is named by its fallback
(`hass/discovery.go:223-233`), and the dashboard tile shows the SKI
(`web/adapter.go:172`). The tests that show these values inject a filled
`BoxState` into a fake source (`coordinator/coordinator_test.go:110`,
`grid_test.go:53`). To reproduce: in the fake-box rig of
`coordinator/fakebox_test.go`, after the link is up, assert
`Controller.Box().Brand != ""` — expected to fail. Not part of S10; the
commissioning page shows the same empty fields until it is fixed.

**X2 — disk work on the library's goroutines (inferred, not reproduced).**
`takeOverFailsafe` saves `failsafe.json` with an fsync
(`eebus/failsafe.go:59-63`; `failsafe/store.go:138-164`) inside `onEvent`, on
the library's event goroutine; and through `clampDuration` it runs on the
**approval path**, before the answer goes out (`events.go:177-183`;
`failsafe.go:72-82`) — only for a duration write above 24 h. A stalled
`DATA_DIR` would delay that answer towards the 10 s after which the library
answers by itself (`notes/lpc-lpp-facts.md:99`). Reproduction is not
performable — missing: a seam; `ControllerOptions.Store` is the concrete
`*failsafe.Store` (`controller.go:33`). S10's sinks do not add to this (G7,
G11); fixing it is outside S10.

**X3 — `cs/trace` reports `true` while nothing is recorded** (`command.go:61-63`):
known, marked TODO, closed by this slice.

Library oddities that only matter for reading a trace: G12, last sentence.

Not performable:

1. Trace volume against a real box — missing: its message cadence (§4).
2. Whether a box sends a PIN message or announces a PIN state — missing: a
   box. The SHIP specification's PIN rules were not read in this session.
3. The SHIP type byte of a traced message — missing: `msg[0]` (§5).
4. The legal source of the two-year retention and which columns a grid
   operator expects — facts U8; missing: the legal text. The columns of §3
   are ours.
5. That `debug.ReadBuildInfo` carries the three library versions, also in a
   test binary — unverified; the header omits `libs` when it does not.
6. That a second `SetWriteDeadline` inside a handler extends go-bridgeui's —
   inferred from `net/http`; not run (G17).
7. `ShipBox` — inferred from two call sites, not run; measured first (§10).
8. What go-mqtt and go-hamqtt write to the daemon's log — not read; the
   redactor's value scrub is the defence, not a reading of their lines.

## 12. Against the plan, and open owner decisions

- **P1** §9 lists the kinds `limit`, `release`, `expired`, `failsafe`, `init`, `test`, `nack`. "Per verdict" and R2 (a) need `ack`; configuration writes get `config_ack`/`config_nack`; lost rows need `gap`.
- **P2** §8 (d) takes the first replay recordings from fake-box runs. A pipe-linked run records no message (§5 item 4).
- **P3** §9 "live event log": no stream is possible on a bridge's own route; it is a 3 s poll (G19).
- **P4** §3 names `internal/state` and draws the limit log behind the coordinator's store; the tree has no such package, and a store read cannot give one row per change (G1).
- **P5** §7 `TRACE_MAX_SIZE` "MB" is read as MiB; the total on disk is six files, not five (G15).
- **P6** §9 puts the last trace file into the report; with it the report carries the household's grid values and every EEBus neighbour's identifiers (§6). F1, F3, F5.
- **P7** §13 "evcc's own limitation-log CSV columns" is resolved (§1, last row). evcc keeps its own session log with `hems: type: custom` as well, so the owner will have two logs of different shape.

Owner decisions:

- **F1 Who may fetch the limitation log, the trace and the report, read the
  event log and switch the trace, when `WEB_USER` is not set.** (a) only this
  host and Home Assistant Ingress, as the pairing secrets (S8 D4) —
  **recommended**: the trace holds the household's grid values and the
  neighbours' device identifiers, and the dashboard's default bind is
  loopback anyway (`config/defaults.go:38-39`); (b) everyone who reaches the
  page, as the dashboard's status; (c) never without `WEB_USER`, not even
  from Ingress.
- **F2 How long a trace switched on at run time stays on.** (a) until it is
  switched off or the daemon restarts; after a restart `TRACE_ENABLE`
  decides; (b) the state is kept in `DATA_DIR` and survives a restart, and
  the trace switches itself off 24 h after it was switched on —
  **recommended**: a restart in the middle of commissioning day must not
  silently end the recording, and a forgotten trace must not write to the SD
  card for months; (c) kept across restarts, no timer.
- **F3 What the trace keeps.** (a) everything the libraries log —
  **recommended**: on the one on-site attempt the mDNS lines are what shows
  why a box is not found (plan §11 item 10); (b) everything except the mDNS
  lines about devices that are not trusted; (c) only messages from and to
  trusted boxes and the SHIP state lines.
- **F4 Where a failing limitation log is shown.** (a) commissioning page and
  dashboard only; (b) additionally a topic `…/status/<own>/cs/limit_log_ok`
  with a diagnostic problem entity in Home Assistant — **recommended**: the
  log is the two-year evidence, and a full disk would otherwise go unnoticed
  until someone opens the page. It adds one key to the topic and discovery
  goldens.
- **F5 Form of the diagnostic report.** (a) one zip from the commissioning
  page, built on request, nothing stored, identifiers in clear —
  **recommended** for this slice; (b) additionally the family's report store
  and diagnostics page (`go-bridgeui: Options.Reports`, as go-keba2mqtt),
  with start-up and connection reports and the public variant that hashes
  identifiers — a slice of its own; (c) the zip with identifiers hashed. Not
  recommended now: a trace with hashed SKIs cannot be replayed.
- **F6 Dialect of the CSV download.** (a) comma, decimal point, UTF-8
  without BOM, UTC times — the bytes of the stored files —
  **recommended**: the download is the evidence, unchanged; (b) the same
  with a BOM, as evcc's export (`util/export/csv/csv.go:40-46`), so Excel
  detects UTF-8; the body then differs from the files by three bytes; (c) a
  second download for German Excel (semicolon, decimal comma, local time).

**Owner, 2026-12-22:** F1 (a), F2 (b), F3 (a), F4 (b), F6 (a). F5 (b): the
zip on request in this slice; the family's report store and diagnostics page
follow as a slice of their own (S10b). X1 is fixed in this slice.

**S10b as built:** start and connection reports only; no device profile, no
recording, no `maintenance/report` topic. go-bridgeui registers its report
routes without F1's guard, so `internal/web/reports.go` puts a second
go-bridgeui server with the store behind it. The store opens after the
configuration is read, because `DATA_DIR` is part of it.
