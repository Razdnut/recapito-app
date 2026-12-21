package dev.recapito.app.sync

import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import dev.recapito.app.RecapitoApp

/** Restarts the connection after a reboot or an app update, when the device is paired. */
class BootReceiver : BroadcastReceiver() {
    override fun onReceive(context: Context, intent: Intent) {
        if (intent.action != Intent.ACTION_BOOT_COMPLETED && intent.action != Intent.ACTION_MY_PACKAGE_REPLACED) return
        if ((context.applicationContext as RecapitoApp).vault.hasCredentials()) ConnectionService.start(context)
    }
}
