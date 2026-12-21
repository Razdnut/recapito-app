package dev.recapito.app.data

import android.content.ContentValues
import android.content.Context
import android.database.sqlite.SQLiteDatabase
import android.database.sqlite.SQLiteOpenHelper
import dev.recapito.app.model.MappedPriority
import dev.recapito.app.model.Message
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.update

class SqlMessageStore(context: Context, name: String = "messages.db") :
    SQLiteOpenHelper(context, name, null, 1), MessageStore {

    private val changes = MutableStateFlow(0L)
    override val version: StateFlow<Long> = changes

    override fun onCreate(db: SQLiteDatabase) {
        db.execSQL(
            """CREATE TABLE messages(
                id TEXT PRIMARY KEY, cursor INTEGER NOT NULL, integration_id TEXT NOT NULL,
                protocol TEXT NOT NULL, source_name TEXT NOT NULL, received_at TEXT NOT NULL,
                title TEXT NOT NULL, text TEXT NOT NULL, priority TEXT NOT NULL)""",
        )
        db.execSQL("CREATE INDEX messages_cursor ON messages(cursor)")
        db.execSQL("CREATE TABLE meta(k TEXT PRIMARY KEY, v INTEGER NOT NULL)")
    }

    override fun onUpgrade(db: SQLiteDatabase, oldVersion: Int, newVersion: Int) = Unit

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
    override fun recent(limit: Int): List<Message> =
        readableDatabase.rawQuery(
            "SELECT id,cursor,integration_id,protocol,source_name,received_at,title,text,priority " +
                "FROM messages ORDER BY cursor DESC LIMIT ?",
            arrayOf(limit.toString()),
        ).use { c ->
            buildList {
                while (c.moveToNext()) {
                    add(
                        Message(
                            c.getString(0), c.getLong(1), c.getString(2), c.getString(3), c.getString(4),
                            c.getString(5), c.getString(6), c.getString(7), MappedPriority.fromWireName(c.getString(8)),
                        ),
                    )
                }
            }
        }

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
    }
}
