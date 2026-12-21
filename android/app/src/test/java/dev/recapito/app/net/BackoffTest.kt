package dev.recapito.app.net

import kotlin.random.Random
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test

// Intent: piece 6 "backoff".
class BackoffTest {
    @Test fun delaysDoubleWithoutJitterAndStopAtTheCap() {
        val b = Backoff(baseMillis = 1000, capMillis = 8000, jitter = 0.0)
        assertEquals(listOf(1000L, 2000, 4000, 8000, 8000), List(5) { b.next() })
    }

    @Test fun resetStartsOverFromTheBase() {
        val b = Backoff(1000, 8000, 0.0)
        repeat(4) { b.next() }
        b.reset()
        assertEquals(1000L, b.next())
        assertEquals(1, b.attempts)
    }

    @Test fun jitterOnlyShortensTheStepAndVaries() {
        val delays = List(200) { Backoff(1000, 60_000, 0.2, Random(it)).next() }
        assertTrue(delays.all { it in 800..1000 })
        assertTrue(delays.toSet().size > 20)
    }

    @Test fun jitteredDelayNeverExceedsTheCap() {
        repeat(100) { seed ->
            val b = Backoff(1000, 60_000, 0.2, Random(seed))
            val d = List(12) { b.next() }
            assertTrue("seed $seed: $d", d.all { it <= 60_000 })
            assertTrue(d.last() in 48_000..60_000)
        }
    }

    @Test fun veryManyAttemptsDoNotOverflow() {
        val b = Backoff(1000, 60_000, 0.0)
        repeat(500) { b.next() }
        assertEquals(60_000L, b.next())
    }
}
