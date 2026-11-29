# Gate Remote Control

GPIO-based gate control system for Raspberry Pi using MQTT for communication.

## Setup

1. Create the credentials file (gitignored) and fill in your HiveMQ credentials:
```bash
nano deploy/gate.env

# MQTT_USERNAME=your_hivemq_username
# MQTT_PASSWORD=your_hivemq_password
```

2. Install the service on the Pi (first time only, see [deploy/deploy.md](deploy/deploy.md)).

3. Deploy:
```bash
make deploy
```

`make deploy` builds for ARMv6 (version stamped via `-ldflags`), copies the binary to the
`gate-pi` SSH alias, keeps the previous binary as `gate-remote.bak`, restarts `gate.service`
and shows the logs. Other targets: `make rollback`, `make status`, `make logs`.
`make deploy PI=joey@<lan-ip>` deploys over the local network instead.

## MQTT Topics

Topic prefix is `gate` (the `-prefix` flag; `gate/test` for the emulator).

| Topic | Direction | Content |
| ----- | --------- | ------- |
| `<prefix>/control` | subscribed | `{"action":"full\|pedestrian\|right\|left"}`. If the sender sets an MQTT 5 response topic (`<prefix>/responses/<clientId>`) and correlation data, gate-remote replies `{"status":"success\|failed","action":...,"error"?}` after pulsing GPIO |
| `<prefix>/status` | published | Heartbeat `{"hb":"<RFC3339>"}` every minute, not retained, plus one immediately on connect |
| `<prefix>/presence` | published | Retained `{"state":"online","since":...,"version":...}` on every (re)connect. Retained Last Will `{"state":"offline"}` (zero delay): the broker publishes it about 1.5x the 20 s keepalive after the Pi drops. SIGTERM/SIGINT publish offline explicitly |

## Emulator (DRY RUN)

The same binary runs on a dev machine as a gate emulator for the Android/iOS apps' DRY RUN mode,
which uses topic prefix `gate/test` for everything:
```bash
cp .env.emulator.example .env.emulator   # gitignored; fill in broker URL and credentials
make emulator                            # go run . -prefix gate/test -mock-gpio
```
Flags: `-prefix`, `-mock-gpio` (log button presses instead of driving GPIO), `-client-id`
(default `gate-remote` for prefix `gate`, otherwise `gate-remote-test`).
Safety checks at startup: `-mock-gpio` with prefix `gate` is refused, client ID `gate-remote`
with another prefix is refused, and real GPIO works only on linux.

## Development

Run the unit tests (no broker or GPIO needed): `go test ./...`
Build for Raspberry Pi: `make build`
Build for Windows (compile only): `make build-windows`

## Security
Communication is secured using:
- TLS 1.2+ encryption
- HiveMQ Cloud authentication
- Topic-based access control
