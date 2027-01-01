# evcc

go-eebus2mqtt is the controllable system (LPC, LPP) toward a control box
(§14a EnWG) and hands the limit in force to [evcc](https://evcc.io) over
MQTT. evcc reads it through its `custom` HEMS; the `relay` HEMS is the
fallback.

**This page alone limits nothing.** evcc acts on a limit only through a charge
point with a circuit and a PV meter it can curtail: see
[evcc-control.md](evcc-control.md).

The profile is always on: its topics exist from the bridge's first start.

## Topics

```
<name>/status/<own SKI>/evcc/hems/<key>   {"val": …, "ts": …, "lc": …}   retained
```

`<name>` is `MQTT_TOPIC` (`eebus`), `<own SKI>` the bridge's own SKI — it
exists from the first start, before any control box is paired, and changes
only when you import another certificate or delete the bridge's identity. evcc
reads every value with `jq: .val`.

| Key | Unit | Meaning |
| --- | --- | --- |
| `maxconsumptionpower` | W | the consumption limit in force; `0` = no limit |
| `curtailedpercent` | % | feed-in limit as a share of `PRODUCTION_NOMINAL_MAX`, `100` = none; only with `PRODUCTION_NOMINAL_MAX` |
| `limit` | bool | a consumption limit is in force (the relay alternative) |

| Bridge condition | `maxconsumptionpower` | `curtailedpercent` | `limit` |
| --- | --- | --- | --- |
| start (`init`), `failsafe` | failsafe consumption limit | failsafe feed-in limit; `100` if none is configured | `true` |
| `limited` | the box's limit | the box's feed-in limit as a share, at most `100` | `true` |
| unlimited | `0` | `100` | `false` |
| test limit (`set/<own SKI>/cs/test_limit` for consumption, `…/cs/test_limit_lpp` for feed-in, W, `0` clears, expires after `TEST_LIMIT_TTL`) | the stricter of both | the stricter of both | `true` with a consumption test limit |
| bridge stopped | as `failsafe`, published before it disconnects | as `failsafe` | `true` |
| bridge killed, host down | as `failsafe`, by the broker (Last Will) | as `failsafe` | `true` |

## evcc.yaml

Replace `0123456789abcdef0123456789abcdef01234567` with your bridge's SKI
(in the log at start-up, `eebus2mqtt.identity ski=…`) and `eebus` with your
`MQTT_TOPIC` if you changed it.

If you configure evcc in its web page, enter what stands below `hems:` there:
**Configuration → External limit** ("Externe Begrenzung"), custom integration,
then restart evcc. Seen with evcc 0.321.1.

```yaml
mqtt:
  broker: localhost:1883
  topic: evcc

hems:
  type: custom
  maxconsumptionpower:
    source: mqtt
    topic: eebus/status/0123456789abcdef0123456789abcdef01234567/evcc/hems/maxconsumptionpower
    jq: .val
  curtailedpercent:               # only with PRODUCTION_NOMINAL_MAX
    source: mqtt
    topic: eebus/status/0123456789abcdef0123456789abcdef01234567/evcc/hems/curtailedpercent
    jq: .val
  productionnominalmax: 10000     # W, the same value as PRODUCTION_NOMINAL_MAX

meters:
  - name: grid                    # only if the box offers MGCP data
    type: custom
    power:
      source: mqtt
      topic: eebus/status/0123456789abcdef0123456789abcdef01234567/evcc/grid/power
      jq: .val
    energy:
      source: mqtt
      topic: eebus/status/0123456789abcdef0123456789abcdef01234567/evcc/grid/energy
      jq: .val
    returnenergy:
      source: mqtt
      topic: eebus/status/0123456789abcdef0123456789abcdef01234567/evcc/grid/returnenergy
      jq: .val
    currents:
      - { source: mqtt, topic: eebus/status/0123456789abcdef0123456789abcdef01234567/evcc/grid/current_l1, jq: .val }
      - { source: mqtt, topic: eebus/status/0123456789abcdef0123456789abcdef01234567/evcc/grid/current_l2, jq: .val }
      - { source: mqtt, topic: eebus/status/0123456789abcdef0123456789abcdef01234567/evcc/grid/current_l3, jq: .val }
    voltages:
      - { source: mqtt, topic: eebus/status/0123456789abcdef0123456789abcdef01234567/evcc/grid/voltage_l1, jq: .val }
      - { source: mqtt, topic: eebus/status/0123456789abcdef0123456789abcdef01234567/evcc/grid/voltage_l2, jq: .val }
      - { source: mqtt, topic: eebus/status/0123456789abcdef0123456789abcdef01234567/evcc/grid/voltage_l3, jq: .val }
```

The grid meter's topics carry the box's MGCP data, if the box offers any.
`power` is in W, positive for import. `energy` and `returnenergy` are in
kWh, and `returnenergy` is always positive. List only the phases your box
delivers; a phase it does not deliver never gets a topic. When a value turns
invalid or the box disconnects, the topic carries `ErrNotAvailable`, which
evcc reads as "not available". A key the box never sent has no topic at all.

This is the box's own measurement. The other direction, your grid meter
served to the box, is a separate function: see [grid-meter.md](grid-meter.md).

Relay alternative — no watt value reaches evcc, it dims to its own
`maxpower`:

```yaml
hems:
  type: relay
  maxpower: 4200                  # W, the failsafe consumption limit
  limit:
    source: mqtt
    topic: eebus/status/0123456789abcdef0123456789abcdef01234567/evcc/hems/limit
    jq: .val
```

## Freshness and failure

- The snippets set no `timeout`: the bridge publishes a value only when it
  changes, so a limit that stands for hours would look outdated to evcc.
- Every evcc topic is retained and exists from the bridge's first start,
  before any box is paired: evcc's `custom` HEMS fails to start when a
  value is missing.
- For each of the three topics the bridge keeps one extra MQTT connection
  that publishes nothing and holds a retained Last Will with the failsafe
  value. When the bridge is killed or its host goes down, the broker
  writes the failsafe values and evcc limits.

**After the import of another certificate** the bridge has a new SKI, and every
topic a new path. evcc would go on reading the old one, which no longer changes:
put the new SKI into every `topic` of evcc.yaml. The bridge sets
`<name>/status/<old SKI>/online` to `false`, so the old device turns unavailable
in Home Assistant; you can delete it there. That works for an SKI with which
this version, or a later one, has run. The old topics themselves stay on the
broker. The same goes for a changed `MQTT_TOPIC`, where nothing turns
unavailable but what reads `<old name>/connected`.

What this does not cover: a broker that is down or loses its retained
store leaves evcc with its last values; the Last Will arrives only after
the broker's keep-alive grace; and evcc itself being down is outside the
bridge.
