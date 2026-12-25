package dev.recapito.app.ui.components

import android.animation.ValueAnimator
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.tappableElement
import androidx.compose.foundation.layout.windowInsetsPadding
import androidx.compose.material3.MaterialTheme
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableLongStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.runtime.withFrameNanos
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clipToBounds
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.Path
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.graphics.luminance
import androidx.compose.ui.layout.onSizeChanged
import androidx.compose.ui.platform.LocalDensity
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.compose.LocalLifecycleOwner
import androidx.lifecycle.repeatOnLifecycle
import java.time.LocalDate
import java.time.Month
import kotlin.math.PI
import kotlin.math.ceil
import kotlin.math.cos
import kotlin.math.floor
import kotlin.math.max
import kotlin.math.min
import kotlin.math.roundToInt
import kotlin.math.sin
import kotlin.random.Random

/** Snow from 1 December to 6 January, by the phone's clock. */
fun inSnowSeason(day: LocalDate): Boolean =
    day.month == Month.DECEMBER || (day.month == Month.JANUARY && day.dayOfMonth <= 6)

/** Text can sit on the drift, so each drift keeps it readable: pale in light, slate in dark. */
enum class SnowColors(val flake: Color, val drift: Color, val glint: Color) {
    Light(Color(0xFFA3B8D1), Color(0xFFD6DFE9), Color(0xFFFFFFFF)),
    Dark(Color(0x99FFFFFF), Color(0xFF384250), Color(0x4DFFFFFF)),
}

/** A number in [0, 1) that is always the same for the same place, so the texture of the snow does not flicker. */
private fun grain(place: Float): Float {
    val n = sin(place * 127.1 + 3.7) * 43758.5453
    return (n - floor(n)).toFloat()
}

class Flake(var x: Float, var y: Float, val r: Float, val speed: Float, val phase: Float)

/**
 * Falling flakes and the snow they leave along the bottom edge, in dp. It only does the arithmetic; [Snow]
 * draws it. The web app has the same rules in snowfall.ts.
 */
class Snowfall(val width: Float, val height: Float, before: Snowfall? = null, private val random: Random = Random.Default) {
    val flakes: MutableList<Flake> =
        MutableList(min(MAX_FLAKES, ceil(width * height / AREA_PER_FLAKE).toInt())) { flake(random.nextFloat() * height) }

    /** Snow depth every [COLUMN] dp, from the left edge to past the right one. A resized window keeps what it had. */
    val depth = FloatArray(ceil(width / COLUMN).toInt() + 1) { before?.depthAt(it * COLUMN / width * before.width) ?: 0f }
    private var time = 0f

    // Bigger flakes look nearer, so they also fall faster.
    private fun flake(y: Float): Flake {
        val size = random.nextFloat()
        return Flake(random.nextFloat() * width, y, 1f + size * 2f, 28f + size * 42f, random.nextFloat() * 2f * PI.toFloat())
    }

    fun depthAt(x: Float): Float = depth[(x / COLUMN).roundToInt().coerceIn(depth.indices)]

    // Where the snow stops growing: uneven, so that a full drift is not a flat bar.
    private fun limitAt(x: Float) = MAX_DEPTH * (0.72f + 0.18f * sin(x / 97f) + 0.1f * sin(x / 41f + 2f))

    fun step(seconds: Float) {
        time += seconds
        for (i in flakes.indices) {
            val f = flakes[i]
            f.y += f.speed * seconds
            f.x += sin(time * 0.9f + f.phase) * 14f * seconds
            if (f.y < height - depthAt(f.x)) continue
            settle(f)
            flakes[i] = flake(-4f)
        }
    }

    private fun settle(f: Flake) {
        val from = max(0, ceil((f.x - SPREAD) / COLUMN).toInt())
        val to = min(depth.lastIndex, floor((f.x + SPREAD) / COLUMN).toInt())
        for (i in from..to) {
            val x = i * COLUMN
            val near = (1f + cos(PI.toFloat() * (x - f.x) / SPREAD)) / 2f
            // Less and less sticks as the snow gets near its limit.
            val room = max(0f, 1f - depth[i] / limitAt(x))
            depth[i] += f.r * 1.3f * near * room
        }
    }

    companion object {
        /** The deepest the snow at the bottom gets. */
        const val MAX_DEPTH = 32f
        const val COLUMN = 4f
        // How far to each side a landed flake spreads.
        private const val SPREAD = 24f
        private const val AREA_PER_FLAKE = 11_000f
        private const val MAX_FLAKES = 110
    }
}

// About 30 pictures a second: enough for slow flakes, and easier on the battery than every frame.
private const val FRAME_NANOS = 30_000_000L

/** The seasonal snow. It goes behind the screens, so it never covers text or takes a tap. */
@Composable
fun Snow() {
    val density = LocalDensity.current.density
    val colors = if (MaterialTheme.colorScheme.background.luminance() > 0.5f) SnowColors.Light else SnowColors.Dark
    val lifecycle = LocalLifecycleOwner.current.lifecycle
    var snow by remember { mutableStateOf<Snowfall?>(null) }
    var moving by remember { mutableStateOf(false) }
    // Read only while drawing, so a frame redraws this canvas and nothing else.
    var frame by remember { mutableLongStateOf(0L) }
    LaunchedEffect(lifecycle) {
        lifecycle.repeatOnLifecycle(Lifecycle.State.STARTED) {
            // Off in the accessibility settings and in battery saver.
            moving = ValueAnimator.areAnimatorsEnabled()
            var last = withFrameNanos { it }
            while (moving) withFrameNanos { now ->
                if (now - last < FRAME_NANOS) return@withFrameNanos
                snow?.step(min((now - last) / 1e9f, 0.1f))
                last = now
                frame = now
            }
        }
    }
    val drift = remember { Path() }
    // The snow settles on top of navigation buttons; the thin gesture bar needs no room.
    Canvas(
        Modifier.fillMaxSize().windowInsetsPadding(WindowInsets.tappableElement).clipToBounds().graphicsLayer()
            .onSizeChanged { if (it.width > 0 && it.height > 0) snow = Snowfall(it.width / density, it.height / density, snow) },
    ) {
        val s = snow
        if (!moving || frame == 0L || s == null) return@Canvas
        for (f in s.flakes) drawCircle(colors.flake, f.r * density, Offset(f.x * density, f.y * density))
        // Round puffs along the top make an uneven, soft edge; a plain line looks like water.
        drift.rewind()
        drift.moveTo(0f, size.height)
        s.depth.forEachIndexed { i, d -> drift.lineTo(i * Snowfall.COLUMN * density, size.height - d * density) }
        drift.lineTo(s.depth.lastIndex * Snowfall.COLUMN * density, size.height)
        drift.close()
        drawPath(drift, colors.drift)
        fun dot(color: Color, x: Float, up: Float, r: Float) = drawCircle(color, r * density, Offset(x * density, size.height - up * density))
        s.depth.forEachIndexed { i, d -> dot(colors.drift, i * Snowfall.COLUMN, d, min(d, 1f + 3f * grain(i.toFloat()))) }
        s.depth.forEachIndexed { i, d ->
            if (d > 4f) dot(colors.glint, (i + grain(i + 0.5f)) * Snowfall.COLUMN, d * grain(i + 0.25f), 0.5f + 0.7f * grain(i.toFloat()))
        }
    }
}
