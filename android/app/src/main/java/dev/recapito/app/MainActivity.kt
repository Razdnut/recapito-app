package dev.recapito.app

import android.Manifest
import android.content.Intent
import android.content.pm.PackageManager
import android.net.Uri
import android.os.Build
import android.os.Bundle
import android.provider.Settings
import androidx.activity.ComponentActivity
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.compose.setContent
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.core.view.WindowCompat
import dev.recapito.app.ui.components.*
import dev.recapito.app.ui.theme.*
import java.time.LocalDate
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.ui.Modifier
import androidx.compose.ui.ExperimentalComposeUiApi
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.testTagsAsResourceId
import androidx.compose.ui.text.input.PasswordVisualTransformation
import androidx.compose.ui.unit.dp
import androidx.core.content.ContextCompat
import com.journeyapps.barcodescanner.ScanContract
import com.journeyapps.barcodescanner.ScanOptions
import dev.recapito.app.net.HttpApi
import dev.recapito.app.net.PairingLink
import dev.recapito.app.notify.Notifications
import dev.recapito.app.sync.ConnectionService
import dev.recapito.app.ui.PairingState
import dev.recapito.app.ui.PairOutcome
import dev.recapito.app.ui.pairDevice
import kotlinx.coroutines.launch
import java.text.DateFormat
import java.util.Date

@OptIn(ExperimentalComposeUiApi::class)
class MainActivity : ComponentActivity() {
    private val app get() = application as RecapitoApp
    private var linkServer by mutableStateOf("")
    private var linkError by mutableStateOf<String?>(null)
    // Follows the stored credential, so the screen changes when it is saved, deleted by a
    // revocation or found unusable, not only when the activity is created or resumed.
    private val paired get() = app.vault.present.value
    private var canPost by mutableStateOf(false)

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        handleLink(intent)
        // The top bar is dark in both themes, so the status bar icons stay light.
        WindowCompat.getInsetsController(window, window.decorView).isAppearanceLightStatusBars = false
        setContent {
            RecapitoTheme {
                Surface(Modifier.fillMaxSize().semantics { testTagsAsResourceId = true }, color = MaterialTheme.colorScheme.background) {
                    val isPaired by app.vault.present.collectAsState()
                    androidx.compose.runtime.LaunchedEffect(isPaired) {
                        // A link or scan only prefills the form; once paired its values are spent.
                        if (isPaired) linkServer = ""
                    }
                    if (isPaired) StatusScreen() else PairScreen()
                }
            }
        }
    }

    // Whenever the app is visible, a connection that could not start as a foreground service while
    // the app was in the background (pairing finished then) is moved into one.
    override fun onStart() {
        super.onStart()
        if (paired) app.ensureConnection()
    }

    // The user can change the permission or the app-wide switch in system settings while this
    // activity is in the background, so the state is read again whenever it comes back.
    override fun onResume() {
        super.onResume()
        canPost = app.notifications.canPost()
    }

    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        handleLink(intent)
    }

    // A pairing link only fills the form: it would otherwise let any web page or message
    // connect the phone to a server of its choosing without the user looking at the address.
    private fun handleLink(intent: Intent?) {
        val data = intent?.data ?: return
        if (data.scheme != "recapito") return
        val p = PairingLink.parse(data.toString())
        if (p == null) {
            linkError = "That pairing link is not valid."
        } else {
            linkServer = p.server; app.tokenDraft.value = p.token; linkError = null
        }
        intent.data = null
    }

    @Composable
    private fun PairScreen() {
        // Saveable: the QR scanner runs in a landscape activity, so this activity is recreated when it
        // returns, and plain remember would drop the scanned address. The token is not saved here: it
        // lives in app.tokenDraft, outside Android's saved-state bundle.
        var server by rememberSaveable(linkServer) { mutableStateOf(linkServer) }
        val token by app.tokenDraft.collectAsState()
        var name by rememberSaveable { mutableStateOf(Build.MODEL ?: "Android phone") }
        var error by remember(linkError) { mutableStateOf(linkError) }
        val pairing by app.pairing.collectAsState()
        val busy = pairing is PairingState.Pairing
        val scan = rememberLauncherForActivityResult(ScanContract()) { r ->
            val text = r.contents ?: return@rememberLauncherForActivityResult
            val p = PairingLink.parse(text)
            if (p == null) error = "That QR code is not a Recapito pairing code." else {
                server = p.server; app.tokenDraft.value = p.token; error = null
            }
        }
        val scroll = rememberScrollState()
        val failure = (pairing as? PairingState.Failed)?.message ?: error
        // The error sits under the fields; with the keyboard open it would otherwise be out of sight.
        androidx.compose.runtime.LaunchedEffect(failure) { if (failure != null) scroll.scrollTo(scroll.maxValue) }
        Column(Modifier.fillMaxSize().imePadding()) {
            TopBar()
            Column(Modifier.weight(1f).verticalScroll(scroll).padding(horizontal = Spacing.l).padding(bottom = Spacing.m),
                verticalArrangement = Arrangement.spacedBy(Spacing.m)) {
                if (app.status.value.state == dev.recapito.app.sync.ConnectionState.Revoked) {
                    Spacer(Modifier.height(Spacing.xs))
                    NoticeBlock("The server no longer accepts this phone. Pair it again.", NoticeTone.Danger,
                        textModifier = Modifier.testTag("revoked_notice"))
                }
                val cleanupPending by app.cleanupPending.collectAsState()
                if (cleanupPending) {
                    NoticeBlock("This phone is unpaired, but the old messages could not be removed from it.", NoticeTone.Danger,
                        textModifier = Modifier.testTag("cleanup_pending")) {
                        SecondaryButton("Remove old messages", { app.retryCleanup() }, Modifier.testTag("cleanup_retry"), destructive = true)
                    }
                }
                ScreenTitle("Pair with your server")
                Text("Scan the QR code from the admin page, or enter the server address and the pairing token.",
                    style = MaterialTheme.typography.bodyMedium)
                SecondaryButton("Scan QR code", { scan.launch(ScanOptions().setPrompt("Scan the pairing QR code").setBeepEnabled(false)) },
                    Modifier.testTag("scan_button"))
                OutlinedTextField(server, { server = it }, label = { Text("Server address") }, singleLine = true,
                    textStyle = monoStyle(14), shape = ControlShape, colors = fieldColors(),
                    modifier = Modifier.fillMaxWidth().testTag("server"))
                OutlinedTextField(token, { app.tokenDraft.value = it }, label = { Text("Pairing token") }, singleLine = true,
                    textStyle = monoStyle(14), shape = ControlShape, colors = fieldColors(),
                    visualTransformation = PasswordVisualTransformation(), modifier = Modifier.fillMaxWidth().testTag("token"))
                OutlinedTextField(name, { name = it }, label = { Text("Device name") }, singleLine = true,
                    shape = ControlShape, colors = fieldColors(),
                    modifier = Modifier.fillMaxWidth().testTag("device_name"))
                failure?.let {
                    NoticeBlock(it, NoticeTone.Danger, textModifier = Modifier.testTag("error"))
                }
            }
            // Outside the scrolling form so the one primary action stays above the keyboard.
            PrimaryButton(if (busy) "Pairing…" else "Pair", {
                error = null
                app.startPairing(server, token, name)
            }, Modifier.fillMaxWidth().navigationBarsPadding().padding(horizontal = Spacing.l).padding(top = Spacing.s, bottom = Spacing.m).testTag("pair_button"), enabled = !busy)
        }
    }

    @Composable
    private fun StatusScreen() {
        val status by app.status.collectAsState()
        val scope = rememberCoroutineScope()
        val ask = rememberLauncherForActivityResult(ActivityResultContracts.RequestPermission()) { canPost = app.notifications.canPost() }
        androidx.compose.runtime.LaunchedEffect(Unit) {
            if (Build.VERSION.SDK_INT >= 33 && !app.notifications.canPost()) ask.launch(Manifest.permission.POST_NOTIFICATIONS)
        }
        val version by app.store.version.collectAsState()
        val recent = remember(version) { app.store.recent(20) }
        val total = remember(version) { app.store.count() }
        val fmt = remember { DateFormat.getTimeInstance(DateFormat.MEDIUM) }
        val today = LocalDate.now()
        val byDay = remember(recent) { recent.groupBy { dayOf(it) } }
        val lastContact = if (status.lastContactMillis == 0L) "Last contact: never" else "Last contact: ${fmt.format(Date(status.lastContactMillis))}"
        Column(Modifier.fillMaxSize()) {
            TopBar(connection = {
                ConnectionLine(status.state, Notifications.describe(status.state), lastContact,
                    Modifier.testTag("connection_state"), Modifier.testTag("last_contact"))
            })
            Column(Modifier.weight(1f).padding(horizontal = Spacing.l), verticalArrangement = Arrangement.spacedBy(Spacing.s)) {
                Spacer(Modifier.height(Spacing.xs))
                if (status.gapDetected) NoticeBlock("Some older notifications expired before this phone could fetch them.", NoticeTone.Warn,
                    textModifier = Modifier.testTag("gap_notice"))
                if (!canPost) {
                    NoticeBlock("Notifications are off, so new messages will not alert you.", NoticeTone.Warn,
                        textModifier = Modifier.testTag("permission_warning")) {
                        SecondaryButton("Allow notifications", {
                            if (Build.VERSION.SDK_INT >= 33 && shouldShowRequestPermissionRationale(Manifest.permission.POST_NOTIFICATIONS))
                                ask.launch(Manifest.permission.POST_NOTIFICATIONS)
                            else startActivity(Intent(Settings.ACTION_APP_NOTIFICATION_SETTINGS).putExtra(Settings.EXTRA_APP_PACKAGE, packageName))
                        })
                    }
                }
                if (status.state == dev.recapito.app.sync.ConnectionState.Revoked) {
                    NoticeBlock("The server no longer accepts this phone. Pair it again.", NoticeTone.Danger)
                }
                Text("Stored messages: $total", style = monoStyle(12), color = MaterialTheme.colorScheme.onSurfaceVariant,
                    modifier = Modifier.testTag("stored_count"))
                LazyColumn(Modifier.weight(1f).testTag("recent_list")) {
                    if (recent.isEmpty()) item {
                        Column(Modifier.padding(vertical = Spacing.l), verticalArrangement = Arrangement.spacedBy(Spacing.xs)) {
                            Text("Nothing received yet.", style = MaterialTheme.typography.titleMedium)
                            Text("Open an integration in the admin page and choose Send test message.",
                                style = MaterialTheme.typography.bodyMedium, color = MaterialTheme.colorScheme.onSurfaceVariant)
                        }
                    }
                    byDay.forEach { (day, messages) ->
                        item(key = "day-${day ?: "none"}") { DayHeader(dayLabel(day, today)) }
                        items(messages, key = { it.id }) { m -> MessageRow(m) }
                    }
                }
                val unpairFailure by app.unpairFailure.collectAsState()
                unpairFailure?.let { NoticeBlock(it, NoticeTone.Danger, textModifier = Modifier.testTag("unpair_error")) }
                SecondaryButton(
                    if (status.state == dev.recapito.app.sync.ConnectionState.Revoked) "Pair again" else "Unpair this phone",
                    { app.unpair() },
                    Modifier.fillMaxWidth().navigationBarsPadding().padding(bottom = Spacing.m).testTag("unpair_button"),
                    destructive = true,
                )
            }
        }
    }
}
