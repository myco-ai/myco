package dev.myco.conversation

import dev.myco.model.*
import java.time.Instant
import org.junit.Assert.*
import org.junit.Test

class ChatPresentationTest {
    private val me = "@console:person"

    private fun message(body: String, id: String = "m") = Message(id, "agent", me, body = body)

    private fun task(id: String = "task", asking: String? = null) =
        Message(
            id,
            me,
            "agent",
            id,
            status = "acked",
            asking = asking,
            createdAt = "2026-12-04T12:00:00Z",
        )

    @Test
    fun goalMessagesKeepMultilineFactsAndBlankTrailingValues() {
        val turn =
            SystemMessages.parse(
                message(
                    "Goal turn 3/16 · gol_x\nREAD-ONLY OBJECTIVE: Make it work\nDONE WHEN: All checks pass\nDeadline: 2026-12-04T13:00:00Z\nPrevious summary: First\nSecond\nNext step: \nAdvance this goal without asking again"
                )
            )!!
        assertEquals(SystemMessage.Kind.GoalTurn, turn.kind)
        assertEquals(3, turn.round)
        assertEquals("First\nSecond", turn.facts.first { it.first == "Last round" }.second)
        val note =
            SystemMessages.parse(
                message(
                    "Goal gol_x: stopped\nObjective: Check progress\nRounds: 1/16\nProgress: Saved\nNext step: \nReason: "
                )
            )!!
        assertEquals("stopped", note.state)
        assertEquals("", note.facts.first { it.first == "Why" }.second)
        val paused =
            SystemMessages.parse(
                message(
                    "Goal gol_x: paused\nObjective: Ship\nRounds: 4/16\nProgress: Waiting\nNext step: Review\nReason: blocked\nWaiting: agent busy: 2 open tasks\n请决定下一步怎么做，确认后再恢复目标。"
                )
            )!!
        assertEquals(
            "agent busy: 2 open tasks",
            paused.facts.first { it.first == "Waiting" }.second,
        )
        assertEquals("blocked", paused.facts.first { it.first == "Why" }.second)
    }

    @Test
    fun workflowMessagesRequireTheRealHeadAndRunAndKeepTheOutcome() {
        val step =
            SystemMessages.parse(
                message("[工作流「发布」· 第 6 步 finish · 第 2 次]\n\nPublish\n\n---\n这是工作流里的一步：do this step")
            )!!
        assertEquals(SystemMessage.Kind.WorkflowStep, step.kind)
        assertEquals("finish", step.state)
        assertEquals(2, step.limit)
        assertEquals("Publish", step.summary)
        val note =
            SystemMessages.parse(
                message(
                    "[工作流「发布」失败了：test timed out] 运行 run_abc\n- test（machine）：超时了\nextra line\n详情：myco workflow run show"
                )
            )!!
        assertEquals("failed", note.state)
        assertTrue(note.summary.contains("extra line"))
        assertFalse(note.summary.contains("详情："))
        for (body in
            listOf(
                "Goal: ship it",
                "[工作流「发布」完成了]\nmissing run",
                "[工作流] ordinary words",
            )) assertNull(SystemMessages.parse(message(body)))
        assertNull(
            SystemMessages.parse(
                message(
                        "Goal gol_x: stopped\nObjective: X\nRounds: 1/2\nProgress: \nNext step: \nReason: "
                    )
                    .copy(e2e = true)
            )
        )
    }

    @Test
    fun checklistPlansIgnoreFencedExamplesAndFollowRealTimestampOrdering() {
        assertTrue(ChatPlans.items("```\n- [ ] fake\n- [ ] fake too\n```").isEmpty())
        assertTrue(ChatPlans.items("- [ ] only one").isEmpty())
        val p1 =
            message("Doing:\n- [x] Read\n\n- [~] Build\n- [ ] Test", "p1")
                .copy(type = "progress", replyTo = "task", createdAt = "2026-12-04T12:00:00Z")
        val p2 =
            p1.copy(
                id = "p2",
                body = "- [x] Read\n- [x] Build\n- [ ] Test",
                createdAt = "2026-12-04T12:00:00.100Z",
            )
        val state = ConversationState(messages = listOf(task(), p2, p1))
        assertEquals(2, ChatPlans.latest(state, me)!!.items.count { it.state == "done" })
        assertNull(
            ChatPlans.latest(
                state.copy(messages = listOf(task(), p2.copy(body = "- [x] One\n- [x] Two"))),
                me,
            )
        )
        assertNull(ChatPlans.latest(state.copy(hidden = setOf("p1", "p2")), me))
    }

    @Test
    fun aPendingQuestionTakesPriorityOverANewerTaskButNotAfterAnAnswer() {
        val old = task(asking = "q").copy(status = "held")
        val newer = task("newer").copy(createdAt = "2026-12-04T12:00:10Z")
        val question =
            message("Which?\n1. Keep\n2. Change", "q")
                .copy(type = "progress", ask = true, replyTo = old.id)
        val state = ConversationState(messages = listOf(old, newer, question))
        assertEquals(old.id, ConversationRules.askingTask(me, state.messages)!!.id)
        assertEquals(ComposerAction.Answer, ConversationRules.action(me, state))
        assertEquals(
            listOf("1" to "Keep", "2" to "Change"),
            ChatQuestions.current(me, state.messages)!!.choices,
        )
        val done = message("Done", "reply").copy(type = "reply", replyTo = old.id)
        assertNull(ConversationRules.askingTask(me, state.messages + done))
        assertEquals(
            ComposerAction.Stop,
            ConversationRules.action(me, state.copy(messages = state.messages + done)),
        )
        assertNull(ConversationRules.askingTask(me, listOf(old.copy(after = newer.id), newer)))
    }

    @Test
    fun quotaWarningsAndSharedObservationsDoNotBecomeLocalAuthorization() {
        val now = Instant.parse("2026-12-04T12:00:00Z").toEpochMilli()
        val quota =
            Quota(
                status = "ok",
                at = "2026-12-04T11:59:00Z",
                shared = true,
                windows = listOf(QuotaWindow("primary", used = .91, status = "allowed_warning")),
            )
        val warning = QuotaRules.summarize(quota, now)!!
        assertFalse(warning.spent)
        assertTrue(warning.warning)
        assertEquals(9, warning.left)
        assertTrue(QuotaRules.summarize(quota.copy(status = "auth_required"), now)!!.reference)
        assertTrue(
            QuotaRules.summarize(
                    quota.copy(at = "2026-12-04T09:00:00Z", sharedAt = "2026-12-04T12:00:00Z"),
                    now,
                )!!
                .reference
        )
        assertNull(
            QuotaRules.summarize(
                quota.copy(
                    windows = listOf(QuotaWindow(used = 1.0, resetsAt = "2026-12-04T11:00:00Z"))
                ),
                now,
            )
        )
        assertNull(QuotaRules.summarize(quota.copy(windows = listOf(QuotaWindow())), now))
        assertNull(QuotaRules.summarize(quota.copy(at = null), now))
        assertTrue(
            QuotaRules.summarize(quota.copy(windows = listOf(QuotaWindow(used = 1.0))), now)!!.spent
        )
    }

    @Test
    fun stateFiltersKeepWaitingDistinctFromWorkingAndRemoveTerminals() {
        val agent = Agent("a", "agent", online = true)
        assertEquals(
            ConversationFilter.NeedsInput,
            ConversationLists.group(
                AgentStatus(agent, "working", current = listOf(task(asking = "q")))
            ),
        )
        assertEquals(
            ConversationFilter.Working,
            ConversationLists.group(AgentStatus(agent, "working")),
        )
        assertTrue(ConversationLists.terminal(agent.copy(binding = Binding("exec"))))
        assertFalse(ConversationLists.terminal(agent))
    }

    @Test
    fun aTodoWriteTraceUpdatesTheSameTaskPlanAndFinishedPlansDisappear() {
        val trace =
            TraceEvent(
                2,
                "tool",
                "2026-12-04T12:00:20Z",
                TraceStep(tool = "TodoWrite", input = "[x] Read\n[-] Build"),
            )
        val state =
            ConversationState(messages = listOf(task()), traces = mapOf("task" to listOf(trace)))
        assertEquals("doing", ChatPlans.latest(state, me)!!.items.last().state)
        val done =
            trace.copy(
                seq = 3,
                at = "2026-12-04T12:00:20.1Z",
                step = trace.step!!.copy(input = "+ [x] Read\n* [x] Build"),
            )
        assertNull(ChatPlans.latest(state.copy(traces = mapOf("task" to listOf(trace, done))), me))
        assertNull(ChatPlans.latest(state.copy(hidden = setOf("task")), me))
    }
}
