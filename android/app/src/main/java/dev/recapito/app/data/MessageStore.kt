package dev.recapito.app.data

import dev.recapito.app.model.Message
import kotlinx.coroutines.flow.StateFlow

interface MessageStore {
    /** Increases after every committed change to the stored messages, so views refresh only when needed. */
    val version: StateFlow<Long>

    /**
     * Stores [m] unless a message with the same id exists, and advances the catch-up cursor,
     * in one transaction. Returns true only for a message not seen before, so the caller
     * notifies exactly once however many times the server delivers it.
     */
    fun insert(m: Message): Boolean
    fun delete(id: String)
    fun clear()

    /** Empties the store and sets the cursor and last-contact time in one transaction (used when pairing starts or ends). */
    fun reset(cursor: Long)
    fun cursor(): Long
    fun setCursor(value: Long)
    fun count(): Int
    fun recent(limit: Int): List<Message>
    fun lastContact(): Long
    fun setLastContact(millis: Long)
}
