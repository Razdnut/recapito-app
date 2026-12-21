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

`recapito serve` (default), `set-admin-password USERNAME`, `backup FILE`, `restore FILE`, `healthcheck` and `version`. `backup` and `restore` accept `-` for standard output and input; see [install.md](install.md).

## Configuration

All values come from environment variables; a bad value stops startup with a message naming the variable.

| Variable | Default | Meaning |
|---|---|---|
| `RECAPITO_ADDR` | `:8080` | Listen address. |
| `RECAPITO_DB` | `recapito.db` | SQLite file (WAL mode; keep it on a local disk). |
| `RECAPITO_PUBLIC_URL` | derived from request | Base URL shown to admins and put in pairing codes. |
| `RECAPITO_SECURE_COOKIES` | `true` | `Secure` attribute on the admin cookie. |
| `RECAPITO_TRUST_FORWARDED_FOR` | `false` | Take the client address (rate limits) from the last `X-Forwarded-For` entry. Turn on only behind a reverse proxy that sets it. |
| `RECAPITO_MAX_BODY_BYTES` | `65536` | Largest source request body; larger gets `413`. |
| `RECAPITO_SOURCE_RATE_PER_MIN` / `_BURST` | `120` / `30` | Publish rate per integration. |
| `RECAPITO_IP_RATE_PER_MIN` / `_BURST` | `600` / `120` | Request rate per client address (`/healthz` exempt). |
| `RECAPITO_MAX_CONNECTIONS` | `1000` | Open TCP connections. |
| `RECAPITO_MAX_STREAMS` / `_PER_CLIENT` | `200` / `3` | Concurrent event streams overall and per device or admin. |
| `RECAPITO_HEARTBEAT_SECONDS` | `25` | Event-stream heartbeat. |

Rate budgets are independent and answer `429` with `Retry-After` once exceeded: source publish per integration (`RECAPITO_SOURCE_RATE_PER_MIN`), authenticated device and admin requests per credential (`RECAPITO_READER_RATE_PER_MIN`, default 300 with burst 60), logins per address counted before the password is checked (`RECAPITO_LOGIN_RATE_PER_MIN`, default 20 with burst 10), failed credential checks per address (burst 10, 20 per minute), and all requests per address. At most `RECAPITO_MAX_VERIFICATIONS` (default 4) password checks run at once. HTTP timeouts: 10 s for headers, 30 s read and write, 120 s idle; event streams set their own write deadline per frame.

Retention (default 12 hours) and the storage limit (default 256 MiB) are stored in the database and changed through `PATCH /api/v1/admin/settings`, which applies the new policy and prunes in one transaction. A background task prunes at startup and every minute; the storage limit is also applied on every insert and never evicts the message just stored. The limit counts the size of the retained message records (JSON), not the SQLite file on disk, which also holds indexes and free pages; size `max_storage_bytes` below the space you can spare.

If SQLite cannot take a write (disk full, read-only, locked past the timeout), source and admin writes answer `503` with `Retry-After` and nothing is stored, so senders retry.

## Credentials

| Class | Format | Stored as | May |
|---|---|---|---|
| Source | `rcp_src_…` (256-bit random) | SHA-256 hash, plus a 4-character hint | Publish to its own integration only. |
| Pairing | `rcp_pair_…`, 10 minutes, single use | SHA-256 hash | Create one device. |
| Device | `rcp_dev_…` | SHA-256 hash | Read messages and the event stream; revoke itself. |
| Admin session | `rcp_sess_…` cookie, 24 hours | SHA-256 hash | Everything under `/api/v1/admin`; mutations also need `X-CSRF-Token`. |
| Admin password | — | argon2id | Log in. |

The source credential appears in the response that creates or rotates an integration and nowhere else. Rotation, device revocation and integration deletion take effect on the next request; revoking a device also closes its open streams.

## Saved before answering

`POST /api/v1/ingest` (source credential, JSON `title`, `text`, optional `priority` 1–5 or `min`…`max`) answers `201` only after the message is committed to SQLite with `synchronous=FULL`. Streams are told afterwards, so a client never sees a message a crash could lose. The protocol receivers reuse the same store call.

## Logs

Each request logs one line: route pattern (not the URL), status and duration. Bodies, headers, cookies, query strings and path segments are never logged, so secret webhook paths cannot leak. Errors log the operation name and the storage error text.

## Not in this piece

WebSocket fallback for the event stream (SSE is implemented) and TLS (use a reverse proxy). Container packaging, backup and restore are in [install.md](install.md).
