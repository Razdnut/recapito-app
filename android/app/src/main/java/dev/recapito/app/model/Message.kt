package dev.recapito.app.model

import org.json.JSONArray
import org.json.JSONObject

/** A part of a message's text its sender styled: from [start] up to [end], counted as Kotlin counts characters. */
data class StyledRange(val style: String, val start: Int, val end: Int) {
    companion object {
        const val BOLD = "bold"
        const val ITALIC = "italic"
        const val UNDERLINE = "underline"
        const val STRIKE = "strike"
        const val CODE = "code"
        private val KNOWN = setOf(BOLD, ITALIC, UNDERLINE, STRIKE, CODE)

        /** Reads the server's list; a range that is unknown or does not fit a text of [length] is dropped. */
        fun fromJson(a: JSONArray?, length: Int): List<StyledRange> = buildList {
            if (a != null) for (i in 0 until a.length()) {
                val o = a.optJSONObject(i) ?: continue
                val r = StyledRange(o.optString("style"), o.optInt("start", -1), o.optInt("end", -1))
                if (r.style in KNOWN && r.start >= 0 && r.start < r.end && r.end <= length) add(r)
            }
        }

        fun toJson(ranges: List<StyledRange>): String =
            if (ranges.isEmpty()) "" else JSONArray(ranges.map { JSONObject().put("style", it.style).put("start", it.start).put("end", it.end) }).toString()
    }
}

/**
 * A file sent with a message: kept by the server ([id], [type] and [size] are set) or only linked to
 * by the sender ([url] is set), which nothing here opens before the user asks.
 */
data class Attachment(val name: String, val id: String = "", val type: String = "", val size: Long = 0, val url: String = "") {
    /** The server says so only after looking at the content, never on the sender's word. */
    val isImage get() = id.isNotEmpty() && type.startsWith("image/")

    companion object {
        fun fromJson(a: JSONArray?): List<Attachment> = buildList {
            if (a != null) for (i in 0 until a.length()) {
                val o = a.optJSONObject(i) ?: continue
                val f = Attachment(o.optString("name").ifBlank { "file" }, o.optString("id"), o.optString("type"), o.optLong("size"), o.optString("url"))
                if (f.id.isNotEmpty() || f.url.isNotEmpty()) add(f)
            }
        }

        fun toJson(files: List<Attachment>): String =
            if (files.isEmpty()) "" else JSONArray(files.map {
                JSONObject().put("name", it.name).put("id", it.id).put("type", it.type).put("size", it.size).put("url", it.url)
            }).toString()
    }
}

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
    /** Bold, italic and the like in [text]; the text itself holds no marks. */
    val styles: List<StyledRange> = emptyList(),
    val attachments: List<Attachment> = emptyList(),
    /** Kept by this phone alone: the store sets it on arrival, and the server knows nothing of it. */
    val unread: Boolean = false,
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
                styles = StyledRange.fromJson(o.optJSONArray("styles"), o.optString("text").length),
                attachments = Attachment.fromJson(o.optJSONArray("attachments")),
            )
        }

        private fun texts(a: JSONArray?): List<String> = buildList {
            if (a != null) for (i in 0 until a.length()) a.optString(i).takeIf { it.isNotBlank() }?.let(::add)
        }
    }
}
