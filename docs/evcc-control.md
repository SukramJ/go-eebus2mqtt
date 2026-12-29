# evcc: acting on a limit

With the `hems` block of [evcc.md](evcc.md) alone evcc knows the limit and
shows it, but controls nothing. It acts on a limit only through devices that
you connect to it. The statements below are read from evcc 0.321.1
(`core/circuit/circuit.go`, `core/site_circuits.go`).

## Consumption: the charge point needs a circuit

evcc applies the consumption limit to its top circuit, and only charge points
assigned to a circuit follow it. Without the assignment a car keeps charging
at full power while evcc shows the limit.

```yaml
circuits:
  - name: main
    title: Main
    maxpower: 21000               # W, what your grid connection allows
    meter: grid

loadpoints:
  - title: Carport
    charger: wallbox
    circuit: main
```

A circuit created in evcc's web page is named `db:<number>`, for example
`circuit: db:1`. The circuit measures at the grid connection, so the rest of
the house counts too. Charging on three phases needs about 4.1 kW (3 × 6 A ×
230 V); a limit of 4200 W therefore stops it as soon as the house uses a
little.

## Feed-in: the PV meter needs `curtail`

evcc passes the feed-in limit on, in percent of `productionnominalmax`, to PV
meters with `curtail` and `curtailed`, or to devices under `curtailers`. An
example for an inverter behind a bridge that takes a percentage over MQTT:

```yaml
meters:
  - name: pv
    type: custom
    power:
      source: mqtt
      topic: inverter/status/power
      jq: .val
    curtail:
      source: watchdog
      timeout: 2m                 # repeats a limit every minute
      reset: ["100"]
      set:
        source: mqtt
        topic: inverter/set/feed_in_limit
    curtailed:
      source: mqtt
      topic: inverter/status/feed_in_limit
      jq: .val
```

- Find out what your inverter's percentage refers to. If it is not
  `productionnominalmax`, convert it in `payload` (for `curtail`) and back in
  `jq` (for `curtailed`). For 9880 W and an inverter with 10000 W:
  `payload: '{{ if ge .curtail 100 }}100{{ else }}{{ divf (floor (mulf .curtail 9.88)) 10 }}{{ end }}'`
  and `jq: if .val >= 100 then 100 else (.val / 0.988 | round) end`.
- evcc sends a change once and does not check that it arrived. `watchdog`
  repeats a limit but not the release to `100`: if that gets lost, the
  inverter stays limited until the next change or a restart of evcc.
- How often your inverter's memory may be written is a question for its
  manufacturer.

After a restart evcc's configuration page shows the charge point in its
circuit and the PV meter as curtailable. Both blocks were tried with evcc
0.321.1 and simulated devices. `curtail` also set and released the limit of a
real inverter; whether its feed-in then stays below the limit is not measured
yet, and neither is a charging car.
