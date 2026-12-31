# Edge-Case List

Edge cases identified during Piece 1 foundation design and fixture verification. Each item is a concrete contract or reliability case that Pieces 2–9 must preserve and test.

## 1. HTTP and payload parsing

1. **Empty message body**:
   - ntfy: `POST /{topic}` with empty body and no title vs. title-only. Upstream ntfy defaults empty body to `"triggered"`; Recapito must decide explicitly (reject empty body + empty title with `400`, or match ntfy when title is present) and document any deviation.
   - Gotify: `POST /message` with missing or empty `message` field returns `400` in Gotify 3.2.0.
   - Discord: `content` empty with non-empty `embeds` is valid; both empty returns `400`.
   - Slack: `text` empty with valid `blocks` is valid (fallback text extracted from blocks); both empty returns `400 no_text`.
2. **Oversized bodies**:
   - Requests exceeding the configured max body size (default 64 KiB) must fail fast with `413 Payload Too Large` without buffering unbounded memory or logging the body.
   - Discord `content` exceeding 2,000 characters: reject with `400` (matching Discord's documented cap) or explicitly document truncation limit.
3. **Malformed JSON / invalid UTF-8 / wrong `Content-Type`**:
   - Invalid JSON returns `400` with a safe error message (never echoing raw body).
   - Gotify accepts both `application/json` and `application/x-www-form-urlencoded` (with optional `; charset=utf-8` parameter); other content types return `415` or `400`.
   - Discord accepts `application/json` and `multipart/form-data` containing `payload_json`. Files in a multipart request are kept within the [attachment limits](message-model.md#attachments); `metadata.fallback_notices` names the others and says why, and the message itself is stored.
4. **Unicode, emoji, and RTL text**:
   - Multi-byte UTF-8, combining characters, emoji, and CJK/RTL text in `title`, `text`, and `tags` must survive JSON/form parsing, SQLite storage, SSE/WebSocket streaming, and Android/web rendering intact.
   - Header values in HTTP/1.1 (e.g., ntfy `Title` with non-ASCII UTF-8 or RFC 2047 encoding): handle UTF-8 cleanly and test non-ASCII titles via both headers and JSON body.
5. **Untrusted HTML and script injection**:
   - Payloads containing `<script>`, `<img onerror=...>`, `javascript:` URLs in `Click` or embed `url` fields:
     - `Click` / embed URLs must allow only `http://` and `https://` schemes (never store `javascript:`, `data:`, `file:`, `intent:`). An ntfy `Click` link of another scheme is dropped with a notice; a Discord embed URL is refused with `400`, as Discord does.
     - Webapp and Android must render `title` and `text` as plain text, never HTML.

## 2. Priority and header handling

6. **ntfy header aliases and precedence**:
   - `Title` / `X-Title` / `T`, `Priority` / `X-Priority` / `P`, `Tags` / `X-Tags` / `Tag` / `Ta`, `Click` / `X-Click`.
   - Case-insensitive header names, case-insensitive priority aliases (`URGENT`, `Max`, `high`).
   - Conflicting duplicate headers (e.g., both `Priority: 2` and `X-Priority: 5`): the first alias in the documented order wins, and a notice says so.
7. **Priority bounds**:
   - ntfy: `0`, `6`, `-1`, `"medium"` -> reject with `400` (do not silently coerce to default).
   - Gotify: `< 0` or `> 10` -> treat as the nearest end of the scale, keep the original value and record a notice (upstream Gotify 3.2.0 accepts arbitrary integers).
   - Gotify omitted priority -> `0` (`min`), `lossy: true`.
8. **Unsupported protocol options (no silent drop)**:
   - ntfy: `Delay`, `X-Delay`, `At`, `In`, `Email`, `X-Email`, `Call`, `X-Call`, and `Actions` -> store the message and name each option in `metadata.fallback_notices`. A delayed message is delivered at once, and its notice holds the requested time.
   - Discord: `components`, `poll` -> store the message and name each feature in `metadata.fallback_notices`.
   - Slack: unrecognized block types inside `blocks` -> do not drop silently; produce a readable fallback representation and record the block type in `metadata.fallback_notices`.

## 3. Authentication, isolation, and secret hygiene

9. **Cross-integration token misuse**:
   - An ntfy token for topic A used to publish to topic B must return `403 Forbidden` (or `401`).
   - A source credential used against `/api/v1/messages`, `/api/v1/events/stream`, or `/api/v1/admin/*` must return `401 Unauthorized`.
   - A device credential used to publish to any receiver or call `/api/v1/admin/*` must return `401`/`403`.
10. **Secret path masking**:
    - Webhook URLs (`/hooks/discord/<secret>`, `/hooks/slack/<secret>`, `/notify/<secret>`, `/bot<secret>/` and the `X-Apprise-Config-ID` header) and Gotify query tokens (`?token=<secret>`) must never appear in server logs, error responses, reverse proxy logs, or panic traces.
11. **Immediate revocation and rotation**:
    - Rotating a source credential invalidates the old credential immediately; in-flight requests after rotation fail with `401`.
    - Revoking a device credential closes its active SSE/WebSocket stream promptly and blocks catch-up requests.
12. **Multiple auth headers / query tokens**:
    - Gotify request supplying both `X-Gotify-Key` and `?token=` (one valid, one invalid): reject or follow documented precedence consistently (never fall back from a bad header to a good query token).
    - Constant-time comparison on token hashes to avoid timing leaks.

## 4. Persistence, streaming, and reliability

13. **Save before acknowledge**:
    - Never return `200`/`204` to a sender before SQLite commits the message to disk. If SQLite is full, locked past timeout, or read-only, return `503 Service Unavailable` so the sender retries.
14. **Restart during receive**:
    - Graceful shutdown drains in-flight requests; any request that received a `2xx` response must be readable after restart.
15. **At-least-once delivery and deduplication**:
    - Network drops right after server writes an SSE/WebSocket frame can cause the client to reconnect with the previous `after_cursor` and receive the same message again. Clients must deduplicate strictly by `message.id`.
16. **Cursor gap after retention expiry**:
    - If a phone was offline longer than the retention window (default 7 days) or the space limit evicted older messages, `after_cursor` will point before `oldest_available_cursor`. The server must return `gap_detected: true` and all remaining messages rather than failing with `400`. The space limit may also evict from between retained messages (one integration filling the space pays with its own); a client whose cursor is before the last eviction gets `gap_detected: true` too.
17. **Slow or stalled stream consumers**:
    - A stalled SSE/WebSocket client must not block message persistence or delivery to other connected devices; bounded per-client send buffers drop/disconnect the stalled client, which reconnects and catches up by cursor.
18. **Single-host reserved paths**:
    - When ntfy shares a hostname with the admin API and webhooks, topic names colliding with reserved prefixes (`api`, `hooks`, `healthz`, `assets`, `message`) must be rejected at integration creation time.
