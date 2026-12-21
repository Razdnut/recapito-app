package dev.recapito.app.model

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
) {
    companion object {
        fun fromJson(o: JSONObject): Message {
            val src = o.optJSONObject("source")
            val mapped = o.optJSONObject("priority")?.optString("mapped").orEmpty()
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
            )
        }
    }
}
