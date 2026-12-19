package dev.myco.workspace

import androidx.activity.compose.BackHandler
import androidx.compose.foundation.clickable
import androidx.compose.foundation.combinedClickable
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.rememberScrollState
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.outlined.ArrowBack
import androidx.compose.material.icons.outlined.*
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalFocusManager
import androidx.compose.ui.platform.LocalSoftwareKeyboardController
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.compose.LocalLifecycleOwner
import androidx.lifecycle.repeatOnLifecycle
import dev.myco.chat.ChatScreen
import dev.myco.chat.Markdown
import dev.myco.conversation.ChatOrder
import dev.myco.conversation.ConversationController
import dev.myco.conversation.ConversationFilter
import dev.myco.conversation.ConversationLists
import dev.myco.conversation.CreationController
import dev.myco.conversation.WakeMessages
import dev.myco.model.*
import dev.myco.network.HubClient
import dev.myco.network.PageLinks
import dev.myco.pages.PageNavigation
import dev.myco.pages.PageScreen
import dev.myco.ui.*
import kotlinx.coroutines.*
import kotlinx.serialization.json.*

@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun WorkspaceScreen(
    workspace: Workspace,
    hub: Hub,
    conversations: ConversationStore,
    all: List<Workspace>,
    switch: (Workspace) -> Unit,
    addWorkspace: () -> Unit,
    settings: () -> Unit,
    openFile: (Hub, Attachment) -> Unit,
    export: (String) -> Unit,
) {
    var tab by rememberSaveable(workspace.id) { mutableIntStateOf(0) }
    var route by rememberSaveable(workspace.id) { mutableStateOf("") }
    var selectedProject by rememberSaveable(workspace.id) { mutableStateOf<String?>(null) }
    var who by remember(workspace.id) { mutableStateOf<Whoami?>(null) }
    var overview by remember(workspace.id) { mutableStateOf(Overview()) }
    var recent by remember(workspace.id) { mutableStateOf<List<Recent>>(emptyList()) }
    var projects by remember(workspace.id) { mutableStateOf<List<Project>>(emptyList()) }
    var error by remember(workspace.id) { mutableStateOf<String?>(null) }
    var loaded by remember(workspace.id) { mutableStateOf(false) }
    var workspaceMenu by remember { mutableStateOf(false) }
    var query by rememberSaveable { mutableStateOf("") }
    var chatFilter by rememberSaveable(workspace.id) { mutableStateOf(ConversationFilter.All) }
    var refresh by remember { mutableIntStateOf(0) }
    var failures by remember { mutableIntStateOf(0) }
    val lifecycle = LocalLifecycleOwner.current.lifecycle
    val scope = rememberCoroutineScope()
    val context = LocalContext.current.applicationContext
    val uiStore = conversations as? WorkspaceUiStore
    var uiChoices by remember(workspace.id) { mutableStateOf(WorkspaceUi()) }
    var uiReady by remember(workspace.id) { mutableStateOf(uiStore == null) }
    var chooseWorkspace by remember { mutableStateOf(false) }
    var editIcon by remember { mutableStateOf(false) }
    var chatMenu by remember { mutableStateOf<AgentStatus?>(null) }
    var opening by rememberSaveable(workspace.id) { mutableStateOf<String?>(null) }
    LaunchedEffect(workspace.id, refresh) {
        uiReady = false
        try {
            uiChoices = uiStore?.workspaceUi(workspace.id) ?: WorkspaceUi()
            uiReady = true
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            error = e.message ?: "Could not read local preferences"
        }
    }
    LaunchedEffect(route) {
        if (route.isEmpty() && opening != null) {
            delay(600)
            opening = null
        }
    }
    val creationStore = conversations as? CreationStore
    val creators =
        remember(workspace.id, hub, creationStore) { mutableMapOf<String, CreationController>() }
    val focus = LocalFocusManager.current
    val keyboard = LocalSoftwareKeyboardController.current
    var openedPage by remember(workspace.id) { mutableStateOf<JsonElement?>(null) }
    var pageNavigation by remember(workspace.id) { mutableStateOf(PageNavigation()) }
    var pageLoad by remember(workspace.id) { mutableStateOf<Job?>(null) }
    var pageFailure by remember(workspace.id) { mutableStateOf<String?>(null) }
    var pageRequest by remember(workspace.id) { mutableLongStateOf(0) }
    fun closePage() {
        pageRequest++
        pageLoad?.cancel()
        openedPage = null
    }
    LaunchedEffect(route) { closePage() }
    val openPageLink: (String) -> Boolean = { link ->
        val target = PageLinks.parse(link, workspace.url)
        if (target == null || hub !is HubClient) false
        else {
            focus.clearFocus()
            keyboard?.hide()
            val request = ++pageRequest
            pageNavigation = PageNavigation(target.fragment, request)
            pageLoad?.cancel()
            if (openedPage?.jsonObject?.get("id")?.jsonPrimitive?.content != target.pageId) {
                openedPage = null
                pageLoad = scope.launch {
                    try {
                        val found = hub.request("GET", listOf("v1", "pages", target.pageId))
                        if (pageRequest == request) openedPage = found
                    } catch (e: CancellationException) {
                        throw e
                    } catch (e: Exception) {
                        if (pageRequest == request)
                            pageFailure = e.message ?: "Could not open the page"
                    }
                }
            }
            true
        }
    }
    LaunchedEffect(workspace.id, refresh) {
        lifecycle.repeatOnLifecycle(Lifecycle.State.STARTED) {
            while (isActive) {
                try {
                    supervisorScope {
                        val identity = async { who ?: hub.whoami() }
                        val nodes = async { hub.overview() }
                        val chats = async { hub.recent() }
                        val work = async { hub.projects() }
                        who = identity.await()
                        overview = nodes.await()
                        recent = chats.await()
                        projects = work.await()
                    }
                    error = null
                    failures = 0
                } catch (e: CancellationException) {
                    throw e
                } catch (e: Exception) {
                    failures++
                    if (failures > 1 || !loaded) error = e.message ?: "Workspace unavailable"
                }
                loaded = true
                delay(5_000)
            }
        }
    }
    BackHandler(route.isNotEmpty()) {
        route = ""
        selectedProject = null
    }
    val me = who?.sender
    if (route.startsWith("create:") && creationStore != null) {
        val projectMode = route == "create:project"
        val projectName = if (projectMode) null else selectedProject
        val creationKey = if (projectMode) "project" else "chat:${projectName.orEmpty()}"
        val creator =
            creators.getOrPut(creationKey) {
                CreationController(
                    hub,
                    creationStore,
                    "${workspace.id}:create:$creationKey",
                    scope,
                    projectMode,
                    projectName,
                ) {
                    readCreationFile(context, it, (if (projectMode) 20 else 50) * 1024 * 1024)
                }
            }
        BackHandler { route = if (projectName != null) "project:$projectName" else "" }
        CreationScreen(
            creator,
            projectMode,
            projects.firstOrNull { it.name == projectName }?.displayTitle,
            hub,
            overview.agents,
            scope,
            { route = if (projectName != null) "project:$projectName" else "" },
            { draft ->
                scope.launch {
                    if (projectMode && draft.project != null) {
                        val made =
                            try {
                                hub.project(requireNotNull(draft.project))
                            } catch (e: CancellationException) {
                                throw e
                            } catch (_: Exception) {
                                Project(requireNotNull(draft.project), draft.title, draft.body)
                            }
                        projects = projects.filterNot { it.name == made.name } + made
                        route = "project:${made.name}"
                        tab = 1
                    } else if (draft.agent != null) {
                        selectedProject = draft.project
                        route = "chat:${draft.agent}"
                    }
                    if (draft.done) creator.clear()
                    refresh++
                }
            },
        )
        return
    }
    if (route.startsWith("chat:") && me != null) {
        val name = route.removePrefix("chat:")
        val title = overview.agents.firstOrNull { it.agent.name == name }?.agent?.title ?: name
        Box(Modifier.fillMaxSize()) {
            ConversationRoute(
                hub,
                me,
                name,
                workspace.id,
                selectedProject,
                conversations,
                title,
                {
                    route = ""
                    selectedProject = null
                },
                { openFile(hub, it) },
                export,
                { route = "member:$name" },
                openPageLink,
            )
            val page = openedPage
            if (page != null && hub is HubClient) {
                BackHandler { closePage() }
                PageScreen(page, hub, { closePage() }, pageNavigation)
            }
        }
        pageFailure?.let { failure ->
            AlertDialog(
                onDismissRequest = { pageFailure = null },
                title = { Text(words("网页暂时无法打开", "Could not open the page")) },
                text = { Text(failure) },
                confirmButton = {
                    TextButton(onClick = { pageFailure = null }) { Text(words("关闭", "Close")) }
                },
            )
        }
        return
    }
    if (route.startsWith("member:")) {
        val agent = overview.agents.firstOrNull { it.agent.name == route.removePrefix("member:") }
        if (agent != null) {
            MemberScreen(
                agent,
                who,
                hub as? HubClient,
                { route = "" },
                { route = "chat:${agent.agent.name}" },
            )
            return
        }
    }
    if (route.startsWith("project:")) {
        val project = projects.firstOrNull { it.name == route.removePrefix("project:") }
        if (project != null) {
            ProjectScreen(
                project,
                overview.agents,
                { route = "" },
                if (creationStore != null)
                    ({
                        selectedProject = project.name
                        route = "create:chat"
                    })
                else null,
                { name ->
                    selectedProject = project.name
                    route = "chat:$name"
                },
            )
            return
        }
    }
    if (route in setOf("apps", "automations", "workflows") && hub is HubClient) {
        CollectionScreen(route, hub, { route = "" })
        return
    }
    val workEntries =
        listOf(
            Triple("apps", words("应用", "Apps"), Icons.Outlined.GridView),
            Triple("automations", words("自动化", "Automations"), Icons.Outlined.Schedule),
            Triple("workflows", words("工作流", "Workflows"), Icons.Outlined.AccountTree),
        )
    Scaffold(
        topBar = {
            TopAppBar(
                title = {
                    Box {
                        TextButton(onClick = { workspaceMenu = true }) {
                            WorkspaceMark(workspace.id, workspace.name, uiChoices)
                            Spacer(Modifier.width(8.dp))
                            Text(workspace.name, maxLines = 1, overflow = TextOverflow.Ellipsis)
                            Icon(Icons.Outlined.ExpandMore, null, Modifier.size(18.dp))
                        }
                        DropdownMenu(workspaceMenu, { workspaceMenu = false }) {
                            all.forEach { item ->
                                DropdownMenuItem(
                                    text = { Text(item.name) },
                                    onClick = {
                                        workspaceMenu = false
                                        route = ""
                                        switch(item)
                                    },
                                )
                            }
                            if (uiStore != null)
                                DropdownMenuItem(
                                    text = { Text(words("工作区图标", "Workspace icon")) },
                                    enabled = uiReady,
                                    onClick = {
                                        workspaceMenu = false
                                        editIcon = true
                                    },
                                )
                            HorizontalDivider()
                            DropdownMenuItem(
                                text = { Text(words("加入工作区", "Join workspace")) },
                                onClick = {
                                    workspaceMenu = false
                                    addWorkspace()
                                },
                            )
                        }
                    }
                },
                actions = {
                    if (creationStore != null && tab in 0..1)
                        IconButton(
                            onClick = {
                                selectedProject = null
                                route = if (tab == 0) "create:chat" else "create:project"
                            }
                        ) {
                            Icon(
                                Icons.Outlined.Add,
                                if (tab == 0) words("新建会话", "New conversation")
                                else words("新建项目", "New project"),
                            )
                        }
                    IconButton(onClick = { refresh++ }) {
                        Icon(Icons.Outlined.Refresh, words("刷新", "Refresh"))
                    }
                    IconButton(onClick = settings) {
                        Icon(Icons.Outlined.Settings, words("设置", "Settings"))
                    }
                },
            )
        },
        bottomBar = {
            NavigationBar(containerColor = MaterialTheme.colorScheme.surface) {
                if (all.size > 1)
                    IconButton(onClick = { chooseWorkspace = true }) {
                        Icon(Icons.Outlined.SwapHoriz, words("切换工作区", "Switch workspace"))
                    }
                listOf(
                        Triple(words("会话", "Chats"), Icons.Outlined.ChatBubbleOutline, 0),
                        Triple(words("项目", "Projects"), Icons.Outlined.FolderOpen, 1),
                        Triple(words("工作台", "Workbench"), Icons.Outlined.GridView, 2),
                    )
                    .forEach { (label, icon, index) ->
                        NavigationBarItem(
                            selected = tab == index,
                            onClick = {
                                tab = index
                                query = ""
                            },
                            icon = { Icon(icon, null) },
                            label = { Text(label) },
                        )
                    }
            }
        },
    ) { padding ->
        Column(Modifier.fillMaxSize().padding(padding)) {
            error?.let { Problem(it) { refresh++ } }
            OutlinedTextField(
                query,
                { query = it },
                placeholder = { Text(words("搜索", "Search")) },
                leadingIcon = { Icon(Icons.Outlined.Search, null) },
                modifier = Modifier.fillMaxWidth().padding(horizontal = 20.dp, vertical = 8.dp),
                singleLine = true,
                shape = androidx.compose.foundation.shape.RoundedCornerShape(24.dp),
            )
            if (!loaded) {
                LinearProgressIndicator(Modifier.fillMaxWidth())
                return@Column
            }
            when (tab) {
                0 -> {
                    val candidates =
                        overview.agents.filter { !ConversationLists.terminal(it.agent) }
                    Row(
                        Modifier.fillMaxWidth()
                            .horizontalScroll(rememberScrollState())
                            .padding(horizontal = 16.dp),
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                    ) {
                        ConversationFilter.entries.forEach { filter ->
                            FilterChip(
                                selected = chatFilter == filter,
                                onClick = { chatFilter = filter },
                                label = {
                                    Text(
                                        when (filter) {
                                            ConversationFilter.All -> words("全部", "All")
                                            ConversationFilter.NeedsInput ->
                                                words("等你回答", "Needs input")
                                            ConversationFilter.Working -> words("处理中", "Working")
                                            ConversationFilter.Queued -> words("排队中", "Queued")
                                            ConversationFilter.Idle -> words("空闲", "Idle")
                                            ConversationFilter.Offline -> words("离线", "Offline")
                                        }
                                    )
                                },
                            )
                        }
                    }
                    val ordering = recent.mapNotNull { row ->
                        row.participants.firstOrNull { it != me }
                            ?: row.last.let { if (it.from == me) it.to else it.from }
                    }
                    val agents =
                        ChatOrder.order(
                            candidates
                                .sortedBy {
                                    ordering.indexOf(it.agent.name).let { i ->
                                        if (i < 0) Int.MAX_VALUE else i
                                    }
                                }
                                .filter {
                                    (chatFilter == ConversationFilter.All ||
                                        ConversationLists.group(it) == chatFilter) &&
                                        (query.isBlank() ||
                                            (it.agent.title + it.agent.description).contains(
                                                query,
                                                true,
                                            ))
                                },
                            uiChoices.pinned,
                        )
                    if (agents.isEmpty())
                        Empty(
                            if (chatFilter != ConversationFilter.All || query.isNotBlank())
                                words("没有符合条件的会话", "No matching conversations")
                            else words("还没有会话", "No conversations yet"),
                            if (chatFilter != ConversationFilter.All || query.isNotBlank())
                                words("试试其他筛选或搜索", "Try another filter or search")
                            else
                                words(
                                    "点右上角加号，开始新会话",
                                    "Use the plus button to start a conversation",
                                ),
                        )
                    LazyColumn(
                        contentPadding = PaddingValues(horizontal = 12.dp, vertical = 4.dp)
                    ) {
                        items(agents, key = { it.agent.id }) { item ->
                            val last =
                                recent
                                    .firstOrNull { row ->
                                        item.agent.name in row.participants ||
                                            row.last.to == item.agent.name ||
                                            row.last.from == item.agent.name
                                    }
                                    ?.let { it.answer ?: it.last }
                            val wake = last?.let { WakeMessages.parse(it) }
                            val subtitle =
                                wake?.let { words("定时唤醒：${it.name}", "Wakeup: ${it.name}") }
                                    ?: last?.readableBody
                                    ?: item.agent.description
                            Surface(
                                color =
                                    if (opening == item.agent.name)
                                        MaterialTheme.colorScheme.surfaceContainer
                                    else MaterialTheme.colorScheme.surface
                            ) {
                                PersonRow(
                                    item,
                                    subtitle,
                                    item.agent.name in uiChoices.pinned,
                                    if (uiStore != null) ({ chatMenu = item }) else null,
                                ) {
                                    if (me != null) {
                                        opening = item.agent.name
                                        route = "chat:${item.agent.name}"
                                    }
                                }
                            }
                        }
                    }
                }
                1 -> {
                    val filtered = projects.filter {
                        (it.displayTitle + it.goal).contains(query, true)
                    }
                    if (filtered.isEmpty())
                        Empty(
                            words("还没有项目", "No projects yet"),
                            words(
                                "点右上角加号，创建第一个项目",
                                "Use the plus button to create your first project",
                            ),
                        )
                    LazyColumn(contentPadding = PaddingValues(12.dp)) {
                        items(filtered, key = { it.name }) { item ->
                            ListItem(
                                headlineContent = { Text(item.displayTitle) },
                                supportingContent = {
                                    Text(item.goal, maxLines = 2, overflow = TextOverflow.Ellipsis)
                                },
                                leadingContent = { WorkspaceMark(item.name, item.displayTitle) },
                                trailingContent = { Icon(Icons.Outlined.ChevronRight, null) },
                                modifier = Modifier.clickable { route = "project:${item.name}" },
                            )
                        }
                    }
                }
                else ->
                    LazyColumn(
                        contentPadding = PaddingValues(horizontal = 12.dp, vertical = 4.dp)
                    ) {
                        item { Section(words("工作", "Work")) }
                        workEntries.forEach { (id, label, icon) ->
                            item(id) {
                                ListItem(
                                    headlineContent = { Text(label) },
                                    leadingContent = { Icon(icon, null) },
                                    trailingContent = { Icon(Icons.Outlined.ChevronRight, null) },
                                    modifier = Modifier.clickable { route = id },
                                )
                            }
                        }
                        item { Section(words("成员", "Members")) }
                        items(
                            overview.agents.filter {
                                it.agent.kind != "machine" &&
                                    (it.agent.title + it.agent.description).contains(query, true)
                            },
                            key = { it.agent.id },
                        ) { item ->
                            PersonRow(item, item.agent.description) {
                                route = "member:${item.agent.name}"
                            }
                        }
                    }
            }
        }
    }
    if (chooseWorkspace)
        WorkspacePicker(workspace, all, uiStore, { chooseWorkspace = false }) { next ->
            route = ""
            selectedProject = null
            switch(next)
        }
    if (editIcon && uiStore != null)
        WorkspaceIconEditor(workspace, uiChoices, { editIcon = false }) { chosen ->
            uiChoices =
                uiStore.updateWorkspaceUi(workspace.id) {
                    it.copy(tint = chosen.tint, mark = chosen.mark, photo = chosen.photo)
                }
        }
    chatMenu?.let { member ->
        val pinned = member.agent.name in uiChoices.pinned
        AlertDialog(
            onDismissRequest = { chatMenu = null },
            title = { Text(member.agent.title) },
            text = {
                Text(
                    words(
                        "置顶的会话会显示在列表最前面，仅保存在这台设备。",
                        "Pinned conversations appear first and are saved on this device.",
                    )
                )
            },
            confirmButton = {
                TextButton(
                    enabled = uiReady,
                    onClick = {
                        chatMenu = null
                        scope.launch {
                            try {
                                uiChoices =
                                    requireNotNull(uiStore).updateWorkspaceUi(workspace.id) {
                                        it.copy(
                                            pinned =
                                                ChatOrder.pin(member.agent.name, !pinned, it.pinned)
                                        )
                                    }
                            } catch (e: CancellationException) {
                                throw e
                            } catch (e: Exception) {
                                error = "Could not save the pin. Try again."
                            }
                        }
                    },
                ) {
                    Text(if (pinned) words("取消置顶", "Unpin") else words("置顶", "Pin to the top"))
                }
            },
            dismissButton = {
                TextButton(onClick = { chatMenu = null }) { Text(words("取消", "Cancel")) }
            },
        )
    }
}

@Composable
private fun ConversationRoute(
    hub: Hub,
    me: String,
    agent: String,
    workspace: String,
    project: String?,
    store: ConversationStore,
    title: String,
    back: () -> Unit,
    file: (Attachment) -> Unit,
    export: (String) -> Unit,
    settings: () -> Unit,
    openLink: (String) -> Boolean,
) {
    val scope = rememberCoroutineScope()
    val controller =
        remember(hub, me, agent, project) {
            ConversationController(
                hub,
                me,
                agent,
                "$workspace:$agent:${project.orEmpty()}",
                store,
                scope,
                project,
            )
        }
    ChatScreen(controller, title, back, file, export, settings, openLink)
}

@Composable
private fun Section(title: String) {
    Text(
        title,
        style = MaterialTheme.typography.labelLarge,
        color = MaterialTheme.colorScheme.onSurfaceVariant,
        modifier = Modifier.padding(start = 16.dp, top = 24.dp, bottom = 10.dp),
    )
}

@Composable
private fun PersonRow(
    item: AgentStatus,
    subtitle: String,
    pinned: Boolean = false,
    menu: (() -> Unit)? = null,
    click: () -> Unit,
) {
    ListItem(
        headlineContent = {
            Row(verticalAlignment = Alignment.CenterVertically) {
                Text(item.agent.title, maxLines = 1, modifier = Modifier.weight(1f, false))
                if (pinned)
                    Icon(
                        Icons.Outlined.PushPin,
                        words("已置顶", "Pinned"),
                        modifier = Modifier.size(14.dp),
                    )
            }
        },
        supportingContent = {
            Text(subtitle.take(200), maxLines = 2, overflow = TextOverflow.Ellipsis)
        },
        leadingContent = { Mushroom(item.agent.name, working = item.state == "working") },
        trailingContent = {
            Text(
                if (item.agent.online) words("在线", "Online") else words("离线", "Offline"),
                style = MaterialTheme.typography.labelSmall,
                color = MaterialTheme.colorScheme.onSurfaceVariant,
            )
        },
        modifier =
            Modifier.combinedClickable(onClick = click, onLongClick = menu)
                .padding(vertical = 4.dp),
    )
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
private fun ProjectScreen(
    project: Project,
    agents: List<AgentStatus>,
    back: () -> Unit,
    create: (() -> Unit)?,
    chat: (String) -> Unit,
) {
    Scaffold(
        topBar = {
            TopAppBar(
                title = { Text(project.displayTitle) },
                actions = {
                    if (create != null)
                        IconButton(onClick = create) {
                            Icon(Icons.Outlined.Add, words("新建会话", "New conversation"))
                        }
                },
                navigationIcon = {
                    IconButton(onClick = back) {
                        Icon(Icons.AutoMirrored.Outlined.ArrowBack, words("返回", "Back"))
                    }
                },
            )
        }
    ) { padding ->
        LazyColumn(Modifier.padding(padding), contentPadding = PaddingValues(20.dp)) {
            item {
                Text(project.goal, style = MaterialTheme.typography.titleLarge)
                Spacer(Modifier.height(20.dp))
                Markdown(project.brief)
            }
            item { Section(words("一起做这件事", "Working on this")) }
            items(project.members, key = { it.name }) { member ->
                agents
                    .firstOrNull { it.agent.name == member.name }
                    ?.let {
                        PersonRow(it, member.note.ifBlank { it.agent.description }) {
                            chat(member.name)
                        }
                    }
            }
        }
    }
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
private fun MemberScreen(
    status: AgentStatus,
    who: Whoami?,
    hub: HubClient?,
    back: () -> Unit,
    chat: () -> Unit,
) {
    val agent = status.agent
    var model by remember { mutableStateOf(agent.runtime?.model.orEmpty()) }
    var effort by remember { mutableStateOf(agent.runtime?.effort.orEmpty()) }
    var failure by remember { mutableStateOf<String?>(null) }
    var busy by remember { mutableStateOf(false) }
    var saved by remember { mutableStateOf(false) }
    val scope = rememberCoroutineScope()
    Scaffold(
        topBar = {
            TopAppBar(
                title = { Text(agent.title) },
                navigationIcon = {
                    IconButton(onClick = back) {
                        Icon(Icons.AutoMirrored.Outlined.ArrowBack, words("返回", "Back"))
                    }
                },
            )
        }
    ) { padding ->
        Column(
            Modifier.fillMaxSize().padding(padding).padding(24.dp),
            verticalArrangement = Arrangement.spacedBy(16.dp),
        ) {
            Mushroom(agent.name, Modifier.size(72.dp))
            Text(agent.description, style = MaterialTheme.typography.bodyLarge)
            Text(agent.statusText.orEmpty(), color = MaterialTheme.colorScheme.onSurfaceVariant)
            Button(onClick = chat) { Text(words("发消息", "Message")) }
            Text(
                "${agent.binding.environment} · ${agent.runtime?.cli ?: agent.binding.harness}",
                style = MaterialTheme.typography.bodySmall,
            )
            if (
                hub != null &&
                    (who?.canManage == true || who?.member?.id == agent.ownerId) &&
                    status.receiving == "runner"
            ) {
                OutlinedTextField(
                    model,
                    {
                        model = it
                        saved = false
                    },
                    label = { Text(words("模型", "Model")) },
                    modifier = Modifier.fillMaxWidth(),
                )
                OutlinedTextField(
                    effort,
                    {
                        effort = it
                        saved = false
                    },
                    label = { Text(words("推理强度", "Reasoning effort")) },
                    modifier = Modifier.fillMaxWidth(),
                )
                Button(
                    enabled = !busy,
                    onClick = {
                        scope.launch {
                            busy = true
                            try {
                                hub.request(
                                    "PUT",
                                    listOf("v1", "agents", agent.name, "run-settings"),
                                    body =
                                        buildJsonObject {
                                            put("model", model)
                                            put("effort", effort)
                                        },
                                )
                                saved = true
                                failure = null
                            } catch (e: CancellationException) {
                                throw e
                            } catch (e: Exception) {
                                failure = e.message
                            } finally {
                                busy = false
                            }
                        }
                    },
                ) {
                    Text(words("保存", "Save"))
                }
                if (saved)
                    Text(
                        words("下次开始处理任务时生效", "Takes effect on the next task"),
                        style = MaterialTheme.typography.bodySmall,
                    )
            } else
                Text(
                    "${agent.runtime?.model.orEmpty()} ${agent.runtime?.effort.orEmpty()}",
                    style = MaterialTheme.typography.bodySmall,
                )
            failure?.let { Problem(it) }
        }
    }
}
