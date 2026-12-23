package dev.recapito.app.ui

import androidx.compose.ui.graphics.Color
import androidx.compose.ui.text.AnnotatedString
import androidx.compose.ui.text.SpanStyle
import androidx.compose.ui.text.buildAnnotatedString
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextDecoration
import dev.recapito.app.model.StyledRange

/**
 * Where [needle] occurs in [text], ignoring case and taken literally. Overlapping matches cannot
 * occur because the search resumes after each one.
 */
fun matchRanges(text: String, needle: String): List<IntRange> {
    val n = needle.trim()
    if (n.isEmpty()) return emptyList()
    val out = mutableListOf<IntRange>()
    var from = 0
    while (true) {
        val at = text.indexOf(n, from, ignoreCase = true)
        if (at < 0) return out
        out += at until at + n.length
        from = at + n.length
    }
}

private fun spanFor(style: String): SpanStyle? = when (style) {
    StyledRange.BOLD -> SpanStyle(fontWeight = FontWeight.Bold)
    StyledRange.ITALIC -> SpanStyle(fontStyle = FontStyle.Italic)
    StyledRange.UNDERLINE -> SpanStyle(textDecoration = TextDecoration.Underline)
    StyledRange.STRIKE -> SpanStyle(textDecoration = TextDecoration.LineThrough)
    StyledRange.CODE -> SpanStyle(fontFamily = FontFamily.Monospace)
    else -> null
}

/** Matches get the warn container fill and a 2 dp-style underline, so they do not rely on colour alone. */
fun highlighted(text: String, needle: String, fill: Color, styles: List<StyledRange> = emptyList()): AnnotatedString = buildAnnotatedString {
    append(text)
    for (s in styles) spanFor(s.style)?.let { addStyle(it, s.start, s.end) }
    for (r in matchRanges(text, needle)) {
        addStyle(SpanStyle(background = fill, textDecoration = TextDecoration.Underline), r.first, r.last + 1)
    }
}
