package dev.myco.chat

import android.graphics.Bitmap
import android.media.MediaMetadataRetriever
import android.widget.MediaController
import android.widget.VideoView
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.outlined.AttachFile
import androidx.compose.material.icons.outlined.PlayCircle
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.unit.dp
import androidx.compose.ui.viewinterop.AndroidView
import androidx.compose.ui.window.Dialog
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.compose.LifecycleEventEffect
import dev.myco.model.Attachment
import dev.myco.ui.words
import java.io.File
import java.util.UUID
import kotlinx.coroutines.*

internal fun isVideo(file: Attachment): Boolean =
    file.contentType.substringBefore(';').startsWith("video/") ||
        file.name.substringAfterLast('.', "").lowercase() in setOf("mp4", "mov", "m4v", "webm")

/** Only authenticated Hub bytes reach the decoder; no URL or credential is passed to a player. */
@Composable
internal fun VideoAttachment(
    file: Attachment,
    load: suspend (Attachment) -> ByteArray,
    openFile: (Attachment) -> Unit,
) {
    val context = LocalContext.current
    val local =
        remember(file.fileId) { File(context.cacheDir, "chat-media/${UUID.randomUUID()}.video") }
    var frame by remember(file.fileId) { mutableStateOf<Bitmap?>(null) }
    var broken by remember(file.fileId) { mutableStateOf(false) }
    var playing by remember(file.fileId) { mutableStateOf(false) }
    var ready by remember(file.fileId) { mutableStateOf(false) }
    val automatic = file.size in 1..(24L * 1024 * 1024)
    LaunchedEffect(file.fileId, file.size) {
        if (automatic)
            try {
                val image =
                    withContext(Dispatchers.IO) {
                        val bytes = load(file)
                        require(bytes.size <= 24 * 1024 * 1024)
                        local.parentFile!!.mkdirs()
                        local.writeBytes(bytes)
                        val retriever = MediaMetadataRetriever()
                        try {
                            retriever.setDataSource(local.absolutePath)
                            retriever.getFrameAtTime(0) ?: error("No preview frame")
                        } finally {
                            retriever.release()
                        }
                    }
                frame = image
                ready = true
            } catch (e: CancellationException) {
                throw e
            } catch (_: Exception) {
                broken = true
                local.delete()
            } finally {
                if (!isActive) local.delete()
            }
    }
    DisposableEffect(local) { onDispose { local.delete() } }
    LifecycleEventEffect(Lifecycle.Event.ON_PAUSE) { playing = false }
    if (broken) {
        AssistChip(
            onClick = { openFile(file) },
            label = { Text(file.name) },
            leadingIcon = { Icon(Icons.Outlined.AttachFile, null) },
        )
        return
    }
    Surface(
        shape = RoundedCornerShape(16.dp),
        modifier =
            Modifier.widthIn(max = 280.dp)
                .fillMaxWidth()
                .aspectRatio(16f / 9f)
                .testTag("video_${file.fileId}")
                .clickable { if (ready) playing = true else if (!automatic) openFile(file) },
    ) {
        Box {
            frame?.let {
                Image(
                    it.asImageBitmap(),
                    null,
                    Modifier.fillMaxSize(),
                    contentScale = ContentScale.Crop,
                )
            }
            if (automatic && !ready)
                CircularProgressIndicator(Modifier.align(Alignment.Center).size(28.dp))
            else
                Icon(
                    Icons.Outlined.PlayCircle,
                    words("播放视频", "Play video"),
                    Modifier.align(Alignment.Center).size(48.dp),
                )
            Text(
                file.name,
                modifier =
                    Modifier.align(Alignment.BottomStart)
                        .fillMaxWidth()
                        .background(Color.Black.copy(alpha = .6f))
                        .padding(8.dp),
                color = Color.White,
                maxLines = 1,
                style = MaterialTheme.typography.labelMedium,
            )
        }
    }
    if (playing)
        Dialog(onDismissRequest = { playing = false }) {
            Surface(shape = RoundedCornerShape(16.dp)) {
                Column(Modifier.fillMaxWidth()) {
                    AndroidView(
                        factory = { ctx ->
                            VideoView(ctx).apply {
                                setVideoPath(local.absolutePath)
                                setMediaController(
                                    MediaController(ctx).also { it.setAnchorView(this) }
                                )
                                setOnPreparedListener { start() }
                                setOnErrorListener { _, _, _ ->
                                    broken = true
                                    playing = false
                                    true
                                }
                            }
                        },
                        onRelease = { it.stopPlayback() },
                        modifier =
                            Modifier.fillMaxWidth().aspectRatio(16f / 9f).testTag("video_player"),
                    )
                    TextButton(onClick = { playing = false }) { Text(words("关闭", "Close")) }
                }
            }
        }
}
