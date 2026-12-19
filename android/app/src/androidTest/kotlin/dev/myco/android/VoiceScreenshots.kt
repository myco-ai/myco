package dev.myco.android

import android.graphics.Bitmap
import androidx.compose.runtime.*
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import dev.myco.chat.ChatScreen
import dev.myco.conversation.ConversationController
import dev.myco.model.*
import dev.myco.ui.MycoTheme
import java.io.File
import org.junit.Rule
import org.junit.Test

/** Simulated conversation and dictated draft, never a real account or recording. */
class VoiceScreenshots {
    @get:Rule(order = 0) val app = createAndroidComposeRule<NativeJourneyActivity>()
    @get:Rule(order = 1) val firstFailure = NativeJourneyFailure()

    @Test
    fun captureTheChatComposerInBothLanguagesAndThemes() {
        lateinit var current: ConversationController
        val preferences = mutableStateOf(AppPreferences("light", "zh"))
        app.runOnUiThread {
            app.activity.setJourneyContent {
                val p = preferences.value
                key(p) {
                    val scope = rememberCoroutineScope()
                    val controller = remember {
                        val zh = p.language == "zh"
                        val hub =
                            object : Hub by DemoHub() {
                                override suspend fun exchanges(
                                    a: String,
                                    b: String,
                                    before: Long?,
                                ) =
                                    MessagePage(
                                        listOf(
                                            Message(
                                                "voice-sample",
                                                "willow",
                                                "@console:demo",
                                                "voice-sample",
                                                type = "note",
                                                body =
                                                    if (zh) "把想法说出来，再检查草稿、发送给我。\n\n我们一起把今天的事情理清楚。"
                                                    else
                                                        "Speak your idea, then review the draft before sending.\n\nLet’s organize today’s work together.",
                                                status = "done",
                                                createdAt = "2026-11-29T02:00:00Z",
                                                updatedAt = "2026-11-29T02:00:00Z",
                                            )
                                        )
                                    )
                            }
                        ConversationController(
                                hub,
                                "@console:demo",
                                "willow",
                                "voice-screenshot",
                                DemoStore(),
                                scope,
                            )
                            .apply {
                                setDraft(
                                    if (zh) "请帮我整理今天的会议记录，列出待办事项。"
                                    else
                                        "Please summarize today’s meeting notes and list the next steps."
                                )
                            }
                    }
                    current = controller
                    MycoTheme(preferences = p) {
                        ChatScreen(
                            controller,
                            if (p.language == "zh") "小柳" else "Willow",
                            {},
                            {},
                            {},
                        )
                    }
                }
            }
        }
        val folder =
            File(app.activity.getExternalFilesDir(null), "voice-material").apply { mkdirs() }
        for (lang in listOf("zh", "en")) for (theme in listOf("light", "dark")) {
            app.runOnUiThread { preferences.value = AppPreferences(theme, lang) }
            app.waitForIdle()
            app.waitUntil(10_000) { current.state.value.loaded }
            app.onNodeWithContentDescription(if (lang == "zh") "语音输入" else "Voice input")
                .assertIsDisplayed()
            app.waitForIdle()
            val bitmap = app.onRoot().captureToImage().asAndroidBitmap()
            File(folder, "android-voice-$lang-$theme.png").outputStream().use {
                bitmap.compress(Bitmap.CompressFormat.PNG, 100, it)
            }
            val preview =
                Bitmap.createScaledBitmap(bitmap, bitmap.width / 3, bitmap.height / 3, true)
            File(folder, "android-voice-$lang-$theme-preview.webp").outputStream().use {
                @Suppress("DEPRECATION") preview.compress(Bitmap.CompressFormat.WEBP, 65, it)
            }
            preview.recycle()
        }
    }
}
