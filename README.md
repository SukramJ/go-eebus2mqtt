# go-eebus2mqtt

[![ci](https://github.com/SukramJ/go-eebus2mqtt/actions/workflows/ci.yml/badge.svg)](https://github.com/SukramJ/go-eebus2mqtt/actions/workflows/ci.yml)
[![codeql](https://github.com/SukramJ/go-eebus2mqtt/actions/workflows/codeql.yml/badge.svg)](https://github.com/SukramJ/go-eebus2mqtt/actions/workflows/codeql.yml)

Pure-Go bridge from **eeBUS** devices to an **MQTT** broker, with Home
Assistant MQTT auto-discovery. Single static binary, no CGo.

> **Status: early release.** The bridge is tested against a simulated control
> box, not against a real one.

It is the home's side of a German §14a EnWG installation: it takes the limits
of the grid operator's control box and hands them to evcc and Home Assistant.

- [evcc](docs/evcc.md) and [what it needs to act on a limit](docs/evcc-control.md)
- [Grid meter values for the control box](docs/grid-meter.md)
- [Commissioning and the limitation log](docs/commissioning.md)
- [Rehearsal with a simulated control box](docs/rehearsal.md)
- [The state machine: states, transitions and answers](docs/state-machine.md)

## Build

```sh
make setup   # developer tooling + git hooks (blocks direct commits on main)
make build   # bin/eebus2mqtt
make check   # vet + fmt-check + lint + test
```

`make help` lists every target.

## Packaging

- **Binary** archives for linux/amd64, linux/arm64 and darwin/arm64 on each
  GitHub release (`make release`).
- **Docker image** `ghcr.io/sukramj/go-eebus2mqtt` (distroless), see below.
- **Home Assistant add-on** in [`addon/`](addon/): add this repository under
  Settings → Apps → Install app → Repositories.

The Docker image needs the host's network, so that the control box finds the
bridge (mDNS) and reaches it (TCP port 4712):

```sh
docker run -d --name eebus2mqtt --network host --restart unless-stopped \
  -v eebus2mqtt-data:/data \
  -e EEBUS_MQTT_SERVER=192.0.2.10 \
  -e EEBUS_CONTRACTUAL_CONSUMPTION_NOMINAL_MAX=20000 \
  -e EEBUS_FAILSAFE_CONSUMPTION_ACTIVE_POWER_LIMIT=4200 \
  ghcr.io/sukramj/go-eebus2mqtt
```

Replace the three values with your own; every setting is described in
[config-template.yaml](config-template.yaml). `/data` holds the certificate
the control box knows the bridge by: back it up, or you have to pair again. A
folder in place of the volume must belong to user 65532. A firewall on the
host must let in TCP port 4712 and UDP port 5353. The web page is off until
you set `EEBUS_WEB_ENABLE=true`; it then listens on this computer only
(`EEBUS_WEB_BIND`).

Who may open the web page:

- With `EEBUS_WEB_USER` and `EEBUS_WEB_PASSWORD` the page asks for them,
  whatever name it is opened by.
- Without them it answers its IP address and `localhost`. When you open it by a
  name (`http://nas.local:8080`) or through a reverse proxy, put that name,
  without the port, into `EEBUS_WEB_ALLOWED_HOSTS`. Any other name gets a 403.
- Without them everyone who may open the page can read it. Setting the test
  limit, pairing and the downloads then work on this computer as `localhost`
  and through Home Assistant's Ingress only.
- `EEBUS_WEB_TRUSTED_PROXIES` holds the addresses of proxies that sign their
  users in and may pass on any name, such as Home Assistant's Ingress. The
  add-on sets it.
- `EEBUS_WEB_ALLOWED_PEERS` limits the addresses that may connect at all. A
  health check in the same container then needs `127.0.0.0/8` in it.

The last three are lists, separated by commas; the last two take addresses and
CIDR prefixes (`192.0.2.0/24`).

The MQTT command `maintenance/set/restart` ends the program, so it is accepted
only where something starts it again. A container counts as such; without a
restart policy set `EEBUS_SUPERVISED=0`. A systemd unit needs both
`Restart=always` and `Environment=EEBUS_SUPERVISED=1`. The add-on refuses the
command.

## Reporting issues

Use the issue forms and attach the raw data; see [AI_POLICY.md](AI_POLICY.md)
and [AGENTS.md](AGENTS.md).

## License

MIT — see [LICENSE](LICENSE). Files with portions of other projects name them;
see [THIRD-PARTY-NOTICES.md](THIRD-PARTY-NOTICES.md) and
[docs/provenance.md](docs/provenance.md).
