package dev.recapito.app.net

import java.net.URI

/** Normalizes the server address typed or scanned by the user. */
object UrlPolicy {
    class Invalid(message: String) : IllegalArgumentException(message)

    /**
     * Returns the base URL without a trailing slash. A bare host gets https. Plain http is
     * accepted only when [allowCleartext] is set (debug builds), because the device
     * credential and every message cross this connection.
     */
    fun normalize(input: String, allowCleartext: Boolean): String {
        var s = input.trim()
        if (s.isEmpty()) throw Invalid("Enter the server address.")
        if (!s.contains("://")) s = "https://$s"
        val uri = try {
            URI(s)
        } catch (e: Exception) {
            throw Invalid("The server address is not valid.")
        }
        val scheme = uri.scheme?.lowercase()
        if (scheme != "https" && !(scheme == "http" && allowCleartext)) {
            throw Invalid("The server address must start with https://.")
        }
        if (uri.host.isNullOrEmpty()) throw Invalid("The server address is not valid.")
        if (uri.userInfo != null || uri.rawQuery != null || uri.rawFragment != null) {
            throw Invalid("The server address must not contain credentials, a query or a fragment.")
        }
        return s.trimEnd('/')
    }
}
