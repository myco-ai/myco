package dev.myco.android

import android.os.Handler
import android.os.Looper
import androidx.activity.ComponentActivity
import androidx.compose.ui.test.ExperimentalTestApi
import androidx.compose.ui.test.junit4.AndroidComposeTestRule
import androidx.compose.ui.test.junit4.ComposeContentTestRule
import androidx.test.ext.junit.rules.ActivityScenarioRule
import androidx.test.platform.app.InstrumentationRegistry
import dev.myco.storage.DeviceStore
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.test.StandardTestDispatcher
import kotlinx.coroutines.test.TestDispatcher
import kotlinx.coroutines.withTimeout
import org.junit.rules.TestRule
import org.junit.runner.Description
import org.junit.runners.model.Statement

inline fun <reified A : ComponentActivity> createNativeComposeRule() =
    NativeComposeTestRule(A::class.java)

/** Drain cancellations after Activity destruction while native view access is still on main. */
@OptIn(ExperimentalCoroutinesApi::class)
class NativeActivityRule<A : ComponentActivity>(
    activityClass: Class<A>,
    private val dispatcher: TestDispatcher,
) : TestRule {
    private val delegate = ActivityScenarioRule(activityClass)
    val scenario get() = delegate.scenario
    internal var stopMainDrain: () -> Unit = {}

    override fun apply(base: Statement, description: Description): Statement =
        object : Statement() {
            override fun evaluate() {
                var failure: Throwable? = null
                try {
                    delegate.apply(base, description).evaluate()
                } catch (error: Throwable) {
                    failure = error
                    throw error
                } finally {
                    val instrumentation = InstrumentationRegistry.getInstrumentation()
                    try {
                        // onPause/onDispose launches NonCancellable draft saves. Start them,
                        // then cross the real store's shared mutex while main keeps draining
                        // their IO returns. Otherwise a dead test scheduler can retain the lock
                        // and strand the next journey's store read.
                        instrumentation.runOnMainSync { dispatcher.scheduler.runCurrent() }
                        runBlocking {
                            withTimeout(5_000) {
                                DeviceStore(instrumentation.targetContext)
                                    .draftState("native-journey-idle-barrier")
                            }
                        }
                    } catch (cleanup: Throwable) {
                        if (failure != null) failure.addSuppressed(cleanup) else throw cleanup
                    } finally {
                        instrumentation.runOnMainSync {
                            // Compose next drains its cancelled test scope on instrumentation.
                            // Do not leave two scheduler consumers running during that cleanup.
                            stopMainDrain()
                            dispatcher.scheduler.runCurrent()
                        }
                    }
                }
            }
        }
}

/**
 * Queue IO resumptions instead of running native recomposition inline on a background publisher.
 * Drain current work on main even while the instrumentation thread is awaiting an IO/Mutex result.
 * Only Compose's MainTestClock advances virtual time; this bridge never advances delayed work.
 */
@OptIn(ExperimentalTestApi::class, ExperimentalCoroutinesApi::class)
class NativeComposeTestRule<A : ComponentActivity> private constructor(
    private val dispatcher: TestDispatcher,
    private val delegate: AndroidComposeTestRule<NativeActivityRule<A>, A>,
) : ComposeContentTestRule by delegate {
    constructor(activityClass: Class<A>) : this(StandardTestDispatcher(), activityClass)

    private constructor(dispatcher: TestDispatcher, activityClass: Class<A>) :
        this(
            dispatcher,
            AndroidComposeTestRule(
                activityRule = NativeActivityRule(activityClass, dispatcher),
                effectContext = dispatcher,
                activityProvider = { rule ->
                    var current: A? = null
                    rule.scenario.onActivity { current = it }
                    checkNotNull(current)
                },
            ),
        )

    val activityRule get() = delegate.activityRule
    val activity get() = delegate.activity

    override fun apply(base: Statement, description: Description): Statement =
        object : Statement() {
            override fun evaluate() {
                val instrumentation = InstrumentationRegistry.getInstrumentation()
                val handler = Handler(Looper.getMainLooper())
                val pump =
                    object : Runnable {
                        override fun run() {
                            dispatcher.scheduler.runCurrent()
                            handler.postDelayed(this, 16)
                        }
                    }
                activityRule.stopMainDrain = { handler.removeCallbacks(pump) }
                instrumentation.runOnMainSync { handler.post(pump) }
                try {
                    delegate.apply(base, description).evaluate()
                } finally {
                    instrumentation.runOnMainSync {
                        handler.removeCallbacks(pump)
                        dispatcher.scheduler.runCurrent()
                        activityRule.stopMainDrain = {}
                    }
                }
            }
        }
}
