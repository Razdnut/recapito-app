package dev.recapito.app.data

import android.content.Context
import android.content.SharedPreferences
import android.security.keystore.KeyGenParameterSpec
import android.security.keystore.KeyProperties
import android.util.Base64
import android.security.keystore.KeyPermanentlyInvalidatedException
import java.io.IOException
import java.security.KeyStore
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import javax.crypto.AEADBadTagException
import javax.crypto.BadPaddingException
import javax.crypto.IllegalBlockSizeException
import javax.crypto.Cipher
import javax.crypto.KeyGenerator
import javax.crypto.SecretKey
import javax.crypto.spec.GCMParameterSpec

/** The Keystore could not be used right now; the saved credential is kept and the call can be retried. */
class VaultUnavailableException(cause: Throwable) : Exception("Credential store unavailable", cause)

data class Credentials(val serverUrl: String, val deviceId: String, val deviceToken: String)

/** What the This phone screen may show: no token, so showing it never needs the Keystore. */
data class DeviceIdentity(val serverUrl: String, val deviceId: String)

/**
 * Holds the device credential. The token is encrypted with an AES-GCM key that lives in the
 * Android Keystore and never leaves it, so the preferences file alone reveals nothing. The
 * server address is not secret and is stored in clear.
 */
class CredentialVault internal constructor(private val prefs: SharedPreferences, private val alias: String) {
    constructor(context: Context, prefsName: String = "credentials", alias: String = "recapito_device_credential") :
        this(context.getSharedPreferences(prefsName, Context.MODE_PRIVATE), alias)

    private val presence = MutableStateFlow(complete())

    /** True while a complete credential record is stored; changes when one is saved, cleared or found unusable. */
    val present: StateFlow<Boolean> = presence

    @Synchronized
    fun save(c: Credentials) {
        val cipher = Cipher.getInstance(TRANSFORM)
        cipher.init(Cipher.ENCRYPT_MODE, key())
        val ct = cipher.doFinal(c.deviceToken.toByteArray(Charsets.UTF_8))
        // commit, not apply: pairing reports success only once the credential is on disk.
        commitOrRestore("Could not save the credential") {
            putString("server", c.serverUrl)
            putString("device_id", c.deviceId)
            putString("token_iv", b64(cipher.iv))
            putString("token_ct", b64(ct))
        }
        presence.value = true
    }

    fun hasCredentials(): Boolean = presence.value

    fun identity(): DeviceIdentity? {
        if (!presence.value) return null
        return DeviceIdentity(prefs.getString("server", null) ?: return null, prefs.getString("device_id", null) ?: return null)
    }

    private fun complete() = listOf("server", "device_id", "token_iv", "token_ct").all { prefs.contains(it) }

    /**
     * Returns null when nothing is stored or the stored value is permanently unusable (tampered,
     * or its key is gone); that value is then deleted so the user pairs again. Any other Keystore
     * failure may be temporary, so the credential is kept and [VaultUnavailableException] thrown.
     */
    @Synchronized
    fun load(): Credentials? {
        val server = prefs.getString("server", null)
        val id = prefs.getString("device_id", null)
        val iv = prefs.getString("token_iv", null)
        val ct = prefs.getString("token_ct", null)
        if (server == null || id == null || iv == null || ct == null) {
            // Nothing stored, or a partial record that can never decrypt: make sure no trace is left.
            if (prefs.all.isNotEmpty()) discard() else presence.value = false
            return null
        }
        return try {
            val key = existingKey()
            val cipher = Cipher.getInstance(TRANSFORM)
            cipher.init(Cipher.DECRYPT_MODE, key, GCMParameterSpec(128, Base64.decode(iv, Base64.NO_WRAP)))
            val token = String(cipher.doFinal(Base64.decode(ct, Base64.NO_WRAP)), Charsets.UTF_8)
            Credentials(server, id, token)
        } catch (e: Exception) {
            if (isPermanent(e)) {
                discard()
                null
            } else {
                throw VaultUnavailableException(e)
            }
        }
    }

    // Android wraps many temporary Keystore service errors in UnrecoverableKeyException, so that type
    // alone proves nothing; only a confirmed invalidated key, a missing key or data that fails
    // authentication or decoding counts as permanent.
    private fun isPermanent(e: Throwable): Boolean {
        var t: Throwable? = e
        while (t != null) {
            if (t is MissingKeyException || t is KeyPermanentlyInvalidatedException) return true
            t = t.cause
        }
        return e is AEADBadTagException || e is BadPaddingException || e is IllegalBlockSizeException ||
            e is IllegalArgumentException
    }

    private class MissingKeyException : Exception()

    /** Deletes the credential; throws when the deletion did not reach the disk, so callers can refuse to go on as if unpaired. */
    @Synchronized
    fun clear() {
        commitOrRestore("Could not delete the credential") { clear() }
        presence.value = false
    }

    // SharedPreferences changes its in-memory copy before the disk write, so a failed commit() leaves
    // memory and disk disagreeing: the process would behave as unpaired until it restarts and then find
    // the old credential again. The previous record is put back so both views stay the same and the
    // caller can simply retry.
    private fun commitOrRestore(failure: String, change: SharedPreferences.Editor.() -> Unit) {
        val before = prefs.all.mapNotNull { (k, v) -> (v as? String)?.let { k to it } }
        if (prefs.edit().apply(change).commit()) return
        prefs.edit().clear().apply { before.forEach { (k, v) -> putString(k, v) } }.commit()
        throw IOException(failure)
    }

    // For a credential that can never be used again: the screen must stop offering it even if the
    // file could not be rewritten, and the next pairing overwrites the leftovers.
    private fun discard() {
        try { clear() } catch (e: IOException) { presence.value = false }
    }

    private fun existingKey(): SecretKey {
        val ks = KeyStore.getInstance("AndroidKeyStore").apply { load(null) }
        return (ks.getKey(alias, null) as? SecretKey) ?: throw MissingKeyException()
    }

    private fun key(): SecretKey {
        try {
            return existingKey()
        } catch (e: MissingKeyException) {
            // fall through and create it
        }
        val gen = KeyGenerator.getInstance(KeyProperties.KEY_ALGORITHM_AES, "AndroidKeyStore")
        gen.init(
            KeyGenParameterSpec.Builder(alias, KeyProperties.PURPOSE_ENCRYPT or KeyProperties.PURPOSE_DECRYPT)
                .setBlockModes(KeyProperties.BLOCK_MODE_GCM)
                .setEncryptionPaddings(KeyProperties.ENCRYPTION_PADDING_NONE)
                .setKeySize(256)
                .build(),
        )
        return gen.generateKey()
    }

    private fun b64(b: ByteArray) = Base64.encodeToString(b, Base64.NO_WRAP)

    private companion object {
        const val TRANSFORM = "AES/GCM/NoPadding"
    }
}
