# Rehearsal with a simulated control box

You can go through a day with a control box before the real one is there.
[andig/controlbox](https://github.com/andig/controlbox) plays the box: it
sends limits and a heartbeat over eeBUS and has a web page to operate it. It
is a simulator. What your grid operator's box does may differ.

## On one computer

You need Docker with Compose, Go and `make`, and a clone of this repository.

```sh
make e2e-up     # build and start everything, pair the box
make e2e-down   # stop it and remove its containers
make e2e        # or: run all checks by themselves, about 5 minutes
```

`make e2e-up` starts the simulator, the bridge, a broker and two evcc, one per
`hems` block of [evcc.md](evcc.md). Nothing of it is announced in your home
network, and the pages are reachable from this computer only:

| Page | Address |
| --- | --- |
| Control box | <http://localhost:7081> |
| Bridge | <http://localhost:18080>, user and password `e2e` |
| evcc with `hems: type: custom` | <http://localhost:17070> |
| evcc with `hems: type: relay` | <http://localhost:17071> |

evcc's HEMS state is also at `/api/state`, under `hems`. The failsafe limit of
this set-up is 4200 W.

On the control box page, first choose the bridge under **Remote Device**. The
fields for the limits appear only then.

| Do | Expect |
| --- | --- |
| Consumption Limit: tick **Active**, enter 3000, press the upper **Set** | the bridge shows `limited`, 3000 W; evcc follows within 10 seconds |
| Untick **Active**, **Set** | no limit any more |
| Production Limit: **Active**, **-4000** (feed-in is negative), **Set** | evcc curtails to 40 % |
| `docker stop eebus2mqtt-e2e-bridge-1`, later `docker start …` | evcc limits to 4200 W; the box connects again without pairing. The simulator does not repeat its limit by itself: press **Set** |
| `docker kill eebus2mqtt-e2e-bridge-1` | the same, written by the broker |
| `docker stop eebus2mqtt-e2e-controlbox-1` | `failsafe` 120 seconds after the last heartbeat, evcc limits to 4200 W |

If no limit arrives for 120 seconds after the first start, the bridge goes to
`unlimited_autonomous` and releases evcc. That is intended; the next limit
ends it.

## In your home network

This way you rehearse with your own bridge and your own evcc. Run the
simulator on a **second** Linux computer in the same network segment the real
box will be in:

```sh
docker build --target box -t controlbox test/e2e/controlbox
docker build --target ui -t controlbox-ui test/e2e/controlbox
docker run -d --name controlbox --network host controlbox
docker run -d --name controlbox-ui --network host controlbox-ui
```

It needs the ports 4712, 7080 and 7081. Tried on 2026-12-29 with the add-on on
Home Assistant OS, also next to an evcc in the same network. If Docker is
installed as a snap, clone into your home directory: it cannot read `/tmp`.

- The simulator accepts every eeBUS device, and its page has no password.
  Run it only while you rehearse.
- Open `http://<second computer>:7081`, choose the bridge under **Remote
  Device**, then accept the request on the bridge's pairing page. Compare the
  SKI first.
- The simulator keeps its SKI until you remove its container.
- Limits you send are real for your evcc and everything it controls.

**Afterwards** remove the simulator on the bridge's pairing page, then
`docker rm -f controlbox controlbox-ui`, and restart the bridge. Without the
restart it goes to `failsafe` after 120 seconds and stays there, and evcc keeps
the failsafe limit. After the restart evcc is released within about two minutes. The bridge takes limits from one box
at a time: a simulator that is still connected blocks the real one. If you
changed the failsafe values on its page, the bridge has stored them and
prefers them to your configuration.
