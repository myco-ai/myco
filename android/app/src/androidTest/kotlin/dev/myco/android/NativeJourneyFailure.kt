package dev.myco.android

import android.util.Log
import org.junit.rules.TestWatcher
import org.junit.runner.Description

/** Keep the first test failure even when ActivityScenario teardown throws a second exception. */
class NativeJourneyFailure : TestWatcher() {
    override fun failed(error: Throwable, description: Description) {
        // Stack locations identify the original assertion; messages can contain private URLs.
        val stack = error.stackTrace.joinToString("\n") { "    at $it" }
        Log.e("MycoJourneyFailure", "${description.displayName}: ${error.javaClass.name}\n$stack")
    }
}
