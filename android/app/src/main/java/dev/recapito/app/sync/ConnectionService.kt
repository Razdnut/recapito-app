package dev.recapito.app.sync

import android.app.Service
import android.content.Context
import android.content.Intent
import android.content.pm.ServiceInfo
import android.os.Handler
import android.os.IBinder
import androidx.core.app.ServiceCompat
import androidx.core.content.ContextCompat
import dev.recapito.app.RecapitoApp
import dev.recapito.app.notify.Notifications
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import kotlinx.coroutines.flow.launchIn
import kotlinx.coroutines.flow.onEach

/**
 * Foreground service of type specialUse that keeps the connection running (see
 * [RecapitoApp.startConnection]). dataSync is not used: since Android 15 it is limited to six
 * hours in 24, which would end an always-on connection.
 */
class ConnectionService : Service() {
    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.Main.immediate)
    private var watched: Job? = null
    private var statusWatch: Job? = null
    private val handler by lazy { Handler(mainLooper) }

    override fun onBind(intent: Intent?): IBinder? = null

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        val app = application as RecapitoApp
        ServiceCompat.startForeground(
            this, Notifications.FOREGROUND_ID,
            app.notifications.foregroundNotification(app.status.value),
            ServiceInfo.FOREGROUND_SERVICE_TYPE_SPECIAL_USE,
        )
        if (!app.vault.hasCredentials()) {
            stopForeground(STOP_FOREGROUND_REMOVE)
            stopSelf()
            return START_NOT_STICKY
        }
        val job = app.startConnection()
        if (job == null) {
            // Unpairing is in progress.
            stopForeground(STOP_FOREGROUND_REMOVE)
            stopSelf()
            return START_NOT_STICKY
        }
        if (watched !== job) {
            watched = job
            if (statusWatch == null) statusWatch = app.status.onEach { app.notifications.postConnection(it) }.launchIn(scope)
            job.invokeOnCompletion {
                handler.post {
                    // Only the job this service currently follows may end it; a newer connection
                    // started after this one must keep the service.
                    if (watched === job) {
                        statusWatch?.cancel()
                        stopForeground(STOP_FOREGROUND_REMOVE)
                        stopSelf()
                    }
                }
            }
        }
        return START_STICKY
    }

    override fun onDestroy() {
        scope.cancel()
        super.onDestroy()
    }

    companion object {
        /** False when Android does not allow a foreground service to start from the app's current state. */
        fun start(context: Context): Boolean = try {
            ContextCompat.startForegroundService(context, Intent(context, ConnectionService::class.java))
            true
        } catch (e: IllegalStateException) {
            // ForegroundServiceStartNotAllowedException (API 31+) is an IllegalStateException.
            // The caller runs the connection in the process instead; the journey reads this line.
            android.util.Log.w("Recapito", "foreground service start refused: ${e.javaClass.simpleName}")
            false
        }

        fun stop(context: Context) {
            context.stopService(Intent(context, ConnectionService::class.java))
        }
    }
}
