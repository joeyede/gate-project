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
go test ./...        # unit tests (no broker or GPIO needed): Will config, presence/heartbeat, command handling, flag validation
make emulator        # run locally as a gate emulator (prefix gate/test, mock GPIO); needs gate-remote/.env.emulator
make deploy          # build + scp to Pi + restart systemd service (SSH alias `gate-pi`, via PiTunnel)
make rollback / status / logs   # restore previous binary / systemctl status / journalctl on the Pi
```

### gate-client (Go CLI)
```bash
go build             # produces ./main
./main --action [full|pedestrian|right|left]
```

## Architecture

### Communication flow
```
gate-app  ──MQTT (TLS 8883)──►  HiveMQ Cloud  ──MQTT──►  gate-remote  ──GPIO──►  physical remote
```
- MQTT broker: HiveMQ Cloud free tier
- QoS 1, session expiry 60 s, MQTT 5
- Topics (prefix `gate`; the native apps' DRY RUN uses `gate/test` for all of them):
  - `<prefix>/control` — commands `{"action":"full|pedestrian|left|right"}`. The sender sets an MQTT 5 response topic `<prefix>/responses/<clientId>` plus correlation data; gate-remote replies `{"status":"success|failed","action":...,"error"?}` after pulsing GPIO.
  - `<prefix>/status` — heartbeat `{"hb":"<RFC3339>"}` every minute, NOT retained, plus one immediately on connect. Must only ever carry heartbeats (installed apps treat any message here as "alive").
  - `<prefix>/presence` — RETAINED `{"state":"online","since":...,"version":...}` published on every (re)connect. The retained Last Will `{"state":"offline"}` (zero delay) is published by the broker about 1.5x the 20 s keepalive after the Pi drops; a clean shutdown (SIGTERM/SIGINT) publishes offline explicitly, because a clean DISCONNECT discards the Will.

### gate-app (gate-app/)
- Single-screen app; all logic lives in `App.tsx`
- MQTT via `precompiled-mqtt` (MQTT 5) — chosen for ack support
- Credentials (broker URL, username, password) stored in AsyncStorage
- Auto-reconnect with UI feedback; connection state drives button availability
- Gate indicator: a second dot next to the broker status, shown only while connected: Gate online / Gate offline (+ "since HH:MM" only when the transition was seen live; a retained offline has no time) / Gate not responding (presence online but no heartbeat for 150 s) / Checking gate… Without presence, heartbeats alone decide (stale = offline). Staleness counts from the last heartbeat, or from connect time if none arrived. Same rules in the Android and iOS apps (separate repos); the web app has no dry-run mode.
- Debug logging is category-gated behind `DEBUG_ENABLED` master flag (off by default): `DEBUG_STORAGE`, `DEBUG_RECONNECTION`, `DEBUG_MQTT`
- Version is kept in sync between `package.json` and `app.json` via `scripts/bump-version.js` + `scripts/sync-version.js`
- `scripts/setup-hooks.js` (postinstall) installs a git pre-push hook that bumps the gate-app version only when the pushed commits change `gate-app/`

### gate-remote (gate-remote/)
- `main.go` → initialises GPIO via periph.io, connects MQTT via autopaho, runs until SIGTERM/SIGINT, then publishes offline presence and exits
- `mqtt/handler.go` — topics, presence/Will, heartbeat, parses incoming command messages, dispatches to GPIO controller and sends the response
- Unit tests live in `config_test.go`, `mqtt/handler_test.go`, `gpio/mock_controller_test.go` (run `go test ./...` in gate-remote/)
- `gpio/controller.go` — maps gate actions to Broadcom pin numbers (GPIO17/24/27/22) and momentarily pulls them low to simulate a button press
- `gpio/mock_controller.go` — `MockController` (all platforms) logs "MOCK press: ..." instead of driving pins; the real controller is linux-only
- Flags: `-prefix` (topic prefix, default `gate`), `-mock-gpio`, `-client-id` (default `gate-remote` for prefix `gate`, else `gate-remote-test`). Topics are `<prefix>/control|status|presence`.
- **Emulator mode**: the same binary runs on a dev machine for the apps' DRY RUN mode via `make emulator` (= `-prefix gate/test -mock-gpio`). Copy `gate-remote/.env.emulator.example` to `.env.emulator` (gitignored) with HiveMQ credentials.
- Safety rules (fail fast at startup, before any connection): `-mock-gpio` with prefix `gate` is refused (a mock would ack real commands alongside the Pi); client ID `gate-remote` with any other prefix is refused (the broker would disconnect the real Pi). Real GPIO on non-linux requires `-mock-gpio`.
- `make deploy` builds ARMv6 with the git version stamped via `-ldflags` (reported in the presence message), scps to the `gate-pi` alias, uploads as `.new`, keeps the old binary as `.bak`, swaps, restarts `gate.service` and shows the logs. `gate-pi` is an SSH alias in `~/.ssh/config` (PiTunnel `uk1.pitunnel.net`, key `~/.ssh/id_ed25519`); the PiTunnel port changes when the tunnel is recreated, so update `~/.ssh/config` rather than the repo. Override with `make deploy PI=joey@<lan-ip>` on the local network. `make rollback` restores `.bak`.
- Deployed as a systemd service (`deploy/gate.service`); `MQTT_USERNAME`/`MQTT_PASSWORD` come from `/etc/gate/gate.env` (from `deploy/gate.env`, gitignored)

### gate-client (gate-client/)
- Thin CLI; sends signed HTTP requests (HMAC-SHA256 + timestamp) to a relay endpoint
- Not the primary control path — gate-app is the main interface

## Key Configuration

- iOS bundle ID / Android package: `com.edelfam.control`
- Expo project ID: `d487de9b-f372-4ad0-885a-4dc2d6a65c23`
- OTA updates enabled via Expo
- Web export deployed to Netlify (`npx expo export`)
