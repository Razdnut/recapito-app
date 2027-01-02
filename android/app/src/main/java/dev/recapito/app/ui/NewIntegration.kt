package dev.recapito.app.ui

import android.content.ClipData
import android.content.ClipboardManager
import android.content.Context
import android.os.PersistableBundle
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ColumnScope
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.testTag
import dev.recapito.app.RecapitoApp
import dev.recapito.app.model.NewIntegration
import dev.recapito.app.model.SourceProtocol
import dev.recapito.app.model.validTopic
import dev.recapito.app.net.ApiException
import dev.recapito.app.net.CreationAccess
import dev.recapito.app.net.NotRecapitoException
import dev.recapito.app.net.UnauthorizedException
import dev.recapito.app.ui.components.*
import dev.recapito.app.ui.theme.ControlShape
import dev.recapito.app.ui.theme.Spacing
import dev.recapito.app.ui.theme.monoStyle
import java.io.IOException
import kotlinx.coroutines.CancellationException

sealed interface CreationState {
    data object Idle : CreationState
    data object Creating : CreationState
    data class Failed(val message: String) : CreationState

    /** Kept until the person says the credential is copied: it cannot be shown again. */
    data class Created(val integration: NewIntegration) : CreationState
}

/** What to tell the person when a request about new integrations fails; [sent] when it may have created one. */
fun creationFailure(e: Exception, sent: Boolean): String = when (e) {
    is UnauthorizedException -> "The server no longer accepts this phone. Pair it again."
    is NotRecapitoException -> "Something in front of the server answered in its place, such as a proxy's sign-in page. " +
        "Let phones through to /api/v1/device/integrations."
    is ApiException -> e.message ?: "The server answered ${e.status}."
    is IOException -> if (sent) "The server did not answer. The integration may exist already: look in the admin page before you try again."
        else "Could not reach the server. Check your connection."
    else -> "This phone could not read its pairing. Try again."
}

private sealed interface Access {
    data object Checking : Access
    data class Known(val value: CreationAccess) : Access
    data class Failed(val message: String) : Access
}

@Composable
fun NewIntegrationScreen(app: RecapitoApp, onBack: () -> Unit) {
    val creation by app.creation.collectAsState()
    var opened by rememberSaveable { mutableStateOf(false) }
    LaunchedEffect(Unit) {
        // An error from an earlier visit says nothing about this one; a rotation keeps it.
        if (!opened) app.dropCreationFailure()
        opened = true
    }
    Column(Modifier.fillMaxSize().imePadding()) {
        InnerTopBar("New integration", onBack)
        when (val s = creation) {
            is CreationState.Created -> CreatedIntegration(s.integration, app.vault.identity()?.serverUrl.orEmpty()) {
                app.finishCreation()
                onBack()
            }
            else -> {
                var retry by remember { mutableIntStateOf(0) }
                var access by remember { mutableStateOf<Access>(Access.Checking) }
                LaunchedEffect(retry) {
                    access = Access.Checking
                    access = try {
                        Access.Known(app.creationAccess())
                    } catch (e: CancellationException) {
                        throw e
                    } catch (e: Exception) {
                        Access.Failed(creationFailure(e, sent = false))
                    }
                }
                when (val a = access) {
                    Access.Checking -> Note("Asking the server…", null)
                    is Access.Failed -> Note(a.message) { retry++ }
                    is Access.Known -> when (a.value) {
                        CreationAccess.Allowed -> IntegrationForm(s, app::dropCreationFailure, app::startCreation)
                        CreationAccess.NotAllowed -> Note("This phone may not create integrations yet. In the admin page, open Phones and " +
                            "tick Can manage for this phone, then check again.") { retry++ }
                        CreationAccess.Unsupported -> Note("Your server is older than this feature. Update it to 0.15.0 or later, then check again.") { retry++ }
                    }
                }
            }
        }
    }
}

@Composable
private fun Note(text: String, onRetry: (() -> Unit)?) {
    Column(Modifier.padding(Spacing.l)) {
        if (onRetry == null) Text(text, style = MaterialTheme.typography.bodyMedium)
        else NoticeBlock(text, NoticeTone.Warn, textModifier = Modifier.testTag("create_notice")) {
            SecondaryButton("Check again", onRetry, Modifier.testTag("create_retry"))
        }
    }
}

@Composable
private fun ColumnScope.IntegrationForm(state: CreationState, onEdit: () -> Unit, onCreate: (String, SourceProtocol, String) -> Unit) {
    var name by rememberSaveable { mutableStateOf("") }
    var protocolId by rememberSaveable { mutableStateOf(SourceProtocol.Ntfy.id) }
    var topic by rememberSaveable { mutableStateOf("") }
    val protocol = SourceProtocol.of(protocolId)
    val busy = state is CreationState.Creating
    val scroll = rememberScrollState()
    val failure = (state as? CreationState.Failed)?.message
    LaunchedEffect(failure) { if (failure != null) scroll.animateScrollTo(scroll.maxValue) }
    Column(Modifier.weight(1f).verticalScroll(scroll).padding(horizontal = Spacing.l).padding(top = Spacing.l, bottom = Spacing.m)) {
        OutlinedTextField(name, { name = it.take(100); onEdit() }, label = { Text("Name") }, placeholder = { Text("Uptime Kuma") }, singleLine = true,
            shape = ControlShape, colors = fieldColors(), modifier = Modifier.fillMaxWidth().testTag("integration_name"))
        SectionTitle("Protocol")
        for (p in SourceProtocol.entries) {
            ChoiceRow(p.label, p.summary, p == protocol, { protocolId = p.id; onEdit() }, Modifier.testTag("protocol_${p.id}"))
            // Under its own choice, where it cannot be missed below the list.
            if (p.needsTopic && p == protocol) OutlinedTextField(topic, { topic = it.trim(); onEdit() }, label = { Text("Topic") }, placeholder = { Text("alerts") },
                singleLine = true, isError = topic.isNotEmpty() && !validTopic(topic),
                supportingText = { Text("Letters, digits, underscore and hyphen, up to 64.") },
                textStyle = monoStyle(14), shape = ControlShape, colors = fieldColors(),
                modifier = Modifier.fillMaxWidth().padding(vertical = Spacing.s).testTag("integration_topic"))
        }
        if (failure != null) Column(Modifier.padding(top = Spacing.m)) {
            NoticeBlock(failure, NoticeTone.Danger, textModifier = Modifier.testTag("create_error"))
        }
    }
    PrimaryButton(if (busy) "Creating…" else "Create integration", { onCreate(name, protocol, topic) },
        Modifier.fillMaxWidth().navigationBarsPadding().padding(horizontal = Spacing.l).padding(top = Spacing.s, bottom = Spacing.m).testTag("create_button"),
        enabled = !busy && name.isNotBlank() && (!protocol.needsTopic || validTopic(topic)))
}

@Composable
private fun ColumnScope.CreatedIntegration(i: NewIntegration, server: String, onDone: () -> Unit) {
    val ctx = LocalContext.current
    Column(Modifier.weight(1f).verticalScroll(rememberScrollState()).padding(horizontal = Spacing.l).padding(bottom = Spacing.m),
        verticalArrangement = Arrangement.spacedBy(Spacing.m)) {
        ScreenTitle(i.name)
        Text("${i.protocol.label} integration created.", style = MaterialTheme.typography.bodyMedium)
        NoticeBlock("Copy this now. It is shown once; if you lose it, rotate the key in the admin page.", NoticeTone.Warn)
        for (s in i.settings(server)) {
            SelectionContainer { LabelValueRow(s.label, s.value, mono = true, modifier = Modifier.testTag("created_${s.label}")) }
            SecondaryButton("Copy ${s.label.replaceFirstChar { it.lowercase() }}".replace("apprise", "Apprise"), { copySecret(ctx, s.label, s.value) }, Modifier.fillMaxWidth())
        }
        Text(i.hint, style = MaterialTheme.typography.bodyMedium, color = MaterialTheme.colorScheme.onSurfaceVariant)
    }
    PrimaryButton("I have copied it", onDone,
        Modifier.fillMaxWidth().navigationBarsPadding().padding(horizontal = Spacing.l).padding(top = Spacing.s, bottom = Spacing.m).testTag("created_done"))
}

/** Marked as sensitive, so that Android 13 and later hide it in the preview of what was copied. */
private fun copySecret(ctx: Context, label: String, value: String) {
    val clip = ClipData.newPlainText("Recapito ${label.lowercase()}", value)
    // The name of ClipDescription.EXTRA_IS_SENSITIVE, which exists from API 33 on.
    clip.description.extras = PersistableBundle().apply { putBoolean("android.content.extra.IS_SENSITIVE", true) }
    ctx.getSystemService(ClipboardManager::class.java).setPrimaryClip(clip)
}
