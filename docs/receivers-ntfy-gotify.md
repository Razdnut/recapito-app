# ntfy and Gotify receivers

The server accepts messages in the publish formats of ntfy (2.38.4) and Gotify (3.2.0). Each integration created by the admin has one source credential (`rcp_src_…`, shown once). A sender uses that credential the way it would use an ntfy token or a Gotify application token. Recorded requests and answers from both servers are replayed against these receivers in `server/internal/api/receivers_test.go`, and [`scripts/release-check/contracts.sh`](../scripts/release-check/contracts.sh) sends the same live requests to both servers and Recapito and compares the answers. The [release report](release-report.md) archives that script's results; the deviations below that it does not list, such as accepted `view` actions, `Icon` and `Markdown`, and refused `broadcast` actions, are covered by the receiver tests and the recorded sender fixtures, not by live comparison.

Every accepted message is saved to SQLite before the sender gets its answer, then appears in the private API and event stream like any other message. A rejected request stores nothing.

## ntfy

An ntfy integration has a topic: 1-64 letters, digits, `_` or `-`, and not `api`, `hooks`, `healthz`, `assets` or `message`, which the server serves itself on a single host.

| Request | Meaning |
|---|---|
| `POST` or `PUT /{topic}` | Publish. The body is the message text. |
| `POST` or `PUT /` with a JSON body | Publish in ntfy's JSON form (`topic`, `message`, `title`, `priority`, `tags`, `click`), as Uptime Kuma sends it. |
| `GET /{topic}/json` | JSON lines of new messages, held open; starts with an `open` event and sends `keepalive` events. |
| `GET /{topic}/json?poll=1` | One batch, then the connection ends. |

Authentication: `Authorization: Bearer <credential>`, or Basic with the credential as password and any username (`curl -u :<credential>`). A missing, unknown, disabled, rotated or wrong-topic credential, or one of another protocol, gets ntfy's `403`. A credential reads and writes only its own topic. Reading back with a source credential is a deliberate widening of the "write-only" source class so ntfy's own subscribe command works; it exposes only that integration's messages.

Options, as header, query parameter or JSON field:

| Option | Headers and query names | Notes |
|---|---|---|
| title | `Title`, `X-Title`, `t` | Shown up to 250 characters; a longer one is shortened with a notice. RFC 2047 encoded headers are decoded. |
| priority | `Priority`, `X-Priority`, `Prio`, `p` | `1`-`5`, `min`, `low`, `default`, `high`, `max`, `urgent`. Other values give ntfy's `40007`. |
| tags | `Tags`, `X-Tags`, `Tag`, `Ta` | Comma separated, up to 20, 64 characters each; more are cut with a notice. |
| click | `Click`, `X-Click` | `http` or `https`; any other link is dropped with a notice. |
| message | `Message`, `X-Message`, `m` | Alternative to the body. When both are sent, the body is used, with a notice. |

When two aliases of one option carry different values, the first in the order above is used and a notice says so.

**An alert is not lost for a detail.** When a request asks for something Recapito does not do, the message is stored and delivered, and `metadata.fallback_notices` names what was not applied. The admin web app shows it in the history and the Android app in the message detail. A request is refused only when there is nothing to deliver or its meaning is unclear: a bad credential, an invalid priority, no content, malformed JSON, or text over the size limit.

Deviations from ntfy 2.38.4:

- Options that are noted and not carried out: `Email`, `Call`, `Template`, `Cache`, `Firebase`, `UnifiedPush`, `Sequence-ID` (and their `X-` and short forms, and the JSON fields). The notice never repeats an email address or a phone number.
- `Delay` / `At` / `In`: the message is delivered at once, and the notice holds the time that was requested.
- An uploaded file (`Filename`, or a JPEG, PNG, GIF or WebP image as the whole body, as `curl -T photo.jpg` sends) is kept as an [attachment](message-model.md#attachments), within the limits given there. Without a `Message`, a text file within the body limit is also shown as text; for any other file the text names it. A file has to arrive within the server's 30 second read limit.
- `Attach` with an `http` or `https` address becomes a link under the message, named by `Filename` or by the address; the server does not fetch it, so its size and type are not known. With any other address, `Attach` is noted and not carried out.
- `Markdown` turns the text's marks into [styles](message-model.md#styles). Without it the text is stored as sent.
- `Icon` and `Actions` of every kind are accepted. The icon URL and the action labels and URLs are discarded, and a notice such as "ntfy icon, view actions were received and not applied" names only what was sent. Uptime Kuma sends a view action whenever a monitor has a URL, and an icon when one is set.
- An empty body with no title is `400`; ntfy stores the text `triggered`.
- `since` accepts `all`, `latest`, `none`, a duration (`10m`, `2h`, `1d`), a Unix timestamp, or a message id. An id that is no longer stored returns everything retained. Without `poll=1` the default is `none`; with it, `all`.
- `/sse`, `/raw` and `/ws` do not exist. Message ids are opaque strings (`msg_…`), not 12 characters.
- Answer bodies carry no `link` field.
- A wrong token gets `403`; ntfy answers `401` for a token it does not know and `403` only when none is sent.
- A topic with invalid characters, or a JSON publish without a topic, is `403` for the credential that cannot publish there; ntfy answers `404` and `400`.
- `DELETE` and other methods on a topic answer `405` in plain text; ntfy answers its JSON `404`.
- The answer to a JSON publish leaves out `priority` when it is the default, `3`; ntfy repeats the value sent.
- Text over the limit gets `413` (default 64 KiB); ntfy answers `400` once the message passes 4096 bytes.
- A `Click` URL that is not `http` or `https` is not stored; ntfy stores it.

## Gotify

`POST /message` with a Gotify application credential as `X-Gotify-Key`, a `token` query parameter, or `Authorization: Bearer`. When more than one is present, only the first in that order is used: a bad header is never replaced by a good query token. A bad credential gets Gotify's `401`.

Bodies: `application/json`, `application/x-www-form-urlencoded` and `multipart/form-data` (`curl -F`) with `title`, `message` and `priority`. File parts are kept as [attachments](message-model.md#attachments), which Gotify itself does not do. The answer is Gotify's message object: `id` (the server cursor), `appid` (a stable number per integration), `message`, `title`, `priority` (the value sent) and `date`.

Deviations from Gotify 3.2.0:

- Priority outside 0-10 is treated as the nearest end of the scale, with a notice; the answer repeats the value sent, as Gotify does. Priorities are mapped to five levels and marked lossy, with the original value kept.
- A message without a title is stored with the integration's name as title, as Gotify clients show the application name.
- The extra `client::display` with `contentType` `text/markdown` turns the text's marks into [styles](message-model.md#styles). Other `extras` are accepted and not applied; the stored message carries a fallback notice saying so.
- No `/application`, `/client`, `/stream` or other Gotify API endpoints. `GET` and `PUT /message` are not Gotify's answers: they do not return Gotify's `401` and `404`.
- A request body of another content type than JSON, form or multipart gets `415`; Gotify answers `400` for the missing message.
- A body over the limit gets `413`; Gotify 3.2.0 accepted a 100 000-byte message.

## Limits and errors

Text and form fields over `RECAPITO_MAX_BODY_BYTES`, and uploads over 25 MiB, get `413`. Each integration has its own publish rate budget (`429` with `Retry-After`). If SQLite cannot take the write, the answer is `503` with `Retry-After` and nothing is stored. Errors use each protocol's own JSON shape: ntfy `{"code","http","error"}`, Gotify `{"error","errorCode","errorDescription"}`. Request logs hold the route pattern only, so topics and query tokens never reach them.
