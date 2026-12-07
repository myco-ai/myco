package dev.myco.android

import android.content.Intent
import android.os.Bundle
import android.widget.Toast
import androidx.activity.ComponentActivity
import androidx.lifecycle.lifecycleScope
import dev.myco.model.HubException
import dev.myco.network.HubClient
import dev.myco.network.ReadLater
import dev.myco.storage.DeviceStore
import java.util.Locale
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.launch

/**
 * The share sheet's "myco · Read later" (稍后读): a link, or text with a link
 * in it, shared from any app is saved to the person's read-later page in the
 * workspace this phone has selected. Nothing to look at: a short toast says
 * what happened and the activity is gone.
 */
class ShareActivity : ComponentActivity() {
    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        val shared =
            if (intent?.action == Intent.ACTION_SEND)
                ReadLater.fromShare(
                    intent.getCharSequenceExtra(Intent.EXTRA_TEXT)?.toString(),
                    intent.getStringExtra(Intent.EXTRA_SUBJECT) ?: intent.getStringExtra(Intent.EXTRA_TITLE),
                )
            else null
        val store = DeviceStore(applicationContext)
        lifecycleScope.launch {
            val zh =
                runCatching { store.preferences.first().language }.getOrDefault("system").let {
                    it == "zh" || (it == "system" && Locale.getDefault().language == "zh")
                }
            fun say(cn: String, en: String) = Toast.makeText(applicationContext, if (zh) cn else en, Toast.LENGTH_LONG).show()
            try {
                if (shared == null) {
                    say("没有找到网页链接", "There is no web link to save")
                    return@launch
                }
                val id = store.selected() ?: store.workspaces().firstOrNull()?.id
                val credentials = id?.let { store.credentials(it) }
                if (credentials == null) {
                    say("先在 myco 里加入一个工作区", "Join a workspace in myco first")
                    startActivity(Intent(applicationContext, MainActivity::class.java).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK))
                    return@launch
                }
                val hub = HubClient(credentials.workspace.url, credentials.token)
                val saved = ReadLater.save(hub, shared)
                when (saved.result) {
                    "already" -> say("已经在稍后读里了", "Already in Read later")
                    "restored" -> say("放回了稍后读", "Back in Read later")
                    else ->
                        if (saved.handedTo.isNotEmpty()) say("已存到稍后读，${saved.handedTo} 会处理", "Saved to Read later; ${saved.handedTo} will process it")
                        else say("已存到稍后读", "Saved to Read later")
                }
            } catch (e: CancellationException) {
                throw e
            } catch (e: HubException) {
                if (e.status == 404 && !e.failure.message.contains("page") && !e.failure.message.contains("app"))
                    say("这个工作区还不支持稍后读，请升级 Hub", "This workspace cannot save for later yet: update its hub")
                else say("没有存上：${e.failure.message}", "Not saved: ${e.failure.message}")
            } catch (e: Exception) {
                say("没有存上：连不上工作区", "Not saved: could not reach the workspace")
            } finally {
                finish()
            }
        }
    }
}
