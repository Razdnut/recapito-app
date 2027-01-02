# Security and deployment boundaries

## Protect the connection

- Use HTTPS for normal deployments. Keep `RECAPITO_SECURE_COOKIES=true` and set `RECAPITO_PUBLIC_URL` to the external HTTPS base URL. Disable secure cookies only for loopback HTTP testing.
- Behind a proxy, list only the proxy's addresses in `RECAPITO_TRUSTED_PROXIES`, and let only the proxy reach Recapito's internal port. Recapito then believes `X-Forwarded-For` and `X-Forwarded-Proto` from those addresses alone. `private` trusts every private address, so use it only where the proxy replaces the client's `X-Forwarded-For`, as the supplied files do. See [reverse proxy](reverse-proxy.md#let-recapito-see-each-clients-address).
- The supplied Caddy, nginx and Traefik configurations remove or mask the webhook path, the query string and the `Authorization`, `Cookie`, and `X-Gotify-Key` fields in their logs. Pangolin's HTTP request log stores full request addresses, so turn it off for Recapito's organization. Apply equivalent filtering to any other proxy, load balancer, or tracing tool. A webhook path or query token is a credential, not ordinary request metadata.
- Keep SQLite on persistent local storage with restricted permissions. The supplied container runs without root privileges, and the supplied systemd service uses a dedicated account. Do not turn either into a root service to work around file permissions.

## Handle credentials by purpose

| Credential | Protects | How to invalidate it |
| --- | --- | --- |
| Admin password and session | Admin web app and API; mutations also require the session's CSRF token | Sign out of one session, or run `set-admin-password` for the same username to reset the password and end all sessions. |
| Integration credential or URL | Publishing for one integration. An ntfy credential also reads its own topic. | Rotate the credential in the integration screen and update every sender. Disable an integration to pause it. |
| Pairing code | Creating one device within ten minutes | Keep it private and let unused codes expire. Revoke any device created with a code that was exposed. |
| Device token | Reading retained messages and events through the private API, and creating and deleting integrations if you ticked **Can manage** for that phone | Revoke the device on the **Phones** page. Active streams close and future requests need a new token. |

Source and device credentials are returned only when issued, not in list APIs. A webhook rotation changes the URL as well as the credential. Treat the full webhook address, any copy of a pairing QR code, and test requests with live credentials as secrets.

The admin cookie is `HttpOnly` and `SameSite=Lax`. The server stores hashes of credentials and of the admin password; it does not encrypt message history. Received message text is displayed as text in the admin UI and is not executed. You still control which tools may send messages and what sensitive content they include.

## Know when someone tries to get in

Recapito sends the paired phones a message when someone signs in to the admin web app, when a phone is paired, and when 20 attempts with a wrong password or key arrive within 10 minutes. That last message comes at most once every 6 hours. Set `RECAPITO_SECURITY_ALERTS=false` to turn all three off. A sender that still uses an old key also counts as failed attempts.

If a sign-in or a phone is not yours, revoke the phone on the **Phones** page and reset the password with `set-admin-password`, which ends every session.

The [server log](server-core.md#logs) has one line per event, with the client's address. A tool that blocks addresses, such as fail2ban, can match the failures:

```
failregex = msg=security event=(?:login_failed|login_throttled|credential_rejected|credential_throttled) ip=<HOST>
```

Behind a reverse proxy, block on the machine that receives the connections, which is the proxy's: Recapito's own host only sees the proxy connect. Never block the proxy's address.

## Treat backups as sensitive

Snapshots contain message content, settings, and credential hashes. Restrict local file access, encrypt off-host copies using your backup tooling, and test restoration in isolation. After restoring old state, review integrations, sessions, and devices: credentials valid at snapshot time may become valid again. See [backup and recovery](backup.md).

## Keep secrets out of the repository

The secret scan runs in the [Tag workflow](../.github/workflows/tag.yml) before it tags a release, and by hand before a tag you push yourself or whenever the maintainer decides. It runs gitleaks over every commit the clone can reach, on every branch and tag, so scan a full clone of the public repository: not shallow, and with every branch and tag fetched (a fresh `git clone` of the public repository is enough; in an existing clone, run `git remote set-branches origin '*'` first, because a single-branch clone ignores other branches, then `git fetch --unshallow --all --tags`, leaving out `--unshallow` when the clone is complete). The script refuses a shallow clone. Compare `git for-each-ref` with the repository's branch and tag lists before relying on a clean result. It also fails on files that usually hold keys or private data, such as .jks, .p12, .env files or SQLite databases. It reports only the rule, file, line and commit, never the matched text. Install gitleaks 8.30.1 (the Linux x64 archive's SHA-256 is `551f6fc83ea457d62a0d98237cbad105af8d557003051f41f3e7ca7b3f2470eb`) and run `make secret-scan`, which runs the scanner's self-test and then the scan.

If it finds a real credential, revoke or rotate it first, then remove it from the files. Use Rotate key or Revoke on the integration for a source credential, revoke the phone for a device credential, and see [releasing](releasing.md) for the Android signing secrets. Removing a committed secret from history does not make it safe again: clones, forks and pull request pages keep the old commits.

A finding that is not a credential, such as a made-up test value, goes in `.gitleaksignore` with a comment saying why.
