# go-eebus2mqtt add-on

Your grid operator can limit your consumption and feed-in through a control box (§14a EnWG). This add-on is your home's side of that connection: it takes the box's limits over eeBUS and passes them to evcc and Home Assistant over MQTT.

It has been tested against a simulated control box, not against a real one.

## First start

1. Fill in the two required options. Without them the add-on does not start.
   - `contractual_consumption_nominal_max`: the maximum power of your grid connection in W, from the grid operator's letter.
   - `failsafe_consumption_active_power_limit`: the power in W your home is limited to when the connection to the box is lost.
2. If you have solar panels, set `production_nominal_max` to their installed power in W, the same value as in evcc. Without it the add-on refuses feed-in limits.
3. Leave `mqtt_server` empty to use Home Assistant's MQTT broker.
4. Switch on **Start on boot** and **Watchdog**. Without the watchdog, Home Assistant does not restart the add-on after a crash or after you import a certificate.
5. Start the add-on and open its **Web UI**. The pairing page shows your SKI, the number your grid operator or installer may ask for.
6. Connect evcc as described in [evcc.md](https://github.com/SukramJ/go-eebus2mqtt/blob/main/docs/evcc.md).
7. **Make a backup.** The add-on's certificate exists only once. If it is lost, the SKI changes and the box has to be paired again.

## Pairing the control box

The box finds the add-on by itself if both are in the same network segment. Its request then appears on the pairing page. Compare the SKI with the one on the box or in the installer's papers before you accept it.

If you know the box's SKI beforehand, enter it on the pairing page or in `remote_ski`.

If the two do not find each other:

- The box must reach port 4712 (TCP) of your Home Assistant computer, and multicast (mDNS, UDP port 5353) must pass between them. Guest networks and VLANs usually block it.
- Enter the box's IP address in `remote_ip`.
- If your Home Assistant computer is in several networks, name the one with the box in `ship_interfaces`, for example `end0`. The pairing page lists the names.

What to check on the day the installer comes is in [commissioning.md](https://github.com/SukramJ/go-eebus2mqtt/blob/main/docs/commissioning.md).

## When something stops

| What happens | Limit in evcc |
| --- | --- |
| The box is silent for 120 seconds | the failsafe limit |
| The add-on stops or crashes | the failsafe limit |
| The add-on starts | the failsafe limit until the box sends its limit; without one for 120 seconds, or without a box, there is no limit |
| The MQTT broker is down | evcc keeps the last limit it received. The add-on goes on answering the box, its page says that the broker is missing, and everything is sent when the broker is back |

## Options

| Option | Default | Meaning |
| --- | --- | --- |
| `mqtt_server` | empty | MQTT broker. Empty uses Home Assistant's broker. |
| `mqtt_port` | `1883` | Port of `mqtt_server`. |
| `mqtt_login` | empty | User for `mqtt_server`. |
| `mqtt_password` | empty | Password for `mqtt_server`. |
| `mqtt_tls` | `false` | Connect to `mqtt_server` with TLS. Set `mqtt_port` too, usually `8883`. For Home Assistant's own broker the add-on detects it. |
| `mqtt_tls_ca` | empty | Certificate file of your own CA, for example `/ssl/ca.crt`. `/ssl` and `/share` can be read. |
| `mqtt_tls_insecure` | `false` | Do not check the broker's certificate. Prefer `mqtt_tls_ca`; the two exclude each other. |
| `mqtt_topic` | `eebus` | First level of all MQTT topics. |
| `mqtt_maintenance` | `true` | Allow changing the log level over MQTT, and publish statistics. |
| `mqtt_stats_interval` | `60` | Seconds between statistics, `0` for none. |
| `hass_enable` | `true` | Create the entities in Home Assistant. |
| `hass_birth_topic` | empty | Only if you changed the birth message topic in the MQTT integration. |
| `ship_port` | `4712` | TCP port the box connects to. Change it if another program, such as evcc's own eeBUS, uses 4712. |
| `ship_interfaces` | all | Network interfaces on which the add-on looks for the box and announces itself. |
| `remote_ski` | empty | SKI of the box to trust, 40 characters. |
| `remote_ip` | empty | IP address of the box, if it is not found by itself. |
| `pairing_service` | `true` | Pairing by QR code, for boxes that support it. |
| `contractual_consumption_nominal_max` | **required** | Maximum power of your grid connection in W. |
| `failsafe_consumption_active_power_limit` | **required** | Consumption limit in W without a connection to the box. The box may overwrite it. |
| `production_nominal_max` | none | Installed power of your solar panels in W. Without it feed-in limits are refused. |
| `failsafe_production_active_power_limit` | `production_nominal_max` | Feed-in limit in W without a connection to the box. The box may overwrite it. |
| `failsafe_duration_minimum_hours` | `2` | How long the failsafe limit holds at least, 2 to 24 hours. The box may overwrite it. |
| `failsafe_exit_after_duration` | `false` | `false`: the failsafe limit holds until the box is back. `true`: it ends after the time above. |
| `heartbeat_timeout_seconds` | `4` | Within how many seconds the add-on promises the box its next sign of life. Leave it at the default. |
| `grid_power_topic` | empty | MQTT topic with your grid meter's power in W. Set it only if the box wants your meter's values, see [grid-meter.md](https://github.com/SukramJ/go-eebus2mqtt/blob/main/docs/grid-meter.md). |
| `grid_energy_topic` | empty | Imported energy. Required with `grid_power_topic`. |
| `grid_return_energy_topic` | empty | Exported energy. Required with `grid_power_topic`. |
| `grid_current_l1_topic` | empty | Current of phase 1 in A. |
| `grid_current_l2_topic` | empty | Current of phase 2 in A. |
| `grid_current_l3_topic` | empty | Current of phase 3 in A. |
| `grid_voltage_l1_topic` | empty | Voltage of phase 1 in V. |
| `grid_voltage_l2_topic` | empty | Voltage of phase 2 in V. |
| `grid_voltage_l3_topic` | empty | Voltage of phase 3 in V. |
| `grid_energy_unit` | `kWh` | Unit of the two energy topics, `kWh` or `Wh`. |
| `grid_power_invert` | `false` | Switch on if your meter reports feed-in as positive. |
| `grid_timeout_seconds` | `90` | After this time without a new value the box is told that the values are invalid. |
| `trace_enable` | `false` | Record the whole eeBUS traffic from the start. You can also switch it on for 24 hours on the commissioning page. |
| `language` | `en` | Language of the web page and the entities, `en` or `de`. |
| `debug` | `false` | Detailed log. |

## Access to the web page

The page opens only through Home Assistant and only for administrators, because it shows the pairing secret and can export the private key. It cannot be reached from your network directly, and it answers no other add-on and no other program of the Home Assistant computer. It uses port 8471 inside the Home Assistant computer; if another program has that port, the page is missing until the port is free. The add-on says so in its log and goes on working.

## Data and backup

The add-on's part of a Home Assistant backup holds its certificate and private key, the trusted boxes, the failsafe values the box wrote, the limitation log and the stored reports. Whoever has the key can pose as your home towards the box, so protect the backup with a password. Recorded traffic (the trace) is not included; download it on the commissioning page.

Make a backup before you update. To go back to an older version, restore the backup made with that version. After you restore an old backup, look at the trusted boxes on the pairing page: one you removed since then is trusted again.

If you import another certificate, the SKI changes, and with it all MQTT topics: enter the new topics in evcc, and expect a new device in Home Assistant. The old one turns unavailable if this version or a later one has run with the old SKI.
