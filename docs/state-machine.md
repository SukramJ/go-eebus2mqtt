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
state carries `value`, `failsafe-value` or `test` there, and a refused write
the reason for the refusal.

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
| failsafe values without a heartbeat, or while the use case is not in `limited` or `unlimited_controlled` | refused |
| a failsafe limit below 0, or a failsafe value that can't be read | refused |
| a failsafe duration minimum outside 2 h … 24 h | refused; above 24 h the bridge sets its own value to 24 h |
| other failsafe values | accepted and stored for the next start |

A refused write never changes the stored limit.

Before it refuses a write for a missing heartbeat or a missing limit, the bridge
waits up to 200 ms for one: the library reports every message on a goroutine of
its own, so a write can overtake the heartbeat the box sent before it.

## The form of a limit write

Every entry carries its `limitId`. A selector, if there is one, names the same
limit, and the entry is then the only one; SPINE wants no selector there, the
bridge tolerates it. A delete filter deletes the end of the period, or the whole
period, of limits the write has an entry for.

| Refused with | Write |
| --- | --- |
| error 8: a form SPINE knows and the bridge does not support | one entry without `limitId` in a partial write, for the selected limit or for all; a delete filter without entries; a delete filter that reaches a limit without an entry, or deletes the start only |
| error 7: contradicts itself or lacks something required | entries with and without `limitId`, or several without; one limit twice; a selector that is empty or names another limit than the entry; an unknown limit; a whole write without `limitId` or without `isLimitActive`; a partial write without entries; a delete filter for anything but the period |

The box gets one answer. It is logged as `nack` for the use cases the write
names, for both when it names none.

## Whose heartbeat counts

Only that of the box that holds the binding to the limits, also after it has
disconnected, until another box binds ([LPC-031], [LPC-911], [LPC-912]). Another
trusted device can't hold off the failsafe. Before the first binding since the
start of the process every box counts, because a box may send its heartbeat
first. A box that takes the place of another one can write after the next
heartbeat it sends, at most 60 s later.

## The period of a limit

The use case gives a limit a duration that runs from receipt ([LPC-004]) and no
start. The bridge therefore follows an active limit at once, also when it comes
with a start time a little in the future because the clocks differ. When the end
can't be read, refusing would be worse than following: in `init` and `failsafe`
a refused limit ends the failsafe limit (T2, [LPC-918]), and the specification
names the few reasons to refuse one, an unreadable end not among them (LPC TS
V1.0.0 §2.2, our reading).

## Where the bridge differs

- **65 s instead of 60 s.** The specification evaluates a limit up to 60 s
  after a heartbeat. The bridge keeps evcc's 65 s: a box that writes at the end
  of its 60 s must not be turned away because the two arrive on different
  paths.
- **No limit is `0`, not the contractual maximum.** evcc would treat a
  published maximum as a limit that never ends.
- **Failsafe values the box wrote survive a restart** and win over the
  configured ones. evcc keeps them in memory only.
- **Timer rules fire at their deadline.** evcc evaluates them on a loop of
  10 s, so T4 can come up to 10 s late there.
- **`CONTRACTUAL_CONSUMPTION_NOMINAL_MAX` is required** and always stated to
  the box. evcc states it only when it is configured.
- **A feed-in limit without `PRODUCTION_NOMINAL_MAX` is refused**, as in evcc,
  although the specification does not name this reason: the bridge could not
  give evcc a share of an unknown power.
