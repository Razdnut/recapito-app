# Install, update, back up and restore

Recapito is one program: the Go server with the admin web app inside it. It keeps everything in one SQLite file. You run it either as a container (recommended) or as a binary under systemd, and put a reverse proxy in front for HTTPS. Both ways need a host name that points at the machine, with ports 80 and 443 reachable.

The image is Alpine-based, about 30 MB, built for `linux/amd64` and `linux/arm64`, and runs as a non-root user with a read-only root file system. Its only writable path is the `/data` volume.

## Container with Compose and Caddy

`deploy/compose.yaml` starts Recapito and Caddy. Caddy gets and renews the certificate.

```bash
mkdir recapito && cd recapito
# copy deploy/compose.yaml, deploy/Caddyfile and deploy/.env.example from this repository
cp .env.example .env        # set RECAPITO_DOMAIN, and pin RECAPITO_VERSION
```

**First run.** Set the single admin account's password. It is read from standard input, so it is not in the process list or the container's arguments.

```bash
read -rsp 'Admin password (12+ characters): ' PW; echo
printf '%s\n' "$PW" | docker compose run --rm -T recapito set-admin-password admin
unset PW
docker compose up -d
docker compose ps          # recapito shows "healthy" once /healthz answers
```

Open `https://<RECAPITO_DOMAIN>/`, sign in as `admin`, and create integrations. The credential is shown once.

### What the Caddy configuration does

- **HTTPS** with an automatic certificate and a Strict-Transport-Security header.
- **Long connections.** The event stream is forwarded without buffering (`flush_interval -1`) and without an upstream timeout, so a phone's connection stays open for as long as both ends keep it. Compression is off for the stream. WebSocket upgrades pass through Caddy unchanged; the server's own event stream is SSE today, with the WebSocket fallback still to come ([server-core.md](server-core.md)). A `caddy reload` or restart closes open streams; phones reconnect and catch up from their cursor.
- **Masked secret paths.** Webhook addresses hold their secret in the path (`/hooks/...`) and ntfy and Gotify clients may send tokens in the query string. The Caddyfile deletes the request URI and the `Authorization`, `Cookie` and `X-Gotify-Key` headers from every log line, including Caddy's own error log. The server never logs paths, queries, headers or bodies either ([server-core.md](server-core.md#logs)).
- **Client address.** Caddy sets `X-Forwarded-For`; Compose turns on `RECAPITO_TRUST_FORWARDED_FOR` so rate limits see the sender. Do not publish the Recapito port directly when that is on.

### Update

Updates always start from a backup, because a new version may migrate the database, and an older version refuses a newer schema (it stops with a message rather than guess).

```bash
mkdir -p backups
docker compose exec -T recapito recapito backup - > backups/before-update-$(date -u +%Y%m%dT%H%M%SZ).db
# set RECAPITO_VERSION=<new tag> in .env
docker compose pull recapito && docker compose up -d recapito
docker compose exec recapito recapito version
docker compose ps
```

### Roll back

If the new version is wrong, set `RECAPITO_VERSION` back and start it.

```bash
# .env: RECAPITO_VERSION=<previous tag>
docker compose up -d recapito
```

If the new version had already migrated the database, the old one refuses to start with "database schema version N is newer". Then restore the pre-update backup (below) while the old version is selected. Messages received after that backup are lost, which is why retention is short and the backup comes first.

### Back up

`backup` writes one consistent snapshot while the server is running and writes; copying the `.db` file by hand can miss data still in the write-ahead log. The snapshot is integrity-checked before it is accepted, and the file has mode 0600.

```bash
docker compose exec -T recapito recapito backup - > backups/recapito-$(date -u +%Y%m%dT%H%M%SZ).db
```

Standard output is the SQLite file; status text goes to standard error. Run it from cron or a systemd timer on the host, and copy the files off the machine. The database holds message text and credential hashes (never plaintext credentials), so encrypt backups you store elsewhere, for example with `age` or `gpg`. Try a restore now and then.

### Restore

```bash
docker compose stop recapito
docker compose run --rm -T --no-deps recapito restore - < backups/recapito-20260101T030000Z.db
docker compose up -d recapito
```

`restore` checks the file (integrity, Recapito schema, not newer than this version), then puts it in place. The database it replaces is kept beside it as `recapito.db.pre-restore-<time>` (with its `-wal` and `-shm` files) in the volume; delete it once you are sure. Stop the server first: restoring under a running server is not supported.

## Binary with systemd

Download the binary for your architecture from a release, or build it with `make build` (needs Go and Node), and install it as `/usr/local/bin/recapito`. The service runs as its own system user, with the database in `/var/lib/recapito` (mode 0700).

```bash
sudo useradd --system --home-dir /var/lib/recapito --shell /usr/sbin/nologin recapito
sudo install -m 0755 server/bin/recapito /usr/local/bin/recapito
sudo install -d /etc/recapito
sudo install -m 0640 deploy/systemd/recapito.env /etc/recapito/recapito.env   # edit RECAPITO_PUBLIC_URL
sudo install -m 0644 deploy/systemd/recapito.service deploy/systemd/recapito-backup.service \
  deploy/systemd/recapito-backup.timer /etc/systemd/system/
sudo install -d -o recapito -g recapito -m 0700 /var/lib/recapito
```

**First run.** Set the password as the service user, so the database file belongs to it:

```bash
read -rsp 'Admin password (12+ characters): ' PW; echo
printf '%s\n' "$PW" | sudo -u recapito env RECAPITO_DB=/var/lib/recapito/recapito.db \
  /usr/local/bin/recapito set-admin-password admin
unset PW
sudo systemctl daemon-reload
sudo systemctl enable --now recapito.service recapito-backup.timer
systemctl status recapito
```

Install Caddy from your distribution, use `deploy/systemd/Caddyfile` (replace the host name) as `/etc/caddy/Caddyfile`, and `sudo systemctl reload caddy`. It has the same long-connection and log-masking settings as the container setup.

- **Update:** `sudo -u recapito env RECAPITO_DB=/var/lib/recapito/recapito.db recapito backup /var/lib/recapito/backups/before-update.db`, keep the old binary (`sudo cp /usr/local/bin/recapito /usr/local/bin/recapito.prev`), install the new one over `/usr/local/bin/recapito`, `sudo systemctl restart recapito`, then `recapito version`.
- **Roll back:** `sudo systemctl stop recapito`, `sudo mv /usr/local/bin/recapito.prev /usr/local/bin/recapito`, `sudo systemctl start recapito`. If it reports a newer schema, restore the pre-update backup first.
- **Backup:** `recapito-backup.timer` takes a snapshot daily into `/var/lib/recapito/backups` and deletes copies older than 14 days. Copy them off the machine and encrypt them there.
- **Restore:** `sudo systemctl stop recapito`, then `sudo -u recapito env RECAPITO_DB=/var/lib/recapito/recapito.db recapito restore /var/lib/recapito/backups/<file>.db`, then `sudo systemctl start recapito` and `systemctl status recapito`. Running it as the service user keeps the file ownership right.

## Checking that it works

- `docker compose ps` or `systemctl status recapito` shows it running; the container reports `healthy`.
- `curl https://<domain>/healthz` answers `{"status":"ok"}`.
- Create an integration, send the example curl from its screen, and see the message in its history.

## Image publishing

`.github/workflows/image.yml` builds the image for `linux/amd64` and `linux/arm64`. On a pull request it builds both without publishing and runs `scripts/smoke-image.sh`; on `main` it publishes `ghcr.io/<owner>/recapito:latest` and `:sha-…`, and a `v*` tag publishes `:<version>` and `:<major>.<minor>`. The first publish creates a private package: set it public under the repository's package settings if others pull it without signing in.

`scripts/smoke-image.sh OLD_IMAGE NEW_IMAGE` runs the whole path on one machine with Docker: first run, HTTPS through the real Caddyfile, a stream that stays open while a message arrives, log masking of a secret path, query token and bearer token, a backup from the running container, update, rollback and a restore.

## Not covered here

Encrypting backups, off-site copies, monitoring and a host's firewall are yours to set up. Webhook paths for the Discord and Slack receivers (`/hooks/...`) are masked by the Caddyfile.
