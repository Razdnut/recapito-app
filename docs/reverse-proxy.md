# Run Recapito behind a reverse proxy

Recapito serves plain HTTP and leaves HTTPS to a reverse proxy in front of it. The repository ships a configuration for four proxies. [`scripts/proxy-smoke.sh`](../scripts/proxy-smoke.sh) runs each of them against a Recapito container (see [testing these files](#testing-these-files)).

| Proxy | Files | Good fit |
| --- | --- | --- |
| [Caddy](#caddy) | [`deploy/compose.yaml`](../deploy/compose.yaml) with [`deploy/Caddyfile`](../deploy/Caddyfile), or [`deploy/systemd/Caddyfile`](../deploy/systemd/Caddyfile) | A new server. Caddy gets the certificate itself. This is the setup in [install](install.md). |
| [nginx](#nginx) | [`deploy/nginx/recapito.conf`](../deploy/nginx/recapito.conf) | A server that already runs nginx. |
| [Traefik](#traefik) | [`deploy/traefik/compose.yaml`](../deploy/traefik/compose.yaml) and [`.env.example`](../deploy/traefik/.env.example) | A Docker host that already runs Traefik, or a new one. |
| [Pangolin](#pangolin) | [`deploy/pangolin/blueprint.yaml`](../deploy/pangolin/blueprint.yaml) | A server with no public address, reached through a Pangolin server. |

## What every proxy must do

The supplied files already do all of this. Check the same points when you adapt them or use another proxy.

### Give Recapito its own host name

Serve Recapito at the root of a host name such as `push.example.com`, not under a path such as `/recapito/`. ntfy and Gotify senders expect their endpoints at the root of the server address they are given.

### Tell Recapito its public address

| Variable | Value |
| --- | --- |
| `RECAPITO_PUBLIC_URL` | The HTTPS address senders and phones use, such as `https://push.example.com`. Recapito puts it in webhook addresses and pairing codes. |
| `RECAPITO_SECURE_COOKIES` | `true` (the default). |
| `RECAPITO_TRUSTED_PROXIES` | The addresses the proxy connects to Recapito from. See below. |

Without `RECAPITO_PUBLIC_URL`, Recapito builds addresses from the request's `Host` header. It writes `https` only for a request that reached it over TLS, or that came from a trusted proxy with `X-Forwarded-Proto: https`.

### Let Recapito see each client's address

Recapito limits sign-in attempts and requests per client address. Behind a proxy every connection comes from the proxy, so without more configuration all clients share one budget. A few failed sign-ins from anywhere then lock every admin out for a while, and one busy client uses up the request budget of all others.

`RECAPITO_TRUSTED_PROXIES` names the proxies whose `X-Forwarded-For` and `X-Forwarded-Proto` headers Recapito believes. It takes a list of entries separated by commas or spaces:

| Entry | Example | Trusts |
| --- | --- | --- |
| An IP address | `127.0.0.1`, `::1` | That one address. |
| A CIDR range | `172.18.0.0/16` | Every address in the range. |
| `private` | `private` | Loopback and the private ranges `10.0.0.0/8`, `172.16.0.0/12`, `192.168.0.0/16` and `fc00::/7`. |

For a request from a trusted address, Recapito reads `X-Forwarded-For` from right to left and skips each trusted address. The first address left is the client. A request from any other address keeps its own address, and its forwarded headers are ignored. Recapito does not start with a bad entry: it names the variable and the entry, such as `"proxy.example.com" is not an IP address, CIDR range or "private"`.

Choose the entries this way:

- Proxy on the same machine, Recapito under systemd: `127.0.0.1,::1`. This is the value in [`deploy/systemd/recapito.env`](../deploy/systemd/recapito.env).
- Proxy and Recapito in containers on one Docker network: `private`. This is the value in the supplied Compose files. Only the proxy may reach Recapito's port on that network.
- Two proxies in a row, such as a CDN in front of nginx: list both, the CDN with its published ranges.

`private` is safe with the supplied files because each proxy replaces any `X-Forwarded-For` a client sends. If your proxy appends to the client's header instead, a client on your LAN could put any address in front of its own. Then list the proxy's exact address instead of `private`.

`RECAPITO_TRUST_FORWARDED_FOR=true` is the older switch. It takes the last `X-Forwarded-For` entry from any connection, so only use it when nothing but the proxy can reach Recapito. `RECAPITO_TRUSTED_PROXIES` replaces it when both are set.

### Pass streams through as they come

Two kinds of answers stay open: the admin event stream at `/api/v1/events/stream` (SSE) and ntfy subscriptions at `/{topic}/json`. Both send a heartbeat every 25 seconds (`RECAPITO_HEARTBEAT_SECONDS`) and the header `X-Accel-Buffering: no`. The proxy must:

- send each line on at once, so no response buffering and no compression for these paths;
- allow more time between bytes than the heartbeat interval.

Recapito has no WebSocket endpoint; the `/api/v1/events/ws` in the [private API](private-api.md) is planned, not built. No `Upgrade` settings are needed.

### Keep secrets out of proxy logs

Some credentials travel in the request itself:

- Webhook addresses carry their secret in the path: `/hooks/discord/<secret>`, `/hooks/slack/<secret>` and `/hooks/webhook/<secret>`. The Telegram format uses `/bot<secret>/`. Apprise uses `/notify/<secret>` or the `X-Apprise-Config-ID` header: a proxy that logs headers must leave that one out.
- Gotify senders may put their token in the query string (`/message?token=`), and ntfy senders their message text.
- The `Authorization`, `X-Gotify-Key` and `Cookie` headers carry credentials.

Recapito's own log holds only the route pattern, status and duration. Each supplied configuration removes or masks these fields in the proxy's log too, including requests the proxy answers itself while Recapito is down.

### Health checks

`GET /healthz` answers `{"status":"ok"}` without a credential and outside the rate limits. Point the proxy's health check at it.

While the database is locked by another process or its volume is full, it answers `503` with `{"status":"degraded"}` (see the [health endpoint](private-api.md#4-health-endpoint)). A proxy that routes on its health check then stops forwarding every request, the web app included, until storage recovers.

## Caddy

[Install](install.md#compose-with-caddy) walks through the Compose setup. For a binary under systemd, use [`deploy/systemd/Caddyfile`](../deploy/systemd/Caddyfile) with [`deploy/systemd/recapito.env`](../deploy/systemd/recapito.env).

- Caddy sets `X-Forwarded-For` to the address it accepted the connection from, unless you configure Caddy's own `trusted_proxies`.
- Its log filter deletes the request URI and the credential headers, in the access log and in Caddy's error log.
- Compression is on for everything except `/api/v1/events/*`, and `flush_interval -1` sends each line on at once.

## nginx

The file is for nginx 1.25.1 or later, because it uses `http2 on`. For an older nginx, remove that line and write `listen 443 ssl http2;`.

1. Get a certificate for your host name, for example with `certbot certonly --nginx -d push.example.com`.
2. Copy [`deploy/nginx/recapito.conf`](../deploy/nginx/recapito.conf) to `/etc/nginx/conf.d/recapito.conf`. Replace `push.example.com` and the certificate paths.
3. Point the `upstream` at Recapito. Under systemd, Recapito listens on `127.0.0.1:8080`, as in the file. For containers on one Docker network, use the Recapito container's name, such as `server recapito:8080;`.
4. Set `RECAPITO_PUBLIC_URL=https://push.example.com` and `RECAPITO_TRUSTED_PROXIES=127.0.0.1,::1` for Recapito. Use `private` when nginx runs in a container.
5. Run `nginx -t`, then reload nginx.

What the file does:

- It replaces the client's `X-Forwarded-For` with the connecting address, and sets `X-Forwarded-Proto`.
- `proxy_buffering off` sends stream lines on at once, and `proxy_read_timeout 90s` stays above the heartbeat.
- The `recapito` log format writes `/hooks/discord/REDACTED` instead of the webhook secret (`/notify/REDACTED` for Apprise, `/botREDACTED` for Telegram) and leaves out the query string. It logs no headers.
- The error log keeps only critical entries. nginx writes the whole request line into every error entry, secret path and query included, and has no setting to leave it out. An upstream failure still shows in the access log as `502` or `504`.
- `client_max_body_size 25m` lets senders attach files. With nginx's default of 1 MiB, an alert with a larger file would be refused.
- Port 80 answers `308`, which keeps the method and body, so a sender configured with `http://` still delivers.

The `map` and `log_format` lines must be at the `http` level, which is where nginx reads files in `conf.d`. If you include the file elsewhere, move those lines.

## Traefik

[`deploy/traefik/compose.yaml`](../deploy/traefik/compose.yaml) runs Recapito and Traefik, which gets the certificate from Let's Encrypt. Requires Docker Compose v2, a DNS name for your host, and ports 80 and 443 routed to it.

```bash
cd deploy/traefik
cp .env.example .env
# Edit .env: set RECAPITO_DOMAIN, ACME_EMAIL and RECAPITO_VERSION.
docker compose pull

read -rsp 'Admin password (12+ characters): ' PW; echo
printf '%s\n' "$PW" | docker compose run --rm -T --no-deps recapito set-admin-password admin
unset PW

docker compose up -d
```

If Traefik already runs on your host, copy the `recapito` service with its labels into your setup. Match the entry point (`websecure`) and certificate resolver (`letsencrypt`) names to yours, and put Recapito on a network Traefik watches.

- Traefik ignores `X-Forwarded-For` from clients unless the entry point's `forwardedHeaders.trustedIPs` lists them. Add a CDN or outer proxy there, not to Recapito.
- The access log can only keep or drop the request path, not mask part of it. The file's flags drop the path, the request headers and the query parameters; the host, status and timings stay. Use the same settings if you turn on the access log in your own Traefik.
- Traefik's default timeouts do not cut open streams: a 65-second stream passed in testing.
- The `recapito-hsts` middleware adds `Strict-Transport-Security`.

## Pangolin

[Pangolin](https://docs.pangolin.net/) runs Traefik on a server with a public address. It reaches the machine that runs Recapito through a site: a Newt tunnel to another machine, or a local site on the Pangolin server's own Docker network. The blueprint was tested with Pangolin 1.28.3.

1. In the Pangolin dashboard, create the site for the machine where Recapito runs, and note its identifier.
2. In [`deploy/pangolin/blueprint.yaml`](../deploy/pangolin/blueprint.yaml), replace `push.example.com` with a host name under one of your Pangolin domains, and `my-site` with the site identifier. Change `hostname` and `port` to the address at which the site reaches Recapito.
3. Paste the blueprint into **Settings > Blueprints > Create** and apply it.
4. Set `RECAPITO_PUBLIC_URL=https://push.example.com` for Recapito, and `RECAPITO_TRUSTED_PROXIES` to the address Pangolin's connections come from. On a local site this is Pangolin's Traefik on the Docker network, so `private` fits.
5. Under **Settings > General > Logs**, set **HTTP Request Log Retention** to **Disabled**, before Recapito gets any traffic. See below.

### The blueprint turns Pangolin's own sign-in off

The blueprint sets `sso-enabled: false`. Senders, phones and ntfy subscribers cannot complete a Pangolin sign-in, so with it on and no [bypass rules](#or-keep-the-sign-in-on-with-bypass-rules) they get Pangolin's login page instead of Recapito. Recapito checks a credential on every request and limits failed attempts per client address.

### Or keep the sign-in on, with bypass rules

If you want Pangolin's sign-in in front of the web app, leave it on and let phones and senders past it with rules. Open the resource's **Rules** tab, turn on **Enable Rules**, and add one rule for each path below, with action **Bypass Auth** and match type **Path**.

The Android app needs the first four of these, `/api/v1/attachments/*` to show and save files (from version 0.16.0), and the last one to create and delete integrations from the phone. Without them, webhooks can work while pairing fails, because the app gets Pangolin's sign-in instead of Recapito.

| Path | Used for |
| --- | --- |
| `/api/v1/devices/pair` | Pairing |
| `/api/v1/messages` | Fetching messages |
| `/api/v1/events/stream` | Real-time notifications |
| `/api/v1/device/me` | Unpairing the phone, and checking whether it may create integrations |
| `/api/v1/attachments/*` | Showing and saving attached files |
| `/api/v1/device/integrations` | Creating and deleting integrations from the phone |

Add only the senders you use:

| Path | Sender |
| --- | --- |
| `/hooks/*` | Slack, Discord and generic webhooks |
| `/message` | Gotify |
| `/notify/*` | Apprise |
| `/bot*/*` | Telegram |
| `/mytopic` and `/mytopic/json` | ntfy: publishing and subscribing, one pair for each topic |
| `/api/v1/ingest` | Recapito's own [ingest API](private-api.md#4a-shared-source-ingest) |

- Do not bypass `/api/*` or `/*`: that also opens the admin API and takes Pangolin's sign-in off it. Recapito still checks its own credential on every bypassed path.
- ntfy senders that publish JSON to the server's root address (`/`) are not covered by these rules. Publish to the topic's address instead.
- If pairing still fails, check that `RECAPITO_PUBLIC_URL` is your `https://` address, then create a new pairing code. The code contains that address, and the app accepts only HTTPS.

These paths were checked against the path matching code of Pangolin 1.28.3. `scripts/proxy-smoke.sh` tests the blueprint, with the sign-in off, and does not cover these rules.

### HTTP request logs store webhook secrets

Pangolin keeps an HTTP request log for each organization, 7 days by default for a new one. Each entry holds the request's full address. In testing, the log stored the Discord-format webhook secret and a Gotify query token. **Disabled** stops new entries for every resource in the organization; Pangolin can take up to five minutes to apply the change. To keep request logs for other resources, put Recapito in an organization of its own.

Disabling the log does not delete entries already written. If Recapito received traffic through Pangolin while the log was on, rotate the credential of each integration used that way, so the stored addresses stop working.

### Other points

- Pangolin's Traefik ignores `X-Forwarded-For` from clients and sets its own, as in the [Traefik](#traefik) section.
- Pangolin's installer leaves Traefik's access log off. If you turn it on, use the same field settings as in [Traefik](#traefik): `fields.names.RequestPath: drop` and `fields.headers.defaultMode: drop`.
- Pangolin's installer sets a 30-minute `readTimeout` on its HTTPS entry point, so open streams stay up.
- The blueprint adds `Strict-Transport-Security` with `response-headers`.

## Testing these files

`scripts/proxy-smoke.sh IMAGE [nginx|traefik|caddy|pangolin ...]` starts each named proxy with its supplied file, a Recapito container from `IMAGE`, and two client containers on a network with public-looking addresses. For each proxy it checks:

- HTTPS health, the `Strict-Transport-Security` header and the web app;
- that a client forging `X-Forwarded-For` gets no extra sign-in attempts, and another client keeps its own budget;
- that an ntfy subscription with compression accepted receives a message within seconds;
- that an event stream held open for 65 seconds still delivers a new message;
- that no webhook secret, query token, credential header or source credential reaches the proxy's or Recapito's logs, including while Recapito is stopped. For Pangolin this covers its database.

The Pangolin run uses a local site, so it does not cover a Newt tunnel. Each proxy takes about two minutes. See [development](development.md) for the requirements.

[Back to the documentation index](README.md)
