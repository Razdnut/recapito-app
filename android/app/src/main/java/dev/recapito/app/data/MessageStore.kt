package dev.recapito.app.data

import dev.recapito.app.model.Message
import kotlinx.coroutines.flow.StateFlow

/** One integration that has messages on the phone, for the source tabs. */
data class SourceCount(val integrationId: String, val name: String, val count: Int) {
    /** False for the server's own messages, which belong to no integration. */
    val isIntegration get() = integrationId != SERVER

    private companion object { const val SERVER = "recapito" }
}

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

    /** Removes every message of one source, and with them the source. */
    fun deleteSource(integrationId: String)
    fun clear()

    /** Empties the store and sets the cursor and last-contact time in one transaction (used when pairing starts or ends). */
    fun reset(cursor: Long)
    fun cursor(): Long
    fun setCursor(value: Long)
    fun count(): Int
    fun recent(limit: Int): List<Message>

    /**
     * Newest first. [text] matches title, body, source name and tags without regard to ASCII case and
     * is taken literally, so "50%" or "a_b" find exactly that; blank matches everything.
     * [integrationId] limits the result to one source.
     */
    fun query(text: String, integrationId: String?, limit: Int): List<Message>
    fun countMatching(text: String, integrationId: String?): Int

    /** Sources with stored messages, the most recently active first. */
    fun sources(): List<SourceCount>
    fun get(id: String): Message?

    /** How many messages are unread, in one source or, with null, in all. A message is unread from [insert] on. */
    fun unreadCount(integrationId: String?): Int
    fun markRead(ids: Collection<String>)

    /**
     * Marks as read what a list had on screen: the messages of [integrationId], or of every source,
     * up to [upToCursor]. One that arrived after the list was drawn stays unread.
     */
    fun markAllRead(integrationId: String?, upToCursor: Long)
    fun lastContact(): Long
    fun setLastContact(millis: Long)
}
