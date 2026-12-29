# Rehearsal protocol (S14)

A dry run on Home Assistant OS with the simulated control box
([docs/rehearsal.md](../docs/rehearsal.md)) on a second machine in the same
network segment. A row is filled only from what was seen; an empty result
means not run. No addresses, SKIs or host names of the home in this file.

- Round 1: a test Home Assistant without evcc, `ship_port` 4712.
- Round 2: the owner's Home Assistant with evcc 0.321.1, `ship_port` 4713.
  Port 4712 is taken there, and evcc announces an eeBUS device of its own.

## Preparation (2026-12-29)

| Check | Result |
| --- | --- |
| Both simulator images build on the second machine | yes; Docker as a snap cannot read a build context in `/tmp`, one in the home directory works |
| The simulator listens on 4712, 7080 and 7081 with `--network host` | yes |
| Its mDNS announcement is answered on its own host | yes |
| It is reachable from another subnet | yes, TCP 4712 and 7080, and its page |
| It sees an eeBUS device on another machine by mDNS | yes, the evcc of round 2 |

## Runs

| # | Do | Expect | Round 1 | Round 2 |
| --- | --- | --- | --- | --- |
| 1 | Start the add-on | runs; the pairing page shows the SKI | ok after the required limits were set, see findings | runs on 4713 next to evcc on 4712 (log) |
| 2 | Restart it | the same SKI | ok (owner) | the same SKI (add-on log) |
| 3 | Choose the bridge on the simulator's page, accept on the pairing page | connected, heartbeat, both use cases | ok (owner); heartbeats of both use cases every 2 s in the simulator log | ok; the simulator sees the evcc and both bridges, only this bridge was chosen; failsafe limits read as configured |
| 4 | Consumption limit 3000 W, active | `limited`, 3000 W; round 2: evcc follows | accepted, 3000 W active read back by the simulator; values shown (owner) | accepted, `limited`, 3000 W; with `hems: type: custom` evcc shows `dimmed`, 3000 W within its interval |
| 5 | Release it | no limit | accepted, 0 W inactive read back by the simulator | released; evcc unlimited again |
| 6 | Production limit -4000 W, active, then release | accepted, then no limit | second attempt: -4000 W active and the release accepted and read back by the simulator; values shown (owner) | 4000 W accepted, released; with evcc 4940 W: `curtailed` 50 %, then 100 % again |
| 7 | Stop the simulator | `failsafe` 120 s after the last heartbeat | `failsafe` with 6000 W. Second outage: simulator stopped 10:36:37, `failsafe` logged 10:38:36.8 for both use cases | simulator stopped 12:24:40, `failsafe` logged 12:26:32 for both use cases, with the configured limits; second outage with evcc: `dimmed`, 4200 W, feed-in 100 % |
| 8 | Start it again, set a limit | connects without pairing, `limited` | connected 3 s after the start without pairing; 3000 W accepted; values shown (owner) | connected 3 s after the start without pairing; 3500 W accepted, then released |
| 9 | Restart the add-on, set the limit again | failsafe limit, then `limited` | connected again 5 s after the restart began, `init` with 6000 W; 36 s later 3500 W, `limited` | connected again 5 s after the disconnect; evcc 4200 W, then 3500 W on the limit, then released |
| 10 | Download the report, the limitation log and the trace | the log holds every step above | log complete, every step above in it; report served (ZIP); trace switched on for a reconnect and two limits: 175 lines, all valid JSON | the limitation log holds steps 4 to 8; report served (ZIP); trace not run |
| 11 | Remove the simulator on the pairing page, stop it, reset failsafe values it wrote | no trusted box left | removed: disconnected at once, its next attempt appeared as a pairing request only; it had written no failsafe values | removed: disconnected at once, next attempt only a pairing request; simulator stopped, bridge restarted: evcc released within 130 s without a box |

## More cases of round 1

| Do | Result |
| --- | --- |
| Feed-in limit of 3000 W for 20 s | `limited`, ended by itself after 20.0 s (`expired`) |
| Consumption limit -100 W; feed-in limit +500 W on the wire | both refused, "invalid limit"; the limit in force stayed |
| No limit for 120 s after a restart, and after the heartbeat came back | `unlimited_autonomous` after 120 s |
| MQTT integration of Home Assistant switched on later | both devices and all entities appear; the values equal those of the bridge and the simulator |

## Round 1 again with 0.1.2

| Check | Result |
| --- | --- |
| Connection after the update | the simulator connects without pairing |
| Failsafe feed-in limit, option left empty | the simulator and the dashboard read 10000 W, the configured `production_nominal_max` |
| Configuration page | German names with units and descriptions |
| Logo on the add-on's page | shown |
| Dashboard left open during a restart of the add-on | "Keine Verbindung" while it is away, connected again within 15 s with the new state `init` |

## More cases of round 2

| Do | Result |
| --- | --- |
| Feed-in limit of 3000 W for 15 s | `limited`, ended by itself after 15.0 s (`expired`) |
| Release sent 6 s after the reconnect | refused, "no preceding heartbeat"; accepted when repeated, evcc unlimited again |
| HEMS section of `docs/evcc.md` entered in evcc's web page ("Externe Begrenzung", custom integration) | evcc's check passes; it needs a restart |
| Grid meter served to the box | both energy counters at the simulator equal those of evcc |

## Findings

- Round 1, first start: the add-on ended at once, because the two required
  limits were missing (log). The configuration page showed raw option keys and
  no unit, so it was unclear what to enter. `addon/translations/{en,de}.yaml`
  now label every option, with the unit in the name.
- Round 1, step 6: the first attempt left no production limit in the simulator's
  log, so nothing was sent; the second one passed.
- Without `failsafe_production_active_power_limit` the box reads 0 W, although
  the bridge applied no feed-in limit in failsafe. Since 0.1.2 both are
  `PRODUCTION_NOMINAL_MAX` (`lpc-lpp-facts.md` §3).
- The dashboard stays on old values after a restart of the add-on: it showed
  `limited`, 2500 W and "updated 0 s ago" 13 minutes later, while the API
  reported other states. While the add-on restarts, Ingress answers 502, and an
  `EventSource` that gets an HTTP error closes for good (`readyState` 2, tried
  in Chrome). go-bridgeui v0.7.1 `static/app.js:161-171` relies on it to
  reconnect. Only the small dot turned grey. Fixed in go-bridgeui v0.7.2.
- The state `unlimited_autonomous` is wider than its tile on the dashboard and
  runs over the edge. Fixed: the dashboard shows the translated state and
  go-bridgeui v0.8.0 wraps long values.
- After the simulator is removed the bridge would go to `failsafe` and stay
  there (T4, T6 in `docs/state-machine.md`), and evcc with it. The guide now
  says to restart the bridge.
- Not tested: a charging car, and feed-in above the limit. No car was
  connected, and the PV power was far below the limit.
- A limit reached evcc but controlled nothing: the charge point had no circuit
  and no PV meter had `curtail`. Repeated with evcc 0.321.1 and simulated
  devices at 4200 W: without a circuit charging went on at 11 kW, with one it
  stopped. With `curtail` 50 % reached the simulated inverter as 49.4 %
  (9880 W converted to 10 kW), and 100 % after the release. Both are now in
  `docs/evcc-control.md`. On the test installation evcc accepts both after a restart.
- `curtail` with a real inverter (through go-mtec2mqtt, feed-in limit of 4940 W
  from the simulator): written after 10 s, the inverter's register read back
  49.4 %. evcc wrote 100 % 26 s after the release, and the register read back
  100 %. The PV power was about 300 W, so the effect on the feed-in is not
  shown.
