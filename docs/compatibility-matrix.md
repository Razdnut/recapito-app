# Compatibility matrix

Recapito implements selected receiving interfaces. A sender must let you configure a destination URL for your server. These results do not establish compatibility with every version, official mobile app, or upstream feature.

## Receivers on this repository version

| Format | Implemented | Evidence | Not covered or not supported |
| --- | --- | --- | --- |
| ntfy | `POST` / `PUT` topic text; JSON publish on `/`; authenticated `/{topic}/json` subscription and polling. | Requests and responses recorded against `binwiederhier/ntfy:v2.38.4`, including aliases, priority and auth errors, and `poll=1&since=all`. Receiver tests replay the recorded fixtures. | No ntfy attachments, actions, delayed delivery, raw, SSE, or WebSockets. The upstream apps are not verified. |
| Gotify | `POST /message` with JSON or form data and a Gotify-style message response. | Requests and responses recorded against `gotify/server:3.2.0`, including header/query/Bearer auth, priorities, and missing token or message. Receiver tests replay the recorded fixtures. | No Gotify admin endpoints or stream. `extras` are noted but not applied. The upstream apps are not verified. |
| Discord-format webhook | JSON or multipart `payload_json`; text and selected embed fields; `204` or `200` with `?wait=true`. | Recorded sender results below; replayed against the Recapito receiver in Go tests. | No Discord account or bot integration, files, threads, or interactive components. |
| Slack-format webhook | JSON or form `payload`; text, selected blocks, and legacy attachments; `200 ok`. | Recorded sender results below; replayed against the Recapito receiver in Go tests. | No Slack account or app installation, interactive actions, or file uploads. Unsupported blocks may fall back to text. |

See the [ntfy and Gotify reference](receivers-ntfy-gotify.md) or [webhook reference](webhook-receivers.md) for precise differences. The [fixture index](../server/testdata/fixtures/README.md) records how these samples were collected. Telegram and Apprise do not have receivers in this repository version.

## Recorded sender results for Discord and Slack payloads

One run of [`scripts/e2e-senders.sh`](../scripts/e2e-senders.sh) recorded these versions posting to Recapito. Each alert was stored once in that run. These sender records cover only Discord and Slack formats, not the same applications' ntfy or Gotify settings.

| Sender (version) | Format | Fields it sent | Auth | Answer it got | Deviations and notes |
|---|---|---|---|---|---|
| Uptime Kuma 2.5.13 | Discord | `username`, `embeds[]` with `title`, `color`, `timestamp`, `fields` | secret path | `204` | Kuma first sends a `GET` to the webhook URL, which Recapito answers `405`; Kuma then posts normally. Embed `timestamp` is not stored. |
| Uptime Kuma 2.5.13 | Slack (rich message) | `text`, `channel`, `username`, `attachments[].blocks` (`header`, `section` fields, `actions` button) | secret path | `200 ok` | The `actions` block is not interactive: the button label is kept as text and a fallback notice is recorded. |
| Grafana 12.3.1 | Discord | `username`, long `content`, one embed with `title`, `url`, `color`, `footer` | secret path | `204` | Footer is noted, not shown. Grafana retried injected `503` answers on its own and the alert was stored once. |
| Grafana 12.3.1 | Slack | `username`, `attachments[]` with `title`, `title_link`, `text`, `fallback`, `footer`, `color`, `ts` | secret path | `200 ok` | Title link, color and footer are not stored. Retried injected `503` answers; stored once. |
| Home Assistant 2026.12.0 | Discord, Slack | `rest_command` with `content` and `username`, or `text` | secret path | `204`, `200 ok` | Home Assistant's built-in Discord and Slack integrations call the vendors' fixed API addresses and cannot post to Recapito; `rest_command` (or any webhook-capable notifier) can. Retries were not exercised for Home Assistant. |
| curl 8.11.1 | Discord, Slack | JSON, `payload_json` multipart, `?wait=true`, unsupported `components` and `files` | secret path | `204`; `200` with `id`; `400` listing `components, files`; `200 ok`; `400 no_text` | `curl --retry` survived injected `503` answers; stored once. |

Retries were not exercised for Uptime Kuma. The injected `503` answers come from the recording proxy (`flaky-` labels); the real storage-lock `503` is covered by Go tests.
