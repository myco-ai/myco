package dev.myco.conversation

import dev.myco.model.Message

/** The existing Hub wake footer is opaque data; no command in it is executed. */
object WakeMessages {
    private val footer =
        Regex(
            "\\n*-{3,}\\n(?:Scheduled by itself|Self wakeup): ([\\s\\S]*?) \\(([^()\\n]+)\\)\\.([^\\n]*)((?:\\n[^\\n]*)*)$"
        )
    private val by = Regex("Set up for you by coordinator (.+?) \\(project ([^)]*)\\)")

    fun parse(message: Message): SystemMessage? {
        if (
            message.e2e ||
                message.automation.isNullOrBlank() ||
                message.type != "task" ||
                message.body.length > 128_000
        )
            return null
        val text = message.body.replace("\r", "")
        val match = footer.find(text) ?: return null
        val g = match.groupValues
        val lines = g[4].lines()
        if (
            lines.none {
                it.startsWith("Pause: myco wake pause ") &&
                    it.removePrefix("Pause: myco wake pause ").isNotBlank()
            }
        )
            return null
        fun value(key: String) =
            lines.firstOrNull { it.startsWith("$key: ") }?.removePrefix("$key: ")?.trim().orEmpty()
        val coordinator = by.find(g[3])?.groupValues
        val unchanged = value("Content unchanged") == "true"
        return SystemMessage(
            SystemMessage.Kind.Wake,
            g[1],
            g[2],
            facts =
                listOf(
                    "Coordinator" to coordinator?.get(1).orEmpty(),
                    "Project" to coordinator?.get(2).orEmpty(),
                    "Triggered at" to value("Triggered at"),
                    "Trigger number" to
                        value("Trigger number").takeIf { (it.toIntOrNull() ?: 0) > 1 }.orEmpty(),
                    "Next" to value("Next").takeUnless { it == "none" }.orEmpty(),
                    "Last check" to value("Last check"),
                ),
            summary = if (unchanged) "" else text.substring(0, match.range.first).trim(),
            unchanged = unchanged,
        )
    }
}
