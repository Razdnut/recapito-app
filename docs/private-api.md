# Private API Specification

This document specifies Recapito's private API used by the Android app and the admin web application. It is separate from the inbound notification receivers (ntfy, Gotify, Discord-format webhook, Slack-format webhook).

## 1. Hostnames, routing, and security boundaries

- **Default private**: No anonymous send or read endpoints exist except `/healthz` (liveness only, returns no secrets or message counts).
- **Recommended host split** (example hostnames):
  - `ntfy.example.com` -> ntfy receiver routes
  - `gotify.example.com` -> Gotify receiver routes
  - `push.example.com` -> admin webapp, private API (`/api/v1/...`), and webhook receivers (`/hooks/discord/{secret}`, `/hooks/slack/{secret}`)
- **Single-host mode**: Supported when paths are reserved (`api`, `hooks`, `healthz`, `assets` and `message` cannot be used as ntfy topics; the server refuses them when the integration is created).
- **Transport**: HTTPS with a valid certificate behind a reverse proxy configured for long-lived connections and WebSocket/SSE upgrades. Secret path segments (`/hooks/...`) must be masked in both server and reverse proxy logs.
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
   - Read-only for messages and event stream, plus device heartbeat/self-unregister. Cannot manage integrations or other devices.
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
  - `200 OK`: `{"status":"ok"}` when the server process and SQLite store are ready.
  - `503 Service Unavailable`: `{"status":"degraded"}` when storage is unavailable.

## 4a. Source ingest (interim)

- `POST /api/v1/ingest`
  - Auth: `Authorization: Bearer rcp_src_...` (a source credential; it can do nothing else).
  - Request: `{"title": "...", "text": "...", "priority": 3}`; `priority` is optional (`1`-`5` or `min`..`max`).
  - Response `201 Created`: `{"id": "msg_...", "cursor": 43, "received_at": "..."}`, sent only after the message is stored.
  - `403` when the integration is disabled, `413` over the body limit, `429` over the rate limit.

Protocol receivers added later use the same storage path. See [server-core.md](server-core.md).

## 5. Device API (Android client)

### 5.1 Complete device pairing

- `POST /api/v1/devices/pair`
  - Auth: one-time pairing token in body (issued by admin; short TTL, single-use).
  - Request:
    ```json
    {
      "pairing_token": "pair_...",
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
  - `device_token` is returned once and stored on the device encrypted with an Android Keystore key.

### 5.2 Device identity and status

- `GET /api/v1/device/me`
  - Auth: `Authorization: Bearer <device_token>`
  - Response `200 OK`: device metadata, `server_time`, `retention_hours`, `oldest_cursor`, `latest_cursor`.
- `DELETE /api/v1/device/me`
  - Auth: `Authorization: Bearer <device_token>`
  - Self-revokes the calling device credential. Response `204 No Content`.

### 5.3 Message catch-up and listing (cursor-based)

- `GET /api/v1/messages`
  - Auth: Device bearer token OR Admin session cookie.
  - Query parameters:
    - `after_cursor` (optional `int64`, default `0`): return messages with `cursor > after_cursor`, ordered ascending by `cursor` (for catch-up).
    - `before_cursor` (optional `int64`): return messages with `cursor < before_cursor`, ordered descending by `cursor` (for history scrolling). Mutually exclusive with `after_cursor`.
    - `limit` (optional `int`, default `50`, max `200`).
    - `integration_id` (optional `string`): filter by source integration.
    - `protocol` (optional `string`): filter by `ntfy`, `gotify`, `discord`, or `slack`.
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
  - **Cursor gap semantics**: If `after_cursor > 0` and `after_cursor < oldest_available_cursor - 1` (because older messages expired under the 12-hour retention window or space limit), the server sets `"gap_detected": true` so the client can surface that older notifications expired before catch-up.

### 5.4 Real-time event stream

Recapito provides a persistent event stream for always-on Android connections and live admin views:

- `GET /api/v1/events/stream`
  - Auth: Device bearer token OR Admin session cookie.
  - Transport:
    - Primary: Server-Sent Events (`Accept: text/event-stream`) over HTTP/1.1 or HTTP/2, and WebSocket upgrade (`GET /api/v1/events/ws`) carrying the exact same JSON frame schema so clients and proxies have a clean fallback. **Current status:** only SSE is implemented (piece 2); the WebSocket endpoint is a future contract and answers `404` today.
  - Query / header resume:
    - `after_cursor` query parameter or standard `Last-Event-ID` header (containing the last processed `cursor`).
    - When `after_cursor` is supplied, the server replays retained messages with `cursor > after_cursor` in ascending order before switching to live delivery.
  - Frame types:
    - `event: ready` — sent immediately after auth: `{"type":"ready","server_time":"...","latest_cursor":43,"gap_detected":false}`
    - `event: message` — `id: <cursor>`, data is the full `Message` JSON object.
    - `event: message_deleted` — `{"type":"message_deleted","id":"msg_01J...","cursor":43}` (or `{"type":"messages_cleared"}`).
    - `event: heartbeat` — sent every 25 seconds (configurable) to keep NAT/proxy connections alive: `{"type":"heartbeat","server_time":"..."}`.
  - **Delivery guarantee**: At-least-once. On reconnect, a client may receive a message it already persisted locally; clients **must deduplicate by `message.id`**.
  - **Revocation behavior**: Revoking a device credential closes its active stream promptly (`401` on reconnect) and rejects subsequent requests.

## 6. Admin Webapp API

All admin endpoints require a valid admin session cookie; mutating endpoints also require `X-CSRF-Token`.

### 6.1 Session and authentication

- `POST /api/v1/admin/login` — verifies admin credentials, sets `HttpOnly` session cookie, returns CSRF token and admin profile.
- `POST /api/v1/admin/logout` — invalidates server session, clears cookie.
- `GET /api/v1/admin/session` — returns current session status and CSRF token.

### 6.2 Integrations

> **Current status (piece 2):** integration responses carry the integration record, the plaintext `credential` (create and rotate only), `ingest_url` (the interim `POST /api/v1/ingest`) and one `curl` `example`. For `discord` and `slack` integrations the response also carries `webhook_url` (the secret-path address, see [webhook-receivers.md](webhook-receivers.md)) and the example posts to it. Protocol-specific endpoint URLs, per-protocol examples, supported-field metadata, recent delivery details and normalization of test messages through a protocol pipeline are a future contract that arrives with the receivers (pieces 3 and 4) and the webapp (piece 5); where this section lists them, they are not available yet. `POST .../test` today stores a plain test message directly.

- `GET /api/v1/admin/integrations` — lists integrations with protocol, logical address/topic, status, last received timestamp, and supported-fields summary (never returns plaintext secrets).
- `POST /api/v1/admin/integrations` — creates an integration (`name`, `protocol`, optional `topic` for ntfy). Returns integration metadata, exact endpoint URL, and plaintext `credential` **once**, plus protocol example and supported fields metadata.
- `GET /api/v1/admin/integrations/{id}` — integration details and recent delivery status.
- `PATCH /api/v1/admin/integrations/{id}` — update label or enabled/disabled state.
- `POST /api/v1/admin/integrations/{id}/rotate` — invalidates previous source credential immediately and returns the new plaintext credential **once**.
- `DELETE /api/v1/admin/integrations/{id}` — revokes and removes the integration.
- `POST /api/v1/admin/integrations/{id}/test` — generates and persists a synthetic test notification tagged as a test message through the integration's normalization pipeline.

### 6.3 Devices

- `GET /api/v1/admin/devices` — lists paired devices (`id`, `name`, `created_at`, `last_seen_at`, `connected`).
- `POST /api/v1/admin/devices/pairing-token` — creates a short-lived single-use pairing token and QR payload (`server_url`, `pairing_token`, `expires_at`).
- `DELETE /api/v1/admin/devices/{id}` — revokes the device credential immediately and terminates active streams.

### 6.4 Messages and retention

- `DELETE /api/v1/admin/messages/{id}` — manually deletes a single message.
- `DELETE /api/v1/admin/messages` — manually clears message history.
- `GET /api/v1/admin/settings` — returns `retention_hours` (default `12`) and `max_storage_bytes`.
- `PATCH /api/v1/admin/settings` — updates retention duration and storage limit.

## 7. Limits and abuse protection

Enforced in Piece 2 (Server core):

- Request body size limit per endpoint (for example, 64 KiB default for text notifications, configurable).
- Per-credential and per-IP rate limits returning `429 Too Many Requests` with `Retry-After`.
- Read/write/idle timeouts (with idle timeout exempt for long-lived event streams, which rely on heartbeats).
- Concurrent connection limits per device and globally.
