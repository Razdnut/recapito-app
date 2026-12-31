package dev.recapito.app.ui.components

import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.border
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.IntrinsicSize
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.statusBarsPadding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.widthIn
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextFieldDefaults
import androidx.compose.material3.Text
import androidx.compose.material3.Button
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.clipToBounds
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.ColorFilter
import androidx.compose.ui.graphics.Path
import androidx.compose.ui.graphics.PathEffect
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.semantics.clearAndSetSemantics
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import androidx.compose.foundation.Image
import dev.recapito.app.R
import dev.recapito.app.model.MappedPriority
import dev.recapito.app.model.Message
import dev.recapito.app.sync.ConnectionState
import dev.recapito.app.ui.highlighted
import dev.recapito.app.ui.theme.ControlShape
import dev.recapito.app.ui.theme.Recapito
import dev.recapito.app.ui.theme.RuleStyle
import dev.recapito.app.ui.theme.Spacing
import dev.recapito.app.ui.theme.monoStyle
import java.time.Instant
import java.time.LocalDate
import java.time.OffsetDateTime
import java.time.ZoneId
import java.time.format.DateTimeFormatter
import java.time.format.TextStyle as JavaTextStyle
import java.util.Locale

/** Two 1 dp lines 2 dp apart: the ruled line of a receipt register. */
@Composable
fun DoubleRule(color: Color, modifier: Modifier = Modifier) {
    Column(modifier.fillMaxWidth()) {
        Box(Modifier.fillMaxWidth().height(1.dp).background(color))
        Box(Modifier.fillMaxWidth().height(2.dp))
        Box(Modifier.fillMaxWidth().height(1.dp).background(color))
    }
}

@Composable
private fun DashedRule(color: Color, thickness: Dp) = Canvas(Modifier.fillMaxWidth().height(thickness)) {
    val y = size.height / 2
    drawLine(color, Offset(0f, y), Offset(size.width, y), size.height,
        pathEffect = PathEffect.dashPathEffect(floatArrayOf(6.dp.toPx(), 4.dp.toPx())))
}

private val StripeRed = Color(0xFFD7263D)
private val StripeBlue = Color(0xFF3F6FD8)

/** The edge of an airmail envelope: slanted red and blue bands on white. */
@Composable
private fun AirmailStripes() = Canvas(Modifier.fillMaxWidth().height(6.dp).clipToBounds()) {
    drawRect(Color.White)
    val u = 1.dp.toPx()
    var x = -10 * u
    var red = true
    while (x < size.width + 10 * u) {
        val band = Path().apply {
            moveTo(x + 3 * u, 0f); lineTo(x + 16 * u, 0f); lineTo(x + 13 * u, size.height); lineTo(x, size.height); close()
        }
        drawPath(band, if (red) StripeRed else StripeBlue)
        x += 22 * u
        red = !red
    }
}

/** The end of the top bar, in the way of the chosen look. */
@Composable
fun HeadRule() {
    val color = Recapito.colors.headLine
    Box(Modifier.padding(top = Spacing.s)) {
        when (Recapito.look.rule) {
            RuleStyle.Double -> DoubleRule(color)
            RuleStyle.Stripes -> AirmailStripes()
            RuleStyle.Solid -> HorizontalDivider(color = color, thickness = 1.dp)
            RuleStyle.Dashed -> DashedRule(color, 2.dp)
            RuleStyle.None -> Unit
        }
    }
}

@Composable
private fun TitleRule() {
    val scheme = MaterialTheme.colorScheme
    Box(Modifier.padding(top = Spacing.s)) {
        when (Recapito.look.rule) {
            RuleStyle.Double -> DoubleRule(scheme.outline)
            RuleStyle.Stripes -> Unit
            RuleStyle.Solid -> HorizontalDivider(color = scheme.onSurface, thickness = 1.dp)
            RuleStyle.Dashed -> DashedRule(scheme.outline, 2.dp)
            RuleStyle.None -> HorizontalDivider(color = Recapito.colors.head, thickness = 4.dp)
        }
    }
}

/** On the head colour, drawn behind the status bar; the connection line, when given, sits under the logo. */
@Composable
fun TopBar(modifier: Modifier = Modifier, actions: (@Composable () -> Unit)? = null, connection: (@Composable () -> Unit)? = null) {
    val c = Recapito.colors
    Column(modifier.fillMaxWidth().background(c.head).statusBarsPadding()) {
        Row(Modifier.heightIn(min = 48.dp).padding(start = Spacing.l), verticalAlignment = Alignment.CenterVertically) {
            Image(painterResource(R.drawable.recapito_logo), contentDescription = "Recapito", modifier = Modifier.height(20.dp),
                colorFilter = ColorFilter.tint(c.logo))
            Spacer(Modifier.weight(1f))
            if (actions != null) actions()
        }
        if (connection != null) connection()
        HeadRule()
    }
}

@Composable
fun ConnectionShape(state: ConnectionState, modifier: Modifier = Modifier) {
    val c = Recapito.colors
    val color = when (state) {
        ConnectionState.Connected -> c.headOk
        ConnectionState.Connecting -> c.headSoft
        is ConnectionState.Reconnecting -> c.headWarn
        ConnectionState.Revoked -> c.headDanger
        ConnectionState.Idle -> c.headSoft
    }
    // The words beside the shape carry the meaning for screen readers.
    Canvas(modifier.size(12.dp).clearAndSetSemantics { }) {
        val w = 1.5.dp.toPx()
        val inset = w / 2
        val box = Size(size.width - w, size.height - w)
        when (state) {
            ConnectionState.Connected -> drawCircle(color)
            ConnectionState.Connecting -> drawCircle(color, radius = size.width / 2 - inset, style = Stroke(w))
            is ConnectionState.Reconnecting -> {
                drawArc(color, 20f, 140f, false, Offset(inset, inset), box, style = Stroke(w, cap = StrokeCap.Butt))
                drawArc(color, 200f, 140f, false, Offset(inset, inset), box, style = Stroke(w, cap = StrokeCap.Butt))
            }
            ConnectionState.Revoked -> {
                drawLine(color, Offset(1.5f, 1.5f), Offset(size.width - 1.5f, size.height - 1.5f), w)
                drawLine(color, Offset(size.width - 1.5f, 1.5f), Offset(1.5f, size.height - 1.5f), w)
            }
            ConnectionState.Idle -> drawLine(color, Offset(0f, size.height / 2), Offset(size.width, size.height / 2), w)
        }
    }
}

/** Shape, the words from Notifications.describe, and the last contact, under the logo. */
@OptIn(ExperimentalLayoutApi::class)
@Composable
fun ConnectionLine(state: ConnectionState, stateWords: String, lastContact: String, stateTag: Modifier, contactTag: Modifier) {
    val c = Recapito.colors
    FlowRow(
        Modifier.fillMaxWidth().padding(horizontal = Spacing.l),
        horizontalArrangement = Arrangement.spacedBy(Spacing.m),
        verticalArrangement = Arrangement.spacedBy(Spacing.xs),
    ) {
        Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(Spacing.s)) {
            ConnectionShape(state)
            Text(stateWords, style = monoStyle(12), color = c.headText, modifier = stateTag)
        }
        Text(lastContact, style = monoStyle(12), color = c.headSoft, modifier = contactTag)
    }
}

/** Screen title over the rule of the chosen look. */
@Composable
fun ScreenTitle(text: String, modifier: Modifier = Modifier) {
    Column(modifier.fillMaxWidth().padding(top = Spacing.xl)) {
        Text(text, style = MaterialTheme.typography.headlineSmall, color = MaterialTheme.colorScheme.onSurface)
        TitleRule()
    }
}

enum class NoticeTone { Warn, Danger }

/** 3 dp start rule on a container fill; the words come first and an action follows when there is a next step. */
@Composable
fun NoticeBlock(text: String, tone: NoticeTone, textModifier: Modifier = Modifier, action: (@Composable () -> Unit)? = null) {
    val c = Recapito.colors
    val rule = if (tone == NoticeTone.Warn) c.warn else MaterialTheme.colorScheme.error
    val fill = if (tone == NoticeTone.Warn) c.warnContainer else MaterialTheme.colorScheme.errorContainer
    Row(Modifier.fillMaxWidth().height(IntrinsicSize.Min).background(fill)) {
        Box(Modifier.width(3.dp).fillMaxHeight().background(rule))
        Column(Modifier.padding(Spacing.m), verticalArrangement = Arrangement.spacedBy(Spacing.s)) {
            Text(text, style = MaterialTheme.typography.bodyMedium, color = rule, modifier = textModifier)
            if (action != null) action()
        }
    }
}

@Composable
fun PrimaryButton(text: String, onClick: () -> Unit, modifier: Modifier = Modifier, enabled: Boolean = true) {
    Button(onClick, modifier.heightIn(min = 48.dp), enabled = enabled, shape = ControlShape) {
        Text(text, style = MaterialTheme.typography.labelLarge)
    }
}

@Composable
fun SecondaryButton(text: String, onClick: () -> Unit, modifier: Modifier = Modifier, destructive: Boolean = false) {
    val color = if (destructive) MaterialTheme.colorScheme.error else MaterialTheme.colorScheme.onSurface
    OutlinedButton(
        onClick, modifier.heightIn(min = 48.dp), shape = ControlShape,
        colors = ButtonDefaults.outlinedButtonColors(contentColor = color),
        border = androidx.compose.foundation.BorderStroke(1.dp, if (destructive) color else MaterialTheme.colorScheme.outline),
    ) { Text(text, style = MaterialTheme.typography.labelLarge) }
}

@Composable
fun fieldColors() = OutlinedTextFieldDefaults.colors(
    focusedContainerColor = MaterialTheme.colorScheme.surfaceContainer,
    unfocusedContainerColor = MaterialTheme.colorScheme.surfaceContainer,
    focusedBorderColor = MaterialTheme.colorScheme.primary,
    unfocusedBorderColor = MaterialTheme.colorScheme.outline,
)

@Composable
fun LabelValueRow(label: String, value: String, modifier: Modifier = Modifier, mono: Boolean = false) {
    Column(modifier.fillMaxWidth().padding(vertical = Spacing.s)) {
        Text(label, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
        Text(value, style = if (mono) monoStyle(13) else MaterialTheme.typography.bodyMedium)
    }
}

@Composable
fun DayHeader(label: String) {
    Column(Modifier.fillMaxWidth().padding(top = Spacing.l)) {
        Text(label, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant,
            modifier = Modifier.padding(bottom = Spacing.xs))
        HorizontalDivider(color = MaterialTheme.colorScheme.outline, thickness = 1.dp)
    }
}

private val timeFormat = DateTimeFormatter.ofPattern("HH:mm")

internal fun parse(received: String): java.time.ZonedDateTime? = try {
    OffsetDateTime.parse(received).atZoneSameInstant(ZoneId.systemDefault())
} catch (e: Exception) {
    try { Instant.parse(received).atZone(ZoneId.systemDefault()) } catch (e2: Exception) { null }
}

fun dayOf(m: Message): LocalDate? = parse(m.receivedAt)?.toLocalDate()

/** "Today · Monday 21 December", or without the first word for other days. */
fun dayLabel(day: LocalDate?, today: LocalDate = LocalDate.now()): String {
    if (day == null) return "Earlier"
    val weekday = day.dayOfWeek.getDisplayName(JavaTextStyle.FULL, Locale.getDefault())
    val month = day.month.getDisplayName(JavaTextStyle.FULL, Locale.getDefault())
    val date = "$weekday ${day.dayOfMonth} $month"
    return when (day) {
        today -> "Today · $date"
        today.minusDays(1) -> "Yesterday · $date"
        else -> date
    }
}

private fun priorityWord(p: MappedPriority): String? = if (p == MappedPriority.DEFAULT) null else p.wireName

/**
 * A row of at least 72 dp: time, then title, at most two lines of text, and the source with the priority word.
 * An unread one stands in a frame, with its title and time in bold.
 */
@Composable
fun MessageRow(m: Message, modifier: Modifier = Modifier, highlight: String = "", count: Int = 1, unread: Boolean = m.unread, onClick: (() -> Unit)? = null) {
    val c = Recapito.colors
    val urgent = m.priority == MappedPriority.URGENT
    val bold = unread || urgent || m.priority == MappedPriority.HIGH
    val muted = m.priority == MappedPriority.MIN
    val time = parse(m.receivedAt)?.format(timeFormat).orEmpty()
    val title = m.title.ifBlank { m.sourceName }
    val word = priorityWord(m.priority)
    val accent = if (urgent) c.warn else MaterialTheme.colorScheme.onSurfaceVariant
    val titleColor = if (muted) MaterialTheme.colorScheme.onSurfaceVariant else MaterialTheme.colorScheme.onSurface
    val repeated = if (count > 1) "×$count" else null
    val files = when (val n = m.attachments.size) { 0 -> null; 1 -> "1 file"; else -> "$n files" }
    val meta = listOfNotNull(m.sourceName.ifBlank { null }, word, files, repeated).joinToString(" · ")
    // TalkBack reads time, title, priority, source, whatever the visual order.
    val spoken = listOfNotNull(if (unread) "Unread" else null, time.ifBlank { null }, title.ifBlank { null }, word?.let { "$it priority" }, m.sourceName.ifBlank { null }, files,
        if (count > 1) "repeated $count times" else null).joinToString(", ")
    val mark = c.warnContainer
    val tap = if (onClick != null) Modifier.clickable(onClick = onClick) else Modifier
    val look = Recapito.look
    // Filled rows are inset and rounded, so they need no rule below them.
    val fill = if (look.fillUrgent && urgent) c.warnContainer else if (look.cards || unread) MaterialTheme.colorScheme.surfaceContainer else null
    val frame = if (unread) Modifier.border(2.dp, if (urgent) c.warn else MaterialTheme.colorScheme.primary, ControlShape) else Modifier
    val block = if (fill == null) Modifier else Modifier.padding(vertical = Spacing.xs).clip(ControlShape).background(fill).then(frame)
    Column(modifier.fillMaxWidth().then(block).then(tap).semantics(mergeDescendants = true) { contentDescription = spoken }) {
        Row(Modifier.fillMaxWidth().height(IntrinsicSize.Min).heightIn(min = 72.dp)) {
            if (urgent) Box(Modifier.width(3.dp).fillMaxHeight().background(c.warn))
            Row(Modifier.padding(vertical = Spacing.m).padding(
                start = if (urgent) Spacing.m - 3.dp else if (fill != null) Spacing.m else 0.dp, end = if (fill != null) Spacing.m else 0.dp)) {
                Text(time, style = monoStyle(13, if (urgent || unread) FontWeight.Bold else FontWeight.Normal),
                    color = accent, modifier = Modifier.widthIn(min = 44.dp).padding(end = Spacing.m))
                Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                    Text(highlighted(title, highlight, mark), style = MaterialTheme.typography.titleMedium.copy(fontWeight = if (bold) FontWeight.Bold else if (m.priority == MappedPriority.LOW || muted) FontWeight.Normal else FontWeight.Medium),
                        color = titleColor, maxLines = 1, overflow = TextOverflow.Ellipsis)
                    if (m.text.isNotBlank()) Text(highlighted(m.text, highlight, mark, m.styles), style = MaterialTheme.typography.bodyMedium, color = MaterialTheme.colorScheme.onSurfaceVariant,
                        maxLines = 2, overflow = TextOverflow.Ellipsis)
                    if (meta.isNotEmpty()) Text(highlighted(meta, highlight, mark), style = MaterialTheme.typography.bodySmall,
                        color = if (urgent) c.warn else MaterialTheme.colorScheme.onSurfaceVariant,
                        fontWeight = if (urgent) FontWeight.Bold else null)
                }
            }
        }
        val line = MaterialTheme.colorScheme.outlineVariant
        if (unread) Unit else if (look.rule == RuleStyle.Dashed) DashedRule(line, 1.dp) else if (fill == null) HorizontalDivider(color = line, thickness = 1.dp)
    }
}
