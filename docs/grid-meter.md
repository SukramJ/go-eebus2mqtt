# Grid meter values for the control box

The control box may read the power at your grid connection point from the
home (eeBUS use case MGCP). The bridge can serve it from MQTT topics of your
grid meter. Whether your grid operator's box reads it is something only the
operator can tell you. The function is off while `GRID_POWER_TOPIC` is empty.

```yaml
GRID_POWER_TOPIC: meter/power                 # W, positive while importing
GRID_ENERGY_TOPIC: meter/energy_import        # imported energy, counter
GRID_RETURN_ENERGY_TOPIC: meter/energy_export # exported energy, counter
GRID_ENERGY_UNIT: kWh                         # or Wh
```

- The power and both energy topics are required. `GRID_CURRENT_L1_TOPIC` to
  `_L3_TOPIC` (A) and `GRID_VOLTAGE_L1_TOPIC` to `_L3_TOPIC` (V, phase to
  neutral) are optional; set only the phases your meter delivers.
- A payload is a plain number or a JSON object `{"val": n}`. Anything else is
  ignored and logged once.
- The power is positive while you import. Set `GRID_POWER_INVERT: true` if
  your meter publishes export as positive. The currents are passed on as they
  come and must be positive for consumption, negative for feed-in.
- Both energy counters are positive.
- If no topic delivers a new value for `GRID_TIMEOUT` (90 s), the box sees
  every value marked as invalid until the next one arrives. One topic that
  keeps publishing is enough. A source that publishes only on change needs a
  longer timeout.
- A retained message sets a value but does not count as a sign of life.
- The box gets at most one update per `GRID_UPDATE_INTERVAL` (10 s). Only the
  change to invalid after `GRID_TIMEOUT` and the change back go out at once.
- The topics must not lie below the bridge's own `MQTT_TOPIC`: the `evcc/grid`
  topics come from the box and would hand it back its own values.

Two status topics under the bridge's SKI, each with a diagnostic entity in
Home Assistant:

| Topic | Value |
| --- | --- |
| `eebus/status/<ski>/gcp/state` | `waiting` (no live value yet), `live`, `stale` |
| `eebus/status/<ski>/gcp/reader` | `true` while the connected box announces that it reads the values |
