package dev.recapito.app.model

import org.json.JSONArray
import org.json.JSONObject

/** A notification as delivered by the private API; text and title are plain text, never markup. */
data class Message(
    val id: String,
    val cursor: Long,
    val integrationId: String,
    val protocol: String,
    val sourceName: String,
    val receivedAt: String,
    val title: String,
    val text: String,
    val priority: MappedPriority,
    /** The sender's own priority, such as "ntfy 5" or "gotify 8", empty when the format has none. */
    val originalPriority: String = "",
    val tags: List<String> = emptyList(),
    /** Address the sender attached; shown whole and opened only when the user taps Open link. */
    val clickUrl: String = "",
    /** Address of a remote icon; kept as text and never fetched. */
    val iconUrl: String = "",
    /** What the server could not apply from the sender's request, such as an attachment it does not store. */
    val notices: List<String> = emptyList(),
) {
    companion object {
        /** "ntfy 5", "gotify 8" or, when the sender typed an alias, "ntfy urgent (5)"; empty for formats without priority. */
        fun originalPriorityText(priority: JSONObject?): String {
            val original = priority?.optJSONObject("original") ?: return ""
            val scale = original.optString("scale")
            if (scale.isBlank() || scale == "none") return ""
            val value = if (original.has("value")) original.optInt("value").toString() else ""
            val raw = original.optString("raw")
            return when {
                raw.isNotBlank() && value.isNotBlank() && raw != value -> "$scale $raw ($value)"
                value.isNotBlank() -> "$scale $value"
                else -> scale
            }
        }

        fun fromJson(o: JSONObject): Message {
            val src = o.optJSONObject("source")
            val mapped = o.optJSONObject("priority")?.optString("mapped").orEmpty()
            val meta = o.optJSONObject("metadata")
            return Message(
                id = o.getString("id"),
                cursor = o.optLong("cursor", 0),
                integrationId = src?.optString("integration_id").orEmpty(),
                protocol = src?.optString("protocol").orEmpty(),
                sourceName = src?.optString("name").orEmpty(),
                receivedAt = o.optString("received_at"),
                title = o.optString("title"),
                text = o.optString("text"),
                priority = MappedPriority.fromWireName(mapped),
                originalPriority = originalPriorityText(o.optJSONObject("priority")),
                tags = texts(meta?.optJSONArray("tags")),
                clickUrl = meta?.optString("click_url").orEmpty(),
                iconUrl = meta?.optString("icon_url").orEmpty(),
                notices = texts(meta?.optJSONArray("fallback_notices")),
            )
        }

        private fun texts(a: JSONArray?): List<String> = buildList {
            if (a != null) for (i in 0 until a.length()) a.optString(i).takeIf { it.isNotBlank() }?.let(::add)
        }
    }
}
