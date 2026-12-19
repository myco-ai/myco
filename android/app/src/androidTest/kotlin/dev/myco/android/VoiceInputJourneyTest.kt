package dev.myco.android

import android.app.Activity
import android.content.ActivityNotFoundException
import android.content.Intent
import android.speech.RecognizerIntent
import androidx.activity.compose.LocalActivityResultRegistryOwner
import androidx.activity.result.ActivityResultRegistry
import androidx.activity.result.ActivityResultRegistryOwner
import androidx.activity.result.contract.ActivityResultContract
import androidx.compose.runtime.*
import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.core.app.ActivityOptionsCompat
import androidx.lifecycle.Lifecycle
import dev.myco.chat.ChatScreen
import dev.myco.conversation.ConversationController
import dev.myco.model.AppPreferences
import dev.myco.ui.MycoTheme
import kotlinx.coroutines.*
import org.junit.Assert.*
import org.junit.Rule
import org.junit.Test

/**
 * Real Compose launcher and chat/controller; only the external recognition provider is scripted.
 */
class VoiceInputJourneyTest {
    @get:Rule(order = 0) val app = createAndroidComposeRule<NativeJourneyActivity>()
    @get:Rule(order = 1) val firstFailure = NativeJourneyFailure()
    private val registry = SpeechRegistry()
    private val show = mutableStateOf(true)
    private lateinit var controller: ConversationController

    private fun mount(language: String = "en") {
        app.runOnUiThread {
            app.activity.setJourneyContent {
                val scope = rememberCoroutineScope()
                controller = remember {
                    ConversationController(
                        DemoHub(),
                        "@console:demo",
                        "willow",
                        "voice-test",
                        DemoStore(),
                        scope,
                    )
                }
                MycoTheme(preferences = AppPreferences("light", language)) {
                    CompositionLocalProvider(
                        LocalActivityResultRegistryOwner provides
                            object : ActivityResultRegistryOwner {
                                override val activityResultRegistry = registry
                            }
                    ) {
                        if (show.value) ChatScreen(controller, "Willow", {}, {}, {})
                    }
                }
            }
        }
        app.waitUntil(10_000) {
            app.onAllNodes(hasSetTextAction()).fetchSemanticsNodes().isNotEmpty() &&
                controller.state.value.loaded
        }
    }

    private fun answer(text: String?, code: Int = Activity.RESULT_OK) {
        app.runOnUiThread {
            registry.dispatchResult(
                registry.code,
                code,
                text?.let {
                    Intent()
                        .putStringArrayListExtra(RecognizerIntent.EXTRA_RESULTS, arrayListOf(it))
                },
            )
        }
        app.waitForIdle()
    }

    @Test
    fun speechAppendsToTheDraftAcrossTheProviderPauseAndOnlySendsOnTap() {
        mount()
        app.onNode(hasSetTextAction()).performTextInput("Plan:")
        app.onNodeWithContentDescription("Voice input").performClick()
        assertEquals(RecognizerIntent.ACTION_RECOGNIZE_SPEECH, registry.intent.action)
        assertEquals("en-US", registry.intent.getStringExtra(RecognizerIntent.EXTRA_LANGUAGE))
        assertEquals(
            RecognizerIntent.LANGUAGE_MODEL_FREE_FORM,
            registry.intent.getStringExtra(RecognizerIntent.EXTRA_LANGUAGE_MODEL),
        )
        assertFalse(registry.intent.extras.toString().contains("Plan:"))
        app.onNodeWithContentDescription("Voice input").assertIsNotEnabled()
        app.activityRule.scenario.moveToState(Lifecycle.State.CREATED)
        answer("make it smooth")
        app.activityRule.scenario.moveToState(Lifecycle.State.RESUMED)
        app.onNode(hasSetTextAction()).assertTextContains("Plan: make it smooth")
        assertTrue(controller.state.value.messages.none { it.from == "@console:demo" })
        // Duplicate provider delivery cannot append or submit a second time.
        answer("duplicate")
        app.onNode(hasSetTextAction()).assertTextContains("Plan: make it smooth")
        app.onNodeWithContentDescription("Send").performClick()
        app.waitUntil(8_000) {
            controller.state.value.messages.any {
                it.from == "@console:demo" && it.body == "Plan: make it smooth"
            }
        }
        assertEquals("", controller.state.value.draft)
    }

    @Test
    fun chineseCancellationAndAChangedDraftDoNotLoseText() {
        mount("zh")
        app.onNode(hasSetTextAction()).performTextInput("请帮我")
        app.onNodeWithContentDescription("语音输入").performClick()
        assertEquals("zh-CN", registry.intent.getStringExtra(RecognizerIntent.EXTRA_LANGUAGE))
        answer("整理会议记录")
        app.onNode(hasSetTextAction()).assertTextContains("请帮我整理会议记录")
        app.onNodeWithContentDescription("语音输入").performClick()
        answer(null, Activity.RESULT_CANCELED)
        app.onNode(hasSetTextAction()).assertTextContains("请帮我整理会议记录")
        app.onNodeWithContentDescription("语音输入").performClick()
        app.runOnUiThread { controller.setDraft("新的想法") }
        answer("旧的结果")
        app.onNode(hasSetTextAction()).assertTextContains("新的想法")
        app.onNodeWithText("草稿已更改，这次识别没有写入，请重试。").assertIsDisplayed()
        assertTrue(controller.state.value.messages.none { it.from == "@console:demo" })
    }

    @Test
    fun missingProviderErrorsAndLateResultsAfterLeavingAreSafe() {
        mount()
        app.onNode(hasSetTextAction()).performTextInput("Keep this")
        registry.failure = ActivityNotFoundException()
        app.onNodeWithContentDescription("Voice input").performClick()
        app.onNodeWithText("Voice input is unavailable on this phone. Use the keyboard instead.")
            .assertIsDisplayed()
        app.onNodeWithContentDescription("Voice input").assertIsEnabled()
        registry.failure = null
        app.onNodeWithContentDescription("Voice input").performClick()
        answer(null)
        app.onNode(hasSetTextAction()).assertTextContains("Keep this")
        app.onNodeWithContentDescription("Voice input").performClick()
        app.runOnUiThread { show.value = false }
        app.waitForIdle()
        answer("late")
        app.runOnUiThread { show.value = true }
        app.waitForIdle()
        app.onNode(hasSetTextAction()).assertTextContains("Keep this")
        assertTrue(controller.state.value.messages.none { it.from == "@console:demo" })
    }

    private inner class SpeechRegistry : ActivityResultRegistry() {
        var code = 0
        lateinit var intent: Intent
        var failure: RuntimeException? = null

        override fun <I, O> onLaunch(
            requestCode: Int,
            contract: ActivityResultContract<I, O>,
            input: I,
            options: ActivityOptionsCompat?,
        ) {
            failure?.let { throw it }
            code = requestCode
            intent = contract.createIntent(app.activity, input)
        }
    }
}
