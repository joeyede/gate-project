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

# Copy and secure the environment file (MQTT_USERNAME / MQTT_PASSWORD)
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

`make deploy` uses the SSH alias `gate-pi`, defined in `~/.ssh/config`:
```
Host gate-pi
    HostName uk1.pitunnel.net
    Port <tunnel port from the PiTunnel dashboard>
    User joey
    IdentityFile ~/.ssh/id_ed25519
```
The PiTunnel port changes when the tunnel is recreated: update `~/.ssh/config`.
Key auth: copy the public key with `ssh-copy-id -i ~/.ssh/id_ed25519.pub gate-pi`.
On the local network use `make deploy PI=joey@<lan-ip>`.
