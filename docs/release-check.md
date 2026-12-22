# Release check

The release gate for Recapito: what is run before a version is cut, how to run each part, and what a pass does and does not show. The results of the latest run, per integration, are in the [release report](release-report.md). Nothing here labels an integration "compatible" in general; each claim names the version and the cases that support it.

| Plan item | Check | Where it runs |
| --- | --- | --- |
| HTTP contracts against ntfy and Gotify | [`scripts/release-check/contracts.sh`](../scripts/release-check/contracts.sh) | Docker, any machine; [Release check workflow](../.github/workflows/release-check.yml) |
| Real webhook sources, retries | [`scripts/e2e-senders.sh`](../scripts/e2e-senders.sh) | Docker; recordings in the [fixture index](../server/testdata/fixtures/README.md) |
| Isolation, revocation, rotation, limits | [`scripts/release-check/isolation.sh`](../scripts/release-check/isolation.sh) | Any machine with Go; Release check workflow |
| Reliability: crash, locked database, full disk, stream resume | [`scripts/release-check/reliability.sh`](../scripts/release-check/reliability.sh) | Docker; Release check workflow |
| Backup restore, update, rollback, log masking | [`scripts/smoke-image.sh`](../scripts/smoke-image.sh) | Container image workflow, every change to the image |
| Dependency scan, license review, image scan | [`scripts/release-check/scans.sh`](../scripts/release-check/scans.sh) | Release check workflow |
| Image size, both platforms, runs from the container | [`scripts/release-check/image.sh`](../scripts/release-check/image.sh) | Container image workflow, `verify` job |
| Android on an emulator | [`android/e2e/journey.sh`](../android/e2e/journey.sh), [`screens.sh`](../android/e2e/screens.sh), [`device-conditions.sh`](../android/e2e/device-conditions.sh) | A dedicated emulator |
| Android on phones | The [phone checklist](#phone-checklist) below | By hand, three makers |

## Contracts against the reference servers

`contracts.sh` starts the pinned reference servers (ntfy 2.38.4 and Gotify 3.2.0) and a Recapito built from the checkout, sends the same request to both, and compares the status code, the content type and the set of JSON keys of the answer (ntfy's documentation `link` field is ignored). Each case states the expected relation, `same` or `differs`. A `differs` case is a deviation that [the receiver reference](receivers-ntfy-gotify.md) documents; the script fails when a case relates differently from what it states, so a deviation cannot appear or vanish unnoticed. It writes one `case-NN.txt` per request, with both complete answers, and `results.tsv`.

The comparison covers the fields that senders read. It does not compare message ids, timestamps or header sets, and it does not compare answer text beyond the keys. The upstream mobile apps are not tested.

## Isolation

`isolation.sh` creates one integration of each protocol, a paired phone and an admin session, then tries every credential on every surface it should not reach: another topic, the other protocol's endpoint, the private API, the admin API, and the stream. It then rotates, disables, deletes and revokes, and checks that each takes effect on the next request and that a revoked phone's open stream closes. It also checks body, rate, login and failed-credential limits and that error answers do not echo a credential.

## Reliability

`reliability.sh` publishes from four parallel loops, kills the server with `SIGKILL` in the middle, restarts it, and compares what the server acknowledged with what is stored, three times. It then holds an exclusive SQLite lock from another process, resumes and replays the device event stream, and fills a 3 MiB volume under the container image. During the lock and on the full volume, `/healthz` must answer `503` with `degraded`, and `ok` again once each fault is cleared. The promise tested is **at least once**: an acknowledged message is never lost. A message whose answer the sender did not see may still be stored, so a sender that retries creates a second message with its own id.

## Scans

`scans.sh` runs `govulncheck` (reachable Go vulnerabilities), `npm audit` for the web app, an OSV lookup of every Android release-runtime library, a check that every Go module in the binary, every production npm package and every Android library family appears in [THIRD-PARTY-NOTICES](../THIRD-PARTY-NOTICES), and, given an image, a Trivy scan of its operating system packages. Advisories can appear without any change to this repository, so a failure of the scan on an unchanged commit means a dependency or base image needs an update, not that the checks are flaky.

## Phone checklist

Run on at least three phones from different makers, with the release APK and a server reachable over HTTPS. For each phone write down the maker, model, Android version and whether the maker's battery manager was left at its default.

1. Pair with a QR code. Send a message from each integration type and note how long each takes to appear.
2. Turn the screen off for 30 minutes and send one message every 5 minutes. Note which arrive within a minute.
3. Leave the phone idle and unplugged overnight; send three messages in the morning. Note the delay.
4. Switch between wifi and mobile data; walk out of wifi range and back.
5. Restart the phone and do not open the app. Send a message.
6. Deny the notification permission; check the message is still listed in the app.
7. Read **This phone** and the battery diagnosis: does it name the maker's restriction when the connection stalls?
8. Battery use: Android's battery screen after a day, compared with the same phone without the app.

[Back to the documentation index](README.md)
