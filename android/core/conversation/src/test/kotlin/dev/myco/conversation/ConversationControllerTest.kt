package dev.myco.conversation

import dev.myco.model.*
import java.io.IOException
import kotlinx.coroutines.*
import kotlinx.coroutines.test.*
import org.junit.Assert.*
import org.junit.Test

class ConversationControllerTest {
    private class Store : ConversationStore {
        var saved = listOf<Message>()
        var text = ""
        var question: String? = null

        override suspend fun draftState(key: String) = DraftState(text, question)

        override suspend fun saveDraftState(key: String, state: DraftState) {
            text = state.text
            question = state.questionId
        }

        var outbox = listOf<PendingSend>()
        var closed: String? = null
        var failPreferences = false

        override suspend fun closedPlan(key: String) = closed

        override suspend fun saveClosedPlan(key: String, id: String) {
            if (failPreferences) throw IOException("Preference save failed")
            closed = id
        }

        override suspend fun messages(key: String) = saved

        override suspend fun saveMessages(key: String, messages: List<Message>) {
            saved = messages
        }

        override suspend fun draft(key: String) = text

        override suspend fun saveDraft(key: String, text: String) {
            this.text = text
        }

        override suspend fun pending(key: String) = outbox

        override suspend fun savePending(key: String, pending: List<PendingSend>) {
            outbox = pending
        }
    }

    private class Server : Hub {
        var messages = listOf<Message>()
        var unavailable = false
        var sent = 0
        var failSend = false
        var blockTrace = false
        val steered = mutableListOf<Pair<String, String>>()
        val stopped = mutableListOf<String>()

        override suspend fun whoami() = Whoami(Member(name = "person"))

        override suspend fun overview() = Overview()

        override suspend fun projects() = emptyList<Project>()

        override suspend fun recent(query: String) = emptyList<Recent>()

        override suspend fun exchanges(a: String, b: String, before: Long?): MessagePage {
            if (unavailable) throw IOException("Offline")
            return MessagePage(messages)
        }

        override suspend fun send(request: SendRequest): Message {
            sent++
            if (failSend) throw IOException("Connection lost")
            return Message(
                "new",
                "@console:person",
                "agent",
                body = request.body,
                createdAt = "2026-11-22T00:00:00Z",
            )
        }

        override suspend fun steer(id: String, body: String, attachments: List<String>) {
            steered += id to body
        }

        override suspend fun stop(id: String) {
            stopped += id
        }

        override suspend fun trace(id: String, after: Int): Trace {
            if (blockTrace) awaitCancellation()
            return Trace()
        }

        override suspend fun upload(name: String, contentType: String, data: ByteArray) =
            HubFile("file", name, data.size.toLong(), contentType)

        override suspend fun file(id: String) = byteArrayOf()

        override suspend fun hidden() = emptyList<String>()

        override suspend fun setHidden(hide: List<String>, show: List<String>) = hide
    }

    @Test
    fun draftSurvivesAnAmbiguousSendAndIsNeverAutomaticallyRetried() = runTest {
        val store = Store()
        val server = Server().apply { failSend = true }
        val controller =
            ConversationController(
                server,
                "@console:person",
                "agent",
                "workspace:agent",
                store,
                backgroundScope,
            )
        controller.setDraft("Keep my words")
        controller.submit()
        assertEquals(1, server.sent)
        assertEquals("Keep my words", store.outbox.single().body)
        assertNotNull(controller.state.value.outgoing.single().error)
        val reopened =
            ConversationController(
                server,
                "@console:person",
                "agent",
                "workspace:agent",
                store,
                backgroundScope,
            )
        reopened.restore()
        assertNotNull(reopened.state.value.outgoing.single().error)
        reopened.refresh()
        assertEquals(1, server.sent)
        reopened.recoverOutgoing(reopened.state.value.outgoing.single().id)
        assertEquals("Keep my words", reopened.state.value.draft)
    }

    @Test
    fun aSlowTraceDoesNotHoldBackMessagesAndStopsOnBackground() = runTest {
        val server =
            Server().apply {
                messages = listOf(Message("task", "@console:person", "agent", status = "acked"))
                blockTrace = true
            }
        val controller =
            ConversationController(
                server,
                "@console:person",
                "agent",
                "w:a",
                Store(),
                backgroundScope,
            )
        controller.refresh()
        runCurrent()
        assertEquals(1, controller.state.value.messages.size)
        controller.stopPolling()
        runCurrent()
    }

    @Test
    fun aSingleTransientFailureKeepsTheConversationQuiet() = runTest {
        val server =
            Server().apply {
                messages = listOf(Message("reply", "agent", "@console:person", type = "reply"))
            }
        val controller =
            ConversationController(
                server,
                "@console:person",
                "agent",
                "w:a",
                Store(),
                backgroundScope,
            )
        controller.refresh()
        server.unavailable = true
        controller.refresh()
        assertFalse(controller.state.value.stale)
        controller.refresh()
        assertTrue(controller.state.value.stale)
        assertEquals(1, controller.state.value.messages.size)
        server.unavailable = false
        controller.refresh()
        assertFalse(controller.state.value.stale)
    }

    @Test
    fun aReplyTargetsThePendingQuestionAndNeverTheNewerTask() = runTest {
        val server = Server()
        val store = Store()
        val task =
            Message(
                "old",
                "@console:person",
                "agent",
                status = "held",
                asking = "q",
                createdAt = "2026-12-04T12:00:00Z",
            )
        val q =
            Message(
                "q",
                "agent",
                "@console:person",
                replyTo = "old",
                type = "progress",
                body = "Which?\n1. Keep\n2. Change",
                ask = true,
            )
        server.messages =
            listOf(
                task,
                q,
                task.copy(
                    id = "new",
                    asking = null,
                    status = "acked",
                    createdAt = "2026-12-04T12:00:10Z",
                ),
            )
        val controller =
            ConversationController(server, "@console:person", "agent", "test", store, this)
        controller.refresh()
        assertTrue(controller.chooseAnswer("q", "2"))
        assertEquals(0, server.sent)
        assertTrue(server.steered.isEmpty())
        controller.submit(stop = true)
        assertEquals(listOf("new"), server.stopped)
        assertEquals("2", controller.state.value.draft)
        assertEquals("q", controller.state.value.answeringQuestion)
        assertTrue(server.steered.isEmpty())
        controller.submit()
        assertEquals(listOf("old" to "2"), server.steered)
        assertEquals(0, server.sent)
    }

    @Test
    fun aChangedQuestionPreservesTheDraftAndClosingAPlanWaitsForPersistence() = runTest {
        val server = Server()
        val store = Store()
        val task =
            Message(
                "old",
                "@console:person",
                "agent",
                status = "held",
                asking = "q",
                createdAt = "2026-12-04T12:00:00Z",
            )
        server.messages = listOf(task)
        val controller =
            ConversationController(server, "@console:person", "agent", "test", store, this)
        controller.refresh()
        controller.setDraft("My answer")
        server.messages =
            listOf(task.copy(asking = "new-question", updatedAt = "2026-12-04T12:01:00Z"))
        controller.refresh()
        controller.submit()
        assertEquals("My answer", controller.state.value.draft)
        assertTrue(server.steered.isEmpty())
        assertEquals(0, server.sent)
        assertNotNull(controller.state.value.failure)
        val progress =
            Message(
                "p",
                "agent",
                "@console:person",
                replyTo = "old",
                type = "progress",
                body = "- [x] Read\n- [ ] Build",
            )
        server.messages = server.messages + progress
        controller.refresh()
        store.failPreferences = true
        controller.closePlan("old.plan")
        assertNull(controller.state.value.closedPlan)
        store.failPreferences = false
        controller.closePlan("old.plan")
        assertEquals("old.plan", store.closed)
        val restored =
            ConversationController(server, "@console:person", "agent", "test", store, this)
        restored.restore()
        assertEquals("old.plan", restored.state.value.closedPlan)
    }

    @Test
    fun recoveringAnInterruptedAnswerKeepsItsOriginalQuestionBinding() = runTest {
        val store =
            Store().apply {
                outbox = listOf(PendingSend("pending", "2", emptyList(), questionId = "q-old"))
            }
        val server =
            Server().apply {
                messages =
                    listOf(
                        Message(
                            "task",
                            "@console:person",
                            "agent",
                            status = "held",
                            asking = "q-new",
                        )
                    )
            }
        val controller =
            ConversationController(server, "@console:person", "agent", "test", store, this)
        controller.restore()
        controller.recoverOutgoing("pending")
        runCurrent()
        assertEquals(DraftState("2", "q-old"), store.draftState("test"))
        assertTrue(store.outbox.isEmpty())
        controller.refresh()
        controller.submit()
        assertTrue(server.steered.isEmpty())
        assertEquals(0, server.sent)
        assertEquals("2", controller.state.value.draft)
    }
}
