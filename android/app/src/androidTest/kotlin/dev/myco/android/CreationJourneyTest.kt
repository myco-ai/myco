package dev.myco.android

import android.content.ContentValues
import android.graphics.Bitmap
import android.graphics.Rect
import android.os.ParcelFileDescriptor
import android.os.SystemClock
import android.provider.MediaStore
import androidx.compose.runtime.*
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.platform.LocalFocusManager
import androidx.compose.ui.test.*
import androidx.core.view.ViewCompat
import androidx.core.view.WindowCompat
import androidx.core.view.WindowInsetsCompat
import androidx.test.platform.app.InstrumentationRegistry
import dev.myco.model.*
import dev.myco.storage.DeviceStore
import dev.myco.ui.MycoTheme
import dev.myco.workspace.WorkspaceScreen
import java.io.File
import java.io.IOException
import java.util.UUID
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.runBlocking
import org.junit.Assert.*
import org.junit.Rule
import org.junit.Test

/** Native forms, encrypted recovery and actual document-provider reads; no real AI is started. */
class CreationJourneyTest {
    @get:Rule(order = 0) val app = createNativeComposeRule<NativeJourneyActivity>()
    @get:Rule(order = 1) val firstFailure = NativeJourneyFailure()
    private val identity = "create" + UUID.randomUUID().toString().replace("-", "")
    private val preferences = mutableStateOf(AppPreferences("light", "en"))
    private var clearInputFocus: () -> Unit = {}

    private fun shell(command: String): String =
        ParcelFileDescriptor.AutoCloseInputStream(
                InstrumentationRegistry.getInstrumentation()
                    .uiAutomation
                    .executeShellCommand(command)
            )
            .use { it.readBytes().decodeToString().trim() }

    private fun keyboardVisible(): Boolean {
        var visible = false
        app.runOnUiThread {
            visible =
                ViewCompat.getRootWindowInsets(app.activity.window.decorView)
                    ?.isVisible(WindowInsetsCompat.Type.ime()) == true
        }
        return visible
    }

    private fun mount(hub: Server, store: ConversationStore = DeviceStore(app.activity)) {
        app.runOnUiThread {
            app.activity.setJourneyContent {
                val focus = LocalFocusManager.current
                SideEffect { clearInputFocus = { focus.clearFocus(force = true) } }
                val p = preferences.value
                key(p) {
                    MycoTheme(preferences = p) {
                        WorkspaceScreen(
                            Workspace(
                                identity,
                                "Demo workspace",
                                "https://workspace.example/w/demo",
                            ),
                            hub,
                            store,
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
        }
        app.waitUntil(10_000) {
            app.onAllNodesWithContentDescription(
                    if (preferences.value.language == "zh") "新建会话" else "New conversation"
                )
                .fetchSemanticsNodes()
                .isNotEmpty()
        }
    }

    private fun type(tag: String, text: String) {
        val field = hasTestTag(tag) and hasSetTextAction() and isEnabled()
        app.waitUntil(10_000) { app.onAllNodes(field).fetchSemanticsNodes().size == 1 }
        app.onNode(field).performScrollTo().performTextInput(text)
    }

    private fun submit(keepKeyboard: Boolean = false) {
        // Releasing Compose focus first cancels the text field's pending IME show and
        // bring-into-view requests. A one-shot hide followed by !isVisible can pass before
        // the queued show even starts, leaving a later resize to invalidate performScrollTo.
        if (!keepKeyboard) {
            app.runOnIdle { clearInputFocus() }
            app.onAllNodes(hasSetTextAction() and isFocused()).assertCountEquals(0)
            app.runOnUiThread {
                WindowCompat.getInsetsController(app.activity.window, app.activity.window.decorView)
                    .hide(WindowInsetsCompat.Type.ime())
            }
        }
        app.waitUntil(10_000) {
            app.onAllNodes(hasTestTag("creation_submit") and isEnabled())
                .fetchSemanticsNodes()
                .size == 1
        }
        // Native IME/layout work is outside Compose idling. Re-resolve and scroll the
        // target after each viewport change, then require a quiet, visible hit target.
        // This retries positioning only; the actual submit is clicked exactly once.
        var previous: Pair<Rect, androidx.compose.ui.geometry.Rect>? = null
        var stableSince = SystemClock.uptimeMillis()
        app.waitUntil(5_000) {
            val viewport = Rect()
            var ready = false
            app.runOnUiThread {
                val view = app.activity.window.decorView
                val insets = ViewCompat.getRootWindowInsets(view)
                view.getWindowVisibleDisplayFrame(viewport)
                // Back from the system picker, Android restores the keyboard on its own
                // (SHOW_RESTORE_IME_VISIBILITY), sometimes after the hide above.
                if (!keepKeyboard && insets?.isVisible(WindowInsetsCompat.Type.ime()) == true) {
                    WindowCompat.getInsetsController(app.activity.window, view)
                        .hide(WindowInsetsCompat.Type.ime())
                }
                ready =
                    insets != null && !view.isLayoutRequested &&
                        insets.isVisible(WindowInsetsCompat.Type.ime()) == keepKeyboard &&
                        (keepKeyboard || insets.getInsets(WindowInsetsCompat.Type.ime()).bottom == 0)
            }
            if (ready) {
                val target = app.onNodeWithTag("creation_submit").performScrollTo()
                val sample = viewport to target.fetchSemanticsNode().boundsInRoot
                if (target.isDisplayed() && sample == previous) {
                    SystemClock.uptimeMillis() - stableSince >= 100
                } else {
                    previous = if (target.isDisplayed()) sample else null
                    stableSince = SystemClock.uptimeMillis()
                    false
                }
            } else {
                previous = null
                stableSince = SystemClock.uptimeMillis()
                false
            }
        }
        app.onNodeWithTag("creation_submit").assertIsEnabled().assertIsDisplayed().performClick()
    }

    private fun waitForCreationError(hub: Server) {
        try {
            app.waitUntil(10_000) {
                app.onAllNodesWithTag("creation_error").fetchSemanticsNodes().isNotEmpty()
            }
        } catch (failure: Throwable) {
            // Only this test's synthetic fixtures are printed, never production credentials.
            runCatching {
                android.util.Log.e(
                    "MycoCreationFailure",
                    "effects=${hub.effects}; projects=${hub.projectList.size}; sent=${hub.sent.size}",
                )
                app.onRoot(useUnmergedTree = true).printToLog("MycoCreationFailure")
            }
            throw failure
        }
    }

    private fun ready() {
        app.waitUntil(10_000) {
            app.onAllNodesWithTag("creation_computer").fetchSemanticsNodes().isNotEmpty() &&
                app.onAllNodesWithText("Studio Mac").fetchSemanticsNodes().isNotEmpty()
        }
        app.waitUntil(10_000) {
            app.onAllNodesWithTag("creation_body").fetchSemanticsNodes().isNotEmpty()
        }
    }

    private fun back() {
        app.onNodeWithContentDescription("Back").performClick()
    }

    @Test
    fun aCreationDraftWaitsForRestoreBeforeItCanBeEdited() {
        val backing = DeviceStore(app.activity)
        val release = CompletableDeferred<Unit>()
        val delayed =
            object : ConversationStore by backing, CreationStore by backing {
                override suspend fun creation(key: String): CreationDraft? {
                    release.await()
                    return backing.creation(key)
                }
            }
        try {
            mount(Server(), delayed)
            app.onNodeWithContentDescription("New conversation").performClick()
            app.onNodeWithTag("creation_body").assertDoesNotExist()
            release.complete(Unit)
            app.waitUntil(10_000) {
                app.onAllNodes(hasTestTag("creation_body") and isEnabled())
                    .fetchSemanticsNodes()
                    .size == 1
            }
            type("creation_body", "Keep the first message")
            app.onNodeWithTag("creation_body").assertTextContains("Keep the first message")
        } finally {
            release.complete(Unit)
            runBlocking { backing.remove(identity) }
        }
    }

    @Test
    fun aNewProjectCanStartItsFirstConversationWithMembershipBeforeTheTask() {
        val hub = Server()
        val keyboard = shell("settings get secure show_ime_with_hard_keyboard")
        check(keyboard in listOf("0", "1", "null"))
        try {
            shell("settings put secure show_ime_with_hard_keyboard 1")
            mount(hub)
            app.onNodeWithText("Projects").performClick()
            app.onNodeWithContentDescription("New project").performClick()
            type("creation_title", "Website redesign")
            type("creation_body", "Ship the new site")
            submit()
            app.waitUntil(10_000) { hub.projectList.isNotEmpty() }
            app.onNodeWithContentDescription("New conversation").performClick()
            ready()
            app.onNodeWithTag("creation_body").performScrollTo().performClick().assertIsFocused()
            app.waitUntil(5_000) { keyboardVisible() }
            type("creation_body", "Build the accessible landing page")
            // Preserve the explicit keyboard-open submission journey as well.
            submit(keepKeyboard = true)
            app.waitUntil(10_000) { hub.sent.isNotEmpty() }
            assertEquals(hub.projectList.single().name, hub.sent.single().project)
            assertEquals(listOf("spawn", "join:member", "join:coordinator", "send"), hub.effects)
            assertEquals("workspace", hub.spawned!!.access)
            assertTrue(hub.spawned!!.dir.startsWith("~/code/new/claude-"))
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
    fun aConfirmedSessionSurvivesLeavingTheFormAndDoesNotSpawnAgainOnRetry() {
        val hub = Server().apply { failJoin = true }
        try {
            val project = Project("design", "Design", members = emptyList())
            hub.projectList = listOf(project)
            mount(hub)
            app.onNodeWithText("Projects").performClick()
            app.onNodeWithText("Design").performClick()
            app.onNodeWithContentDescription("New conversation").performClick()
            ready()
            type("creation_body", "Build a demo")
            submit()
            waitForCreationError(hub)
            back()
            hub.failJoin = false
            app.onNodeWithContentDescription("New conversation").performClick()
            app.onNodeWithTag("creation_body").performScrollTo().assertTextContains("Build a demo")
            submit()
            app.waitUntil(10_000) { hub.sent.isNotEmpty() }
            assertEquals(1, hub.effects.count { it == "spawn" })
            assertEquals("Build a demo", hub.sent.single().body)
        } finally {
            runBlocking { DeviceStore(app.activity).remove(identity) }
        }
    }

    @Test
    fun aLostSpawnReplyIsNotRetriedAfterReopeningTheForm() {
        val hub = Server().apply { loseSpawn = true }
        try {
            mount(hub)
            app.onNodeWithContentDescription("New conversation").performClick()
            ready()
            type("creation_body", "Make one conversation")
            submit()
            waitForCreationError(hub)
            back()
            app.onNodeWithContentDescription("New conversation").performClick()
            app.onNodeWithTag("creation_submit").performScrollTo().assertIsNotEnabled()
            assertEquals(1, hub.effects.count { it == "spawn" })
            assertTrue(hub.sent.isEmpty())
        } finally {
            runBlocking { DeviceStore(app.activity).remove(identity) }
        }
    }

    @Test
    fun projectFilesReadTheSystemProviderAndRetryOnlyTheFailedFile() {
        val hub = Server().apply { failFile = true }
        val resolver = app.activity.contentResolver
        val documentName = "myco-creation-${UUID.randomUUID()}.txt"
        val uri =
            resolver.insert(
                MediaStore.Downloads.EXTERNAL_CONTENT_URI,
                ContentValues().apply {
                    put(
                        MediaStore.MediaColumns.DISPLAY_NAME,
                        documentName,
                    )
                    put(MediaStore.MediaColumns.MIME_TYPE, "text/plain")
                },
            )!!
        try {
            resolver.openOutputStream(uri)!!.use {
                it.write("Native project document".toByteArray())
            }
            mount(hub)
            app.onNodeWithText("Projects").performClick()
            app.onNodeWithContentDescription("New project").performClick()
            type("creation_title", "Native files")
            type("creation_body", "Read these documents")
            app.onNodeWithText("Add files").performScrollTo().performClick()
            NativeDocumentPicker.chooseDownload(app, documentName)
            app.waitUntil(15_000) {
                app.onAllNodesWithText(documentName).fetchSemanticsNodes().isNotEmpty()
            }
            submit()
            waitForCreationError(hub)
            assertEquals(1, hub.projectList.size)
            hub.failFile = false
            submit()
            app.waitUntil(10_000) { hub.uploaded.isNotEmpty() }
            assertEquals(1, hub.projectList.size)
            assertEquals("Native project document", hub.uploaded.single())
        } finally {
            NativeDocumentPicker.dismissIfOpen()
            resolver.delete(uri, null, null)
            runBlocking { DeviceStore(app.activity).remove(identity) }
        }
    }

    @Test
    fun capturesBilingualLightAndDarkNativeCreationForms() {
        val hub = Server()
        try {
            mount(hub)
            for (language in listOf("zh", "en")) for (theme in listOf("light", "dark")) {
                app.runOnUiThread { preferences.value = AppPreferences(theme, language) }
                app.waitForIdle()
                app.waitUntil(10_000) {
                    app.onAllNodesWithContentDescription(
                            if (language == "zh") "新建会话" else "New conversation"
                        )
                        .fetchSemanticsNodes()
                        .isNotEmpty()
                }
                app.onNodeWithContentDescription(
                        if (language == "zh") "新建会话" else "New conversation"
                    )
                    .performClick()
                ready()
                app.onNodeWithTag("creation_body").performScrollTo().performTextClearance()
                app.onNodeWithTag("creation_body")
                    .performTextInput(
                        if (language == "zh") "做一个清晰易用的新官网，先给我一份计划。"
                        else "Build a clear, accessible website. Start with a plan."
                    )
                app.activityRule.scenario.onActivity { activity ->
                    (activity.getSystemService(android.content.Context.INPUT_METHOD_SERVICE)
                            as android.view.inputmethod.InputMethodManager)
                        .hideSoftInputFromWindow(activity.window.decorView.windowToken, 0)
                    activity.window.decorView.clearFocus()
                }
                app.onNodeWithTag("creation_computer").performScrollTo()
                app.waitForIdle()
                val bitmap = app.onRoot().captureToImage().asAndroidBitmap()
                val folder =
                    File(app.activity.getExternalFilesDir(null), "creation-shots").apply {
                        mkdirs()
                    }
                File(folder, "android-creation-$language-$theme.png").outputStream().use {
                    bitmap.compress(Bitmap.CompressFormat.PNG, 100, it)
                }
                File(folder, "android-creation-$language-$theme-preview.webp").outputStream().use {
                    bitmap.compress(Bitmap.CompressFormat.WEBP_LOSSY, 65, it)
                }
                app.onNodeWithContentDescription(if (language == "zh") "返回" else "Back")
                    .performClick()
            }
        } finally {
            runBlocking { DeviceStore(app.activity).remove(identity) }
        }
    }

    private class Server : Hub by DemoHub() {
        var projectList = listOf<Project>()
        val effects = mutableListOf<String>()
        val sent = mutableListOf<SendRequest>()
        val uploaded = mutableListOf<String>()
        var spawned: SpawnRequest? = null
        var failJoin = false
        var loseSpawn = false
        var failFile = false

        override suspend fun whoami() = Whoami(Member(name = "person"))

        override suspend fun projects() = projectList

        override suspend fun project(name: String) = projectList.first { it.name == name }

        override suspend fun recent(query: String) = emptyList<Recent>()

        override suspend fun overview() =
            Overview(
                if (spawned == null) emptyList()
                else
                    listOf(
                        AgentStatus(
                            Agent(
                                "new",
                                "new",
                                "Website assistant",
                                online = true,
                                machineId = "mac",
                            )
                        )
                    )
            )

        override suspend fun machines() =
            listOf(
                Machine("mac", "Studio Mac", true, true, "v0.24.10"),
                Machine("away", "Away computer", false, true),
            )

        override suspend fun spawn(machine: String, request: SpawnRequest): SpawnResult {
            if (request.cli == "info")
                return SpawnResult(
                    info =
                        MachineInfo(
                            listOf("~/code"),
                            "~/code/new",
                            "workspace",
                            "/Users/demo",
                            listOf(
                                MachineAI("claude", "Claude Code", "ready"),
                                MachineAI("codex", "Codex", "ready"),
                            ),
                        )
                )
            effects += "spawn"
            spawned = request
            if (loseSpawn) throw IOException("Lost spawn response")
            return SpawnResult(agent = "new")
        }

        override suspend fun createProject(name: String, title: String, goal: String): Project =
            Project(name, title, goal).also { projectList = projectList + it }

        override suspend fun setProjectMember(
            project: String,
            agent: String,
            role: String?,
        ): Project {
            effects += "join:${role ?: "member"}"
            if (failJoin) throw IOException("Join unavailable")
            val p =
                projectList
                    .first { it.name == project }
                    .copy(members = listOf(ProjectMember(agent, role ?: "member")))
            projectList = projectList.map { if (it.name == project) p else it }
            return p
        }

        override suspend fun send(request: SendRequest): Message {
            effects += "send"
            sent += request
            return Message(
                "first",
                "@console:person",
                request.to,
                body = request.body,
                project = request.project,
            )
        }

        override suspend fun uploadProjectFile(
            project: String,
            name: String,
            contentType: String,
            data: ByteArray,
        ) {
            if (failFile) throw IOException("Upload unavailable")
            uploaded += data.decodeToString()
        }

        override suspend fun exchanges(a: String, b: String, before: Long?) = MessagePage()
    }
}
