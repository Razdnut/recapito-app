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

/**
 * Roles Material 3 has no slot for. The top bar is the same dark pine in both themes, so the
 * head colours do not follow the light or dark setting; warn and ok do.
 */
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
)

private val HeadOk = Color(0xFFA9DBBC)
private val HeadWarn = Color(0xFFF0CC88)
private val HeadDanger = Color(0xFFFFB6A8)

private val LightExtra = RecapitoColors(
    head = Color(0xFF18372C), headText = Color(0xFFFFFAF0), headSoft = Color(0xFFD3E2D5), headLine = Color(0xFF648477),
    headOk = HeadOk, headWarn = HeadWarn, headDanger = HeadDanger,
    warn = Color(0xFF735019), warnContainer = Color(0xFFF2E5C7), ok = Color(0xFF1D614B),
)
private val DarkExtra = RecapitoColors(
    head = Color(0xFF0F1914), headText = Color(0xFFFFFAF0), headSoft = Color(0xFFD3E2D5), headLine = Color(0xFF648477),
    headOk = HeadOk, headWarn = HeadWarn, headDanger = HeadDanger,
    warn = Color(0xFFF0CC88), warnContainer = Color(0xFF372B17), ok = Color(0xFFA9DBBC),
)

private val LightScheme: ColorScheme = lightColorScheme(
    primary = Color(0xFF185743), onPrimary = Color(0xFFFFFAF0),
    background = Color(0xFFF5F0E5), onBackground = Color(0xFF192820),
    surface = Color(0xFFF5F0E5), onSurface = Color(0xFF192820),
    surfaceVariant = Color(0xFFE8E9DC), onSurfaceVariant = Color(0xFF4E5E52),
    surfaceContainerLowest = Color(0xFFF5F0E5), surfaceContainerLow = Color(0xFFF5F0E5),
    surfaceContainer = Color(0xFFFFFAF0), surfaceContainerHigh = Color(0xFFFFFAF0), surfaceContainerHighest = Color(0xFFFFFAF0),
    secondaryContainer = Color(0xFFE8E9DC), onSecondaryContainer = Color(0xFF192820),
    outline = Color(0xFF747E70), outlineVariant = Color(0xFFA8ACA0),
    error = Color(0xFF8A3528), onError = Color(0xFFFFFAF0),
    errorContainer = Color(0xFFF5DFD8), onErrorContainer = Color(0xFF8A3528),
)

private val DarkScheme: ColorScheme = darkColorScheme(
    primary = Color(0xFFA9DBBC), onPrimary = Color(0xFF192820),
    background = Color(0xFF171F1B), onBackground = Color(0xFFEDF0E7),
    surface = Color(0xFF171F1B), onSurface = Color(0xFFEDF0E7),
    surfaceVariant = Color(0xFF2B3A31), onSurfaceVariant = Color(0xFFBAC5B9),
    surfaceContainerLowest = Color(0xFF171F1B), surfaceContainerLow = Color(0xFF171F1B),
    surfaceContainer = Color(0xFF202B24), surfaceContainerHigh = Color(0xFF202B24), surfaceContainerHighest = Color(0xFF202B24),
    secondaryContainer = Color(0xFF2B3A31), onSecondaryContainer = Color(0xFFEDF0E7),
    outline = Color(0xFF78887C), outlineVariant = Color(0xFF49574D),
    error = Color(0xFFFFB6A8), onError = Color(0xFF3E2522),
    errorContainer = Color(0xFF3E2522), onErrorContainer = Color(0xFFFFB6A8),
)

val LocalRecapitoColors = staticCompositionLocalOf { LightExtra }

object Recapito {
    val colors: RecapitoColors @Composable get() = LocalRecapitoColors.current
}

/** System Roboto; times, addresses, tokens and counts use monospace with tabular figures. */
val MonoFont = FontFamily.Monospace
const val TabularFigures = "tnum"

fun monoStyle(sizeSp: Int, weight: FontWeight = FontWeight.Normal) =
    TextStyle(fontFamily = MonoFont, fontSize = sizeSp.sp, fontWeight = weight, fontFeatureSettings = TabularFigures)

private val RecapitoTypography = Typography(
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

val ControlShape = RoundedCornerShape(2.dp)
private val SquareCorners = RoundedCornerShape(0.dp)

private val RecapitoShapes = Shapes(
    extraSmall = SquareCorners, small = ControlShape, medium = SquareCorners,
    large = SquareCorners, extraLarge = SquareCorners,
)

object Spacing {
    val xs = 4.dp
    val s = 8.dp
    val m = 12.dp
    val l = 16.dp
    val xl = 24.dp
}

/** Light or dark follows the system. Dynamic colour is off: the brand file forbids recolouring. */
@Composable
fun RecapitoTheme(dark: Boolean = isSystemInDarkTheme(), content: @Composable () -> Unit) {
    CompositionLocalProvider(LocalRecapitoColors provides if (dark) DarkExtra else LightExtra) {
        MaterialTheme(
            colorScheme = if (dark) DarkScheme else LightScheme,
            typography = RecapitoTypography,
            shapes = RecapitoShapes,
            content = content,
        )
    }
}
