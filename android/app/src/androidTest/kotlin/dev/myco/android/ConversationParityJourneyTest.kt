package dev.myco.android

import android.graphics.Bitmap
import android.os.ParcelFileDescriptor
import androidx.compose.runtime.*
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.createAndroidComposeRule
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
 * The real native chat, controller and encrypted preference store, with an isolated Hub fixture.
 */
class ConversationParityJourneyTest {
    @get:Rule(order = 0) val app = createAndroidComposeRule<NativeJourneyActivity>()
    @get:Rule(order = 1) val firstFailure = NativeJourneyFailure()
    private lateinit var controller: ConversationController
    private val show = mutableStateOf(true)
    private val identity = "parity" + UUID.randomUUID().toString().replace("-", "")

    private fun mount(
        hub: ParityHub,
        preferences: State<AppPreferences> = mutableStateOf(AppPreferences("light", "en")),
    ) {
        hub.language = preferences.value.language
        val previous = if (::controller.isInitialized) controller else null
        app.runOnUiThread {
            app.activity.setJourneyContent {
                val p = preferences.value
                key(p) {
                    val scope = rememberCoroutineScope()
                    MycoTheme(preferences = p) {
                        if (show.value) {
                            controller = remember {
                                ConversationController(
                                    hub,
                                    "@console:person",
                                    "agent",
                                    "$identity:agent:${p.language}:${p.appearance}",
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
        }
        app.waitUntil(10_000) {
            ::controller.isInitialized && controller !== previous && controller.state.value.loaded
        }
    }

    private fun shell(command: String): String =
        ParcelFileDescriptor.AutoCloseInputStream(
                InstrumentationRegistry.getInstrumentation()
                    .uiAutomation
                    .executeShellCommand(command)
            )
            .use { it.readBytes().decodeToString().trim() }

    private fun selectOption() {
        val inline = app.onAllNodesWithText("Option 2").fetchSemanticsNodes()
        if (inline.isNotEmpty()) app.onNodeWithText("Option 2").performClick()
        else {
            app.onNodeWithText("Waiting for your answer · View question").performClick()
            app.onNodeWithText("2. Keep the compact layout").performClick()
        }
    }

    @Test
    fun choosingAnAnswerOnlyFillsTheDraftAndSendingAddressesTheOriginalTask() {
        val hub = ParityHub()
        val keyboard = shell("settings get secure show_ime_with_hard_keyboard")
        check(keyboard in listOf("0", "1", "null")) { "Could not read the keyboard test setting" }
        try {
            shell("settings put secure show_ime_with_hard_keyboard 1")
            mount(hub)
            app.onNodeWithTag("question_bar").assertIsDisplayed()
            selectOption()
            app.onNode(hasSetTextAction()).assertTextContains("2")
            assertTrue(hub.steers.isEmpty())
            assertEquals(0, hub.sends)
            app.onNodeWithContentDescription("More").performClick()
            app.onNodeWithText("Stop current task").performClick()
            app.waitUntil(5_000) { hub.stops.isNotEmpty() }
            assertEquals(listOf("new"), hub.stops)
            app.onNode(hasSetTextAction()).assertTextContains("2")
            app.onNodeWithTag("pinned_plan").assertIsDisplayed()
            app.onNode(hasSetTextAction()).performTouchInput { click() }.assertIsFocused()
            app.waitUntil(5_000) {
                app.onAllNodesWithTag("pinned_plan").fetchSemanticsNodes().isEmpty()
            }
            app.onNodeWithTag("usage_bar").assertDoesNotExist()
            app.onNodeWithTag("question_bar").assertIsDisplayed()
            app.onNodeWithContentDescription("Send answer").assertIsDisplayed().performClick()
            app.waitUntil(10_000) { hub.steers.isNotEmpty() }
            assertEquals("old" to "2", hub.steers.single())
            assertEquals(0, hub.sends)
            app.onNodeWithTag("question_bar").assertDoesNotExist()
        } finally {
            try {
                shell(
                    if (keyboard == "null") "settings delete secure show_ime_with_hard_keyboard"
                    else "settings put secure show_ime_with_hard_keyboard $keyboard"
                )
            } finally {
                runBlocking { DeviceStore(app.activity).remove(identity) }
            }
        }
    }

    @Test
    fun anAnswerDraftKeepsItsQuestionBindingAfterTheConversationIsReopened() {
        val hub = ParityHub()
        try {
            mount(hub)
            selectOption()
            app.runOnUiThread { controller.stopPolling() }
            app.waitUntil(5_000) {
                runBlocking {
                    DeviceStore(app.activity).draftState("$identity:agent:en:light").questionId ==
                        "q"
                }
            }
            val previous = controller
            app.runOnUiThread {
                show.value = false
                hub.questionId = "q-new"
            }
            app.waitForIdle()
            app.runOnUiThread { show.value = true }
            app.waitUntil(10_000) {
                controller !== previous &&
                    controller.state.value.loaded &&
                    controller.state.value.messages.any { it.id == "old" && it.asking == "q-new" }
            }
            app.onNode(hasSetTextAction()).assertTextContains("2")
            app.onNodeWithContentDescription("Send answer").performClick()
            app.waitUntil(5_000) { controller.state.value.failure != null }
            assertEquals("2", controller.state.value.draft)
            assertTrue(hub.steers.isEmpty())
            assertEquals(0, hub.sends)
        } finally {
            runBlocking { DeviceStore(app.activity).remove(identity) }
        }
    }

    @Test
    fun aClosedPlanStaysClosedAfterReopeningAndSharedNumbersDoNotRepairAuthentication() {
        val hub = ParityHub(asking = false)
        try {
            mount(hub)
            app.onNodeWithTag("pinned_plan").assertIsDisplayed()
            app.onNodeWithText("Plan · 1 of 2 done").performClick()
            app.onNode(hasText("Check the phone layout") and hasAnyAncestor(isDialog()))
                .assertIsDisplayed()
            app.onNodeWithText("Done").performClick()
            app.onNodeWithContentDescription("Close pinned plan").performClick()
            app.waitUntil(5_000) {
                app.onAllNodesWithTag("pinned_plan").fetchSemanticsNodes().isEmpty()
            }
            assertEquals(
                "new.plan",
                runBlocking { DeviceStore(app.activity).closedPlan("$identity:agent:en:light") },
            )
            val previous = controller
            app.runOnUiThread { show.value = false }
            app.waitForIdle()
            app.runOnUiThread { show.value = true }
            app.waitUntil(5_000) { controller !== previous && controller.state.value.loaded }
            app.onNodeWithTag("pinned_plan").assertDoesNotExist()
            app.waitUntil(10_000) {
                app.onAllNodesWithTag("usage_bar").fetchSemanticsNodes().isNotEmpty()
            }
            app.onNodeWithText("Usage · 5h 10% left · Near limit · Shared account")
                .assertIsDisplayed()
            app.runOnUiThread { hub.quota = hub.quota.copy(status = "auth_required") }
            app.waitUntil(15_000) {
                app.onAllNodesWithText("Usage reference", substring = true)
                    .fetchSemanticsNodes()
                    .isNotEmpty()
            }
            app.onNodeWithTag("usage_bar").performClick()
            app.onNodeWithText("Sign in again on the conversation’s computer").assertIsDisplayed()
            app.onNodeWithText(
                    "Old observation or local authentication needs attention; this is not current availability."
                )
                .assertIsDisplayed()
            app.onNodeWithText("Close").performClick()
            // Cards remain readable and their full source can be inspected.
            app.onNodeWithTag("chat_messages", useUnmergedTree = true)
                .performScrollToNode(hasTestTag("system_GoalNote"))
            app.onNodeWithText("Goal achieved").assertIsDisplayed()
        } finally {
            runBlocking { DeviceStore(app.activity).remove(identity) }
        }
    }

    @Test
    fun theConversationListFiltersByStateAndLeavesTerminalsOut() {
        val hub =
            object : Hub by DemoHub() {
                override suspend fun overview() =
                    Overview(
                        listOf(
                            AgentStatus(Agent("a", "ada", "Ada", online = true), "asking"),
                            AgentStatus(Agent("b", "birch", "Birch", online = true), "working"),
                            AgentStatus(Agent("c", "away", "Away", online = false), "offline"),
                            AgentStatus(
                                Agent(
                                    "t",
                                    "terminal",
                                    "Terminal fixture",
                                    online = true,
                                    binding = Binding("exec"),
                                ),
                                "idle",
                            ),
                        )
                    )
            }
        app.runOnUiThread {
            app.activity.setJourneyContent {
                MycoTheme(preferences = AppPreferences("light", "en")) {
                    WorkspaceScreen(
                        Workspace("fixture", "Workspace", "https://workspace.example"),
                        hub,
                        DemoStore(),
                        emptyList(),
                        {},
                        {},
                        {},
                        { _, _ -> },
                        {},
                    )
                }
            }
        }
        app.waitUntil(10_000) { app.onAllNodesWithText("Ada").fetchSemanticsNodes().isNotEmpty() }
        app.onNodeWithText("Terminal fixture").assertDoesNotExist()
        app.onNodeWithText("Needs input").performClick()
        app.onNodeWithText("Ada").assertIsDisplayed()
        app.onNodeWithText("Birch").assertDoesNotExist()
        app.onNodeWithText("Working").performScrollTo().performClick()
        app.onNodeWithText("Birch").assertIsDisplayed()
        app.onNodeWithText("Ada").assertDoesNotExist()
    }

    @Test
    fun captureTheSameDemoConversationInBothLanguagesAndThemes() {
        val preferences = mutableStateOf(AppPreferences("light", "zh"))
        val hub = ParityHub()
        try {
            mount(hub, preferences)
            val folder =
                File(app.activity.getExternalFilesDir(null), "parity1204-material").apply {
                    mkdirs()
                }
            for (language in listOf("zh", "en")) for (theme in listOf("light", "dark")) {
                app.runOnUiThread {
                    hub.language = language
                    preferences.value = AppPreferences(theme, language)
                }
                app.waitForIdle()
                app.waitUntil(10_000) {
                    controller.state.value.loaded &&
                        controller.state.value.messages.any { it.id == "workflow-$language" }
                }
                app.onNodeWithTag("pinned_plan").assertIsDisplayed()
                app.onNodeWithTag("chat_messages", useUnmergedTree = true)
                    .performScrollToNode(hasTestTag("system_WorkflowNote"))
                app.waitForIdle()
                val bitmap = app.onRoot().captureToImage().asAndroidBitmap()
                File(folder, "android-parity-$language-$theme.png").outputStream().use {
                    bitmap.compress(Bitmap.CompressFormat.PNG, 100, it)
                }
                val preview =
                    Bitmap.createScaledBitmap(bitmap, bitmap.width / 3, bitmap.height / 3, true)
                File(folder, "android-parity-$language-$theme-preview.webp").outputStream().use {
                    @Suppress("DEPRECATION") preview.compress(Bitmap.CompressFormat.WEBP, 65, it)
                }
                preview.recycle()
            }
        } finally {
            runBlocking { DeviceStore(app.activity).remove(identity) }
        }
    }

    private class ParityHub(val asking: Boolean = true) : Hub by DemoHub() {
        private val began = Instant.now().minusSeconds(20)

        private fun t(seconds: Long) = began.plusSeconds(seconds).toString()

        var language = "zh"
        val steers = mutableListOf<Pair<String, String>>()
        var sends = 0
        var quota =
            Quota(
                status = "ok",
                at = Instant.now().toString(),
                shared = true,
                windows =
                    listOf(QuotaWindow("primary", "5h", used = .9, status = "allowed_warning")),
            )
        var questionId = "q"
        var answered = false
        val stops = mutableListOf<String>()

        override suspend fun stop(id: String) {
            stops += id
        }

        override suspend fun overview() =
            Overview(
                listOf(
                    AgentStatus(
                        Agent(
                            "a",
                            "agent",
                            "Design assistant",
                            online = true,
                            runtime = Runtime(quota = quota),
                        ),
                        "working",
                    )
                )
            )

        override suspend fun exchanges(a: String, b: String, before: Long?): MessagePage {
            val zh = language == "zh"
            val old =
                Message(
                    "old",
                    "@console:person",
                    "agent",
                    "old",
                    status = if (answered) "done" else "held",
                    asking = if (asking && !answered) questionId else null,
                    body = if (zh) "请检查应用布局" else "Please review the app layout",
                    createdAt = t(0),
                    updatedAt = if (answered) t(20) else t(0),
                )
            return MessagePage(
                listOf(
                    old,
                    Message(
                        questionId,
                        "agent",
                        "@console:person",
                        "old",
                        replyTo = "old",
                        type = "progress",
                        status = "done",
                        ask = true,
                        body =
                            if (zh) "保留哪一种布局？\n1. 保留现有布局\n2. 保留紧凑布局"
                            else
                                "Which layout should we keep?\n1. Keep the current layout\n2. Keep the compact layout",
                        createdAt = t(5),
                    ),
                    Message(
                        "new",
                        "@console:person",
                        "agent",
                        "new",
                        status = "acked",
                        body = if (zh) "检查手机布局" else "Check the phone layout",
                        createdAt = t(10),
                    ),
                    Message(
                        "plan",
                        "agent",
                        "@console:person",
                        "new",
                        replyTo = "new",
                        type = "progress",
                        status = "done",
                        body =
                            if (zh) "- [x] 检查工作流结果\n- [~] 检查手机布局"
                            else "- [x] Check workflow results\n- [~] Check the phone layout",
                        createdAt = t(11),
                    ),
                    Message(
                        "goal-$language",
                        "agent",
                        "@console:person",
                        "new",
                        type = "note",
                        status = "done",
                        body =
                            if (zh)
                                "Goal gol_demo: achieved\nObjective: 布局检查\nRounds: 2/8\nProgress: 已验证\nNext step: \nReason: "
                            else
                                "Goal gol_demo: achieved\nObjective: Layout review\nRounds: 2/8\nProgress: Verified\nNext step: \nReason: ",
                        createdAt = t(12),
                    ),
                    Message(
                        "workflow-$language",
                        "agent",
                        "@console:person",
                        "new",
                        type = "note",
                        status = "done",
                        body =
                            "[工作流「${if (zh) "布局验收" else "Layout review"}」完成了]\n运行 run_demo\n- ${if (zh) "手机布局" else "Phone layout"}（${if (zh) "测试设备" else "Test device"}）：${if (zh) "通过" else "Passed"}",
                        createdAt = t(13),
                    ),
                )
            )
        }

        override suspend fun send(request: SendRequest): Message {
            sends++
            error("No new task is expected")
        }

        override suspend fun steer(id: String, body: String, attachments: List<String>) {
            steers += id to body
            answered = true
        }
    }
}
