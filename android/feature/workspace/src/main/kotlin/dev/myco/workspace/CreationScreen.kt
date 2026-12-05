package dev.myco.workspace

import android.content.Intent
import android.net.Uri
import android.provider.OpenableColumns
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.outlined.ArrowBack
import androidx.compose.material.icons.outlined.*
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.unit.dp
import dev.myco.conversation.CreationController
import dev.myco.conversation.CreationRules
import dev.myco.model.*
import dev.myco.ui.words
import kotlinx.coroutines.*
import kotlinx.serialization.decodeFromString

internal suspend fun readCreationFile(
    context: android.content.Context,
    file: CreationFile,
    limit: Int,
): ByteArray =
    withContext(Dispatchers.IO) {
        require(Uri.parse(file.uri).scheme == "content") {
            "Pick a document from the system file picker"
        }
        context.contentResolver.openInputStream(Uri.parse(file.uri))?.use { stream ->
            val buffer = java.io.ByteArrayOutputStream()
            val part = ByteArray(64 * 1024)
            while (true) {
                val size = stream.read(part)
                if (size < 0) break
                require(buffer.size().toLong() + size <= limit) { "This file is too large" }
                buffer.write(part, 0, size)
            }
            buffer.toByteArray()
        } ?: error("Could not read this file. Pick it again from the system file picker.")
    }

@OptIn(ExperimentalMaterial3Api::class)
@Composable
internal fun CreationScreen(
    controller: CreationController,
    projectMode: Boolean,
    projectTitle: String?,
    hub: Hub,
    agents: List<AgentStatus>,
    scope: CoroutineScope,
    back: () -> Unit,
    open: (CreationDraft) -> Unit,
) {
    val state by controller.state.collectAsState()
    val d = state.draft
    val context = LocalContext.current
    var machines by remember { mutableStateOf<List<Machine>>(emptyList()) }
    var info by remember { mutableStateOf<MachineInfo?>(null) }
    var infoError by remember { mutableStateOf<String?>(null) }
    var loading by remember { mutableStateOf(false) }
    var reload by remember { mutableIntStateOf(0) }
    var menu by remember { mutableStateOf("") }
    var pickError by remember { mutableStateOf<String?>(null) }
    var confirmReset by remember { mutableStateOf(false) }
    val chosen = machines.firstOrNull { it.id == d.machine }
    LaunchedEffect(Unit) { controller.load() }
    LaunchedEffect(projectMode, reload) {
        if (!projectMode) {
            try {
                machines = hub.machines()
                if (!state.frozen && d.machine.isBlank())
                    machines
                        .firstOrNull { it.online && it.canSpawn }
                        ?.let { machine -> controller.edit { it.copy(machine = machine.id) } }
            } catch (e: CancellationException) {
                throw e
            } catch (e: Exception) {
                infoError = e.message ?: "Could not load computers"
            }
        }
    }
    LaunchedEffect(d.machine, reload) {
        info = null
        if (!projectMode && d.machine.isNotBlank() && !state.frozen) {
            loading = true
            infoError = null
            try {
                val result = hub.spawn(d.machine, SpawnRequest("info"))
                info =
                    result.info ?: result.reply?.let { HubJson.decodeFromString<MachineInfo>(it) }
                if (result.denied || result.error != null || info == null)
                    error(result.error ?: "Update myco on this computer to start from the phone")
                if (info!!.ais.firstOrNull { it.cli == d.cli }?.state == "missing")
                    info!!
                        .ais
                        .firstOrNull { it.state !in setOf("missing", "signed_out") }
                        ?.let { ai -> controller.edit { it.copy(cli = ai.cli) } }
            } catch (e: CancellationException) {
                throw e
            } catch (e: Exception) {
                info = null
                infoError = e.message ?: "Could not read this computer"
            } finally {
                loading = false
            }
        }
    }
    LaunchedEffect(state.loaded) {
        if (state.loaded && !projectMode && !state.frozen && state.draft.machine.isBlank())
            machines
                .firstOrNull { it.online && it.canSpawn }
                ?.let { controller.edit { d -> d.copy(machine = it.id) } }
    }
    LaunchedEffect(d.done) { if (d.done) open(d) }
    val picker =
        rememberLauncherForActivityResult(ActivityResultContracts.OpenMultipleDocuments()) { uris ->
            scope.launch {
                try {
                    val selected =
                        withContext(Dispatchers.IO) {
                            uris.map { uri ->
                                require(uri.scheme == "content") {
                                    "Choose a document from the system picker"
                                }
                                context.contentResolver.takePersistableUriPermission(
                                    uri,
                                    Intent.FLAG_GRANT_READ_URI_PERMISSION,
                                )
                                var name = "document"
                                var size: Long? = null
                                context.contentResolver
                                    .query(
                                        uri,
                                        arrayOf(OpenableColumns.DISPLAY_NAME, OpenableColumns.SIZE),
                                        null,
                                        null,
                                        null,
                                    )
                                    ?.use { cursor ->
                                        if (cursor.moveToFirst()) {
                                            val ni =
                                                cursor.getColumnIndex(OpenableColumns.DISPLAY_NAME)
                                            if (ni >= 0 && !cursor.isNull(ni))
                                                name = cursor.getString(ni)
                                            val si = cursor.getColumnIndex(OpenableColumns.SIZE)
                                            if (si >= 0 && !cursor.isNull(si))
                                                size = cursor.getLong(si)
                                        }
                                    }
                                require(
                                    size == null ||
                                        size!! <= (if (projectMode) 20L else 50L) * 1024 * 1024
                                ) {
                                    "$name is too large"
                                }
                                CreationFile(
                                    uri.toString(),
                                    name,
                                    context.contentResolver.getType(uri)
                                        ?: "application/octet-stream",
                                )
                            }
                        }
                    if (controller.state.value.frozen) controller.repick(selected)
                    else {
                        val files = controller.state.value.draft.files + selected
                        require(CreationRules.allowedFiles(files)) {
                            "Choose different plain file names"
                        }
                        controller.edit { it.copy(files = files) }
                    }
                    pickError = null
                } catch (e: CancellationException) {
                    throw e
                } catch (e: Exception) {
                    pickError = e.message ?: "Could not read these documents"
                }
            }
        }
    Scaffold(
        topBar = {
            TopAppBar(
                title = {
                    Text(
                        if (projectMode) words("新建项目", "New project")
                        else words("新建会话", "New conversation")
                    )
                },
                navigationIcon = {
                    IconButton(onClick = back) {
                        Icon(Icons.AutoMirrored.Outlined.ArrowBack, words("返回", "Back"))
                    }
                },
            )
        }
    ) { padding ->
        Column(
            Modifier.fillMaxSize()
                .padding(padding)
                .imePadding()
                .verticalScroll(rememberScrollState())
                .padding(20.dp),
            verticalArrangement = Arrangement.spacedBy(16.dp),
        ) {
            if (!state.loaded) {
                CircularProgressIndicator()
                state.error?.let {
                    Text(it)
                    TextButton(onClick = { scope.launch { controller.load() } }) {
                        Text(words("重试", "Retry"))
                    }
                }
                return@Column
            }
            if (projectMode) {
                Text(
                    words(
                        "给项目起个名字，说说要做成什么，再放些资料。",
                        "Name the project, say what it should achieve, and add files to read.",
                    ),
                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                )
                OutlinedTextField(
                    d.title,
                    { title -> controller.edit { it.copy(title = title) } },
                    enabled = !state.frozen,
                    label = { Text(words("名字", "Name")) },
                    singleLine = true,
                    modifier = Modifier.fillMaxWidth().testTag("creation_title"),
                )
            } else {
                Text(
                    projectTitle?.let { words("在「$it」中开始", "Start in “$it”") }
                        ?: words(
                            "选好电脑，发送第一条消息时开始。",
                            "Choose a computer; the first message starts the conversation.",
                        ),
                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                )
                Box {
                    OutlinedButton(
                        onClick = { menu = "computer" },
                        enabled = !state.frozen,
                        modifier = Modifier.fillMaxWidth().testTag("creation_computer"),
                    ) {
                        Icon(Icons.Outlined.Computer, null)
                        Spacer(Modifier.width(8.dp))
                        Text(chosen?.name ?: words("选择电脑", "Choose computer"))
                    }
                    DropdownMenu(menu == "computer", { menu = "" }) {
                        machines.forEach { m ->
                            DropdownMenuItem(
                                text = {
                                    Text(
                                        m.name +
                                            if (!m.online) words(" · 离线", " · Offline")
                                            else if (!m.canSpawn)
                                                words(" · 不能创建", " · Cannot start sessions")
                                            else ""
                                    )
                                },
                                enabled = m.online && m.canSpawn,
                                onClick = {
                                    controller.edit { it.copy(machine = m.id, folder = "") }
                                    menu = ""
                                },
                            )
                        }
                    }
                }
                if (machines.none { it.canSpawn })
                    Text(
                        words(
                            "还没有能开会话的电脑。请先在电脑上连接此工作区。",
                            "No computer can start a conversation yet. Connect a computer to this workspace first.",
                        )
                    )
                if (loading) LinearProgressIndicator(Modifier.fillMaxWidth())
                infoError?.let {
                    Text(creationFailure(it), color = MaterialTheme.colorScheme.error)
                    TextButton(onClick = { reload++ }) { Text(words("刷新电脑", "Refresh computers")) }
                }
                Box {
                    OutlinedButton(
                        onClick = { menu = "ai" },
                        enabled = !state.frozen,
                        modifier = Modifier.fillMaxWidth().testTag("creation_ai"),
                    ) {
                        Text(CreationRules.ais[d.cli] ?: d.cli)
                    }
                    DropdownMenu(menu == "ai", { menu = "" }) {
                        CreationRules.ais.forEach { (cli, label) ->
                            val ai = info?.ais?.firstOrNull { it.cli == cli }
                            DropdownMenuItem(
                                text = {
                                    Text(
                                        label +
                                            when (ai?.state) {
                                                "missing" -> words(" · 未安装", " · Not installed")
                                                "signed_out" -> words(" · 未登录", " · Not signed in")
                                                else -> ""
                                            }
                                    )
                                },
                                onClick = {
                                    controller.edit { it.copy(cli = cli) }
                                    menu = ""
                                },
                            )
                        }
                    }
                }
                OutlinedTextField(
                    d.folder,
                    { path -> controller.edit { it.copy(folder = path) } },
                    enabled = !state.frozen,
                    label = { Text(words("电脑上的文件夹", "Folder on the computer")) },
                    placeholder = {
                        Text(
                            info?.newDir?.let {
                                words("留空，在 $it 下新建", "Leave empty for a new folder in $it")
                            } ?: words("完整路径或 ~/…", "Full path or ~/…")
                        )
                    },
                    supportingText = {
                        if (d.folder.isBlank() && info?.newDir != null)
                            Text(
                                words(
                                    "留空，在 ${info?.newDir} 下新建",
                                    "Leave empty for a new folder in ${info?.newDir}",
                                )
                            )
                    },
                    singleLine = true,
                    modifier = Modifier.fillMaxWidth().testTag("creation_folder"),
                )
                if (!state.frozen) {
                    val folders =
                        (info?.dirs.orEmpty() +
                                agents
                                    .filter { it.agent.machineId == d.machine }
                                    .map { it.agent.binding.workdir })
                            .filter { it.isNotBlank() }
                            .distinct()
                            .take(6)
                    folders.forEach { folder ->
                        TextButton(onClick = { controller.edit { it.copy(folder = folder) } }) {
                            Text(folder, maxLines = 2)
                        }
                    }
                    val ai = info?.ais?.firstOrNull { it.cli == d.cli }
                    if (ai?.state in setOf("missing", "signed_out"))
                        Text(
                            words(
                                "请先在电脑上安装并登录这个 AI。",
                                "Install and sign in to this AI on the computer first.",
                            ),
                            color = MaterialTheme.colorScheme.error,
                        )
                }
            }
            OutlinedTextField(
                d.body,
                { body -> controller.edit { it.copy(body = body) } },
                enabled = !state.frozen,
                label = {
                    Text(
                        if (projectMode) words("要做成什么（选填）", "What it should achieve (optional)")
                        else words("第一条消息", "First message")
                    )
                },
                minLines = 3,
                maxLines = 7,
                modifier = Modifier.fillMaxWidth().testTag("creation_body"),
            )
            d.files.forEachIndexed { index, f ->
                Row(Modifier.fillMaxWidth()) {
                    Text(f.name + if (f.uploaded) " ✓" else "", modifier = Modifier.weight(1f))
                    if (!state.frozen)
                        IconButton(
                            onClick = {
                                controller.edit {
                                    it.copy(files = it.files.filterIndexed { i, _ -> i != index })
                                }
                            }
                        ) {
                            Icon(Icons.Outlined.Close, words("移除文件", "Remove file"))
                        }
                }
            }
            TextButton(
                onClick = { picker.launch(arrayOf("*/*")) },
                enabled =
                    !state.busy &&
                        (!state.frozen || (!d.messageAttempted && d.files.any { !it.uploaded })),
            ) {
                Icon(Icons.Outlined.AttachFile, null)
                Text(
                    if (state.frozen) words("重新选择未上传资料", "Re-pick unfinished files")
                    else words("添加资料", "Add files")
                )
            }
            Text(
                if (projectMode) words("每个文件最多 20 MiB。", "Up to 20 MiB per file.")
                else words("每个文件最多 50 MiB。", "Up to 50 MiB per file."),
                style = MaterialTheme.typography.bodySmall,
            )
            (pickError ?: state.error)?.let {
                Text(
                    creationFailure(it),
                    color = MaterialTheme.colorScheme.error,
                    modifier = Modifier.testTag("creation_error"),
                )
            }
            if (state.unknownSpawn && !state.busy) {
                Text(
                    words(
                        "电脑可能已经建好了会话。刷新后，请在会话列表中确认；不会自动重建。",
                        "The computer may already have created the conversation. Refresh and check the conversation list; it will not be created again automatically.",
                    )
                )
            }
            Button(
                onClick = { scope.launch { controller.run(info, chosen) } },
                enabled =
                    !state.busy &&
                        !state.unknownSpawn &&
                        (state.frozen ||
                            if (projectMode) d.title.isNotBlank()
                            else
                                info != null &&
                                    chosen?.online == true &&
                                    (d.body.isNotBlank() || d.files.isNotEmpty())),
                modifier = Modifier.fillMaxWidth().testTag("creation_submit"),
            ) {
                if (state.busy) {
                    CircularProgressIndicator(
                        Modifier.size(18.dp),
                        strokeWidth = 2.dp,
                        color = MaterialTheme.colorScheme.onPrimary,
                    )
                    Spacer(Modifier.width(8.dp))
                }
                Text(
                    if (state.busy)
                        when {
                            state.phase == "joining" -> words("正在加入项目…", "Joining project…")
                            state.phase == "sending" -> words("正在发送…", "Sending…")
                            state.phase.startsWith("files:") ->
                                words(
                                    "正在上传 ${state.phase.removePrefix("files:")}",
                                    "Uploading ${state.phase.removePrefix("files:")}",
                                )
                            else -> words("正在创建…", "Creating…")
                        }
                    else if (state.frozen) words("继续完成", "Continue")
                    else if (projectMode) words("创建项目", "Create project")
                    else words("开始会话", "Start conversation")
                )
            }
            if (state.frozen && !state.busy && (d.projectMade || d.agent != null))
                TextButton(onClick = { open(d) }) {
                    Text(
                        if (projectMode) words("打开已创建的项目", "Open created project")
                        else words("打开已创建的会话", "Open created conversation")
                    )
                }
            if (state.frozen && !state.busy)
                TextButton(onClick = { confirmReset = true }) {
                    Text(words("放下这次草稿", "Dismiss this draft"))
                }
        }
    }
    if (confirmReset)
        AlertDialog(
            onDismissRequest = { confirmReset = false },
            title = { Text(words("放下这次草稿？", "Dismiss this draft?")) },
            text = {
                Text(
                    words(
                        "已创建的会话、项目和已发送的消息会保留。请求结果未确认时，请先查看列表，避免再次创建。",
                        "Created conversations, projects and sent messages remain. If a request was not confirmed, check the list before creating another.",
                    )
                )
            },
            confirmButton = {
                TextButton(
                    onClick = {
                        confirmReset = false
                        scope.launch { controller.clear() }
                    }
                ) {
                    Text(words("放下草稿", "Dismiss draft"))
                }
            },
            dismissButton = {
                TextButton(onClick = { confirmReset = false }) { Text(words("保留", "Keep")) }
            },
        )
}

@Composable
private fun creationFailure(raw: String): String =
    when (raw) {
        "Could not save the draft" -> words("草稿保存失败，请重试。", raw)
        "Could not read the draft" -> words("草稿读取失败，请重试。", raw)
        "Could not clear the saved draft" -> words("草稿未清除，请重试。", raw)
        "Refresh this computer before starting" -> words("开始前，请刷新这台电脑。", raw)
        "Choose an online computer that can start sessions" -> words("请选择能创建会话的在线电脑。", raw)
        "Install and sign in to this AI on the computer first" -> words("请先在电脑上安装并登录这个 AI。", raw)
        "Choose a folder allowed by this computer" -> words("请选择这台电脑允许的文件夹。", raw)
        "Choose a folder on this computer" -> words("请选择这台电脑上的文件夹。", raw)
        "Use a project name of 1–80 characters" -> words("项目名字请用 1–80 个字符，保持一行。", raw)
        "Use different plain file names for the files",
        "Choose different plain file names" -> words("文件名不能重复，也不能包含文件夹路径。", raw)
        "Pick the unfinished files using the same names" -> words("请重新选择同名的未上传文件。", raw)
        "This file is too large" -> words("文件超过大小上限。", raw)
        "The computer may already have created the conversation. Refresh the list and open it; do not start another copy." ->
            words("电脑可能已经建好了会话，请刷新列表确认，避免重复创建。", raw)
        "Update myco on this computer to start from the phone" ->
            words("请更新这台电脑上的 myco，再从手机创建会话。", raw)
        else -> raw
    }
