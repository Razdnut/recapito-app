package dev.recapito.app.data

import kotlinx.coroutines.runBlocking
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test
import java.io.IOException

// Intent: review findings unregister-precedes-durable-cleanup-marker and cleanup-retry-regression-unchecked:
// the cleanup record is durable before the pairing ends, is never rolled back once the server may have
// revoked the device, and a retry never resets a newer pairing.
class TeardownTest {
    private class Disk(var marked: Boolean = false, var failSet: Boolean = false) : DurableFlag {
        override fun get() = marked
        override fun recorded() = marked
        override fun set(value: Boolean) { if (failSet) throw IOException("disk"); marked = value }
    }

    private class Rig(
        val disk: Disk = Disk(),
        var pairing: Boolean = false,
        var credential: Boolean = true,
        var unregisterFails: Boolean = false,
        var clearFails: Boolean = false,
    ) {
        val log = mutableListOf<String>()
        val cleanup = PendingCleanup(disk, { log += "reset" }, { log += "alerts" })
        val teardown = Teardown(
            cleanup,
            pairingActive = { pairing },
            hasCredentials = { credential },
            endConnection = { log += "end" },
            unregister = { log += "unregister"; if (unregisterFails) throw IOException("offline") },
            clearCredential = { log += "clear"; if (clearFails) throw IOException("keystore"); credential = false },
        )
    }

    @Test fun recordsTheNeedBeforeEndingTheConnectionRevokingOrDeletingAnything() {
        val markedAtStep = mutableListOf<Boolean>()
        val rig = Rig()
        val t = Teardown(
            rig.cleanup, { false }, { true },
            endConnection = { markedAtStep += rig.disk.marked },
            unregister = { markedAtStep += rig.disk.marked },
            clearCredential = { markedAtStep += rig.disk.marked; rig.credential = false },
        )
        assertEquals(Teardown.Outcome.Done, runBlocking { t.unpair() })
        assertEquals("marked when each step ran", listOf(true, true, true), markedAtStep)
    }

    @Test fun failedMarkDoesNotEndTheConnectionUnregisterOrDeleteTheCredential() {
        val r = Rig(Disk(failSet = true))
        assertEquals(Teardown.Outcome.Failed, runBlocking { r.teardown.unpair() })
        assertEquals(emptyList<String>(), r.log)
        assertTrue(r.credential)
        assertFalse(r.cleanup.pending.value)
    }

    @Test fun completedUnpairRunsInOrderAndClearsTheRecord() {
        val r = Rig()
        assertEquals(Teardown.Outcome.Done, runBlocking { r.teardown.unpair() })
        assertEquals(listOf("end", "unregister", "clear", "alerts", "reset"), r.log)
        assertFalse(r.disk.marked)
        assertFalse(r.cleanup.pending.value)
    }

    @Test fun offlineServerDoesNotStopTheLocalUnpair() {
        val r = Rig(unregisterFails = true)
        assertEquals(Teardown.Outcome.Done, runBlocking { r.teardown.unpair() })
        assertFalse(r.credential)
    }

    @Test fun failedCredentialDeleteKeepsTheRecordAfterTheServerMayHaveRevokedTheDevice() {
        val r = Rig(clearFails = true)
        assertEquals(Teardown.Outcome.Failed, runBlocking { r.teardown.unpair() })
        assertEquals(listOf("end", "unregister", "clear"), r.log)
        assertTrue("a restart must still find the cleanup record", r.disk.marked)
        assertTrue(r.cleanup.pending.value)
    }

    @Test fun failedResetAfterTheCredentialIsGoneIsOfferedAgainNotReportedAsAFailure() {
        val disk = Disk()
        var failing = true
        val log = mutableListOf<String>()
        val cleanup = PendingCleanup(disk, { log += "reset"; if (failing) throw IllegalStateException("sqlite") }, { })
        var credential = true
        val t = Teardown(cleanup, { false }, { credential }, { }, { }, { credential = false })
        assertEquals(Teardown.Outcome.CleanupPending, runBlocking { t.unpair() })
        failing = false
        assertTrue(t.retry())
        assertEquals(listOf("reset", "reset"), log)
    }

    @Test fun retryNeverResetsWhileAPairingRunsOrACredentialExists() {
        val r = Rig(Disk(marked = true), pairing = true, credential = false)
        assertFalse(r.teardown.retry())
        r.pairing = false
        r.credential = true
        assertFalse(r.teardown.retry())
        assertEquals(emptyList<String>(), r.log)
        assertTrue(r.cleanup.pending.value)
        r.credential = false
        assertTrue(r.teardown.retry())
        assertEquals(listOf("alerts", "reset"), r.log)
    }
}
