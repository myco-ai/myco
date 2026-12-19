package dev.myco.android

import android.content.ContentValues
import android.graphics.Bitmap
import android.graphics.BitmapFactory
import android.graphics.Canvas
import android.graphics.Color
import android.graphics.Paint
import android.graphics.Rect
import android.os.ParcelFileDescriptor
import android.provider.MediaStore
import android.util.Base64
import android.view.View
import android.view.ViewGroup
import android.view.accessibility.AccessibilityNodeInfo
import android.view.inspector.WindowInspector
import android.widget.VideoView
import androidx.activity.compose.setContent
import androidx.compose.runtime.*
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.semantics.SemanticsProperties
import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.lifecycle.Lifecycle
import androidx.test.platform.app.InstrumentationRegistry
import dev.myco.chat.ChatScreen
import dev.myco.conversation.ConversationController
import dev.myco.model.*
import dev.myco.storage.DeviceStore
import dev.myco.ui.MycoTheme
import dev.myco.workspace.WorkspaceScreen
import java.io.File
import java.time.Instant
import java.util.UUID
import kotlinx.coroutines.*
import org.junit.Assert.*
import org.junit.Rule
import org.junit.Test

/**
 * Native state and storage with an isolated, controlled Hub; no real task or cloud session is
 * opened.
 */
class IOSAlignmentJourneyTest {
    @get:Rule val app = createAndroidComposeRule<NativeJourneyActivity>()
    private val id = "align" + UUID.randomUUID().toString().replace("-", "")
    private val preferences = mutableStateOf(AppPreferences("light", "en"))
    private val selected =
        mutableStateOf(Workspace(id, "Design studio", "https://demo.example/w/studio"))
    private val other = Workspace(id + "b", "Other studio", "https://demo.example/w/other")

    private fun workspace(hub: Server, store: ConversationStore = DeviceStore(app.activity)) {
        hub.language = preferences.value.language
        app.runOnUiThread {
            app.activity.setContent {
                val p = preferences.value
                val current = selected.value
                key(current.id, p) {
                    MycoTheme(preferences = p) {
                        WorkspaceScreen(
                            current,
                            hub,
                            store,
                            listOf(
                                Workspace(id, "Design studio", "https://demo.example/w/studio"),
                                other,
                            ),
                            { selected.value = it },
                            {},
                            {},
                            { _, _ -> },
                            {},
                        )
                    }
                }
            }
        }
        app.waitUntil(10_000) {
            app.onAllNodesWithText(if (preferences.value.language == "zh") "设计助手" else "Alpha")
                .fetchSemanticsNodes()
                .isNotEmpty()
        }
    }

    private fun openIconEditor() {
        app.onNodeWithText("Design studio").performClick()
        app.waitUntil(5_000) {
            app.onAllNodes(hasText("Workspace icon") and isEnabled()).fetchSemanticsNodes().size ==
                1
        }
        app.onNodeWithText("Workspace icon").assertIsEnabled().performClick()
    }

    private lateinit var controller: ConversationController

    private fun chat(hub: Server) {
        hub.language = preferences.value.language
        val previous = if (::controller.isInitialized) controller else null
        app.runOnUiThread {
            app.activity.setContent {
                val p = preferences.value
                key(p) {
                    val scope = rememberCoroutineScope()
                    MycoTheme(preferences = p) {
                        controller = remember {
                            ConversationController(
                                hub,
                                "@console:person",
                                "alpha",
                                "$id:alpha",
                                DeviceStore(app.activity),
                                scope,
                            )
                        }
                        ChatScreen(
                            controller,
                            if (p.language == "zh") "设计助手" else "Design assistant",
                            {},
                            {},
                            {},
                        )
                    }
                }
            }
        }
        app.waitUntil(10_000) {
            ::controller.isInitialized &&
                controller !== previous &&
                !controller.state.value.stale &&
                controller.state.value.loaded &&
                controller.state.value.agentStatus != null
        }
    }

    private fun clean() = runBlocking {
        DeviceStore(app.activity).remove(id)
        DeviceStore(app.activity).remove(id + "b")
    }

    private fun findText(node: AccessibilityNodeInfo?, text: String): AccessibilityNodeInfo? {
        if (node == null) return null
        if (
            node.text?.toString() == text ||
                node.contentDescription?.toString()?.let {
                    it == text || it.startsWith("$text,")
                } == true
        )
            return node
        for (i in 0 until node.childCount) findText(node.getChild(i), text)?.let {
            return it
        }
        return null
    }

    @Test
    fun typingKeepsTheHistoryBeingReadInPlace() {
        val hub =
            Server().apply {
                messages =
                    (0..30).map { n ->
                        Message(
                            "m$n",
                            "alpha",
                            "@console:person",
                            body = "History note $n",
                            type = "note",
                            status = "done",
                            createdAt = Instant.now().minusSeconds((100 - n).toLong()).toString(),
                        )
                    }
            }
        try {
            chat(hub)
            app.onNodeWithTag("chat_messages", useUnmergedTree = true).performScrollToIndex(25)
            val history = app.onNodeWithTag("chat_messages", useUnmergedTree = true)
            val before =
                history
                    .fetchSemanticsNode()
                    .config[SemanticsProperties.VerticalScrollAxisRange]
                    .value()
            assertTrue("The scroll must expose older history before typing", before > 0f)
            app.onNodeWithContentDescription("Latest messages").assertIsDisplayed()
            repeat(15) { app.onNode(hasSetTextAction()).performTextInput("Draft $it ") }
            val after =
                history
                    .fetchSemanticsNode()
                    .config[SemanticsProperties.VerticalScrollAxisRange]
                    .value()
            assertEquals("Typing must retain the history scroll position", before, after, 1f)
            app.onNode(hasSetTextAction()).assertTextContains("Draft 14", substring = true)
        } finally {
            clean()
        }
    }

    @Test
    fun aWorkspacePhotoUsesTheSystemPickerAndIsStoredAsASmallSquare() {
        val name = "myco-photo-${UUID.randomUUID()}.png"
        val resolver = app.activity.contentResolver
        val uri =
            resolver.insert(
                MediaStore.Downloads.EXTERNAL_CONTENT_URI,
                ContentValues().apply {
                    put(MediaStore.MediaColumns.DISPLAY_NAME, name)
                    put(MediaStore.MediaColumns.MIME_TYPE, "image/png")
                },
            )!!
        val automation = InstrumentationRegistry.getInstrumentation().uiAutomation
        try {
            val image = Bitmap.createBitmap(400, 200, Bitmap.Config.ARGB_8888)
            val canvas = Canvas(image)
            canvas.drawColor(Color.RED)
            canvas.drawRect(200f, 0f, 400f, 200f, Paint().apply { color = Color.BLUE })
            resolver.openOutputStream(uri)!!.use {
                image.compress(Bitmap.CompressFormat.PNG, 100, it)
            }
            workspace(Server())
            openIconEditor()
            app.onNodeWithText("Use a photo").performScrollTo().performClick()
            app.waitUntil(15_000) { findText(automation.rootInActiveWindow, name) != null }
            findText(automation.rootInActiveWindow, "List view")?.let {
                assertTrue(it.performAction(AccessibilityNodeInfo.ACTION_CLICK))
                app.waitUntil(5_000) {
                    findText(automation.rootInActiveWindow, "Grid view") != null
                }
            }
            val target = findText(automation.rootInActiveWindow, name)!!
            val bounds = Rect().also { target.getBoundsInScreen(it) }
            assertTrue(
                "The selected document must have a visible hit target",
                bounds.width() > 0 && bounds.height() > 0,
            )
            android.util.Log.i("MycoPhotoTest", "Selecting document at $bounds")
            ParcelFileDescriptor.AutoCloseInputStream(
                    automation.executeShellCommand(
                        "input tap ${bounds.centerX()} ${bounds.centerY()}"
                    )
                )
                .use { it.readBytes() }
            try {
                app.waitUntil(10_000) {
                    runCatching {
                            app.onAllNodesWithTag("workspace_photo")
                                .fetchSemanticsNodes()
                                .isNotEmpty()
                        }
                        .getOrDefault(false)
                }
            } catch (failure: Throwable) {
                automation.takeScreenshot()?.let { bitmap ->
                    File(app.activity.getExternalFilesDir(null), "photo-picker-debug.png")
                        .outputStream()
                        .use {
                            bitmap.compress(Bitmap.CompressFormat.PNG, 100, it)
                        }
                }
                throw failure
            }
            app.onNodeWithTag("workspace_icon_save").performScrollTo().performClick()
            app.waitUntil(5_000) {
                runBlocking { DeviceStore(app.activity).workspaceUi(id).photo != null }
            }
            val encoded = runBlocking { DeviceStore(app.activity).workspaceUi(id).photo }!!
            val data = Base64.decode(encoded, Base64.NO_WRAP)
            val square = BitmapFactory.decodeByteArray(data, 0, data.size)
            assertEquals(256, square.width)
            assertEquals(256, square.height)
            assertEquals(Color.RED, square.getPixel(20, 128))
            assertEquals(Color.BLUE, square.getPixel(236, 128))
        } finally {
            if (
                automation.rootInActiveWindow?.packageName?.toString()?.contains("documentsui") ==
                    true
            )
                automation.performGlobalAction(
                    android.accessibilityservice.AccessibilityService.GLOBAL_ACTION_BACK
                )
            resolver.delete(uri, null, null)
            clean()
        }
    }

    @Test
    fun rejoiningOneAccountKeepsItsChoicesAndAnotherAccountGetsItsOwnIdentity() {
        val store = DeviceStore(app.activity)
        val first = Workspace(id, "Studio", "https://demo.example/w/team")
        val second = Workspace(id + "b", "Studio", "https://demo.example/w/team")
        val third = Workspace(id + "c", "Studio", "https://demo.example/w/team")
        try {
            runBlocking {
                store.saveJoined(Credentials(first, "fixture-only", "member:one"))
                store.updateWorkspaceUi(first.id) { it.copy(pinned = listOf("alpha"), tint = 4) }
                val same = store.saveJoined(Credentials(third, "fixture-only-new", "member:one"))
                val different =
                    store.saveJoined(Credentials(second, "fixture-only-other", "member:two"))
                assertEquals(first.id, same.workspace.id)
                assertEquals(second.id, different.workspace.id)
                assertEquals(listOf("alpha"), store.workspaceUi(same.workspace.id).pinned)
                assertEquals(WorkspaceUi(), store.workspaceUi(different.workspace.id))
                assertEquals(
                    2,
                    store.workspaces().count { it.id in setOf(first.id, second.id, third.id) },
                )
            }
        } finally {
            clean()
            runBlocking { store.remove(third.id) }
        }
    }

    @Test
    fun pinsSurviveReopeningAndDoNotCrossWorkspaces() {
        val hub = Server()
        try {
            workspace(hub)
            app.onNodeWithText("Alpha").performTouchInput { longClick() }
            app.waitUntil(5_000) {
                app.onAllNodes(hasText("Pin to the top") and isEnabled())
                    .fetchSemanticsNodes()
                    .size == 1
            }
            app.onNodeWithText("Pin to the top").assertIsEnabled().performClick()
            app.waitUntil(5_000) {
                runBlocking { DeviceStore(app.activity).workspaceUi(id).pinned == listOf("alpha") }
            }
            app.runOnUiThread { preferences.value = AppPreferences("dark", "en") }
            app.waitUntil(5_000) {
                app.onAllNodesWithContentDescription("Pinned").fetchSemanticsNodes().isNotEmpty()
            }
            assertTrue(
                app.onNodeWithText("Alpha").getUnclippedBoundsInRoot().top <
                    app.onNodeWithText("Beta").getUnclippedBoundsInRoot().top
            )
            app.onNodeWithContentDescription("Switch workspace").performClick()
            app.onNodeWithTag("switch_${other.id}").performClick()
            app.waitUntil(5_000) { selected.value.id == other.id }
            app.onNodeWithContentDescription("Pinned").assertDoesNotExist()
            app.onNodeWithContentDescription("Switch workspace").performClick()
            app.onNodeWithTag("switch_$id").performClick()
            app.waitUntil(5_000) {
                app.onAllNodesWithContentDescription("Pinned").fetchSemanticsNodes().isNotEmpty()
            }
        } finally {
            clean()
        }
    }

    @Test
    fun workspaceIconEditingWaitsForItsSavedPreferences() {
        val backing = DeviceStore(app.activity)
        val release = CompletableDeferred<Unit>()
        val delayed =
            object : ConversationStore by backing, WorkspaceUiStore {
                override suspend fun workspaceUi(workspace: String): WorkspaceUi {
                    release.await()
                    return backing.workspaceUi(workspace)
                }

                override suspend fun updateWorkspaceUi(
                    workspace: String,
                    change: (WorkspaceUi) -> WorkspaceUi,
                ) = backing.updateWorkspaceUi(workspace, change)
            }
        try {
            runBlocking {
                backing.updateWorkspaceUi(id) { it.copy(pinned = listOf("alpha"), mark = "star") }
            }
            workspace(Server(), delayed)
            app.onNodeWithText("Beta").performTouchInput { longClick() }
            app.onNodeWithText("Pin to the top").assertIsNotEnabled()
            app.onNodeWithText("Cancel").performClick()
            app.onNodeWithText("Design studio").performClick()
            app.onNodeWithText("Workspace icon").assertIsNotEnabled()
            release.complete(Unit)
            app.waitUntil(5_000) {
                app.onAllNodes(hasText("Workspace icon") and isEnabled())
                    .fetchSemanticsNodes()
                    .size == 1
            }
            app.onNodeWithText("Workspace icon").performClick()
            app.onNodeWithTag("workspace_mark_leaf").performClick()
            app.onNodeWithTag("workspace_icon_save").performScrollTo().performClick()
            app.waitUntil(5_000) { runBlocking { backing.workspaceUi(id).mark == "leaf" } }
            assertEquals(listOf("alpha"), runBlocking { backing.workspaceUi(id).pinned })
        } finally {
            release.complete(Unit)
            clean()
        }
    }

    @Test
    fun workspaceIdentityIsSavedWithItsExistingPins() {
        try {
            runBlocking {
                DeviceStore(app.activity).updateWorkspaceUi(id) {
                    it.copy(pinned = listOf("alpha"))
                }
            }
            workspace(Server())
            openIconEditor()
            app.onNodeWithTag("workspace_tint_3").performClick()
            app.onNodeWithTag("workspace_mark_leaf").performClick()
            app.onNodeWithTag("workspace_icon_save").performScrollTo().performClick()
            app.waitUntil(5_000) {
                runBlocking { DeviceStore(app.activity).workspaceUi(id).mark == "leaf" }
            }
            val saved = runBlocking { DeviceStore(app.activity).workspaceUi(id) }
            assertEquals(3, saved.tint)
            assertEquals(listOf("alpha"), saved.pinned)
            assertEquals(
                WorkspaceUi(),
                runBlocking { DeviceStore(app.activity).workspaceUi(other.id) },
            )
        } finally {
            clean()
        }
    }

    @Test
    fun anOfflineOpenTaskDoesNotCaptureTheNextOrdinaryMessage() {
        val hub = Server().apply { offline = true }
        try {
            chat(hub)
            app.onNode(hasSetTextAction()).performTextInput("A separate request")
            app.onNodeWithContentDescription("Send").performClick()
            app.waitUntil(5_000) { hub.sent.isNotEmpty() }
            assertEquals("A separate request", hub.sent.single().body)
            assertEquals(0, hub.steers)
        } finally {
            clean()
        }
    }

    @Test
    fun anAwaySessionIsPointedToAndWakeFootersStayFolded() {
        val hub =
            Server().apply {
                away = true
                messages = cards(false)
            }
        try {
            chat(hub)
            app.onNodeWithTag("task_status").assertIsDisplayed()
            app.onNodeWithText("Open original session").assertIsDisplayed()
            app.onNodeWithTag("chat_messages", useUnmergedTree = true)
                .performScrollToNode(hasText("Wakeup · Daily review"))
            app.onNodeWithText("Wakeup · Daily review", useUnmergedTree = true).assertIsDisplayed()
            assertTrue(
                app.onAllNodesWithText(
                        "Pause: myco wake pause",
                        substring = true,
                        useUnmergedTree = true,
                    )
                    .fetchSemanticsNodes()
                    .isEmpty()
            )
            app.onNodeWithTag("chat_messages", useUnmergedTree = true)
                .performScrollToNode(hasText("Automation · Morning update"))
            app.onNodeWithText("Automation · Morning update", useUnmergedTree = true)
                .assertIsDisplayed()
        } finally {
            clean()
        }
    }

    private fun players(root: View): List<VideoView> =
        when (root) {
            is VideoView -> listOf(root)
            is ViewGroup -> (0 until root.childCount).flatMap { players(root.getChildAt(it)) }
            else -> emptyList()
        }

    private fun player(): VideoView? {
        var result: VideoView? = null
        app.runOnUiThread {
            result = WindowInspector.getGlobalWindowViews().flatMap(::players).firstOrNull()
        }
        return result
    }

    @Test
    fun aHubVideoRendersAFrameAndStopsWhenTheAppBackgrounds() {
        val hub = Server()
        hub.messages =
            listOf(
                Message(
                    "video",
                    "alpha",
                    "@console:person",
                    body = "A short preview",
                    status = "done",
                    attachments =
                        listOf(
                            Attachment("movie", "preview.mp4", hub.video.size.toLong(), "video/mp4")
                        ),
                )
            )
        try {
            chat(hub)
            app.waitUntil(10_000) {
                app.onAllNodesWithContentDescription("Play video")
                    .fetchSemanticsNodes()
                    .isNotEmpty()
            }
            app.onNodeWithTag("video_movie").performClick()
            app.waitUntil(10_000) {
                player()?.isPlaying == true || (player()?.currentPosition ?: 0) > 0
            }
            val playing = player()!!
            assertEquals(1, hub.fileReads)
            app.activityRule.scenario.moveToState(Lifecycle.State.CREATED)
            app.waitUntil(5_000) { !playing.isPlaying }
            app.activityRule.scenario.moveToState(Lifecycle.State.RESUMED)
            app.onNodeWithTag("video_player").assertDoesNotExist()
        } finally {
            clean()
        }
    }

    @Test
    fun capturesTheBilingualWorkspaceAndWakeUpdates() {
        val hub = Server()
        try {
            runBlocking {
                DeviceStore(app.activity).updateWorkspaceUi(id) {
                    it.copy(pinned = listOf("alpha"), tint = 2, mark = "leaf")
                }
            }
            for (language in listOf("zh", "en")) for (theme in listOf("light", "dark")) {
                app.runOnUiThread {
                    preferences.value = AppPreferences(theme, language)
                    selected.value =
                        selected.value.copy(
                            name = if (language == "zh") "设计工作室" else "Design studio"
                        )
                }
                if (theme == "light") workspace(hub)
                else {
                    hub.away = true
                    hub.messages = cards(language == "zh")
                    chat(hub)
                    app.onNodeWithTag("chat_messages", useUnmergedTree = true)
                        .performScrollToNode(
                            hasText(
                                if (language == "zh") "定时唤醒 · 日常检查" else "Wakeup · Daily review"
                            )
                        )
                }
                if (theme == "light")
                    app.waitUntil(5_000) {
                        app.onAllNodesWithContentDescription(
                                if (language == "zh") "已置顶" else "Pinned"
                            )
                            .fetchSemanticsNodes()
                            .isNotEmpty()
                    }
                app.waitForIdle()
                val image = app.onRoot().captureToImage().asAndroidBitmap()
                val folder =
                    File(app.activity.getExternalFilesDir(null), "align-shots").apply { mkdirs() }
                File(folder, "android-alignment-$language-$theme.png").outputStream().use {
                    image.compress(Bitmap.CompressFormat.PNG, 100, it)
                }
                File(folder, "android-alignment-$language-$theme-preview.webp").outputStream().use {
                    image.compress(Bitmap.CompressFormat.WEBP_LOSSY, 65, it)
                }
            }
        } finally {
            clean()
        }
    }

    private fun cards(zh: Boolean): List<Message> {
        val name = if (zh) "日常检查" else "Daily review"
        return listOf(
            Server().task(),
            Message(
                "wake",
                "alpha",
                "alpha",
                automation = "wak_demo",
                status = "done",
                body =
                    """${if(zh)"检查进展，整理下一步。" else "Review progress and plan the next step."}

---
Self wakeup: $name (schedule). Set up for you by coordinator lead (project design).
Next: 2026-12-19T08:00:00Z
Pause: myco wake pause wak_demo
Wake ID: wak_demo
Trigger number: 3
Triggered at: 2026-12-18T08:00:00Z
Content unchanged: false
""",
                createdAt = Instant.now().minusSeconds(1200).toString(),
            ),
            Message(
                "auto",
                "@console:person",
                "alpha",
                body = if (zh) "整理今天的更新。" else "Summarize today's updates.",
                automation = "auto_demo",
                status = "done",
                createdAt = Instant.now().minusSeconds(1200).toString(),
            ),
        )
    }

    private class Server : Hub by DemoHub() {
        val video =
            InstrumentationRegistry.getInstrumentation().context.assets.open("ios-sample.mp4").use {
                it.readBytes()
            }
        var language = "en"
        var offline = false
        var away = false
        var messages: List<Message>? = null
        val sent = mutableListOf<SendRequest>()
        var steers = 0
        var fileReads = 0

        fun task() =
            Message(
                "task",
                "@console:person",
                "alpha",
                status = "acked",
                body = "Review this workspace",
                createdAt = Instant.now().minusSeconds(1800).toString(),
                updatedAt = Instant.now().minusSeconds(1500).toString(),
            )

        override suspend fun whoami() = Whoami(Member(name = "person"))

        override suspend fun overview() =
            Overview(
                listOf(
                    AgentStatus(
                        Agent(
                            "a",
                            "alpha",
                            if (language == "zh") "设计助手" else "Alpha",
                            online = !offline,
                            binding = Binding(harness = "claude-cloud", sessionId = "session_demo"),
                        ),
                        state = if (offline) "offline" else "working",
                        receiving = "session",
                        inboxWait = if (away) "closed" else "open",
                        inboxWaitAt = Instant.now().minusSeconds(1800).toString(),
                    ),
                    AgentStatus(
                        Agent("b", "beta", if (language == "zh") "资料助手" else "Beta", online = true)
                    ),
                )
            )

        override suspend fun recent(query: String) =
            listOf(
                Recent(
                    last =
                        Message(
                            "recent",
                            "@console:person",
                            "beta",
                            body = if (language == "zh") "准备下次发布" else "Design the next release",
                        )
                )
            )

        override suspend fun projects() = emptyList<Project>()

        override suspend fun exchanges(a: String, b: String, before: Long?) =
            MessagePage(messages ?: listOf(task()))

        override suspend fun automationNames() =
            mapOf("auto_demo" to if (language == "zh") "早间更新" else "Morning update")

        override suspend fun trace(id: String, after: Int) = Trace()

        override suspend fun send(request: SendRequest): Message {
            sent += request
            return Message("new", "@console:person", request.to, body = request.body)
        }

        override suspend fun steer(id: String, body: String, attachments: List<String>) {
            steers++
        }

        override suspend fun file(id: String): ByteArray {
            fileReads++
            return video
        }
    }
}
