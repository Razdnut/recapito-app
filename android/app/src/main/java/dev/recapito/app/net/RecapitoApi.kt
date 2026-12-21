package dev.recapito.app.net

import dev.recapito.app.model.Message
import java.io.IOException

/** The device credential was rejected: revoked, or never valid. Retrying cannot help. */
class UnauthorizedException : IOException("Device credential rejected")

class ApiException(val status: Int, message: String) : IOException(message)

data class MessagePage(val messages: List<Message>, val nextCursor: Long, val hasMore: Boolean, val gapDetected: Boolean)

data class PairResult(val deviceId: String, val deviceToken: String, val latestCursor: Long)

interface RecapitoApi {
    suspend fun messagesAfter(cursor: Long): MessagePage

    /** Reads the event stream until it ends or fails; returns normally when the server closes it. */
    suspend fun stream(afterCursor: Long, onEvent: suspend (SseEvent) -> Unit)

    suspend fun unregister()
}
