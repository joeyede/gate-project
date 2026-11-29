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

# Upload to a temp name first so a dropped tunnel mid-copy cannot leave a
# half-written binary in place, keep the previous binary as .bak, then swap
# and restart. Fails if the service does not come back up.
deploy: build
	scp $(BIN) $(PI):$(REMOTE_DIR)/$(BIN).new
	ssh $(PI) 'set -e; cd $(REMOTE_DIR); \
		chmod +x $(BIN).new; \
		sudo systemctl stop $(SERVICE); \
		cp -p $(BIN) $(BIN).bak; \
		mv $(BIN).new $(BIN); \
		sudo systemctl start $(SERVICE); \
		sleep 5; \
		systemctl is-active $(SERVICE); \
		journalctl -u $(SERVICE) -n 15 --no-pager'

# Restore the binary saved by the last deploy.
rollback:
	ssh $(PI) 'set -e; cd $(REMOTE_DIR); \
		sudo systemctl stop $(SERVICE); \
		cp -p $(BIN).bak $(BIN); \
		sudo systemctl start $(SERVICE); \
		sleep 5; \
		systemctl is-active $(SERVICE)'

status:
	ssh $(PI) 'systemctl status $(SERVICE) --no-pager'

logs:
	ssh $(PI) 'journalctl -u $(SERVICE) -n 50 --no-pager'
