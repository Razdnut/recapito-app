package dev.recapito.app.ui

import android.content.Context
import android.content.Intent
import android.graphics.Bitmap
import android.graphics.BitmapFactory
import android.graphics.ImageDecoder
import android.net.Uri
import android.os.Build
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.gestures.detectTransformGestures
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.systemBarsPadding
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableFloatStateOf
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.unit.dp
import androidx.compose.ui.window.Dialog
import androidx.compose.ui.window.DialogProperties
import dev.recapito.app.RecapitoApp
import dev.recapito.app.model.Attachment
import dev.recapito.app.net.ApiException
import dev.recapito.app.net.LinkPolicy
import dev.recapito.app.net.NotRecapitoException
import dev.recapito.app.net.UnauthorizedException
import dev.recapito.app.ui.components.*
import dev.recapito.app.ui.theme.Spacing
import dev.recapito.app.ui.theme.monoStyle
import java.io.File
import java.io.IOException
import java.util.Locale
import kotlinx.coroutines.CancellationException

sealed interface SaveState {
    data object Saving : SaveState
    data object Saved : SaveState
    data class Failed(val message: String) : SaveState
}

class CannotSaveException : IOException("The chosen place could not be written")

class NotAPictureException : IOException("Not an image this phone can show")

/** What to tell the person when a file cannot be shown or saved. */
fun attachmentFailure(e: Exception): String = when {
    e is UnauthorizedException -> "The server no longer accepts this phone. Pair it again."
    e is NotRecapitoException -> "Something in front of the server answered in its place, such as a proxy's sign-in page. " +
        "Let phones through to /api/v1/attachments/*."
    e is ApiException && e.status == 404 -> "The server no longer keeps this file."
    e is ApiException -> e.message ?: "The server answered ${e.status}."
    e is CannotSaveException -> "The file could not be written there. Check the free space or choose another place."
    e is NotAPictureException -> "This phone cannot show this image. You can still save it."
    e is IOException -> "The file did not arrive from the server. Check your connection."
    else -> "This phone could not read its pairing. Try again."
}

fun fileSize(bytes: Long): String = when {
    bytes < 1024 -> "$bytes B"
    bytes < 1024 * 1024 -> "${(bytes + 512) / 1024} KiB"
    else -> String.format(Locale.ROOT, "%.1f MiB", bytes / 1024.0 / 1024.0)
}

private const val MaxPictureSide = 2048

/** By how much to divide an image, in powers of two, so that no side is over [MaxPictureSide]: a small file can hold a huge image. */
internal fun sampleFor(width: Int, height: Int): Int {
    var sample = 1
    while (maxOf(width, height) / sample > MaxPictureSide) sample *= 2
    return sample
}

fun decodePicture(file: File): Bitmap {
    val picture = if (Build.VERSION.SDK_INT >= 28) {
        // Unlike BitmapFactory, this turns a photo the way its camera was held.
        try {
            ImageDecoder.decodeBitmap(ImageDecoder.createSource(file)) { decoder, info, _ ->
                decoder.setTargetSampleSize(sampleFor(info.size.width, info.size.height))
            }
        } catch (e: IOException) {
            null
        }
    } else {
        val o = BitmapFactory.Options().apply { inJustDecodeBounds = true }
        BitmapFactory.decodeFile(file.path, o)
        BitmapFactory.decodeFile(file.path, BitmapFactory.Options().apply { inSampleSize = sampleFor(o.outWidth, o.outHeight) })
    }
    return picture ?: throw NotAPictureException()
}

@Composable
fun Attachments(app: RecapitoApp, ctx: Context, files: List<Attachment>) {
    Column(Modifier.fillMaxWidth().padding(top = Spacing.s).testTag("attachments"), verticalArrangement = Arrangement.spacedBy(Spacing.m)) {
        for (f in files) if (f.url.isEmpty()) KeptFile(app, f) else LinkedFile(ctx, f)
    }
}

@Composable
private fun KeptFile(app: RecapitoApp, f: Attachment) {
    val save = app.saves.collectAsState().value[f.id]
    var noPicker by remember { mutableStateOf(false) }
    // The system asks where to put the file, so the app needs no permission for the phone's storage.
    val pick = rememberLauncherForActivityResult(ActivityResultContracts.CreateDocument(f.type.ifEmpty { "application/octet-stream" })) { to ->
        if (to != null) app.saveAttachment(f, to)
    }
    Column(Modifier.fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(Spacing.xs)) {
        if (f.isImage) Picture(app, f)
        Text("${f.name} · ${fileSize(f.size)}", style = monoStyle(13))
        SecondaryButton(if (save == SaveState.Saving) "Saving…" else "Save file", {
            if (save != SaveState.Saving) noPicker = runCatching { pick.launch(f.name) }.isFailure
        }, Modifier.fillMaxWidth().testTag("save_${f.id}"))
        when {
            noPicker -> NoticeBlock("This phone has no app for choosing where to save a file.", NoticeTone.Danger)
            save is SaveState.Failed -> NoticeBlock(save.message, NoticeTone.Danger, Modifier.testTag("save_failed"))
            save == SaveState.Saved -> Text("Saved.", style = MaterialTheme.typography.bodySmall)
        }
    }
}

/** Never loaded by the app: that would tell the host of the address who reads the message and when. */
@Composable
private fun LinkedFile(ctx: Context, f: Attachment) {
    Column(Modifier.fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(Spacing.xs)) {
        Text(f.name, style = monoStyle(13))
        Text("Not on your server: ${f.url}", style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
        if (LinkPolicy.openable(f.url)) SecondaryButton("Open in browser", {
            runCatching { ctx.startActivity(Intent(Intent.ACTION_VIEW, Uri.parse(f.url.trim())).addCategory(Intent.CATEGORY_BROWSABLE)) }
        }, Modifier.fillMaxWidth().testTag("open_attachment"))
    }
}

@Composable
private fun Picture(app: RecapitoApp, f: Attachment) {
    var retry by remember { mutableIntStateOf(0) }
    var picture by remember { mutableStateOf<Read<Bitmap>>(Read.Loading) }
    var large by rememberSaveable { mutableStateOf(false) }
    LaunchedEffect(f.id, retry) {
        picture = Read.Loading
        picture = try {
            Read.Ok(app.loadPicture(f))
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            Read.Failed(attachmentFailure(e))
        }
    }
    when (val p = picture) {
        Read.Loading -> Text("Loading the image…", style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
        is Read.Failed -> NoticeBlock(p.cause, NoticeTone.Warn, Modifier.testTag("picture_failed")) { SecondaryButton("Try again", { retry++ }) }
        is Read.Ok -> {
            val image = remember(p.value) { p.value.asImageBitmap() }
            Image(image, contentDescription = "Image ${f.name}", contentScale = ContentScale.Fit, alignment = Alignment.CenterStart,
                modifier = Modifier.fillMaxWidth().heightIn(max = 320.dp).clickable(onClickLabel = "Enlarge") { large = true }.testTag("picture"))
            if (large) Dialog({ large = false }, DialogProperties(usePlatformDefaultWidth = false)) {
                var scale by remember { mutableFloatStateOf(1f) }
                var offset by remember { mutableStateOf(Offset.Zero) }
                Box(Modifier.fillMaxSize().background(Color.Black)) {
                    Image(image, contentDescription = "Image ${f.name}", contentScale = ContentScale.Fit,
                        modifier = Modifier.fillMaxSize()
                            .pointerInput(Unit) {
                                detectTransformGestures { _, pan, zoom, _ ->
                                    scale = (scale * zoom).coerceIn(1f, 8f)
                                    // Half of what sticks out on each side: the image cannot be dragged off the screen.
                                    val x = size.width * (scale - 1) / 2
                                    val y = size.height * (scale - 1) / 2
                                    offset = Offset((offset.x + pan.x).coerceIn(-x, x), (offset.y + pan.y).coerceIn(-y, y))
                                }
                            }
                            .graphicsLayer { scaleX = scale; scaleY = scale; translationX = offset.x; translationY = offset.y })
                    PrimaryButton("Close", { large = false }, Modifier.align(Alignment.BottomCenter).systemBarsPadding().padding(Spacing.l).testTag("picture_close"))
                }
            }
        }
    }
}
