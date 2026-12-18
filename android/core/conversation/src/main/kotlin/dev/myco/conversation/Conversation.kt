package dev.myco.conversation

import dev.myco.model.*
import java.time.Instant
import java.util.UUID
import kotlinx.coroutines.*
import kotlinx.coroutines.flow.*
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock

private fun timestamp(value: String): Long = runCatching {
    Instant.parse(value).toEpochMilli()
}
    .getOrDefault(0L)

enum class ComposerAction {
    Send,
    Answer,
    Steer,
    Stop,
}

data class PendingFile(
    val localId: String,
    val name: String,
    val file: HubFile? = null,
    val uploading: Boolean = true,
    val error: String? = null,
)

typealias Outgoing = PendingSend

data class ConversationState(
    val messages: List<Message> = emptyList(),
    val draft: String = "",
    val files: List<PendingFile> = emptyList(),
    val outgoing: List<Outgoing> = emptyList(),
    val traces: Map<String, List<TraceEvent>> = emptyMap(),
    val hidden: Set<String> = emptySet(),
    val loaded: Boolean = false,
    val more: Boolean = false,
    val loadingEarlier: Boolean = false,
    val sending: Boolean = false,
    val stale: Boolean = false,
    val observedAtMs: Long = 0,
    val hubStaleTasks: Set<String> = emptySet(),
    val overviewAtMs: Long = 0,
    val failure: String? = null,
    val closedPlan: String? = null,
    val agentStatus: AgentStatus? = null,
    val answeringQuestion: String? = null,
    val automationNames: Map<String, String> = emptyMap(),
)

/**
 * The same task/held/answered rules as iOS ConversationBuilder. Pure and independently testable.
 */
object ConversationRules {
    fun askingTask(me: String, messages: List<Message>): Message? {
        val waiting = waiting(messages).map { it.id }.toSet()
        val answered =
            messages.filter { it.type in setOf("reply", "event") }.mapNotNull { it.replyTo }.toSet()
        return messages
            .filter {
                it.from == me &&
                    it.isOpen &&
                    !it.e2e &&
                    !it.asking.isNullOrBlank() &&
                    it.id !in waiting &&
                    it.id !in answered
            }
            .maxByOrNull { timestamp(it.createdAt) }
    }

    fun hubSaysStale(task: Message, state: ConversationState, nowMs: Long): Boolean =
        !state.stale &&
            state.overviewAtMs > 0 &&
            nowMs - state.overviewAtMs <= 20_000 &&
            task.id in state.hubStaleTasks

    /** A task is only possibly stuck after the last successful Hub read. */
    fun possiblyStuck(task: Message, state: ConversationState, nowMs: Long): Boolean {
        if (task.status != "acked" || state.stale || state.observedAtMs == 0L) return false
        if (SessionState.away(task, state, nowMs) != null) return false
        if (hubSaysStale(task, state, nowMs)) return true
        if (paused(state.traces[task.id].orEmpty())) return false
        val recipient = state.agentStatus
        if (recipient != null && (!recipient.agent.online || recipient.state == "offline"))
            return true
        val last = SessionState.latestActivity(task, state)
        val threshold = if (SessionState.receivesInSession(recipient)) 30 * 60_000 else 20 * 60_000
        return last > 0 && minOf(nowMs, state.observedAtMs + 20_000) - last >= threshold
    }

    fun waiting(messages: List<Message>): List<Message> {
        val byId = messages.associateBy { it.id }
        return messages
            .filter { it.isOpen && byId[it.after]?.isOpen == true }
            .sortedBy { timestamp(it.createdAt) }
    }

    fun paused(events: List<TraceEvent>): Boolean {
        val last = events.lastOrNull() ?: return false
        if (last.kind == "usage") return true
        val end = events.indexOfLast { it.kind == "turn_end" }
        return end >= 0 &&
            events.drop(end + 1).none { it.kind in setOf("tool", "text", "thinking", "delta") }
    }

    fun openTask(
        me: String,
        messages: List<Message>,
        traces: Map<String, List<TraceEvent>> = emptyMap(),
    ): Message? {
        val waiting = waiting(messages).map { it.id }.toSet()
        val answered =
            messages.filter { it.type in setOf("reply", "event") }.mapNotNull { it.replyTo }.toSet()
        return messages
            .filter { it.from == me && it.isOpen && it.id !in waiting && it.id !in answered }
            .filter {
                !it.asking.isNullOrBlank() ||
                    (it.status != "held" && !paused(traces[it.id].orEmpty()))
            }
            .maxByOrNull { timestamp(it.createdAt) }
    }

    fun steerTask(
        me: String,
        state: ConversationState,
        nowMs: Long = System.currentTimeMillis(),
    ): Message? {
        val task = openTask(me, state.messages, state.traces) ?: return null
        val status = state.agentStatus
        if (
            task.asking.isNullOrBlank() &&
                ((status != null && (!status.agent.online || status.state == "offline")) ||
                    possiblyStuck(task, state, nowMs))
        )
            return null
        return task
    }

    fun action(me: String, state: ConversationState): ComposerAction {
        if (askingTask(me, state.messages) != null) return ComposerAction.Answer
        if (steerTask(me, state) == null) return ComposerAction.Send
        return if (state.draft.isNotBlank() || state.files.isNotEmpty()) ComposerAction.Steer
        else ComposerAction.Stop
    }

    fun visible(state: ConversationState, me: String): List<Message> {
        val waiting = waiting(state.messages).map { it.id }.toSet()
        return state.messages.filter {
            it.id !in state.hidden &&
                it.id !in waiting &&
                !(it.from == me &&
                    it.after != null &&
                    it.status == "failed" &&
                    it.error == "stopped by the sender")
        }
    }
}

/** One screen owns one controller; cancelling its scope cancels every transport request. */
class ConversationController(
    val hub: Hub,
    val me: String,
    val agent: String,
    private val key: String,
    private val store: ConversationStore,
    private val scope: CoroutineScope,
    private val project: String? = null,
) {
    private val mutable = MutableStateFlow(ConversationState())
    val state = mutable.asStateFlow()
    private val refreshLock = Mutex()
    private val actionLock = Mutex()
    private var failures = 0
    private var lastOverviewAttemptMs = 0L
    private var poll: Job? = null
    private var details: Job? = null
    private var overviewJob: Job? = null
    private var restored = false
    private var edited = false
    private val pendingLock = Mutex()
    private var draftSave: Job? = null
    private var earlierLoaded = false
    private var startedProjectThread: String? = null

    suspend fun restore() {
        if (restored) return
        val cached = recover(emptyList<Message>()) { store.messages(key) }
        val draft = recover(DraftState()) { store.draftState(key) }
        val closed = recover<String?>(null) { store.closedPlan(key) }
        val pending =
            recover(emptyList<PendingSend>()) { store.pending(key) }
                .map {
                    it.copy(
                        error =
                            it.error
                                ?: "Sending was interrupted. Check the conversation before trying again."
                    )
                }
        mutable.update {
            it.copy(
                messages = cached,
                draft = if (!edited) draft.text else it.draft,
                answeringQuestion = if (!edited) draft.questionId else it.answeringQuestion,
                outgoing = pending,
                loaded = cached.isNotEmpty(),
                closedPlan = closed,
                stale = cached.isNotEmpty(),
            )
        }
        restored = true
    }

    fun setDraft(value: String) {
        edited = true
        mutable.update {
            it.copy(
                draft = value,
                answeringQuestion =
                    when {
                        value.isBlank() -> null
                        it.draft.isBlank() -> ConversationRules.askingTask(me, it.messages)?.asking
                        else -> it.answeringQuestion
                    },
            )
        }
        draftSave?.cancel()
        val saved = DraftState(value, mutable.value.answeringQuestion)
        draftSave = scope.launch {
            delay(250)
            recover(Unit) { store.saveDraftState(key, saved) }
        }
    }

    fun chooseAnswer(questionId: String, number: String): Boolean {
        val state = mutable.value
        val question = ChatQuestions.current(me, state.messages) ?: return false
        if (
            state.sending ||
                state.draft.isNotBlank() ||
                question.update.id != questionId ||
                question.choices.none { it.first == number }
        )
            return false
        setDraft(number)
        return true
    }

    suspend fun closePlan(id: String) {
        if (ChatPlans.latest(mutable.value, me)?.id != id) return
        try {
            store.saveClosedPlan(key, id)
            mutable.update { it.copy(closedPlan = id) }
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            mutable.update { it.copy(failure = "Could not save the closed plan. Try again.") }
        }
    }

    suspend fun loadAttachment(file: Attachment): ByteArray = hub.file(file.fileId)

    fun start() {
        if (poll?.isActive == true) return
        poll = scope.launch {
            restore()
            launch {
                try {
                    val ids = hub.hidden()
                    mutable.update { it.copy(hidden = ids.toSet()) }
                } catch (e: CancellationException) {
                    throw e
                } catch (_: Exception) {}
            }
            while (isActive) {
                refresh()
                delay(2_000)
            }
        }
    }

    fun stopPolling() {
        poll?.cancel()
        poll = null
        details?.cancel()
        details = null
        overviewJob?.cancel()
        overviewJob = null
        lastOverviewAttemptMs = 0L
        val snapshot = mutable.value
        val draft = DraftState(snapshot.draft, snapshot.answeringQuestion)
        draftSave?.cancel()
        scope.launch(NonCancellable) { recover(Unit) { store.saveDraftState(key, draft) } }
    }

    private suspend fun <T> recover(default: T, operation: suspend () -> T): T =
        try {
            operation()
        } catch (e: CancellationException) {
            throw e
        } catch (_: Exception) {
            default
        }

    private suspend fun persistPending() = pendingLock.withLock {
        store.savePending(key, mutable.value.outgoing)
    }

    suspend fun refresh(userInitiated: Boolean = false) = refreshLock.withLock {
        try {
            val page = hub.exchanges(me, agent)
            merge(page.messages)
            mutable.update {
                it.copy(
                    loaded = true,
                    stale = false,
                    observedAtMs = System.currentTimeMillis(),
                    failure = if (userInitiated) null else it.failure,
                    more = if (earlierLoaded) it.more else page.more,
                )
            }
            failures = 0
            // The overview is the Hub's authoritative answer for tasks that
            // remain open but show no life. A failed read cannot make old
            // overview data current again.
            val nowMs = System.currentTimeMillis()
            if (nowMs - lastOverviewAttemptMs >= 5_000 && overviewJob?.isActive != true) {
                lastOverviewAttemptMs = nowMs
                overviewJob = scope.launch { loadOverview() }
            }
            // Details are independent: a slow trace never delays a newly received reply.
            if (details?.isActive != true) details = scope.launch { loadTraces() }
            runCatching {
                store.saveMessages(key, mutable.value.messages)
                persistPending()
            }
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            failures++
            mutable.update {
                it.copy(
                    loaded = true,
                    stale = userInitiated || failures >= 2 || it.messages.isEmpty(),
                    failure = if (userInitiated || it.messages.isEmpty()) words(e) else it.failure,
                )
            }
        }
    }

    private suspend fun loadOverview() {
        try {
            val overview = hub.overview()
            if (
                mutable.value.messages.any {
                    !it.automation.isNullOrBlank() &&
                        it.automation !in mutable.value.automationNames
                }
            ) {
                try {
                    val names = hub.automationNames()
                    mutable.update { it.copy(automationNames = names) }
                } catch (e: CancellationException) {
                    throw e
                } catch (_: Exception) {}
            }
            val agentStatus = overview.agents.firstOrNull { it.agent.name == agent }
            mutable.update {
                it.copy(
                    agentStatus = agentStatus,
                    hubStaleTasks =
                        overview.agents
                            .firstOrNull { row -> row.agent.name == agent }
                            ?.staleTasks
                            .orEmpty()
                            .toSet(),
                    overviewAtMs = System.currentTimeMillis(),
                )
            }
        } catch (e: CancellationException) {
            throw e
        } catch (_: Exception) {
            // A failed overview read must not be mistaken for fresh state.
        }
    }

    private fun merge(incoming: List<Message>) {
        mutable.update { state ->
            val known = state.messages.associateBy { it.id }.toMutableMap()
            incoming.forEach { message ->
                val old = known[message.id]
                if (old == null || timestamp(old.updatedAt) <= timestamp(message.updatedAt))
                    known[message.id] = message
            }
            val sorted =
                known.values.sortedWith(
                    compareBy<Message> { timestamp(it.createdAt) }.thenBy { it.id }
                )
            val candidates = incoming.distinctBy { it.id }.toMutableList()
            val pending =
                state.outgoing.filterNot { local ->
                    val match = candidates.indexOfFirst {
                        it.from == me &&
                            it.body == local.body &&
                            timestamp(it.createdAt) >= timestamp(local.createdAt) &&
                            it.attachments.map { file -> file.fileId }.toSet() ==
                                local.files.map { file -> file.id }.toSet()
                    }
                    if (match >= 0) {
                        candidates.removeAt(match)
                        true
                    } else false
                }
            state.copy(messages = sorted, outgoing = pending)
        }
    }

    private val traceLock = Mutex()

    private suspend fun loadTraces() {
        if (!traceLock.tryLock()) return
        try {
            val tasks =
                mutable.value.messages.filter { it.type == "task" && it.from == me }.takeLast(6)
            supervisorScope {
                tasks
                    .map { task ->
                        launch {
                            try {
                                val old = mutable.value.traces[task.id].orEmpty()
                                if (!task.isOpen && old.isNotEmpty()) return@launch
                                val trace = hub.trace(task.id, old.lastOrNull()?.seq ?: 0)
                                mutable.update {
                                    it.copy(
                                        traces =
                                            it.traces +
                                                (task.id to
                                                    (old + trace.events)
                                                        .distinctBy { e -> e.seq }
                                                        .sortedBy { e -> e.seq })
                                    )
                                }
                            } catch (e: CancellationException) {
                                throw e
                            } catch (_: Exception) {}
                        }
                    }
                    .joinAll()
            }
        } finally {
            traceLock.unlock()
        }
    }

    suspend fun earlier() {
        if (mutable.value.loadingEarlier || !mutable.value.more) return
        mutable.update { it.copy(loadingEarlier = true) }
        try {
            val oldest =
                mutable.value.messages.firstOrNull()?.createdAt?.let {
                    Instant.parse(it).toEpochMilli()
                }
            val page = hub.exchanges(me, agent, oldest)
            earlierLoaded = true
            merge(page.messages)
            mutable.update { it.copy(more = page.more) }
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            mutable.update { it.copy(failure = words(e)) }
        } finally {
            mutable.update { it.copy(loadingEarlier = false) }
        }
    }

    suspend fun submit(queue: Boolean = false, stop: Boolean = false) {
        if (queue && stop) return
        if (!actionLock.tryLock()) return
        try {
            val current = mutable.value
            val action = if (stop) ComposerAction.Stop else ConversationRules.action(me, current)
            val open =
                if (action == ComposerAction.Answer)
                    ConversationRules.askingTask(me, current.messages)
                else if (stop) ConversationRules.openTask(me, current.messages, current.traces)
                else ConversationRules.steerTask(me, current)
            if (
                action != ComposerAction.Stop &&
                    current.answeringQuestion != null &&
                    current.answeringQuestion != open?.asking
            ) {
                mutable.update {
                    it.copy(
                        failure =
                            "The question changed. Your draft is still here; clear it and review the new question before replying."
                    )
                }
                return
            }
            if (queue && action == ComposerAction.Answer) return
            if (action == ComposerAction.Stop && !queue) {
                if (open == null) return
                mutable.update { it.copy(sending = true) }
                hub.stop(requireNotNull(open).id)
                refresh()
                return
            }
            if (current.files.any { it.uploading || it.error != null }) return
            val body = current.draft.trim()
            val files = current.files.mapNotNull { it.file }
            if (body.isEmpty() && files.isEmpty()) return
            val local =
                Outgoing(
                    UUID.randomUUID().toString(),
                    body,
                    files,
                    questionId = if (action == ComposerAction.Answer) open?.asking else null,
                )
            // Persist before sending: an interrupted process must not lose the person's words.
            mutable.update {
                it.copy(
                    sending = true,
                    draft = "",
                    answeringQuestion = null,
                    files = emptyList(),
                    outgoing = it.outgoing + local,
                    failure = null,
                )
            }
            draftSave?.cancel()
            try {
                persistPending()
                recover(Unit) {
                    store.saveDraftState(
                        key,
                        DraftState(mutable.value.draft, mutable.value.answeringQuestion),
                    )
                }
                if (action in setOf(ComposerAction.Steer, ComposerAction.Answer) && !queue) {
                    hub.steer(requireNotNull(open).id, body, files.map { it.id })
                    // Retain the local bubble until an authoritative read finishes.
                    refresh()
                } else {
                    val thread =
                        if (project == null) current.messages.lastOrNull()?.threadId
                        else startedProjectThread
                    val sent =
                        hub.send(
                            SendRequest(
                                agent,
                                body,
                                thread?.takeIf { it.isNotEmpty() },
                                project,
                                if (queue) open?.id else null,
                                files.map { it.id },
                            )
                        )
                    if (project != null) startedProjectThread = sent.threadId
                    merge(listOf(sent))
                }
                if (
                    action !in setOf(ComposerAction.Steer, ComposerAction.Answer) ||
                        queue ||
                        mutable.value.messages.any {
                            it.from == me &&
                                it.type == "steer" &&
                                it.body == body &&
                                timestamp(it.createdAt) >= timestamp(local.createdAt)
                        }
                ) {
                    mutable.update {
                        it.copy(outgoing = it.outgoing.filterNot { o -> o.id == local.id })
                    }
                }
            } catch (e: CancellationException) {
                throw e
            } catch (e: Exception) {
                mutable.update {
                    it.copy(
                        outgoing =
                            it.outgoing.map { o ->
                                if (o.id == local.id) o.copy(error = words(e)) else o
                            }
                    )
                }
            }
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            mutable.update { it.copy(failure = words(e)) }
        } finally {
            withContext(NonCancellable) {
                runCatching { persistPending() }
            }
            mutable.update { it.copy(sending = false) }
            actionLock.unlock()
        }
    }

    fun recoverOutgoing(id: String) {
        val item = mutable.value.outgoing.find { it.id == id } ?: return
        if (mutable.value.draft.isNotBlank()) return
        mutable.update {
            it.copy(
                draft = item.body,
                answeringQuestion = item.questionId,
                files = item.files.map { f -> PendingFile(f.id, f.name, f, false) },
            )
        }
        edited = true
        draftSave?.cancel()
        draftSave = scope.launch {
            try {
                // Keep the durable outbox until the recovered draft is safely stored.
                store.saveDraftState(key, DraftState(item.body, item.questionId))
                mutable.update { it.copy(outgoing = it.outgoing.filterNot { o -> o.id == id }) }
                persistPending()
            } catch (e: CancellationException) {
                throw e
            } catch (e: Exception) {
                mutable.update { it.copy(failure = words(e)) }
            }
        }
    }

    suspend fun attach(name: String, type: String, bytes: ByteArray) {
        val id = UUID.randomUUID().toString()
        mutable.update { it.copy(files = it.files + PendingFile(id, name)) }
        try {
            val file = hub.upload(name, type, bytes)
            mutable.update {
                it.copy(
                    files =
                        it.files.map { f ->
                            if (f.localId == id) f.copy(file = file, uploading = false) else f
                        }
                )
            }
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            mutable.update {
                it.copy(
                    files =
                        it.files.map { f ->
                            if (f.localId == id) f.copy(uploading = false, error = words(e)) else f
                        }
                )
            }
        }
    }

    fun removeFile(id: String) {
        mutable.update { it.copy(files = it.files.filterNot { f -> f.localId == id }) }
    }

    suspend fun hide(id: String, hidden: Boolean) {
        val ids =
            hub.setHidden(
                if (hidden) listOf(id) else emptyList(),
                if (hidden) emptyList() else listOf(id),
            )
        mutable.update { it.copy(hidden = ids.toSet()) }
    }

    suspend fun withdraw(message: Message, edit: Boolean) {
        hub.stop(message.id)
        merge(
            listOf(
                message.copy(
                    status = "failed",
                    error = "stopped by the sender",
                    updatedAt = Instant.now().toString(),
                )
            )
        )
        if (edit) {
            mutable.update {
                it.copy(
                    files =
                        message.attachments.map { f ->
                            PendingFile(
                                f.fileId,
                                f.name,
                                HubFile(f.fileId, f.name, f.size, f.contentType),
                                false,
                            )
                        }
                )
            }
            setDraft(message.body)
        }
    }

    suspend fun resend(message: Message) {
        merge(
            listOf(
                hub.send(
                    SendRequest(
                        agent,
                        message.body,
                        message.threadId,
                        project,
                        attachments = message.attachments.map { it.fileId },
                    )
                )
            )
        )
    }

    fun clearFailure() {
        mutable.update { it.copy(failure = null) }
    }

    private fun words(e: Exception) =
        when (e) {
            is HubException ->
                listOf(e.failure.message, e.failure.suggestion)
                    .filter { it.isNotBlank() }
                    .joinToString(". ")
            else -> e.message ?: "Could not reach the workspace"
        }
}
