package dev.recapito.app.ui

import dev.recapito.app.ui.components.dayLabel
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Before
import org.junit.Test
import java.time.LocalDate
import java.util.Locale

/** The day headers of the message list read like the RECA-10 design: "Today · Monday 21 December". */
class DayLabelTest {
    private val saved = Locale.getDefault()

    @Before fun english() = Locale.setDefault(Locale.ENGLISH)
    @After fun restore() = Locale.setDefault(saved)

    private val monday = LocalDate.of(2026, 12, 21)

    @Test fun todayCarriesTheWordToday() =
        assertEquals("Today · Monday 21 December", dayLabel(monday, today = monday))

    @Test fun yesterdayCarriesItsWord() =
        assertEquals("Yesterday · Sunday 20 December", dayLabel(monday.minusDays(1), today = monday))

    @Test fun olderDaysAreNamedByDateOnly() =
        assertEquals("Friday 18 December", dayLabel(monday.minusDays(3), today = monday))

    @Test fun anUnreadableTimeFallsUnderEarlier() =
        assertEquals("Earlier", dayLabel(null, today = monday))
}
