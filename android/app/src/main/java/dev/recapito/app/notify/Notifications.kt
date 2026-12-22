package dev.recapito.app.notify

import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.content.Context
import android.content.Intent
import androidx.core.app.NotificationCompat
import androidx.core.app.NotificationManagerCompat
import dev.recapito.app.MainActivity
import dev.recapito.app.R
import dev.recapito.app.model.MappedPriority
import dev.recapito.app.model.Message
import dev.recapito.app.sync.ConnectionState
import dev.recapito.app.sync.ConnectionStatus
import dev.recapito.app.sync.MessageNotifier

/** Channels and notifications. One channel per mapped priority lets the user tune each level in system settings. */
class Notifications(private val context: Context, private val hideText: () -> Boolean = { false }) : MessageNotifier {
    private val manager = NotificationManagerCompat.from(context)

    fun createChannels() {
        val nm = context.getSystemService(NotificationManager::class.java)
        nm.createNotificationChannel(
            NotificationChannel(CONNECTION_CHANNEL, "Connection", NotificationManager.IMPORTANCE_LOW).apply {
                description = "Shows that Recapito is connected to your server."
                setShowBadge(false)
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
        if (!canPost()) return
        val (title, text) = content(m, hideText())
        val n = NotificationCompat.Builder(context, channelId(m.priority))
            .setSmallIcon(R.drawable.ic_stat_recapito)
                .setColor(PINE)
            .setContentTitle(title)
            .setContentText(text)
            .setStyle(NotificationCompat.BigTextStyle().bigText(text))
            .setPriority(compatPriority(m.priority))
            .setAutoCancel(true)
            .setContentIntent(openApp())
            .build()
        manager.notify(m.id.hashCode(), n)
    }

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
    fun cancelMessages() {
        manager.activeNotifications
            .filter { it.id != FOREGROUND_ID && it.id != REVOKED_ID }
            .forEach { manager.cancel(it.tag, it.id) }
    }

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

        /** Title and text of a message notification; with [hideText] only the source is named. */
        fun content(m: Message, hideText: Boolean): Pair<String, String> =
            if (hideText) m.sourceName.ifBlank { "Recapito" } to "New message"
            else m.title.ifBlank { m.sourceName.ifBlank { "Recapito" } } to m.text

        fun channelId(p: MappedPriority) = "messages_${p.wireName}"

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
