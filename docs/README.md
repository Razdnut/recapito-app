# Recapito documentation

Recapito receives notifications from tools that can send to your URL, normalizes them, and keeps a short history on your server. These guides describe the repository version; check the version of your image or binary if behavior differs.

## Set up and connect

1. [Install Recapito](install.md): try the Alpine container, generate a Compose folder with Caddy for your domain, port, and data folder, or install a binary under systemd.
   To use nginx, Traefik or Pangolin, see [reverse proxy](reverse-proxy.md).
2. [Use the admin web app](admin-webapp.md): sign in, create an integration, verify a delivery, and manage its credential.
3. [Connect a sender](protocols.md): send a first notification via [ntfy](protocols.md#ntfy), [Gotify](protocols.md#gotify), [Discord format](protocols.md#discord-format), [Slack format](protocols.md#slack-format), or the [shared Recapito endpoint](protocols.md#shared-recapito-endpoint).

## Operate your server

- [Configuration and server core](server-core.md): environment variables, database settings, rate limits, credentials, and logs.
- [Security](security.md): HTTPS, keeping credentials out of logs, revocation, and backup handling.
- [Reverse proxy](reverse-proxy.md): tested configurations for Caddy, nginx, Traefik and Pangolin, client addresses, streams, and proxy logs.
- [Backup, restore, update, and rollback](backup.md): consistent database snapshots for Docker and systemd.
- [Troubleshooting](troubleshooting.md): diagnose startup, HTTP errors, missing messages, and device problems.
- [Android](android.md): install the app, pair a phone, and receive notifications. See [Android core](android-core.md) for connection, storage, and test details.

## Protocol and contributor reference

- [Compatibility by version and evidence](compatibility-matrix.md)
- [ntfy and Gotify field and error reference](receivers-ntfy-gotify.md)
- [Discord and Slack payload and response reference](webhook-receivers.md)
- [Private API](private-api.md), [message model](message-model.md), and [edge cases](edge-cases.md)
- [Development and checks](development.md), [release check](release-check.md) and its [report](release-report.md), [releasing a version](releasing.md), [brand assets](brand/README.md), and [recorded fixtures](../server/testdata/fixtures/README.md)

[Back to Recapito](../README.md)
