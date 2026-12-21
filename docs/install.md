# Install Recapito

The Go server serves the embedded admin web app and keeps its state in one SQLite database. Use the [loopback Docker quick start](../README.md#quick-start) to try it on one machine. For senders on other machines, use HTTPS and a stable hostname.

## Image access and local build

The [container workflow](../.github/workflows/image.yml) publishes the Alpine image to `ghcr.io/razdnut/recapito` for `linux/amd64` and `linux/arm64`. `latest` follows successful builds of `main`; the workflow also emits SHA tags and version tags for matching releases. Pin an existing version or digest for repeatable deployments. The image runs as UID and GID `10001`; the Compose config makes its filesystem read-only except for mounted data.

If pulling the package requires authentication, use a GitHub account with package read access and follow [GitHub's GHCR sign-in instructions](https://docs.github.com/en/packages/working-with-a-github-packages-registry/working-with-the-container-registry#authenticating-to-the-container-registry). Do not put a GitHub token in `compose.yaml` or `.env`.

To try the image built from your checkout, install Docker with Buildx and run `make image` from the repository root. This produces `recapito:dev` for the local architecture. Use `IMAGE=recapito:dev` in the quick start.

## Compose with Caddy

Requires Docker Compose v2 and a DNS name pointing at your host. For Caddy to obtain a public certificate with the supplied configuration, route inbound TCP ports 80 and 443 to it. Run the following from the checked-out repository in Bash:

```bash
cd deploy
cp .env.example .env
# Edit .env: set RECAPITO_DOMAIN and select an available RECAPITO_VERSION.
docker compose pull

read -rsp 'Admin password (12+ characters): ' PW; echo
printf '%s\n' "$PW" | docker compose run --rm -T --no-deps recapito set-admin-password admin
unset PW

docker compose up -d
docker compose ps
```

Open `https://<RECAPITO_DOMAIN>/`, sign in as `admin`, and [verify a delivery](admin-webapp.md#verify-a-delivery). `curl --fail https://<RECAPITO_DOMAIN>/healthz` should return `{"status":"ok"}` after startup. If it does not, see [troubleshooting](troubleshooting.md).

Caddy terminates HTTPS, forwards the SSE stream without buffering, and removes secret-bearing fields from its logs. Recapito only exposes its internal port to the Compose network. Do not publish that port directly: the Compose config enables forwarded client addresses on the assumption that Caddy is the only proxy to Recapito. See [security](security.md) before substituting a proxy.

`docker compose down` stops both services while keeping their volumes. Do not use `docker compose down -v` unless you intend to delete the database and Caddy's state.

## Binary with systemd

Build from a checkout with `make build` (requires the versions in [development](development.md#prerequisites)). The binary is `server/bin/recapito`. The supplied service runs as a dedicated system user and binds to loopback; Caddy listens on the network. The example below assumes a Linux host with systemd, Caddy installed through the OS package manager, and administrative access.

```bash
sudo useradd --system --home-dir /var/lib/recapito --shell /usr/sbin/nologin recapito
sudo install -m 0755 server/bin/recapito /usr/local/bin/recapito
sudo install -d /etc/recapito
sudo install -m 0640 deploy/systemd/recapito.env /etc/recapito/recapito.env
sudo install -m 0644 deploy/systemd/recapito.service deploy/systemd/recapito-backup.service \
  deploy/systemd/recapito-backup.timer /etc/systemd/system/
sudo install -d -o recapito -g recapito -m 0700 /var/lib/recapito
```

Edit `/etc/recapito/recapito.env` and set `RECAPITO_PUBLIC_URL` to your HTTPS URL. Install `deploy/systemd/Caddyfile` at `/etc/caddy/Caddyfile`, replacing the example hostname with yours. Validate and reload Caddy as appropriate for your host.

```bash
read -rsp 'Admin password (12+ characters): ' PW; echo
printf '%s\n' "$PW" | sudo -u recapito env RECAPITO_DB=/var/lib/recapito/recapito.db \
  /usr/local/bin/recapito set-admin-password admin
unset PW

sudo systemctl daemon-reload
sudo systemctl enable --now recapito.service recapito-backup.timer
systemctl status recapito.service
```

Verify `/healthz` through HTTPS, then sign in and [verify a delivery](admin-webapp.md#verify-a-delivery). The timer keeps local snapshots; [copy them off the host and test restore](backup.md).

## Next steps

- [Configure retention, addresses, and request limits](server-core.md#configuration)
- [Back up before changing versions](backup.md#update-and-roll-back)
- [Connect your first sender](protocols.md)
