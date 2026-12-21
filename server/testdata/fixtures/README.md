# Recorded Protocol Fixtures

These fixtures contain real HTTP request and response pairs recorded against pinned Docker containers of upstream reference servers:

- `ntfy/` — recorded against `binwiederhier/ntfy:v2.38.4` (`NTFY_AUTH_DEFAULT_ACCESS=deny-all`, login enabled, cache enabled)
- `gotify/` — recorded against `gotify/server:3.2.0`

## Scrubbing and replay

Disposable container tokens created during recording were replaced with fixed placeholder tokens (`tk_fixture_ntfy_token` and `A_fixture_gotify_token`) while keeping the exact HTTP method, path, header structure, body, status code, and response JSON shape intact.

Tests in `server/internal/prototype/prototype_test.go` replay these fixtures against the Piece 1 receive prototype, and Piece 3 tests will replay them against the production ntfy and Gotify receivers.
