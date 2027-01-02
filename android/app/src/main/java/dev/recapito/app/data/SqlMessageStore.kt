package dev.recapito.app.data

import android.content.ContentValues
import android.content.Context
import android.database.sqlite.SQLiteDatabase
import android.database.sqlite.SQLiteOpenHelper
import dev.recapito.app.model.Attachment
import dev.recapito.app.model.MappedPriority
import dev.recapito.app.model.Message
import dev.recapito.app.model.StyledRange
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.update
import org.json.JSONArray

class SqlMessageStore(context: Context, name: String = "messages.db") :
    SQLiteOpenHelper(context, name, null, 6), MessageStore {

    private val changes = MutableStateFlow(0L)
    override val version: StateFlow<Long> = changes

    override fun onCreate(db: SQLiteDatabase) {
        db.execSQL(
            """CREATE TABLE messages(
                id TEXT PRIMARY KEY, cursor INTEGER NOT NULL, integration_id TEXT NOT NULL,
                protocol TEXT NOT NULL, source_name TEXT NOT NULL, received_at TEXT NOT NULL,
                title TEXT NOT NULL, text TEXT NOT NULL, priority TEXT NOT NULL,
                original_priority TEXT NOT NULL DEFAULT '', tags TEXT NOT NULL DEFAULT '',
                click_url TEXT NOT NULL DEFAULT '', icon_url TEXT NOT NULL DEFAULT '',
                notices TEXT NOT NULL DEFAULT '', styles TEXT NOT NULL DEFAULT '',
                unread INTEGER NOT NULL DEFAULT 0, attachments TEXT NOT NULL DEFAULT '')""",
        )
        db.execSQL("CREATE INDEX messages_cursor ON messages(cursor)")
        db.execSQL("CREATE TABLE meta(k TEXT PRIMARY KEY, v INTEGER NOT NULL)")
    }

    // Version 1 rows predate the detail fields, version 2 rows the notices and version 3 rows the
    // styles; they keep empty values rather than being dropped, so an
    // update does not empty the phone's history. Version 4 rows predate the unread mark and count as
    // read, so an update does not light up the whole history. Version 5 rows predate the attachments.
    override fun onUpgrade(db: SQLiteDatabase, oldVersion: Int, newVersion: Int) {
        if (oldVersion < 2) {
            for (column in listOf("original_priority", "tags", "click_url", "icon_url")) {
                db.execSQL("ALTER TABLE messages ADD COLUMN $column TEXT NOT NULL DEFAULT ''")
            }
        }
        if (oldVersion < 3) db.execSQL("ALTER TABLE messages ADD COLUMN notices TEXT NOT NULL DEFAULT ''")
        if (oldVersion < 4) db.execSQL("ALTER TABLE messages ADD COLUMN styles TEXT NOT NULL DEFAULT ''")
        if (oldVersion < 5) db.execSQL("ALTER TABLE messages ADD COLUMN unread INTEGER NOT NULL DEFAULT 0")
        if (oldVersion < 6) db.execSQL("ALTER TABLE messages ADD COLUMN attachments TEXT NOT NULL DEFAULT ''")
    }

    @Synchronized
    override fun insert(m: Message): Boolean {
        val db = writableDatabase
        var fresh: Boolean
        db.beginTransaction()
        try {
            val cv = ContentValues().apply {
                put("id", m.id); put("cursor", m.cursor); put("integration_id", m.integrationId)
                put("protocol", m.protocol); put("source_name", m.sourceName)
                put("received_at", m.receivedAt); put("title", m.title); put("text", m.text)
                put("priority", m.priority.wireName)
                put("original_priority", m.originalPriority); put("tags", m.tags.joinToString(LIST_SEPARATOR))
                put("click_url", m.clickUrl); put("icon_url", m.iconUrl)
                put("notices", m.notices.joinToString(LIST_SEPARATOR)); put("styles", StyledRange.toJson(m.styles))
                put("unread", 1); put("attachments", Attachment.toJson(m.attachments))
            }
            fresh = db.insertWithOnConflict("messages", null, cv, SQLiteDatabase.CONFLICT_IGNORE) != -1L
            if (m.cursor > readMeta(db, CURSOR)) writeMeta(db, CURSOR, m.cursor)
            if (fresh) trim(db)
            db.setTransactionSuccessful()
        } finally {
            db.endTransaction()
        }
        if (fresh) changes.update { it + 1 }
        return fresh
    }

    @Synchronized
    override fun delete(id: String) {
        writableDatabase.delete("messages", "id = ?", arrayOf(id))
        changes.update { it + 1 }
    }

    @Synchronized
    override fun deleteSource(integrationId: String) {
        if (writableDatabase.delete("messages", "integration_id = ?", arrayOf(integrationId)) > 0) changes.update { it + 1 }
    }

    @Synchronized
    override fun clear() {
        writableDatabase.delete("messages", null, null)
        changes.update { it + 1 }
    }

    @Synchronized
    override fun reset(cursor: Long) {
        val db = writableDatabase
        db.beginTransaction()
        try {
            db.delete("messages", null, null)
            writeMeta(db, CURSOR, cursor)
            writeMeta(db, CONTACT, 0)
            db.setTransactionSuccessful()
        } finally {
            db.endTransaction()
        }
        changes.update { it + 1 }
    }

    @Synchronized
    override fun cursor(): Long = readMeta(readableDatabase, CURSOR)

    @Synchronized
    override fun setCursor(value: Long) = writeMeta(writableDatabase, CURSOR, value)

    @Synchronized
    override fun count(): Int =
        readableDatabase.rawQuery("SELECT COUNT(*) FROM messages", null).use { it.moveToFirst(); it.getInt(0) }

    @Synchronized
    override fun recent(limit: Int): List<Message> = query("", null, limit)

    @Synchronized
    override fun query(text: String, integrationId: String?, limit: Int): List<Message> {
        val (where, args) = filter(text, integrationId)
        return readableDatabase.rawQuery(
            "SELECT $COLUMNS FROM messages $where ORDER BY cursor DESC LIMIT ?",
            args + limit.toString(),
        ).use { c -> buildList { while (c.moveToNext()) add(read(c)) } }
    }

    @Synchronized
    override fun countMatching(text: String, integrationId: String?): Int {
        val (where, args) = filter(text, integrationId)
        return readableDatabase.rawQuery("SELECT COUNT(*) FROM messages $where", args)
            .use { it.moveToFirst(); it.getInt(0) }
    }

    @Synchronized
    override fun sources(): List<SourceCount> =
        readableDatabase.rawQuery(
            "SELECT integration_id, source_name, COUNT(*), MAX(cursor) FROM messages " +
                "GROUP BY integration_id ORDER BY MAX(cursor) DESC",
            null,
        ).use { c -> buildList { while (c.moveToNext()) add(SourceCount(c.getString(0), c.getString(1), c.getInt(2))) } }

    @Synchronized
    override fun get(id: String): Message? =
        readableDatabase.rawQuery("SELECT $COLUMNS FROM messages WHERE id = ?", arrayOf(id))
            .use { if (it.moveToFirst()) read(it) else null }

    @Synchronized
    override fun unreadCount(integrationId: String?): Int {
        val (where, args) = filter("", integrationId, "unread = 1")
        return readableDatabase.rawQuery("SELECT COUNT(*) FROM messages $where", args)
            .use { it.moveToFirst(); it.getInt(0) }
    }

    @Synchronized
    override fun markRead(ids: Collection<String>) {
        val db = writableDatabase
        var changed = 0
        db.beginTransaction()
        try {
            for (id in ids) changed += db.update("messages", READ, "id = ? AND unread = 1", arrayOf(id))
            db.setTransactionSuccessful()
        } finally {
            db.endTransaction()
        }
        if (changed > 0) changes.update { it + 1 }
    }

    @Synchronized
    override fun markAllRead(integrationId: String?, upToCursor: Long) {
        val source = if (integrationId == null) "" else " AND integration_id = ?"
        val changed = writableDatabase.update("messages", READ, "unread = 1 AND cursor <= CAST(? AS INTEGER)$source",
            listOfNotNull(upToCursor.toString(), integrationId).toTypedArray())
        if (changed > 0) changes.update { it + 1 }
    }

    private fun filter(text: String, integrationId: String?, vararg fixed: String): Pair<String, Array<String>> {
        val clauses = mutableListOf(*fixed)
        val args = mutableListOf<String>()
        if (integrationId != null) { clauses += "integration_id = ?"; args += integrationId }
        val needle = text.trim()
        if (needle.isNotEmpty()) {
            val like = "%" + needle.replace("\\", "\\\\").replace("%", "\\%").replace("_", "\\_") + "%"
            clauses += "(title LIKE ? ESCAPE '\\' OR text LIKE ? ESCAPE '\\' OR source_name LIKE ? ESCAPE '\\' OR tags LIKE ? ESCAPE '\\')"
            repeat(4) { args += like }
        }
        return (if (clauses.isEmpty()) "" else "WHERE " + clauses.joinToString(" AND ")) to args.toTypedArray()
    }

    private fun read(c: android.database.Cursor) = Message(
        c.getString(0), c.getLong(1), c.getString(2), c.getString(3), c.getString(4),
        c.getString(5), c.getString(6), c.getString(7), MappedPriority.fromWireName(c.getString(8)),
        originalPriority = c.getString(9),
        tags = c.getString(10).split(LIST_SEPARATOR).filter { it.isNotEmpty() },
        clickUrl = c.getString(11), iconUrl = c.getString(12),
        notices = c.getString(13).split(LIST_SEPARATOR).filter { it.isNotEmpty() },
        styles = c.getString(14).let { if (it.isEmpty()) emptyList() else StyledRange.fromJson(JSONArray(it), c.getString(7).length) },
        unread = c.getInt(15) != 0,
        attachments = c.getString(16).let { if (it.isEmpty()) emptyList() else Attachment.fromJson(JSONArray(it)) },
    )

    @Synchronized
    override fun lastContact(): Long = readMeta(readableDatabase, CONTACT)

    @Synchronized
    override fun setLastContact(millis: Long) = writeMeta(writableDatabase, CONTACT, millis)

    // The server already enforces retention; this only keeps a phone that is never opened bounded.
    private fun trim(db: SQLiteDatabase) {
        db.execSQL(
            "DELETE FROM messages WHERE id IN (SELECT id FROM messages ORDER BY cursor DESC LIMIT -1 OFFSET $MAX_ROWS)",
        )
    }

    private fun readMeta(db: SQLiteDatabase, key: String): Long =
        db.rawQuery("SELECT v FROM meta WHERE k = ?", arrayOf(key)).use { if (it.moveToFirst()) it.getLong(0) else 0L }

    private fun writeMeta(db: SQLiteDatabase, key: String, value: Long) {
        db.execSQL("INSERT OR REPLACE INTO meta(k,v) VALUES(?,?)", arrayOf<Any>(key, value))
    }

    companion object {
        private const val CURSOR = "cursor"
        private const val CONTACT = "last_contact"
        const val MAX_ROWS = 5000
        private val READ = ContentValues().apply { put("unread", 0) }
        private const val LIST_SEPARATOR = "\n"
        private const val COLUMNS = "id,cursor,integration_id,protocol,source_name,received_at,title,text,priority," +
            "original_priority,tags,click_url,icon_url,notices,styles,unread,attachments"
    }
}
