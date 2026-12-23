package dev.recapito.app.ui.theme

import androidx.compose.runtime.Immutable
import androidx.compose.ui.graphics.Color

/** Every colour of one theme in one of its two modes. The web app has the same values in themes.css. */
@Immutable
class Palette(
    val paper: Color, val surface: Color, val ink: Color, val muted: Color, val rule: Color,
    val strong: Color, val accent: Color, val onAccent: Color, val quiet: Color,
    val head: Color, val headText: Color, val headSoft: Color, val headLine: Color,
    val headOk: Color, val headWarn: Color, val headDanger: Color,
    val ok: Color, val warn: Color, val warnContainer: Color, val error: Color,
    val errorContainer: Color, val logo: Color, val onError: Color,
)

private fun palette(
    paper: Int, surface: Int, ink: Int, muted: Int, rule: Int, strong: Int, accent: Int, onAccent: Int, quiet: Int,
    head: Int, headText: Int, headSoft: Int, headLine: Int, headOk: Int, headWarn: Int, headDanger: Int,
    ok: Int, warn: Int, warnContainer: Int, error: Int, errorContainer: Int, logo: Int, onError: Int,
): Palette {
    fun c(rgb: Int) = Color(0xFF000000.toInt() or rgb)
    return Palette(
        c(paper), c(surface), c(ink), c(muted), c(rule), c(strong), c(accent), c(onAccent), c(quiet),
        c(head), c(headText), c(headSoft), c(headLine), c(headOk), c(headWarn), c(headDanger),
        c(ok), c(warn), c(warnContainer), c(error), c(errorContainer), c(logo), c(onError),
    )
}

/** How the top bar ends and titles are underlined. */
enum class RuleStyle { Double, Stripes, Solid, Dashed, None }

/**
 * The themes a person can choose from, each for light and dark; the system setting picks between the two.
 * [id] is what the phone stores, so it must not change.
 */
enum class Look(
    val id: String,
    val title: String,
    val note: String,
    val cornerDp: Int,
    val rule: RuleStyle,
    /** Each message on its own rounded surface instead of between rules. */
    val cards: Boolean = false,
    /** All text in the monospace face. */
    val mono: Boolean = false,
    /** Heavier titles. */
    val heavy: Boolean = false,
    /** Urgent rows filled with the warning colour. */
    val fillUrgent: Boolean = false,
    val light: Palette,
    val dark: Palette,
) {
    Register(
        "register", "Register", "Pine and warm paper, ruled like a receipt book",
        cornerDp = 2, rule = RuleStyle.Double,
        light = palette(
            paper = 0xF5F0E5, surface = 0xFFFAF0, ink = 0x192820, muted = 0x4E5E52, rule = 0xA8ACA0,
            strong = 0x747E70, accent = 0x185743, onAccent = 0xFFFAF0, quiet = 0xE8E9DC,
            head = 0x18372C, headText = 0xFFFAF0, headSoft = 0xD3E2D5, headLine = 0x648477,
            headOk = 0xA9DBBC, headWarn = 0xF0CC88, headDanger = 0xFFB6A8,
            ok = 0x1D614B, warn = 0x735019, warnContainer = 0xF2E5C7, error = 0x8A3528,
            errorContainer = 0xF5DFD8, logo = 0xA9DBBC, onError = 0xFFFAF0,
        ),
        dark = palette(
            paper = 0x171F1B, surface = 0x202B24, ink = 0xEDF0E7, muted = 0xBAC5B9, rule = 0x49574D,
            strong = 0x78887C, accent = 0xA9DBBC, onAccent = 0x192820, quiet = 0x2B3A31,
            head = 0x0F1914, headText = 0xFFFAF0, headSoft = 0xD3E2D5, headLine = 0x648477,
            headOk = 0xA9DBBC, headWarn = 0xF0CC88, headDanger = 0xFFB6A8,
            ok = 0xA9DBBC, warn = 0xF0CC88, warnContainer = 0x372B17, error = 0xFFB6A8,
            errorContainer = 0x3E2522, logo = 0xA9DBBC, onError = 0x3E2522,
        ),
    ),
    Airmail(
        "airmail", "Airmail", "Cobalt, striped edge, one card per message",
        cornerDp = 10, rule = RuleStyle.Stripes, cards = true,
        light = palette(
            paper = 0xE6EDF8, surface = 0xFFFFFF, ink = 0x14203B, muted = 0x4C5A78, rule = 0xC3CEE2,
            strong = 0x7482A0, accent = 0x1D3F94, onAccent = 0xFFFFFF, quiet = 0xDBE4F4,
            head = 0x1D3F94, headText = 0xFFFFFF, headSoft = 0xD5E0FA, headLine = 0x6F8AD0,
            headOk = 0xA8ECC4, headWarn = 0xFFD98A, headDanger = 0xFFC2C2,
            ok = 0x17633F, warn = 0x7A4A00, warnContainer = 0xFFECC7, error = 0xA91D33,
            errorContainer = 0xFBDFE2, logo = 0xFFFFFF, onError = 0xE6EDF8,
        ),
        dark = palette(
            paper = 0x0F1524, surface = 0x1A2338, ink = 0xE9EEFA, muted = 0xB1BDD8, rule = 0x2F3B58,
            strong = 0x7484A8, accent = 0xA5BDFF, onAccent = 0x101A35, quiet = 0x26314D,
            head = 0x182A5E, headText = 0xFFFFFF, headSoft = 0xCCD8F8, headLine = 0x5B74B8,
            headOk = 0xA8ECC4, headWarn = 0xFFD98A, headDanger = 0xFFC2C2,
            ok = 0x93DCB1, warn = 0xFFCF7D, warnContainer = 0x3A2C10, error = 0xFFB0B8,
            errorContainer = 0x43202A, logo = 0xFFFFFF, onError = 0x0F1524,
        ),
    ),
    Ink(
        "ink", "Ink", "Black and white; colour only for what is urgent",
        cornerDp = 8, rule = RuleStyle.Solid, fillUrgent = true,
        light = palette(
            paper = 0xFFFFFF, surface = 0xFFFFFF, ink = 0x0D0D0D, muted = 0x5A5A5A, rule = 0xDEDEDE,
            strong = 0x858585, accent = 0x0D0D0D, onAccent = 0xFFFFFF, quiet = 0xF1F1F1,
            head = 0xFFFFFF, headText = 0x0D0D0D, headSoft = 0x5A5A5A, headLine = 0x0D0D0D,
            headOk = 0x0D0D0D, headWarn = 0xA83800, headDanger = 0xB3151E,
            ok = 0x3A3A3A, warn = 0xA83800, warnContainer = 0xFFE6D6, error = 0xB3151E,
            errorContainer = 0xFDE4E4, logo = 0x0D0D0D, onError = 0xFFFFFF,
        ),
        dark = palette(
            paper = 0x000000, surface = 0x121212, ink = 0xF5F5F5, muted = 0xB0B0B0, rule = 0x2C2C2C,
            strong = 0x7A7A7A, accent = 0xF5F5F5, onAccent = 0x0D0D0D, quiet = 0x1F1F1F,
            head = 0x000000, headText = 0xF5F5F5, headSoft = 0xB0B0B0, headLine = 0x3A3A3A,
            headOk = 0xF5F5F5, headWarn = 0xFFA063, headDanger = 0xFFAAA6,
            ok = 0xCFCFCF, warn = 0xFFA063, warnContainer = 0x3A1A05, error = 0xFFAAA6,
            errorContainer = 0x3F1A19, logo = 0xF5F5F5, onError = 0x000000,
        ),
    ),
    Telegraph(
        "telegraph", "Telegraph", "Yellow form, typewriter letters",
        cornerDp = 0, rule = RuleStyle.Dashed, mono = true,
        light = palette(
            paper = 0xF6E7A8, surface = 0xFDF4C9, ink = 0x1D1A10, muted = 0x574F33, rule = 0xBFAE6C,
            strong = 0x7D7142, accent = 0x1D1A10, onAccent = 0xFDF4C9, quiet = 0xEAD98F,
            head = 0x1D1A10, headText = 0xFFE26B, headSoft = 0xDCCB86, headLine = 0x8F8145,
            headOk = 0xB9E6A8, headWarn = 0xFFC66B, headDanger = 0xFFB3A0,
            ok = 0x2C5A22, warn = 0x7A3A00, warnContainer = 0xFFD592, error = 0x96200F,
            errorContainer = 0xF8CDB0, logo = 0xFFE26B, onError = 0xF6E7A8,
        ),
        dark = palette(
            paper = 0x14120B, surface = 0x201D12, ink = 0xF4E8B9, muted = 0xC4B98C, rule = 0x484228,
            strong = 0x8A7F55, accent = 0xFFE26B, onAccent = 0x1D1A10, quiet = 0x2E2A1A,
            head = 0x0B0A06, headText = 0xFFE26B, headSoft = 0xDCCB86, headLine = 0x8F8145,
            headOk = 0xB9E6A8, headWarn = 0xFFC66B, headDanger = 0xFFB3A0,
            ok = 0xB9E6A8, warn = 0xFFB35C, warnContainer = 0x3D2708, error = 0xFFB3A0,
            errorContainer = 0x45201A, logo = 0xFFE26B, onError = 0x14120B,
        ),
    ),
    Postbox(
        "postbox", "Postbox", "Letterbox red on top, neutral below",
        cornerDp = 4, rule = RuleStyle.None, heavy = true,
        light = palette(
            paper = 0xFFFFFF, surface = 0xF5F2F0, ink = 0x1C1716, muted = 0x625855, rule = 0xD9D2CF,
            strong = 0x877C78, accent = 0x1C1716, onAccent = 0xFFFFFF, quiet = 0xEFEAE8,
            head = 0xB3131B, headText = 0xFFFFFF, headSoft = 0xFFE1DF, headLine = 0xE79A9D,
            headOk = 0xC9F5D6, headWarn = 0xFFE08F, headDanger = 0xFFFFFF,
            ok = 0x1F6338, warn = 0x7A4A00, warnContainer = 0xFFEECB, error = 0xA3121A,
            errorContainer = 0xFBE1E0, logo = 0xFFFFFF, onError = 0xFFFFFF,
        ),
        dark = palette(
            paper = 0x181312, surface = 0x251E1C, ink = 0xF7F0ED, muted = 0xC6B9B4, rule = 0x463B38,
            strong = 0x8F817C, accent = 0xF7F0ED, onAccent = 0x1C1716, quiet = 0x332A27,
            head = 0x7F0F16, headText = 0xFFFFFF, headSoft = 0xFFD9D6, headLine = 0xC97F84,
            headOk = 0xC9F5D6, headWarn = 0xFFE08F, headDanger = 0xFFFFFF,
            ok = 0x9FDCB2, warn = 0xFFCF7D, warnContainer = 0x3B2A10, error = 0xFFB3AC,
            errorContainer = 0x4A1F1D, logo = 0xFFFFFF, onError = 0x181312,
        ),
    );

    fun palette(dark: Boolean): Palette = if (dark) this.dark else light

    companion object {
        /** The default when nothing was chosen, or when a later version chose a theme this one does not have. */
        fun byId(id: String?): Look = entries.firstOrNull { it.id == id } ?: Register
    }
}
