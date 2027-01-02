package dev.recapito.app

import android.content.Context
import androidx.test.core.app.ApplicationProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import dev.recapito.app.data.CredentialVault
import dev.recapito.app.data.Credentials
import dev.recapito.app.data.SqlMessageStore
import dev.recapito.app.model.Attachment
import dev.recapito.app.model.MappedPriority
import dev.recapito.app.model.Message
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Test
import org.junit.runner.RunWith
import java.io.File

private fun msg(cursor: Long, id: String = "msg_$cursor") =
    Message(id, cursor, "int_1", "ntfy", "Kuma", "2026-12-21T08:00:00Z", "t", "x", MappedPriority.HIGH)

// Intent: piece 6 "local store" with dedupe by id, and "Keystore-encrypted credentials", on a real device.
@RunWith(AndroidJUnit4::class)
class StorageInstrumentedTest {
    private val ctx: Context = ApplicationProvider.getApplicationContext()

    @Before @After fun clean() {
        ctx.deleteDatabase("test-messages.db")
        ctx.getSharedPreferences("test-credentials", Context.MODE_PRIVATE).edit().clear().commit()
    }

    @Test fun storeIgnoresRepeatedIdsAndKeepsHighestCursor() {
        val s = SqlMessageStore(ctx, "test-messages.db")
        assertTrue(s.insert(msg(5)))
        assertFalse(s.insert(msg(5)))
        assertTrue(s.insert(msg(3)))
        assertEquals(2, s.count())
        assertEquals(5L, s.cursor())
        s.delete("msg_5")
        assertEquals(listOf("msg_3"), s.recent(10).map { it.id })
    }

    @Test fun deletingASourceLeavesTheOthersAndTheCursor() {
        val s = SqlMessageStore(ctx, "test-messages.db")
        listOf(msg(1), msg(2).copy(integrationId = "int_2"), msg(3)).forEach(s::insert)
        s.deleteSource("int_1")
        assertEquals(listOf("int_2"), s.sources().map { it.integrationId })
        assertEquals(3L, s.cursor())
    }

    @Test fun storePersistsAcrossReopen() {
        val files = listOf(Attachment("door.png", "att_1", "image/png", 9), Attachment("far.png", url = "https://cam.example.com/far.png"))
        SqlMessageStore(ctx, "test-messages.db").also { it.insert(msg(9).copy(attachments = files)); it.setLastContact(123); it.close() }
        val again = SqlMessageStore(ctx, "test-messages.db")
        assertEquals(9L, again.cursor())
        assertEquals(123L, again.lastContact())
        assertEquals(1, again.count())
        assertEquals(files, again.get("msg_9")?.attachments)
    }

    @Test fun tokenIsNotInPlaintextAndRoundTripsThroughKeystore() {
        val v = CredentialVault(ctx, "test-credentials", "recapito_test_alias")
        v.save(Credentials("https://push.example.com", "dev_1", "rcp_dev_SECRETVALUE"))
        val file = File(ctx.applicationInfo.dataDir, "shared_prefs/test-credentials.xml").readText()
        assertFalse(file.contains("SECRETVALUE"))
        assertEquals("rcp_dev_SECRETVALUE", CredentialVault(ctx, "test-credentials", "recapito_test_alias").load()?.deviceToken)
    }

    @Test fun tamperedCiphertextIsRejectedAndForgotten() {
        val v = CredentialVault(ctx, "test-credentials", "recapito_test_alias")
        v.save(Credentials("https://push.example.com", "dev_1", "rcp_dev_SECRETVALUE"))
        val prefs = ctx.getSharedPreferences("test-credentials", Context.MODE_PRIVATE)
        val ct = prefs.getString("token_ct", "")!!
        val flipped = (if (ct[0] == 'A') 'B' else 'A') + ct.substring(1)
        prefs.edit().putString("token_ct", flipped).commit()
        assertNull(v.load())
        assertNull(prefs.getString("token_ct", null))
    }

    @Test fun credentialWhoseKeyIsGoneIsForgottenSoThePhoneCanBePairedAgain() {
        val v = CredentialVault(ctx, "test-credentials", "recapito_test_alias")
        v.save(Credentials("https://push.example.com", "dev_1", "rcp_dev_SECRETVALUE"))
        java.security.KeyStore.getInstance("AndroidKeyStore").apply { load(null); deleteEntry("recapito_test_alias") }
        assertNull(v.load())
        assertFalse(v.hasCredentials())
    }

    @Test fun versionAdvancesOnlyForCommittedChanges() {
        val s = SqlMessageStore(ctx, "test-messages.db")
        val v0 = s.version.value
        s.insert(msg(1)); val v1 = s.version.value
        s.insert(msg(1)); val v2 = s.version.value
        s.delete("msg_1"); val v3 = s.version.value
        assertEquals(listOf(v0 + 1, v0 + 1, v0 + 2), listOf(v1, v2, v3))
    }

    // Review finding pairing-publishes-credential-before-reset: rows, cursor and last contact reset in one step.
    @Test fun resetClearsRowsAndSetsCursorAndContactTogether() {
        val s = SqlMessageStore(ctx, "test-messages.db")
        s.insert(msg(7)); s.insert(msg(8)); s.setLastContact(999)
        val before = s.version.value
        s.reset(42)
        assertEquals(0, s.count())
        assertEquals(42L, s.cursor())
        assertEquals(0L, s.lastContact())
        assertEquals(before + 1, s.version.value)
        val again = SqlMessageStore(ctx, "test-messages.db")
        assertEquals(42L, again.cursor())
        assertEquals(0, again.count())
    }

    // Review finding unusable-vault-leaves-paired-screen: the screen follows presence, and partial records are not credentials.
    @Test fun presenceFollowsSaveClearAndIncompleteRecords() {
        val v = CredentialVault(ctx, "test-credentials", "recapito_test_alias")
        assertFalse(v.present.value)
        v.save(Credentials("https://push.example.com", "dev_1", "rcp_dev_SECRETVALUE"))
        assertTrue(v.present.value)
        ctx.getSharedPreferences("test-credentials", Context.MODE_PRIVATE).edit().remove("token_iv").commit()
        assertNull(v.load())
        assertFalse(v.present.value)
        v.save(Credentials("https://push.example.com", "dev_1", "rcp_dev_SECRETVALUE"))
        assertTrue(v.present.value)
        v.clear()
        assertFalse(v.present.value)
    }

    @Test fun partialRecordFoundAtStartupIsNotPresent() {
        ctx.getSharedPreferences("test-credentials", Context.MODE_PRIVATE).edit()
            .putString("server", "https://push.example.com").putString("device_id", "dev_1").commit()
        assertFalse(CredentialVault(ctx, "test-credentials", "recapito_test_alias").present.value)
    }

    @Test fun keyGoneFlipsPresenceOff() {
        val v = CredentialVault(ctx, "test-credentials", "recapito_test_alias")
        v.save(Credentials("https://push.example.com", "dev_1", "rcp_dev_SECRETVALUE"))
        java.security.KeyStore.getInstance("AndroidKeyStore").apply { load(null); deleteEntry("recapito_test_alias") }
        assertNull(v.load())
        assertFalse(v.present.value)
    }

    // Review finding unpair-durability-order: SharedPreferences changes memory before the disk write, so
    // a failed commit must leave the old credential loadable in this process, and a fresh vault built from
    // what reached the (modelled) disk must find it too. The retry error shown on screen is not covered here.
    @Test fun failedDiskWriteLeavesTheCredentialInPlaceAndRetryableInProcessAndAfterReload() {
        val prefs = FailableMemoryPrefs()
        val v = CredentialVault(prefs, "recapito_test_alias")
        v.save(Credentials("https://push.example.com", "dev_1", "rcp_dev_SECRETVALUE"))
        prefs.failCommits = true
        assertTrue(runCatching { v.clear() }.exceptionOrNull() is java.io.IOException)
        assertTrue(v.present.value)
        assertEquals("rcp_dev_SECRETVALUE", v.load()?.deviceToken)
        assertEquals("rcp_dev_SECRETVALUE", CredentialVault(prefs.reloadedFromDisk(), "recapito_test_alias").load()?.deviceToken)
        prefs.failCommits = false
        v.clear()
        assertFalse(v.present.value)
        assertNull(v.load())
        assertNull(CredentialVault(prefs.reloadedFromDisk(), "recapito_test_alias").load())
    }

    /** Applies each change to its memory map first, as SharedPreferences does; the modelled disk only follows a commit that succeeds. */
    private class FailableMemoryPrefs : android.content.SharedPreferences {
        val map = LinkedHashMap<String, Any?>()
        private val disk = LinkedHashMap<String, Any?>()
        fun reloadedFromDisk() = FailableMemoryPrefs().also { it.map.putAll(disk); it.disk.putAll(disk) }
        var failCommits = false
        override fun getAll(): MutableMap<String, *> = LinkedHashMap(map)
        override fun getString(key: String?, defValue: String?) = map[key] as? String ?: defValue
        override fun getStringSet(key: String?, defValues: MutableSet<String>?) = defValues
        override fun getInt(key: String?, defValue: Int) = defValue
        override fun getLong(key: String?, defValue: Long) = defValue
        override fun getFloat(key: String?, defValue: Float) = defValue
        override fun getBoolean(key: String?, defValue: Boolean) = defValue
        override fun contains(key: String?) = map.containsKey(key)
        override fun registerOnSharedPreferenceChangeListener(l: android.content.SharedPreferences.OnSharedPreferenceChangeListener?) {}
        override fun unregisterOnSharedPreferenceChangeListener(l: android.content.SharedPreferences.OnSharedPreferenceChangeListener?) {}
        override fun edit(): android.content.SharedPreferences.Editor = object : android.content.SharedPreferences.Editor {
            private val puts = LinkedHashMap<String, String>()
            private var clearAll = false
            override fun putString(key: String, value: String?) = apply { puts[key] = value ?: "" }
            override fun clear() = apply { clearAll = true; puts.clear() }
            override fun commit(): Boolean {
                if (clearAll) map.clear()
                map.putAll(puts)
                if (failCommits) return false
                disk.clear(); disk.putAll(map)
                return true
            }
            override fun apply() { commit() }
            override fun putStringSet(key: String, values: MutableSet<String>?) = this
            override fun putInt(key: String, value: Int) = this
            override fun putLong(key: String, value: Long) = this
            override fun putFloat(key: String, value: Float) = this
            override fun putBoolean(key: String, value: Boolean) = this
            override fun remove(key: String) = this
        }
    }
}
