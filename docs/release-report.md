# Release report

Results of the [release check](release-check.md), per integration. Each row names the version tested, the cases run, and what differed. Nothing here says an integration is "compatible" in general: a row covers only the cases listed, on the version listed.

Recorded against the source tree at the commit that added this file. Rerun the scripts for any later version and replace the tables.

## ntfy 2.38.4

Run by `scripts/release-check/contracts.sh`: the same request goes to a real ntfy server (default access denied, admin token) and to Recapito, and status, content type and JSON key set are compared. 23 cases: 13 answer the same, 10 differ. The script fails if a case's relation differs from the one it states, so a new difference cannot pass unseen. The counts and tables below are the archived results of the run at the commit above. Since then the script replaced its `Actions` case (a `view` entry) with an `http` entry, because Recapito now accepts `view` actions; rerun it to refresh the tables. After 0.1.0, Recapito also stopped refusing alerts for a detail: the `400` answers listed below for `Click`, `Delay`, `Actions` and Gotify priorities outside 0-10 no longer apply. The current behavior is in the [receiver reference](receivers-ntfy-gotify.md).

| Area | Result |
| --- | --- |
| Fields | `title`, `message`, `priority`, `tags`, `click` and the aliases `t`, `p`, `ta`, as headers, query parameters and JSON, answer with the same status and keys. |
| Auth | Bearer token and Basic with the token as password answer the same. |
| Answer | JSON publish leaves out `priority` when it is `3`; ntfy repeats it. The `link` key is ignored in the comparison. |

Deviations, each a case in the script:

- Wrong token: ntfy `401`, Recapito `403`.
- `Click` with a `javascript:` URL: ntfy accepts it, Recapito refuses with `400`.
- JSON publish without a topic: ntfy `400`, Recapito `403`.
- Topic with invalid characters: ntfy `404`, Recapito `403`.
- A topic other than the credential's: an ntfy admin token may publish, Recapito answers `403` by design.
- `DELETE`: ntfy `404` JSON, Recapito `405` plain text.
- `Delay` header, and `Actions` with an `http` entry: ntfy acts on them, Recapito refuses with `400`. The archived run sent a `view` entry for the second; the current script sends `http`. `broadcast` entries are covered by receiver tests, not by the script. `view` actions, `Icon` and `Markdown` are accepted: the text is stored as sent, the icon URL and action details are discarded, and only the API metadata records a fallback notice.
- Empty body: ntfy `200`, Recapito `400`.
- A 100 000-byte body: ntfy `400`, Recapito `413`.

Not covered: ntfy subscribe, attachments, e-mail and phone-call publishing, and ntfy's own users and ACL API. Recapito does not implement them.

## Gotify 3.2.0

Same method, with a real Gotify server. 21 cases: 12 answer the same, 9 differ.

| Area | Result |
| --- | --- |
| Fields | `title`, `message`, `priority`, JSON and form bodies answer with the same status and keys. |
| Auth | `X-Gotify-Key` header and `?token=` answer the same when valid. |

Deviations:

- Priority `11` or `-1`: Gotify `200`, Recapito `400`.
- `extras` is accepted but not echoed.
- A bad `X-Gotify-Key` with a good `?token=`: Gotify `200`, Recapito `401`, deliberately.
- `text/plain` body: Gotify `400`, Recapito `415`.
- A 100 000-byte body: Gotify `200`, Recapito `413`.
- `GET /message`: Gotify `401`, Recapito `404` (the web app's fallback).
- `PUT /message`: Gotify `404`, Recapito `403`.

Not covered: Gotify's application, client, user and stream endpoints. Recapito does not implement them.

## Discord-format and Slack-format webhooks

Run by `scripts/e2e-senders.sh all` with the real programs below. For each, the check reads the stored message (title and text) and the message count, so a duplicate or a lost message fails it. A flaky receiver in front, which loses the first answers, tests retries.

| Sender | Version | Format | Cases | Result |
| --- | --- | --- | --- | --- |
| curl | 8.11.1 | Discord | JSON, multipart, `?wait=true`, retries, and an unsupported-field request | 4 messages stored, as expected |
| curl | 8.11.1 | Slack | text, retries, and an empty-text request | 2 messages stored, as expected |
| Grafana alerting | 12.3.1 | Discord and Slack | firing alert, direct and through a flaky front | 1 message each, no duplicate after retry |
| Uptime Kuma | 2.5.13 | Discord and Slack | monitor down | 1 message each |
| Home Assistant | 2026.12.0 | Discord and Slack | `rest_command` | 1 message each |

Authentication is the secret in the URL path, which is the integration's own credential. A wrong secret gets `401` `Invalid Webhook Token` in the Discord format and `403` `invalid_token` in the Slack format.

Not covered: Telegram, WhatsApp and Apprise senders; Discord embeds beyond the fields the receiver reads; Slack blocks. A sender that retries after losing the answer can create a second message with a new id, because delivery is at least once.

## Isolation

`scripts/release-check/isolation.sh`: 54 checks, all pass. A source credential cannot read, and a device credential cannot publish; one integration's credential does not reach another's topic; admin routes need a session and a CSRF token; rotating, disabling, deleting and revoking take effect (a revoked device's stream closes within 10 seconds); the body limit gives `413`, the rate limit `429` with `Retry-After`, and failed logins and failed credentials are throttled; error answers do not echo a credential.

## Reliability

`scripts/release-check/reliability.sh`, 29 checks, all pass, on the image built from this tree:

- Three rounds of killing the server with `SIGKILL` under four parallel publishers: about 300 to 1 000 acknowledged messages per round, none lost, backup passes afterwards.
- Database locked by another process: `503` with `Retry-After` after about 5 seconds, nothing stored, recovery after release. `/healthz` answers `503` `degraded` after about 2 seconds while the lock is held, and `ok` after release.
- Stream resume with `Last-Event-ID` returns exactly the missed messages; a replay re-sends frames and the client discards repeats by id.
- Full volume (3 MiB): `503` with `Retry-After` after 21 to 31 acknowledged messages, every acknowledged message readable, recovery after space is freed, no credential in the container log. `/healthz` answers `503` `degraded` on the full volume, and `ok` once space is freed.

The first run of this check found `/healthz` answering `ok` in both faults, unlike the [health endpoint](private-api.md#4-health-endpoint) contract. The server now checks the write lock and the free space, and the check asserts both answers.

## Backup, restore, update, rollback, log masking

Run by `scripts/smoke-image.sh` in the image workflow, on every pull request, not by hand. Its result is the check named in the pull request, not a number in this file.

## Dependencies and licenses

`scripts/release-check/scans.sh`, 23 checks, all pass on sources:

- `govulncheck` 1.11.0: no vulnerabilities in the Go module graph.
- `npm audit`, production and all: 0 vulnerabilities.
- OSV, 81 Android release-runtime libraries: 0 advisories.
- Notices cover all 9 Go modules in the binary, the 4 production npm packages and the Android library groups. The review found `com.google.guava:listenablefuture` 1.0 missing; it is now listed.

Image scan with Trivy runs in the image workflow on each platform, `HIGH` and `CRITICAL`, fixed issues only.

## Image

`scripts/release-check/image.sh` and the `verify` job build and check each of `linux/amd64` and `linux/arm64`: size under 60 MB, user `10001:10001`, the `AGPL-3.0-or-later` label, `LICENSE` and `THIRD-PARTY-NOTICES` inside, `version` runs, and the container becomes healthy on a read-only root with every capability dropped. The publish step then checks that the pushed manifest lists both platforms. Results are in the workflow run for this change; a local image from an older build measured 9 MB.

## Android

On an emulator (Android 15, one device profile):

- Journey (`android/e2e/journey.sh`): 57 checks pass.
- Screens (`android/e2e/screens.sh`): 24 checks pass.
- Device conditions (`android/e2e/device-conditions.sh`): all pass.

| Condition | Result |
| --- | --- |
| Baseline | delivered in 145 to 1 284 ms |
| Screen off, battery unplugged | delivered |
| Forced deep Doze | delivered in about 250 to 570 ms, because the foreground service keeps its connection on stock Android 15 |
| Wi-Fi lost, mobile data on | reconnected in under 120 ms |
| Reboot, app not opened | service reconnects about 37 to 46 s after boot completes |
| Notification permission denied | no notification, connection stays up, message listed, app shows "Notifications are off" |

Not measured: any physical phone, vendor battery managers, radio behavior, and battery use. An emulator has no radio or battery. Phone results are not in this report and are not claimed.

## Open items

- Real phones: not run.
- Telegram, WhatsApp and Apprise are not receivers yet and were not tested.
