package dev.myco.conversation

import dev.myco.model.*
import java.time.Instant

object SessionState {
    private fun time(s: String?): Long = runCatching {
        Instant.parse(s).toEpochMilli()
    }
        .getOrDefault(0)

    fun receivesInSession(status: AgentStatus?): Boolean {
        if (status == null) return false
        val agent = status.agent
        val cli = agent.runtime?.cli?.takeIf { it.isNotBlank() } ?: agent.binding.harness
        return status.receiving == "session" ||
            cli == "inbox" ||
            (agent.machineId.isNullOrBlank() && cli.endsWith("-cloud"))
    }

    fun away(task: Message, status: AgentStatus?, now: Long): Long? {
        if (
            task.status !in setOf("acked", "delivered") ||
                !task.asking.isNullOrBlank() ||
                status == null ||
                !status.agent.online ||
                status.state == "offline" ||
                status.inboxWait != "closed" ||
                !receivesInSession(status)
        )
            return null
        val left = time(status.inboxWaitAt)
        val last = time(task.activeAt ?: task.updatedAt)
        return left.takeIf { it > 0 && last > 0 && now - it >= 600_000 && now - last >= 600_000 }
    }

    fun cloudLink(agent: Agent): String? {
        val cli = agent.runtime?.cli?.takeIf { it.isNotBlank() } ?: agent.binding.harness
        val id = agent.binding.sessionId.orEmpty()
        return if (
            agent.machineId.isNullOrBlank() &&
                cli == "claude-cloud" &&
                Regex("session_[A-Za-z0-9]+").matches(id)
        )
            "https://claude.ai/code/$id"
        else null
    }

    fun latestActivity(task: Message, state: ConversationState): Long =
        maxOf(
            time(task.activeAt ?: task.updatedAt),
            state.messages
                .filter {
                    (it.from == task.to && time(it.createdAt) >= time(task.createdAt)) ||
                        (it.type == "progress" && it.replyTo == task.id)
                }
                .maxOfOrNull { time(it.createdAt) } ?: 0,
            state.traces[task.id].orEmpty().maxOfOrNull { time(it.at) } ?: 0,
        )

    fun away(task: Message, state: ConversationState, now: Long): Long? {
        val observed = if (state.observedAtMs > 0) minOf(now, state.observedAtMs + 20_000) else now
        val updated =
            task.copy(activeAt = Instant.ofEpochMilli(latestActivity(task, state)).toString())
        return away(updated, state.agentStatus, observed)
    }

    fun isAgentLog(text: String?): Boolean {
        val clean = text.orEmpty().replace(Regex("\\u001B?\\[[0-9;?]*m"), "").trim()
        return Regex(
                "^\\d{4}-\\d\\d-\\d\\dT[0-9:.]+Z?\\s+(TRACE|DEBUG|INFO|WARN|ERROR)\\s+[a-z0-9_]+(::[a-z0-9_]+)*:"
            )
            .containsMatchIn(clean)
    }
}

object ChatOrder {
    fun pin(id: String, pinned: Boolean, ids: List<String>): List<String> =
        if (pinned) listOf(id) + ids.filterNot { it == id } else ids.filterNot { it == id }

    fun order(rows: List<AgentStatus>, ids: List<String>): List<AgentStatus> {
        val byName = rows.associateBy { it.agent.name }
        return ids.distinct().mapNotNull { byName[it] } + rows.filterNot { it.agent.name in ids }
    }

    fun tint(id: String): Int {
        var hash = 0xcbf29ce484222325UL.toLong()
        id.toByteArray(Charsets.UTF_8).forEach {
            hash = (hash xor (it.toLong() and 255)) * 0x100000001b3L
        }
        return ((hash.toULong()) % 8u).toInt()
    }
}
