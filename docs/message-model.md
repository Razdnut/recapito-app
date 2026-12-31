# Internal Message Model and Priority Table

Recapito translates every supported inbound protocol into a single internal `Message` structure before persisting it to SQLite and fanning it out to connected devices and the admin webapp.

## Internal message schema

Defined in `server/internal/model/message.go`:

| Field | Type | Required | Notes |
|---|---|---|---|
| `id` | `string` | Yes | Stable unique identifier generated on receipt; clients deduplicate by `id` under at-least-once delivery. |
| `cursor` | `int64` | When persisted | Strictly increasing server sequence number used for catch-up pagination and stream resume. |
| `source.integration_id` | `string` | Yes | Internal identifier of the integration that accepted the message. |
| `source.protocol` | `string` | Yes | One of `ntfy`, `gotify`, `discord`, `slack`, `webhook`, `apprise`, `telegram`, or `recapito` for messages the server writes itself, such as security alerts. |
| `source.name` | `string` | Optional | Human-readable integration label configured by the admin. |
| `source.topic` | `string` | Optional | Topic name (used by `ntfy`). |
| `received_at` | RFC3339 UTC | Yes | Server timestamp when the message was accepted. |
| `title` | `string` | Optional | Plain text title. Never rendered as HTML. |
| `text` | `string` | Conditional | Plain text body. Never rendered as HTML. At least one of `title`, `text`, or `metadata.embeds` must be non-empty. |
| `styles` | `{style, start, end}[]` | Optional | Parts of `text` its sender styled: `bold`, `italic`, `underline`, `strike` or `code`, from `start` up to `end` in UTF-16 code units. At most 200. See [Styles](#styles). |
| `attachments` | `{id, name, type, size}[]` or `{name, url}[]` | Optional | At most 10 files sent with the message. See [Attachments](#attachments). |
| `priority.original.scale` | `string` | Yes | Native priority scale: `ntfy`, `gotify`, or `none`. |
| `priority.original.value` | `int` | When scale != `none` | Native numeric priority value preserved verbatim. |
| `priority.original.raw` | `string` | Optional | Original string alias when supplied (for example, `urgent` or `max` in ntfy). |
| `priority.mapped` | `string` | Yes | Normalized internal level: `min`, `low`, `default`, `high`, or `urgent`. |
| `priority.mapped_rank` | `int` | Yes | Numeric rank `1`..`5` matching `priority.mapped`. |
| `priority.lossy` | `bool` | Yes | `true` when multiple distinct native priority values collapse into one mapped level. |
| `metadata.tags` | `string[]` | Optional | Tags from ntfy (`Tags` / `X-Tags` / `Tag`). |
| `metadata.click_url` | `string` | Optional | Action link (`Click` / `X-Click`). Opened only on explicit user tap. |
| `metadata.icon_url` | `string` | Optional | Remote icon or avatar URL. Never fetched automatically. |
| `metadata.embeds` | `EmbedSummary[]` | Optional | Supported subset of Discord-format embeds (`title`, `description`, `url`, `color`, `fields`). |
| `metadata.fallback_notices` | `string[]` | Optional | What the server received and did not apply, such as a file over the limit, a delay or an unrecognized Slack block. Shown to the reader in the admin web app and in the Android message detail. |
| `metadata.extras` | `map[string]string` | Optional | Bounded string key/value metadata. |

### Untrusted content rule

`title`, `text`, embed strings, and fallback notices are always treated as untrusted plain text:

- The admin webapp and Android app must never render them as HTML.
- Links and remote images are never fetched automatically; they require explicit user interaction.
- Inbound HTTP action buttons (such as ntfy `Actions`) are rejected or disabled in v1.

### Attachments

An entry of `attachments` is one of two things:

- **A file the server keeps**: `id`, `name`, `type` and `size` in bytes. Clients read it from [`GET /api/v1/attachments/{id}`](private-api.md#52b-download-an-attachment). `type` comes from the content, not from what the sender says: PNG, JPEG, GIF and WebP are named as such and shown, and anything else, SVG included, is `application/octet-stream` and only downloaded.
- **A file the sender linked to**: `name` and `url`, an `http` or `https` address. The server never fetches it, because a sender could then make it reach other machines on its network, and clients open it only on a tap or click.

A file is kept in the database with its message: it counts towards the storage limit, is part of a backup and is deleted with the message. The limits are:

- one file: 10 MiB, which the admin changes on the **Settings** page, from 0 (keep none) to 25 MiB;
- one message: 10 files, and together a quarter of the storage limit;
- one request: 25 MiB, above which it is refused with `413`.

A file over a limit is left out, and a notice gives its name and the reason. The message itself always arrives. A message with files and nothing else gets a text that names them.

### Styles

The server reads the sender's marks, removes them from `text` and lists what they covered in `styles`. Clients never parse marks: they apply five fixed styles to ranges of plain text, so a message cannot add an element, a link or a script. A client ignores a style it does not know and a range that does not fit the text.

| Source | Marks read |
|---|---|
| Slack | `*bold*`, `**bold**`, `_italic_`, `~strike~`, `` `code` ``, code blocks, `<address\|label>`, mentions, and `&amp;` `&lt;` `&gt;`. A `plain_text` object has no marks. |
| Discord | `**bold**`, `*italic*`, `_italic_`, `__underline__`, `~~strike~~`, code, `# headings` (as bold), `[label](address)`, backslash escapes. |
| ntfy with `Markdown`, Gotify with `client::display` `text/markdown`, Apprise `markdown` | As Discord, with `__bold__`. |
| Telegram | The marks or tags of the request's `parse_mode`. |
| Apprise `html` | Bold, italic, underline, strike, code, headings; blocks become lines and other tags are dropped. |
| Generic webhook, shared endpoint, or no format declared | None: the text is shown as it was sent. |

A link's address is written after its label, except the first link of an HTML text, which becomes `metadata.click_url`. Marks inside an address or a word (`snake_case`, `*.log`), marks without a pair, lists, quotes and tables stay as written. Titles lose their marks and get no styles. Messages stored before 0.10.0 keep the marks in their text.

## Priority conversion table

Protocols disagree on priority scales. Recapito preserves the native value in `priority.original` and maps it to a 5-level internal scale (`min` = 1, `low` = 2, `default` = 3, `high` = 4, `urgent` = 5) for notification channel selection and UI display.

Because mapping from a finer scale loses granularity, UIs must not present a mapped level as identical to the original value when `priority.lossy` is `true`; detail views show both the mapped level and the original value.

### ntfy (scale `ntfy`, 1–5, non-lossy)

| ntfy input (header or JSON) | `original.value` | `mapped` | `mapped_rank` | `lossy` |
|---|---:|---|---:|---|
| `1` or `min` | `1` | `min` | `1` | `false` |
| `2` or `low` | `2` | `low` | `2` | `false` |
| `3`, `default`, or omitted | `3` | `default` | `3` | `false` |
| `4` or `high` | `4` | `high` | `4` | `false` |
| `5`, `max`, or `urgent` | `5` | `urgent` | `5` | `false` |
| Any other value | — | Rejected (`400`) | — | — |

### Gotify (scale `gotify`, 0–10, lossy)

Gotify's `POST /message` accepts an integer priority (`0` when omitted, documented 0–10 scale). Recapito maps 0–10 to five levels and sets `lossy: true`:

| Gotify `priority` | `original.value` | `mapped` | `mapped_rank` | `lossy` |
|---|---:|---|---:|---|
| `0` (or omitted) | `0` | `min` | `1` | `true` |
| `1`, `2`, `3` | `1`–`3` | `low` | `2` | `true` |
| `4`, `5`, `6` | `4`–`6` | `default` | `3` | `true` |
| `7`, `8` | `7`–`8` | `high` | `4` | `true` |
| `9`, `10` | `9`–`10` | `urgent` | `5` | `true` |
| `< 0` | as sent | `min` | `1` | `true` |
| `> 10` | as sent | `urgent` | `5` | `true` |

> Note: Gotify's official server accepts arbitrary integers outside 0–10 (see `docs/compatibility-matrix.md` and recorded fixtures). Recapito accepts them too, treats them as the nearest end of the scale, and records a fallback notice.

### Discord- and Slack-format webhooks (scale `none`, non-lossy)

| Protocol | `original.scale` | `original.value` | `mapped` | `mapped_rank` | `lossy` |
|---|---|---|---|---:|---|
| Discord webhook | `none` | omitted | `default` | `3` | `false` |
| Slack webhook | `none` | omitted | `default` | `3` | `false` |

## Android notification channel mapping (reference for Piece 6)

| `mapped` | `mapped_rank` | Android channel importance |
|---|---:|---|
| `min` | `1` | `IMPORTANCE_MIN` |
| `low` | `2` | `IMPORTANCE_LOW` |
| `default` | `3` | `IMPORTANCE_DEFAULT` |
| `high` | `4` | `IMPORTANCE_HIGH` |
| `urgent` | `5` | `IMPORTANCE_HIGH` (distinct urgent channel) |
