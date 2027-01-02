package dev.recapito.app.data

import android.content.Context
import android.content.SharedPreferences
import dev.recapito.app.notify.QuietHours
import dev.recapito.app.ui.theme.Look
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow

/**
 * The few settings a person can change on this phone. Everything else about privacy is fixed by
 * design (links open only on tap, remote images are never loaded, message actions are off) and is
 * shown on the This phone screen as fact, not as a switch.
 */
class AppSettings internal constructor(private val prefs: SharedPreferences) {
    constructor(context: Context) : this(context.getSharedPreferences("recapito_settings", Context.MODE_PRIVATE))

    private val chosen = MutableStateFlow(Look.byId(prefs.getString(LOOK, null)))

    /** The theme of the app. Light or dark is not part of it: that follows the system. */
    val look: StateFlow<Look> = chosen

    fun setLook(value: Look) {
        prefs.edit().putString(LOOK, value.id).apply()
        chosen.value = value
    }

    private val snowing = MutableStateFlow(prefs.getBoolean(SNOW, true))

    /** Whether snow falls behind the screens in its season. */
    val snow: StateFlow<Boolean> = snowing

    fun setSnow(value: Boolean) {
        prefs.edit().putBoolean(SNOW, value).apply()
        snowing.value = value
    }

    private val hideText = MutableStateFlow(prefs.getBoolean(HIDE_TEXT, false))

    /** When true, notifications name the source but carry neither the title nor the text of the message. */
    val hideNotificationText: StateFlow<Boolean> = hideText

    fun setHideNotificationText(value: Boolean) {
        prefs.edit().putBoolean(HIDE_TEXT, value).apply()
        hideText.value = value
    }

    private val muted = MutableStateFlow(prefs.getStringSet(MUTED, emptySet()).orEmpty().toSet())

    /** Integrations whose messages are stored and listed but raise no notification. */
    val mutedSources: StateFlow<Set<String>> = muted

    fun setMuted(integrationId: String, value: Boolean) {
        val next = if (value) muted.value + integrationId else muted.value - integrationId
        prefs.edit().putStringSet(MUTED, next).apply()
        muted.value = next
    }

    /** Drops what was kept about an integration that no longer exists. */
    fun forgetSource(integrationId: String) {
        if (integrationId in muted.value) setMuted(integrationId, false)
        prefs.edit().remove(SILENCE_SEEN + integrationId).apply()
    }

    private val quiet = MutableStateFlow(
        QuietHours(prefs.getBoolean(QUIET, false), prefs.getInt(QUIET_FROM, QuietHours().from), prefs.getInt(QUIET_TO, QuietHours().to)),
    )

    val quietHours: StateFlow<QuietHours> = quiet

    fun setQuietHours(value: QuietHours) {
        prefs.edit().putBoolean(QUIET, value.enabled).putInt(QUIET_FROM, value.from).putInt(QUIET_TO, value.to).apply()
        quiet.value = value
    }

    private val silence = MutableStateFlow(prefs.getBoolean(SILENCE, true))

    /** Whether to say when a source that writes daily stops writing. */
    val silenceAlerts: StateFlow<Boolean> = silence

    fun setSilenceAlerts(value: Boolean) {
        prefs.edit().putBoolean(SILENCE, value).apply()
        silence.value = value
    }

    /** True the first time it is asked about a silence, identified by the source and its last message. */
    fun claimSilence(integrationId: String, lastReceivedAt: String): Boolean {
        val key = SILENCE_SEEN + integrationId
        if (prefs.getString(key, null) == lastReceivedAt) return false
        prefs.edit().putString(key, lastReceivedAt).apply()
        return true
    }

    private companion object {
        const val LOOK = "look"
        const val SNOW = "snow"
        const val SILENCE = "silence_alerts"
        const val SILENCE_SEEN = "silence_seen_"
        const val QUIET = "quiet_hours"
        const val QUIET_FROM = "quiet_from"
        const val QUIET_TO = "quiet_to"
        const val MUTED = "muted_sources"
        const val HIDE_TEXT = "hide_notification_text"
    }
}
