package dev.recapito.app.sync

sealed interface ConnectionState {
    data object Idle : ConnectionState
    data object Connecting : ConnectionState
    data object Connected : ConnectionState
    data class Reconnecting(val attempt: Int, val retryAtMillis: Long, val reason: String) : ConnectionState
    data object Revoked : ConnectionState
}

/** What the UI and the service notification show. [lastContactMillis] is 0 until the server was first reached. */
data class ConnectionStatus(
    val state: ConnectionState = ConnectionState.Idle,
    val lastContactMillis: Long = 0,
    val gapDetected: Boolean = false,
)
