package dev.recapito.app.notify

/** The daily span in which only urgent messages make a sound. Times are minutes after local midnight. */
data class QuietHours(val enabled: Boolean = false, val from: Int = 22 * 60, val to: Int = 7 * 60) {
    /** The start is inside the span and the end is not; a start after the end runs over midnight. */
    fun covers(minute: Int): Boolean = when {
        !enabled -> false
        from <= to -> minute in from until to
        else -> minute >= from || minute < to
    }
}
