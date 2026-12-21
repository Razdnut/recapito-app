package dev.recapito.app.data

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test
import java.io.IOException

// Intent: review findings cleanup-retry-lost-on-process-restart and failed-marker-release-crosses-pairings:
// after the credential is gone, old messages stay marked until removed, across a restart, and a marker
// that cannot be cleared stays visible instead of being hidden.
class PendingCleanupTest {
    private class MemoryFlag(var value: Boolean = false, var failSet: Boolean = false) : DurableFlag {
        override fun get() = value
        override fun recorded() = value
        var writes = 0
        override fun set(value: Boolean) { writes++; if (failSet) throw IOException("disk"); this.value = value }
    }

    @Test fun failedResetStaysPendingAcrossARestartAndSucceedsOnRetryWithoutTouchingAnythingElse() {
        val disk = MemoryFlag()
        var resets = 0
        var alerts = 0
        var failing = true
        fun make() = PendingCleanup(disk, { resets++; if (failing) throw IllegalStateException("sqlite") }, { alerts++ })
        val first = make()
        first.mark()
        assertFalse(first.run())
        assertTrue(first.pending.value)

        val afterRestart = make()
        assertTrue("a restarted process must still know about the old messages", afterRestart.pending.value)
        failing = false
        assertTrue(afterRestart.run())
        assertFalse(afterRestart.pending.value)
        assertFalse("the durable record is dropped only after the reset", disk.value)
        assertEquals(2, resets)
        assertEquals("alerts are dropped on each attempt", 2, alerts)
        assertFalse(make().pending.value)
    }

    @Test fun nothingIsRemovedUnlessCleanupWasRecorded() {
        var resets = 0
        var alerts = 0
        assertFalse(PendingCleanup(MemoryFlag(false), { resets++ }, { alerts++ }).run())
        assertEquals(0, resets)
        assertEquals(0, alerts)
    }

    @Test fun markThatCannotBeMadeDurableThrowsAndLeavesNothingPending() {
        val c = PendingCleanup(MemoryFlag(failSet = true), { }, { })
        assertTrue(runCatching { c.mark() }.exceptionOrNull() is IOException)
        assertFalse(c.pending.value)
    }

    @Test fun releaseThatCannotClearTheRecordThrowsAndStaysPending() {
        val disk = MemoryFlag(true, failSet = true)
        val c = PendingCleanup(disk, { }, { })
        assertTrue(runCatching { c.release() }.exceptionOrNull() is IOException)
        assertTrue(c.pending.value)
        assertTrue("the record is still on disk", disk.value)
    }

    @Test fun cleanupWhoseRecordCannotBeClearedIsNotReportedDone() {
        val disk = MemoryFlag(true)
        val c = PendingCleanup(disk, { disk.failSet = true }, { })
        assertFalse(c.run())
        assertTrue(c.pending.value)
    }

    @Test fun releaseWritesNothingWhenNoRecordExistsSoAFirstPairingCannotFailOnIt() {
        val disk = MemoryFlag(false, failSet = true)
        PendingCleanup(disk, { }, { }).release()
        assertEquals(0, disk.writes)
    }

    @Test fun releaseStillClearsARecordThatAPresentCredentialHidesFromGet() {
        val disk = object : DurableFlag {
            var onDisk = true
            override fun get() = false
            override fun recorded() = onDisk
            override fun set(value: Boolean) { onDisk = value }
        }
        PendingCleanup(disk, { }, { }).release()
        assertFalse("a stale record must not survive into the new pairing", disk.onDisk)
    }
}
