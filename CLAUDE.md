# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## Project Overview

IoT gate control system with three components:
- **gate-app** — React Native/Expo mobile app (iOS/Android/Web) that sends MQTT commands
- **gate-remote** — Go service running on a Raspberry Pi W; subscribes to MQTT and toggles GPIO pins to simulate button presses on the physical gate remote
- **gate-client** — Go CLI tool for triggering gate operations via HTTP with HMAC-SHA256 auth

## Commands

### gate-app (React Native / Expo)
```bash
npm install          # install deps (also runs setup-hooks.js postinstall)
npm start            # expo start
npm run ios          # run on iOS
npm run android      # run on Android
npm run web          # run in browser
npm run tunnel       # expose via tunnel
npm run doctor       # expo-doctor diagnostics
npm run version:patch / version:minor / version:major  # bump version in package.json + app.json
```

### gate-remote (Go / Raspberry Pi)
```bash
make build           # cross-compile for RPi (GOOS=linux GOARCH=arm GOARM=6)
make build-windows   # build Windows executable (compile only; real GPIO is linux-only)
go test -race ./...  # unit tests (no broker or GPIO needed): session/Will config, connect/subscribe/presence/heartbeat, DUP+dedupe, Close, command handling, flag validation
make emulator        # run locally as a gate emulator (prefix gate/test, mock GPIO); needs gate-remote/.env.emulator
make deploy          # build + upload + swap + restart + verify online, auto-rollback on failure (SSH alias `gate-pi`)
make rollback / status / logs   # restore gate-remote.prev / systemctl status / journalctl on the Pi
```

### gate-client (Go CLI)
```bash
go build             # produces ./main
./main --action [full|pedestrian|right|left]
```

## Architecture

### Communication flow
```
gate-app  ──MQTT (WSS 8084)──►  EMQX Cloud  ──MQTT (TLS 8883)──►  gate-remote  ──GPIO──►  physical remote
```
- MQTT broker: EMQX Cloud Serverless, free quota only (spend limit $0), deployment `gate` (`k6106699.aka.eu-central-1.emqxsl.com`, TLS 8883 / WSS 8084 path `/mqtt`, public DigiCert cert). Users: `gate-remote` (Pi), `pgate` (apps). Authorization is EMQX's default blacklist mode (any authenticated user may publish/subscribe anything). Moved from HiveMQ Cloud Serverless, retired 2026-12-31.
- QoS 1, MQTT 5. gate-remote never resumes a broker session (Clean Start on every connect, session expiry 0) so commands sent while it is offline are dropped rather than replayed late; it drops DUP redeliveries and repeats of a correlation ID seen in the last 2 min (last 64). The web app sends commands with message expiry 10 s.
- Topics (prefix `gate`; the native apps' DRY RUN uses `gate/test` for all of them):
  - `<prefix>/control` — commands `{"action":"full|pedestrian|left|right"}`. The sender sets an MQTT 5 response topic `<prefix>/responses/<clientId>` plus correlation data; gate-remote replies `{"status":"success|failed","action":...,"error"?}` after pulsing GPIO.
  - `<prefix>/status` — heartbeat `{"hb":"<RFC3339>"}` every minute, NOT retained, plus one immediately on connect. Must only ever carry heartbeats (installed apps treat any message here as "alive").
  - `<prefix>/presence` — RETAINED `{"state":"online","since":...,"version":...}` published after each (re)connect once the control SUBACK succeeds (a failed subscribe drops the connection to retry instead), and re-published with every heartbeat so a stale retained offline heals within a minute. The retained Last Will `{"state":"offline"}` (zero delay) is published by the broker about 1.5x the 20 s keepalive after the Pi drops; a clean shutdown (SIGTERM/SIGINT) publishes offline explicitly, because a clean DISCONNECT discards the Will.

### gate-app (gate-app/)
- Single-screen app; all logic lives in `App.tsx`
- MQTT via `precompiled-mqtt` (MQTT 5) — chosen for ack support
- Credentials (broker URL, username, password) stored in AsyncStorage
- Auto-reconnect with UI feedback; connection state drives button availability
- Gate indicator: a second dot next to the broker status, shown only while connected: Gate online / Gate offline (+ "since HH:MM" only when the transition was seen live; a retained offline has no time) / Gate not responding (presence online but no heartbeat for 150 s) / Checking gate… Without presence, heartbeats alone decide (stale = offline). Staleness counts from the last heartbeat, or from connect time if none arrived. A heartbeat received while presence is offline flips it back to online. Same rules in the Android and iOS apps (separate repos); the web app has no dry-run mode.
- Debug logging is category-gated behind `DEBUG_ENABLED` master flag (off by default): `DEBUG_STORAGE`, `DEBUG_RECONNECTION`, `DEBUG_MQTT`
- Version is kept in sync between `package.json` and `app.json` via `scripts/bump-version.js` + `scripts/sync-version.js`
- `scripts/setup-hooks.js` (postinstall; re-run with `cd gate-app && node scripts/setup-hooks.js`) installs a git **pre-commit** hook: when a commit stages changes under `gate-app/` (other than `package.json`/`app.json`), it bumps the patch version and stages both files into that same commit. Skipped during merges/rebases/cherry-picks/reverts, for `git commit <paths>`, when the commit already changes the version, and (with a warning) when `package.json`/`app.json` have unstaged edits. Amending with further gate-app changes bumps again (harmless). `--no-verify` skips it. It replaced an older pre-push hook that amended HEAD during push; setup-hooks.js deletes that one if found.

### gate-remote (gate-remote/)
- `main.go` → initialises GPIO via periph.io, connects MQTT via autopaho, runs until SIGTERM/SIGINT, then publishes offline presence and exits
- `mqtt/handler.go` — topics, session/Will config, connect handling (subscribe, then presence), heartbeat + presence refresh, DUP/correlation dedupe, parses incoming command messages, dispatches to GPIO controller and replies on the receiving client
- Unit tests live in `config_test.go`, `mqtt/handler_test.go`, `mqtt/connection_test.go` (fakes behind the small `connection`/`managedClient`/`publisher` interfaces), `gpio/mock_controller_test.go` (run `go test -race ./...` in gate-remote/)
- `gpio/controller.go` — maps gate actions to Broadcom pin numbers (GPIO17/24/27/22) and momentarily pulls them low to simulate a button press
- `gpio/serial.go` — `Serialize` wraps a controller so presses never overlap (tested in `gpio/serial_test.go`)
- `gpio/mock_controller.go` — `MockController` (all platforms) logs "MOCK press: ..." instead of driving pins; the real controller is linux-only
- Brokers come from env: `MQTT_BROKER_URL`/`MQTT_USERNAME`/`MQTT_PASSWORD`, plus an optional second broker `MQTT_BROKER_URL_2`/`_USERNAME_2`/`_PASSWORD_2` (`brokersFromEnv` in `config.go`). Each broker gets its own `MQTTHandler` (own connection, Will, presence, heartbeat, dedupe; logs tagged `[b1]`/`[b2]`); commands are acked on the broker they arrived on, and GPIO presses go through `gpio.Serialize` so two brokers can never hold two buttons at once. `NewHandler` does not wait for the connection, so a dead broker never blocks the other. Used during the HiveMQ → EMQX move (Pi on both until HiveMQ retires 2026-12-31); drop the `_2` vars afterwards.
- Flags: `-prefix` (topic prefix, default `gate`), `-mock-gpio`, `-client-id` (default `gate-remote` for prefix `gate`, else `gate-remote-test`). Topics are `<prefix>/control|status|presence`.
- **Emulator mode**: the same binary runs on a dev machine for the apps' DRY RUN mode via `make emulator` (= `-prefix gate/test -mock-gpio`). Copy `gate-remote/.env.emulator.example` to `.env.emulator` (gitignored) with the EMQX broker credentials.
- Safety rules (fail fast at startup, before any connection): real GPIO only with prefix `gate` (any other prefix requires `-mock-gpio`); `-mock-gpio` with prefix `gate` is refused (a mock would ack real commands alongside the Pi); client ID `gate-remote` with any other prefix is refused (the broker would disconnect the real Pi); prefixes with `+`, `#`, leading/trailing `/` or empty levels are refused. Real GPIO on non-linux requires `-mock-gpio`.
- `make deploy` builds ARMv6 with the git version stamped via `-ldflags` (reported in the presence message), scps to the `gate-pi` alias (the Pi over Tailscale, see `gate-remote/deploy/deploy.md`; `PI=` overrides, e.g. the PiTunnel fallback), uploads the binary as `.new` plus `deploy/remote.sh` (POSIX sh, runs on the Pi; check with `sh -n`), which verifies the sha256, checks passwordless sudo + journal access before touching anything, stops, rotates `gate-remote` → `.prev` (old `.prev` → `.prev2`), swaps, restarts, then waits up to 30 s for "Presence: online" from the new PID in the journal. If not seen it prints the journal, restores `.prev` (failed build kept as `.failed`), restarts and exits non-zero. Logs are printed either way. `gate-pi` is an SSH alias in `~/.ssh/config` (PiTunnel `uk1.pitunnel.net`, key `~/.ssh/id_ed25519`); the PiTunnel port changes when the tunnel is recreated, so update `~/.ssh/config` rather than the repo. Override with `make deploy PI=joey@<lan-ip>` on the local network. `make rollback` restores `.prev` (current kept as `.rolledback`) and verifies it the same way. (The old Makefile's `.bak` is left on the Pi untouched.)
- Deployed as a systemd service (`deploy/gate.service`); `MQTT_USERNAME`/`MQTT_PASSWORD` come from `/etc/gate/gate.env` via `EnvironmentFile` (from `deploy/gate.env`, gitignored). The unit file is not touched by `make deploy`: the copy installed on the Pi still has the old no-op `Environment=MQTT_USERNAME=${MQTT_USERNAME}` lines until it is re-copied to `/etc/systemd/system/` and `systemctl daemon-reload` is run (harmless either way). The installed unit also still carries the old HiveMQ `MQTT_BROKER_URL`; setting `MQTT_BROKER_URL` in `/etc/gate/gate.env` overrides it (EnvironmentFile values win over `Environment=`), so the broker can be switched without touching the unit.
- `.env.emulator` is sourced by sh: single-quote values (special characters in the password).

### gate-client (gate-client/)
- Thin CLI; sends signed HTTP requests (HMAC-SHA256 + timestamp) to a relay endpoint
- Not the primary control path — gate-app is the main interface

## Key Configuration

- iOS bundle ID / Android package: `com.edelfam.control`
- Expo project ID: `d487de9b-f372-4ad0-885a-4dc2d6a65c23`
- No working OTA: `app.json` has an `updates` block but `expo-updates` is not installed. The native Expo builds (`com.edelfam.control`) were an early experiment and are not shipped; the real phone apps are the native iOS (ProvGate) and Android repos. gate-app is in practice only the Netlify web app.
- Web export deployed to Netlify (`npx expo export`)
