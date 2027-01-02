package dev.recapito.app.net

import dev.recapito.app.model.Attachment
import dev.recapito.app.model.Message
import dev.recapito.app.model.NewIntegration
import dev.recapito.app.model.SourceProtocol
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.NonCancellable
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.async
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.delay
import kotlinx.coroutines.ensureActive
import kotlinx.coroutines.selects.select
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import org.json.JSONObject
import java.io.BufferedReader
import java.io.IOException
import java.io.InputStreamReader
import java.io.OutputStream
import java.net.HttpURLConnection
import java.net.URL
import java.net.URLEncoder
import java.net.SocketTimeoutException
import java.util.concurrent.atomic.AtomicBoolean
import java.util.concurrent.atomic.AtomicLong
import java.util.concurrent.atomic.AtomicReference

/**
 * How long a stream may stay silent before it is treated as dead. The server states its heartbeat
 * interval in the ready frame; two missed beats plus a margin for slow networks is then dead. An older
 * server that states nothing gets [fallbackMs].
 */
data class StreamTimeout(val fallbackMs: Long = 70_000, val marginMs: Long = 20_000) {
    fun forHeartbeat(seconds: Int?): Long = if (seconds == null || seconds <= 0) fallbackMs else 2L * seconds * 1000L + marginMs
}

/** HTTP implementation of the private device API; the token is only ever sent as a Bearer header. */
class HttpApi(
    private val server: String,
    private val deviceToken: String,
    private val timeout: StreamTimeout = StreamTimeout(),
) : RecapitoApi {

    override suspend fun messagesAfter(cursor: Long): MessagePage = withContext(Dispatchers.IO) {
        val c = open("/api/v1/messages?limit=200&after_cursor=$cursor", "GET", readTimeoutMs = 20_000)
        try {
            val body = readBody(c)
            val o = JSONObject(body)
            val arr = o.optJSONArray("messages")
            val list = (0 until (arr?.length() ?: 0)).map { Message.fromJson(arr!!.getJSONObject(it)) }
            MessagePage(list, o.optLong("next_cursor", cursor), o.optBoolean("has_more"), o.optBoolean("gap_detected"))
        } finally {
            c.disconnect()
        }
    }

    override suspend fun stream(afterCursor: Long, onEvent: suspend (SseEvent) -> Unit) {
        // No socket read timeout (0 = none): the silence limit depends on the heartbeat the server
        // announces after the stream opens, which a timeout fixed at connect time cannot follow, and
        // the watchdog below is the only authority on it.
        val c = open("/api/v1/events/stream?after_cursor=$afterCursor", "GET", readTimeoutMs = 0, sse = true)
        // The reader is not a child of this call: while the TCP connect is still pending nothing can
        // close the socket (HttpURLConnection.disconnect() does nothing until it exists), so a
        // cancelled call must be able to return without waiting out the connect timeout.
        // The abandoned reader closes its connection as soon as the connect returns and delivers nothing.
        val abandoned = AtomicBoolean(false)
        val streaming = AtomicBoolean(false)
        val allowedSilenceMs = AtomicLong(timeout.fallbackMs)
        val lastActivity = AtomicLong(System.nanoTime())
        val scope = CoroutineScope(SupervisorJob() + Dispatchers.IO)
        // The one expiry signal. disconnect() does nothing before the HTTP engine exists, so the watchdog
        // never closes the socket itself: this call ends on the signal and its cleanup closes the transport.
        val expired = CompletableDeferred<Unit>()
        // Sleeps until the moment the limit would pass if nothing arrives, then looks again: activity
        // only moves that moment later, so an idle healthy stream wakes this about once per limit.
        // It is started again when the server announces a new limit, since the sleep was sized by the old one.
        fun watch() = scope.launch {
            while (true) {
                val remainingMs = allowedSilenceMs.get() - (System.nanoTime() - lastActivity.get()) / 1_000_000
                if (remainingMs < 0) {
                    expired.complete(Unit)
                    return@launch
                }
                delay(remainingMs + 1)
            }
        }
        val watchdog = AtomicReference(watch())
        val reader = scope.async {
            try {
                check(c.responseCode)
                streaming.set(true)
                lastActivity.set(System.nanoTime())
                if (abandoned.get()) return@async
                BufferedReader(InputStreamReader(c.inputStream, Charsets.UTF_8)).use { r ->
                    val parser = SseParser()
                    while (!abandoned.get()) {
                        val line = r.readLine() ?: break
                        if (abandoned.get()) break
                        lastActivity.set(System.nanoTime())
                        parser.feed(line)?.let {
                            if (it.event == "ready") {
                                allowedSilenceMs.set(timeout.forHeartbeat(runCatching { JSONObject(it.data).optInt("heartbeat_seconds") }.getOrNull()))
                                watchdog.getAndSet(watch()).cancel()
                            }
                            onEvent(it)
                        }
                    }
                }
            } catch (e: IOException) {
                // Closing the socket to cancel makes the blocked call fail; that is not an error.
                if (!abandoned.get()) throw e
            } finally {
                watchdog.get().cancel()
                // Whatever ended the reader (a refused response included), its connection is released.
                c.disconnect()
            }
        }
        try {
            val timedOut = select<Boolean> {
                reader.onAwait { false }
                expired.onAwait { true }
            }
            if (timedOut) throw SocketTimeoutException("The server sent nothing for ${allowedSilenceMs.get() / 1000} s")
        } finally {
            abandoned.set(true)
            reader.cancel()
            watchdog.get().cancel()
            // A blocking read ignores coroutine cancellation, so the socket is closed here, repeatedly
            // until the reader has ended or is known to be still connecting (and so cannot deliver):
            // whichever moment the cancellation arrived, nothing is delivered after this returns.
            withContext(NonCancellable) {
                while (!reader.isCompleted) {
                    c.disconnect()
                    if (!streaming.get() && connectPending(reader)) break
                    delay(25)
                }
            }
        }
    }

    private suspend fun connectPending(reader: kotlinx.coroutines.Deferred<Unit>): Boolean {
        // Give a connection that is already past connect a moment to be closed and unwind first.
        delay(100)
        return !reader.isCompleted
    }

    override suspend fun unregister() {
        withContext(Dispatchers.IO) {
            val c = open("/api/v1/device/me", "DELETE", readTimeoutMs = 10_000)
            try {
                check(c.responseCode)
            } finally {
                c.disconnect()
            }
        }
    }

    suspend fun creationAccess(): CreationAccess = withContext(Dispatchers.IO) {
        val c = open("/api/v1/device/me", "GET", readTimeoutMs = 15_000)
        try {
            val device = answer(c).optJSONObject("device") ?: throw NotRecapitoException()
            when {
                !device.has("can_create_integrations") -> CreationAccess.Unsupported
                device.getBoolean("can_create_integrations") -> CreationAccess.Allowed
                else -> CreationAccess.NotAllowed
            }
        } finally {
            c.disconnect()
        }
    }

    suspend fun createIntegration(name: String, protocol: SourceProtocol, topic: String): NewIntegration = withContext(Dispatchers.IO) {
        val c = open("/api/v1/device/integrations", "POST", readTimeoutMs = 20_000)
        try {
            c.doOutput = true
            c.setRequestProperty("Content-Type", "application/json; charset=utf-8")
            val req = JSONObject().put("name", name).put("protocol", protocol.id)
            if (protocol.needsTopic) req.put("topic", topic)
            val body = req.toString().toByteArray(Charsets.UTF_8)
            // Without a fixed length the client may send the request again by itself, which would create two.
            c.setFixedLengthStreamingMode(body.size)
            c.outputStream.use { it.write(body) }
            val o = answer(c)
            val i = o.optJSONObject("integration") ?: throw NotRecapitoException()
            NewIntegration(i.getString("name"), protocol, i.optString("topic"), o.getString("credential"), o.optString("webhook_url"))
        } finally {
            c.disconnect()
        }
    }

    /** Also returns when the integration is gone already: that is what was asked for. */
    suspend fun deleteIntegration(id: String): Unit = withContext(Dispatchers.IO) {
        val c = open("/api/v1/device/integrations?id=" + URLEncoder.encode(id, "UTF-8"), "DELETE", readTimeoutMs = 20_000)
        try {
            c.instanceFollowRedirects = false
            val code = c.responseCode
            if (code == 204) return@withContext
            val body = c.errorStream?.bufferedReader(Charsets.UTF_8)?.use { it.readText() }.orEmpty()
            val o = runCatching { JSONObject(body) }.getOrNull()
            when {
                code == 404 && o?.optJSONObject("error")?.optString("code") == "not_found" -> Unit
                code == 405 -> throw ApiException(code, "Your server is older than this feature. Update it to 0.17.0 or later, or delete the integration in the admin page.")
                else -> refuse(code, o)
            }
        } finally {
            c.disconnect()
        }
    }

    /**
     * Writes a kept file of a message to [out]. It fails rather than leave a shorter or another file
     * behind: a proxy's sign-in page answers 200 too.
     */
    suspend fun download(file: Attachment, out: OutputStream) = withContext(Dispatchers.IO) {
        val c = open("/api/v1/attachments/${file.id}", "GET", readTimeoutMs = 30_000)
        try {
            c.setRequestProperty("Accept", "*/*")
            // Android would unpack a compressed answer by itself, and its length would not say whether it is whole.
            c.setRequestProperty("Accept-Encoding", "identity")
            c.instanceFollowRedirects = false
            val code = c.responseCode
            if (code != 200) {
                val body = c.errorStream?.bufferedReader(Charsets.UTF_8)?.use { it.readText() }.orEmpty()
                refuse(code, runCatching { JSONObject(body) }.getOrNull())
            }
            if (c.contentType.orEmpty().startsWith("text/html", ignoreCase = true)) throw NotRecapitoException()
            val buffer = ByteArray(64 * 1024)
            var total = 0L
            c.inputStream.use { input ->
                while (true) {
                    ensureActive()
                    val n = input.read(buffer)
                    if (n < 0) break
                    total += n
                    if (total > file.size) throw NotRecapitoException()
                    out.write(buffer, 0, n)
                }
            }
            if (total < file.size) throw IOException("The file arrived incomplete")
        } finally {
            c.disconnect()
        }
    }

    // Tells Recapito's own refusals from those of a proxy: a proxy's sign-in also answers 401 or 403, or
    // redirects, and must not read as a revoked phone.
    private fun answer(c: HttpURLConnection): JSONObject {
        c.instanceFollowRedirects = false
        val code = c.responseCode
        val ok = code in 200..299
        val body = (if (ok) c.inputStream else c.errorStream)?.bufferedReader(Charsets.UTF_8)?.use { it.readText() }.orEmpty()
        val o = runCatching { JSONObject(body) }.getOrNull()
        if (ok) return o ?: throw NotRecapitoException()
        refuse(code, o)
    }

    private fun refuse(code: Int, o: JSONObject?): Nothing {
        val error = o?.optJSONObject("error")
        val said = error?.optString("code").orEmpty()
        when {
            code == 401 && said == "unauthorized" -> throw UnauthorizedException()
            said == "invalid_request" -> throw ApiException(code, "The server refused the name or the topic. api, hooks, healthz, assets and message cannot be topics.")
            error != null && said.isNotEmpty() -> throw ApiException(code, error.optString("message"))
            code >= 500 -> throw ApiException(code, "The server answered $code. Try again later.")
            else -> throw NotRecapitoException()
        }
    }

    private fun open(path: String, method: String, readTimeoutMs: Int, sse: Boolean = false): HttpURLConnection {
        val c = URL(server + path).openConnection() as HttpURLConnection
        c.requestMethod = method
        c.connectTimeout = 10_000
        c.readTimeout = readTimeoutMs
        c.setRequestProperty("Authorization", "Bearer $deviceToken")
        c.setRequestProperty("Accept", if (sse) "text/event-stream" else "application/json")
        if (sse) c.setRequestProperty("Cache-Control", "no-cache")
        return c
    }

    private fun check(code: Int) {
        if (code == 401 || code == 403) throw UnauthorizedException()
        if (code !in 200..299) throw ApiException(code, "Server answered $code")
    }

    private fun readBody(c: HttpURLConnection): String {
        check(c.responseCode)
        return c.inputStream.bufferedReader(Charsets.UTF_8).use { it.readText() }
    }

    companion object {

        /** Exchanges a one-time pairing token for a device credential. */
        suspend fun pair(server: String, pairingToken: String, deviceName: String): PairResult =
            withContext(Dispatchers.IO) {
                val c = URL("$server/api/v1/devices/pair").openConnection() as HttpURLConnection
                try {
                    c.requestMethod = "POST"
                    c.connectTimeout = 10_000
                    c.readTimeout = 15_000
                    c.doOutput = true
                    c.setRequestProperty("Content-Type", "application/json; charset=utf-8")
                    val req = JSONObject()
                        .put("pairing_token", pairingToken)
                        .put("device_name", deviceName)
                        .put("platform", "android")
                    c.outputStream.use { it.write(req.toString().toByteArray(Charsets.UTF_8)) }
                    val code = c.responseCode
                    if (code == 401 || code == 403 || code == 404) {
                        throw UnauthorizedException()
                    }
                    if (code == 400) throw ApiException(code, "The server refused the device name.")
                    if (code != 201) throw ApiException(code, "Server answered $code")
                    val o = JSONObject(c.inputStream.bufferedReader(Charsets.UTF_8).use { it.readText() })
                    PairResult(
                        deviceId = o.getJSONObject("device").getString("id"),
                        deviceToken = o.getString("device_token"),
                        latestCursor = o.optLong("latest_cursor", 0),
                    )
                } finally {
                    c.disconnect()
                }
            }
    }
}
