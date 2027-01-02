package dev.recapito.app.notify

import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.content.Context
import android.content.Intent
import android.graphics.Typeface
import android.net.Uri
import android.os.Bundle
import android.service.notification.StatusBarNotification
import android.text.SpannableString
import android.text.Spanned
import android.text.style.StrikethroughSpan
import android.text.style.StyleSpan
import android.text.style.TypefaceSpan
import android.text.style.UnderlineSpan
import androidx.core.app.NotificationCompat
import androidx.core.app.NotificationManagerCompat
import dev.recapito.app.MainActivity
import dev.recapito.app.R
import dev.recapito.app.model.MappedPriority
import dev.recapito.app.model.Message
import dev.recapito.app.model.Repeats
import dev.recapito.app.model.StyledRange
import dev.recapito.app.net.LinkPolicy
import dev.recapito.app.sync.ConnectionState
import dev.recapito.app.sync.ConnectionStatus
import dev.recapito.app.sync.MessageNotifier

/** Channels and notifications. One channel per mapped priority lets the user tune each level in system settings. */
class Notifications(
    private val context: Context,
    private val hideText: () -> Boolean = { false },
    private val muted: (String) -> Boolean = { false },
    private val quiet: () -> Boolean = { false },
    private val repeats: (Message) -> Repeats? = { null },
) : MessageNotifier {
    private val manager = NotificationManagerCompat.from(context)

    fun createChannels() {
        val nm = context.getSystemService(NotificationManager::class.java)
        nm.createNotificationChannel(
            NotificationChannel(CONNECTION_CHANNEL, "Connection", NotificationManager.IMPORTANCE_LOW).apply {
                description = "Shows that Recapito is connected to your server."
                setShowBadge(false)
            },
        )
        nm.createNotificationChannel(
            NotificationChannel(SILENCE_CHANNEL, "Quiet sources", NotificationManager.IMPORTANCE_DEFAULT).apply {
                description = "Says when a source that writes every day stops writing."
            },
        )
        for (p in MappedPriority.entries) {
            nm.createNotificationChannel(
                NotificationChannel(channelId(p), "Messages: ${p.wireName}", importance(p)).apply {
                    description = "Notifications received with ${p.wireName} priority."
                    if (p == MappedPriority.URGENT) enableVibration(true)
                },
            )
        }
    }

    /** The effective setting: the Android 13 permission and the app-wide switch in system settings. */
    fun canPost(): Boolean = manager.areNotificationsEnabled()

    override fun notifyNew(m: Message) {
        if (!canPost() || muted(m.integrationId)) return
        val hidden = hideText()
        val (title, text) = content(m, hidden)
        // A repeat updates the notification of the first one instead of adding another. With hidden
        // text nothing would tell two groups apart, so each message keeps its own.
        val group = if (hidden) null else repeats(m)?.takeIf { it.count > 1 }
        val slot = (group?.oldest ?: m).id.hashCode()
        val n = NotificationCompat.Builder(context, channelId(m.priority))
            .setSmallIcon(R.drawable.ic_stat_recapito)
                .setColor(PINE)
            .setContentTitle(if (group == null) title else "$title (×${group.count})")
            .setContentText(if (hidden) text else styled(text, m.styles))
            // Repeats of an ordinary message do not ring again while the first is still showing.
            .setOnlyAlertOnce(group != null && m.priority != MappedPriority.URGENT)
            .setStyle(NotificationCompat.BigTextStyle().bigText(expandedText(m, hidden).let { if (hidden) it else styled(it, m.styles, it.length - m.text.length) }))
            .setPriority(compatPriority(m.priority))
            .setAutoCancel(true)
            .setContentIntent(openMessage(m.id))
            .addExtras(Bundle().apply { putString(MESSAGE_ID, m.id); putString(SOURCE_ID, m.integrationId) })
            // Still posted, so nothing is missed: it just arrives without sound or vibration.
            .setSilent(quiet() && m.priority != MappedPriority.URGENT)
        for (action in actions(m, hidden)) when (action) {
            Action.OpenLink -> n.addAction(0, "Open link", openLink(m))
            Action.Copy -> n.addAction(0, "Copy", copy(m.id))
        }
        manager.notify(slot, n.build())
        // The source is writing again, so its silence alert is out of date.
        manager.cancel(silenceId(m.integrationId))
    }

    fun postSilent(source: SilentSource) {
        if (!canPost() || muted(source.integrationId)) return
        val name = source.name.ifBlank { "A source" }
        val n = NotificationCompat.Builder(context, SILENCE_CHANNEL)
            .setSmallIcon(R.drawable.ic_stat_recapito)
            .setColor(PINE)
            .setContentTitle("$name has gone quiet")
            .setContentText("It usually writes every day. Nothing for 24 hours.")
            .setAutoCancel(true)
            .setContentIntent(openApp())
            .setSilent(quiet())
            .build()
        manager.notify(silenceId(source.integrationId), n)
    }

    /** [text] with the sender's bold, italic and so on, moved by [offset] when something precedes it. */
    private fun styled(text: String, styles: List<StyledRange>, offset: Int = 0): CharSequence {
        if (styles.isEmpty()) return text
        val out = SpannableString(text)
        for (s in styles) {
            val span = when (s.style) {
                StyledRange.BOLD -> StyleSpan(Typeface.BOLD)
                StyledRange.ITALIC -> StyleSpan(Typeface.ITALIC)
                StyledRange.UNDERLINE -> UnderlineSpan()
                StyledRange.STRIKE -> StrikethroughSpan()
                StyledRange.CODE -> TypefaceSpan("monospace")
                else -> continue
            }
            out.setSpan(span, s.start + offset, s.end + offset, Spanned.SPAN_EXCLUSIVE_EXCLUSIVE)
        }
        return out
    }

    private fun silenceId(integrationId: String) = "silent:$integrationId".hashCode()

    fun foregroundNotification(status: ConnectionStatus): Notification =
        NotificationCompat.Builder(context, CONNECTION_CHANNEL)
            .setSmallIcon(R.drawable.ic_stat_recapito)
                .setColor(PINE)
            .setContentTitle("Recapito")
            .setContentText(describe(status.state))
            .setOngoing(true)
            .setOnlyAlertOnce(true)
            .setContentIntent(openApp())
            .build()

    fun postConnection(status: ConnectionStatus) {
        if (canPost()) manager.notify(FOREGROUND_ID, foregroundNotification(status))
    }

    fun cancelRevoked() = manager.cancel(REVOKED_ID)

    /** Messages of a pairing that has ended must not stay on the lock screen; the system also caps an app at 50 live notifications and silently drops later ones. */
    fun cancelMessages() = cancelWhere { it.id != FOREGROUND_ID && it.id != REVOKED_ID }

    /**
     * Clears the message notifications once the list has shown their messages. Launchers count the
     * live notifications for the number on the app icon, so leaving them would keep it growing.
     * The messages stay unread in the list until they are opened or marked there.
     */
    fun dismissAll() = cancelWhere { it.notification.channelId.orEmpty().startsWith(MESSAGE_CHANNEL_PREFIX) }

    /** Clears the notification that shows message [id], if one does. */
    fun dismiss(id: String) = cancelWhere { it.notification.extras.getString(MESSAGE_ID) == id }

    /** Clears every notification about one source, its silence alert included. */
    fun dismissSource(integrationId: String) =
        cancelWhere { it.notification.extras.getString(SOURCE_ID) == integrationId || it.id == silenceId(integrationId) }

    private fun cancelWhere(match: (StatusBarNotification) -> Boolean) =
        manager.activeNotifications.filter(match).forEach { manager.cancel(it.tag, it.id) }

    fun postRevoked() {
        if (!canPost()) return
        manager.notify(
            REVOKED_ID,
            NotificationCompat.Builder(context, CONNECTION_CHANNEL)
                .setSmallIcon(R.drawable.ic_stat_recapito)
                .setColor(PINE)
                .setContentTitle("Recapito disconnected")
                .setContentText("The server no longer accepts this phone. Open Recapito to pair again.")
                .setAutoCancel(true)
                .setContentIntent(openApp())
                .build(),
        )
    }

    // The request code and the data tell the system's intents apart, so each notification keeps
    // its own message instead of all of them taking the newest one.
    private fun openMessage(id: String): PendingIntent = PendingIntent.getActivity(
        context, id.hashCode(),
        Intent(context, MainActivity::class.java).addFlags(Intent.FLAG_ACTIVITY_SINGLE_TOP)
            .setData(Uri.fromParts(MESSAGE_SCHEME, id, null)),
        PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT,
    )

    private fun openLink(m: Message): PendingIntent = PendingIntent.getActivity(
        context, m.id.hashCode(),
        Intent(Intent.ACTION_VIEW, Uri.parse(m.clickUrl.trim())).addCategory(Intent.CATEGORY_BROWSABLE),
        PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT,
    )

    private fun copy(id: String): PendingIntent = PendingIntent.getBroadcast(
        context, id.hashCode(),
        Intent(context, CopyReceiver::class.java).setData(Uri.fromParts(MESSAGE_SCHEME, id, null)),
        PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT,
    )

    enum class Action { OpenLink, Copy }

    private fun openApp(): PendingIntent = PendingIntent.getActivity(
        context, 0, Intent(context, MainActivity::class.java).addFlags(Intent.FLAG_ACTIVITY_SINGLE_TOP),
        PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT,
    )

    companion object {
        const val CONNECTION_CHANNEL = "connection"
        const val FOREGROUND_ID = 1
        const val REVOKED_ID = 2

        /** Pine from docs/brand/README.md, the accent of the status icon. */
        const val PINE = 0xFF185743.toInt()
        private const val SILENCE_CHANNEL = "silence"
        private const val MESSAGE_CHANNEL_PREFIX = "messages_"

        /** Extra that names the message a notification shows; a repeat replaces it with the newer one. */
        private const val MESSAGE_ID = "dev.recapito.app.MESSAGE_ID"
        private const val SOURCE_ID = "dev.recapito.app.SOURCE_ID"

        /** Scheme of the addresses that name a stored message inside the app's own intents. */
        const val MESSAGE_SCHEME = "recapito-message"

        /**
         * The buttons under a message notification. With [hideText] there are none: nothing of the
         * message may leave the app from the lock screen. A link gets a button only when the app would
         * open it and it is short enough to be read whole above the button, see [expandedText].
         */
        fun actions(m: Message, hideText: Boolean): List<Action> = buildList {
            if (hideText) return@buildList
            if (LinkPolicy.openable(m.clickUrl) && m.clickUrl.trim().length <= MAX_BUTTON_LINK) add(Action.OpenLink)
            add(Action.Copy)
        }

        /** The text of the opened-out notification, where the buttons are: a link's address comes first. */
        fun expandedText(m: Message, hideText: Boolean): String {
            val text = content(m, hideText).second
            return if (Action.OpenLink in actions(m, hideText)) m.clickUrl.trim() + "\n" + text else text
        }

        private const val MAX_BUTTON_LINK = 200

        /** What Copy puts on the clipboard, from the notification and from the message screen. */
        fun copyText(m: Message): String = listOf(m.title, m.text).filter { it.isNotBlank() }.joinToString("\n")

        /** Title and text of a message notification; with [hideText] only the source is named. */
        fun content(m: Message, hideText: Boolean): Pair<String, String> =
            if (hideText) m.sourceName.ifBlank { "Recapito" } to "New message"
            else m.title.ifBlank { m.sourceName.ifBlank { "Recapito" } } to m.text

        fun channelId(p: MappedPriority) = "$MESSAGE_CHANNEL_PREFIX${p.wireName}"

        fun importance(p: MappedPriority) = when (p) {
            MappedPriority.MIN -> NotificationManager.IMPORTANCE_MIN
            MappedPriority.LOW -> NotificationManager.IMPORTANCE_LOW
            MappedPriority.DEFAULT -> NotificationManager.IMPORTANCE_DEFAULT
            MappedPriority.HIGH, MappedPriority.URGENT -> NotificationManager.IMPORTANCE_HIGH
        }

        private fun compatPriority(p: MappedPriority) = when (p) {
            MappedPriority.MIN -> NotificationCompat.PRIORITY_MIN
            MappedPriority.LOW -> NotificationCompat.PRIORITY_LOW
            MappedPriority.DEFAULT -> NotificationCompat.PRIORITY_DEFAULT
            MappedPriority.HIGH -> NotificationCompat.PRIORITY_HIGH
            MappedPriority.URGENT -> NotificationCompat.PRIORITY_MAX
        }

        fun describe(s: ConnectionState): String = when (s) {
            ConnectionState.Idle -> "Not connected"
            ConnectionState.Connecting -> "Connecting"
            ConnectionState.Connected -> "Connected"
            is ConnectionState.Reconnecting -> "Reconnecting (attempt ${s.attempt})"
            ConnectionState.Revoked -> "Device revoked, pair again"
        }
    }
}
