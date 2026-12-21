package dev.recapito.app.net

data class SseEvent(val id: String?, val event: String, val data: String)

/**
 * Incremental Server-Sent Events parser. Feed one line at a time (without the line
 * terminator); a blank line dispatches the event. Comment lines and events with no
 * data are ignored, as the SSE specification requires.
 */
class SseParser {
    private var id: String? = null
    private var event: String? = null
    private val data = StringBuilder()
    private var hasData = false

    fun feed(line: String): SseEvent? {
        if (line.isEmpty()) {
            val out = if (hasData) SseEvent(id, event ?: "message", data.toString()) else null
            event = null
            data.setLength(0)
            hasData = false
            return out
        }
        if (line.startsWith(":")) return null
        val colon = line.indexOf(':')
        val field = if (colon < 0) line else line.substring(0, colon)
        var value = if (colon < 0) "" else line.substring(colon + 1)
        if (value.startsWith(" ")) value = value.substring(1)
        when (field) {
            "id" -> id = value
            "event" -> event = value
            "data" -> {
                if (hasData) data.append('\n')
                data.append(value)
                hasData = true
            }
        }
        return null
    }
}
