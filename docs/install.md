# Install Recapito

The Go server serves the embedded admin web app and keeps its state in one SQLite database. Use the [loopback Docker quick start](../README.md#quick-start) to try it on one machine. For senders on other machines, use HTTPS and a stable hostname.

## Image access and local build

The [container workflow](../.github/workflows/image.yml) publishes the Alpine image to `ghcr.io/razdnut/recapito-app` for `linux/amd64` and `linux/arm64`. `latest` follows successful builds of `main`, and each build also gets a `sha-<commit>` tag. Version tags such as `0.2.0` and `0.2` come from the [Release workflow](releasing.md) when a version is tagged. Pin an existing version or digest for repeatable deployments. The image runs as UID and GID `10001`; the Compose config makes its filesystem read-only except for mounted data.

The package is public, so pulling needs no sign-in. If your registry setup still asks for one, follow [GitHub's GHCR sign-in instructions](https://docs.github.com/en/packages/working-with-a-github-packages-registry/working-with-the-container-registry#authenticating-to-the-container-registry). Do not put a GitHub token in `compose.yaml` or `.env`.

To try the image built from your checkout, install Docker with Buildx and run `make image` from the repository root. This produces `recapito:dev` for the local architecture. Use `IMAGE=recapito:dev` in the quick start.

## Compose with Caddy

Requires Docker Compose v2 and a DNS name pointing at your host. For Caddy to obtain a public certificate with the supplied configuration, route inbound TCP ports 80 and 443 to it. Run the following from the checked-out repository in Bash, with your own domain:

```bash
deploy/generate-compose.sh --domain push.example.com --out ~/recapito
cd ~/recapito
docker compose pull

read -rsp 'Admin password (12+ characters): ' PW; echo
printf '%s\n' "$PW" | docker compose run --rm -T --no-deps recapito set-admin-password admin
unset PW

docker compose up -d
docker compose ps
```

Open `https://<domain>/`, sign in as `admin`, and [verify a delivery](admin-webapp.md#verify-a-delivery). `curl --fail https://<domain>/healthz` should return `{"status":"ok"}` after startup. If it does not, see [troubleshooting](troubleshooting.md).

The generator writes `compose.yaml` with your values filled in and a copy of the [Caddyfile](../deploy/Caddyfile) into the output folder, so that folder needs no `.env`. It builds `compose.yaml` from [`deploy/compose.yaml`](../deploy/compose.yaml) and adds no other settings. It also creates the data folder and gives it to UID and GID `10001`, the user the image runs as. Run `deploy/generate-compose.sh --help` for all options:

| Option | Default | Meaning |
| --- | --- | --- |
| `--domain` | required | Public host name. Caddy obtains its certificate, and Recapito shows it in sender and phone addresses. |
| `--port` | `443` | HTTPS port that people and senders use. Port 80 stays published for the certificate and the redirect to HTTPS. |
| `--data` | `<out>/data` | Host folder for the SQLite database. It must be empty unless UID `10001` can already write to it. |
| `--out` | `./recapito` | Folder that receives `compose.yaml` and `Caddyfile`. |
| `--version` | `latest` | Image tag. Pin an existing version for repeatable updates and rollbacks. |
| `--image` | `ghcr.io/razdnut/recapito-app` | Image name without the tag, such as `recapito` with `--version dev` for a [local build](#image-access-and-local-build). |
| `--force` | off | Replace an existing `compose.yaml` and `Caddyfile`. The data folder is never emptied. |

With a port other than 443, people and senders use `https://<domain>:<port>/`. Caddy then obtains the certificate through port 80 only, so port 80 must still reach the host. As a regular user, the generator sets the folder's owner from a short-lived container, which needs the image to be available. If it cannot, it prints a `sudo install` command that creates the folder with the right owner.

To change a value later, run the generator again with `--force` and the same `--out` and `--data`, then `docker compose up -d`. To configure the example in place instead, copy `deploy/.env.example` to `deploy/.env`, set `RECAPITO_DOMAIN` and any optional values it lists, and run the same commands from `deploy/`.

Caddy terminates HTTPS, forwards the SSE stream without buffering, and removes secret-bearing fields from its logs. Recapito only exposes its internal port to the Compose network. Do not publish that port directly: the Compose config trusts forwarded client addresses from private addresses (`RECAPITO_TRUSTED_PROXIES: private`) on the assumption that Caddy is the only proxy to Recapito. To use nginx, Traefik or Pangolin instead, see [reverse proxy](reverse-proxy.md).

`docker compose down` stops both services while keeping their data. Do not use `docker compose down -v` unless you intend to delete Caddy's state and, with the `deploy/` example's named volume, the database. A data folder from the generator is never removed by Compose.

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

Edit `/etc/recapito/recapito.env` and set `RECAPITO_PUBLIC_URL` to your HTTPS URL. Install `deploy/systemd/Caddyfile` at `/etc/caddy/Caddyfile`, replacing the example hostname with yours, then validate and reload Caddy as appropriate for your host. For nginx instead of Caddy, follow [reverse proxy](reverse-proxy.md#nginx).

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
- [Run behind nginx, Traefik or Pangolin](reverse-proxy.md)
- [Back up before changing versions](backup.md#update-and-roll-back)
- [Connect your first sender](protocols.md)
