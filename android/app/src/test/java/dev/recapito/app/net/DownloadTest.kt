package dev.recapito.app.net

import dev.recapito.app.model.Attachment
import dev.recapito.app.ui.attachmentFailure
import dev.recapito.app.ui.sampleFor
import kotlinx.coroutines.runBlocking
import org.junit.After
import org.junit.Assert.assertArrayEquals
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test
import java.io.ByteArrayOutputStream
import java.net.ServerSocket
import kotlin.concurrent.thread

// Intent: a file arrives whole and as the server sent it, or the person is told why not; a proxy's page never passes for it.
class DownloadTest {
    private val server = ServerSocket(0)
    private val content = ByteArray(200_000) { (it * 31).toByte() }
    private val file = Attachment("a.bin", "att_1", "application/octet-stream", content.size.toLong())
    @Volatile private var answer = ByteArray(0)
    @Volatile private var got = emptyList<String>()

    init {
        thread(isDaemon = true) {
            while (true) {
                val s = runCatching { server.accept() }.getOrNull() ?: return@thread
                runCatching {
                    s.use {
                        val r = it.getInputStream().bufferedReader()
                        got = generateSequence { r.readLine()?.ifEmpty { null } }.toList()
                        it.getOutputStream().write(answer)
                    }
                }
            }
        }
    }

    @After fun stop() = server.close()

    private fun answer(status: Int, type: String, body: ByteArray, length: Int? = body.size, header: String = "") {
        val size = if (length == null) "" else "Content-Length: $length\r\n"
        answer = "HTTP/1.1 $status X\r\n${header}Content-Type: $type\r\n${size}Connection: close\r\n\r\n".toByteArray() + body
    }

    private fun download(): ByteArray = ByteArrayOutputStream().also { out ->
        runBlocking { HttpApi("http://127.0.0.1:${server.localPort}", "rcp_dev_x").download(file, out) }
    }.toByteArray()

    private fun failure() = attachmentFailure(runCatching { download() }.exceptionOrNull() as Exception)

    @Test fun theFileArrivesByteForByte() {
        answer(200, "application/octet-stream", content)
        assertArrayEquals(content, download())
        assertTrue(got.toString(), got.first().startsWith("GET /api/v1/attachments/att_1 ") && "Authorization: Bearer rcp_dev_x" in got)
    }

    @Test fun aFileCutShortIsAFailure() {
        answer(200, "application/octet-stream", content.copyOf(100_000), length = null)
        assertTrue(failure(), failure().contains("did not arrive"))
    }

    @Test fun aProxyPageIsNotTheFile() {
        val page = "<html>Sign in</html>".toByteArray()
        answer(200, "text/html; charset=utf-8", page)
        assertTrue(failure(), failure().contains("/api/v1/attachments/*"))
        answer(302, "text/html", page, header = "Location: http://127.0.0.1:${server.localPort}/login\r\n")
        assertTrue(failure(), failure().contains("/api/v1/attachments/*"))
        answer(404, "text/html", page)
        assertTrue(failure(), failure().contains("/api/v1/attachments/*"))
    }

    @Test fun aFileDeletedOnTheServerSaysSo() {
        answer(404, "application/json", """{"error":{"code":"not_found","message":"Not found."}}""".toByteArray())
        assertEquals("The server no longer keeps this file.", failure())
    }

    @Test fun hugeImagesAreReducedBeforeTheyAreHeld() =
        assertEquals(listOf(1, 1, 2, 16), listOf(sampleFor(100, 50), sampleFor(2048, 2048), sampleFor(2049, 10), sampleFor(30_000, 30_000)))
}
