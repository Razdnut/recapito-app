<div align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/brand/recapito-logo-dark.svg">
    <img src="docs/brand/recapito-logo.svg" alt="Recapito" width="270">
  </picture>
  <p><strong>A self-hosted inbox for alerts from your tools.</strong></p>
  <p>
    <a href="https://github.com/Razdnut/recapito-app/actions/workflows/ci.yml"><img src="docs/images/badge-checks.svg" alt="CI workflow"></a>
    <a href="https://github.com/Razdnut/recapito-app/actions/workflows/image.yml"><img src="docs/images/badge-alpine.svg" alt="Alpine image workflow"></a>
  </p>
  <p><a href="#quick-start">Quick start</a> · <a href="#docker-compose">Docker Compose</a> · <a href="#sender-compatibility">Compatibility</a> · <a href="docs/README.md">Documentation</a> · <a href="#license">License</a> · <a href="#in-italiano">Italiano</a></p>
</div>

Recapito receives alerts from tools that let you configure a destination URL. Point them at your server, then see what arrived in the admin web app. Nothing is forwarded to Discord or Slack.

- **One server:** The Go binary embeds the admin web app and stores messages in a local SQLite database. Run it on its own or in the Alpine image for `linux/amd64` and `linux/arm64`.
- **Credentials per integration:** Create or disable a sender, rotate its credential, and review its recent deliveries from the browser.
- **Storage you control:** Choose how long messages are kept and how much space they use, take consistent snapshots while the server is running, and restore them with the same executable.

## Quick start

Try the Alpine image on your machine with Docker and Bash. The admin interface and receiver endpoints will only be reachable from the Docker host. If the pull fails, follow [registry access or local build](docs/install.md#image-access-and-local-build).

```bash
IMAGE=ghcr.io/razdnut/recapito-app:latest
docker volume create recapito-data

read -rsp 'Admin password (12+ characters): ' PW; echo
printf '%s\n' "$PW" | docker run --rm -i \
  --mount source=recapito-data,target=/data \
  "$IMAGE" set-admin-password admin
unset PW

docker run -d --name recapito --read-only --cap-drop ALL \
  --security-opt no-new-privileges:true \
  --mount source=recapito-data,target=/data \
  -p 127.0.0.1:8080:8080 \
  -e RECAPITO_SECURE_COOKIES=false \
  "$IMAGE"
curl --fail --retry 5 --retry-all-errors http://127.0.0.1:8080/healthz
```

Once the health check returns `{"status":"ok"}`, open <http://127.0.0.1:8080> and sign in as `admin`. Create an integration, copy its credential before leaving the page, then use **Send test message** and check **History**. To verify a real sender, use the [receiver example for its protocol](docs/protocols.md).

`docker stop recapito` stops the server but keeps its database. For other machines or devices, use the [Compose setup with HTTPS](#docker-compose) below instead of exposing this HTTP setup.

## Docker Compose

Copy this into a `compose.yaml` in an empty folder. It runs Recapito behind Caddy, which gets the HTTPS certificate for your domain. You need Docker Compose 2.23.1 or later, a DNS name pointing at the machine, and ports 80 and 443 reachable.

```yaml
services:
  recapito:
    image: ghcr.io/razdnut/recapito-app:${RECAPITO_VERSION:-latest}
    restart: unless-stopped
    environment:
      RECAPITO_PUBLIC_URL: https://${RECAPITO_DOMAIN:?set RECAPITO_DOMAIN in .env}
      RECAPITO_TRUSTED_PROXIES: private   # Caddy is the only way in
    volumes:
      - recapito-data:/data
    read_only: true
    cap_drop: [ALL]
    security_opt: ["no-new-privileges:true"]

  caddy:
    image: caddy:2-alpine
    restart: unless-stopped
    depends_on: [recapito]
    ports:
      - "80:80"
      - "443:443"
      - "443:443/udp"
    configs:
      - source: caddyfile
        target: /etc/caddy/Caddyfile
    volumes:
      - caddy-data:/data
      - caddy-config:/config

configs:
  caddyfile:
    # The filters keep secrets in addresses and headers out of Caddy's logs.
    content: |
      {
        log {
          format filter {
            wrap console
            request>uri delete
            request>headers>Authorization delete
            request>headers>Cookie delete
            request>headers>X-Gotify-Key delete
            request>headers>X-Apprise-Config-Id delete
          }
        }
      }
      ${RECAPITO_DOMAIN} {
        log {
          output stdout
          format filter {
            wrap json
            request>uri delete
            request>headers>Authorization delete
            request>headers>Cookie delete
            request>headers>X-Gotify-Key delete
            request>headers>X-Apprise-Config-Id delete
          }
        }
        header Strict-Transport-Security "max-age=31536000"
        @compressible not path /api/v1/events/*
        encode @compressible zstd gzip
        reverse_proxy recapito:8080 {
          flush_interval -1
        }
      }

volumes:
  recapito-data:
  caddy-data:
  caddy-config:
```

Next to it, create a `.env` file with your domain:

```bash
RECAPITO_DOMAIN=push.example.com
```

Then set the admin password and start:

```bash
read -rsp 'Admin password (12+ characters): ' PW; echo
printf '%s\n' "$PW" | docker compose run --rm -T --no-deps recapito set-admin-password admin
unset PW
docker compose up -d
```

Open `https://<your domain>` and sign in as `admin`.

**With your own reverse proxy** (nginx, Traefik, Pangolin), use this instead and follow the [reverse proxy guide](docs/reverse-proxy.md), which also covers keeping secrets out of its logs:

```yaml
services:
  recapito:
    image: ghcr.io/razdnut/recapito-app:${RECAPITO_VERSION:-latest}
    restart: unless-stopped
    ports:
      - "127.0.0.1:8080:8080"
    environment:
      RECAPITO_PUBLIC_URL: ${RECAPITO_PUBLIC_URL:?set RECAPITO_PUBLIC_URL in .env}
      RECAPITO_TRUSTED_PROXIES: ${RECAPITO_TRUSTED_PROXIES:-private}
    volumes:
      - recapito-data:/data
    read_only: true
    cap_drop: [ALL]
    security_opt: ["no-new-privileges:true"]

volumes:
  recapito-data:
```

Put `RECAPITO_PUBLIC_URL=https://push.example.com` in `.env`; the password and start commands are the same.

## Environment variables

The admin password is not a variable: set it with the `set-admin-password` command above.

### Required

| Variable | When | Example |
| --- | --- | --- |
| `RECAPITO_DOMAIN` | Compose with Caddy | `push.example.com` |
| `RECAPITO_PUBLIC_URL` | Compose with your own proxy | `https://push.example.com` |

The server itself starts without any variable. The two above are required by the Compose files.

### Optional

The Compose files above read `RECAPITO_VERSION` (default `latest`, which follows `main`; set a release such as `0.5.0` to pin it). Every other variable below goes under `environment:` of the `recapito` service; setting it only in `.env` has no effect.

| Variable | Default | Meaning |
| --- | --- | --- |
| `RECAPITO_PUBLIC_URL` | from the request | Address shown to senders and put in phone pairing codes. |
| `RECAPITO_TRUSTED_PROXIES` | empty | Proxies whose forwarded client address is believed: IPs, CIDR ranges or `private`. |
| `RECAPITO_SECURE_COOKIES` | `true` | Set `false` only to try it over plain HTTP. |
| `RECAPITO_TRUST_FORWARDED_FOR` | `false` | Older switch, ignored when `RECAPITO_TRUSTED_PROXIES` is set. |
| `RECAPITO_ADDR` | `:8080` | Listen address inside the container. Leave it. |
| `RECAPITO_DB` | `/data/recapito.db` | Database file (`recapito.db` outside the image). Leave it. |
| `RECAPITO_MAX_BODY_BYTES` | `65536` | Largest request from a sender, attached files excluded. |
| `RECAPITO_SOURCE_RATE_PER_MIN` / `RECAPITO_SOURCE_BURST` | `120` / `30` | Messages per minute and burst for each integration. |
| `RECAPITO_IP_RATE_PER_MIN` / `RECAPITO_IP_BURST` | `600` / `120` | Requests per client address. An IPv6 client counts as its /64 network. |
| `RECAPITO_READER_RATE_PER_MIN` / `RECAPITO_READER_BURST` | `300` / `60` | Requests per signed-in admin or phone. |
| `RECAPITO_LOGIN_RATE_PER_MIN` / `RECAPITO_LOGIN_BURST` | `20` / `10` | Login attempts per client address. |
| `RECAPITO_MAX_VERIFICATIONS` | `4` | Password checks at once. |
| `RECAPITO_MAX_CONNECTIONS` | `1000` | Open connections. |
| `RECAPITO_MAX_STREAMS` / `RECAPITO_MAX_STREAMS_PER_CLIENT` | `200` / `3` | Live event streams, in total and per client. |
| `RECAPITO_HEARTBEAT_SECONDS` | `25` | Heartbeat of the live stream. |
| `RECAPITO_SECURITY_ALERTS` | `true` | Tell the phones about an admin sign-in, a new phone and repeated failed attempts. |

How long messages are kept (7 days) and how much space they use (256 MiB) are set on the **Settings** page, not with variables. See [configuration](docs/server-core.md#configuration).

## Sender compatibility

| Format | What Recapito accepts | Evidence and limits |
| --- | --- | --- |
| **ntfy** | Text or JSON publish, plus polling and streaming on `/{topic}/json` | Fixtures from ntfy **2.38.4**. Uploaded files are kept and shown. Delays and actions are noted in the message, not carried out. No ntfy SSE/raw/WebSocket endpoints. |
| **Gotify** | `POST /message` with an application token | Fixtures from Gotify **3.2.0**. No app management or Gotify client stream. |
| **Discord webhook** | Custom URL with text and a subset of embeds | Recorded sender tests with Kuma, Grafana, Home Assistant `rest_command`, and curl. Files are kept and shown. Threads and interactive components are noted, not shown. |
| **Slack webhook** | Custom URL with text, selected blocks, and legacy attachments | Recorded sender tests with the same tools. Unsupported blocks may fall back to text; no Slack account, OAuth, or interactive actions. Also takes Mattermost and Rocket.Chat incoming webhooks, tested with their documented examples. |
| **Any webhook** | JSON, form or text on a secret address, with fields you pick from the last payload | Tested with real Alertmanager **0.28.1**. No template language. |
| **Apprise** | An `apprise://` address, for tools that already send through Apprise | Tested with the real `apprise` **2.4.0** client. Messages are kept, not forwarded. |
| **Telegram format** | Bot API `sendMessage`, for tools that let you change the server address | Tested with real Alertmanager **0.28.1** and `python-telegram-bot`. It never talks to Telegram. |

See the [versioned compatibility matrix](docs/compatibility-matrix.md) for what each sender test exercised. This is not a drop-in replacement for any of the upstream servers or official clients. The [Recapito Android app](docs/android.md#pair-with-your-server) pairs with your server and receives notifications from your integrations.

## Admin web app

![Recapito admin app with four enabled integrations on the left and a form for adding another on the right](docs/images/integrations.png)

The **Integrations** screen shows the last delivery time for each sender and lets you add another. Open an integration to see its retained messages or rotate its credential.

## Documentation

| Get started | Operate and maintain | Reference |
| --- | --- | --- |
| [Install with Docker or systemd](docs/install.md) | [Back up, update, and restore](docs/backup.md) | [Private API and device endpoints](docs/private-api.md) |
| [Connect a sender](docs/protocols.md) | [Secure your deployment](docs/security.md) | [Message model and priorities](docs/message-model.md) |
| [Use the admin web app](docs/admin-webapp.md) | [Troubleshoot](docs/troubleshooting.md) | [Install and pair the Android app](docs/android.md) |
| [Run behind nginx, Traefik, Caddy or Pangolin](docs/reverse-proxy.md) | | [Android core: pairing, connection, store](docs/android-core.md) |

Start with the [documentation index](docs/README.md) for the full guide, including [configuration](docs/server-core.md#configuration) and [contributor checks](docs/development.md).

## License

Recapito is free software under the GNU Affero General Public License, version 3 or (at your option) any later version. The full text is in [LICENSE](LICENSE).

- Any use is allowed, including commercial use.
- If you distribute a modified version, or let people use a modified version over a network, offer its recipients, or its remote users, the complete corresponding source under this same license.
- A copy you keep for yourself and do not share can stay private.
- The Recapito name and logo follow the same license as the code.

Third-party notices are in [THIRD-PARTY-NOTICES](THIRD-PARTY-NOTICES).

## In italiano

Recapito raccoglie gli avvisi dei tuoi strumenti su un server che gestisci tu. Puoi usare gli endpoint ntfy e Gotify o alcuni formati webhook di Discord e Slack, senza inoltrare i messaggi a quei servizi. Per provarlo, segui [l'avvio rapido con Docker](#quick-start). Per un'installazione in rete, copia il [Docker Compose](#docker-compose) con le sue [variabili](#environment-variables), oppure genera i file [Compose con HTTPS](docs/install.md#compose-with-caddy) con il tuo dominio, la porta e la cartella dei dati, oppure usa nginx, Traefik o Pangolin come [reverse proxy](docs/reverse-proxy.md). [L'app Android di Recapito](docs/android.md#pair-with-your-server) si abbina al tuo server e riceve le notifiche delle tue integrazioni.

## Licenza

Recapito è software libero, rilasciato sotto la GNU Affero General Public License, versione 3 o (a tua scelta) qualsiasi versione successiva. Il testo completo è in [LICENSE](LICENSE).

- È permesso ogni uso, compreso quello commerciale.
- Se distribuisci una versione modificata, o la metti a disposizione in rete, devi offrire a chi la riceve, o a chi la usa da remoto, il sorgente completo corrispondente con la stessa licenza.
- Una copia che tieni per te e non condividi può restare privata.
- Il nome e il logo di Recapito seguono la stessa licenza del codice.

Gli avvisi di terze parti sono in [THIRD-PARTY-NOTICES](THIRD-PARTY-NOTICES).
