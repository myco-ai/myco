package dev.myco.android

import android.accessibilityservice.AccessibilityService
import android.accessibilityservice.AccessibilityServiceInfo
import android.graphics.Rect
import android.os.ParcelFileDescriptor
import android.view.accessibility.AccessibilityNodeInfo
import androidx.compose.ui.test.junit4.ComposeTestRule
import androidx.test.platform.app.InstrumentationRegistry

/** Drive the real system picker without relying on a previous test's directory or grid mode. */
object NativeDocumentPicker {
    private val instrumentation
        get() = InstrumentationRegistry.getInstrumentation()

    private val automation
        get() = instrumentation.uiAutomation

    private fun find(
        node: AccessibilityNodeInfo?,
        test: (AccessibilityNodeInfo) -> Boolean,
    ): AccessibilityNodeInfo? {
        if (node == null || !node.isVisibleToUser) return null
        if (test(node)) return node
        for (i in 0 until node.childCount) find(node.getChild(i), test)?.let {
            return it
        }
        return null
    }

    private fun text(root: AccessibilityNodeInfo?, value: String) =
        find(root) {
            it.text?.toString() == value || it.contentDescription?.toString() == value
        }

    private fun tap(findTarget: () -> AccessibilityNodeInfo?) {
        // The drawer exposes nodes before its opening animation reaches the final hit targets.
        automation.waitForIdle(250, 5_000)
        val node = checkNotNull(findTarget()) { "Picker control disappeared before the tap" }
        val bounds = Rect().also { node.getBoundsInScreen(it) }
        check(bounds.width() > 0 && bounds.height() > 0) { "Picker control has no hit target" }
        shell("input tap ${bounds.centerX()} ${bounds.centerY()}")
    }

    private fun shell(command: String) =
        ParcelFileDescriptor.AutoCloseInputStream(automation.executeShellCommand(command)).use {
            it.readBytes()
        }

    fun chooseDownload(rule: ComposeTestRule, name: String) {
        val info = automation.serviceInfo
        val flags = info.flags
        info.flags = flags or AccessibilityServiceInfo.FLAG_REPORT_VIEW_IDS
        automation.serviceInfo = info
        try {
            rule.waitUntil(15_000) { text(automation.rootInActiveWindow, "Show roots") != null }
            tap { text(automation.rootInActiveWindow, "Show roots") }
            fun roots() =
                find(automation.rootInActiveWindow) {
                    it.viewIdResourceName?.endsWith(":id/roots_list") == true
                }
            rule.waitUntil(5_000) { text(roots(), "Downloads") != null }
            tap { text(roots(), "Downloads") }
            rule.waitUntil(5_000) { roots() == null }
            text(automation.rootInActiveWindow, "List view")?.let {
                tap { text(automation.rootInActiveWindow, "List view") }
                rule.waitUntil(5_000) { text(automation.rootInActiveWindow, "Grid view") != null }
            }
            rule.waitUntil(15_000) { text(automation.rootInActiveWindow, name) != null }
            tap { text(automation.rootInActiveWindow, name) }
            rule.waitUntil(10_000) {
                automation.rootInActiveWindow?.packageName?.toString() ==
                    instrumentation.targetContext.packageName
            }
        } finally {
            info.flags = flags
            automation.serviceInfo = info
        }
    }

    /**
     * Cleanup must not replace the original test failure or leave the next test behind the picker.
     */
    fun dismissIfOpen() {
        runCatching {
            repeat(3) {
                if (
                    automation.rootInActiveWindow
                        ?.packageName
                        ?.toString()
                        ?.contains("documentsui") != true
                )
                    return
                automation.performGlobalAction(AccessibilityService.GLOBAL_ACTION_BACK)
                runCatching { automation.waitForIdle(100, 1_000) }
                instrumentation.waitForIdleSync()
            }
        }
    }
}
