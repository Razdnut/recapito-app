package dev.recapito.app.ui.components

import androidx.compose.ui.graphics.luminance
import dev.recapito.app.ui.theme.Look
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test
import java.time.LocalDate
import kotlin.random.Random

class SnowTest {
    private fun fall(snow: Snowfall, seconds: Int) = repeat(seconds * 20) { snow.step(0.05f) }

    @Test
    fun `snow falls from 1 December to 6 January`() {
        assertFalse(inSnowSeason(LocalDate.of(2026, 11, 30)))
        assertTrue(inSnowSeason(LocalDate.of(2026, 12, 1)))
        assertTrue(inSnowSeason(LocalDate.of(2027, 1, 6)))
        assertFalse(inSnowSeason(LocalDate.of(2027, 1, 7)))
    }

    @Test
    fun `it piles up a little at the bottom, then stops growing`() {
        val snow = Snowfall(392f, 820f, random = Random(7))
        assertEquals(0.0, snow.depth.average(), 0.0)
        fall(snow, 20)
        val early = snow.depth.average()
        assertTrue("$early after 20 s", early > 1)
        fall(snow, 1200)
        assertTrue(snow.depth.average() > early)
        assertTrue(snow.depth.max() <= Snowfall.MAX_DEPTH)
    }

    @Test
    fun `turning the phone keeps the snow`() {
        val snow = Snowfall(392f, 820f, random = Random(7))
        fall(snow, 60)
        assertEquals(snow.depth.average(), Snowfall(820f, 392f, snow, Random(7)).depth.average(), 1.0)
    }

    @Test
    fun `text on the drift is readable in every theme`() {
        for (look in Look.entries) for ((dark, colors) in listOf(false to SnowColors.Light, true to SnowColors.Dark)) {
            val p = look.palette(dark)
            for ((what, ink) in listOf("ink" to p.ink, "muted" to p.muted, "warn" to p.warn, "error" to p.error, "accent" to p.accent)) {
                val (hi, lo) = listOf(ink.luminance(), colors.drift.luminance()).sortedDescending()
                val ratio = (hi + 0.05) / (lo + 0.05)
                assertTrue("${look.title}, dark $dark: $what is %.2f:1".format(ratio), ratio >= 4.5)
            }
        }
    }
}
