package dev.recapito.app.ui.components

import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.material3.RadioButton
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.selection.selectable
import androidx.compose.foundation.isSystemInDarkTheme
import androidx.compose.foundation.border
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.statusBarsPadding
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.wrapContentSize
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.text.BasicTextField
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Switch
import androidx.compose.material3.SwitchDefaults
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.SolidColor
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.graphics.drawscope.DrawScope
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.role
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.stateDescription
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.unit.dp
import dev.recapito.app.ui.theme.Look
import dev.recapito.app.ui.theme.Recapito
import dev.recapito.app.ui.theme.Spacing
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.ui.draw.alpha
import androidx.compose.ui.draw.clip
import androidx.compose.ui.text.TextStyle
import dev.recapito.app.ui.theme.monoStyle

enum class Glyph { Add, Search, Phone, Back, Clear, Delete }

/** Icons drawn from strokes: the build carries no icon library, and the look uses one thin line weight. */
private fun DrawScope.glyph(g: Glyph, color: Color) {
    val w = 2.dp.toPx()
    val s = size.width
    when (g) {
        Glyph.Add -> {
            drawLine(color, Offset(s * 0.5f, s * 0.14f), Offset(s * 0.5f, s * 0.86f), w, StrokeCap.Butt)
            drawLine(color, Offset(s * 0.14f, s * 0.5f), Offset(s * 0.86f, s * 0.5f), w, StrokeCap.Butt)
        }
        Glyph.Search -> {
            drawCircle(color, radius = s * 0.30f, center = Offset(s * 0.42f, s * 0.42f), style = Stroke(w))
            drawLine(color, Offset(s * 0.64f, s * 0.64f), Offset(s * 0.90f, s * 0.90f), w, StrokeCap.Butt)
        }
        Glyph.Phone -> {
            drawRoundRect(color, Offset(s * 0.27f, s * 0.08f), Size(s * 0.46f, s * 0.84f), androidx.compose.ui.geometry.CornerRadius(2.dp.toPx()), Stroke(w))
            drawLine(color, Offset(s * 0.43f, s * 0.80f), Offset(s * 0.57f, s * 0.80f), w, StrokeCap.Butt)
        }
        Glyph.Back -> {
            drawLine(color, Offset(s * 0.88f, s * 0.5f), Offset(s * 0.12f, s * 0.5f), w, StrokeCap.Butt)
            drawLine(color, Offset(s * 0.12f, s * 0.5f), Offset(s * 0.42f, s * 0.2f), w, StrokeCap.Butt)
            drawLine(color, Offset(s * 0.12f, s * 0.5f), Offset(s * 0.42f, s * 0.8f), w, StrokeCap.Butt)
        }
        Glyph.Delete -> {
            drawLine(color, Offset(s * 0.14f, s * 0.26f), Offset(s * 0.86f, s * 0.26f), w, StrokeCap.Butt)
            drawLine(color, Offset(s * 0.36f, s * 0.13f), Offset(s * 0.64f, s * 0.13f), w, StrokeCap.Butt)
            drawRect(color, Offset(s * 0.25f, s * 0.26f), Size(s * 0.50f, s * 0.62f), style = Stroke(w))
            drawLine(color, Offset(s * 0.42f, s * 0.42f), Offset(s * 0.42f, s * 0.72f), w, StrokeCap.Butt)
            drawLine(color, Offset(s * 0.58f, s * 0.42f), Offset(s * 0.58f, s * 0.72f), w, StrokeCap.Butt)
        }
        Glyph.Clear -> {
            drawLine(color, Offset(s * 0.2f, s * 0.2f), Offset(s * 0.8f, s * 0.8f), w, StrokeCap.Butt)
            drawLine(color, Offset(s * 0.8f, s * 0.2f), Offset(s * 0.2f, s * 0.8f), w, StrokeCap.Butt)
        }
    }
}

/** 48 dp touch target around a 24 dp glyph, named for screen readers. */
@Composable
fun IconAction(glyph: Glyph, description: String, onClick: () -> Unit, tint: Color, modifier: Modifier = Modifier) {
    Box(
        modifier.size(48.dp).clickable(onClick = onClick).semantics { contentDescription = description; role = Role.Button },
        contentAlignment = Alignment.Center,
    ) { Canvas(Modifier.size(24.dp)) { glyph(glyph, tint) } }
}

/** Back arrow and screen name on the head colour, closed by the rule of the chosen look. */
@Composable
fun InnerTopBar(title: String, onBack: () -> Unit, connection: (@Composable () -> Unit)? = null) {
    val c = Recapito.colors
    Column(Modifier.fillMaxWidth().background(c.head).statusBarsPadding()) {
        Row(Modifier.heightIn(min = 48.dp), verticalAlignment = Alignment.CenterVertically) {
            IconAction(Glyph.Back, "Back", onBack, c.headText)
            Text(title, style = MaterialTheme.typography.titleLarge, color = c.headText, modifier = Modifier.padding(end = Spacing.l))
        }
        if (connection != null) connection()
        HeadRule()
    }
}

/** The search field takes the place of the title, on a 10 % head-text fill. */
@Composable
fun SearchTopBar(query: String, onQuery: (String) -> Unit, onBack: () -> Unit, fieldModifier: Modifier = Modifier) {
    val c = Recapito.colors
    val focus = androidx.compose.runtime.remember { FocusRequester() }
    LaunchedEffect(Unit) { runCatching { focus.requestFocus() } }
    Column(Modifier.fillMaxWidth().background(c.head).statusBarsPadding()) {
        Row(Modifier.heightIn(min = 48.dp), verticalAlignment = Alignment.CenterVertically) {
            IconAction(Glyph.Back, "Back", onBack, c.headText)
            Box(
                Modifier.weight(1f).heightIn(min = 40.dp).background(c.headText.copy(alpha = 0.10f)).padding(horizontal = Spacing.m),
                contentAlignment = Alignment.CenterStart,
            ) {
                if (query.isEmpty()) Text("Search messages", style = MaterialTheme.typography.bodyLarge, color = c.headSoft)
                BasicTextField(
                    query, onQuery, singleLine = true,
                    textStyle = MaterialTheme.typography.bodyLarge.copy(color = c.headText),
                    cursorBrush = SolidColor(c.headText),
                    keyboardOptions = KeyboardOptions(imeAction = ImeAction.Search),
                    modifier = fieldModifier.fillMaxWidth().focusRequester(focus),
                )
            }
            if (query.isNotEmpty()) IconAction(Glyph.Clear, "Clear search", { onQuery("") }, c.headText)
            else Box(Modifier.size(Spacing.l))
        }
        HeadRule()
    }
}

/** A source name per tab, the current one in bold ink with a 3 dp underline; "All" comes first. */
@Composable
fun SourceTabs(names: List<String>, selected: Int, onSelect: (Int) -> Unit, tag: (Int) -> Modifier = { Modifier }) {
    val ink = MaterialTheme.colorScheme.onSurface
    Column(Modifier.fillMaxWidth()) {
        Row(Modifier.fillMaxWidth().horizontalScroll(rememberScrollState())) {
            names.forEachIndexed { i, name ->
                val on = i == selected
                Column(
                    Modifier.heightIn(min = 48.dp).widthIn(min = 48.dp).then(tag(i))
                        .clickable { onSelect(i) }
                        .semantics { role = Role.Tab; stateDescription = if (on) "Selected" else "Not selected" },
                    horizontalAlignment = Alignment.CenterHorizontally,
                ) {
                    Box(Modifier.heightIn(min = 45.dp).padding(horizontal = Spacing.l), contentAlignment = Alignment.Center) {
                        Text(name, style = MaterialTheme.typography.labelLarge,
                            fontWeight = if (on) FontWeight.Bold else FontWeight.Normal,
                            color = if (on) ink else MaterialTheme.colorScheme.onSurfaceVariant)
                    }
                    Box(Modifier.fillMaxWidth().height(3.dp).background(if (on) ink else Color.Transparent))
                }
            }
        }
        HorizontalDivider(color = MaterialTheme.colorScheme.outline, thickness = 1.dp)
    }
}

/** Section heading with the 1 dp outline rule above its rows. */
@Composable
fun SectionTitle(text: String, modifier: Modifier = Modifier) {
    Column(modifier.fillMaxWidth().padding(top = Spacing.xl)) {
        Text(text, style = MaterialTheme.typography.titleLarge, color = MaterialTheme.colorScheme.onSurface,
            modifier = Modifier.padding(bottom = Spacing.xs))
        HorizontalDivider(color = MaterialTheme.colorScheme.outline, thickness = 1.dp)
    }
}

@Composable
fun SwitchRow(label: String, detail: String, checked: Boolean, onChange: (Boolean) -> Unit, modifier: Modifier = Modifier) {
    Row(
        modifier.fillMaxWidth().heightIn(min = 56.dp).padding(vertical = Spacing.s)
            .clickable(role = Role.Switch) { onChange(!checked) }
            .semantics(mergeDescendants = true) { stateDescription = if (checked) "On" else "Off" },
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(Spacing.m),
    ) {
        Column(Modifier.weight(1f)) {
            Text(label, style = MaterialTheme.typography.bodyMedium)
            Text(detail, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
        }
        Switch(checked, null, colors = SwitchDefaults.colors(
            checkedTrackColor = MaterialTheme.colorScheme.primary, checkedThumbColor = MaterialTheme.colorScheme.onPrimary,
            uncheckedTrackColor = MaterialTheme.colorScheme.surfaceVariant, uncheckedThumbColor = MaterialTheme.colorScheme.outline,
            uncheckedBorderColor = MaterialTheme.colorScheme.outline))
    }
    HorizontalDivider(color = MaterialTheme.colorScheme.outlineVariant, thickness = 1.dp)
}

/** One of several choices, with a line that explains it. */
@Composable
fun ChoiceRow(label: String, detail: String, selected: Boolean, onSelect: () -> Unit, modifier: Modifier = Modifier) {
    Row(
        modifier.fillMaxWidth().selectable(selected, role = Role.RadioButton, onClick = onSelect)
            .heightIn(min = 56.dp).padding(vertical = Spacing.s),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(Spacing.m),
    ) {
        Column(Modifier.weight(1f)) {
            Text(label, style = MaterialTheme.typography.bodyMedium)
            Text(detail, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
        }
        RadioButton(selected, null)
    }
    HorizontalDivider(color = MaterialTheme.colorScheme.outlineVariant, thickness = 1.dp)
}

/** One theme to choose, with a small picture of its top bar, paper and accent. */
@Composable
fun LookRow(look: Look, selected: Boolean, onSelect: () -> Unit, modifier: Modifier = Modifier) {
    val p = look.palette(isSystemInDarkTheme())
    val shape = RoundedCornerShape(minOf(look.cornerDp, 6).dp)
    Row(
        modifier.fillMaxWidth().selectable(selected, role = Role.RadioButton, onClick = onSelect)
            .heightIn(min = 56.dp).padding(vertical = Spacing.s),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(Spacing.m),
    ) {
        Column(Modifier.size(46.dp, 32.dp).clip(shape).background(p.paper).border(1.dp, p.strong, shape)) {
            Box(Modifier.fillMaxWidth().height(12.dp).background(p.head))
            Box(Modifier.fillMaxWidth().height(1.dp).background(p.headLine))
            Box(Modifier.padding(6.dp).size(20.dp, 5.dp).background(p.accent))
        }
        Column(Modifier.weight(1f)) {
            Text(look.title, style = MaterialTheme.typography.bodyMedium)
            Text(look.note, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
        }
        RadioButton(selected, null)
    }
    HorizontalDivider(color = MaterialTheme.colorScheme.outlineVariant, thickness = 1.dp)
}
