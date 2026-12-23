package dev.recapito.app.ui

import androidx.compose.ui.graphics.Color
import androidx.compose.ui.text.font.FontWeight
import dev.recapito.app.model.StyledRange
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test

// Intent: RECA-10 specification, "matches marked" in search results; the needle is typed by a person and is plain text.
class HighlightTest {
    @Test fun findsEveryOccurrenceIgnoringCase() =
        assertEquals(listOf(0..3, 20..23), matchRanges("Disk full on /data, DISK again", "disk"))

    @Test fun symbolsAreLiteral() {
        assertEquals(listOf(4..6), matchRanges("use 50% of a.b", "50%"))
        assertEquals(listOf(11..13), matchRanges("use 50% of a.b", "a.b"))
        assertTrue(matchRanges("axb", "a.b").isEmpty())
    }

    @Test fun stylesAndMatchesAreBothKept() {
        val out = highlighted("disk full", "full", Color.Red, listOf(StyledRange("bold", 0, 4), StyledRange("italic", 5, 9)))
        assertEquals("disk full", out.text)
        assertEquals(listOf(0 to 4, 5 to 9, 5 to 9), out.spanStyles.map { it.start to it.end })
        assertEquals(FontWeight.Bold, out.spanStyles[0].item.fontWeight)
    }

    @Test fun blankNeedleMatchesNothing() = assertTrue(matchRanges("anything", "  ").isEmpty())
}
