package dev.recapito.app.model

import org.junit.Assert.assertEquals
import org.junit.Test

class RepeatsTest {
    private fun m(id: String, at: String, text: String = "disk full", source: String = "i1") =
        Message(id, 0, source, "ntfy", "NAS", "2026-03-10T${at}Z", "", text, MappedPriority.DEFAULT)

    private fun shape(vararg newestFirst: Message) = groupRepeats(newestFirst.toList()).map { it.latest.id to it.count }

    @Test fun repeatsWithinAnHourOfEachOtherFold() =
        assertEquals(listOf("c" to 3), shape(m("c", "10:00:00"), m("b", "09:10:00"), m("a", "08:20:00")))

    @Test fun anotherSourceInBetweenDoesNotBreakTheRun() =
        assertEquals(listOf("c" to 2, "x" to 1), shape(m("c", "10:00:00"), m("x", "09:50:00", source = "i2"), m("a", "09:40:00")))

    @Test fun oneUnreadRepeatMakesTheRowUnread() {
        val row = listOf(m("b", "09:10:00").copy(unread = true), m("a", "08:20:00"))
        assertEquals(listOf(true), groupRepeats(row).map { it.unread })
        assertEquals(listOf(false), groupRepeats(row.map { it.copy(unread = false) }).map { it.unread })
    }

    @Test fun aLongGapOrOtherTextStartsAnew() =
        assertEquals(listOf("c" to 1, "b" to 1, "a" to 1),
            shape(m("c", "10:00:00"), m("b", "09:59:00", text = "ok"), m("a", "08:00:00")))

    @Test fun aMessageWithItsOwnFileKeepsItsRow() {
        fun shot(id: String, at: String) = m(id, at).copy(attachments = listOf(Attachment("cam.jpg", "att_$id", "image/jpeg", 9)))
        assertEquals(listOf("b" to 1, "a" to 1), shape(shot("b", "09:10:00"), shot("a", "09:00:00")))
    }
}
