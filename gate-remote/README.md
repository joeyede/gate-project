# Gate Remote Control

GPIO-based gate control system for Raspberry Pi using MQTT for communication.

## Setup

1. Create the credentials file (gitignored) and fill in your EMQX broker credentials:
```bash
nano deploy/gate.env

# MQTT_BROKER_URL=ssl://<host>:8883   (overrides the URL in gate.service)
# MQTT_USERNAME=your_broker_username
# MQTT_PASSWORD=your_broker_password
```

   Optionally add a **second broker**, served at the same time: `MQTT_BROKER_URL_2`,
   `MQTT_USERNAME_2`, `MQTT_PASSWORD_2`. The Pi then takes commands on both, publishes
   heartbeats and presence on both, and replies on the broker the command came in on, so
   apps on either broker work while moving between brokers. Presses are serialized (one
   button at a time). A broker that is down does not hold up the other: connections start
   in the background and each comes online on its own. Log lines are tagged `[b1]` / `[b2]`.
   Startup refuses a second URL equal to the first (same client ID twice on one broker)
   and half-set `_2` variables.

2. Install the service on the Pi (first time only, see [deploy/deploy.md](deploy/deploy.md)).

3. Deploy:
```bash
make deploy
```

`make deploy` builds for ARMv6 (version stamped via `-ldflags`) and uploads the binary (as
`gate-remote.new`) and `deploy/remote.sh` to the `gate-pi` SSH alias. On the Pi the script
checks the upload's sha256 and that it can sudo systemctl and read the journal, then stops
`gate.service`, keeps the running binary as `gate-remote.prev` (the older one as `.prev2`),
swaps in the new one, restarts, and waits up to 30 s for the new process to log
`Presence: online`. If it doesn't, it prints the journal, restores the previous binary
(keeping the failed one as `.failed`), restarts it and exits non-zero. Logs are shown either way.
`make rollback` restores `gate-remote.prev` (keeping the current one as `.rolledback`) and
verifies it the same way. Other targets: `make status`, `make logs`.
`make deploy PI=joey@<lan-ip>` deploys over the local network instead.

## MQTT Topics

Topic prefix is `gate` (the `-prefix` flag; `gate/test` for the emulator).

| Topic | Direction | Content |
| ----- | --------- | ------- |
| `<prefix>/control` | subscribed | `{"action":"full\|pedestrian\|right\|left"}`. No broker session is ever resumed (Clean Start, session expiry 0), so commands sent while the Pi is offline are dropped, not replayed; DUP redeliveries and repeated correlation IDs (last 64 / 2 min) are ignored. If the sender sets an MQTT 5 response topic (`<prefix>/responses/<clientId>`) and correlation data, gate-remote replies `{"status":"success\|failed","action":...,"error"?}` after pulsing GPIO |
| `<prefix>/status` | published | Heartbeat `{"hb":"<RFC3339>"}` every minute, not retained, plus one immediately on connect |
| `<prefix>/presence` | published | Retained `{"state":"online","since":...,"version":...}` after each (re)connect once the control subscription is acknowledged (a failed subscribe drops the connection to retry), and again with every heartbeat. Retained Last Will `{"state":"offline"}` (zero delay): the broker publishes it about 1.5x the 20 s keepalive after the Pi drops. SIGTERM/SIGINT publish offline explicitly |

## Emulator (DRY RUN)

The same binary runs on a dev machine as a gate emulator for the Android/iOS apps' DRY RUN mode,
which uses topic prefix `gate/test` for everything:
```bash
cp .env.emulator.example .env.emulator   # gitignored; fill in broker URL and credentials
make emulator                            # go run . -prefix gate/test -mock-gpio
```
Flags: `-prefix`, `-mock-gpio` (log button presses instead of driving GPIO), `-client-id`
(default `gate-remote` for prefix `gate`, otherwise `gate-remote-test`).
Safety checks at startup: real GPIO only with prefix `gate` (others need `-mock-gpio`),
`-mock-gpio` with prefix `gate` is refused, client ID `gate-remote` with another prefix is
refused, prefixes with `+`, `#`, leading/trailing `/` or empty levels are refused, and real
GPIO works only on linux. `.env.emulator` is sourced by sh: keep values single-quoted.

## Development

Run the unit tests (no broker or GPIO needed): `go test -race ./...`
Check the Pi-side deploy script: `sh -n deploy/remote.sh`
Build for Raspberry Pi: `make build`
Build for Windows (compile only): `make build-windows`

## Security
Communication is secured using:
- TLS 1.2+ encryption
- EMQX Cloud authentication
- Topic-based access control
