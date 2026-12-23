package dev.recapito.app.ui.theme

import androidx.compose.foundation.isSystemInDarkTheme
import androidx.compose.material3.ColorScheme
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Shapes
import androidx.compose.material3.Typography
import androidx.compose.material3.darkColorScheme
import androidx.compose.material3.lightColorScheme
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.Immutable
import androidx.compose.runtime.staticCompositionLocalOf
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.RectangleShape
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.em
import androidx.compose.ui.unit.sp
import androidx.compose.foundation.shape.RoundedCornerShape

/** Roles Material 3 has no slot for. */
@Immutable
class RecapitoColors(
    val head: Color,
    val headText: Color,
    val headSoft: Color,
    val headLine: Color,
    val headOk: Color,
    val headWarn: Color,
    val headDanger: Color,
    val warn: Color,
    val warnContainer: Color,
    val ok: Color,
    val logo: Color,
)

private fun extra(p: Palette) = RecapitoColors(
    p.head, p.headText, p.headSoft, p.headLine, p.headOk, p.headWarn, p.headDanger, p.warn, p.warnContainer, p.ok, p.logo,
)

private fun scheme(p: Palette, dark: Boolean): ColorScheme = (if (dark) darkColorScheme() else lightColorScheme()).copy(
    primary = p.accent, onPrimary = p.onAccent,
    background = p.paper, onBackground = p.ink,
    surface = p.paper, onSurface = p.ink,
    surfaceVariant = p.quiet, onSurfaceVariant = p.muted,
    surfaceContainerLowest = p.paper, surfaceContainerLow = p.paper,
    surfaceContainer = p.surface, surfaceContainerHigh = p.surface, surfaceContainerHighest = p.surface,
    secondaryContainer = p.quiet, onSecondaryContainer = p.ink,
    outline = p.strong, outlineVariant = p.rule,
    error = p.error, onError = p.onError,
    errorContainer = p.errorContainer, onErrorContainer = p.error,
)

private val LocalRecapitoColors = staticCompositionLocalOf { extra(Look.Register.light) }
private val LocalLook = staticCompositionLocalOf { Look.Register }

object Recapito {
    val colors: RecapitoColors @Composable get() = LocalRecapitoColors.current
    val look: Look @Composable get() = LocalLook.current
}

/** System Roboto; times, addresses, tokens and counts use monospace with tabular figures. */
val MonoFont = FontFamily.Monospace
const val TabularFigures = "tnum"

fun monoStyle(sizeSp: Int, weight: FontWeight = FontWeight.Normal) =
    TextStyle(fontFamily = MonoFont, fontSize = sizeSp.sp, fontWeight = weight, fontFeatureSettings = TabularFigures)

private val BaseTypography = Typography(
    headlineSmall = TextStyle(fontSize = 24.sp, lineHeight = 30.sp, fontWeight = FontWeight.Bold, letterSpacing = (-0.03).em),
    titleLarge = TextStyle(fontSize = 18.sp, lineHeight = 24.sp, fontWeight = FontWeight.Medium),
    titleMedium = TextStyle(fontSize = 15.sp, lineHeight = 20.sp, fontWeight = FontWeight.Medium),
    bodyLarge = TextStyle(fontSize = 14.sp, lineHeight = 20.sp),
    bodyMedium = TextStyle(fontSize = 14.sp, lineHeight = 20.sp),
    bodySmall = TextStyle(fontSize = 12.sp, lineHeight = 16.sp),
    labelLarge = TextStyle(fontSize = 14.sp, lineHeight = 20.sp, fontWeight = FontWeight.Medium),
    labelMedium = TextStyle(fontSize = 12.sp, lineHeight = 16.sp),
    labelSmall = TextStyle(fontSize = 12.sp, lineHeight = 16.sp),
)

private fun typography(look: Look): Typography {
    val t = BaseTypography
    if (look.heavy) return t.copy(
        headlineSmall = t.headlineSmall.copy(fontWeight = FontWeight.Black, fontSize = 27.sp),
        titleLarge = t.titleLarge.copy(fontWeight = FontWeight.ExtraBold),
        titleMedium = t.titleMedium.copy(fontWeight = FontWeight.Bold),
    )
    if (!look.mono) return t
    fun TextStyle.typed() = copy(fontFamily = MonoFont, letterSpacing = (-0.02).em)
    return t.copy(
        headlineSmall = t.headlineSmall.typed(), titleLarge = t.titleLarge.typed(), titleMedium = t.titleMedium.typed(),
        bodyLarge = t.bodyLarge.typed(), bodyMedium = t.bodyMedium.typed(), bodySmall = t.bodySmall.typed(),
        labelLarge = t.labelLarge.typed(), labelMedium = t.labelMedium.typed(), labelSmall = t.labelSmall.typed(),
    )
}

/** Buttons and fields. */
val ControlShape @Composable get() = RoundedCornerShape(Recapito.look.cornerDp.dp)
private val SquareCorners = RoundedCornerShape(0.dp)

private val RecapitoShapes = Shapes(
    extraSmall = SquareCorners, small = RoundedCornerShape(2.dp), medium = SquareCorners,
    large = SquareCorners, extraLarge = SquareCorners,
)

object Spacing {
    val xs = 4.dp
    val s = 8.dp
    val m = 12.dp
    val l = 16.dp
    val xl = 24.dp
}

/** Light or dark follows the system; the look is the person's choice. Dynamic colour is off: each look has fixed colours. */
@Composable
fun RecapitoTheme(look: Look = Look.Register, dark: Boolean = isSystemInDarkTheme(), content: @Composable () -> Unit) {
    val p = look.palette(dark)
    CompositionLocalProvider(LocalRecapitoColors provides extra(p), LocalLook provides look) {
        MaterialTheme(colorScheme = scheme(p, dark), typography = typography(look), shapes = RecapitoShapes, content = content)
    }
}
