# Private API Specification

This document describes the private API used by the admin web app and the [Recapito Android app](android-core.md). For the inbound notification formats, see [connect a sender](protocols.md).

## 1. Hostnames, routing, and security boundaries

- **Default private**: No anonymous send or read endpoints exist except `/healthz` (health status only, returns no secrets or message counts).
- **Recommended host split** (example hostnames):
  - `ntfy.example.com` -> ntfy receiver routes
  - `gotify.example.com` -> Gotify receiver routes
  - `push.example.com` -> admin webapp, private API (`/api/v1/...`), and webhook receivers (`/hooks/discord/{secret}`, `/hooks/slack/{secret}`, `/hooks/webhook/{secret}`, `/notify/{secret}`, `/bot{secret}/{method}`)
- **Single-host mode**: Supported when paths are reserved (`api`, `hooks`, `healthz`, `assets` and `message` cannot be used as ntfy topics; the server refuses them when the integration is created).
- **Transport**: HTTPS with a valid certificate behind a reverse proxy configured for long-lived SSE connections. Secret path segments (`/hooks/...`) must be masked in both server and reverse proxy logs.
- **No bodies in logs**: Request and message bodies are never written to logs.

## 2. Authentication and credential isolation

Three distinct credential classes exist; none can substitute for another:

1. **Source credentials** (inbound receivers only):
   - Random high-entropy tokens, stored server-side only as cryptographic hashes.
   - Publishes to one integration only. The one read it has is an ntfy integration's own topic through `GET /{topic}/json`; it cannot use the private API or publish to another integration.
   - Plaintext shown once at creation or rotation.
2. **Device credentials** (Android clients):
   - Issued per paired device via an admin-generated pairing token (URL + secret or QR code).
   - High-entropy bearer token (`Authorization: Bearer <device_token>`), stored server-side as a hash, revocable per device without affecting other devices or integrations.
   - Read-only for messages and event stream, plus device heartbeat/self-unregister. A phone the admin allows can also create and delete integrations (5.2a); no phone can read their settings or change them, or manage other devices.
3. **Admin sessions** (admin webapp):
   - Distinct admin account credentials.
   - Authenticated via `HttpOnly`, `Secure`, `SameSite=Lax` session cookie.
   - All state-changing admin requests (`POST`, `PUT`, `PATCH`, `DELETE`) require an anti-CSRF token header (`X-CSRF-Token`) bound to the session.

## 3. Common conventions

- **Base path**: `/api/v1`
- **Content type**: `application/json; charset=utf-8` (except SSE streams which use `text/event-stream`).
- **Timestamps**: RFC3339 in UTC (`2026-12-21T08:30:00Z`).
- **Error envelope**:

```json
{
  "error": {
    "code": "invalid_cursor",
    "message": "Cursor must be a non-negative integer."
  }
}
```

Error messages must never echo secret tokens, webhook path secrets, or raw message bodies.

## 4. Health endpoint

- `GET /healthz`
  - Auth: none.
  - `200 OK`: `{"status":"ok"}` when the server process and SQLite store are ready to take a write.
  - `503 Service Unavailable`: `{"status":"degraded"}` when storage is unavailable: the database is closed, another process holds its write lock for more than 2 seconds, or its volume has less free space than a message at the body limit needs (twice `RECAPITO_MAX_BODY_BYTES`, plus 64 KiB).
  - The check takes the write lock and releases it without writing, so it answers within about 2 seconds. Deleting messages does not shrink the database file, so the answer stays `degraded` until space on the volume is freed.

## 4a. Shared source ingest

- `POST /api/v1/ingest`
  - Auth: `Authorization: Bearer rcp_src_...` (scoped to the integration that owns the credential).
  - Request: `{"title": "...", "text": "...", "priority": 3}`; `priority` is optional (`1`-`5` or `min`..`max`).
  - Response `201 Created`: `{"id": "msg_...", "cursor": 43, "received_at": "..."}`, sent only after the message is stored.
  - `403` when the integration is disabled, `413` over the body limit, `429` over the rate limit.

The protocol receivers use the same storage path. See [server core](server-core.md).

## 5. Device API

### 5.1 Complete device pairing

- `POST /api/v1/devices/pair`
  - Auth: one-time pairing token in body (issued by admin; short TTL, single-use).
  - Request:
    ```json
    {
      "pairing_token": "rcp_pair_...",
      "device_name": "Pixel 9",
      "platform": "android"
    }
    ```
  - Response `201 Created`:
    ```json
    {
      "device": {
        "id": "dev_01J...",
        "name": "Pixel 9",
        "created_at": "2026-12-21T08:30:00Z",
        "last_seen_at": "2026-12-21T08:30:00Z"
      },
      "device_token": "rcp_dev_...",
      "latest_cursor": 42
    }
    ```
  - `device_token` is returned once. The caller must store it securely. The [Android app encrypts it with an Android Keystore key](android-core.md#pairing).

### 5.2 Device identity and status

- `GET /api/v1/device/me`
  - Auth: `Authorization: Bearer <device_token>`
  - Response `200 OK`: device metadata (including `can_create_integrations`), `server_time`, `retention_hours`, `oldest_cursor`, `latest_cursor`.
- `DELETE /api/v1/device/me`
  - Auth: `Authorization: Bearer <device_token>`
  - Self-revokes the calling device credential. Response `204 No Content`.

### 5.2a Create and delete integrations

- `POST /api/v1/device/integrations`
  - Auth: `Authorization: Bearer <device_token>` of a phone the admin allows with `PATCH /api/v1/admin/devices/{id}`. No phone is allowed until then.
  - Request and response `201 Created`: the same as `POST /api/v1/admin/integrations` (6.2), including the credential, which is returned once.
  - `403` with code `not_allowed` when the admin has not allowed this phone.
- `DELETE /api/v1/device/integrations?id={integration_id}`
  - Auth: the same permission as creating.
  - `204 No Content`: the integration is revoked and removed, as by `DELETE /api/v1/admin/integrations/{id}` (6.2). `404` with code `not_found` when it does not exist, `403` with code `not_allowed` as above.

### 5.2b Download an attachment

- `GET /api/v1/attachments/{id}`
  - Auth: Device bearer token OR Admin session cookie. The credential of an integration cannot read.
  - `{id}` is the `id` in a message's [`attachments`](message-model.md#attachments).
  - Response `200 OK`: the file as it was sent, with its exact `Content-Length`. `Content-Type` is `image/png`, `image/jpeg`, `image/gif` or `image/webp` when the content is one of these, otherwise `application/octet-stream`. The answer is always marked as a download (`Content-Disposition: attachment`), so a file cannot open as a page of the admin web app; an `<img>` still shows it.
  - `404` when the file does not exist or went with its message.

### 5.3 Message catch-up and listing (cursor-based)

- `GET /api/v1/messages`
  - Auth: Device bearer token OR Admin session cookie.
  - Query parameters:
    - `after_cursor` (optional `int64`, default `0`): return messages with `cursor > after_cursor`, ordered ascending by `cursor` (for catch-up).
    - `before_cursor` (optional `int64`): return messages with `cursor < before_cursor`, ordered descending by `cursor` (for history scrolling). Mutually exclusive with `after_cursor`.
    - `limit` (optional `int`, default `50`, max `200`).
    - `integration_id` (optional `string`): filter by source integration.
    - `protocol` (optional `string`): filter by `ntfy`, `gotify`, `discord`, `slack`, `webhook`, `apprise`, `telegram`, or `recapito` (messages from the server itself).
    - `min_priority` (optional `string`): filter by mapped priority (`min`, `low`, `default`, `high`, `urgent`).
    - `q` (optional `string`): plain-text substring search over `title` and `text`.
  - Response `200 OK`:
    ```json
    {
      "messages": [
        {
          "id": "msg_01J...",
          "cursor": 43,
          "source": {
            "integration_id": "int_01J...",
            "protocol": "ntfy",
            "name": "Uptime Kuma",
            "topic": "alerts"
          },
          "received_at": "2026-12-21T08:31:00Z",
          "title": "Monitor down",
          "text": "API health check returned 502.",
          "styles": [{"style": "bold", "start": 0, "end": 3}],
          "priority": {
            "original": {"scale": "ntfy", "value": 4},
            "mapped": "high",
            "mapped_rank": 4,
            "lossy": false
          },
          "metadata": {
            "tags": ["rotating_light"],
            "click_url": "https://status.example.com"
          }
        }
      ],
      "next_cursor": 43,
      "has_more": false,
      "gap_detected": false,
      "oldest_available_cursor": 10
    }
    ```
  - **Cursor gap semantics**: If `after_cursor > 0` and `after_cursor < oldest_available_cursor - 1` (because older messages expired under the retention window or space limit), the server sets `"gap_detected": true` so the client can surface that older notifications expired before catch-up. The space limit can also remove a message from between others that stay, when one integration fills the space; `gap_detected` is then `true` for any `after_cursor` before the last message removed that way, even if `oldest_available_cursor` is older.

### 5.4 Real-time event stream

Recapito provides a persistent event stream for authenticated API clients:

- `GET /api/v1/events/stream`
  - Auth: Device bearer token OR Admin session cookie.
  - Transport: Server-Sent Events (`Accept: text/event-stream`). A WebSocket fallback at `GET /api/v1/events/ws` is planned, not implemented.
  - Query / header resume:
    - `after_cursor` query parameter or standard `Last-Event-ID` header (containing the last processed `cursor`).
    - When `after_cursor` is supplied, the server replays retained messages with `cursor > after_cursor` in ascending order before switching to live delivery.
  - Frame types:
    - `event: ready` — sent immediately after auth: `{"type":"ready","server_time":"...","latest_cursor":43,"gap_detected":false,"heartbeat_seconds":25,"integration_ids":["int_01J..."]}`; `heartbeat_seconds` is the interval this server uses for heartbeats, so a client can size its silence timeout (clients of older servers get no such field). `integration_ids` names every integration that exists (from 0.17.0), so a client that was away removes what it kept of any other; the server's own messages have the source `recapito`, which is never listed
    - `event: message` — `id: <cursor>`, data is the full `Message` JSON object.
    - `event: message_deleted` — `{"type":"message_deleted","id":"msg_01J...","cursor":43}` (or `{"type":"messages_cleared"}`).
    - `event: integration_deleted` — `{"type":"integration_deleted","integration_id":"int_01J..."}`: the integration and all its messages are gone.
    - `event: heartbeat` — sent every 25 seconds (configurable) to keep NAT/proxy connections alive: `{"type":"heartbeat","server_time":"..."}`.
  - **Delivery guarantee**: At-least-once. On reconnect, a client may receive a message it already persisted locally; clients **must deduplicate by `message.id`**.
  - **Revocation behavior**: Revoking a device credential closes its active stream promptly (`401` on reconnect) and rejects subsequent requests.

## 6. Admin Webapp API

Except for login, admin endpoints require a valid admin session cookie. Authenticated mutations also require `X-CSRF-Token`.

### 6.1 Session and authentication

- `POST /api/v1/admin/login` — verifies admin credentials, sets `HttpOnly` session cookie, returns the CSRF token, the admin profile and `server_version`, the release the server runs.
- `POST /api/v1/admin/logout` — invalidates server session, clears cookie.
- `GET /api/v1/admin/session` — returns the same fields for the current session.

### 6.2 Integrations

- `GET /api/v1/admin/integrations` — lists integration records, including protocol, topic when applicable, enabled state, and last received timestamp. It never returns plaintext secrets.
- `POST /api/v1/admin/integrations` — creates an integration (`name`, `protocol`, `topic` for ntfy). Returns `integration`, `credential`, `ingest_url`, and an `example`. For `discord`, `slack` or `webhook` it also returns `webhook_url`, and the example uses that address. For `apprise`, `webhook_url` is the `/notify/` address and `example` uses an `apprise://` address. For `telegram`, `webhook_url` is the `sendMessage` address.
- `GET /api/v1/admin/integrations/{id}` — reads one integration record without its credential.
- `PATCH /api/v1/admin/integrations/{id}` — updates the name or enabled state.
- `POST /api/v1/admin/integrations/{id}/rotate` — invalidates the previous credential and returns the same fields as creation. These responses, and creation from a phone (5.2a), are the only ones that disclose the credential.
- `DELETE /api/v1/admin/integrations/{id}` — revokes and removes the integration with its stored messages, and tells connected clients (`integration_deleted`, 5.4).
- `PUT /api/v1/admin/integrations/{id}/mapping` — replaces the field mapping of a `webhook` integration (`title`, `text`, `priority`, `link`; each a path of at most 200 bytes, empty to detect). The integration record returns it as `mapping`.
- `GET /api/v1/admin/integrations/{id}/sample` — the last payload a `webhook` integration received: `received_at`, `body`, and `fields` (`path`, `preview`). `404` when there is none or it has expired.
- `POST /api/v1/admin/integrations/{id}/test` — stores a test notification directly and returns its `id` and `cursor`. This does not exercise the receiver adapter. Refer to [the sender examples](protocols.md) to test that path.

### 6.3 Devices

- `GET /api/v1/admin/devices` — lists paired devices (`id`, `name`, `created_at`, `last_seen_at`, `connected`, `can_create_integrations`).
- `PATCH /api/v1/admin/devices/{id}` — `{"can_create_integrations": true}` lets that phone create and delete integrations, `false` stops it at the next request.
- `POST /api/v1/admin/devices/pairing-token` — creates a short-lived single-use pairing token and QR payload (`server_url`, `pairing_token`, `expires_at`).
- `DELETE /api/v1/admin/devices/{id}` — revokes the device credential immediately and terminates active streams.

### 6.4 Messages and retention

- `DELETE /api/v1/admin/messages/{id}` — manually deletes a single message.
- `DELETE /api/v1/admin/messages` — manually clears message history and stored webhook payloads.
- `GET /api/v1/admin/settings` — returns `retention_hours` (default `168`, 7 days), `max_storage_bytes` and `max_attachment_bytes` (default `10485760`, 10 MiB).
- `PATCH /api/v1/admin/settings` — updates retention duration, storage limit and the largest attached file (`0` to `26214400`; `0` keeps no files).

## 7. Limits and abuse protection

The [server core](server-core.md#configuration) enforces:

- Request body size limit per endpoint (for example, 64 KiB default for text notifications, configurable).
- Per-credential and per-IP rate limits returning `429 Too Many Requests` with `Retry-After`.
- Read/write/idle timeouts (with idle timeout exempt for long-lived event streams, which rely on heartbeats).
- Concurrent connection limits per device and globally.
