# Admin web application

The web app is served at `/` by the Recapito container or a binary built with `make build`. Sign in with the account you set up during [installation](install.md). There is one admin account; the username cannot be changed by adding a second account.

![The Recapito integrations table beside the New integration form with four protocol choices](images/integrations.png)

## Set up an integration

1. Go to **Integrations → New integration**. Choose a name and a protocol. For ntfy, supply a topic as well.
2. Select **Create integration**. Copy the credential before leaving the detail page. For Discord, Slack, Webhook, Apprise or Telegram, copy the complete webhook address: it includes the credential.
3. Set the destination and authentication in your sender according to the [receiver guides](protocols.md).

The integration screen includes the supported fields, example requests, enable/disable, rotation, deletion, and recent history. Deleting an integration also deletes its messages, on the server and on every paired phone. Rotation invalidates the old credential immediately; update the sender before resuming delivery. If you did not save the credential, rotate it rather than trying to recover it from the list.

A **Webhook** integration also has a **Fields** section: it shows the last payload received and lets you choose which values fill the title, text, priority and link. See [generic webhook](webhook-receivers.md#generic-webhook).

## Verify a delivery

Select **Send test message** and check **History** on the same page. This stores a test notification directly, so it checks the admin-to-storage path only. To verify the receiver end to end, send the matching [protocol example](protocols.md) or trigger a notification from the configured tool. The history refreshes every five seconds; it shows retained messages, not an audit log of rejected requests. A line starting with **Not applied** names something the sender asked for that Recapito does not do, such as a delay. Attached images appear under the text and open larger on a click; every file the server keeps has a **Download** link. A file the sender only linked to opens from its own address, in a new tab, and is never loaded by the page.

## Manage device API clients

On **Phones**, select **Create pairing code** to get a QR code, server address, and one-time code. Select the QR code to enlarge it. The code expires in ten minutes. [Pair the Android app](android.md#pair-with-your-server) by scanning the QR code or entering the address and code. Tick **Can manage** beside a phone to let it [create and delete integrations from the app](android-screens.md); it is off for every phone at first, and a phone that is paired again starts without it. Use **Phones** to list or revoke devices registered through the [device API](private-api.md#5-device-api).

## Settings and security

On **Settings**, choose how long the server keeps messages (7 days by default) and how much space they may use (256 MiB by default). A lower value deletes the messages beyond it at once, so the page asks first. **Largest file** (10 MiB by default) decides which [files](message-model.md#attachments) are kept from then on; 0 keeps none. Clearing the whole history is available through the [admin API](private-api.md#64-messages-and-retention), not an admin screen. **Appearance** chooses one of five themes: Register (the default), Airmail, Ink, Telegraph and Postbox. The choice is kept in that browser; light or dark follows the system. From 1 December to 6 January snow falls behind the page and settles a little at the bottom; **Snow** under Appearance turns it off in that browser, and it does not run when the system asks for reduced motion. **Version** shows the release the server runs.

The web app keeps the CSRF token and one-time integration credential in memory rather than persistent browser storage. Received titles, text, and links are displayed as text, not executable markup. See [security](security.md) for deployment precautions and rotation guidance.
