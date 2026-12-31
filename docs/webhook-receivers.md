# Webhook receivers

Recapito has a [generic webhook](#generic-webhook) and accepts a subset of two webhook formats. No Discord or Slack account is involved and nothing is forwarded to either service: a sender that lets you set the webhook URL can post to Recapito instead.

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
| `content` | Message text, up to 2,000 characters (`400` above). Discord's marks are shown as [styles](message-model.md#styles). |
| `embeds` | Up to 10. `title`, `description`, `url` (http/https only), `color`, `fields` (up to 25, with `inline`) are stored; Discord's own length limits apply. Without `content`, the text is built from each embed's description and `name: value` field lines. |
| `username` | Used as the title when no embed has one; also kept in `metadata.extras`. |
| `avatar_url` | Kept as `metadata.icon_url` when http/https; never fetched. |
| embed `image`, `thumbnail`, `video`, `footer`, `author` | Not shown; each is listed in `metadata.fallback_notices`. |
| `tts`, `allowed_mentions`, `flags`, `nonce` | Ignored (they only change how Discord itself delivers). |

An embed with nothing but a color is empty. A payload with no `content` and nothing readable in its embeds answers `400`, code `50006`.

**Unsupported features do not cost you the alert.** `components`, `poll`, `attachments`, `thread_name`, `applied_tags`, `sticker_ids` and the `thread_id` query parameter are not shown. The message is stored with what can be read, and `metadata.fallback_notices` names each one, which the admin web app and the Android app display. A poll's question becomes the text when there is no other. A message with only `components` has nothing to show and answers `400`, code `50006`.

**Files** (multipart file parts) are kept as [attachments](message-model.md#attachments). The `image` of an embed becomes a link under the message, which the server does not fetch; `attachment://name` refers to a file in the same request.

Answers: `204 No Content` by default. With `?wait=true`, `200` and a message object holding `id` (Recapito's message id, a string such as `msg_…`, not a Discord snowflake), `content`, `embeds`, `timestamp` and `webhook_id`. Other errors use Discord's `{"message","code"}` shape; `429` adds `retry_after` and a `Retry-After` header; `503` means nothing was stored.

## Slack format

Content types: `application/json`, or `application/x-www-form-urlencoded` with the JSON in a `payload` field.

| Field | Handling |
|---|---|
| `blocks` (up to 50), and `blocks` inside an attachment | `header` becomes the title. `section` (text and fields), `context` and `divider` are the supported subset. Any other block type is shown as the text it carries (its text, fields, elements, `alt_text`), or `[unsupported block: type]`, and is listed in `metadata.fallback_notices`. |
| `text` | Slack's notification fallback. It is the body when nothing else is readable and otherwise the title when there is no header block. |
| `attachments` (legacy, up to 100) | `pretext`, `title`, `text` and `fields` become readable lines; `fallback` is used when nothing else is present. Colors, footers, images and links are not shown. |
| `channel`, `username`, `icon_emoji`, `thread_ts` | Ignored. |
| Marks such as `*bold*` and `<url\|label>` | Shown as [styles](message-model.md#styles). `"mrkdwn": false` leaves `text` as it is. |

Answers are plain text: `200 ok`, or one of `invalid_payload` (`400`, also invalid JSON, too many blocks, text over 32,768 characters), `no_text` (`400`), `payload_too_large` (`413`), `invalid_token` (`403`), `action_prohibited` (`403`), `rate_limited` (`429` with `Retry-After`), `service_unavailable` (`503`, nothing stored).

Mattermost and Rocket.Chat incoming webhooks use the same shape, so their senders work with this address. A Mattermost `props.card` is added to the text, an attachment's `title_link` becomes the message's link, and `channel`, `username`, `alias`, icons, colors and images are ignored. A sender that builds the address itself as `<server>/hooks/<token>` cannot be pointed here; it needs a field for the whole webhook URL.

## Generic webhook

For a service that can only POST to an address. Create a `webhook` integration and give the service `POST /hooks/webhook/<secret>`. The secret works like the ones above.

```bash
curl -H 'Content-Type: application/json' -d '{"title":"Backup finished","message":"0 errors"}' "$HOOK"
```

| Body | How it is read |
|---|---|
| JSON object or array | Fields, as below. |
| `application/x-www-form-urlencoded`, `multipart/form-data` | Each form field is a field. Files are kept as [attachments](message-model.md#attachments). |
| Anything else | The body is the message text. A body that says it is JSON and is not, or is nested more than 32 levels deep, gets a notice too. |

Without a chosen field, the title comes from `title` or `subject`, and the text from `message`, `text` or `body`. When there is no text field, the whole payload is shown, formatted.

**Choosing fields.** After one delivery, the integration's page lists the values in the last payload. Set the path of the title, text, priority and link, such as `alerts.0.labels.alertname`; a number steps into a list, and `a|b` takes the first of the two that is there. There is no template language, and a key containing a dot or `|` cannot be chosen. A chosen field missing from a payload does not lose the alert: it is detected as above and a notice says so.

Priority accepts `1`–`5` and `min`, `low`, `default`, `normal`, `info`, `high`, `warning`, `warn`, `urgent`, `max`, `critical`, `error`. Anything else is `default`, with a notice. A link must be `http` or `https`.

**Alertmanager.** Select **Use Alertmanager fields**, save, and point a `webhook_configs` receiver at the address:

```yaml
receivers:
  - name: recapito
    webhook_configs:
      - url: https://push.example.com/hooks/webhook/<secret>
```

The title is the group's summary or alert name, the text its description, the priority its `severity` label, and the link the Alertmanager address. A resolved notification keeps the same severity; its text says `resolved` when the group has no shared description or summary.

**Answers.** `200` with `{"id":"msg_…"}`. An empty request is `400`, text fields over the body limit `413`, too many requests `429`, and `503` means nothing was stored.

**The last payload** is kept so you can choose fields. Only the signed-in admin can read it. It is deleted after the retention time, when you clear the history, and with the integration.

## Apprise

`POST /notify/<credential>`, or `POST /notify` with the credential in `X-Apprise-Config-ID`, as current Apprise clients send it. When both are present the header wins. Without either, `/notify` is an ordinary ntfy topic name.

| Apprise field | In Recapito |
| --- | --- |
| `body` | Message text. A `text/plain`, `text/markdown` or `text/html` request is all body. |
| `title` | Title. Also `X-Apprise-Title` or `?title=`. |
| `type` | `info` and `success` default priority, `warning` high, `failure` urgent. Also `X-Apprise-Type` or `?type=`. |
| `format` | `markdown` and `html` are shown as [styles](message-model.md#styles). |
| `urls` | Not used and not stored: Recapito does not forward messages. |
| `tag` | Ignored. |
| Attachments and files | Kept as [attachments](message-model.md#attachments); an address is kept as a link and not fetched. Files inside a JSON body count towards the 64 KiB body limit, so send larger ones as a form, as the `apprise` client does. |

A stored message answers `200` with `{"error": null, "id": "…"}`. Errors are `{"error": "reason"}`. Recapito does not serve the rest of Apprise API (saved configurations, `/status`, the web pages).

## Telegram format

`GET` or `POST /bot<credential>/<method>`, with parameters in the query, a form, multipart or JSON. Method names are not case sensitive.

| Method | In Recapito |
| --- | --- |
| `sendMessage` | `text` is the message. |
| `sendPhoto`, `sendDocument` | `caption` is the message. An uploaded file is kept as an [attachment](message-model.md#attachments) and an address as a link that is not fetched. A Telegram file ID means nothing here, and a notice says so. |
| `getMe` | Answers with the integration's name, for tools that check the token. |
| any other | `404`. In particular there is no `getUpdates`, so a tool cannot look up a chat ID: type any number. |

With `parse_mode` `HTML`, `MarkdownV2` or `Markdown`, the text is shown with its [styles](message-model.md#styles); in HTML the first link becomes the message's link. `disable_notification` gives low priority. `reply_markup` buttons are not shown. Errors use the Bot API's `{"ok": false, "error_code": …, "description": …}`.

## Retries

Recapito answers only after the message is committed. Any non-2xx answer means nothing was stored, so a sender's retry cannot double-store. `429` and `503` carry `Retry-After`. A request whose answer is lost on the network after the commit is stored twice when retried: neither format has an idempotency key.

Refused attempts count against the integration's publish budget the same as accepted ones.

## Verification against real senders

`scripts/e2e-senders.sh` starts Recapito and drives Uptime Kuma 2.5.13, Grafana, Home Assistant and curl from Docker containers, recording what each sent into `server/testdata/fixtures/senders/`; `go test ./internal/api` replays those recordings. See the script's header for what it needs and how to run it. Results per sender are in [compatibility-matrix.md](compatibility-matrix.md).
