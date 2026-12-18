package dev.myco.android

import android.graphics.Bitmap
import android.view.View
import android.view.ViewGroup
import android.view.inspector.WindowInspector
import android.widget.VideoView
import androidx.activity.compose.setContent
import androidx.compose.runtime.*
import androidx.compose.ui.graphics.asAndroidBitmap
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
    @get:Rule val app = createAndroidComposeRule<MainActivity>()
    private val id = "align" + UUID.randomUUID().toString().replace("-", "")
    private val preferences = mutableStateOf(AppPreferences("light", "en"))
    private val selected =
        mutableStateOf(Workspace(id, "Design studio", "https://demo.example/w/studio"))
    private val other = Workspace(id + "b", "Other studio", "https://demo.example/w/other")

    private fun workspace(hub: Server) {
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
                            DeviceStore(app.activity),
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

    private lateinit var controller: ConversationController

    private fun chat(hub: Server) {
        hub.language = preferences.value.language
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
                controller.state.value.loaded &&
                controller.state.value.agentStatus != null
        }
    }

    private fun clean() = runBlocking {
        DeviceStore(app.activity).remove(id)
        DeviceStore(app.activity).remove(id + "b")
    }

    @Test
    fun pinsSurviveReopeningAndDoNotCrossWorkspaces() {
        val hub = Server()
        try {
            workspace(hub)
            app.onNodeWithText("Alpha").performTouchInput { longClick() }
            app.onNodeWithText("Pin to the top").performClick()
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
    fun workspaceIdentityIsSavedWithItsExistingPins() {
        try {
            runBlocking {
                DeviceStore(app.activity).updateWorkspaceUi(id) {
                    it.copy(pinned = listOf("alpha"))
                }
            }
            workspace(Server())
            app.onNodeWithText("Design studio").performClick()
            app.onNodeWithText("Workspace icon").performClick()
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
