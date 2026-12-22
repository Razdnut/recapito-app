package dev.recapito.app.notify

import dev.recapito.app.model.MappedPriority
import dev.recapito.app.model.Message
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

// Intent: SCR-22 piece 8 "privacy settings": the person can keep message text off the lock screen.
class NotificationContentTest {
    private val m = Message("m1", 1, "i1", "ntfy", "Storage monitor", "2026-12-21T08:00:00Z", "Disk almost full", "Volume /data is at 98%", MappedPriority.URGENT)

    @Test fun shownByDefault() = assertEquals("Disk almost full" to "Volume /data is at 98%", Notifications.content(m, hideText = false))

    @Test fun hiddenNamesOnlyTheSource() {
        val (title, text) = Notifications.content(m, hideText = true)
        assertEquals("Storage monitor", title)
        assertEquals("New message", text)
        assertFalse((title + text).contains("98%"))
    }

    @Test fun hiddenWithoutSourceNameFallsBackToTheApp() =
        assertEquals("Recapito", Notifications.content(m.copy(sourceName = ""), hideText = true).first)

    @Test fun buttonsOfferOnlyLinksTheAppWouldOpen() {
        val linked = m.copy(clickUrl = "https://example.com/x")
        assertEquals(listOf(Notifications.Action.OpenLink, Notifications.Action.Copy), Notifications.actions(linked, hideText = false))
        assertEquals(listOf(Notifications.Action.Copy), Notifications.actions(m.copy(clickUrl = "intent://x"), hideText = false))
    }

    @Test fun theAddressIsShownAboveItsButton() {
        val linked = m.copy(clickUrl = "https://example.com/x")
        assertTrue(Notifications.expandedText(linked, hideText = false).startsWith("https://example.com/x\n"))
        val long = m.copy(clickUrl = "https://example.com/" + "a".repeat(300))
        assertEquals(listOf(Notifications.Action.Copy), Notifications.actions(long, hideText = false))
    }

    @Test fun hiddenTextLeavesNoButtons() =
        assertEquals(emptyList<Notifications.Action>(), Notifications.actions(m.copy(clickUrl = "https://example.com/x"), hideText = true))
}
