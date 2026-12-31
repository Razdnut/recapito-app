package dev.recapito.app.model

import java.time.Duration
import java.time.Instant

/** The same message from the same source, arrived again and again. */
data class Repeats(val messages: List<Message>) {
    /** The first of [messages], which are newest first. */
    val latest get() = messages.first()
    val oldest get() = messages.last()
    val count get() = messages.size
    /** One new arrival is enough: a repeat of something already read is still news. */
    val unread get() = messages.any { it.unread }
}

/**
 * Folds [messages], newest first, into groups of the same source, title, text and priority where
 * each arrived within an hour of the next. Every kept file is one of a kind, so a message with one keeps its own row. Groups keep the order of their latest message.
 */
fun groupRepeats(messages: List<Message>): List<Repeats> {
    val groups = mutableListOf<MutableList<Message>>()
    val open = HashMap<List<Any>, Int>()
    for (m in messages) {
        val key = listOf(m.integrationId, m.title, m.text, m.priority, m.clickUrl, m.attachments)
        val at = open[key]
        if (at != null && near(m, groups[at].last())) {
            groups[at].add(m)
        } else {
            open[key] = groups.size
            groups.add(mutableListOf(m))
        }
    }
    return groups.map(::Repeats)
}

private fun near(older: Message, newer: Message): Boolean {
    val a = runCatching { Instant.parse(older.receivedAt) }.getOrNull() ?: return false
    val b = runCatching { Instant.parse(newer.receivedAt) }.getOrNull() ?: return false
    return Duration.between(a, b).abs() <= Duration.ofHours(1)
}
