# Gate Control Project
This is a project to allow me to control our gate via the Internet as the gate
controller is a proprietary system that can't be hooked up to the net.  

I am documenting this mainly so I have all the details in case I need to update
something.  If somebody finds it useful that would be great.


This project consists of two main components (plus a small CLI, gate-client):
- **gate-remote**: A Raspberry Pi service that controls physical gate 
  operations via GPIO to a real remote that is wired in to the Pi.  It receives
  commands via MQTT and simulates button presses on the remote. 
- **gate-app**: A React Native app to replicate the functions of the remote by 
  sending commands via MQTT to the gate-remote app.

## Components

### Hosting
MQTT using the free Serverless tier of [EMQX Cloud](https://www.emqx.com/en/cloud/serverless-mqtt)

you will need to modify gate-remote and gate-app to point at your own instance 
or an alternative provider. Note app uses MQTT 5 to get acks for commands.

Currently web hosting on [netlify](https://app.netlify)
#### Build settings

| Setting             | Value                       |
| ------------------- | --------------------------- |
| Runtime             | Not set                     |
| Base directory      | /gate-app                   |
| Package directory   | Not set                     |
| Build command       | npx expo export             |
| Publish directory   | /gate-app/dist              |
| Functions directory | /gate-app/netlify/functions |


## Gate App 

### Install dependancies
npm install 

### Running app for dev:
```bash
npm run
```
to get it going.  
or 
```bash
npx expo start 
```
Have a look at the folder for details about app.


## Gate Remote
The remote service runs on a Raspberry Pi, subscribes to MQTT and simulates button
presses on the physical remote via GPIO:
- Full open/close
- Pedestrian access
- Left/right individual gate control

It also reports its own status so the apps can show whether the gate is reachable
(topics below).

### MQTT topics
Prefix `gate` (the Android/iOS apps' DRY RUN mode uses `gate/test` for all of them).

- `<prefix>/control`: commands `{"action":"full|pedestrian|left|right"}`. The sender sets an
  MQTT 5 response topic `<prefix>/responses/<clientId>` and correlation data; gate-remote
  replies `{"status":"success|failed","action":...,"error"?}` after pulsing GPIO.
- `<prefix>/status`: heartbeat `{"hb":"<RFC3339>"}` every minute (not retained), plus one
  immediately on connect.
- `<prefix>/presence`: retained `{"state":"online","since":...,"version":...}` once
  connected and subscribed, refreshed with every heartbeat. A retained Last Will `{"state":"offline"}` is published by the broker about
  1.5x the 20 s keepalive after the Pi drops; a clean shutdown publishes offline explicitly.

### Gate indicator in the apps
The web, Android and iOS apps show a second dot next to the broker status, only while
connected: Gate online / Gate offline (with "since HH:MM" only when seen live) / Gate not
responding (presence online but no heartbeat for 150 s) / Checking gate... Without presence,
heartbeats alone decide.

### Installation

1. Set up SSH access: install Tailscale on your machine (same account as the Pi, which is
   `jgate` in the tailnet) and add a `gate-pi` host to `~/.ssh/config` pointing at the Pi's
   Tailscale address, key `~/.ssh/id_ed25519`. See
   [gate-remote/deploy/deploy.md](gate-remote/deploy/deploy.md).

1. Install the service on the Raspberry Pi (first time only):
```bash
sudo mkdir /etc/gate
sudo cp deploy/gate.env /etc/gate/
sudo cp deploy/gate.service /etc/systemd/system/
sudo systemctl enable gate
sudo systemctl start gate
```

1. Deploy (from `gate-remote/`):
```bash
make deploy      # build ARMv6, upload, keep .prev, restart, verify online (auto-rollback), show logs
make rollback    # restore gate-remote.prev
make status      # systemctl status
make logs        # recent journal
make deploy PI=joey@<lan-ip>   # same, over the local network
```

### Security
The system uses MQTT broker credentials so that only authorised users can access the
gate

### Development
- Unit tests (no broker or GPIO needed): `cd gate-remote && go test ./...`
- Build for Raspberry Pi: `make build`
- Emulator for the apps' DRY RUN mode: copy `gate-remote/.env.emulator.example` to
  `.env.emulator`, then `make emulator` (= `go run . -prefix gate/test -mock-gpio`)
- Client can be built using standard Go tools
- `gate-app/scripts/setup-hooks.js` (run by `npm install`) installs a pre-commit hook that bumps
  the gate-app patch version (in the same commit) when a commit changes `gate-app/`

## Circuit board design
Designed using https://github.com/bancika/diy-layout-creator

File [remote-board-layout.diy](remote-board-layout.diy)

This uses transistors to trigger actual remote buttons 

![Remote example](remote.png "Remote")

The remote used has 4 buttons each had a wire run to one of the pads note the
image shows only the first wire (red).  And a wire to the ground of the 
circuit (blue)

## Enclosure 
The enclosure was designed using [OpenSCAD](https://openscad.org/) 

Schematic: [box-remoteV5-with-lid.scad](box-remoteV5-with-lid.scad)
Note I never did get the legs for Raspberry Pi perfect and the slots for USB ports
are slightly out of position.  


## License
[MIT](https://choosealicense.com/licenses/mit/)
