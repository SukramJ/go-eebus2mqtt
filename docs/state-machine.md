# The state machine

`internal/cs` decides which limit is in force. It holds one state per use case,
LPC (consumption) and LPP (feed-in), and one heartbeat for both. It has no
clock and no I/O: every input carries its time, and the caller wakes the
machine at the next deadline it names.

The rules follow evcc's `hems/eebus` at `f8b532c8a` unless a row says
otherwise. [notes/lpc-lpp-facts.md](../notes/lpc-lpp-facts.md) §5 holds evcc's
source lines and our reading of the EEBus specifications for each of them. The
specifications are © EEBus Initiative e.V. and not part of this repository; a
requirement or test id in a row is where to look there.

## States

| State | Limit in force |
| --- | --- |
| `init` | the failsafe limit |
| `limited` | the box's limit |
| `unlimited_controlled` | none |
| `failsafe` | the failsafe limit |
| `unlimited_autonomous` | none |

A test limit applies in every state, but only while it is stricter than what is
in force. Without a configured failsafe feed-in limit it is
`PRODUCTION_NOMINAL_MAX`; without that too, `init` and `failsafe` limit no
feed-in.

## Transitions

A change of state carries the name of its row in the column `reason` of the
[limitation log](commissioning.md). A change of the limit without a change of
state carries `value`, `failsafe-value` or `test` there, a refused write the reason
for the refusal, and the return to the configured failsafe values `user`.

| Row | From | Condition | To | Also |
| --- | --- | --- | --- | --- |
| T1 | — | start of the process | `init` | |
| T2 | `init`, `failsafe` | a heartbeat, and after it a limit of this use case | `limited` or `unlimited_controlled` | the received limit applies |
| T3 | `init` | 120 s without T2 | `unlimited_autonomous` | the stored limit is stated deactivated |
| T4 | `limited`, `unlimited_controlled` | no heartbeat for 120 s | `failsafe` | the stored limit is stated deactivated |
| T5 | `failsafe` | the heartbeat is back for 120 s, no limit came | `unlimited_autonomous` | the failsafe duration minimum does not hold this up ([LPC-921] permits it) |
| T6 | `failsafe` | the heartbeat is missing | stays | no upper bound |
| T6b | `failsafe` | only with `FAILSAFE_EXIT_AFTER_DURATION`: the failsafe duration minimum is over, the heartbeat still missing | `unlimited_autonomous` | not in evcc; [LPC-922] permits it |
| T6c | `failsafe` | the failsafe duration minimum is not over, the heartbeat missing | stays | with either setting |
| T7 | `unlimited_autonomous` | a heartbeat, and after it a limit of this use case | `limited` or `unlimited_controlled` | |
| T8 | `unlimited_autonomous` | the heartbeat is missing | stays | |
| T9 | `unlimited_controlled` | the stored limit is active | `limited` | |
| T10 | `limited` | the stored limit is inactive | `unlimited_controlled` | |
| T11 | `limited` | the duration of the limit is over | `unlimited_controlled` | every received limit restarts the duration; the limit is stated deactivated |

Losing or regaining the connection is no input. Only a start of the process
leads to `init`.

## Answers to the box

| Write | Answer |
| --- | --- |
| a limit below 0 (feed-in: above 0 on the wire), NaN or infinite | refused; if it would have been evaluated it counts as a received limit for T2 and T7 |
| an active feed-in limit while `PRODUCTION_NOMINAL_MAX` is 0 | refused; counts like the row above |
| a limit write in a form the bridge does not follow, see [below](#the-form-of-a-limit-write) | refused with error 7 or 8; does not count as a received limit |
| a limit in `limited` or `unlimited_controlled` | accepted |
| a limit in another state, at most 65 s after a heartbeat | accepted |
| a limit in another state otherwise | refused: no preceding heartbeat |
| an active limit with a duration of 0, or an end that has passed | accepted, stored as deactivated |
| an active limit whose end can't be read | accepted and in force without an expiry, until the box changes it or its heartbeat stops |
| an active limit with a start time | accepted and in force at once; the start is not looked at |
| failsafe values from a device that does not set the limits, see [below](#whose-failsafe-values-count) | refused |
| a write of failsafe values in a form the bridge does not follow, see [below](#the-form-of-a-write-of-failsafe-values) | refused with error 7 |
| failsafe values without a heartbeat, or while the use case is not in `limited` or `unlimited_controlled` | refused |
| a failsafe limit below 0, or a failsafe value that can't be read | refused |
| a failsafe duration minimum outside 2 h … 24 h | refused; above 24 h the bridge sets its own value to 24 h, except for a duration too long to be read (over 292 years): that is refused only |
| other failsafe values | accepted and stored for the next start |

A refused write never changes the stored limit. A write that carries both limits
gets one answer: if one of them is refused, the other one is refused with it and
does not count as a received limit.

Before it refuses a write for a missing heartbeat, a missing limit or, for
failsafe values, a missing binding to the limits, the bridge waits up to 200 ms
for one: the library reports every message on a goroutine of
its own, so a write can overtake the heartbeat the box sent before it.

## The form of a limit write

Every entry carries its `limitId`. A selector, if there is one, names the same
limit, and the entry is then the only one; SPINE wants no selector there, the
bridge tolerates it. A delete filter deletes the end of the period, or the whole
period, of limits the write has an entry for.

| Refused with | Write |
| --- | --- |
| error 8: a form SPINE knows and the bridge does not support | one entry without `limitId` in a partial write, for the selected limit or for all; a delete filter without entries; a delete filter that reaches a limit without an entry, or deletes the start only |
| error 7: contradicts itself, lacks something required, or asks for what the use case does not allow | entries with and without `limitId`, or several without; one limit twice; a selector that is empty or names another limit than the entry; an unknown limit; a whole write without `limitId` or without `isLimitActive`; a partial write without entries; a delete filter for anything but the period |

The box gets one answer. It is logged as `nack` for the use cases the write
names, for both when it names none.

A whole write, one without a filter, replaces the stored list. What it leaves
out the bridge puts back as soon as the write is stored, before it takes another
one: the entry of the other limit, as it was, with its value, state and end, and
`isLimitChangeable`, which is the server's to state (LPC TS V1.0.0 §3.1.3.5,
§3.2.1.3.1.1, §3.2.2.2.2.2 Table 23; the same in LPP TS). A `false` there counts as left out, as in a
partial write. The other limit stays in force and does not count as received. A
box that has subscribed gets two notifies, the second one with the complete
list. The failsafe values and `isValueChangeable` are treated the same.

`ack` is logged when the library has stored the write. If it has not done so
within 2 s after the bridge approved it, for example because the connection
ended, the bridge denies the write, with error 7 if the library has not answered
yet, and logs `nack` (`not stored`). Only when the bridge did not get the raw
message in time is `ack` logged without this check.

## The form of a write of failsafe values

Every entry carries a `keyId` of its own. A selector, if there is one, names the
same key, and the entry is then the only one. Refused are a value given twice, a
selector that is empty or names another key than the entry, an entry without
`keyId`, a write without entries, and every delete filter: a written value
replaces the stored one without it.

In a partial write without a selector, a number without a scale has the scale of
the stored value; the limitation log states the value that results.

The box gets one answer, error 7. It is logged as `config_nack` for the use cases
the write names, for both when it names none.

## Whose heartbeat counts

Only that of the box that holds the binding to the limits, also after it has
disconnected, until another box binds. Another trusted device can't hold off the
failsafe. The specification speaks of the Energy Guard's heartbeat ([LPC-031],
[LPC-911], [LPC-912]); that the binding tells which device this is, is our
reading (LPC TS V1.0.0 §3.4.1.1, LPC IG V1.1.0 §3.5 and §3.8, for a lost
connection §2.17). Before the first binding since the start of the process every
box counts, because a box may send its heartbeat first.

When a box takes the place of another one, the heartbeat it sent before its
binding does not count. The 120 s since the last heartbeat of the old box can
then run out before the next one of the new box, up to 60 s later. If the new
box has written a limit in the meantime, it holds an acknowledgement for it, but
the bridge goes to `failsafe` and follows the box only when it writes again after
a heartbeat; without that write T5 applies.

## Whose failsafe values count

Those of the box whose heartbeat counts: the one that holds the binding to the
limits, or, while no device holds it, the one that held it last. Limits and
failsafe values are two features with a binding each, so another trusted device
can hold the binding to the failsafe values (LPC IG V1.1.0 §3.5 describes the
case). Its writes are refused, logged with its SKI, and change nothing. While it
stays connected with that binding, the box itself can't write failsafe values,
as the library gives one binding per feature.

The order in which a box sets its bindings up does not matter, nor does a write
before the binding to the limits is back after a reconnect. A box that takes the
place of another one has to be bound to the limits before its failsafe values
count. The limits of consumption and feed-in are one feature, so one box holds
both. Before the first binding since the start of the process no failsafe value
is taken from any device, because no limit has been received.

## The period of a limit

The use case knows no start, and the duration of a limit runs from receipt (LPC
TS V1.0.0 §2.6.1.1). The bridge therefore follows an active limit at once, also
when it comes with a start time a little in the future because the clocks
differ. The end has to be a relative time (LPC TS §3.1.8.2). The bridge also
reads an absolute one; how long that limit holds then depends on both clocks.

An active limit whose end can't be read is followed without an expiry. The
specification can be read the other way: LPC IG V1.1.0 §2.16 has a write with an
error refused. A limit refused in `init` ([LPC-902]) or `failsafe` ([LPC-918])
leads to no limit at all, though LPC TS §3.4.1.4 ties leaving `failsafe` to a
valid write. To follow the limit is a choice of this project: it is the safe
side for the grid.

## Where a failsafe value comes from

Each of the three failsafe values is the configured one until the box writes it.
A value counts as written by the box when a stored write carried it, also when it
equals the configured one, and when the bridge set the duration to 24 h because
the box asked for more. What a write leaves out, or a write that is refused or
not stored, changes nothing. Written values are kept in `failsafe.json` in
`DATA_DIR`; the commissioning page shows where each value comes from.

Up to version 0.1.7 one accepted write marked all three values as written by the
box. The file does not tell which ones the box really wrote, so the bridge keeps
them all, and a change of the configured value has no effect on them. To return
to the configured values, use the button on the commissioning page, see
[below](#returning-to-the-configured-failsafe-values). It returns all three. To
return a single one, stop the bridge, delete the line of that value in
`failsafe.json` and start it again. If the file cannot be read afterwards, the
bridge does not start and names the file in its log; delete it then. Do not
delete anything else in `DATA_DIR`: it holds the certificate the box knows the
bridge by.

## Returning to the configured failsafe values

"Use the configured failsafe values" on the
[commissioning page](commissioning.md#failsafe-values) returns all three values,
also the ones the box did write. It is meant for a replaced box and for values
kept from version 0.1.7 and earlier.

- They are in force at once, without a restart. In `init` and `failsafe` the
  limit in force becomes the configured one, higher or lower; the state and the
  time it began stay. In the other states the limit in force does not change.
- With `FAILSAFE_EXIT_AFTER_DURATION`, a `failsafe` without a heartbeat ends at
  once when it has already lasted longer than the configured duration (T6b).
- The box reads the configured values from then on, and gets a notify if it has
  subscribed. It can write its own again, under the rules
  [above](#answers-to-the-box). Without any feed-in value, neither
  `FAILSAFE_PRODUCTION_ACTIVE_POWER_LIMIT` nor `PRODUCTION_NOMINAL_MAX`, it reads
  0 W and the bridge limits no feed-in, as after a start.
- A value the box writes at the same moment is kept: if the box has written one
  since the page last showed the values, nothing is changed and the page says so.
- If the file can't be written, the configured values are in force all the same.
  The page says that they are not saved, and the bridge tries again every 30 s;
  a restart before that brings the earlier values back.
- The limitation log gets a row `config_reset` for each use case, the log of the
  program a line with the values before and after.

The specification advises against it: once the Energy Guard has changed a value,
a user interface should no longer offer it for change, or should at least make
clear that a change may breach the agreement with the energy supplier (LPC TS
V1.0.0 §2.6.2.1, the same in LPP TS; our reading). The bridge takes the second
way: the page says so beside the button and again before it acts.

## Where the bridge differs

- **65 s instead of 60 s.** The specification evaluates a limit up to 60 s
  after a heartbeat. The bridge keeps evcc's 65 s: a box that writes at the end
  of its 60 s must not be turned away because the two arrive on different
  paths.
- **No limit is `0`, not the contractual maximum.** evcc would treat a
  published maximum as a limit that never ends.
- **Failsafe values the box wrote survive a restart** and win over the
  configured ones. evcc keeps them in memory only. See
  [above](#where-a-failsafe-value-comes-from).
- **Timer rules fire at their deadline.** evcc evaluates them on a loop of
  10 s, so T4 can come up to 10 s late there.
- **`CONTRACTUAL_CONSUMPTION_NOMINAL_MAX` is required** and always stated to
  the box. evcc states it only when it is configured.
- **A feed-in limit without `PRODUCTION_NOMINAL_MAX` is refused**, as in evcc,
  although the specification does not name this reason: the bridge could not
  give evcc a share of an unknown power.
