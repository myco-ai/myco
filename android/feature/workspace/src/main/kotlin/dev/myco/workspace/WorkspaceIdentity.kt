package dev.myco.workspace

import android.graphics.Bitmap
import android.graphics.BitmapFactory
import android.graphics.Matrix
import android.media.ExifInterface
import android.util.Base64
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.outlined.*
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import dev.myco.conversation.ChatOrder
import dev.myco.model.*
import dev.myco.ui.words
import java.io.ByteArrayOutputStream
import kotlinx.coroutines.*

private val tones =
    listOf(
            0xff5f7662,
            0xff667b90,
            0xff857299,
            0xffa17f57,
            0xff947370,
            0xff688787,
            0xff8c8962,
            0xff777d87,
        )
        .map { Color(it) }
private val marks =
    linkedMapOf(
        "" to Icons.Outlined.FolderOpen,
        "leaf" to Icons.Outlined.Eco,
        "bolt" to Icons.Outlined.Bolt,
        "star" to Icons.Outlined.StarOutline,
        "flame" to Icons.Outlined.LocalFireDepartment,
        "sparkles" to Icons.Outlined.AutoAwesome,
        "globe" to Icons.Outlined.Public,
        "hammer" to Icons.Outlined.Handyman,
        "cube" to Icons.Outlined.ViewInAr,
        "briefcase" to Icons.Outlined.WorkOutline,
        "house" to Icons.Outlined.Home,
        "heart" to Icons.Outlined.FavoriteBorder,
    )

@Composable
internal fun WorkspaceMark(
    id: String,
    name: String,
    choice: WorkspaceUi = WorkspaceUi(),
    size: Dp = 30.dp,
) {
    val photo =
        remember(choice.photo) {
            runCatching {
                choice.photo
                    ?.let { Base64.decode(it, Base64.NO_WRAP) }
                    ?.let { BitmapFactory.decodeByteArray(it, 0, it.size) }
            }
                .getOrNull()
        }
    Box(
        Modifier.size(size)
            .clip(RoundedCornerShape(size * .28f))
            .background(tones[choice.tint?.takeIf { it in 0..7 } ?: ChatOrder.tint(id)]),
        contentAlignment = Alignment.Center,
    ) {
        if (photo != null)
            Image(
                photo.asImageBitmap(),
                words("工作区照片", "Workspace photo"),
                Modifier.fillMaxSize().testTag("workspace_photo"),
            )
        else if (choice.mark.isNotBlank())
            Icon(
                marks[choice.mark] ?: Icons.Outlined.FolderOpen,
                null,
                Modifier.size(size * .6f),
                tint = Color.White,
            )
        else
            Text(
                name.trim().firstOrNull()?.uppercase() ?: "?",
                color = Color.White,
                style =
                    if (size > 48.dp) MaterialTheme.typography.headlineLarge
                    else MaterialTheme.typography.labelMedium,
            )
    }
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
internal fun WorkspacePicker(
    current: Workspace,
    all: List<Workspace>,
    store: WorkspaceUiStore?,
    dismiss: () -> Unit,
    choose: (Workspace) -> Unit,
) {
    var choices by remember { mutableStateOf<Map<String, WorkspaceUi>>(emptyMap()) }
    LaunchedEffect(all) {
        if (store != null)
            choices = all.associate { workspace ->
                workspace.id to
                    runCatching { store.workspaceUi(workspace.id) }.getOrDefault(WorkspaceUi())
            }
    }
    ModalBottomSheet(onDismissRequest = dismiss) {
        Column(
            Modifier.fillMaxWidth()
                .heightIn(max = 560.dp)
                .verticalScroll(rememberScrollState())
                .padding(bottom = 24.dp)
        ) {
            Text(
                words("切换工作区", "Switch workspace"),
                Modifier.padding(20.dp),
                style = MaterialTheme.typography.titleLarge,
            )
            all.forEach { item ->
                ListItem(
                    headlineContent = { Text(item.name) },
                    supportingContent = { item.account?.let { Text(it) } },
                    leadingContent = {
                        WorkspaceMark(item.id, item.name, choices[item.id] ?: WorkspaceUi())
                    },
                    trailingContent = {
                        if (item.id == current.id) Icon(Icons.Outlined.Check, null)
                    },
                    modifier =
                        Modifier.testTag("switch_${item.id}").clickable {
                            dismiss()
                            if (item.id != current.id) choose(item)
                        },
                )
            }
        }
    }
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
internal fun WorkspaceIconEditor(
    workspace: Workspace,
    initial: WorkspaceUi,
    dismiss: () -> Unit,
    save: suspend (WorkspaceUi) -> Unit,
) {
    var choice by remember { mutableStateOf(initial) }
    var busy by remember { mutableStateOf(false) }
    var error by remember { mutableStateOf<String?>(null) }
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    val picker =
        rememberLauncherForActivityResult(ActivityResultContracts.OpenDocument()) { uri ->
            if (uri != null)
                scope.launch {
                    busy = true
                    try {
                        val encoded =
                            withContext(Dispatchers.IO) {
                                require(uri.scheme == "content")
                                val bounds =
                                    BitmapFactory.Options().apply { inJustDecodeBounds = true }
                                context.contentResolver.openInputStream(uri)!!.use {
                                    BitmapFactory.decodeStream(it, null, bounds)
                                }
                                require(bounds.outWidth > 0 && bounds.outHeight > 0) {
                                    "Could not read this picture"
                                }
                                val sample =
                                    BitmapFactory.Options().apply {
                                        inSampleSize =
                                            Integer.highestOneBit(
                                                (maxOf(bounds.outWidth, bounds.outHeight) / 512)
                                                    .coerceAtLeast(1)
                                            )
                                    }
                                val image =
                                    context.contentResolver.openInputStream(uri)!!.use {
                                        BitmapFactory.decodeStream(it, null, sample)
                                    } ?: error("Could not read this picture")
                                val orientation = runCatching {
                                    context.contentResolver.openInputStream(uri)!!.use {
                                        ExifInterface(it)
                                            .getAttributeInt(
                                                ExifInterface.TAG_ORIENTATION,
                                                ExifInterface.ORIENTATION_NORMAL,
                                            )
                                    }
                                }
                                    .getOrDefault(ExifInterface.ORIENTATION_NORMAL)
                                val matrix =
                                    Matrix().apply {
                                        when (orientation) {
                                            ExifInterface.ORIENTATION_ROTATE_90 -> postRotate(90f)
                                            ExifInterface.ORIENTATION_ROTATE_180 -> postRotate(180f)
                                            ExifInterface.ORIENTATION_ROTATE_270 -> postRotate(270f)
                                            ExifInterface.ORIENTATION_FLIP_HORIZONTAL ->
                                                postScale(-1f, 1f)
                                            ExifInterface.ORIENTATION_FLIP_VERTICAL ->
                                                postScale(1f, -1f)
                                            ExifInterface.ORIENTATION_TRANSPOSE -> {
                                                postRotate(90f)
                                                postScale(-1f, 1f)
                                            }
                                            ExifInterface.ORIENTATION_TRANSVERSE -> {
                                                postRotate(270f)
                                                postScale(-1f, 1f)
                                            }
                                        }
                                    }
                                val rotated =
                                    Bitmap.createBitmap(
                                        image,
                                        0,
                                        0,
                                        image.width,
                                        image.height,
                                        matrix,
                                        true,
                                    )
                                val edge = minOf(rotated.width, rotated.height)
                                val square =
                                    Bitmap.createBitmap(
                                        rotated,
                                        (rotated.width - edge) / 2,
                                        (rotated.height - edge) / 2,
                                        edge,
                                        edge,
                                    )
                                val small = Bitmap.createScaledBitmap(square, 256, 256, true)
                                ByteArrayOutputStream().use {
                                    small.compress(Bitmap.CompressFormat.PNG, 100, it)
                                    Base64.encodeToString(it.toByteArray(), Base64.NO_WRAP)
                                }
                            }
                        choice = choice.copy(photo = encoded)
                        error = null
                    } catch (e: CancellationException) {
                        throw e
                    } catch (e: Exception) {
                        error = e.message
                    } finally {
                        busy = false
                    }
                }
        }
    ModalBottomSheet(onDismissRequest = { if (!busy) dismiss() }) {
        Column(
            Modifier.fillMaxWidth()
                .heightIn(max = 650.dp)
                .verticalScroll(rememberScrollState())
                .padding(20.dp),
            verticalArrangement = Arrangement.spacedBy(16.dp),
        ) {
            Text(words("工作区图标", "Workspace icon"), style = MaterialTheme.typography.titleLarge)
            Box(Modifier.fillMaxWidth(), contentAlignment = Alignment.Center) {
                WorkspaceMark(workspace.id, workspace.name, choice, 72.dp)
            }
            Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceEvenly) {
                tones.indices.forEach { index ->
                    Box(
                        Modifier.size(30.dp)
                            .clip(RoundedCornerShape(8.dp))
                            .background(tones[index])
                            .testTag("workspace_tint_$index")
                            .clickable(enabled = !busy) {
                                choice = choice.copy(tint = index, photo = null)
                            },
                        contentAlignment = Alignment.Center,
                    ) {
                        if (choice.tint == index)
                            Icon(
                                Icons.Outlined.Check,
                                null,
                                tint = Color.White,
                                modifier = Modifier.size(18.dp),
                            )
                    }
                }
            }
            marks.entries.chunked(4).forEach { row ->
                Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceEvenly) {
                    row.forEach { (name, icon) ->
                        IconButton(
                            onClick = { choice = choice.copy(mark = name, photo = null) },
                            enabled = !busy,
                            modifier = Modifier.testTag("workspace_mark_${name.ifBlank{"letter"}}"),
                        ) {
                            if (name.isEmpty()) Text(workspace.name.take(1)) else Icon(icon, name)
                        }
                    }
                }
            }
            TextButton(onClick = { picker.launch(arrayOf("image/*")) }, enabled = !busy) {
                Text(words("使用照片", "Use a photo"))
            }
            TextButton(
                onClick = { choice = WorkspaceUi(pinned = initial.pinned) },
                enabled = !busy,
            ) {
                Text(words("恢复默认图标", "Reset icon"))
            }
            error?.let { Text(it, color = MaterialTheme.colorScheme.error) }
            Button(
                onClick = {
                    scope.launch {
                        busy = true
                        try {
                            save(choice)
                            dismiss()
                        } catch (e: CancellationException) {
                            throw e
                        } catch (e: Exception) {
                            error = wordsFallback(e)
                        } finally {
                            busy = false
                        }
                    }
                },
                enabled = !busy,
                modifier = Modifier.fillMaxWidth().testTag("workspace_icon_save"),
            ) {
                Text(words("保存", "Save"))
            }
        }
    }
}

private fun wordsFallback(e: Exception) = e.message ?: "Could not save this icon. Try again."
