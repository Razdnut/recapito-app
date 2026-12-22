package dev.recapito.app.notify

import android.content.BroadcastReceiver
import android.content.ClipData
import android.content.ClipboardManager
import android.content.Context
import android.content.Intent
import dev.recapito.app.RecapitoApp

/** The Copy button of a message notification. Not exported: only the app's own intents reach it. */
class CopyReceiver : BroadcastReceiver() {
    override fun onReceive(context: Context, intent: Intent) {
        val id = intent.data?.schemeSpecificPart ?: return
        val app = context.applicationContext as RecapitoApp
        val m = runCatching { app.store.get(id) }.getOrNull() ?: return
        context.getSystemService(ClipboardManager::class.java)
            .setPrimaryClip(ClipData.newPlainText("Recapito message", Notifications.copyText(m)))
    }
}
