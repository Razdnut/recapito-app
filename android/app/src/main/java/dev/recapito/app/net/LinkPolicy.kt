package dev.recapito.app.net

import java.net.URI

/**
 * Which sender-supplied addresses the app may hand to the system when the user taps Open link.
 * Anything but a plain web address is shown as text only: a message must not be able to start
 * another app (tel:, intent:, file:) from one tap on its link.
 */
object LinkPolicy {
    fun openable(address: String): Boolean {
        val trimmed = address.trim()
        if (trimmed.isEmpty() || trimmed.any { it.isWhitespace() || it.isISOControl() }) return false
        val uri = try { URI(trimmed) } catch (e: Exception) { return false }
        val scheme = uri.scheme?.lowercase() ?: return false
        return (scheme == "http" || scheme == "https") && !uri.host.isNullOrBlank()
    }
}
