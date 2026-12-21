package dev.recapito.app.ui

import dev.recapito.app.BuildConfig
import dev.recapito.app.RecapitoApp
import dev.recapito.app.data.Credentials
import dev.recapito.app.net.ApiException
import dev.recapito.app.net.HttpApi
import dev.recapito.app.net.UnauthorizedException
import dev.recapito.app.net.UrlPolicy
import kotlinx.coroutines.CancellationException
import java.io.IOException

sealed interface PairingState {
    data object Idle : PairingState
    data object Pairing : PairingState
    data class Failed(val message: String) : PairingState
}

sealed interface PairOutcome {
    data object Paired : PairOutcome
    data class Failed(val message: String) : PairOutcome
}

/**
 * Exchanges the pairing token for a device credential. Paired is returned only after the
 * credential is durably stored; on any failure the phone is left unpaired, and a device the
 * server already registered is released again so it does not linger in the admin list.
 */
suspend fun pairDevice(app: RecapitoApp, serverInput: String, pairingToken: String, deviceName: String): PairOutcome {
    val server = try {
        UrlPolicy.normalize(serverInput, allowCleartext = BuildConfig.DEBUG)
    } catch (e: UrlPolicy.Invalid) {
        return PairOutcome.Failed(e.message ?: "The server address is not valid.")
    }
    if (pairingToken.isBlank()) return PairOutcome.Failed("Enter the pairing token.")
    val r = try {
        HttpApi.pair(server, pairingToken.trim(), deviceName.ifBlank { "Android phone" })
    } catch (e: UnauthorizedException) {
        return PairOutcome.Failed("The pairing token is wrong, expired or already used. Create a new one in the admin page.")
    } catch (e: ApiException) {
        return PairOutcome.Failed(e.message ?: "The server refused pairing.")
    } catch (e: IOException) {
        return PairOutcome.Failed("Could not reach the server. Check the address and your connection.")
    } catch (e: CancellationException) {
        throw e
    } catch (e: Exception) {
        return PairOutcome.Failed("The server's answer was not understood. Check that the address is a Recapito server.")
    }
    return try {
        // Local state is initialized first and the credential is published last: the credential is
        // what lets the connection start, and it must find the new pairing's cursor, not the old rows.
        app.store.reset(r.latestCursor)
        app.cleanup.release()
        // Alerts of an earlier pairing (revoked, or its credential unusable) must not outlive it.
        runCatching { app.notifications.cancelMessages() }
        app.vault.save(Credentials(server, r.deviceId, r.deviceToken))
        app.notifications.cancelRevoked()
        PairOutcome.Paired
    } catch (e: CancellationException) {
        throw e
    } catch (e: Exception) {
        runCatching { app.vault.clear() }
        runCatching { HttpApi(server, r.deviceToken).unregister() }
        PairOutcome.Failed("Could not save the pairing on this phone. Try again.")
    }
}
