package dev.recapito.app

import android.content.Context
import android.database.sqlite.SQLiteDatabase
import androidx.test.core.app.ApplicationProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import dev.recapito.app.data.SqlMessageStore
import dev.recapito.app.model.MappedPriority
import dev.recapito.app.model.Message
import dev.recapito.app.model.StyledRange
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Before
import org.junit.Test
import org.junit.runner.RunWith

private fun m(cursor: Long, integration: String, source: String, title: String, text: String = "", tags: List<String> = emptyList()) =
    Message("msg_$cursor", cursor, integration, "ntfy", source, "2026-12-21T08:00:00Z", title, text, MappedPriority.HIGH,
        originalPriority = "ntfy 4", tags = tags, clickUrl = "https://status.example.com/$cursor")

// Intent: SCR-22 piece 8, search and source filters over the phone's own store, on a real SQLite.
@RunWith(AndroidJUnit4::class)
class MessageQueryInstrumentedTest {
    private val ctx: Context = ApplicationProvider.getApplicationContext()
    private val db = "test-query.db"

    @Before @After fun clean() { ctx.deleteDatabase(db) }

    private fun filled() = SqlMessageStore(ctx, db).also {
        it.insert(m(1, "kuma", "Uptime Kuma", "Gitea is down", "Connection refused", listOf("rotating_light")))
        it.insert(m(2, "backup", "Nightly backups", "Backup finished", "2.31 GiB added, 100% done"))
        it.insert(m(3, "kuma", "Uptime Kuma", "Gitea is back", "after 18 s", listOf("white_check_mark")))
        it.insert(m(4, "backup", "Nightly backups", "Prune skipped", "locked_by_other"))
    }

    @Test fun searchMatchesTitleTextSourceAndTagsNewestFirst() {
        val s = filled()
        assertEquals(listOf("msg_3", "msg_1"), s.query("gitea", null, 50).map { it.id })
        assertEquals(listOf("msg_1"), s.query("refused", null, 50).map { it.id })
        assertEquals(listOf("msg_4", "msg_2"), s.query("nightly", null, 50).map { it.id })
        assertEquals(listOf("msg_3"), s.query("white_check", null, 50).map { it.id })
    }

    @Test fun percentAndUnderscoreAreLiteral() {
        val s = filled()
        assertEquals(listOf("msg_2"), s.query("100%", null, 50).map { it.id })
        assertEquals(listOf("msg_4"), s.query("locked_by", null, 50).map { it.id })
        assertEquals(emptyList<String>(), s.query("locked-by", null, 50).map { it.id })
        assertEquals(emptyList<String>(), s.query("%", null, 50).map { it.id }.filter { !it.equals("msg_2") })
    }

    @Test fun sourceFilterCombinesWithSearchAndCounts() {
        val s = filled()
        assertEquals(listOf("msg_3", "msg_1"), s.query("", "kuma", 50).map { it.id })
        assertEquals(listOf("msg_3"), s.query("back", "kuma", 50).map { it.id })
        assertEquals(1, s.countMatching("back", "kuma"))
        assertEquals(4, s.countMatching("", null))
    }

    @Test fun sourcesListMostRecentFirstWithCounts() {
        val sources = filled().sources()
        assertEquals(listOf("backup", "kuma"), sources.map { it.integrationId })
        assertEquals(listOf(2, 2), sources.map { it.count })
        assertEquals("Nightly backups", sources.first().name)
    }

    @Test fun getReturnsDetailFieldsAndNullForUnknown() {
        val s = filled()
        val one = s.get("msg_1")!!
        assertEquals(listOf("rotating_light"), one.tags)
        assertEquals("https://status.example.com/1", one.clickUrl)
        assertEquals("ntfy 4", one.originalPriority)
        assertNull(s.get("nope"))
    }

    @Test fun anOlderDatabaseKeepsItsMessagesWhenUpdated() {
        val path = ctx.getDatabasePath(db)
        path.parentFile?.mkdirs()
        SQLiteDatabase.openOrCreateDatabase(path, null).use { old ->
            old.execSQL("CREATE TABLE messages(id TEXT PRIMARY KEY, cursor INTEGER NOT NULL, integration_id TEXT NOT NULL, protocol TEXT NOT NULL, source_name TEXT NOT NULL, received_at TEXT NOT NULL, title TEXT NOT NULL, text TEXT NOT NULL, priority TEXT NOT NULL)")
            old.execSQL("CREATE TABLE meta(k TEXT PRIMARY KEY, v INTEGER NOT NULL)")
            old.execSQL("INSERT INTO messages VALUES('old1',5,'kuma','ntfy','Uptime Kuma','2026-12-20T08:00:00Z','Old title','Old text','high')")
            old.execSQL("INSERT INTO meta VALUES('cursor',5)")
            old.version = 1
        }
        val s = SqlMessageStore(ctx, db)
        val old = s.get("old1")!!
        assertEquals("Old title", old.title)
        assertEquals(emptyList<String>(), old.tags)
        assertEquals(5L, s.cursor())
        assertEquals(true, s.insert(m(6, "kuma", "Uptime Kuma", "New", tags = listOf("a"))))
        assertEquals(listOf("a"), s.get("msg_6")!!.tags)
    }

    // Version 0.1.0 shipped database version 2.
    @Test fun aVersion2DatabaseKeepsItsDetailsAndGainsNotices() {
        val path = ctx.getDatabasePath(db)
        path.parentFile?.mkdirs()
        SQLiteDatabase.openOrCreateDatabase(path, null).use { old ->
            old.execSQL("CREATE TABLE messages(id TEXT PRIMARY KEY, cursor INTEGER NOT NULL, integration_id TEXT NOT NULL, protocol TEXT NOT NULL, source_name TEXT NOT NULL, received_at TEXT NOT NULL, title TEXT NOT NULL, text TEXT NOT NULL, priority TEXT NOT NULL, original_priority TEXT NOT NULL DEFAULT '', tags TEXT NOT NULL DEFAULT '', click_url TEXT NOT NULL DEFAULT '', icon_url TEXT NOT NULL DEFAULT '')")
            old.execSQL("CREATE TABLE meta(k TEXT PRIMARY KEY, v INTEGER NOT NULL)")
            old.execSQL("INSERT INTO messages VALUES('old2',5,'kuma','ntfy','Uptime Kuma','2026-12-20T08:00:00Z','Old title','Old text','high','ntfy 4','nas','https://status.example.com','')")
            old.version = 2
        }
        val s = SqlMessageStore(ctx, db)
        val old = s.get("old2")!!
        assertEquals(listOf("nas"), old.tags)
        assertEquals("https://status.example.com", old.clickUrl)
        assertEquals(emptyList<String>(), old.notices)
        val notices = listOf("ntfy email was received and not applied", "ntfy call was received and not applied")
        assertEquals(emptyList<StyledRange>(), old.styles)
        val styles = listOf(StyledRange("bold", 0, 2))
        s.insert(m(6, "kuma", "Uptime Kuma", "New").copy(text = "Up now", notices = notices, styles = styles))
        assertEquals(notices, s.get("msg_6")!!.notices)
        assertEquals(styles, s.get("msg_6")!!.styles)
    }

    // Version 0.13.0 shipped database version 4. Its messages were all seen before unread existed.
    @Test fun anUpdateLeavesTheOldMessagesReadAndMarksNewOnes() {
        val path = ctx.getDatabasePath(db)
        path.parentFile?.mkdirs()
        SQLiteDatabase.openOrCreateDatabase(path, null).use { old ->
            old.execSQL("CREATE TABLE messages(id TEXT PRIMARY KEY, cursor INTEGER NOT NULL, integration_id TEXT NOT NULL, protocol TEXT NOT NULL, source_name TEXT NOT NULL, received_at TEXT NOT NULL, title TEXT NOT NULL, text TEXT NOT NULL, priority TEXT NOT NULL, original_priority TEXT NOT NULL DEFAULT '', tags TEXT NOT NULL DEFAULT '', click_url TEXT NOT NULL DEFAULT '', icon_url TEXT NOT NULL DEFAULT '', notices TEXT NOT NULL DEFAULT '', styles TEXT NOT NULL DEFAULT '')")
            old.execSQL("CREATE TABLE meta(k TEXT PRIMARY KEY, v INTEGER NOT NULL)")
            old.execSQL("INSERT INTO messages(id,cursor,integration_id,protocol,source_name,received_at,title,text,priority) VALUES('old4',4,'kuma','ntfy','Uptime Kuma','2026-12-25T08:00:00Z','Old title','Old text','high')")
            old.version = 4
        }
        val s = SqlMessageStore(ctx, db)
        assertEquals("Old title", s.get("old4")!!.title)
        assertEquals(0, s.unreadCount(null))
        s.insert(m(5, "kuma", "Uptime Kuma", "New"))
        assertEquals(listOf("msg_5"), s.query("", null, 50).filter { it.unread }.map { it.id })
    }

    @Test fun readingOneMessageLeavesTheOthersUnreadAcrossARestart() {
        val s = filled()
        val before = s.version.value
        s.markRead(listOf("msg_1"))
        s.markRead(listOf("msg_1", "nope"))
        assertEquals(before + 1, s.version.value)
        s.close()
        val again = SqlMessageStore(ctx, db)
        assertEquals(false, again.get("msg_1")!!.unread)
        assertEquals(3, again.unreadCount(null))
        assertEquals(1, again.unreadCount("kuma"))
    }

    @Test fun markingAllReadKeepsToTheSourceAndToWhatWasOnScreen() {
        val s = filled()
        s.markAllRead("kuma", 1)
        assertEquals(listOf("msg_4", "msg_3", "msg_2"), s.query("", null, 50).filter { it.unread }.map { it.id })
        s.markAllRead(null, 3)
        assertEquals(listOf("msg_4"), s.query("", null, 50).filter { it.unread }.map { it.id })
        // Delivered again by the server: still read.
        s.insert(m(1, "kuma", "Uptime Kuma", "Gitea is down"))
        assertEquals(1, s.unreadCount(null))
    }
}
