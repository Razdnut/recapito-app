# Connect a sender

Create a separate integration for each tool in **Integrations → New integration**. Select the format the tool can send and save the one-time credential or webhook address before leaving the detail page. Configure the tool to use your Recapito URL, not a vendor URL. Each example below sends the same backup notification; check **History** on the matching integration afterwards.

These Bash examples use curl. Set `BASE_URL` to your own server (no trailing slash). Replace the topic in the ntfy example with the one you created. A prompt keeps credentials out of typed shell history; the examples also pass them to curl on standard input rather than as arguments.

```bash
BASE_URL=https://push.example.com
```

## ntfy

Choose **ntfy** and set a topic, for example `backups`. For a sender that separates server and topic, enter `BASE_URL` as its server, `backups` as its topic, and the Recapito credential as its token. A text publish returns an ntfy-style JSON message:

```bash
read -rsp 'ntfy integration credential: ' TOKEN; echo
printf 'Authorization: Bearer %s\n' "$TOKEN" | curl --fail-with-body --header @- \
  -H 'Title: Backup finished' -H 'Priority: high' \
  --data 'Nightly backup completed' "$BASE_URL/backups"
unset TOKEN
```

A client can also publish JSON to `/` or read its own topic on `GET /backups/json`. Add `?poll=1&since=all` to fetch retained messages and close the connection. Recapito does not serve ntfy's raw, SSE, or WebSocket endpoints. See the [ntfy reference](receivers-ntfy-gotify.md#ntfy) for aliases and unsupported options.

## Gotify

Choose **Gotify**. If the sender asks for a server URL and an application token, enter `BASE_URL` and the Recapito credential. For manual publishing, use `POST /message`. The response is a Gotify-style message object with the original priority:

```bash
read -rsp 'Gotify integration credential: ' TOKEN; echo
printf 'X-Gotify-Key: %s\n' "$TOKEN" | curl --fail-with-body --header @- \
  -H 'Content-Type: application/json' \
  --data '{"title":"Backup finished","message":"Nightly backup completed","priority":7}' \
  "$BASE_URL/message"
unset TOKEN
```

Recapito keeps the original 0–10 priority and maps it to five levels. It does not expose Gotify app management or WebSocket delivery. See the [Gotify reference](receivers-ntfy-gotify.md#gotify) for other token locations, form bodies, and `extras` behavior.

## Discord format

Choose **Discord format** and copy the complete webhook address (`/hooks/discord/<credential>`). Paste it into the sender's webhook URL field. No Discord account or bot token is needed. A text notification succeeds with `204 No Content`:

```bash
read -rsp 'Discord-format webhook URL: ' HOOK; echo
printf 'url = "%s"\n' "$HOOK" | curl --fail-with-body --config - \
  -H 'Content-Type: application/json' \
  --data '{"content":"Nightly backup completed"}' --write-out 'HTTP %{http_code}\n'
unset HOOK
```

Set `?wait=true` on the webhook URL if your caller needs a `200` with a message ID. Recapito accepts a subset of embeds; files are kept with the message, and interactive components are not shown. See the [Discord-format reference](webhook-receivers.md#discord-format) for supported fields and errors.

## Slack format

Senders that post **Mattermost** or **Rocket.Chat** incoming webhooks use this format too: give them the Slack-format address.

Choose **Slack format** and copy the complete webhook address (`/hooks/slack/<credential>`). Paste it into the sender's incoming webhook URL field. No Slack account or app installation is needed. A text notification succeeds with `200` and the response `ok`:

```bash
read -rsp 'Slack-format webhook URL: ' HOOK; echo
printf 'url = "%s"\n' "$HOOK" | curl --fail-with-body --config - \
  -H 'Content-Type: application/json' \
  --data '{"text":"Nightly backup completed"}' --write-out '\nHTTP %{http_code}\n'
unset HOOK
```

Some blocks and legacy attachments are displayed as text; actions are not interactive. If the sender insists on `hooks.slack.com`, use a webhook-capable sender with a configurable destination instead. See the [Slack-format reference](webhook-receivers.md#slack-format) and the [versioned compatibility matrix](compatibility-matrix.md).

## Webhook

Choose **Webhook** for anything else that can POST to an address, and copy the complete webhook address (`/hooks/webhook/<credential>`). JSON, forms and plain text are accepted:

```bash
read -rsp 'Webhook URL: ' HOOK; echo
printf 'url = "%s"\n' "$HOOK" | curl --fail-with-body --config - \
  -H 'Content-Type: application/json' \
  --data '{"title":"Backup finished","message":"Nightly backup completed"}'
unset HOOK
```

If your service uses other field names, send one notification and then choose the fields on the integration's page. See the [webhook reference](webhook-receivers.md#generic-webhook), which also covers Alertmanager.

## Apprise

Choose **Apprise** for a tool that already sends through [Apprise](https://github.com/caronc/apprise). Give it the address `apprises://push.example.com/<credential>` (`apprise://` without HTTPS). With the Apprise command line:

```bash
read -rsp 'Apprise integration credential: ' TOKEN; echo
(umask 077; printf 'apprises://push.example.com/%s\n' "$TOKEN" > apprise.conf)
apprise --config apprise.conf -t 'Backup finished' -b 'Nightly backup completed'
unset TOKEN
```

A tool that talks to an Apprise API server takes your Recapito URL as the server and the credential as its key. See the [Apprise reference](webhook-receivers.md#apprise).

## Telegram format

Choose **Telegram format** for a tool that sends to Telegram and lets you change the Bot API server address. Set the server to your Recapito URL, the bot token to the credential and the chat ID to any number, such as `1`. In Alertmanager:

```yaml
receivers:
  - name: recapito
    telegram_configs:
      - api_url: https://push.example.com
        bot_token_file: /etc/alertmanager/recapito-token
        chat_id: 1
```

A tool with the address `api.telegram.org` built in cannot be used. See the [Telegram reference](webhook-receivers.md#telegram-format).

## Shared Recapito endpoint

The shared JSON endpoint is for scripts that do not need an upstream format. Use a valid source credential from any enabled Recapito integration. It returns `201` with a message ID and cursor after the database commits the notification:

```bash
read -rsp 'Recapito integration credential: ' TOKEN; echo
printf 'Authorization: Bearer %s\n' "$TOKEN" | curl --fail-with-body --header @- \
  -H 'Content-Type: application/json' \
  --data '{"title":"Backup finished","text":"Nightly backup completed","priority":4}' \
  "$BASE_URL/api/v1/ingest"
unset TOKEN
```

If a request fails, check [sender troubleshooting](troubleshooting.md#sender-requests) before retrying. Do not copy a live webhook URL or credential into a ticket or screenshot.
