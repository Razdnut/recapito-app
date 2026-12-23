package dev.recapito.app.notify

import dev.recapito.app.model.Message
import java.time.Duration
import java.time.Instant
import java.time.ZoneId

/** A source that wrote almost every day and has now said nothing for a day. */
data class SilentSource(val integrationId: String, val name: String, val lastReceivedAt: String)

/**
 * "Almost every day" is six of the seven days ending with its last message, so a source that skips
 * weekends does not raise an alarm every Saturday. A source quiet for more than a week is taken to
 * be retired rather than broken. The server's own messages are left out: it has nothing to say on
 * most days, and that is good news.
 */
fun silentSources(messages: List<Message>, now: Instant, zone: ZoneId): List<SilentSource> =
    messages.filter { it.protocol != "recapito" }.groupBy { it.integrationId }.mapNotNull { (id, own) ->
        val timed = own.mapNotNull { m -> runCatching { Instant.parse(m.receivedAt) to m }.getOrNull() }
        val (last, latest) = timed.maxByOrNull { it.first } ?: return@mapNotNull null
        val quiet = Duration.between(last, now)
        if (quiet < Duration.ofHours(24) || quiet > Duration.ofDays(7)) return@mapNotNull null
        val firstDay = last.atZone(zone).toLocalDate().minusDays(6)
        val days = timed.map { it.first.atZone(zone).toLocalDate() }.filter { it >= firstDay }.toSet()
        if (days.size < 6) null else SilentSource(id, latest.sourceName, latest.receivedAt)
    }
