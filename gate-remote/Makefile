.PHONY: build build-windows emulator deploy rollback status logs

# SSH alias for the Pi. Defined in ~/.ssh/config (HostName/Port come from the
# PiTunnel dashboard, the port changes when the tunnel is recreated):
#
#   Host gate-pi
#       HostName uk1.pitunnel.net
#       Port <tunnel port>
#       User joey
#       IdentityFile ~/.ssh/id_ed25519
#
# Override for a one-off, e.g. on the local network: make deploy PI=joey@192.168.4.118
PI ?= gate-pi
BIN := gate-remote
REMOTE_DIR := /home/joey
SERVICE := gate.service
# Reported in the retained gate/presence message, so apps can show which build is running.
VERSION := $(shell git describe --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -X github.com/joeyede/gate-remote/mqtt.Version=$(VERSION)

# Raspberry Pi Zero W / Pi 1: ARMv6
build:
	GOOS=linux GOARCH=arm GOARM=6 go build -ldflags "$(LDFLAGS)" -o $(BIN) .

build-windows:
	GOOS=windows GOARCH=amd64 go build -ldflags "$(LDFLAGS)" -o $(BIN).exe .

# Run on this machine as a gate emulator for the apps' DRY RUN mode (topic prefix
# gate/test, GPIO mocked). Credentials come from .env.emulator (see .env.emulator.example).
emulator:
	@test -f .env.emulator || { echo "Missing .env.emulator: copy .env.emulator.example to .env.emulator and fill in your broker credentials." >&2; exit 1; }
	set -a; . ./.env.emulator; set +a; go run -ldflags "$(LDFLAGS)" . -prefix gate/test -mock-gpio

# Deploy: deploy/remote.sh does the work on the Pi (POSIX sh; check with `sh -n`).
#  1. Upload the binary as gate-remote.new (a dropped tunnel cannot leave a half-written
#     binary in place) plus the script; the script checks the sha256 of the upload.
#  2. Stop, keep the running binary as .prev (the previous .prev becomes .prev2), swap in
#     the new one, restart.
#  3. Verify: wait up to 30 s for the new process to log "Presence: online" (only logged
#     once connected and subscribed). If it doesn't, print the journal, put the previous
#     binary back, restart it and fail.
# Recent logs are printed either way. A fresh Pi (no binary yet) deploys without a backup.
REMOTE_SCRIPT := $(REMOTE_DIR)/gate-remote-deploy.sh
SHA256 = $(shell (sha256sum $(BIN) 2>/dev/null || shasum -a 256 $(BIN)) | cut -d' ' -f1)

deploy: build
	@test -n "$(SHA256)" || { echo "cannot checksum $(BIN)" >&2; exit 1; }
	scp "$(BIN)" "$(PI):$(REMOTE_DIR)/$(BIN).new"
	scp deploy/remote.sh "$(PI):$(REMOTE_SCRIPT)"
	ssh "$(PI)" "sh '$(REMOTE_SCRIPT)' deploy '$(BIN)' '$(SERVICE)' '$(REMOTE_DIR)' '$(SHA256)'"

# Put back gate-remote.prev (the binary before the last deploy) and verify it comes online.
# The replaced binary is kept as gate-remote.rolledback.
rollback:
	scp deploy/remote.sh "$(PI):$(REMOTE_SCRIPT)"
	ssh "$(PI)" "sh '$(REMOTE_SCRIPT)' rollback '$(BIN)' '$(SERVICE)' '$(REMOTE_DIR)'"

status:
	ssh "$(PI)" "systemctl status '$(SERVICE)' --no-pager"

logs:
	ssh "$(PI)" "journalctl -u '$(SERVICE)' -n 50 --no-pager"
