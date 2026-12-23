package dev.recapito.app.ui.theme

import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.luminance
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test

class LookTest {
    @Test
    fun `the default stands in for a missing or unknown choice`() {
        assertEquals(Look.Register, Look.byId(null))
        assertEquals(Look.Register, Look.byId("from a later version"))
        for (look in Look.entries) assertEquals(look, Look.byId(look.id))
    }

    @Test
    fun `text is readable in every theme, light and dark`() {
        for (look in Look.entries) for (dark in listOf(false, true)) {
            val p = look.palette(dark)
            val name = "${look.title} ${if (dark) "dark" else "light"}"
            fun text(what: String, on: Color, inks: List<Color>) = inks.forEachIndexed { i, c -> atLeast(4.5, "$name: text $i on $what", c, on) }
            text("paper", p.paper, listOf(p.ink, p.muted, p.warn, p.error, p.accent))
            text("surface", p.surface, listOf(p.ink, p.muted, p.warn, p.error))
            text("quiet", p.quiet, listOf(p.ink))
            text("accent", p.accent, listOf(p.onAccent))
            text("head", p.head, listOf(p.headText, p.headSoft, p.headOk, p.headWarn, p.headDanger, p.logo))
            text("warn", p.warnContainer, listOf(p.warn, p.ink, p.muted))
            text("error", p.errorContainer, listOf(p.error))
            // Field and button borders need 3:1.
            atLeast(3.0, "$name: border", p.strong, p.paper)
        }
    }

    private fun atLeast(min: Double, what: String, a: Color, b: Color) {
        val (hi, lo) = listOf(a.luminance(), b.luminance()).sortedDescending()
        val ratio = (hi + 0.05) / (lo + 0.05)
        assertTrue("$what is %.2f:1".format(ratio), ratio >= min)
    }
}
