package dev.recapito.app.ui

import androidx.compose.runtime.Composable
import androidx.compose.runtime.State
import androidx.compose.runtime.produceState
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext

/** A read of local data: it never shows an empty list for a read that failed. */
sealed interface Read<out T> {
    data object Loading : Read<Nothing>
    data class Ok<T>(val value: T) : Read<T>
    data class Failed(val cause: String) : Read<Nothing>
}

/** Runs [block] off the main thread whenever [key] changes; a thrown error becomes [Read.Failed] with its words. */
@Composable
fun <T> rememberRead(key: Any?, block: () -> T): State<Read<T>> =
    produceState<Read<T>>(Read.Loading, key) {
        value = try {
            Read.Ok(withContext(Dispatchers.IO) { block() })
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            Read.Failed(e.message ?: e.javaClass.simpleName)
        }
    }
