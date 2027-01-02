package dev.recapito.app

import android.app.Application
import android.graphics.Bitmap
import android.net.Uri
import android.provider.DocumentsContract
import dev.recapito.app.data.AppSettings
import dev.recapito.app.data.CredentialVault
import dev.recapito.app.data.DurableFlag
import dev.recapito.app.data.PendingCleanup
import dev.recapito.app.data.Teardown
import dev.recapito.app.data.MessageStore
import dev.recapito.app.data.SqlMessageStore
import dev.recapito.app.data.Credentials
import dev.recapito.app.data.VaultUnavailableException
import dev.recapito.app.net.Backoff
import dev.recapito.app.net.CreationAccess
import dev.recapito.app.net.HttpApi
import dev.recapito.app.net.UnauthorizedException
import dev.recapito.app.model.Attachment
import dev.recapito.app.model.SourceProtocol
import dev.recapito.app.ui.CannotSaveException
import dev.recapito.app.ui.SaveState
import dev.recapito.app.ui.attachmentFailure
import dev.recapito.app.ui.decodePicture
import dev.recapito.app.ui.CreationState
import dev.recapito.app.ui.creationFailure
import dev.recapito.app.model.groupRepeats
import dev.recapito.app.notify.Notifications
import dev.recapito.app.notify.silentSources
import dev.recapito.app.sync.ConnectionLoop
import dev.recapito.app.sync.ConnectionService
import dev.recapito.app.ui.PairOutcome
import dev.recapito.app.ui.PairingState
import dev.recapito.app.ui.pairDevice
import dev.recapito.app.sync.ConnectionState
import dev.recapito.app.sync.ConnectionStatus
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancelAndJoin
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.isActive
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import java.io.File
import java.io.IOException
import java.time.Instant
import java.time.ZoneId

/** Process-wide holders shared by the activity and the foreground service. */
class RecapitoApp : Application() {
    val vault by lazy { CredentialVault(this) }
    val store: MessageStore by lazy { SqlMessageStore(this) }
    val settings by lazy { AppSettings(this) }
    val notifications by lazy {
        Notifications(this, hideText = { settings.hideNotificationText.value }, muted = { it in settings.mutedSources.value },
            repeats = { m -> groupRepeats(store.query("", m.integrationId, REPEAT_WINDOW)).firstOrNull { it.latest.id == m.id } },
            quiet = { java.time.LocalTime.now().let { settings.quietHours.value.covers(it.hour * 60 + it.minute) } })
    }
    val status = MutableStateFlow(ConnectionStatus())

    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.Default)
    private var connection: Job? = null

    override fun onCreate() {
        super.onCreate()
        notifications.createChannels()
    }

    private var tearingDown = false

    /** The one-time pairing token being typed or scanned; kept in memory only, never in saved instance state. */
    val tokenDraft = MutableStateFlow("")

    /** Result of the pairing exchange, which lives here so that leaving or recreating the screen cannot lose it. */
    val pairing = MutableStateFlow<PairingState>(PairingState.Idle)
    private var pairingJob: Job? = null

    /**
     * Runs the pairing exchange in the process, not in the screen: the server spends the token as soon as
     * it answers, so an answer that arrived while the screen was gone must still be stored. When the
     * phone is paired, the connection starts as a foreground service if Android allows that from the
     * current state, and otherwise runs in the process until the app is next opened.
     */
    @Synchronized
    fun startPairing(serverInput: String, token: String, deviceName: String) {
        if (tearingDown || pairingJob?.isActive == true) return
        pairing.value = PairingState.Pairing
        pairingJob = scope.launch {
            when (val r = pairDevice(this@RecapitoApp, serverInput, token, deviceName)) {
                PairOutcome.Paired -> {
                    status.value = ConnectionStatus()
                    pairing.value = PairingState.Idle
                    tokenDraft.value = ""
                    ensureConnection()
                }
                is PairOutcome.Failed -> pairing.value = PairingState.Failed(r.message)
            }
        }
    }

    /** The integration being created; here, not in the screen, because its credential is answered only once. */
    val creation = MutableStateFlow<CreationState>(CreationState.Idle)
    private var creationJob: Job? = null

    private suspend fun api() = withContext(Dispatchers.IO) { vault.load() }?.let { HttpApi(it.serverUrl, it.deviceToken) } ?: throw UnauthorizedException()

    suspend fun creationAccess(): CreationAccess = api().creationAccess()

    @Synchronized
    fun startCreation(name: String, protocol: SourceProtocol, topic: String) {
        if (tearingDown || creationJob?.isActive == true) return
        creation.value = CreationState.Creating
        creationJob = scope.launch {
            val end = try {
                CreationState.Created(api().createIntegration(name.trim(), protocol, topic))
            } catch (e: CancellationException) {
                throw e
            } catch (e: Exception) {
                CreationState.Failed(creationFailure(e, sent = true))
            }
            synchronized(this@RecapitoApp) { if (isActive) creation.value = end }
        }
    }

    /**
     * Deletes an integration on the server and then here. The screen that asks may go away meanwhile:
     * the event stream reports the deletion too.
     */
    suspend fun deleteIntegration(id: String) {
        api().deleteIntegration(id)
        withContext(Dispatchers.IO) { forgetSource(id) }
    }

    private fun forgetSource(id: String) {
        store.deleteSource(id)
        settings.forgetSource(id)
        runCatching { notifications.dismissSource(id) }
    }

    fun finishCreation() { creation.value = CreationState.Idle }

    fun dropCreationFailure() = creation.update { if (it is CreationState.Failed) CreationState.Idle else it }

    // What was created belongs to the pairing that ends.
    @Synchronized
    private fun forgetCreation() {
        creationJob?.cancel()
        creation.value = CreationState.Idle
    }

    /** How saving each file is going, by its id; here, not in the screen, so that leaving it does not cut a file short. */
    val saves = MutableStateFlow<Map<String, SaveState>>(emptyMap())

    /** Fetches a kept file whole, gives it to [use] and removes it again: only what the person saves stays on the phone. */
    private suspend fun <T> withFile(file: Attachment, use: (File) -> T): T = withContext(Dispatchers.IO) {
        val held = File.createTempFile("attachment", null, cacheDir)
        try {
            held.outputStream().use { api().download(file, it) }
            use(held)
        } finally {
            held.delete()
        }
    }

    suspend fun loadPicture(file: Attachment): Bitmap = withFile(file, ::decodePicture)

    /** Writes [file] to the document the person just created at [to], which is removed again if that fails. */
    fun saveAttachment(file: Attachment, to: Uri) {
        saves.update { it + (file.id to SaveState.Saving) }
        scope.launch(Dispatchers.IO) {
            val end = try {
                withFile(file) { held ->
                    val out = contentResolver.openOutputStream(to, "w") ?: throw CannotSaveException()
                    try {
                        out.use { o -> held.inputStream().use { it.copyTo(o) } }
                    } catch (e: IOException) {
                        throw CannotSaveException()
                    }
                }
                SaveState.Saved
            } catch (e: Exception) {
                runCatching { DocumentsContract.deleteDocument(contentResolver, to) }
                if (e is CancellationException) throw e
                SaveState.Failed(attachmentFailure(e))
            }
            saves.update { it + (file.id to end) }
        }
    }

    /** Starts the foreground service; if Android refuses (app in the background), keeps the connection in the process. */
    fun ensureConnection() {
        if (!ConnectionService.start(this)) startConnection()
    }

    /**
     * Starts the connection unless one is running, and returns its job; returns null while
     * [unpair] runs, because the stored credential must not be usable then. There is exactly one
     * connection job, owned here, so that [unpair] can wait for it to end before it clears the
     * store the connection writes to.
     */
    @Synchronized
    fun startConnection(): Job? {
        if (tearingDown) return null
        connection?.takeIf { it.isActive }?.let { return it }
        return scope.launch { runConnection() }.also { connection = it }
    }

    /** Set when the last unpair could not remove the credential from the phone; cleared by the next attempt. */
    val unpairFailure = MutableStateFlow<String?>(null)

    /** Opening a message reads it, together with the repeats that share its row. */
    fun markRead(id: String) = changeStore {
        val source = store.get(id)?.integrationId ?: return@changeStore
        val row = groupRepeats(store.query("", source, SqlMessageStore.MAX_ROWS)).firstOrNull { g -> g.messages.any { it.id == id } }
        store.markRead(row?.messages.orEmpty().map { it.id })
    }

    fun markAllRead(integrationId: String?, upToCursor: Long) = changeStore { store.markAllRead(integrationId, upToCursor) }

    // A failed write leaves the messages marked unread, which the list shows; there is nothing else to undo.
    private fun changeStore(block: () -> Unit) {
        scope.launch(Dispatchers.IO) { runCatching(block) }
    }

    private val stateFile by lazy { getSharedPreferences("recapito_state", MODE_PRIVATE) }

    /** Old messages may remain after an unpair; recorded on disk so a restart still offers [retryCleanup]. */
    val cleanup by lazy {
        PendingCleanup(
            object : DurableFlag {
                override fun recorded() = stateFile.getBoolean("cleanup_pending", false)
                override fun get() = recorded() && !vault.hasCredentials()
                override fun set(value: Boolean) {
                    if (!stateFile.edit().putBoolean("cleanup_pending", value).commit()) throw IOException("Could not save the cleanup state")
                }
            },
            { store.reset(0) },
            { notifications.cancelMessages() },
        )
    }
    val cleanupPending get() = cleanup.pending

    private val teardown by lazy {
        Teardown(
            cleanup,
            pairingActive = { pairingJob?.isActive == true },
            hasCredentials = { vault.hasCredentials() },
            endConnection = {
                ConnectionService.stop(this)
                val job = synchronized(this) { connection.also { connection = null } }
                job?.cancelAndJoin()
                status.value = ConnectionStatus()
            },
            unregister = {
                val c = runCatching { vault.load() }.getOrNull()
                if (c != null) HttpApi(c.serverUrl, c.deviceToken).unregister()
            },
            clearCredential = { vault.clear() },
        )
    }

    /** Removes the old pairing's local messages after an unpair whose reset failed or was cut short; never touches the credential. */
    fun retryCleanup() {
        synchronized(this) {
            if (tearingDown || pairingJob?.isActive == true || vault.hasCredentials() || !cleanup.pending.value) return
            tearingDown = true
        }
        scope.launch {
            try {
                teardown.retry()
            } finally {
                synchronized(this@RecapitoApp) { tearingDown = false }
            }
        }
    }

    /**
     * Unpairs in the process, not in the screen that asked, so closing the screen cannot leave it half
     * done and a second request while one runs is ignored. [Teardown] fixes the order: the need for
     * cleanup is recorded before anything ends, then the connection, the server's record, the credential
     * and finally the rows.
     */
    fun unpair() {
        synchronized(this) {
            if (tearingDown) return
            tearingDown = true
        }
        unpairFailure.value = null
        forgetCreation()
        scope.launch {
            try {
                // A failed cleanup is not an unpair failure: the credential is gone and the pair screen
                // says the old messages remain and offers another try.
                if (teardown.unpair() == Teardown.Outcome.Failed) {
                    unpairFailure.value = "Could not remove the pairing from this phone. Try again."
                }
            } catch (e: CancellationException) {
                throw e
            } catch (e: Exception) {
                unpairFailure.value = "Could not remove the pairing from this phone. Try again."
            } finally {
                synchronized(this@RecapitoApp) { tearingDown = false }
            }
            if (vault.hasCredentials()) ensureConnection()
        }
    }

    private suspend fun runConnection() {
        val creds = loadCredentials() ?: return
        coroutineScope {
            val watch = launch { watchSilence() }
            ConnectionLoop(HttpApi(creds.serverUrl, creds.deviceToken), store, notifications, status, forgetSource = ::forgetSource).run()
            watch.cancel()
        }
        if (status.value.state == ConnectionState.Revoked) {
            // The server rejected this credential for good; keeping it would make every launch and
            // every boot retry it.
            runCatching { vault.clear() }
            forgetCreation()
            runCatching { notifications.cancelMessages() }
            notifications.postRevoked()
        }
    }

    // Only while connected: a phone that is offline has heard from nobody, which says nothing about
    // the sources. The first look waits, so that the messages missed while away have arrived.
    private suspend fun watchSilence() {
        while (true) {
            delay(SILENCE_CHECK_MILLIS)
            if (!settings.silenceAlerts.value || status.value.state != ConnectionState.Connected) continue
            runCatching {
                silentSources(store.recent(SqlMessageStore.MAX_ROWS), Instant.now(), ZoneId.systemDefault())
                    .filter { settings.claimSilence(it.integrationId, it.lastReceivedAt) }
                    .forEach(notifications::postSilent)
            }
        }
    }

    private companion object {
        const val SILENCE_CHECK_MILLIS = 15 * 60_000L
        const val REPEAT_WINDOW = 200
    }

    // A Keystore error that may pass (for example during boot or right after an update) must not
    // cost the user their pairing, so the credential is kept and loading is retried.
    private suspend fun loadCredentials(): Credentials? {
        val backoff = Backoff()
        while (true) {
            try {
                return vault.load()
            } catch (e: VaultUnavailableException) {
                val wait = backoff.next()
                status.update {
                    it.copy(state = ConnectionState.Reconnecting(backoff.attempts, System.currentTimeMillis() + wait, "Credential store unavailable"))
                }
                delay(wait)
            } catch (e: CancellationException) {
                throw e
            }
        }
    }
}
