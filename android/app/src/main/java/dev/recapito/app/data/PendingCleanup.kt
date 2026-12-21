package dev.recapito.app.data

import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import java.io.IOException

/** A boolean that survives process death; [set] throws when the value did not reach the disk. */
interface DurableFlag {
    fun get(): Boolean

    /** What is on disk, whether or not a credential makes it moot; [get] may hide a record that [recorded] still sees. */
    fun recorded(): Boolean
    fun set(value: Boolean)
}

/**
 * Removal of an ended pairing's local messages. The need is recorded durably before the credential is
 * deleted and dropped only after the rows are gone, so a restart, or a reset that failed, leaves an
 * unpaired phone that still says its old messages remain and can try again.
 */
class PendingCleanup(
    private val flag: DurableFlag,
    private val resetStore: () -> Unit,
    private val dropAlerts: () -> Unit,
) {
    private val state = MutableStateFlow(flag.get())

    /** True while old messages may remain on the phone. */
    val pending: StateFlow<Boolean> = state

    /** Records the need; throws when it could not be made durable, and then the caller must not delete the credential. */
    fun mark() {
        flag.set(true)
        state.value = true
    }

    /**
     * Takes the need back: a new pairing reset the store itself, or the cleanup finished. Throws when the
     * record could not be cleared and then stays pending, so a stale record can never outlive the
     * pairing that follows and authorize deleting that pairing's messages.
     */
    fun release() {
        // No write when no record exists: a first pairing must not fail on a write that has nothing to clear.
        if (flag.recorded()) flag.set(false)
        state.value = false
    }

    /** Removes the messages and alerts. True when the cleanup is done; false when nothing was pending or a step failed. */
    fun run(): Boolean {
        if (!state.value) return false
        return try {
            dropAlerts()
            resetStore()
            release()
            true
        } catch (e: IOException) {
            false
        } catch (e: RuntimeException) {
            false
        }
    }
}
