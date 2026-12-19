package dev.myco.conversation

import dev.myco.model.*
import java.time.LocalDateTime
import java.time.format.DateTimeFormatter
import java.util.UUID
import kotlinx.coroutines.*
import kotlinx.coroutines.flow.*
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock

object CreationRules {
    val ais =
        linkedMapOf(
            "claude" to "Claude Code",
            "codex" to "Codex",
            "gemini" to "Gemini CLI",
            "cursor" to "Cursor",
            "opencode" to "OpenCode",
            "kiro" to "Kiro",
            "pi" to "Pi",
            "qoder" to "Qoder CLI",
            "qwen" to "Qwen Code",
            "kimi" to "Kimi Code",
            "goose" to "goose",
            "copilot" to "GitHub Copilot",
            "auggie" to "Auggie",
            "codebuddy" to "CodeBuddy Code",
            "kilo" to "Kilo Code",
            "cline" to "Cline",
            "grok" to "Grok",
            "antigravity" to "Antigravity",
            "atomcode" to "AtomCode",
        )

    fun title(body: String): String =
        body
            .lineSequence()
            .map { it.trim() }
            .firstOrNull { it.isNotBlank() }
            ?.replace(Regex("\\s+"), " ")
            ?.let {
                if (it.codePointCount(0, it.length) > 18)
                    it.substring(0, it.offsetByCodePoints(0, 18)).trimEnd() + "…"
                else it
            } ?: "New conversation"

    fun address(title: String, suffix: String = UUID.randomUUID().toString().take(8)): String =
        (title
            .lowercase()
            .replace(Regex("[^a-z0-9_-]+"), "-")
            .trim('-')
            .take(32)
            .trim('-')
            .ifEmpty { "p" }) + "-" + suffix

    fun newFolder(
        cli: String,
        info: MachineInfo,
        now: LocalDateTime = LocalDateTime.now(),
    ): String =
        (info.newDir?.takeIf { it.isNotBlank() } ?: error("Choose a folder on this computer"))
            .trimEnd('/', '\\') + "/$cli-" + now.format(DateTimeFormatter.ofPattern("MMdd-HHmm"))

    /** This is a hint only. The computer performs the authoritative path/access check. */
    fun inside(folder: String, info: MachineInfo): Boolean {
        fun normal(path: String): String {
            val p = path.replace('\\', '/').trimEnd('/')
            val home = info.home?.replace('\\', '/')?.trimEnd('/')
            return if (!home.isNullOrBlank() && (p == home || p.startsWith("$home/")))
                "~" + p.removePrefix(home)
            else p
        }
        val path = normal(folder)
        if (path.split('/').any { it == ".." || it == "." } || path.any { it.isISOControl() })
            return false
        return info.dirs.any { root ->
            val r = normal(root)
            path == r || path.startsWith("$r/")
        }
    }

    fun allowedFiles(files: List<CreationFile>): Boolean =
        files.map { it.name }.distinct().size == files.size &&
            files.all {
                it.name.isNotBlank() &&
                    it.name !in setOf(".", "..") &&
                    it.name.none { c -> c == '/' || c == '\\' || c.isISOControl() }
            }
}

data class CreationState(
    val draft: CreationDraft = CreationDraft(),
    val loaded: Boolean = false,
    val busy: Boolean = false,
    val phase: String = "",
    val error: String? = null,
) {
    val frozen
        get() = draft.requestId.isNotEmpty()

    val unknownSpawn
        get() = draft.spawnAttempted && draft.agent == null
}

/** Owns the create → membership → first task sequence, independently of the form's lifetime. */
class CreationController(
    private val hub: Hub,
    private val store: CreationStore,
    private val key: String,
    private val scope: CoroutineScope,
    private val projectMode: Boolean,
    private val project: String? = null,
    private val readFile: suspend (CreationFile) -> ByteArray,
) {
    private val mutex = Mutex()
    private val submission = Mutex()
    private val mutable = MutableStateFlow(CreationState(draft = CreationDraft(project = project)))
    val state: StateFlow<CreationState> = mutable.asStateFlow()

    suspend fun load() = mutex.withLock {
        if (mutable.value.loaded) return@withLock
        try {
            mutable.value =
                CreationState(
                    store.creation(key) ?: CreationDraft(project = project),
                    loaded = true,
                )
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            mutable.update { it.copy(error = e.message ?: "Could not read the draft") }
        }
    }

    fun edit(change: (CreationDraft) -> CreationDraft) {
        if (!mutable.value.loaded || mutable.value.frozen || mutable.value.busy) return
        mutable.update { it.copy(draft = change(it.draft), error = null) }
        scope.launch {
            mutex.withLock {
                try {
                    store.saveCreation(key, mutable.value.draft)
                } catch (e: CancellationException) {
                    throw e
                } catch (e: Exception) {
                    mutable.update { it.copy(error = "Could not save the draft") }
                }
            }
        }
    }

    /** Re-authorize only unfinished documents before a first task has been sent. */
    suspend fun repick(files: List<CreationFile>) = mutex.withLock {
        val d = mutable.value.draft
        check(!mutable.value.busy && !d.messageAttempted && !d.done) {
            "This request is already being sent"
        }
        require(
            CreationRules.allowedFiles(files) &&
                files.all { f -> d.files.any { it.name == f.name && !it.uploaded } }
        ) {
            "Pick the unfinished files using the same names"
        }
        val next =
            d.copy(files = d.files.map { old -> files.firstOrNull { it.name == old.name } ?: old })
        store.saveCreation(key, next)
        mutable.update { it.copy(draft = next, error = null) }
    }

    private suspend fun save(draft: CreationDraft) {
        // Keep confirmed results in memory even if the durable write fails; do not do the next side
        // effect.
        mutable.update { it.copy(draft = draft) }
        store.saveCreation(key, draft)
    }

    suspend fun clear() = mutex.withLock {
        if (mutable.value.busy) return@withLock
        val before = mutable.value.draft
        try {
            val empty = CreationDraft(project = project, machine = before.machine, cli = before.cli)
            store.saveCreation(key, empty)
            mutable.update { it.copy(draft = empty, error = null, phase = "") }
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            mutable.update { it.copy(draft = before, error = "Could not clear the saved draft") }
        }
    }

    suspend fun run(info: MachineInfo? = null, machine: Machine? = null) {
        // Draft persistence may hold mutex when the person taps Submit. Wait for that write,
        // but keep a separate admission guard so a second tap cannot queue a duplicate request.
        if (!submission.tryLock()) return
        var draftLocked = false
        try {
            if (!mutable.value.loaded || mutable.value.busy || mutable.value.draft.done) return
            mutable.update { it.copy(busy = true, error = null) }
            mutex.lock()
            draftLocked = true
            var d = mutable.value.draft
            if (!mutable.value.frozen) {
                require(CreationRules.allowedFiles(d.files)) {
                    "Use different plain file names for the files"
                }
                if (projectMode)
                    require(
                        d.title.trim().isNotBlank() &&
                            d.title.trim().codePointCount(0, d.title.trim().length) <= 80 &&
                            d.title.none { it == '\n' || it == '\r' }
                    ) {
                        "Use a project name of 1–80 characters"
                    }
                else {
                    require(machine?.id == d.machine && machine.online && machine.canSpawn) {
                        "Choose an online computer that can start sessions"
                    }
                    require(info != null) { "Refresh this computer before starting" }
                    require(d.body.isNotBlank() || d.files.isNotEmpty()) {
                        "Write the first message or add a file"
                    }
                    require(
                        info.ais.any {
                            it.cli == d.cli && it.state !in setOf("missing", "signed_out")
                        }
                    ) {
                        "Install and sign in to this AI on the computer first"
                    }
                    val folder = d.folder.trim().ifEmpty { CreationRules.newFolder(d.cli, info) }
                    require(CreationRules.inside(folder, info)) {
                        "Choose a folder allowed by this computer"
                    }
                    d =
                        d.copy(
                            folder = folder,
                            access = if (info.maxAccess == "readonly") "readonly" else "workspace",
                            title = CreationRules.title(d.body),
                        )
                }
                d =
                    d.copy(
                        title = d.title.trim(),
                        body = d.body.trim(),
                        requestId = UUID.randomUUID().toString(),
                        address = if (projectMode) CreationRules.address(d.title) else "",
                    )
                save(d)
            }
            // Persist uploaded IDs / completion individually, and keep only one document in memory
            // at a time.
            if (projectMode) {
                mutable.update { it.copy(phase = "project") }
                if (!d.projectMade) {
                    val made =
                        try {
                            hub.createProject(d.address, d.title, d.body)
                        } catch (e: HubException) {
                            if (e.status != 409 || e.failure.error != "conflict") throw e
                            hub.project(d.address).also {
                                require(it.title == d.title && it.goal == d.body) {
                                    "This project address is already taken"
                                }
                            }
                        }
                    d = d.copy(projectMade = true, project = made.name)
                    save(d)
                }
            } else if (d.agent == null) {
                check(!d.spawnAttempted) {
                    "The computer may already have created the conversation. Refresh the list and open it; do not start another copy."
                }
                d = d.copy(spawnAttempted = true)
                save(d)
                mutable.update { it.copy(phase = "starting") }
                val result =
                    try {
                        hub.spawn(d.machine, SpawnRequest(d.cli, d.folder, d.title, d.access))
                    } catch (e: HubException) {
                        if (e.status in setOf(400, 403, 404, 422)) {
                            d = d.copy(spawnAttempted = false)
                            save(d)
                        }
                        throw e
                    }
                if (result.denied || result.error != null) {
                    d = d.copy(spawnAttempted = false)
                    save(d)
                    error(result.error ?: "This computer refused the request")
                }
                d =
                    d.copy(
                        agent =
                            result.agent?.takeIf { it.isNotBlank() }
                                ?: error("The computer did not confirm the new conversation")
                    )
                save(d)
            }
            d.files.indices.forEach { i ->
                val file = d.files[i]
                if (!file.uploaded) {
                    mutable.update { it.copy(phase = "files:${i + 1}/${d.files.size}") }
                    val bytes = readFile(file)
                    require(bytes.size <= (if (projectMode) 20 else 50) * 1024 * 1024) {
                        "This file is too large"
                    }
                    val uploaded =
                        if (projectMode) {
                            hub.uploadProjectFile(
                                requireNotNull(d.project),
                                file.name,
                                file.contentType,
                                bytes,
                            )
                            file.copy(uploaded = true)
                        } else
                            file.copy(
                                fileId = hub.upload(file.name, file.contentType, bytes).id,
                                uploaded = true,
                            )
                    d = d.copy(files = d.files.toMutableList().also { it[i] = uploaded })
                    save(d)
                }
            }
            if (!projectMode) {
                val agent = requireNotNull(d.agent)
                if (d.project != null) {
                    mutable.update { it.copy(phase = "joining") }
                    val joined = hub.setProjectMember(requireNotNull(d.project), agent)
                    if (joined.members.none { it.role == "coordinator" })
                        hub.setProjectMember(requireNotNull(d.project), agent, "coordinator")
                }
                mutable.update { it.copy(phase = "sending") }
                d = d.copy(messageAttempted = true)
                save(d)
                hub.send(
                    SendRequest(
                        agent,
                        d.body,
                        project = d.project,
                        attachments = d.files.mapNotNull { it.fileId },
                        idempotencyKey = d.requestId,
                    )
                )
            }
            save(d.copy(done = true))
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            mutable.update {
                it.copy(
                    error =
                        e.message ?: "Could not finish. Confirmed results and your draft are saved."
                )
            }
        } finally {
            mutable.update { it.copy(busy = false) }
            if (draftLocked) mutex.unlock()
            submission.unlock()
        }
    }
}
