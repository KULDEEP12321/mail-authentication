# Updating a Linux binary installation

Updating a binary installation means replacing the `kuldeep` executable while keeping its configuration and data. The commands below assume the [Linux service](./linux-service.md), with the binary in `~/kuldeep`, configuration in `/etc/kuldeep.env`, and the default `~/kuldeep/data` directory. Adjust these paths if yours differ.

Back up first. Once a newer version has updated the database, an older version can't open it, so the backup is your only way back.

Build the new version from its source checkout with `task release`. Copy the resulting `dist/kuldeep` to `~/kuldeep.new` on the target host.


Then stop Kuldeep, back up, and replace the executable. The `&&` stops the chain at the first failed step, so the binary isn't replaced when the backup fails:

```sh
sudo systemctl stop kuldeep
BACKUP=~/kuldeep-backup-$(date +%Y%m%d-%H%M%S)
mkdir "$BACKUP" &&
  cp -a ~/kuldeep/data "$BACKUP/data" &&
  sudo cp -p /etc/kuldeep.env "$BACKUP/kuldeep.env" &&
  cp -p ~/kuldeep/kuldeep ~/kuldeep/kuldeep.old &&
  cp ~/kuldeep.new ~/kuldeep/kuldeep &&
  sudo systemctl start kuldeep
```

If a step fails, Kuldeep stays stopped. Fix the problem and run the block again, or start the old version with `sudo systemctl start kuldeep` (if the last copy failed, copy `kuldeep.old` back to `kuldeep` first).

Wait for Kuldeep to come up; migrations can make the first start take longer:

```sh
for i in $(seq 60); do curl -fsS http://127.0.0.1:8090/readyz && break; sleep 2; done
```

It prints `ok` once Kuldeep is ready. If it doesn't, check `journalctl -u kuldeep -n 50`.

To roll back, stop Kuldeep, restore the matching `data/` backup, configuration, and `kuldeep.old` executable, then start it again. Keep the failed version's data separately until you have verified the restore. For Docker upgrades, use the [Docker guide](./setup.md#docker).
