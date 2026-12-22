package dev.recapito.app.data

import android.content.Context
import android.content.SharedPreferences
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow

/**
 * The few settings a person can change on this phone. Everything else about privacy is fixed by
 * design (links open only on tap, remote images are never loaded, message actions are off) and is
 * shown on the This phone screen as fact, not as a switch.
 */
class AppSettings internal constructor(private val prefs: SharedPreferences) {
    constructor(context: Context) : this(context.getSharedPreferences("recapito_settings", Context.MODE_PRIVATE))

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

    private companion object {
        const val MUTED = "muted_sources"
        const val HIDE_TEXT = "hide_notification_text"
    }
}
