package dev.recapito.app.sync

import dev.recapito.app.data.MessageStore
import dev.recapito.app.model.Message
import dev.recapito.app.net.Backoff
import dev.recapito.app.net.RecapitoApi
import dev.recapito.app.net.SseEvent
import dev.recapito.app.net.UnauthorizedException
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.update
import org.json.JSONArray
import org.json.JSONObject
import java.io.IOException

fun interface MessageNotifier {
    fun notifyNew(m: Message)
}

/**
 * Keeps one device connected: catch up by cursor, then follow the event stream, and on any
 * failure wait with backoff and start again from the stored cursor. Delivery is at-least-once,
 * so every message goes through [MessageStore.insert], which refuses a repeated id.
 */
class ConnectionLoop(
    private val api: RecapitoApi,
    private val store: MessageStore,
    private val notifier: MessageNotifier,
    private val status: MutableStateFlow<ConnectionStatus>,
    private val backoff: Backoff = Backoff(),
    private val clock: () -> Long = System::currentTimeMillis,
    /** Removes an integration the server no longer has, with its messages. */
    private val forgetSource: (String) -> Unit = store::deleteSource,
) {
    /** Runs until cancelled or until the server rejects the credential (state [ConnectionState.Revoked]). */
    suspend fun run() {
        status.update { it.copy(lastContactMillis = maxOf(it.lastContactMillis, store.lastContact())) }
        while (true) {
            setState(ConnectionState.Connecting)
            try {
                catchUp()
                api.stream(store.cursor(), ::onEvent)
                throw IOException("Stream closed by the server")
            } catch (e: UnauthorizedException) {
                setState(ConnectionState.Revoked)
                return
            } catch (e: CancellationException) {
                throw e
            } catch (e: Exception) {
                val wait = backoff.next()
                setState(ConnectionState.Reconnecting(backoff.attempts, clock() + wait, e.message ?: e.javaClass.simpleName))
                delay(wait)
            }
        }
    }

    private suspend fun catchUp() {
        while (true) {
            val before = store.cursor()
            val page = api.messagesAfter(before)
            touch()
            if (page.gapDetected) status.update { it.copy(gapDetected = true) }
            page.messages.forEach(::ingest)
            if (!page.hasMore || page.messages.isEmpty()) break
            if (store.cursor() <= before) store.setCursor(page.nextCursor)
        }
    }

    private suspend fun onEvent(e: SseEvent) {
        touch()
        when (e.event) {
            "ready" -> {
                backoff.reset()
                val ready = JSONObject(e.data)
                val gap = ready.optBoolean("gap_detected")
                forgetDeleted(ready.optJSONArray("integration_ids"))
                status.update { it.copy(state = ConnectionState.Connected, gapDetected = it.gapDetected || gap) }
            }
            "message" -> ingest(Message.fromJson(JSONObject(e.data)))
            "message_deleted" -> store.delete(JSONObject(e.data).getString("id"))
            "messages_cleared" -> store.clear()
            "integration_deleted" -> forgetSource(JSONObject(e.data).getString("integration_id"))
        }
    }

    // What was deleted while this phone was away. A server older than 0.17.0 sends no list, which says nothing.
    private fun forgetDeleted(existing: JSONArray?) {
        if (existing == null) return
        val ids = (0 until existing.length()).map(existing::getString).toSet()
        store.sources().filter { it.isIntegration && it.integrationId !in ids }.forEach { forgetSource(it.integrationId) }
    }

    private fun ingest(m: Message) {
        if (store.insert(m)) notifier.notifyNew(m)
    }

    private fun touch() {
        val now = clock()
        store.setLastContact(now)
        status.update { it.copy(lastContactMillis = now) }
    }

    private fun setState(s: ConnectionState) = status.update { it.copy(state = s) }
}
