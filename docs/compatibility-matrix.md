# Compatibility matrix

Recapito implements selected receiving interfaces. A sender must let you configure a destination URL for your server. These results do not establish compatibility with every version, official mobile app, or upstream feature.

## Receivers on this repository version

| Format | Implemented | Evidence | Not covered or not supported |
| --- | --- | --- | --- |
| ntfy | `POST` / `PUT` topic text; JSON publish on `/`; authenticated `/{topic}/json` subscription and polling. | Requests and responses recorded against `binwiederhier/ntfy:v2.38.4`, including aliases, priority and auth errors, and `poll=1&since=all`. Receiver tests replay the recorded fixtures. | No raw, SSE, or WebSocket endpoints. Attachments, delays, email, calls, icons and actions are not carried out: the message is still delivered, and the web and Android views list what was not applied. The upstream apps are not verified. |
| Gotify | `POST /message` with JSON or form data and a Gotify-style message response. | Requests and responses recorded against `gotify/server:3.2.0`, including header/query/Bearer auth, priorities, and missing token or message. Receiver tests replay the recorded fixtures. | No Gotify admin endpoints or stream. `extras` other than Markdown, and files, are noted but not applied. The upstream apps are not verified. |
| Discord-format webhook | JSON or multipart `payload_json`; text and selected embed fields; `204` or `200` with `?wait=true`. | Recorded sender results below; replayed against the Recapito receiver in Go tests. | No Discord account or bot integration. Files, threads, polls and interactive components are not shown; the message is still delivered and lists them. |
| Slack-format webhook | JSON or form `payload`; text, selected blocks, and legacy attachments; `200 ok`. | Recorded sender results below; replayed against the Recapito receiver in Go tests. | No Slack account or app installation, interactive actions, or file uploads. Unsupported blocks may fall back to text. |
| Generic webhook | `POST /hooks/webhook/<secret>` with JSON, form, multipart or text; chosen fields. | Go receiver tests; one alert from a real `prom/alertmanager:v0.28.1` with the preset fields. | No template language. Files are not stored. |
| Apprise | `POST /notify/<credential>` or `X-Apprise-Config-ID`; JSON, form, multipart or text. | Go receiver tests; the `apprise` 2.4.0 client with JSON, form, `?v=1` and attachments. | No forwarding, saved configurations or attachments. |
| Telegram format | `sendMessage`, `sendPhoto`, `sendDocument`, `getMe` on `/bot<credential>/`. | Go receiver tests; `prom/alertmanager:v0.28.1` and `python-telegram-bot`. | Only for tools whose Bot API address can be changed. |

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
| curl 8.11.1 | Discord, Slack | JSON, `payload_json` multipart, `?wait=true`, unsupported `components` and `files` | secret path | `204`; `200` with `id`; `400` listing `components, files`; `200 ok`; `400 no_text` | The `400` listing unsupported features is what version 0.1.0 answered; the message is now stored and answered `204`. `curl --retry` survived injected `503` answers; stored once. |

Retries were not exercised for Uptime Kuma. The injected `503` answers come from the recording proxy (`flaky-` labels); the real storage-lock `503` is covered by Go tests.

## Recorded sender results for ntfy and Gotify

Requests were recorded by running each sender's own code in its pinned image against a local listener, then replayed against the receivers in `TestRecordedNtfyAndGotifySenders` (fixtures `kuma-ntfy-*`, `kuma-gotify-*`, `apprise-*` in `server/testdata/fixtures/senders`). Each request is either stored with its title, text and priority or answered with the documented error; the Answer column is what Recapito answers on replay. The senders' own listeners answered `200`, so the recording shows what was sent, not Recapito's earlier answers, except the `400` Uptime Kuma got before this change.

| Sender (version) | Protocol | Fields it sent | Credential location | Answer | Deviations and notes |
|---|---|---|---|---|---|
| Uptime Kuma 2.5.13 | ntfy | `POST /` JSON: `topic`, `message`, `title` (`<Name> Down/Up [Uptime-Kuma]`), `priority`, `tags`; `actions` (one `view` entry) when the monitor has a URL; `icon` when set | `Authorization: Bearer <token>`, or Basic with the form's username and password; none when neither is set | `200` with ntfy's message object; `403` with no credential | `actions` and `icon` used to get `400` and no alert arrived. They are now accepted: title, text and priority are stored, the icon URL and action details are discarded, and the API metadata carries the notice "ntfy icon, view actions were received and not applied". |
| Uptime Kuma 2.5.13 | ntfy priority | `priority` 5 on down and 4 on up with the form defaults | n/a | stored as urgent (down) and high (up) | The form's two priority fields (priority and down priority) both default to 5, so every down alert is urgent until they are lowered. |
| Uptime Kuma 2.5.13 | Gotify | `POST /message?token=<token>` JSON: `message`, `priority` (default 8), `title` (`Uptime-Kuma`) | `token` query parameter | `200` with Gotify's message object; `401` for an unknown token | Priority 8 is stored as high, 3 as low. A trailing slash in the server URL makes no difference. |
| apprise 2.1.0 | ntfy | `POST /` JSON: `topic`, `title`, `message`; no `priority` | `ntfy://user:credential@host/topic` sends it as the Basic password. `ntfy://host/topic`, `?key=credential` and `ntfy://:credential@host/topic` send none; `?auth=` is rejected by the command | `200` for the Basic form; `403` for the three that send none | Use the `user:credential@` form with any user name. Stored with default priority. |
| apprise 2.1.0 | Gotify | `POST /message` JSON: `priority` 5, `title`, `message` | `X-Gotify-Key` header, from `gotify://host/credential` or `gotify://host:port/credential`; `gotify://credential@host` is rejected by the command | `200` | Priority 5 is stored as default. |
| Home Assistant 2026.12.0 | ntfy, Gotify | not recorded | not recorded | not recorded | Its ntfy and Gotify integrations only exist as setup flows that call extra endpoints on the server; no recording was made and no compatibility is claimed. |

Apprise's Telegram, Discord and Slack addresses post to fixed vendor addresses and cannot reach Recapito.
