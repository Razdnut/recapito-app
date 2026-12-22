package dev.recapito.app.notify

import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class QuietHoursTest {
    @Test fun aNightRunsOverMidnight() {
        val night = QuietHours(true, from = 22 * 60, to = 7 * 60)
        assertTrue(night.covers(22 * 60))
        assertTrue(night.covers(0))
        assertFalse(night.covers(7 * 60))
        assertFalse(night.covers(12 * 60))
    }

    @Test fun aDaytimeSpanStaysInTheDay() {
        val lunch = QuietHours(true, from = 12 * 60, to = 14 * 60)
        assertTrue(lunch.covers(13 * 60))
        assertFalse(lunch.covers(23 * 60))
    }

    @Test fun offOrEmptyCoversNothing() {
        assertFalse(QuietHours(false).covers(23 * 60))
        assertFalse(QuietHours(true, from = 60, to = 60).covers(60))
    }
}
