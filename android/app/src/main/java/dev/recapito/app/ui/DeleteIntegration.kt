package dev.recapito.app.ui

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import dev.recapito.app.RecapitoApp
import dev.recapito.app.data.SourceCount
import dev.recapito.app.ui.components.NoticeBlock
import dev.recapito.app.ui.components.NoticeTone
import dev.recapito.app.ui.theme.ControlShape
import dev.recapito.app.ui.theme.Spacing
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.launch

/** Asks before [source] is deleted on the server; it stays open with the reason when that fails. */
@Composable
fun DeleteIntegrationDialog(app: RecapitoApp, source: SourceCount, onClose: () -> Unit) {
    var busy by remember { mutableStateOf(false) }
    var failure by remember { mutableStateOf<String?>(null) }
    val scope = rememberCoroutineScope()
    AlertDialog(
        onDismissRequest = { if (!busy) onClose() },
        modifier = Modifier.testTag("delete_integration_dialog"),
        shape = ControlShape,
        title = { Text("Delete ${source.name.ifBlank { "this integration" }}?") },
        text = {
            Column(verticalArrangement = Arrangement.spacedBy(Spacing.m)) {
                Text("The integration is deleted on the server, with its messages there and on every phone. " +
                    "Whatever sends to it stops working. This cannot be undone.")
                failure?.let { NoticeBlock(it, NoticeTone.Danger, textModifier = Modifier.testTag("delete_integration_error")) }
            }
        },
        confirmButton = {
            TextButton({
                busy = true
                failure = null
                scope.launch {
                    try {
                        app.deleteIntegration(source.integrationId)
                        onClose()
                    } catch (e: CancellationException) {
                        throw e
                    } catch (e: Exception) {
                        // Trying again is harmless, so a lost answer needs no warning.
                        failure = creationFailure(e, sent = false)
                        busy = false
                    }
                }
            }, Modifier.testTag("delete_integration_confirm"), enabled = !busy,
                colors = ButtonDefaults.textButtonColors(contentColor = MaterialTheme.colorScheme.error),
            ) { Text(if (busy) "Deleting…" else "Delete") }
        },
        dismissButton = { TextButton(onClose, Modifier.testTag("delete_integration_cancel"), enabled = !busy) { Text("Cancel") } },
    )
}
