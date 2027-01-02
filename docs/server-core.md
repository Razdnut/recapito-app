# Server core

The Go server in `server/` stores messages in SQLite, authenticates three separate credential classes, and serves the private API in [private-api.md](private-api.md). The ntfy and Gotify receivers ([receivers-ntfy-gotify.md](receivers-ntfy-gotify.md)) plug into it; the Discord- and Slack-format receivers are described in [webhook-receivers.md](webhook-receivers.md), and the admin web UI is described in [admin-webapp.md](admin-webapp.md).

## Running

```bash
cd server
go build -o recapito ./cmd/recapito
read -rsp 'Admin password (12+ characters): ' ADMIN_PW; echo
printf '%s\n' "$ADMIN_PW" | RECAPITO_DB=./recapito.db ./recapito set-admin-password admin
unset ADMIN_PW
RECAPITO_DB=./recapito.db RECAPITO_ADDR=127.0.0.1:8080 RECAPITO_SECURE_COOKIES=false ./recapito serve
```

`set-admin-password` reads the password from stdin (minimum 12 characters), so it never appears in a process list or in the command's own arguments. The `read -s` prompt above keeps it out of the terminal and shell history too; typing the password inside the command line would put it in history. There is exactly one admin account: running the command again with the same username changes the password and ends every admin session, and a different username is refused.

`RECAPITO_SECURE_COOKIES` defaults to `true`; set it to `false` only for plain-HTTP local use. Browsers accept `Secure` cookies on `localhost`, so it can stay `true` there.

## Commands

`recapito serve` (default), `set-admin-password USERNAME`, `backup FILE`, `restore FILE`, `healthcheck` and `version`. `backup` and `restore` accept `-` for standard output and input; see [backup and recovery](backup.md).

## Configuration

All values come from environment variables; a bad value stops startup with a message naming the variable.

| Variable | Default | Meaning |
|---|---|---|
| `RECAPITO_ADDR` | `:8080` | Listen address. |
| `RECAPITO_DB` | `recapito.db` | SQLite file (WAL mode; keep it on a local disk). |
| `RECAPITO_PUBLIC_URL` | derived from request | Base URL shown to admins and put in pairing codes. |
| `RECAPITO_SECURE_COOKIES` | `true` | `Secure` attribute on the admin cookie. |
| `RECAPITO_TRUSTED_PROXIES` | empty | Reverse proxies whose `X-Forwarded-For` and `X-Forwarded-Proto` are believed: IP addresses, CIDR ranges or `private`, separated by commas or spaces. The client address for rate limits is the nearest untrusted `X-Forwarded-For` entry. See [reverse proxy](reverse-proxy.md#let-recapito-see-each-clients-address). |
| `RECAPITO_TRUST_FORWARDED_FOR` | `false` | Older switch, ignored when `RECAPITO_TRUSTED_PROXIES` is set: take the client address from the last `X-Forwarded-For` entry of any connection. |
| `RECAPITO_MAX_BODY_BYTES` | `65536` | Largest source request body; larger gets `413`. Files that ntfy, Gotify and Discord-format senders attach do not count: they have [their own limits](message-model.md#attachments). |
| `RECAPITO_SOURCE_RATE_PER_MIN` / `RECAPITO_SOURCE_BURST` | `120` / `30` | Requests per minute and burst for source publishing per integration. |
| `RECAPITO_READER_RATE_PER_MIN` / `RECAPITO_READER_BURST` | `300` / `60` | Request budget per authenticated admin or device credential. |
| `RECAPITO_LOGIN_RATE_PER_MIN` / `RECAPITO_LOGIN_BURST` | `20` / `10` | Login attempts per client address, counted before password verification. |
| `RECAPITO_MAX_VERIFICATIONS` | `4` | Concurrent password verifications. |
| `RECAPITO_IP_RATE_PER_MIN` / `RECAPITO_IP_BURST` | `600` / `120` | Request budget per client address (`/healthz` exempt). |
| `RECAPITO_MAX_CONNECTIONS` | `1000` | Open TCP connections. |
| `RECAPITO_MAX_STREAMS` / `RECAPITO_MAX_STREAMS_PER_CLIENT` | `200` / `3` | Concurrent event streams overall and per client. |
| `RECAPITO_HEARTBEAT_SECONDS` | `25` | Event-stream heartbeat. |
| `RECAPITO_SECURITY_ALERTS` | `true` | Send the phones a message about an admin sign-in, a newly paired phone and repeated failed attempts. See [security](security.md#know-when-someone-tries-to-get-in). |

Rate budgets are independent and answer `429` with `Retry-After` once exceeded. Failed credential checks also have a separate, fixed limit per client address (20 per minute, burst 10). Every limit per client address counts an IPv6 client by its /64 network, because one connection owns all of its addresses. HTTP timeouts are 10 seconds for headers, 30 seconds for reads and writes, and 120 seconds idle. The event stream sets its own write deadline per frame.

### Retention and storage

Messages are kept for 7 days, up to 256 MiB, unless you choose otherwise on the **Settings** page of the admin web app. Version 0.1.0 kept them for 12 hours: after an update the new default applies, unless you had set a duration yourself.

In the API, use `GET /api/v1/admin/settings` to read the policy and `PATCH /api/v1/admin/settings` to change it, authenticated as an admin with a CSRF token for the mutation. The JSON fields are `retention_hours` (default `168`, allowed `1`–`8760`) and `max_storage_bytes` (default `268435456`, minimum `1048576`) and `max_attachment_bytes` (default `10485760`, from `0`, which keeps no files, to `26214400`). These settings live in SQLite, not in the environment. The patch can update any of these fields and applies the policy and prunes in one transaction. Pruning also runs at startup and every minute; the storage limit is applied on every insert without evicting the message just stored. The limit counts retained JSON records and [attached files](message-model.md#attachments), not the entire SQLite file and its indexes, free pages, or sidecars. Leave spare disk space.

When the storage limit is reached, an integration that holds more than half of the space loses its own oldest messages first, so one that floods the server cannot push out what the others sent. After that the oldest messages go, whoever sent them. A phone that missed a removed message is told so (`gap_detected`).

If SQLite cannot take a write (disk full, read-only, locked past the timeout), source and admin writes answer `503` with `Retry-After` and nothing is stored, so senders retry. While another process holds the lock or the volume is full, `/healthz` also answers `503` with `{"status":"degraded"}`; see the [health endpoint](private-api.md#4-health-endpoint).

## Credentials

| Class | Format | Stored as | May |
|---|---|---|---|
| Source | `rcp_src_…` (256-bit random) | SHA-256 hash, plus a 4-character hint | Publish to its own integration; an ntfy credential also reads its own topic. |
| Pairing | `rcp_pair_…`, 10 minutes, single use | SHA-256 hash | Create one device. |
| Device | `rcp_dev_…` | SHA-256 hash | Read messages and the event stream; revoke itself; create integrations if the admin allows that phone. |
| Admin session | `rcp_sess_…` cookie, 24 hours | SHA-256 hash | Everything under `/api/v1/admin`; mutations also need `X-CSRF-Token`. |
| Admin password | — | argon2id | Log in. |

The source credential appears in the response that creates or rotates an integration and nowhere else. Rotation, device revocation and integration deletion take effect on the next request; revoking a device also closes its open streams. Deleting an integration deletes its stored messages in the same transaction.

## Saved before answering

`POST /api/v1/ingest` (source credential, JSON `title`, `text`, optional `priority` 1–5 or `min`…`max`) answers `201` only after the message is committed to SQLite with `synchronous=FULL`. Streams are told afterwards, so a client never sees a message a crash could lose. The protocol receivers reuse the same store call.

## Logs

Each request logs one line: route pattern (not the URL), status and duration. Bodies, headers, cookies, query strings and path segments are never logged, so secret webhook paths cannot leak. Errors log the operation name and the storage error text.

Sign-ins, newly paired phones and failed attempts also log a line with the client's address:

```
time=2026-01-01T12:00:00.000Z level=WARN msg=security event=login_failed ip=203.0.113.7 route="POST /api/v1/admin/login"
```

| `event` | Meaning |
|---|---|
| `login` | Someone signed in to the admin web app. |
| `login_failed` / `login_throttled` | A wrong password, or an attempt over the login limit. |
| `credential_rejected` / `credential_throttled` | A key, token or webhook address that is not valid, or one more after too many of them. |
| `device_paired` | A phone was paired. |

A request with no credential at all is not logged as an attempt. The address is right only when `RECAPITO_TRUSTED_PROXIES` matches your proxy; otherwise it is the proxy's own. See [security](security.md#know-when-someone-tries-to-get-in) for blocking addresses.

## Transport limits

The private event stream uses SSE; no WebSocket fallback is implemented. Recapito serves HTTP and relies on a reverse proxy for HTTPS. See [install](install.md) for a deployment with Caddy and [reverse proxy](reverse-proxy.md) for nginx, Traefik and Pangolin.
