package dev.recapito.app.net

import java.net.URI
import java.net.URLDecoder

data class PairingPayload(val server: String, val token: String)

/** Parses the QR payload `recapito://pair?server=...&token=...` produced by the admin API. */
object PairingLink {
    fun parse(raw: String): PairingPayload? {
        val uri = try {
            URI(raw.trim())
        } catch (e: Exception) {
            return null
        }
        if (uri.scheme != "recapito" || uri.host != "pair") return null
        val params = (uri.rawQuery ?: return null).split('&').mapNotNull {
            val i = it.indexOf('=')
            if (i <= 0) null else it.substring(0, i) to URLDecoder.decode(it.substring(i + 1), "UTF-8")
        }.toMap()
        val server = params["server"]?.takeIf { it.isNotBlank() } ?: return null
        val token = params["token"]?.takeIf { it.isNotBlank() } ?: return null
        return PairingPayload(server, token)
    }
}
