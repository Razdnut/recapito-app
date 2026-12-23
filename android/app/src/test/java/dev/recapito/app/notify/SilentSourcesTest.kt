package dev.recapito.app.notify

import dev.recapito.app.model.MappedPriority
import dev.recapito.app.model.Message
import java.time.Duration
import java.time.Instant
import java.time.ZoneOffset
import org.junit.Assert.assertEquals
import org.junit.Test

class SilentSourcesTest {
    private val last = Instant.parse("2026-03-10T08:00:00Z")

    private fun daily(vararg daysBefore: Long) = daysBefore.map {
        Message("m$it", it, "i1", "ntfy", "Backup", last.minus(Duration.ofDays(it)).toString(), "", "x", MappedPriority.DEFAULT)
    }

    private fun after(messages: List<Message>, quiet: Duration) =
        silentSources(messages, last.plus(quiet), ZoneOffset.UTC).map { it.integrationId }

    @Test fun aDailySourceQuietForADayIsReported() =
        assertEquals(listOf("i1"), after(daily(0, 1, 2, 3, 4, 5), Duration.ofHours(25)))

    @Test fun notBeforeADayNorAfterAWeek() {
        assertEquals(emptyList<String>(), after(daily(0, 1, 2, 3, 4, 5, 6), Duration.ofHours(23)))
        assertEquals(emptyList<String>(), after(daily(0, 1, 2, 3, 4, 5, 6), Duration.ofDays(8)))
    }

    @Test fun aWeekdayOrOccasionalSourceIsLeftAlone() {
        assertEquals(emptyList<String>(), after(daily(0, 1, 2, 3, 4), Duration.ofHours(25)))
        assertEquals(emptyList<String>(), after(daily(0, 9, 20), Duration.ofHours(25)))
    }

    @Test fun theServersOwnMessagesNeverGoQuiet() =
        assertEquals(emptyList<String>(), after(daily(0, 1, 2, 3, 4, 5).map { it.copy(protocol = "recapito") }, Duration.ofHours(25)))
}
