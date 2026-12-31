# Running Kuldeep as a Linux service

This guide uses systemd and assumes you have unpacked the Linux release into `~/kuldeep` under a regular user account. It works on Raspberry Pi OS and other Linux distributions that use systemd. Adjust the user name and paths for your installation. For other deployment methods, see the [setup guide](./setup.md).

## configure and start the service

Running Kuldeep under systemd keeps it running after you log out and starts it again after a reboot.

Put the settings in an environment file, `/etc/kuldeep.env`, and make it readable by root only (`sudo chmod 600 /etc/kuldeep.env`). Choose your access method first: [HTTPS with Tailscale](./tailscale.md), [plain HTTP on a private network](./lan-access.md), or another HTTPS reverse proxy as described in [deployment precautions](./setup.md#deployment-precautions). Copy those settings into the environment file before starting the service.

Create `/etc/systemd/system/kuldeep.service`, replacing `youruser` with your user name:

```ini
[Unit]
Description=Kuldeep
After=network-online.target
Wants=network-online.target

[Service]
User=youruser
WorkingDirectory=/home/youruser/kuldeep
EnvironmentFile=/etc/kuldeep.env
ExecStart=/home/youruser/kuldeep/kuldeep
Restart=on-failure

[Install]
WantedBy=multi-user.target
```

Start it and watch the log:

```sh
sudo systemctl daemon-reload
sudo systemctl enable --now kuldeep
journalctl -u kuldeep -f
```

On first start in `personal` or `managed` mode, open Kuldeep in a browser and follow the first-run setup. If it asks for a setup token, find it in the log:

```sh
journalctl -u kuldeep --no-pager | grep -i -A2 token
```

Pressing Ctrl+C in `journalctl` only stops the log viewer, not Kuldeep. Use `sudo systemctl stop kuldeep`, `sudo systemctl start kuldeep`, or `sudo systemctl restart kuldeep` to manage the service, and `systemctl status kuldeep` to check it.

## next steps

Open the address configured in `KULDEEP_BASE_URL`, finish first-run setup, and add your accounts. See [Gmail and Google Workspace](./gmail.md) for Google accounts and [updating a Linux binary installation](./binary-updates.md) for upgrades and rollback.
