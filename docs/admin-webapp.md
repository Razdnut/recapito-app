# Admin web application

`web/` holds a React, TypeScript and Vite single-page app. `make build` builds it, copies the result to `server/internal/webui/dist/` and builds the Go binary with those files embedded, so one executable serves both the API and the UI. Node is needed to build, not to run.

```bash
make build
printf '%s\n' 'a-long-admin-password' | RECAPITO_DB=./recapito.db server/bin/recapito set-admin-password admin
RECAPITO_DB=./recapito.db RECAPITO_ADDR=127.0.0.1:8080 RECAPITO_SECURE_COOKIES=false server/bin/recapito serve
```

Open the server address in a browser. Without `make build`, `go build` still works and the server answers `404` with a note instead of the UI. During development `cd web && npm run dev` serves the UI; point it at a running server with a proxy for `/api` if needed.

## Screens

- **Sign in** with the admin account. The session is an `HttpOnly` cookie; the CSRF token the server returns is kept in memory and sent as `X-CSRF-Token` on every change.
- **Integrations**: list, and create by choosing a protocol (ntfy also needs a topic).
- **Integration**: the credential after create or rotate, shown once with Copy; the address, a curl example and the exact supported and unsupported fields for the protocol; send a test message; enable or disable; rotate (asks first); revoke and delete (asks first); history of received messages, refreshed every 5 seconds.
- **Phones**: create a pairing code shown as QR, server address and code, each with Copy; list paired phones with connection state; revoke (asks first).

## Security properties

- The credential comes back from the server once. It lives in memory in the one screen that shows it and is never written to browser storage; leaving the page discards it.
- Received titles, text, tags and links are rendered as React text, never as HTML, and links are shown as plain text, not clickable. The server also sends a Content-Security-Policy that allows only same-origin scripts and styles, and forbids framing.
- `/api/`, `/hooks/` and `/healthz` never fall back to the app shell, so a wrong API path stays a real `404`.

## Current limits

The ntfy and Gotify addresses and examples work with the receivers in this server. The Discord and Slack addresses describe the target format and work once those receivers are installed; until then only the shared `POST /api/v1/ingest` example works for them, and the integration screen shows it beside the protocol example. Settings (retention, storage limit) and clearing history are available through the API but have no screen yet.
