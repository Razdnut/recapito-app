# Troubleshoot Recapito

## Startup and sign-in

| Symptom | Check |
| --- | --- |
| Docker reports `unauthorized` or `denied` | Check that the selected tag exists and your GitHub account has package read access. See [image access](install.md#image-access-and-local-build). |
| Container exits or `/healthz` is not OK | Start with `docker compose ps` and `docker compose logs recapito`, or `systemctl status recapito.service` and `journalctl -u recapito.service`. Confirm the database path is persistent and writable by the service account. |
| `docker compose logs recapito` shows `unable to open database file` with a data folder | The folder must be writable by UID and GID `10001`. Run `deploy/generate-compose.sh` again with `--force` and the same `--out` and `--data`, or run `sudo chown -R 10001:10001` on the folder. |
| Browser cannot reach the HTTPS URL | Check DNS, reachability of port 80 and your HTTPS port (443 unless you chose another), and `docker compose logs caddy` or `journalctl -u caddy`. Check the certificate and do not bypass certificate verification for a live deployment. |
| `/healthz` answers `{"status":"degraded"}` | Recapito cannot write to its database. Check that no other process, such as a SQLite shell, holds a write transaction open on the database, and that the database's volume has free space: `df -h` on the data folder, or `docker compose exec recapito df -h /data`. Deleting messages does not free space on the volume. |
| `/healthz` works but `/` shows no UI | The binary may not include web assets. Use the container, or rebuild with `make build` from the repository root. |
| Sign-in fails or returns to the login screen | Confirm the username and password were set in the active database. If valid sign-in does not persist, check the URL, HTTPS, and cookie settings. For isolated HTTP, follow the loopback quick start. |
| Startup says the schema is newer than supported | Start the newer binary or [restore a pre-update snapshot](backup.md#update-and-roll-back) under the older version. |

To reset a lost password on Compose, use the same Bash `read -s` and pipe as in the [install guide](install.md#compose-with-caddy), with `docker compose exec -T recapito recapito set-admin-password admin` in the pipeline. Use the original username if it is not `admin`. Resetting the password ends all current admin sessions.

## Sender requests

1. Use **Send test message** on the integration screen. If the test appears in **History**, the admin UI and store are working; it does not exercise your sender or the protocol adapter.
2. Run the matching [curl example](protocols.md) against the same base URL the sender uses. Confirm the request is a POST (or a supported ntfy PUT) to the correct path.
3. Compare the status with the table below. Share only redacted output; a URL may include a secret.

| Status or result | What to do |
| --- | --- |
| `400` | Check the body, content type, and field limits. See the [receiver references](README.md#protocol-and-contributor-reference). |
| `401` or `403` | Confirm the integration is enabled, the credential was not rotated, and the token or webhook belongs to this format and topic. Error details differ by receiver. |
| `404` or `405` | Confirm the configured path and HTTP method. A browser GET is not a valid webhook test. |
| `413` | Send a smaller payload. Text is limited to 64 KiB by default and attached files, which are discarded, to 25 MiB; a proxy may impose a lower limit. |
| `429` | Honor `Retry-After`, then retry with backoff. Check sender frequency and concurrent streams. If every client is limited at once behind a proxy, Recapito sees only the proxy's address: set [`RECAPITO_TRUSTED_PROXIES`](reverse-proxy.md#let-recapito-see-each-clients-address). |
| `503` | Honor `Retry-After` where present. Check disk space, write permissions, and storage errors in the server logs before retrying. |
| Success but no message in the UI | Confirm the integration and server you checked match the request. History refreshes every five seconds; the limits on the **Settings** page, or a manual delete, may remove older messages. |

A timeout is not proof that the write failed. If the server committed but the reply was lost, retrying may create a duplicate. Consult the sender's own retry behavior and the [compatibility matrix](compatibility-matrix.md).

## Devices and events

- **The Android app does not show alerts.** Confirm the phone is [paired](android.md#pair-with-your-server), then check connection status and last contact. If messages are stored but do not alert, check the app's notification setting and the relevant [priority channel](android-core.md#local-store-and-notifications) in Android settings.
- **A device API client cannot pair.** Request a new code through **Phones** if the old one expired or was already used. Check the URL the code carries and whether the client can reach it.
- **An event stream opens but stalls behind a proxy.** Confirm the client uses [SSE](private-api.md#54-real-time-event-stream) on `/api/v1/events/stream`, not the planned WebSocket endpoint. Disable proxy buffering and compression for the stream, and make sure idle timeouts permit heartbeats, as the [reverse proxy files](reverse-proxy.md#pass-streams-through-as-they-come) do. Reconnect with the last cursor; if the API reports a gap, some history expired or was evicted.
