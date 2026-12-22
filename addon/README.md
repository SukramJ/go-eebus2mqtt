# go-eebus2mqtt add-on

Your home's side of a §14a EnWG control box: takes the grid operator's limits over eeBUS and passes them to evcc and Home Assistant over MQTT.

It has been tested against a simulated control box, not against a real one.

## Installation

1. In Home Assistant open **Settings → Apps → Install app**.
2. Choose **⋮ → Repositories** and add `https://github.com/SukramJ/go-eebus2mqtt`.
3. Install **go-eebus2mqtt** and continue with its **Documentation** tab ([DOCS.md](DOCS.md)).

It runs on amd64 and aarch64 (64-bit ARM).

## Building the image yourself

Home Assistant pulls a finished image, built by `.github/workflows/addon-image.yml`. To build it from a clone of the repository, run this in its root folder:

```sh
docker build --build-arg BUILD_ARCH=amd64 -f addon/Dockerfile -t go-eebus2mqtt-addon .
```

`make e2e-addon` runs the image together with a simulated control box and a stand-in for Home Assistant's Supervisor.
