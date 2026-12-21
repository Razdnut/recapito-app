package dev.recapito.app.net

import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.cancelAndJoin
import kotlinx.coroutines.launch
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.withTimeout
import org.junit.Assert.assertEquals
import org.junit.Test
import java.net.ServerSocket
import java.util.concurrent.CopyOnWriteArrayList

// Intent: review finding "stream-outlives-unpair": once the connection is cancelled and joined,
// no frame may still be delivered, because unpairing resets the store right after the join.
class HttpApiStreamTest {
    @Test fun cancelAndJoinEndsABlockedStreamPromptlyAndDeliversNothingAfterwards() = runBlocking {
        val server = ServerSocket(0)
        val serverThread = Thread {
            server.accept().use { s ->
                s.getInputStream().read(ByteArray(2048))
                s.getOutputStream().write("HTTP/1.1 200 OK\r\nContent-Type: text/event-stream\r\n\r\nevent: ready\ndata: {}\n\n".toByteArray())
                s.getOutputStream().flush()
                Thread.sleep(10_000)
                runCatching { s.getOutputStream().write("event: message\ndata: {}\n\n".toByteArray()) }
            }
        }.apply { isDaemon = true; start() }
        val got = CopyOnWriteArrayList<String>()
        val first = CompletableDeferred<Unit>()
        val api = HttpApi("http://127.0.0.1:${server.localPort}", "rcp_dev_x")
        val job = launch(Dispatchers.Default) { api.stream(0) { got += it.event; first.complete(Unit) } }
        withTimeout(5_000) { first.await() }
        val started = System.nanoTime()
        withTimeout(3_000) { job.cancelAndJoin() }
        val tookMs = (System.nanoTime() - started) / 1_000_000
        assert(tookMs < 3_000) { "join took $tookMs ms" }
        assertEquals(listOf("ready"), got.toList())
        server.close()
        serverThread.interrupt()
    }

    // The server accepts the connection and reads the request but never answers, so the client is
    // blocked waiting for response headers. Cancelling must close the socket: the peer sees the end of
    // the connection, which a caller that merely returned early would not cause.
    @Test fun cancelBeforeResponseHeadersReleasesThePendingRequest() = runBlocking {
        val server = ServerSocket(0)
        val accepted = CompletableDeferred<Unit>()
        val released = CompletableDeferred<Boolean>()
        val serverThread = Thread {
            server.accept().use { s ->
                val ins = s.getInputStream()
                ins.read(ByteArray(2048))
                accepted.complete(Unit)
                s.soTimeout = 4_000
                released.complete(runCatching { ins.read() == -1 }.getOrDefault(false))
            }
        }.apply { isDaemon = true; start() }
        val api = HttpApi("http://127.0.0.1:${server.localPort}", "rcp_dev_x")
        val job = launch(Dispatchers.Default) { api.stream(0) { } }
        withTimeout(5_000) { accepted.await() }
        withTimeout(3_000) { job.cancelAndJoin() }
        assertEquals("the server never saw the connection close", true, withTimeout(5_000) { released.await() })
        server.close()
        serverThread.interrupt()
    }

    // Intent: review finding "stream-setup-deadline-can-be-lost". The TCP connect hangs, where disconnect() does nothing, and with no socket read timeout the
    // silence deadline is the only thing that can end a request whose server never sends headers.
    @Test fun silenceDeadlineExpiringWhileTheConnectionIsStillBeingOpenedEndsTheCallWithATimeout() = runBlocking {
        val server = ServerSocket(0, 1)
        val fillers = (1..4).map { java.net.Socket().apply { runCatching { connect(java.net.InetSocketAddress("127.0.0.1", server.localPort), 300) } } }
        val api = HttpApi("http://127.0.0.1:${server.localPort}", "rcp_dev_x", StreamTimeout(fallbackMs = 400, marginMs = 0))
        val failure = withTimeout(4_000) { runCatching { api.stream(0) { } }.exceptionOrNull() }
        assertEquals(java.net.SocketTimeoutException::class.java, failure?.javaClass)
        fillers.forEach { runCatching { it.close() } }
        server.close()
    }

    // The listener's accept queue is full, so the client's TCP connect hangs: cancellation arrives
    // before any connection exists, when a single disconnect() would do nothing.
    @Test fun cancelWhileTheConnectionIsStillBeingOpenedEndsThePendingRequest() = runBlocking {
        val server = ServerSocket(0, 1)
        val fillers = (1..4).map { java.net.Socket().apply { runCatching { connect(java.net.InetSocketAddress("127.0.0.1", server.localPort), 300) } } }
        val api = HttpApi("http://127.0.0.1:${server.localPort}", "rcp_dev_x")
        val job = launch(Dispatchers.Default) { api.stream(0) { } }
        kotlinx.coroutines.delay(500)
        val started = System.nanoTime()
        withTimeout(3_000) { job.cancelAndJoin() }
        val tookMs = (System.nanoTime() - started) / 1_000_000
        assert(tookMs < 3_000) { "join took $tookMs ms" }
        fillers.forEach { runCatching { it.close() } }
        server.close()
    }

    // Two frames arrive in one packet; the first handler is still running when the call is cancelled,
    // so the second, already buffered, must not be delivered after cancellation.
    @Test fun bufferedFrameIsNotDeliveredAfterCancellation() = runBlocking {
        val server = ServerSocket(0)
        val serverThread = Thread {
            server.accept().use { s ->
                s.getInputStream().read(ByteArray(2048))
                s.getOutputStream().write(("HTTP/1.1 200 OK\r\nContent-Type: text/event-stream\r\n\r\n" +
                    "event: ready\ndata: {}\n\nevent: message\ndata: {}\n\n").toByteArray())
                s.getOutputStream().flush()
                Thread.sleep(10_000)
            }
        }.apply { isDaemon = true; start() }
        val got = CopyOnWriteArrayList<String>()
        val inFirst = java.util.concurrent.CountDownLatch(1)
        val release = java.util.concurrent.CountDownLatch(1)
        val api = HttpApi("http://127.0.0.1:${server.localPort}", "rcp_dev_x")
        val job = launch(Dispatchers.Default) {
            api.stream(0) { got += it.event; inFirst.countDown(); release.await() }
        }
        withTimeout(5_000) { while (inFirst.count > 0L) kotlinx.coroutines.delay(10) }
        val cancelling = launch(Dispatchers.Default) { job.cancelAndJoin() }
        kotlinx.coroutines.delay(300)
        release.countDown()
        withTimeout(3_000) { cancelling.join() }
        assertEquals(listOf("ready"), got.toList())
        server.close()
        serverThread.interrupt()
    }

    // Intent (captain's choice on configured-heartbeat-timeout): the silence limit follows the
    // heartbeat the server announces, with a fallback for servers that announce nothing.
    private fun serveStream(frames: String, thenQuietMs: Long, beatEveryMs: Long = 0, beats: Int = 0): ServerSocket {
        val server = ServerSocket(0)
        Thread {
            runCatching {
                server.accept().use { s ->
                    s.getInputStream().read(ByteArray(2048))
                    val out = s.getOutputStream()
                    out.write(("HTTP/1.1 200 OK\r\nContent-Type: text/event-stream\r\n\r\n" + frames).toByteArray()); out.flush()
                    repeat(beats) { Thread.sleep(beatEveryMs); out.write("event: heartbeat\ndata: {}\n\n".toByteArray()); out.flush() }
                    Thread.sleep(thenQuietMs)
                }
            }
        }.apply { isDaemon = true; start() }
        return server
    }

    private fun silenceMs(api: HttpApi): Pair<Long, Throwable?> = runBlocking {
        val started = System.nanoTime()
        val err = runCatching { withTimeout(8_000) { api.stream(0) { } } }.exceptionOrNull()
        (System.nanoTime() - started) / 1_000_000 to err
    }

    @Test fun serverThatAnnouncesNothingGetsTheFallbackLimit() {
        val server = serveStream("event: ready\ndata: {\"type\":\"ready\"}\n\n", 6_000)
        val (ms, err) = silenceMs(HttpApi("http://127.0.0.1:${server.localPort}", "t", StreamTimeout(fallbackMs = 800, marginMs = 200)))
        server.close()
        assert(err is java.net.SocketTimeoutException) { "expected a timeout, got $err" }
        assert(ms in 700..2_500) { "gave up after $ms ms" }
    }

    @Test fun announcedHeartbeatStretchesTheLimitBeyondTheFallback() {
        val server = serveStream("event: ready\ndata: {\"type\":\"ready\",\"heartbeat_seconds\":1}\n\n", 6_000)
        val (ms, err) = silenceMs(HttpApi("http://127.0.0.1:${server.localPort}", "t", StreamTimeout(fallbackMs = 800, marginMs = 200)))
        server.close()
        assert(err is java.net.SocketTimeoutException) { "expected a timeout, got $err" }
        // 2 beats of 1 s plus the 200 ms margin; the 800 ms fallback must not apply any more.
        assert(ms in 2_000..4_500) { "gave up after $ms ms" }
    }

    @Test fun heartbeatsKeepAQuietStreamAlive() {
        val server = serveStream("event: ready\ndata: {\"type\":\"ready\"}\n\n", 100, beatEveryMs = 400, beats = 5)
        val (_, err) = silenceMs(HttpApi("http://127.0.0.1:${server.localPort}", "t", StreamTimeout(fallbackMs = 800, marginMs = 200)))
        server.close()
        assertEquals(null, err)
    }

    @Test fun silenceLimitIsTwoHeartbeatsPlusMarginAndFallsBackWithoutOne() {
        val t = StreamTimeout()
        assertEquals(70_000L, t.forHeartbeat(25))
        assertEquals(140_000L, t.forHeartbeat(60))
        assertEquals(70_000L, t.forHeartbeat(null))
        assertEquals(70_000L, t.forHeartbeat(0))
        // A very long announced interval must not overflow Int arithmetic.
        assertEquals(4_000_000_020_000L, t.forHeartbeat(2_000_000_000))
    }
}
