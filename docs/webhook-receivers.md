# Discord- and Slack-format receivers

Recapito accepts a subset of two webhook formats. No Discord or Slack account is involved and nothing is forwarded to either service: a sender that lets you set the webhook URL can post to Recapito instead.

## Addresses and secrets

Create a `discord` or `slack` integration in the admin API. The response carries `webhook_url` once, together with the credential:

```
POST /hooks/discord/<secret>
POST /hooks/slack/<secret>
```

`<secret>` is the integration's source credential (`rcp_src_…`). Each integration has its own, rotating it replaces the address at once, and a secret works only on its own protocol's path. The listing endpoints never return the URL again. Logs record the route as `/hooks/discord/{secret}` and never the path, query or body.

An unknown, wrong-protocol or malformed secret gets the same answer (Discord `401` with code `50027`, Slack `403 invalid_token`), and repeated failures from one address end in `429`. A disabled integration answers Discord `403` / Slack `403 action_prohibited`.

## Discord format

Content types: `application/json`, or `multipart/form-data` with a `payload_json` part.

| Field | Handling |
|---|---|
| `content` | Message text, up to 2,000 characters (`400` above). |
| `embeds` | Up to 10. `title`, `description`, `url` (http/https only), `color`, `fields` (up to 25, with `inline`) are stored; Discord's own length limits apply. Without `content`, the text is built from each embed's description and `name: value` field lines. |
| `username` | Used as the title when no embed has one; also kept in `metadata.extras`. |
| `avatar_url` | Kept as `metadata.icon_url` when http/https; never fetched. |
| embed `image`, `thumbnail`, `video`, `footer`, `author` | Not shown; each is listed in `metadata.fallback_notices`. |
| `tts`, `allowed_mentions`, `flags`, `nonce` | Ignored (they only change how Discord itself delivers). |

An embed with nothing but a color is empty. A payload with no `content` and nothing readable in its embeds answers `400`, code `50006`.

**Unsupported features do not cost you the alert.** `components`, `poll`, `attachments`, `thread_name`, `applied_tags`, `sticker_ids`, the `thread_id` query parameter and files (multipart file parts) are not shown. The message is stored with what can be read, and `metadata.fallback_notices` names each one, which the admin web app and the Android app display. Files are read and discarded, up to 25 MiB; their names go in a notice, and in the text when the message has no other. A poll's question becomes the text when there is no other. A message with only `components` has nothing to show and answers `400`, code `50006`.

Answers: `204 No Content` by default. With `?wait=true`, `200` and a message object holding `id` (Recapito's message id, a string such as `msg_…`, not a Discord snowflake), `content`, `embeds`, `timestamp` and `webhook_id`. Other errors use Discord's `{"message","code"}` shape; `429` adds `retry_after` and a `Retry-After` header; `503` means nothing was stored.

## Slack format

Content types: `application/json`, or `application/x-www-form-urlencoded` with the JSON in a `payload` field.

| Field | Handling |
|---|---|
| `blocks` (up to 50), and `blocks` inside an attachment | `header` becomes the title. `section` (text and fields), `context` and `divider` are the supported subset. Any other block type is shown as the text it carries (its text, fields, elements, `alt_text`), or `[unsupported block: type]`, and is listed in `metadata.fallback_notices`. |
| `text` | Slack's notification fallback. It is the body when nothing else is readable and otherwise the title when there is no header block. |
| `attachments` (legacy, up to 100) | `pretext`, `title`, `text` and `fields` become readable lines; `fallback` is used when nothing else is present. Colors, footers, images and links are not shown. |
| `channel`, `username`, `icon_emoji`, `thread_ts`, `mrkdwn` | Ignored. Text is stored as typed, including Slack's `*bold*` and `<url|label>` markup, and is always shown as plain text. |

Answers are plain text: `200 ok`, or one of `invalid_payload` (`400`, also invalid JSON, too many blocks, text over 32,768 characters), `no_text` (`400`), `payload_too_large` (`413`), `invalid_token` (`403`), `action_prohibited` (`403`), `rate_limited` (`429` with `Retry-After`), `service_unavailable` (`503`, nothing stored).

## Retries

Recapito answers only after the message is committed. Any non-2xx answer means nothing was stored, so a sender's retry cannot double-store. `429` and `503` carry `Retry-After`. A request whose answer is lost on the network after the commit is stored twice when retried: neither format has an idempotency key.

Refused attempts count against the integration's publish budget the same as accepted ones.

## Verification against real senders

`scripts/e2e-senders.sh` starts Recapito and drives Uptime Kuma 2.5.13, Grafana, Home Assistant and curl from Docker containers, recording what each sent into `server/testdata/fixtures/senders/`; `go test ./internal/api` replays those recordings. See the script's header for what it needs and how to run it. Results per sender are in [compatibility-matrix.md](compatibility-matrix.md).
