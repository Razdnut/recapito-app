# Android screens

All screens read the messages stored on the phone (at most 5000, see [Android core](android-core.md)). Nothing here talks to the server except pairing, unpairing, and creating or deleting an integration.

- **Messages.** Newest first, grouped by day. Source tabs appear once messages from more than one source are stored; a tab filters the list to that source. Urgent messages are marked. A message stays unread until it is opened: its row has a frame and a bold title, and the number of unread messages stands above the list next to **Mark all as read**, which acts on the source tab in view. If reading the local store fails, the list says so with a Retry button instead of showing an empty list.
- **Search.** Matches titles, text, source names and tags, case-insensitively; `%`, `_` and `\` are searched literally. Matches are highlighted and a line states how many of the stored messages match.
- **Message detail.** Plain text only: sender content is never parsed as markup or links. Shows received time, source, format, mapped priority with the sender's original value, tags and the link address in full. **Not applied** lists what the sender asked for that the server does not do, such as a delay. Copy text and Delete from this phone act on the one message.
- **Attached files.** The message detail shows a kept image, which opens full screen on a tap and zooms with two fingers. **Save file** asks Android where to put any kept file and fetches it from the server, so it needs a connection; nothing else of it stays on the phone. A file the sender only linked to shows its address, and opens in the browser only when you select **Open in browser**. In the list, a message with files says how many. The server must be 0.16.0 or later, and messages received before that have no files.
- **New integration.** The plus sign above the list creates an integration with a name, a protocol and, for ntfy, a topic, as the admin web app does. The admin must first tick **Can manage** for this phone on the **Phones** page, and the server must be 0.15.0 or later; the screen says which is missing. The address and credential are shown once, each with a Copy button, and stay on the screen until you select **I have copied it** or the app is closed by Android. They are never saved on the phone. Changing, disabling and rotating integrations remain in the admin web app.
- **Delete an integration.** The bin beside a source on **This phone**, or above the list while that source's tab is in view, deletes the integration on the server after a confirmation, with its messages there and on every phone. It needs **Can manage** too, and a server of 0.17.0 or later. An integration deleted elsewhere goes from the phone at once while it is connected, otherwise when it next connects.
- **This phone.** Connection state and last contact, server address, device id, stored count, notification status, theme, battery diagnostics, privacy, app version and unpairing. The five themes are those of the admin web app; the choice stays on the phone, and light or dark follows the system. From 1 December to 6 January snow falls behind the screens and settles a little at the bottom; the Snow switch under Theme turns it off, and it does not run when the phone has animations off, as battery saver does.

## Privacy rules

- A link opens only when you tap Open link, and only web addresses (`http`, `https`) are offered; other schemes are shown as text and not opened.
- Tapping a notification opens its message. Expanded, it offers Copy and, for a web address of up to 200 characters, Open link, with the address written above the buttons. With hidden text there are no buttons.
- Opening the message list clears the message notifications, and with them the number on the app icon; opening one message clears its own. Clearing a notification does not mark its message as read. Which messages are read is kept on the phone only; those received before version 0.14.0 count as read. Tapping a notification leaves the others until the list is opened.
- This phone lists the sources with a switch each. A muted source raises no notification; its messages are still stored and listed.
- Quiet hours (off by default) deliver non-urgent notifications without sound or vibration between two times of day.
- A source that wrote on six of its last seven days and then sends nothing for 24 hours raises one "gone quiet" notification (on by default). It is checked while the phone is connected.
- The same message repeated by a source, each within an hour of the next, is one row with a count, unread again when a new repeat arrives, and one notification (not grouped when text is hidden).
- Remote images are never fetched. A sender's image address is shown as text.
- Actions a sender attaches to a message are off: they are ignored, not shown as buttons.
- Hide message text in notifications (off by default) makes notifications name the source only; the message stays readable in the app.
- Delete stored messages empties the phone's copy after a confirmation; the server keeps its own copy until its retention ends.

## Battery diagnostics

This phone lists what can stop the connection: background use restricted for the app, battery optimisation, a restricted standby bucket and blocked notifications. Each problem has a short explanation and a shortcut to the matching Android settings page. Some makers add their own battery switch that Android does not report; the screen says so when it finds nothing.

## Checks

`android/e2e/screens.sh` runs the screens on the dedicated test emulator against the real server (same variables as `journey.sh`, plus `AVD_NAME`). It sends four messages from two integrations, then checks the list, tabs, search, detail, This phone, the unread count, the hidden-text notification and deletion.
