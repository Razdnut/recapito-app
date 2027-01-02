package dev.recapito.app.sync

import dev.recapito.app.data.MessageStore
import dev.recapito.app.model.MappedPriority
import dev.recapito.app.model.Message
import dev.recapito.app.net.Backoff
import dev.recapito.app.net.MessagePage
import dev.recapito.app.net.RecapitoApi
import dev.recapito.app.net.SseEvent
import dev.recapito.app.net.UnauthorizedException
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.awaitCancellation
import kotlinx.coroutines.cancelChildren
import kotlinx.coroutines.launch
import kotlinx.coroutines.test.advanceTimeBy
import kotlinx.coroutines.test.currentTime
import kotlinx.coroutines.test.runCurrent
import kotlinx.coroutines.test.runTest
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test
import java.io.IOException

private fun msg(cursor: Long, id: String = "msg_$cursor") =
    Message(id, cursor, "int_1", "ntfy", "Kuma", "2026-12-21T08:00:00Z", "t$cursor", "x$cursor", MappedPriority.HIGH)

private fun json(m: Message) =
    """{"id":"${m.id}","cursor":${m.cursor},"source":{"integration_id":"int_1","protocol":"ntfy","name":"Kuma"},"received_at":"${m.receivedAt}","title":"${m.title}","text":"${m.text}","priority":{"mapped":"high"}}"""

private class MemStore : MessageStore {
    override val version = kotlinx.coroutines.flow.MutableStateFlow(0L)
    val rows = LinkedHashMap<String, Message>()
    var cur = 0L
    var contact = 0L
    override fun insert(m: Message): Boolean {
        val fresh = rows.putIfAbsent(m.id, m) == null
        if (m.cursor > cur) cur = m.cursor
        return fresh
    }
    override fun delete(id: String) { rows.remove(id) }
    override fun deleteSource(integrationId: String) { rows.values.removeAll { it.integrationId == integrationId } }
    override fun clear() = rows.clear()
    override fun cursor() = cur
    override fun setCursor(value: Long) { cur = value }
    override fun count() = rows.size
    override fun recent(limit: Int) = rows.values.sortedByDescending { it.cursor }.take(limit)
    override fun query(text: String, integrationId: String?, limit: Int) = emptyList<Message>()
    override fun countMatching(text: String, integrationId: String?) = 0
    override fun sources() = rows.values.groupBy { it.integrationId }.map { (id, own) -> dev.recapito.app.data.SourceCount(id, own[0].sourceName, own.size) }
    override fun get(id: String) = rows[id]
    override fun unreadCount(integrationId: String?) = 0
    override fun markRead(ids: Collection<String>) = Unit
    override fun markAllRead(integrationId: String?, upToCursor: Long) = Unit
    override fun lastContact() = contact
    override fun setLastContact(millis: Long) { contact = millis }
    override fun reset(cursor: Long) { rows.clear(); cur = cursor; contact = 0 }
}

private class ScriptedApi(
    val pages: (Long) -> MessagePage = { MessagePage(emptyList(), it, false, false) },
    val streams: ArrayDeque<suspend (afterCursor: Long, emit: suspend (SseEvent) -> Unit) -> Unit>,
) : RecapitoApi {
    val streamCursors = mutableListOf<Long>()
    override suspend fun messagesAfter(cursor: Long) = pages(cursor)
    override suspend fun stream(afterCursor: Long, onEvent: suspend (SseEvent) -> Unit) {
        streamCursors += afterCursor
        val next = streams.removeFirstOrNull() ?: throw UnauthorizedException()
        next(afterCursor, onEvent)
    }
    override suspend fun unregister() = Unit
}

private val ready = SseEvent(null, "ready", """{"type":"ready","gap_detected":false}""")
private fun frame(m: Message) = SseEvent(m.cursor.toString(), "message", json(m))

// Intent: piece 6 "backoff, catch-up and dedup by message id", "visible connection state".
@OptIn(ExperimentalCoroutinesApi::class)
class ConnectionLoopTest {
    private val notified = mutableListOf<String>()
    private val notifier = MessageNotifier { notified += it.id }

    @Test fun sameIdFromCatchUpAndStreamIsStoredAndNotifiedOnce() = runTest {
        val store = MemStore()
        val api = ScriptedApi(
            pages = { if (it == 0L) MessagePage(listOf(msg(1), msg(2)), 2, false, false) else MessagePage(emptyList(), it, false, false) },
            streams = ArrayDeque(listOf({ _, emit -> emit(ready); emit(frame(msg(2))); emit(frame(msg(3))); emit(frame(msg(3))) })),
        )
        val status = MutableStateFlow(ConnectionStatus())
        ConnectionLoop(api, store, notifier, status, Backoff(jitter = 0.0), { currentTime }).run()
        assertEquals(listOf("msg_1", "msg_2", "msg_3"), store.rows.keys.toList())
        assertEquals(listOf("msg_1", "msg_2", "msg_3"), notified)
        assertEquals(3L, store.cursor())
    }

    @Test fun reconnectResumesFromTheStoredCursorAfterBackoff() = runTest {
        val store = MemStore()
        val api = ScriptedApi(
            streams = ArrayDeque(listOf(
                { _, emit -> emit(ready); emit(frame(msg(1))); throw IOException("reset") },
                { _, emit -> emit(ready); emit(frame(msg(2))) },
            )),
        )
        val status = MutableStateFlow(ConnectionStatus())
        val job = launch { ConnectionLoop(api, store, notifier, status, Backoff(1000, 60_000, 0.0), { currentTime }).run() }
        runCurrent()
        assertEquals(ConnectionState.Reconnecting(1, 1000, "reset"), status.value.state)
        advanceTimeBy(999); runCurrent()
        assertEquals(listOf(0L), api.streamCursors)
        advanceTimeBy(1); runCurrent()
        assertEquals(listOf(0L, 1L), api.streamCursors)
        job.join()
        assertEquals(listOf("msg_1", "msg_2"), notified)
    }

    @Test fun repeatedFailuresGrowTheDelayAndAHealthyStreamResetsIt() = runTest {
        val store = MemStore()
        val fail: suspend (Long, suspend (SseEvent) -> Unit) -> Unit = { _, _ -> throw IOException("down") }
        val api = ScriptedApi(streams = ArrayDeque(listOf(fail, fail, fail, { _, emit -> emit(ready); throw IOException("later") })))
        val status = MutableStateFlow(ConnectionStatus())
        val seen = mutableListOf<ConnectionState>()
        val collector = launch { status.collect { seen += it.state } }
        launch { ConnectionLoop(api, store, notifier, status, Backoff(1000, 60_000, 0.0), { currentTime }).run() }
        advanceTimeBy(1000 + 2000 + 4000 + 1); runCurrent()
        val waits = seen.filterIsInstance<ConnectionState.Reconnecting>().map { it.retryAtMillis - 0 }
        assertEquals(listOf(1000L, 3000L, 7000L), waits.take(3))
        runCurrent()
        // The fourth stream became healthy (ready) and then failed: the next wait is the base again, not 8000.
        val last = seen.filterIsInstance<ConnectionState.Reconnecting>().last()
        assertEquals(1, last.attempt)
        collector.cancel()
        coroutineContext.cancelChildren()
    }

    @Test fun rejectedCredentialEndsTheLoopAsRevokedWithoutRetrying() = runTest {
        val api = ScriptedApi(streams = ArrayDeque(listOf({ _, _ -> throw UnauthorizedException() })))
        val status = MutableStateFlow(ConnectionStatus())
        ConnectionLoop(api, MemStore(), notifier, status, Backoff(jitter = 0.0), { currentTime }).run()
        assertEquals(ConnectionState.Revoked, status.value.state)
        assertEquals(1, api.streamCursors.size)
    }

    @Test fun readyMarksConnectedAndRecordsGapAndLastContact() = runTest {
        val store = MemStore()
        val api = ScriptedApi(
            pages = { MessagePage(emptyList(), it, false, true) },
            streams = ArrayDeque(listOf({ _, emit -> emit(ready); awaitCancellation() })),
        )
        val status = MutableStateFlow(ConnectionStatus())
        launch { ConnectionLoop(api, store, notifier, status, Backoff(jitter = 0.0), { 5_000 }).run() }
        runCurrent()
        assertEquals(ConnectionState.Connected, status.value.state)
        assertTrue(status.value.gapDetected)
        assertEquals(5_000L, status.value.lastContactMillis)
        assertEquals(5_000L, store.lastContact())
        coroutineContext.cancelChildren()
    }

    @Test fun deleteAndClearFramesRemoveStoredMessages() = runTest {
        val store = MemStore()
        val api = ScriptedApi(streams = ArrayDeque(listOf({ _, emit ->
            emit(ready); emit(frame(msg(1))); emit(frame(msg(2)))
            emit(SseEvent(null, "message_deleted", """{"type":"message_deleted","id":"msg_1","cursor":1}"""))
            assertEquals(listOf("msg_2"), store.rows.keys.toList())
            emit(SseEvent(null, "messages_cleared", """{"type":"messages_cleared"}"""))
            throw UnauthorizedException()
        })))
        ConnectionLoop(api, store, notifier, MutableStateFlow(ConnectionStatus()), Backoff(jitter = 0.0), { 0 }).run()
        assertEquals(0, store.count())
    }

    @Test fun anIntegrationDeletedOnTheServerGoesFromThePhone() = runTest {
        val store = MemStore()
        fun from(source: String, cursor: Long) = msg(cursor).copy(integrationId = source)
        // Deleted while the phone was away: the ready frame no longer names it. The server's own messages are in no list.
        listOf(from("int_1", 1), from("int_2", 2), from("int_3", 3), from("recapito", 4)).forEach(store::insert)
        val api = ScriptedApi(streams = ArrayDeque(listOf({ _, emit ->
            emit(ready)
            assertEquals("a server that sends no list deletes nothing", 4, store.count())
            emit(SseEvent(null, "ready", """{"type":"ready","integration_ids":["int_2","int_3"]}"""))
            assertEquals(listOf("int_2", "int_3", "recapito"), store.rows.values.map { it.integrationId })
            // Deleted while connected.
            emit(SseEvent(null, "integration_deleted", """{"type":"integration_deleted","integration_id":"int_2"}"""))
            assertEquals(listOf("int_3", "recapito"), store.rows.values.map { it.integrationId })
            emit(SseEvent(null, "ready", """{"type":"ready","integration_ids":[]}"""))
            throw UnauthorizedException()
        })))
        ConnectionLoop(api, store, notifier, MutableStateFlow(ConnectionStatus()), Backoff(jitter = 0.0), { 0 }).run()
        assertEquals(listOf("recapito"), store.rows.values.map { it.integrationId })
        assertEquals("the cursor stays, so nothing is fetched again", 4L, store.cursor())
    }
}
