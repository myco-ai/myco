package dev.myco.conversation

import dev.myco.model.*

/** Read-only presentation of the Hub's existing goal/workflow text contracts. */
data class SystemMessage(
    val kind: Kind,
    val name: String,
    val state: String = "",
    val round: Int = 0,
    val limit: Int = 0,
    val facts: List<Pair<String, String>> = emptyList(),
    val summary: String = "",
    val unchanged: Boolean = false,
) {
    enum class Kind {
        GoalTurn,
        GoalNote,
        WorkflowStep,
        WorkflowNote,
        Wake,
        Automation,
    }
}

object SystemMessages {
    private val turn =
        Regex(
            "^Goal turn (\\d+)/(\\d+) · (\\S+)\\nREAD-ONLY OBJECTIVE: ?([\\s\\S]*?)\\nDONE WHEN: ?([\\s\\S]*?)\\nDeadline: ?(\\S*)\\nPrevious summary: ?([\\s\\S]*?)\\nNext step: ?([\\s\\S]*?)\\n(Advance this goal[\\s\\S]*)$"
        )
    private val note =
        Regex(
            "^Goal (\\S+): (\\w+)\\nObjective: ?([\\s\\S]*?)\\nRounds: ?(\\d+)/(\\d+)\\nProgress: ?([\\s\\S]*?)\\nNext step: ?([\\s\\S]*?)\\nReason: ?([\\s\\S]*?)(?:\\nWaiting: ?([\\s\\S]*?))?(?:\\n请决定下一步怎么做[\\s\\S]*)?$"
        )
    private val step = Regex("^\\[工作流「(.+?)」· 第 (\\d+) 步 (.+?)(?: · 第 (\\d+) 次)?]$")
    private val end = Regex("^\\[工作流「(.+?)」(完成了|失败了|取消了)(?:：(.*))?]$")

    fun parse(message: Message, automationName: String? = null): SystemMessage? {
        if (message.e2e) return null
        val text = message.body.replace("\r", "").trim()
        if (text.length > 128_000) return null
        turn.matchEntire(text)?.groupValues?.let { g ->
            return SystemMessage(
                SystemMessage.Kind.GoalTurn,
                g[3],
                round = g[1].toIntOrNull() ?: return null,
                limit = g[2].toIntOrNull() ?: return null,
                summary = g[4].trim(),
                facts =
                    listOf(
                        "Done when" to g[5],
                        "Deadline" to g[6],
                        "Last round" to g[7],
                        "Next step" to g[8],
                    ),
            )
        }
        note.matchEntire(text)?.groupValues?.let { g ->
            return SystemMessage(
                SystemMessage.Kind.GoalNote,
                g[1],
                g[2],
                g[4].toIntOrNull() ?: return null,
                g[5].toIntOrNull() ?: return null,
                listOf("Progress" to g[6], "Next step" to g[7], "Why" to g[8], "Waiting" to g[9]),
                g[3].trim(),
            )
        }
        val normalized = text.replace(Regex("^(\\[工作流「[^\\n]*?])[ \\t]+(运行 \\S+)"), "$1\n$2")
        val lines = normalized.lines()
        step.matchEntire(lines.first())?.groupValues?.let { g ->
            val prompt =
                lines
                    .drop(1)
                    .joinToString("\n")
                    .split(Regex("\\n-{3,}\\n这是工作流里的一步"), limit = 2)
                    .first()
                    .trim()
            return SystemMessage(
                SystemMessage.Kind.WorkflowStep,
                g[1],
                g[3],
                g[2].toIntOrNull() ?: return null,
                g[4].toIntOrNull() ?: 1,
                summary = prompt,
            )
        }
        end.matchEntire(lines.first())?.groupValues?.let { g ->
            val run = lines.getOrNull(1)?.trim()?.removePrefix("运行 ") ?: return null
            if (lines[1].trim() != "运行 $run" || !Regex("run_[A-Za-z0-9_-]+").matches(run))
                return null
            return SystemMessage(
                SystemMessage.Kind.WorkflowNote,
                g[1],
                when (g[2]) {
                    "完成了" -> "succeeded"
                    "失败了" -> "failed"
                    else -> "cancelled"
                },
                facts = listOf("Run" to run, "Why" to g[3]),
                summary =
                    lines.drop(2).filterNot { it.startsWith("详情：") }.joinToString("\n").trim(),
            )
        }
        WakeMessages.parse(message)?.let {
            return it
        }
        if (message.type == "task" && !message.automation.isNullOrBlank())
            return SystemMessage(
                SystemMessage.Kind.Automation,
                automationName ?: message.automation.orEmpty(),
                summary = text,
            )
        return null
    }
}

data class ChecklistItem(val text: String, val state: String)

data class ChatPlan(
    val id: String,
    val taskId: String,
    val items: List<ChecklistItem>,
    val at: String,
    val revision: String = "",
)

object ChatPlans {
    private val ordering =
        compareBy<ChatPlan> {
                runCatching { java.time.Instant.parse(it.at) }.getOrDefault(java.time.Instant.MIN)
            }
            .thenBy { it.revision }
    private val item = Regex("^\\s*(?:[-*+]\\s+)?\\[([ xX~-])][ \\t]+(.+)$")

    /** Longest checklist outside a code fence; prose is still shown in the original update. */
    fun items(body: String): List<ChecklistItem> {
        var fenced = false
        var current = mutableListOf<ChecklistItem>()
        var best = emptyList<ChecklistItem>()
        fun finish() {
            if (current.size > best.size) best = current.toList()
            current = mutableListOf()
        }
        body.lines().forEach { line ->
            if (line.trimStart().startsWith("```") || line.trimStart().startsWith("~~~")) {
                fenced = !fenced
                finish()
            } else if (!fenced) {
                val match = item.matchEntire(line)
                if (match != null)
                    current +=
                        ChecklistItem(
                            match.groupValues[2].trim(),
                            when (match.groupValues[1]) {
                                "x",
                                "X" -> "done"
                                "~",
                                "-" -> "doing"
                                else -> "todo"
                            },
                        )
                else if (line.isNotBlank()) finish()
            }
        }
        finish()
        return best.takeIf { it.size >= 2 }.orEmpty()
    }

    fun latest(state: ConversationState, me: String): ChatPlan? {
        val tasks =
            state.messages
                .filter { it.from == me && it.type == "task" && !it.e2e && it.id !in state.hidden }
                .associateBy { it.id }
        val reports =
            state.messages
                .filter { it.type == "progress" && !it.e2e && it.id !in state.hidden }
                .mapNotNull { m ->
                    val task = tasks[m.replyTo ?: m.threadId] ?: return@mapNotNull null
                    items(m.body)
                        .takeIf { it.isNotEmpty() }
                        ?.let { ChatPlan(task.id + ".plan", task.id, it, m.createdAt, m.id) }
                }
        val traced =
            state.traces.flatMap { (taskId, events) ->
                val task = tasks[taskId] ?: return@flatMap emptyList()
                events.mapNotNull { event ->
                    val input = event.step?.input.orEmpty()
                    if (
                        event.kind != "tool" ||
                            event.step?.tool != "TodoWrite" ||
                            !input.lines().all { it.isBlank() || item.matches(it) }
                    )
                        return@mapNotNull null
                    items(input)
                        .takeIf { it.isNotEmpty() }
                        ?.let {
                            ChatPlan(
                                task.id + ".plan",
                                task.id,
                                it,
                                event.at.ifBlank { task.createdAt },
                                "trace:" + event.seq.toString().padStart(12, '0'),
                            )
                        }
                }
            }
        val plans =
            (reports + traced)
                .groupBy { it.taskId }
                .values
                .mapNotNull { it.maxWithOrNull(ordering) }
        val active =
            ConversationRules.openTask(me, state.messages, state.traces)?.takeIf {
                it.status == "acked"
            }
        return (plans.firstOrNull { it.taskId == active?.id } ?: plans.maxWithOrNull(ordering))
            ?.takeIf { p -> p.items.any { it.state != "done" } }
    }
}

data class ChatQuestion(
    val task: Message,
    val update: Message,
    val choices: List<Pair<String, String>>,
)

object ChatQuestions {
    fun current(me: String, messages: List<Message>): ChatQuestion? {
        val task = ConversationRules.askingTask(me, messages) ?: return null
        val update =
            messages.firstOrNull { it.id == task.asking && it.ask && !it.e2e } ?: return null
        val choices =
            update.body
                .lines()
                .mapNotNull { line ->
                    Regex("^\\s*(\\d+)\\.\\s+(.+)$").matchEntire(line)?.let {
                        it.groupValues[1] to it.groupValues[2]
                    }
                }
                .take(6)
        return ChatQuestion(task, update, choices)
    }
}
