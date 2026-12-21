# Recapito

Recapito is a self-hosted notification server with multiple receive interfaces (ntfy, Gotify, Discord-format webhooks, and Slack-format webhooks), an admin web application, and an Android client.

## Repository layout

- `server/` — Go backend (storage, credentials, admin sessions, API, internal message model, receive prototype, fixtures, and tests)
- `web/` — TypeScript, React, and Vite admin web application
- `android/` — Kotlin and Jetpack Compose Android application
- `docs/` — Architecture contracts, internal message model, priority table, private API specification, compatibility matrix, and edge-case list

## Running checks

Run all three build and test checks from the repository root:

```bash
make check
```

Or run each component individually:

- Server: `make check-server` (`cd server && go vet ./... && go test ./... && go build ./...`)
- Web: `make check-web` (`cd web && npm ci && npm run check`)
- Android: `make check-android` (`cd android && ./gradlew testDebugUnitTest assembleDebug`)

> Note: Android builds target JDK 21. Set `JAVA_HOME` to a JDK 21 installation if your default JDK is newer.

## Documentation

- [Install, update, back up and restore (container, Compose with Caddy, systemd)](docs/install.md)
- [Server core: running, configuration, credentials](docs/server-core.md)
- [Admin web application: build, screens, security](docs/admin-webapp.md)
- [Discord- and Slack-format receivers](docs/webhook-receivers.md)
- [Message model and priority table](docs/message-model.md)
- [ntfy and Gotify receivers](docs/receivers-ntfy-gotify.md)
- [Private API specification](docs/private-api.md)
- [Compatibility matrix](docs/compatibility-matrix.md)
- [Edge-case list](docs/edge-cases.md)
- [Brand: logo, app icon and colours](docs/brand/README.md)
- [Recorded fixtures](server/testdata/fixtures/README.md)

Sender tests that run Uptime Kuma, Grafana, Home Assistant and curl from Docker: `scripts/e2e-senders.sh` (needs Docker; not part of `make check`).
