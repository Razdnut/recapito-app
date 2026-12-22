package dev.recapito.app.ui

import androidx.compose.ui.graphics.Color
import androidx.compose.ui.text.AnnotatedString
import androidx.compose.ui.text.SpanStyle
import androidx.compose.ui.text.buildAnnotatedString
import androidx.compose.ui.text.style.TextDecoration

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

/** Matches get the warn container fill and a 2 dp-style underline, so they do not rely on colour alone. */
fun highlighted(text: String, needle: String, fill: Color): AnnotatedString = buildAnnotatedString {
    append(text)
    for (r in matchRanges(text, needle)) {
        addStyle(SpanStyle(background = fill, textDecoration = TextDecoration.Underline), r.first, r.last + 1)
    }
}
