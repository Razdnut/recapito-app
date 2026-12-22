package dev.recapito.app.model

import java.time.Duration
import java.time.Instant

/** The same message from the same source, arrived again and again. */
data class Repeats(val latest: Message, val oldest: Message, val count: Int)

/**
 * Folds [messages], newest first, into groups of the same source, title, text and priority where
 * each arrived within an hour of the next. Groups keep the order of their latest message.
 */
fun groupRepeats(messages: List<Message>): List<Repeats> {
    val groups = mutableListOf<Repeats>()
    val open = HashMap<List<Any>, Int>()
    for (m in messages) {
        val key = listOf(m.integrationId, m.title, m.text, m.priority, m.clickUrl)
        val at = open[key]
        if (at != null && near(m, groups[at].oldest)) {
            groups[at] = groups[at].copy(oldest = m, count = groups[at].count + 1)
        } else {
            open[key] = groups.size
            groups.add(Repeats(m, m, 1))
        }
    }
    return groups
}

private fun near(older: Message, newer: Message): Boolean {
    val a = runCatching { Instant.parse(older.receivedAt) }.getOrNull() ?: return false
    val b = runCatching { Instant.parse(newer.receivedAt) }.getOrNull() ?: return false
    return Duration.between(a, b).abs() <= Duration.ofHours(1)
}
