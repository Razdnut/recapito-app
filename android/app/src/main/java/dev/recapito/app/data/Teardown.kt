package dev.recapito.app.data

import java.io.IOException

/**
 * The steps that end a pairing, in the order that keeps recovery possible. The need to remove the old
 * messages is recorded first: once the server may have revoked the device, a restart must still find the
 * record, so it is never rolled back, and the credential and every request come only after it is durable.
 */
class Teardown(
    private val cleanup: PendingCleanup,
    private val pairingActive: () -> Boolean,
    private val hasCredentials: () -> Boolean,
    private val endConnection: suspend () -> Unit,
    private val unregister: suspend () -> Unit,
    private val clearCredential: () -> Unit,
) {
    enum class Outcome { Done, CleanupPending, Failed }

    /** [Outcome.Failed] leaves the pairing as it was (or, if the credential could not be deleted, marked for cleanup). */
    suspend fun unpair(): Outcome {
        try {
            cleanup.mark()
        } catch (e: IOException) {
            return Outcome.Failed
        }
        endConnection()
        // The device is revoked on the server on a best-effort basis; the local pairing ends either way.
        try {
            unregister()
        } catch (e: kotlinx.coroutines.CancellationException) {
            throw e
        } catch (e: Exception) {
        }
        try {
            clearCredential()
        } catch (e: IOException) {
            return Outcome.Failed
        }
        return if (cleanup.run()) Outcome.Done else Outcome.CleanupPending
    }

    /** Removes the old messages after a cleanup that was cut short; never while a pairing runs or a credential exists. */
    fun retry(): Boolean {
        if (pairingActive() || hasCredentials() || !cleanup.pending.value) return false
        return cleanup.run()
    }
}
