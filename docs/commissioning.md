# Commissioning and the limitation log

The web page has a commissioning page (`/commissioning.html`, linked from the
dashboard). It shows both use cases with the limit in force, the box and its
connection, the heartbeat, the failsafe values and where they come from,
and the last ten answers to the box.

The event log, the trace switch, the downloads, the return to the configured
failsafe values and the test limit on the dashboard need `WEB_USER` and
`WEB_PASSWORD`, or access through Home Assistant Ingress, or on the computer
itself by `localhost` or a loopback address. With a reverse proxy on the same
computer, set both keys: without them, what it passes on is locked. Only a proxy
that names `localhost` as the host and adds no header of its own looks to the
program like you, so do not leave the keys out there.

## Failsafe values

A failsafe value the box wrote wins over the configured one, also after a
restart. While there is one, the page offers "Use the configured failsafe
values": it returns both limits and the duration to the configured ones, at once
and also towards the box. It is meant for a replaced control box and for values
kept from version 0.1.7 and earlier, which marked all three as written by the
box. If the box set its values on purpose, ask your grid operator or energy
supplier first: changing them may breach your agreement. The details are in
[state-machine.md](state-machine.md#returning-to-the-configured-failsafe-values).

If the failsafe values in force can't be saved, the page says so until it
succeeds. That holds for values the box writes as well.

## Limitation log

The bridge writes one row for every change of the limit in force and for
every answer to a write of the control box. The files are
`<DATA_DIR>/limitlog/limits-YYYY-MM.csv`, one per month (UTC); the page
downloads them as one CSV file. No row is ever changed. A file is deleted
once its month is older than `LIMIT_LOG_RETENTION` (default 3 years, at
least 2).

| Column | Meaning |
| --- | --- |
| `time` | UTC |
| `use_case` | `lpc` (consumption) or `lpp` (feed-in) |
| `kind` | a change: `init`, `limit`, `release`, `expired`, `failsafe`, `test`; an answer: `ack`, `nack`, `config_ack`, `config_nack` (failsafe values); `config_reset`: the failsafe values were returned to the configured ones on the page; `gap`: rows that could not be written |
| `value_w`, `active`, `duration_s` | the limit the box wrote; feed-in as positive watts. With `config_reset` the configured failsafe limit and duration |
| `state_before`, `state_after` | the state of the use case |
| `effective_w` | the limit in force afterwards, empty for none |
| `box_ski` | the control box; empty with `config_reset` |
| `reason` | why a write was refused, or the rule that made the change ([state-machine.md](state-machine.md)); `user` with `config_reset` |
| `basis` | `mqtt`: the limit was accepted because it is published on MQTT; a lost connection the bridge had not noticed yet, which can take about a minute, does not show. `mqtt_unreachable`: the MQTT broker was not connected; the limit is in force in the bridge and is published as soon as the broker is back. The log does not show that a device obeyed a limit |

Neither the web page nor the log waits for the MQTT broker. If the log cannot be written, limiting goes on. The dashboard and the page
show the error, and `cs/limit_log_ok` goes to `false` on MQTT and in Home
Assistant.

## Trace

The trace records everything the eeBUS libraries log, including every SHIP
message, in `<DATA_DIR>/trace/trace.jsonl`. Switch it on the page or with the
MQTT command `cs/trace`; it switches itself off after 24 hours.
`TRACE_ENABLE: true` keeps it on from the start. Pairing secrets and PINs are
withheld.

A file ends at `TRACE_MAX_SIZE` (50 MB); `TRACE_MAX_FILES` (5) older ones are
kept. A session with nothing but heartbeats between the bridge and our own
test box wrote 50 to 84 kB per minute, with both ends logging into one file
(two runs of 20 seconds on 2026-12-22). What a real box causes has not been
measured.

## Report

"Download the report" gives a ZIP file with the state, the configuration
without secrets, the latest log rows and the last trace file. It contains no
passwords and no keys, but it does contain SKIs, serial numbers, network
addresses and grid values of your home. Read it before you pass it on.

## Stored reports

The dashboard's **Diagnostics** section lists reports the bridge writes by
itself, each with a diagnosis and what to try:

- one for every start: identity, eeBUS service and the first connection to the
  MQTT broker;
- one when the control box is first connected and sends its heartbeat;
- one per outage, when a trusted box has been disconnected, or connected
  without a heartbeat, for 120 seconds.

A configuration that cannot be read leaves no report, only a line in the log.
The newest 20 of each kind are kept in `<DATA_DIR>/diagreports`. The section is
hidden without `WEB_USER` and `WEB_PASSWORD`, unless you open the page on the
host itself or through Home Assistant Ingress.

Each report has two forms, both without passwords and keys. The full one is for
you. The public one, which "Open issue" uses, replaces SKIs, SHIP ids, serial
numbers, addresses, host and user names and your own topic names by hashes.
Power values and limits stay readable. Look through it before you publish it.
