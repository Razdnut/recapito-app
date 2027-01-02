package dev.recapito.app.ui

import android.Manifest
import android.content.ClipData
import android.content.ClipboardManager
import android.content.Context
import android.content.Intent
import android.net.Uri
import dev.recapito.app.model.groupRepeats
import android.os.Build
import android.provider.Settings
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.MaterialTheme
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
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import dev.recapito.app.BuildConfig
import dev.recapito.app.RecapitoApp
import dev.recapito.app.data.SourceCount
import dev.recapito.app.diagnostics.BatteryDiagnosis
import dev.recapito.app.diagnostics.Fix
import dev.recapito.app.diagnostics.Severity
import dev.recapito.app.model.MappedPriority
import dev.recapito.app.model.Message
import dev.recapito.app.net.LinkPolicy
import dev.recapito.app.notify.Notifications
import dev.recapito.app.sync.ConnectionState
import dev.recapito.app.ui.components.*
import dev.recapito.app.ui.theme.Look
import dev.recapito.app.ui.theme.Recapito
import dev.recapito.app.ui.theme.Spacing
import dev.recapito.app.ui.theme.monoStyle
import java.text.DateFormat
import java.time.format.DateTimeFormatter
import java.util.Date

/** Newest stored messages are read at once; the store keeps at most this many. */
private const val ListLimit = 5000

@Composable
private fun ReadFailed(cause: String, onRetry: () -> Unit, tag: String) {
    Column(Modifier.padding(vertical = Spacing.l), verticalArrangement = Arrangement.spacedBy(Spacing.s)) {
        NoticeBlock("Could not read the stored messages: $cause", NoticeTone.Danger, Modifier.testTag("$tag-error"))
        SecondaryButton("Try again", onRetry, Modifier.testTag("$tag-retry"))
    }
}

@Composable
private fun connectionLine(app: RecapitoApp): @Composable () -> Unit = {
    val status by app.status.collectAsState()
    val fmt = remember { DateFormat.getTimeInstance(DateFormat.MEDIUM) }
    val last = if (status.lastContactMillis == 0L) "Last contact: never" else "Last contact: ${fmt.format(Date(status.lastContactMillis))}"
    ConnectionLine(status.state, Notifications.describe(status.state), last, Modifier.testTag("connection_state"), Modifier.testTag("last_contact"))
}

/** The warnings the old status screen showed above the list; they stay on the main screen. */
@Composable
private fun StatusNotices(app: RecapitoApp, canPost: Boolean, onAllow: () -> Unit) {
    val status by app.status.collectAsState()
    if (status.gapDetected) NoticeBlock("Some older notifications expired before this phone could fetch them.", NoticeTone.Warn,
        textModifier = Modifier.testTag("gap_notice"))
    if (!canPost) {
        NoticeBlock("Notifications are off, so new messages will not alert you.", NoticeTone.Warn,
            textModifier = Modifier.testTag("permission_warning")) {
            SecondaryButton("Allow notifications", onAllow)
        }
    }
    if (status.state == ConnectionState.Revoked) {
        NoticeBlock("The server no longer accepts this phone. Pair it again.", NoticeTone.Danger)
    }
}

@Composable
fun MessagesScreen(app: RecapitoApp, canPost: Boolean, onAllow: () -> Unit, onSearch: () -> Unit, onPhone: () -> Unit, onNew: () -> Unit, onOpen: (String) -> Unit) {
    val version by app.store.version.collectAsState()
    var selected by rememberSaveable { mutableStateOf<String?>(null) }
    var deleting by rememberSaveable { mutableStateOf<String?>(null) }
    var retry by rememberSaveable { mutableIntStateOf(0) }
    val sources by rememberRead(version to retry) { app.store.sources() }
    val known = (sources as? Read.Ok)?.value.orEmpty()
    // A source whose messages are all gone has no tab any more; the list then falls back to all.
    val current = known.firstOrNull { it.integrationId == selected }?.integrationId
    val list by rememberRead(Triple(version, current, retry)) { Triple(app.store.query("", current, ListLimit), app.store.count(), app.store.unreadCount(current)) }
    val c = Recapito.colors
    known.firstOrNull { it.integrationId == deleting }?.let { DeleteIntegrationDialog(app, it) { deleting = null } }
    Column(Modifier.fillMaxSize()) {
        TopBar(actions = {
            IconAction(Glyph.Add, "New integration", onNew, c.headText, Modifier.testTag("new_integration_button"))
            IconAction(Glyph.Search, "Search messages", onSearch, c.headText, Modifier.testTag("search_button"))
            IconAction(Glyph.Phone, "This phone", onPhone, c.headText, Modifier.testTag("phone_button"))
        }, connection = connectionLine(app))
        Column(Modifier.weight(1f).padding(horizontal = Spacing.l), verticalArrangement = Arrangement.spacedBy(Spacing.s)) {
            Spacer(Modifier.height(Spacing.xs))
            StatusNotices(app, canPost, onAllow)
            if (known.size > 1) {
                val names = listOf("All") + known.map { it.name.ifBlank { "Unnamed source" } }
                val index = known.indexOfFirst { it.integrationId == current } + 1
                // Tabs bleed to the screen edge, so they sit outside the 16 dp margin.
                Column(Modifier.padding(horizontal = 0.dp)) {
                    SourceTabs(names, index, { i -> selected = if (i == 0) null else known[i - 1].integrationId }) { Modifier.testTag("source_tab_$it") }
                }
            }
            when (val r = list) {
                Read.Loading -> Unit
                is Read.Failed -> ReadFailed(r.cause, { retry++ }, "list")
                is Read.Ok -> {
                    val (messages, total, unread) = r.value
                    val today = remember(messages) { java.time.LocalDate.now() }
                    val byDay = remember(messages) { groupRepeats(messages).groupBy { dayOf(it.latest) } }
                    ListSummary(total, unread, { app.markAllRead(current, messages.first().cursor) },
                        onDelete = if (known.any { it.integrationId == current && it.isIntegration }) ({ deleting = current }) else null)
                    LazyColumn(Modifier.weight(1f).testTag("recent_list")) {
                        if (messages.isEmpty()) item {
                            Column(Modifier.padding(vertical = Spacing.l), verticalArrangement = Arrangement.spacedBy(Spacing.xs)) {
                                Text("Nothing received yet.", style = MaterialTheme.typography.titleMedium)
                                Text("Open an integration in the admin page and choose Send test message.",
                                    style = MaterialTheme.typography.bodyMedium, color = MaterialTheme.colorScheme.onSurfaceVariant)
                            }
                        }
                        byDay.forEach { (day, group) ->
                            item(key = "day-${day ?: "none"}") { DayHeader(dayLabel(day, today)) }
                            items(group, key = { it.latest.id }) { r -> MessageRow(r.latest, count = r.count, unread = r.unread, onClick = { onOpen(r.latest.id) }) }
                        }
                    }
                }
            }
        }
    }
}

/** The counts above the list, the button that marks it all as read while something is unread, and the one that deletes the integration in view. */
@Composable
private fun ListSummary(total: Int, unread: Int, onMarkAll: () -> Unit, onDelete: (() -> Unit)?) {
    Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(Spacing.m)) {
        Column(Modifier.weight(1f)) {
            Text("Stored messages: $total", style = monoStyle(12), color = MaterialTheme.colorScheme.onSurfaceVariant,
                modifier = Modifier.testTag("stored_count"))
            if (unread > 0) Text("Unread: $unread", style = monoStyle(12, FontWeight.Bold), color = MaterialTheme.colorScheme.onSurface,
                modifier = Modifier.testTag("unread_count"))
        }
        if (unread > 0) SecondaryButton("Mark all as read", onMarkAll, Modifier.testTag("mark_all_read"))
        if (onDelete != null) IconAction(Glyph.Delete, "Delete this integration", onDelete, MaterialTheme.colorScheme.error, Modifier.testTag("delete_integration"))
    }
}

@Composable
fun SearchScreen(app: RecapitoApp, onBack: () -> Unit, onOpen: (String) -> Unit) {
    var query by rememberSaveable { mutableStateOf("") }
    var retry by rememberSaveable { mutableIntStateOf(0) }
    val version by app.store.version.collectAsState()
    val needle = query.trim()
    val result by rememberRead(Triple(version, needle, retry)) {
        if (needle.isEmpty()) null else Triple(app.store.query(needle, null, ListLimit), app.store.countMatching(needle, null), app.store.count())
    }
    Column(Modifier.fillMaxSize()) {
        SearchTopBar(query, { query = it }, onBack, Modifier.testTag("search_field"))
        Column(Modifier.weight(1f).padding(horizontal = Spacing.l)) {
            when (val r = result) {
                Read.Loading -> Unit
                is Read.Failed -> ReadFailed(r.cause, { retry++ }, "search")
                is Read.Ok -> {
                    val v = r.value
                    if (v == null) {
                        Text("Type to search titles, text, source names and tags of the messages on this phone.",
                            style = MaterialTheme.typography.bodyMedium, color = MaterialTheme.colorScheme.onSurfaceVariant,
                            modifier = Modifier.padding(top = Spacing.l).testTag("search_hint"))
                    } else {
                        val (hits, matching, stored) = v
                        Text("$matching of $stored stored messages match", style = monoStyle(12),
                            color = MaterialTheme.colorScheme.onSurfaceVariant,
                            modifier = Modifier.padding(vertical = Spacing.m).testTag("search_count"))
                        LazyColumn(Modifier.weight(1f).testTag("search_results")) {
                            if (hits.isEmpty()) item {
                                Text("No message on this phone matches \"$needle\".", style = MaterialTheme.typography.titleMedium,
                                    modifier = Modifier.padding(vertical = Spacing.l).testTag("search_empty"))
                            }
                            items(hits, key = { it.id }) { m -> MessageRow(m, highlight = needle, onClick = { onOpen(m.id) }) }
                        }
                    }
                }
            }
        }
    }
}

private val fullTime = DateTimeFormatter.ofPattern("EEEE d MMMM yyyy, HH:mm:ss")

fun formatProtocol(p: String) = when (p) {
    "ntfy" -> "ntfy"
    "gotify" -> "Gotify"
    "discord" -> "Discord format"
    "slack" -> "Slack format"
    "webhook" -> "Webhook"
    "apprise" -> "Apprise"
    "telegram" -> "Telegram"
    "recapito" -> "Recapito"
    "" -> "Unknown"
    else -> p
}

private fun priorityLine(m: Message): String {
    val word = m.priority.wireName.replaceFirstChar { it.uppercase() }
    return if (m.originalPriority.isBlank()) word else "$word (sent as ${m.originalPriority})"
}

@Composable
fun DetailScreen(app: RecapitoApp, id: String, onBack: () -> Unit) {
    val ctx = LocalContext.current
    var retry by rememberSaveable { mutableIntStateOf(0) }
    val read by rememberRead(id to retry) { app.store.get(id) }
    Column(Modifier.fillMaxSize()) {
        InnerTopBar("Message", onBack)
        Column(Modifier.weight(1f).verticalScroll(rememberScrollState()).padding(horizontal = Spacing.l).padding(bottom = Spacing.l),
            verticalArrangement = Arrangement.spacedBy(Spacing.s)) {
            when (val r = read) {
                Read.Loading -> Unit
                is Read.Failed -> ReadFailed(r.cause, { retry++ }, "detail")
                is Read.Ok -> {
                    val m = r.value
                    if (m == null) {
                        ScreenTitle("Message not found")
                        Text("This message is no longer stored on this phone.", style = MaterialTheme.typography.bodyMedium,
                            modifier = Modifier.testTag("detail_missing"))
                    } else MessageDetail(app, ctx, m, onBack)
                }
            }
        }
    }
}

@Composable
private fun MessageDetail(app: RecapitoApp, ctx: Context, m: Message, onBack: () -> Unit) {
    ScreenTitle(m.title.ifBlank { m.sourceName.ifBlank { "Message" } })
    // Text is plain with fixed styles from the server: sender content is never interpreted as markup or as links.
    if (m.text.isNotBlank()) SelectionContainer {
        Text(highlighted(m.text, "", Color.Transparent, m.styles), style = MaterialTheme.typography.bodyLarge, modifier = Modifier.padding(top = Spacing.s).testTag("detail_text"))
    }
    if (m.attachments.isNotEmpty()) Attachments(app, ctx, m.attachments)
    Spacer(Modifier.height(Spacing.s))
    Column(Modifier.fillMaxWidth().testTag("detail_fields")) {
        androidx.compose.material3.HorizontalDivider(color = MaterialTheme.colorScheme.outline, thickness = 1.dp)
        val at = parse(m.receivedAt)?.format(fullTime) ?: m.receivedAt.ifBlank { "Unknown" }
        LabelValueRow("Received", at, mono = true)
        LabelValueRow("Source", m.sourceName.ifBlank { "Unnamed source" })
        LabelValueRow("Format", formatProtocol(m.protocol))
        LabelValueRow("Priority", priorityLine(m))
        if (m.tags.isNotEmpty()) LabelValueRow("Tags", m.tags.joinToString(", "), mono = true)
        if (m.clickUrl.isNotBlank()) {
            SelectionContainer { LabelValueRow("Link", m.clickUrl, mono = true, modifier = Modifier.testTag("detail_link")) }
        }
        if (m.iconUrl.isNotBlank()) {
            SelectionContainer { LabelValueRow("Image address", m.iconUrl + "\nNot loaded: remote images are never fetched.", mono = true) }
        }
        if (m.notices.isNotEmpty()) {
            SelectionContainer { LabelValueRow("Not applied", m.notices.joinToString("\n"), modifier = Modifier.testTag("detail_notices")) }
        }
    }
    if (m.clickUrl.isNotBlank()) {
        if (LinkPolicy.openable(m.clickUrl)) {
            PrimaryButton("Open link", {
                runCatching { ctx.startActivity(Intent(Intent.ACTION_VIEW, Uri.parse(m.clickUrl.trim())).addCategory(Intent.CATEGORY_BROWSABLE)) }
            }, Modifier.fillMaxWidth().testTag("open_link"))
        } else {
            Text("This address is not a web link, so it cannot be opened from here.", style = MaterialTheme.typography.bodySmall,
                color = MaterialTheme.colorScheme.onSurfaceVariant, modifier = Modifier.testTag("link_blocked"))
        }
    }
    SecondaryButton("Copy text", {
        val cm = ctx.getSystemService(ClipboardManager::class.java)
        cm.setPrimaryClip(ClipData.newPlainText("Recapito message", Notifications.copyText(m)))
    }, Modifier.fillMaxWidth().testTag("copy_text"))
    SecondaryButton("Delete from this phone", { app.store.delete(m.id); onBack() }, Modifier.fillMaxWidth().testTag("delete_message"), destructive = true)
}

@Composable
fun PhoneScreen(app: RecapitoApp, canPost: Boolean, onBack: () -> Unit, openNotificationSettings: () -> Unit) {
    val ctx = LocalContext.current
    val status by app.status.collectAsState()
    val version by app.store.version.collectAsState()
    val hide by app.settings.hideNotificationText.collectAsState()
    val unpairFailure by app.unpairFailure.collectAsState()
    val look by app.settings.look.collectAsState()
    val snow by app.settings.snow.collectAsState()
    val muted by app.settings.mutedSources.collectAsState()
    val quiet by app.settings.quietHours.collectAsState()
    val silenceAlerts by app.settings.silenceAlerts.collectAsState()
    val sources by rememberRead(version) { app.store.sources() }
    val identity = remember(status.state) { app.vault.identity() }
    val stored by rememberRead(version) { app.store.count() }
    var confirmClear by rememberSaveable { mutableStateOf(false) }
    var deleting by rememberSaveable { mutableStateOf<String?>(null) }
    // Battery state changes in system settings while this screen is behind them, so it is read again on return.
    var tick by remember { mutableIntStateOf(0) }
    androidx.compose.runtime.DisposableEffect(Unit) {
        val owner = ctx as? androidx.lifecycle.LifecycleOwner
        val obs = androidx.lifecycle.LifecycleEventObserver { _, e -> if (e == androidx.lifecycle.Lifecycle.Event.ON_RESUME) tick++ }
        owner?.lifecycle?.addObserver(obs)
        onDispose { owner?.lifecycle?.removeObserver(obs) }
    }
    val findings = remember(tick, canPost) { BatteryDiagnosis.diagnose(BatteryDiagnosis.read(ctx, canPost)) }
    val fmt = remember { DateFormat.getDateTimeInstance(DateFormat.MEDIUM, DateFormat.MEDIUM) }
    Column(Modifier.fillMaxSize()) {
        InnerTopBar("This phone", onBack, connection = connectionLine(app))
        Column(Modifier.weight(1f).verticalScroll(rememberScrollState()).padding(horizontal = Spacing.l).testTag("phone_screen")) {
            SectionTitle("Connection")
            LabelValueRow("State", Notifications.describe(status.state), modifier = Modifier.testTag("phone_state"))
            LabelValueRow("Last contact", if (status.lastContactMillis == 0L) "Never" else fmt.format(Date(status.lastContactMillis)), mono = true)
            LabelValueRow("Server", identity?.serverUrl ?: "Not paired", mono = true, modifier = Modifier.testTag("phone_server"))
            LabelValueRow("Device", identity?.deviceId ?: "Not paired", mono = true, modifier = Modifier.testTag("phone_device"))
            LabelValueRow("Stored messages", ((stored as? Read.Ok)?.value ?: 0).toString(), mono = true)

            SectionTitle("Notifications")
            if (canPost) LabelValueRow("Alerts", "On")
            else NoticeBlock("Notifications are off, so new messages will not alert you.", NoticeTone.Warn) {
                SecondaryButton("Allow notifications", openNotificationSettings)
            }
            SwitchRow("Quiet hours", "Only urgent messages make a sound. The others arrive silently.",
                quiet.enabled, { app.settings.setQuietHours(quiet.copy(enabled = it)) }, Modifier.testTag("quiet_switch"))
            if (quiet.enabled) {
                Column(verticalArrangement = Arrangement.spacedBy(Spacing.s)) {
                    SecondaryButton("From ${clock(quiet.from)}",
                        { pickTime(ctx, quiet.from) { app.settings.setQuietHours(quiet.copy(from = it)) } }, Modifier.fillMaxWidth())
                    SecondaryButton("To ${clock(quiet.to)}",
                        { pickTime(ctx, quiet.to) { app.settings.setQuietHours(quiet.copy(to = it)) } }, Modifier.fillMaxWidth())
                }
            }

            SwitchRow("Tell me when a source goes quiet", "For sources that write every day: after 24 hours with nothing.",
                silenceAlerts, { app.settings.setSilenceAlerts(it) }, Modifier.testTag("silence_switch"))

            val known = (sources as? Read.Ok)?.value.orEmpty()
            if (known.isNotEmpty()) {
                SectionTitle("Sources")
                for (source in known) {
                    val off = source.integrationId in muted
                    Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(Spacing.s)) {
                        Column(Modifier.weight(1f)) {
                            SwitchRow(source.name.ifBlank { "Unnamed source" },
                                if (off) "Muted. Its messages still arrive in the list." else "Notifies",
                                !off, { app.settings.setMuted(source.integrationId, !it) },
                                Modifier.testTag("source_switch_${source.integrationId}"))
                        }
                        if (source.isIntegration) IconAction(Glyph.Delete, "Delete ${source.name.ifBlank { "this integration" }}", { deleting = source.integrationId },
                            MaterialTheme.colorScheme.error, Modifier.testTag("source_delete_${source.integrationId}"))
                    }
                }
                known.firstOrNull { it.integrationId == deleting }?.let { DeleteIntegrationDialog(app, it) { deleting = null } }
            }

            SectionTitle("Theme")
            for (l in Look.entries) LookRow(l, l == look, { app.settings.setLook(l) }, Modifier.testTag("theme_${l.id}"))
            Text("Light or dark follows the phone's setting.", style = MaterialTheme.typography.bodySmall,
                color = MaterialTheme.colorScheme.onSurfaceVariant, modifier = Modifier.padding(top = Spacing.s))
            if (inSnowSeason(java.time.LocalDate.now())) {
                SwitchRow("Snow", "Falls behind the screens until 6 January.", snow, { app.settings.setSnow(it) }, Modifier.testTag("snow_switch"))
            }

            SectionTitle("Battery")
            Column(Modifier.testTag("battery_findings")) {
                for (f in findings) {
                    LabelValueRow(f.label, f.value, modifier = Modifier.testTag("battery_${f.label}"))
                    if (f.severity != Severity.Ok && f.advice != null) {
                        NoticeBlock(f.advice, if (f.severity == Severity.Danger) NoticeTone.Danger else NoticeTone.Warn) {
                            when (f.fix) {
                                Fix.BatterySettings -> SecondaryButton("Open battery settings", { openSettings(ctx, Fix.BatterySettings) })
                                Fix.AppSettings -> SecondaryButton("Open app settings", { openSettings(ctx, Fix.AppSettings) })
                                Fix.NotificationSettings -> SecondaryButton("Open notification settings", openNotificationSettings)
                                null -> Unit
                            }
                        }
                    }
                }
                if (!BatteryDiagnosis.needsAttention(findings)) {
                    Text("Nothing limits the connection. Some makers add their own battery switch; if messages still stop, look for one in the phone's settings.",
                        style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
                }
            }

            SectionTitle("Privacy")
            LabelValueRow("Links", "Open only when you tap Open link, with the whole address in view.")
            LabelValueRow("Remote images", "Never loaded. A sender's image address is shown as text.")
            LabelValueRow("Actions in messages", "Off. Buttons a sender attaches are ignored.", modifier = Modifier.testTag("privacy_actions"))
            SwitchRow("Hide message text in notifications", "Notifications name the source only. The message stays in the app.",
                hide, { app.settings.setHideNotificationText(it) }, Modifier.testTag("hide_text_switch"))
            Spacer(Modifier.height(Spacing.m))
            if (!confirmClear) {
                SecondaryButton("Delete stored messages", { confirmClear = true }, Modifier.fillMaxWidth().testTag("clear_messages"), destructive = true)
            } else {
                NoticeBlock("This removes every message from this phone. The server keeps its own copy until its retention ends.", NoticeTone.Danger) {
                    Column(verticalArrangement = Arrangement.spacedBy(Spacing.s)) {
                        SecondaryButton("Delete all", { app.store.clear(); runCatching { app.notifications.cancelMessages() }; confirmClear = false },
                            Modifier.fillMaxWidth().testTag("clear_confirm"), destructive = true)
                        SecondaryButton("Keep messages", { confirmClear = false }, Modifier.fillMaxWidth())
                    }
                }
            }

            SectionTitle("About")
            LabelValueRow("App version", BuildConfig.VERSION_NAME, mono = true, modifier = Modifier.testTag("app_version"))

            Spacer(Modifier.height(Spacing.xl))
            unpairFailure?.let { NoticeBlock(it, NoticeTone.Danger, textModifier = Modifier.testTag("unpair_error")) }
            SecondaryButton(
                if (status.state == ConnectionState.Revoked) "Pair again" else "Unpair this phone",
                { app.unpair() },
                Modifier.fillMaxWidth().navigationBarsPadding().padding(bottom = Spacing.m).testTag("unpair_button"),
                destructive = true,
            )
        }
    }
}

private fun clock(minute: Int) = "%02d:%02d".format(minute / 60, minute % 60)

private fun pickTime(ctx: Context, minute: Int, onPick: (Int) -> Unit) {
    android.app.TimePickerDialog(ctx, { _, h, m -> onPick(h * 60 + m) }, minute / 60, minute % 60,
        android.text.format.DateFormat.is24HourFormat(ctx)).show()
}

private fun openSettings(ctx: Context, fix: Fix) {
    val intent = when (fix) {
        Fix.BatterySettings -> Intent(Settings.ACTION_IGNORE_BATTERY_OPTIMIZATION_SETTINGS)
        else -> Intent(Settings.ACTION_APPLICATION_DETAILS_SETTINGS, Uri.parse("package:${ctx.packageName}"))
    }
    runCatching { ctx.startActivity(intent) }.onFailure {
        runCatching { ctx.startActivity(Intent(Settings.ACTION_APPLICATION_DETAILS_SETTINGS, Uri.parse("package:${ctx.packageName}"))) }
    }
}
