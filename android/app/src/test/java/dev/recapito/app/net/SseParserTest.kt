package dev.recapito.app.net

import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test

// Intent: piece 6 stream reading; frame layout is the server's (docs/private-api.md section 5.4).
class SseParserTest {
    private fun parse(vararg lines: String): List<SseEvent> {
        val p = SseParser()
        return lines.mapNotNull { p.feed(it) }
    }

    @Test fun messageFrameCarriesIdEventAndData() {
        val out = parse("id: 43", "event: message", "data: {\"id\":\"msg_1\"}", "")
        assertEquals(listOf(SseEvent("43", "message", "{\"id\":\"msg_1\"}")), out)
    }

    @Test fun frameWithoutIdHasNullId() {
        val out = parse("event: heartbeat", "data: {}", "")
        assertNull(out.single().id)
        assertEquals("heartbeat", out.single().event)
    }

    @Test fun commentsAndDatalessBlocksAreIgnored() {
        assertEquals(emptyList<SseEvent>(), parse(": keepalive", "", "event: ready", ""))
        assertEquals(emptyList<SseEvent>(), parse(": data: hidden", ""))
        assertEquals("real", parse(": data: hidden", "data: real", "").single().data)
    }

    @Test fun eventNameDoesNotLeakIntoNextFrame() {
        val out = parse("event: ready", "data: a", "", "data: b", "")
        assertEquals(listOf("ready", "message"), out.map { it.event })
    }

    @Test fun multipleDataLinesJoinWithNewline() {
        assertEquals("a\nb", parse("data: a", "data: b", "").single().data)
    }
}
