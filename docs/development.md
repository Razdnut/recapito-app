# Development and checks

| Directory | Contents |
| --- | --- |
| `server/` | Go server, embedded web assets, SQLite store, receiver adapters, and replay tests. |
| `web/` | React, TypeScript, and Vite admin application. |
| `android/` | Kotlin and Jetpack Compose notification app, plus [Android core checks](android-core.md#checks). |
| `deploy/` | Compose, Caddy, nginx, Traefik, Pangolin, and systemd examples. |
| `scripts/` | Sender recording, container and reverse proxy smoke journeys. |

## Prerequisites

Use Go as specified in [`server/go.mod`](../server/go.mod), Node.js 24 and npm as in [CI](../.github/workflows/ci.yml), and [JDK 21 with Android SDK Platform 35](android.md#build-a-debug-apk) for Android. Docker with Buildx is only needed for building container images; the Docker daemon is also required for the sender journeys.

```bash
(cd web && npm ci)
make check
make build
```

`make check` runs server vet, unit tests, and build; web typechecking, tests, and build; Android unit tests and debug APK assembly; and the release scripts' checks. `make check-server`, `make check-web`, `make check-android`, and `make check-release` run the individual checks. `make build` embeds the web UI in `server/bin/recapito`; building the Go server alone from a clean checkout omits the UI.

For broader coverage, `make smoke-image` builds two images and runs the container journey through Caddy, including streaming, log masking, backup, update, rollback, and restore. `make smoke-compose` builds `recapito:dev`, writes a Compose folder with [`deploy/generate-compose.sh`](../deploy/generate-compose.sh) for a non-default HTTPS port and data folder, starts it on loopback, and checks HTTPS, the redirect, and that the database stays in that folder; it also needs `jq`. `make smoke-proxy` builds `recapito:dev` and runs [`scripts/proxy-smoke.sh`](../scripts/proxy-smoke.sh), which checks it behind each [reverse proxy configuration](reverse-proxy.md#testing-these-files): nginx, Traefik, Caddy and Pangolin. It needs Docker Compose v2.24 or later and openssl, pulls the proxy images, and takes about two minutes per proxy. [`scripts/e2e-senders.sh`](../scripts/e2e-senders.sh) runs external sender containers and writes recordings; read the script's requirements and output locations before running it. None of these journeys is part of `make check`. The [release check](release-check.md) adds contract, isolation, reliability and scan scripts under `scripts/release-check/`, with a [workflow](../.github/workflows/release-check.yml) to run them. To cut a version, see [releasing](releasing.md). See the [fixture index](../server/testdata/fixtures/README.md) and [compatibility matrix](compatibility-matrix.md) before making an interoperability claim.

## Contributions and license

Recapito is under the [GNU Affero General Public License, version 3 or later](../LICENSE). A contribution you add to the repository is licensed under the same terms; there is no separate contributor agreement. New source files can start with `SPDX-License-Identifier: AGPL-3.0-or-later`. Keep [THIRD-PARTY-NOTICES](../THIRD-PARTY-NOTICES) in step when you add a dependency that ships in the image or the Android app.
