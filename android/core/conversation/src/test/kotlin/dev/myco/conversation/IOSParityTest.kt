package dev.myco.conversation

import dev.myco.model.*
import java.time.Instant
import org.junit.Assert.*
import org.junit.Test

class IOSParityTest {
    private val now = Instant.parse("2026-12-18T12:00:00Z").toEpochMilli()

    private fun at(seconds: Long) = Instant.ofEpochMilli(now + seconds * 1000).toString()

    private val me = "@console:person"

    private fun task(status: String = "acked", age: Long = 900) =
        Message(
            "t",
            me,
            "agent",
            status = status,
            createdAt = at(-age - 60),
            updatedAt = at(-age),
            activeAt = at(-age),
        )

    private fun status(wait: String? = "closed", age: Long = 900) =
        AgentStatus(
            Agent(
                "a",
                "agent",
                online = true,
                binding = Binding(harness = "claude-cloud", sessionId = "session_01AbC9"),
            ),
            receiving = "session",
            inboxWait = wait,
            inboxWaitAt = at(-age),
        )

    private fun snapshot(t: Message = task(), s: AgentStatus = status()) =
        ConversationState(
            messages = listOf(t),
            agentStatus = s,
            observedAtMs = now,
            overviewAtMs = now,
        )

    @Test
    fun anAwaySessionWinsOverTheHubsStaleTaskFlag() {
        val t = task()
        val state = snapshot().copy(hubStaleTasks = setOf(t.id))
        assertEquals(now - 900_000, SessionState.away(t, state, now))
        assertFalse(ConversationRules.possiblyStuck(t, state, now))
        assertNotNull(ConversationRules.steerTask(me, state, now))
        assertEquals(now - 900_000, SessionState.away(task("delivered"), status(), now))
    }

    @Test
    fun everyAwayConditionIsRequiredAndRecentAgentSpeechCountsAsActivity() {
        assertNull(SessionState.away(task(age = 300), status(), now))
        assertNull(SessionState.away(task(), status(age = 300), now))
        assertNull(SessionState.away(task(), status("open"), now))
        assertNull(SessionState.away(task(), status(null), now))
        assertNull(SessionState.away(task("held"), status(), now))
        assertNull(SessionState.away(task().copy(asking = "q"), status(), now))
        assertNull(
            SessionState.away(
                task(),
                status()
                    .copy(
                        receiving = "runner",
                        agent =
                            Agent(
                                "a",
                                "agent",
                                online = true,
                                binding = Binding(harness = "codex"),
                                machineId = "mac",
                            ),
                    ),
                now,
            )
        )
        val speech = Message("other", "agent", me, type = "note", createdAt = at(-20))
        assertNull(
            SessionState.away(task(), snapshot().copy(messages = listOf(task(), speech)), now)
        )
    }

    @Test
    fun offlineAndDormantTasksUseOrdinarySendButQuestionsKeepTheirAnswerTarget() {
        val offline =
            snapshot(
                s = status().copy(agent = status().agent.copy(online = false), state = "offline")
            )
        assertNull(ConversationRules.steerTask(me, offline, now))
        assertEquals(ComposerAction.Send, ConversationRules.action(me, offline))
        assertEquals(
            ComposerAction.Answer,
            ConversationRules.action(me, offline.copy(messages = listOf(task().copy(asking = "q")))),
        )
        val dormant = snapshot(task(age = 3600), status("open"))
        assertNull(ConversationRules.steerTask(me, dormant, now))
    }

    @Test
    fun theSessionGetsThirtyMinutesAndRunnerGetsTwenty() {
        val t = task(age = 1500)
        val session = snapshot(t, status("open"))
        assertFalse(ConversationRules.possiblyStuck(t, session, now))
        assertTrue(
            ConversationRules.possiblyStuck(
                t,
                session.copy(
                    agentStatus =
                        status("open")
                            .copy(
                                receiving = "runner",
                                agent =
                                    Agent(
                                        "a",
                                        "agent",
                                        online = true,
                                        machineId = "mac",
                                        binding = Binding(harness = "codex"),
                                    ),
                            )
                ),
                now,
            )
        )
    }

    @Test
    fun cloudLinksHaveAFixedOriginAndStrictSessionIdentity() {
        assertEquals(
            "https://claude.ai/code/session_01AbC9",
            SessionState.cloudLink(status().agent),
        )
        listOf("session_", "session_../x", "session_abc?token=x", "https://elsewhere").forEach { id
            ->
            assertNull(
                SessionState.cloudLink(
                    status().agent.copy(binding = Binding(harness = "claude-cloud", sessionId = id))
                )
            )
        }
        assertNull(SessionState.cloudLink(status().agent.copy(machineId = "mac")))
    }

    @Test
    fun silenceDoesNotPauseAnUnfinishedTurnAndDiagnosticLogsDoNotBecomeFailures() {
        assertFalse(
            ConversationRules.paused(
                listOf(
                    TraceEvent(
                        kind = "text",
                        at = at(-3600),
                        step = TraceStep(text = "Still working"),
                    )
                )
            )
        )
        assertTrue(ConversationRules.paused(listOf(TraceEvent(kind = "turn_end"))))
        assertFalse(
            ConversationRules.paused(
                listOf(TraceEvent(kind = "turn_end"), TraceEvent(kind = "delta"))
            )
        )
        assertTrue(
            SessionState.isAgentLog(
                "\u001B[31m2026-12-11T23:13:33Z ERROR rmcp::transport::worker: connection closed\u001B[0m"
            )
        )
        assertFalse(SessionState.isAgentLog("Cannot write the output file"))
    }

    @Test
    fun pinsKeepNewestFirstAndIgnoreMissingRowsWithoutDroppingTheirSavedIdentity() {
        val a = status().copy(agent = Agent("a", "alpha"))
        val b = status().copy(agent = Agent("b", "beta"))
        val ids = ChatOrder.pin("alpha", true, listOf("gone", "beta", "alpha"))
        assertEquals(listOf("alpha", "gone", "beta"), ids)
        assertEquals(
            listOf("alpha", "beta"),
            ChatOrder.order(listOf(b, a), ids).map { it.agent.name },
        )
        assertEquals(listOf("gone", "beta"), ChatOrder.pin("alpha", false, ids))
        assertEquals(ChatOrder.tint("workspace"), ChatOrder.tint("workspace"))
    }

    private fun wake(unchanged: Boolean = false, coordinator: Boolean = false) =
        Message(
            "wake",
            "agent",
            "agent",
            type = "task",
            automation = "wak_demo",
            body =
                """${if(unchanged)"Wakeup wak_demo: Daily review\nTrigger #3" else "Review the open work"}

---
${if(coordinator)"Self wakeup: Daily review (schedule). Set up for you by coordinator lead (project demo)." else "Scheduled by itself: Daily review (schedule). This is your own earlier note."}
Next: 2026-12-19T08:00:00Z
Pause: myco wake pause wak_demo
Report: report honestly
Wake ID: wak_demo
Trigger number: 3
Triggered at: 2026-12-18T08:00:00Z
Content unchanged: $unchanged
Last check: no new work
""",
        )

    @Test
    fun wakeCardsPreserveFactsAndFoldTheMachineFooter() {
        val card = SystemMessages.parse(wake())!!
        assertEquals(SystemMessage.Kind.Wake, card.kind)
        assertEquals("Daily review", card.name)
        assertEquals("Review the open work", card.summary)
        assertEquals("schedule", card.state)
        assertEquals("3", card.facts.first { it.first == "Trigger number" }.second)
        val same = SystemMessages.parse(wake(true, true))!!
        assertTrue(same.unchanged)
        assertEquals("", same.summary)
        assertEquals("lead", same.facts.first { it.first == "Coordinator" }.second)
        assertEquals("demo", same.facts.first { it.first == "Project" }.second)
    }

    @Test
    fun ordinaryAndEncryptedMessagesCannotBeMisclassifiedAsWakeCards() {
        assertNull(WakeMessages.parse(wake().copy(automation = null)))
        assertNull(SystemMessages.parse(wake().copy(e2e = true)))
        assertNull(
            WakeMessages.parse(
                wake().copy(body = wake().body.replace("Pause: myco wake pause ", "Not a pause: "))
            )
        )
        val card =
            SystemMessages.parse(
                Message("auto", me, "agent", body = "Read the update", automation = "auto_demo"),
                "Morning update",
            )!!
        assertEquals(SystemMessage.Kind.Automation, card.kind)
        assertEquals("Morning update", card.name)
        assertEquals("Read the update", card.summary)
    }
}
