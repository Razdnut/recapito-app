package dev.recapito.app.net

import dev.recapito.app.model.SourceProtocol
import dev.recapito.app.ui.creationFailure
import kotlinx.coroutines.runBlocking
import org.json.JSONObject
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test
import java.net.ServerSocket
import java.net.Socket
import java.util.concurrent.ConcurrentHashMap
import kotlin.concurrent.thread

// Intent: a phone creates an integration and gets its one-time credential, and each refusal, including a
// proxy that answers in the server's place, tells the person what to do about it.
class CreateIntegrationTest {
    private val server = ServerSocket(0)
    private val base = "http://127.0.0.1:${server.localPort}"
    private val answers = ConcurrentHashMap<String, String>()
    @Volatile private var got = ""
    @Volatile private var posts = 0

    init {
        thread(isDaemon = true) {
            while (true) {
                val s = runCatching { server.accept() }.getOrNull() ?: return@thread
                runCatching { s.use(::serve) }
            }
        }
    }

    private fun serve(s: Socket) {
        val r = s.getInputStream().bufferedReader()
        val lines = generateSequence { r.readLine()?.ifEmpty { null } }.toList()
        fun header(name: String) = lines.firstOrNull { it.startsWith("$name:", ignoreCase = true) }?.substringAfter(": ").orEmpty()
        val body = CharArray(header("Content-Length").toIntOrNull() ?: 0).also { if (it.isNotEmpty()) r.read(it) }
        val (method, path) = lines.first().split(" ")
        if (method == "POST") posts++
        got = "$method ${header("Authorization")} ${String(body)}"
        answers[path]?.let { s.getOutputStream().write(it.toByteArray()) }
    }

    @After fun stop() = server.close()

    private fun answer(path: String, status: Int, body: String, header: String = "") {
        answers[path] = "HTTP/1.1 $status X\r\n${header}Content-Length: ${body.toByteArray().size}\r\nConnection: close\r\n\r\n$body"
    }

    private fun create(p: SourceProtocol = SourceProtocol.Ntfy) = runBlocking { HttpApi(base, "rcp_dev_x").createIntegration("Kuma", p, "alerts") }

    private fun failure(): Exception = runCatching { create() }.exceptionOrNull() as Exception

    @Test fun sendsTheFormWithTheDeviceTokenAndReturnsTheCredential() {
        answer("/api/v1/device/integrations", 201,
            """{"integration":{"id":"int_1","name":"Kuma","protocol":"ntfy","topic":"alerts"},"credential":"rcp_src_new"}""")
        val i = create()
        assertTrue(got, got.startsWith("POST Bearer rcp_dev_x "))
        val sent = JSONObject(got.substringAfter("rcp_dev_x "))
        assertEquals(listOf("Kuma", "ntfy", "alerts"), listOf("name", "protocol", "topic").map(sent::getString))
        assertEquals(listOf("$base/alerts", "rcp_src_new"), i.settings(base).map { it.value })
        assertFalse("the credential must not reach a log", i.toString().contains("rcp_src_new"))
    }

    @Test fun aTopicLeftFromNtfyIsNotSentForAnotherProtocol() {
        answer("/api/v1/device/integrations", 201,
            """{"integration":{"id":"i","name":"Kuma","protocol":"apprise"},"credential":"rcp_src_a","webhook_url":"https://r.example.com/notify/rcp_src_a"}""")
        val i = create(SourceProtocol.Apprise)
        assertFalse(got, got.contains("alerts"))
        assertEquals(listOf("apprises://r.example.com/rcp_src_a", "https://r.example.com/notify/rcp_src_a"), i.settings(base).map { it.value })
    }

    @Test fun tellsWhetherThisPhoneMayCreate() = runBlocking {
        for ((body, want) in listOf(
            """{"device":{"id":"d","can_create_integrations":true}}""" to CreationAccess.Allowed,
            """{"device":{"id":"d","can_create_integrations":false}}""" to CreationAccess.NotAllowed,
            """{"device":{"id":"d"}}""" to CreationAccess.Unsupported,
        )) {
            answer("/api/v1/device/me", 200, body)
            assertEquals(want, HttpApi(base, "rcp_dev_x").creationAccess())
        }
    }

    @Test fun aRefusalOfTheServerIsShownInItsOwnWords() {
        answer("/api/v1/device/integrations", 403, """{"error":{"code":"not_allowed","message":"This phone is not allowed."}}""")
        assertEquals("This phone is not allowed.", creationFailure(failure(), sent = true))
    }

    @Test fun aRevokedPhoneIsToldApartFromAProxySignIn() {
        // On a read, which comes first in the app: the JVM's client, unlike Android's, hides the body of a 401 to a sent form.
        answer("/api/v1/device/me", 401, """{"error":{"code":"unauthorized","message":"x"}}""")
        assertTrue(runCatching { runBlocking { HttpApi(base, "rcp_dev_x").creationAccess() } }.exceptionOrNull() is UnauthorizedException)
        answer("/api/v1/device/integrations", 401, "<html>Sign in</html>")
        assertTrue(failure() is NotRecapitoException)
        answer("/login", 200, "<html>Sign in</html>")
        answer("/api/v1/device/integrations", 302, "", "Location: $base/login\r\n")
        assertTrue(failure() is NotRecapitoException)
        answer("/api/v1/device/integrations", 200, "<html>Sign in</html>")
        assertTrue(failure() is NotRecapitoException)
    }

    @Test fun deletingEndsWellAlsoWhenTheIntegrationIsGoneAndOtherwiseSaysWhy() {
        val path = "/api/v1/device/integrations?id=int_1"
        fun delete() = runCatching { runBlocking { HttpApi(base, "rcp_dev_x").deleteIntegration("int_1") } }.exceptionOrNull() as Exception?
        answers[path] = "HTTP/1.1 204 No Content\r\nConnection: close\r\n\r\n"
        assertEquals(null, delete())
        assertEquals("DELETE Bearer rcp_dev_x ", got)
        answer(path, 404, """{"error":{"code":"not_found","message":"Not found."}}""")
        assertEquals(null, delete())
        answer(path, 403, """{"error":{"code":"not_allowed","message":"This phone is not allowed."}}""")
        assertEquals("This phone is not allowed.", creationFailure(delete()!!, sent = false))
        answer(path, 405, "Method Not Allowed")
        assertTrue(creationFailure(delete()!!, sent = false).contains("0.17.0"))
        answer(path, 404, "<html>Not here</html>")
        assertTrue(delete() is NotRecapitoException)
        answer(path, 200, "<html>Sign in</html>")
        assertTrue(delete() is NotRecapitoException)
        answers.remove(path)
        assertTrue(creationFailure(delete()!!, sent = false).contains("Could not reach"))
    }

    @Test fun aLostAnswerWarnsThatTheIntegrationMayExist() {
        assertTrue(creationFailure(failure(), sent = true).contains("may exist already"))
        assertEquals("the request must not be repeated on its own", 1, posts)
    }
}
