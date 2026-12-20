# Installing the service on the Pi (first time only)

After the first install, use `make deploy` from gate-remote/ (see ../README.md). It needs
passwordless `sudo systemctl stop/restart gate.service` and read access to the service's
journal (passwordless `sudo journalctl`, or membership of the `systemd-journal` group);
it checks both before changing anything.

`gate.service` is only installed by the steps below; `make deploy` does not update it. After
changing it (e.g. the removal of the no-op `Environment=MQTT_USERNAME=${MQTT_USERNAME}` /
`MQTT_PASSWORD` lines, which `EnvironmentFile` already provides), re-copy it and run
`sudo systemctl daemon-reload`.

```bash
# Create secure directory for environment file
sudo mkdir /etc/gate
sudo chown root:root /etc/gate
sudo chmod 700 /etc/gate

# Copy and secure the environment file (MQTT_USERNAME / MQTT_PASSWORD; optionally
# MQTT_BROKER_URL, which overrides gate.service, and a second broker's _2 variables)
sudo cp gate.env /etc/gate/
sudo chown root:root /etc/gate/gate.env
sudo chmod 600 /etc/gate/gate.env

# Install and start the service
sudo cp gate.service /etc/systemd/system/
sudo systemctl daemon-reload
sudo systemctl enable gate
sudo systemctl start gate
```

## SSH access for `make deploy`

The Pi is reached over **Tailscale**: it is in the tailnet as `jgate` with a fixed `100.x`
address, so there is no port to keep updating. Tailscale is installed on the Pi from
Tailscale's apt repository (`pkgs.tailscale.com/stable/raspbian bookworm`), with key expiry
disabled for the Pi in the admin console so it never needs re-authenticating remotely.
The dev machine needs the Tailscale app, signed in to the same account.

`make deploy` uses the SSH alias `gate-pi`, defined in `~/.ssh/config`:
```
Host gate-pi
    HostName <Pi's Tailscale address: `tailscale ip -4 jgate`>
    User joey
    IdentityFile ~/.ssh/id_ed25519
```
Use the `100.x` address rather than the name `jgate` so it keeps working if
"Use Tailscale DNS" is turned off. PiTunnel (`uk1.pitunnel.net`, port from its dashboard,
which changes whenever the tunnel is recreated) is kept as a fallback alias, e.g.
`gate-pi-tunnel`: `make deploy PI=gate-pi-tunnel`.
Key auth: copy the public key with `ssh-copy-id -i ~/.ssh/id_ed25519.pub gate-pi`.
On the local network use `make deploy PI=joey@<lan-ip>`.
