package dev.myco.chat

import android.app.Activity
import android.content.ActivityNotFoundException
import android.content.Context
import android.content.Intent
import android.speech.RecognizerIntent
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContract
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.outlined.Mic
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.runtime.*
import dev.myco.ui.appLanguage
import dev.myco.ui.words

private data class SpeechRequest(val language: String, val prompt: String)

private data class SpeechResult(val code: Int, val text: String?)

/** The installed Android recognizer owns microphone access and its recording UI. */
private class RecognizeSpeech : ActivityResultContract<SpeechRequest, SpeechResult>() {
    override fun createIntent(context: Context, input: SpeechRequest) =
        Intent(RecognizerIntent.ACTION_RECOGNIZE_SPEECH)
            .putExtra(
                RecognizerIntent.EXTRA_LANGUAGE_MODEL,
                RecognizerIntent.LANGUAGE_MODEL_FREE_FORM,
            )
            .putExtra(RecognizerIntent.EXTRA_LANGUAGE, input.language)
            .putExtra(RecognizerIntent.EXTRA_PROMPT, input.prompt)
            .putExtra(RecognizerIntent.EXTRA_MAX_RESULTS, 1)

    override fun parseResult(resultCode: Int, intent: Intent?) =
        SpeechResult(
            resultCode,
            intent?.getStringArrayListExtra(RecognizerIntent.EXTRA_RESULTS)?.firstOrNull(),
        )
}

/**
 * A recognition result is an edit, never a send. Discard results for a replaced draft or screen.
 */
@Composable
fun VoiceInputButton(
    draft: () -> String,
    write: (String) -> Unit,
    report: (String) -> Unit,
    enabled: Boolean = true,
) {
    val currentDraft by rememberUpdatedState(draft)
    val currentWrite by rememberUpdatedState(write)
    val currentReport by rememberUpdatedState(report)
    val currentEnabled by rememberUpdatedState(enabled)
    val language = appLanguage()
    val prompt = words("说完后可以修改，再发送", "Review your words before sending")
    val unavailable =
        words(
            "此手机没有可用的语音输入，请使用键盘输入。",
            "Voice input is unavailable on this phone. Use the keyboard instead.",
        )
    val denied =
        words(
            "语音服务无法使用麦克风，请检查它的权限后重试。",
            "The speech service could not access the microphone. Check its permissions and try again.",
        )
    val failed =
        words("没有识别到文字，请重试或使用键盘输入。", "No words were recognized. Try again or use the keyboard.")
    val changed =
        words("草稿已更改，这次识别没有写入，请重试。", "The draft changed. Speech was not added; try again.")
    var original by remember { mutableStateOf<String?>(null) }
    val launcher =
        rememberLauncherForActivityResult(RecognizeSpeech()) { result ->
            val before = original
            original = null
            if (before != null) {
                when {
                    result.code == Activity.RESULT_CANCELED -> Unit
                    result.code != Activity.RESULT_OK || result.text.isNullOrBlank() ->
                        currentReport(failed)
                    !currentEnabled || currentDraft() != before -> currentReport(changed)
                    else -> {
                        val text = result.text.trim()
                        val separator =
                            if (
                                before.isEmpty() || before.last().isWhitespace() || language == "zh"
                            )
                                ""
                            else " "
                        currentWrite(before + separator + text)
                    }
                }
            }
        }
    DisposableEffect(Unit) { onDispose { original = null } }
    IconButton(
        enabled = enabled && original == null,
        onClick = {
            original = currentDraft()
            try {
                launcher.launch(SpeechRequest(if (language == "zh") "zh-CN" else "en-US", prompt))
            } catch (_: ActivityNotFoundException) {
                original = null
                currentReport(unavailable)
            } catch (_: SecurityException) {
                original = null
                currentReport(denied)
            }
        },
    ) {
        Icon(Icons.Outlined.Mic, words("语音输入", "Voice input"))
    }
}
