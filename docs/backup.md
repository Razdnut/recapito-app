# Backup, restore, update, and rollback

Take a SQLite snapshot with `recapito backup`, not by copying the active `.db` file. SQLite can have committed data in the write-ahead log that a file copy misses. The backup command takes a consistent, integrity-checked snapshot while Recapito is running. It creates named snapshot files with mode `0600`; if you redirect stdout, your shell controls the destination's permissions.

## Back up Compose

Run in the directory containing `compose.yaml`:

```bash
(
  umask 077
  mkdir -p backups
  file=$(mktemp backups/recapito-XXXXXX.partial) || exit 1
  if docker compose exec -T recapito recapito backup - > "$file"; then
    snapshot="$(basename "$file" .partial).db"
    mv "$file" "backups/$snapshot" && printf 'Backup: backups/%s\n' "$snapshot"
  else
    rm -f "$file"
    exit 1
  fi
)
```

When `-` is used, stdout is the SQLite snapshot and stderr holds status and errors. Keep successful snapshots on another machine or backup service as well; protect them as you would the [live database](security.md#treat-backups-as-sensitive).

## Restore Compose

Replace `recapito-XXXXXX.db` below with the snapshot you intend to restore. The next startup will use the state from that snapshot, not messages added afterwards.

```bash
docker compose stop recapito &&
  docker compose run --rm -T --no-deps recapito restore - < backups/recapito-XXXXXX.db &&
  docker compose up -d recapito
```

`restore` checks integrity and the Recapito schema before replacing the database. It refuses snapshots with a schema newer than the running binary supports. It moves the old database and its SQLite sidecars aside with a `.pre-restore-<time>` suffix. Restore only with the server stopped. Keep the old files until you have verified `/healthz`, signed in, and checked a known message and its sender. A restore also restores the old credentials and retention settings; review them before reopening the service to other machines.

## Back up and restore systemd

The supplied `recapito-backup.timer` writes daily snapshots to `/var/lib/recapito/backups` and removes matching snapshots older than 14 days. Check it with `systemctl list-timers recapito-backup.timer` and `journalctl -u recapito-backup.service`. To take a snapshot now, run `sudo systemctl start recapito-backup.service` and confirm that a new file exists. Copy snapshots off the host separately.

Stop the service before restoring and run the restore command as the service user to keep ownership correct:

```bash
sudo systemctl stop recapito.service &&
  sudo -u recapito env RECAPITO_DB=/var/lib/recapito/recapito.db \
    /usr/local/bin/recapito restore /var/lib/recapito/backups/REPLACE-WITH-SNAPSHOT.db &&
  sudo systemctl start recapito.service
```

If restore fails validation, inspect the error before restarting. Restore drills should use a separate volume or state directory rather than the live database.

## Update and roll back

The release after 0.2.0 adds the generic webhook and changes the database. Back up before installing it: once it has started, 0.2.0 and older refuse the database. Version 0.9.0 changes the database again: once it has started, 0.8.0 and older refuse it. Version 0.16.0 changes it too, to keep attached files: 0.15.0 and older refuse it afterwards. From then on a backup includes the files, so it can grow up to the storage limit.

1. Take a backup and record the current version. For Compose, use `docker compose exec recapito recapito version`; for systemd, use `/usr/local/bin/recapito version`.
2. For Compose, select the new tag. In a folder written by `deploy/generate-compose.sh`, run it again with `--force`, the same `--out` and `--data`, and the new `--version`; for the `deploy/` example, set `RECAPITO_VERSION` in `.env`. Then run `docker compose pull recapito && docker compose up -d recapito`. For systemd, save the old binary, install the new one, then restart `recapito.service`.
3. Check `/healthz`, sign in, and confirm a test delivery on the new version.
4. If you have to roll back, select the old image tag or reinstall the saved old binary and restart. If startup reports that the database schema is newer than the binary supports, stop Recapito and restore the pre-update snapshot with the old version selected. You will lose changes made after that snapshot.
