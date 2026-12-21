package dev.recapito.app.model

import org.junit.Assert.assertEquals
import org.junit.Test

// Intent: Piece 1 foundation check verifying the Android scaffold builds and
// aligns with the 5-level mapped priority wire values in docs/message-model.md.
class MappedPriorityTest {
    @Test
    fun resolvesEveryDocumentedWireValueAndFallsBackToDefault() {
        assertEquals(MappedPriority.MIN, MappedPriority.fromWireName("min"))
        assertEquals(MappedPriority.LOW, MappedPriority.fromWireName("low"))
        assertEquals(MappedPriority.DEFAULT, MappedPriority.fromWireName("default"))
        assertEquals(MappedPriority.HIGH, MappedPriority.fromWireName("high"))
        assertEquals(MappedPriority.URGENT, MappedPriority.fromWireName("urgent"))
        assertEquals(MappedPriority.DEFAULT, MappedPriority.fromWireName("unknown"))
        assertEquals(5, MappedPriority.URGENT.rank)
    }
}
