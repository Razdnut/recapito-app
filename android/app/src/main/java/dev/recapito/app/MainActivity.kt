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
import androidx.compose.foundation.layout.safeDrawingPadding
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.material3.Button
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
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
        setContent {
            MaterialTheme {
                Surface(Modifier.fillMaxSize().semantics { testTagsAsResourceId = true }) {
                    // Targeting SDK 35 draws edge to edge; keep content clear of the system bars and keyboard.
                    Column(Modifier.safeDrawingPadding()) {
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
        Column(Modifier.verticalScroll(rememberScrollState()).padding(24.dp), verticalArrangement = Arrangement.spacedBy(12.dp)) {
            if (app.status.value.state == dev.recapito.app.sync.ConnectionState.Revoked) {
                Text("The server no longer accepts this phone. Pair it again.", color = MaterialTheme.colorScheme.error,
                    modifier = Modifier.testTag("revoked_notice"))
            }
            val cleanupPending by app.cleanupPending.collectAsState()
            if (cleanupPending) {
                Text("This phone is unpaired, but the old messages could not be removed from it.", color = MaterialTheme.colorScheme.error,
                    modifier = Modifier.testTag("cleanup_pending"))
                OutlinedButton(onClick = { app.retryCleanup() }, modifier = Modifier.testTag("cleanup_retry")) { Text("Remove old messages") }
            }
            Text("Pair with your server", style = MaterialTheme.typography.headlineSmall)
            Text("Scan the QR code from the admin page, or enter the server address and the pairing token.")
            OutlinedButton(onClick = { scan.launch(ScanOptions().setPrompt("Scan the pairing QR code").setBeepEnabled(false)) },
                modifier = Modifier.testTag("scan_button")) { Text("Scan QR code") }
            OutlinedTextField(server, { server = it }, label = { Text("Server address") }, singleLine = true,
                modifier = Modifier.fillMaxWidth().testTag("server"))
            OutlinedTextField(token, { app.tokenDraft.value = it }, label = { Text("Pairing token") }, singleLine = true,
                visualTransformation = PasswordVisualTransformation(), modifier = Modifier.fillMaxWidth().testTag("token"))
            OutlinedTextField(name, { name = it }, label = { Text("Device name") }, singleLine = true,
                modifier = Modifier.fillMaxWidth().testTag("device_name"))
            ((pairing as? PairingState.Failed)?.message ?: error)?.let { Text(it, color = MaterialTheme.colorScheme.error, modifier = Modifier.testTag("error")) }
            Button(enabled = !busy, modifier = Modifier.testTag("pair_button"), onClick = {
                error = null
                app.startPairing(server, token, name)
            }) { Text(if (busy) "Pairing…" else "Pair") }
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
        Column(Modifier.padding(24.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
            Text("Recapito", style = MaterialTheme.typography.headlineSmall)
            Text(Notifications.describe(status.state), style = MaterialTheme.typography.titleMedium,
                modifier = Modifier.testTag("connection_state"))
            Text(
                if (status.lastContactMillis == 0L) "Last contact: never" else "Last contact: ${fmt.format(Date(status.lastContactMillis))}",
                modifier = Modifier.testTag("last_contact"),
            )
            if (status.gapDetected) Text("Some older notifications expired before this phone could fetch them.",
                modifier = Modifier.testTag("gap_notice"))
            if (!canPost) {
                Text("Notifications are off, so new messages will not alert you.", color = MaterialTheme.colorScheme.error,
                    modifier = Modifier.testTag("permission_warning"))
                OutlinedButton(onClick = {
                    if (Build.VERSION.SDK_INT >= 33 && shouldShowRequestPermissionRationale(Manifest.permission.POST_NOTIFICATIONS))
                        ask.launch(Manifest.permission.POST_NOTIFICATIONS)
                    else startActivity(Intent(Settings.ACTION_APP_NOTIFICATION_SETTINGS).putExtra(Settings.EXTRA_APP_PACKAGE, packageName))
                }) { Text("Allow notifications") }
            }
            if (status.state == dev.recapito.app.sync.ConnectionState.Revoked) {
                Text("The server no longer accepts this phone. Pair it again.", color = MaterialTheme.colorScheme.error)
            }
            Text("Stored messages: $total", modifier = Modifier.testTag("stored_count"))
            LazyColumn(Modifier.weight(1f).testTag("recent_list")) {
                items(recent, key = { it.id }) { m ->
                    Text("[${m.priority.wireName}] ${m.title.ifBlank { m.sourceName }}: ${m.text}", modifier = Modifier.padding(vertical = 4.dp))
                }
            }
            val unpairFailure by app.unpairFailure.collectAsState()
            unpairFailure?.let { Text(it, color = MaterialTheme.colorScheme.error, modifier = Modifier.testTag("unpair_error")) }
            OutlinedButton(modifier = Modifier.testTag("unpair_button"), onClick = { app.unpair()
            }) { Text(if (status.state == dev.recapito.app.sync.ConnectionState.Revoked) "Pair again" else "Unpair this phone") }
        }
    }
}
