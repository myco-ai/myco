package dev.myco.conversation

import dev.myco.model.*
import java.time.Instant
import kotlin.math.roundToInt

data class QuotaSnapshot(
    val window: QuotaWindow,
    val left: Int,
    val spent: Boolean,
    val warning: Boolean,
    val reference: Boolean,
)

/**
 * Shared numbers never repair local authentication, and their shared_at is not a new observation.
 */
object QuotaRules {
    private fun time(value: String?): Long? = value?.let {
        runCatching { Instant.parse(it).toEpochMilli() }.getOrNull()
    }

    fun summarize(quota: Quota, now: Long): QuotaSnapshot? {
        val at = time(quota.at) ?: return null
        if (at < 946684800000L) return null
        val observed = if (!quota.profileRef.isNullOrBlank()) time(quota.checkedAt) ?: at else at
        val reference =
            quota.status !in listOf(null, "", "ok") ||
                now - observed > 3_600_000 ||
                observed > now + 60_000
        val live =
            quota.windows.filter { w ->
                w.used?.isFinite() == true &&
                    (w.resetsAt == null || (time(w.resetsAt)?.let { it > now } == true))
            }
        fun spent(w: QuotaWindow) =
            (w.used ?: 0.0) >= 1 ||
                (!w.status.isNullOrBlank() &&
                    w.status !in setOf("allowed", "allowed_warning", "warning"))
        val worst =
            live.maxWithOrNull(compareBy<QuotaWindow> { spent(it) }.thenBy { it.used })
                ?: return null
        val left = 100 - ((worst.used ?: 0.0).coerceIn(0.0, 1.0) * 100).roundToInt()
        return QuotaSnapshot(
            worst,
            left,
            spent(worst),
            worst.status in setOf("warning", "allowed_warning") || left < 20,
            reference,
        )
    }
}

enum class ConversationFilter {
    All,
    NeedsInput,
    Working,
    Queued,
    Idle,
    Offline,
}

object ConversationLists {
    fun terminal(agent: Agent) =
        agent.kind in setOf("machine", "shell") || agent.binding.harness in setOf("exec", "machine")

    fun group(row: AgentStatus): ConversationFilter =
        when {
            row.current.any { !it.asking.isNullOrBlank() && it.isOpen } || row.state == "asking" ->
                ConversationFilter.NeedsInput
            row.state == "working" -> ConversationFilter.Working
            row.state == "queued" -> ConversationFilter.Queued
            row.state == "offline" || !row.agent.online -> ConversationFilter.Offline
            else -> ConversationFilter.Idle
        }
}
