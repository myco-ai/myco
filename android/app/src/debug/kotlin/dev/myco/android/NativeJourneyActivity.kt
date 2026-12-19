package dev.myco.android

import android.os.Bundle
import androidx.activity.ComponentActivity
import androidx.activity.compose.setContent
import androidx.activity.enableEdgeToEdge
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue

/** One activity-owned root for feature fixtures, without the production app's async bootstrap. */
class NativeJourneyActivity : ComponentActivity() {
    private var journey by mutableStateOf<(@Composable () -> Unit)?>(null)

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        enableEdgeToEdge()
        setContent {
            val content = journey
            if (content != null) key(content) { content() }
        }
    }

    /** Change the fixture as ordinary navigation; never replace the activity's root composition. */
    fun setJourneyContent(content: @Composable () -> Unit) {
        journey = content
    }
}
