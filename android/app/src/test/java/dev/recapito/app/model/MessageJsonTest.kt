package dev.recapito.app.model

import org.json.JSONArray
import org.json.JSONObject
import org.junit.Assert.assertEquals
import org.junit.Test

// Intent: SCR-22 piece 8, detail view shows tags, the link and the original priority exactly as docs/private-api.md delivers them.
class MessageJsonTest {
    private fun parse(priority: String, metadata: String = "{}") = Message.fromJson(JSONObject(
        """{"id":"m1","cursor":7,"source":{"integration_id":"i1","protocol":"ntfy","name":"Kuma"},"received_at":"2026-12-21T08:00:00Z",
           "title":"Down","text":"x","priority":$priority,"metadata":$metadata}""",
    ))

    @Test fun readsTagsAndLinkFromMetadata() {
        val m = parse("""{"mapped":"urgent"}""", """{"tags":["rotating_light","","nas"],"click_url":"https://status.example.com","icon_url":"https://x.example/i.png"}""")
        assertEquals(listOf("rotating_light", "nas"), m.tags)
        assertEquals("https://status.example.com", m.clickUrl)
        assertEquals("https://x.example/i.png", m.iconUrl)
    }

    @Test fun readsWhatTheServerCouldNotApply() {
        val m = parse("""{"mapped":"low"}""", """{"fallback_notices":["ntfy email was received and not applied","","ntfy call was received and not applied"]}""")
        assertEquals(listOf("ntfy email was received and not applied", "ntfy call was received and not applied"), m.notices)
        assertEquals(emptyList<String>(), parse("""{"mapped":"low"}""").notices)
    }

    @Test fun ntfyAliasIsShownWithItsNumber() =
        assertEquals("ntfy urgent (5)", parse("""{"mapped":"urgent","original":{"scale":"ntfy","value":5,"raw":"urgent"}}""").originalPriority)

    @Test fun numericOriginalIsShownOnce() {
        assertEquals("ntfy 4", parse("""{"mapped":"high","original":{"scale":"ntfy","value":4,"raw":"4"}}""").originalPriority)
        assertEquals("gotify 8", parse("""{"mapped":"high","original":{"scale":"gotify","value":8}}""").originalPriority)
    }

    @Test fun formatsWithoutPriorityShowNoOriginal() {
        assertEquals("", parse("""{"mapped":"default","original":{"scale":"none"}}""").originalPriority)
        assertEquals("", parse("""{"mapped":"default"}""").originalPriority)
    }

    @Test fun missingMetadataGivesEmptyDetail() {
        val m = Message.fromJson(JSONObject("""{"id":"m2","received_at":"2026-12-21T08:00:00Z","title":"t","priority":{"mapped":"low"}}"""))
        assertEquals(emptyList<String>(), m.tags)
        assertEquals("", m.clickUrl)
    }

    @Test fun readsStylesThatFitTheText() {
        val m = Message.fromJson(JSONObject("""{"id":"m3","received_at":"2026-12-21T08:00:00Z","text":"🟢 up now","priority":{"mapped":"low"},"styles":[
            {"style":"bold","start":3,"end":5},{"style":"blink","start":0,"end":2},{"style":"bold","start":6,"end":99},{"style":"bold","start":4,"end":4},{"style":"bold"},7]}"""))
        assertEquals(listOf(StyledRange("bold", 3, 5)), m.styles)
        assertEquals("up", m.text.substring(m.styles[0].start, m.styles[0].end))
        assertEquals(m.styles, StyledRange.fromJson(JSONArray(StyledRange.toJson(m.styles)), m.text.length))
    }

    @Test fun readsFilesAndKeepsThemThroughTheStoredForm() {
        val m = Message.fromJson(JSONObject("""{"id":"m4","received_at":"2026-12-21T08:00:00Z","text":"x","priority":{"mapped":"low"},"attachments":[
            {"id":"att_1","name":"door.png","type":"image/png","size":2048},{"name":"far.png","url":"https://cam.example.com/far.png"},{"name":"nothing"},7]}"""))
        assertEquals(listOf(Attachment("door.png", "att_1", "image/png", 2048), Attachment("far.png", url = "https://cam.example.com/far.png")), m.attachments)
        assertEquals(listOf(true, false), m.attachments.map { it.isImage })
        assertEquals(m.attachments, Attachment.fromJson(JSONArray(Attachment.toJson(m.attachments))))
        assertEquals("", Attachment.toJson(emptyList()))
    }
}
