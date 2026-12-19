package dev.myco.android

import android.os.Looper
import androidx.compose.material3.Text
import androidx.compose.runtime.SideEffect
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.snapshots.Snapshot
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.onNodeWithText
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.runBlocking
import org.junit.Assert.assertSame
import org.junit.Rule
import org.junit.Test

class NativeSchedulingJourneyTest {
    @get:Rule(order = 0) val app = createNativeComposeRule<NativeJourneyActivity>()
    @get:Rule(order = 1) val firstFailure = NativeJourneyFailure()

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
