package dev.myco.android

import android.os.Looper
import androidx.compose.material3.Text
import androidx.compose.runtime.SideEffect
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.snapshots.Snapshot
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onNodeWithText
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import kotlinx.coroutines.withContext
import kotlinx.coroutines.withTimeout
import org.junit.Assert.assertSame
import org.junit.Rule
import org.junit.Test

class NativeSchedulingJourneyTest {
    @get:Rule(order = 0) val app = createNativeComposeRule<NativeJourneyActivity>()
    @get:Rule(order = 1) val firstFailure = NativeJourneyFailure()

    @Test
    fun blockingIoWaitDoesNotStrandAUiOwnedMutex() {
        lateinit var scope: CoroutineScope
        val entered = CompletableDeferred<Unit>()
        val release = CompletableDeferred<Unit>()
        val mutex = Mutex()
        app.runOnUiThread {
            app.activity.setJourneyContent {
                val current = rememberCoroutineScope()
                SideEffect { scope = current }
                Text("IO bridge")
            }
        }
        app.waitUntil(10_000) {
            app.onAllNodesWithText("IO bridge").fetchSemanticsNodes().size == 1
        }
        try {
            app.runOnUiThread {
                scope.launch {
                    mutex.withLock {
                        entered.complete(Unit)
                        release.await()
                        assertSame(Looper.getMainLooper(), Looper.myLooper())
                    }
                }
            }
            // No Compose query or clock advancement while the test waits for storage.
            runBlocking {
                withTimeout(5_000) {
                    entered.await()
                    withContext(Dispatchers.Default) { release.complete(Unit) }
                    mutex.withLock { }
                }
            }
        } finally {
            release.complete(Unit)
        }
    }

    @Test
    fun backgroundSnapshotNotificationsKeepNativeCompositionOnMain() {
        val generation = mutableStateOf(0)
        app.runOnUiThread {
            app.activity.setJourneyContent {
                // Add and remove a native layout node as in welcome -> join navigation.
                if (generation.value % 2 == 0) Text("Welcome ${generation.value}")
                else Text("Join ${generation.value}")
                SideEffect { assertSame(Looper.getMainLooper(), Looper.myLooper()) }
            }
        }
        app.onNodeWithText("Welcome 0").assertIsDisplayed()
        repeat(20) { n ->
            val next = n + 1
            runBlocking(Dispatchers.Default) {
                generation.value = next
                // Reproduce an IO completion notifying a suspended recomposer off main.
                Snapshot.sendApplyNotifications()
            }
            app.onNodeWithText(if (next % 2 == 0) "Welcome $next" else "Join $next")
                .assertIsDisplayed()
        }
    }
}
