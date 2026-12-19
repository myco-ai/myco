package dev.myco.android

import androidx.activity.ComponentActivity
import androidx.compose.ui.test.ExperimentalTestApi
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.test.StandardTestDispatcher

/** Keep background IO resumptions queued until Compose's UI-thread test clock drains them. */
@OptIn(ExperimentalTestApi::class, ExperimentalCoroutinesApi::class)
inline fun <reified A : ComponentActivity> createNativeComposeRule() =
    // The default UnconfinedTestDispatcher can resume a frame inline on the thread that
    // publishes a DataStore/network snapshot. Native views must only be changed on main.
    // StandardTestDispatcher retains automatic Compose idling and virtual-clock advancement.
    createAndroidComposeRule<A>(effectContext = StandardTestDispatcher())
