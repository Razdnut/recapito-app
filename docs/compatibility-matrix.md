# Protocol Compatibility Matrix

This matrix distinguishes between:

1. **Documented behavior** of upstream protocols and reference servers.
2. **Verified in Piece 1** against pinned Docker reference servers (recorded fixtures in `server/testdata/fixtures/`).
3. **Target scope** for Recapito v1 (Pieces 3, 4, and 9).

No blanket "compatible" label is claimed. Every integration will carry a per-version verification report in Piece 9.

## Pinned reference versions

| Reference software | Pinned version | Container image | License | Role in testing |
|---|---|---|---|---|
| **ntfy server** | `2.38.4` | `binwiederhier/ntfy:v2.38.4` | Apache 2.0 / GPLv2 | Authoritative HTTP publish, header alias, error, and JSON stream/since fixture source |
| **Gotify server** | `3.2.0` | `gotify/server:3.2.0` | MIT | Authoritative `POST /message` auth, JSON/form, priority, and response-shape fixture source |
| **Uptime Kuma** | `2.5.13` | `louislam/uptime-kuma:2.5.13` | MIT | Real sender exercising custom URLs for ntfy, Gotify, Discord webhook, and Slack webhook (Pieces 4 and 9) |

Additional sender targets selected by the user for Piece 4 / Piece 9 verification:
- **Grafana alerts** (Discord and Slack webhook formats)
- **Home Assistant** (ntfy / Gotify / webhook notifications)
- **Custom `curl` scripts**

> Scope note: The user also expressed a long-term goal to receive notifications from other protocols such as Telegram and Apprise. Telegram and Apprise are outside this 9-piece plan and are tracked separately for planning (`SCR-26`).

## Protocol matrix

| Interface | Documented upstream behavior | Verified in Piece 1 (fixtures) | Recapito v1 target (Pieces 3–4) | Explicitly unsupported in v1 (must error or declare clearly) |
|---|---|---|---|---|
| **ntfy: publish** | `POST`/`PUT /{topic}` with plain text body; headers `Title`/`X-Title`/`T`, `Priority`/`X-Priority`/`P`, `Tags`/`X-Tags`/`Tag`/`Ta`, `Click`/`X-Click`; JSON publish on `/`; `Authorization: Bearer <token>` or Basic auth. | Recorded against `binwiederhier/ntfy:v2.38.4`: `POST`/`PUT` text publish, header aliases (`X-Title`, `Title`, `X-Priority`, `Priority`, `X-Tags`, `X-Click`), Bearer token auth, unauthorized rejection, invalid priority rejection, JSON response shape (`id`, `time`, `expires`, `event`, `topic`, `title`, `message`, `priority`, `tags`, `click`). | `POST`/`PUT /{topic}` with text body; title, priority (1–5 and aliases), tags, click headers and aliases; Bearer and Basic token auth; save-before-ack; ntfy-shaped JSON response. | Attachments (`Attach`, `Filename`, binary uploads), delayed delivery (`Delay`/`At`/`In`), HTTP/view/broadcast `Actions`, `Email`, `Call`, `Markdown`, unified-push matrix/poll extensions. Unsupported options return an explicit `400` naming the option rather than silently succeeding. See [receivers-ntfy-gotify.md](receivers-ntfy-gotify.md). |
| **ntfy: subscribe** | `GET /{topic}/json`, `/sse`, `/raw`, `/ws`, with `?poll=1` and `?since=<id\|duration\|all>`. | Recorded against `binwiederhier/ntfy:v2.38.4`: `GET /{topic}/json?poll=1&since=all` NDJSON response shape. | JSON stream (`/{topic}/json`) and `since` polling of retained messages with the integration's own credential; JSON publish on `/`. | SSE/raw/WebSocket ntfy endpoints; full official ntfy mobile/web app compatibility is not guaranteed (Recapito Android uses Recapito's private API). |
| **Gotify: publish** | `POST /message` with application token in `X-Gotify-Key`, `?token=`, or `Authorization: Bearer`; `application/json` or `application/x-www-form-urlencoded`; fields `title`, `message`, `priority`, optional `extras`. | Recorded against `gotify/server:3.2.0`: `POST /message` via `X-Gotify-Key`, `?token=`, and `Authorization: Bearer`, JSON and form-encoded bodies, priority 0–10 and omitted default, invalid/missing token (`401`), missing `message` (`400`), Gotify response JSON (`id`, `appid`, `message`, `title`, `priority`, `date`). | `POST /message` with `X-Gotify-Key`, `token` query, or Bearer auth; JSON, urlencoded and multipart form bodies; `title`, `message`, `priority` (0–10 mapped lossily with original preserved); Gotify-shaped response. | `extras` rendering semantics, application/client/user admin APIs, image uploads, Gotify WebSocket `/stream` (deferred to post-v1 if needed by external clients). |
| **Discord-format webhook** | `POST /api/webhooks/{id}/{token}` (Recapito uses `/hooks/discord/{secret}`); JSON or `multipart/form-data` with `payload_json`; `content` (up to 2,000 chars), `embeds`, `username`, `avatar_url`; returns `204 No Content` by default or `200 OK` with message object (`id`, ...) when `?wait=true`. | Prototype translation tested in Piece 1; live sender verification (Uptime Kuma, Grafana) scheduled in Piece 4. | Secret-in-path receiver; JSON and multipart `payload_json`; `content` and embed subset (`title`, `description`, `url`, `color`, `fields`); `204` or `200` with `id` when `?wait=true`; secret path masked in logs. | File attachments (`files[n]`), interactive `components`, `polls`, threads/forum tags, webhook edit/delete endpoints, Discord account/bot integration. Unsupported fields are rejected or explicitly documented. |
| **Slack-format webhook** | Incoming webhook `POST` with JSON body (`text`, optional `blocks`, legacy `attachments`); returns `200 OK` with plain text `ok` and plain-text error words (`invalid_payload`, `no_text`, `invalid_token`). | Prototype translation tested in Piece 1; live sender verification (Uptime Kuma, Grafana) scheduled in Piece 4. | Secret-in-path receiver; `text` and `blocks` subset (`header`, `section`, `context`, `divider`) with readable fallback + `fallback_notices` for unknown block types; `200 ok` and Slack-style error words. | Slack account/OAuth/app installation, interactive block actions/modals, Slack file uploads, channel history reading. |

## Boundary reminder

Recapito only receives messages from senders that allow configuring a custom server URL or proxy. Applications hard-coded to `discord.com` or `hooks.slack.com` that reject custom domains cannot send directly to Recapito.
