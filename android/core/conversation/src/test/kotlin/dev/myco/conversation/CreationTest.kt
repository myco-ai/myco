package dev.myco.conversation

import dev.myco.model.*
import java.io.IOException
import java.time.LocalDateTime
import kotlinx.coroutines.*
import kotlinx.coroutines.test.*
import org.junit.Assert.*
import org.junit.Test

@OptIn(kotlinx.coroutines.ExperimentalCoroutinesApi::class)
class CreationTest {
    private class Store : CreationStore {
        var value: CreationDraft? = null
        var fail = false
        var saveGate: CompletableDeferred<Unit>? = null

        override suspend fun creation(key: String) = value

        override suspend fun saveCreation(key: String, draft: CreationDraft) {
            saveGate?.await()
            if (fail) throw IOException("Disk full")
            value = draft
        }
    }

    private class Server : Hub {
        val effects = mutableListOf<String>()
        var sent: SendRequest? = null
        var spawns = 0
        var loseSpawn = false
        var loseSend = false
        var failJoin = false
        var uploadFail = false
        var created: Project? = null
        var loseProject = false

        override suspend fun spawn(machine: String, request: SpawnRequest): SpawnResult {
            effects += "spawn:${request.access}:${request.dir}"
            spawns++
            if (loseSpawn) throw IOException("Lost spawn response")
            return SpawnResult(agent = "new")
        }

        override suspend fun setProjectMember(
            project: String,
            agent: String,
            role: String?,
        ): Project {
            effects += "join:${role ?: "member"}"
            if (failJoin) throw IOException("Join failed")
            return Project(project, members = listOf(ProjectMember(agent, role ?: "member")))
        }

        override suspend fun send(request: SendRequest): Message {
            effects += "send"
            sent = request
            if (loseSend) throw IOException("Lost send response")
            return Message("task", "@console:person", request.to, body = request.body)
        }

        override suspend fun createProject(name: String, title: String, goal: String): Project {
            effects += "project:$name"
            if (created != null) throw HubException(409, HubFailure(error = "conflict"))
            val p = Project(name, title, goal)
            created = p
            if (loseProject) throw IOException("Lost project response")
            return p
        }

        override suspend fun project(name: String) = requireNotNull(created)

        override suspend fun uploadProjectFile(
            project: String,
            name: String,
            contentType: String,
            data: ByteArray,
        ) {
            effects += "file:$name"
            if (uploadFail && name == "b.txt") throw IOException("Upload failed")
        }

        override suspend fun whoami() = Whoami()

        override suspend fun overview() = Overview()

        override suspend fun projects() = listOfNotNull(created)

        override suspend fun recent(query: String) = emptyList<Recent>()

        override suspend fun exchanges(a: String, b: String, before: Long?) = MessagePage()

        override suspend fun steer(id: String, body: String, attachments: List<String>) {}

        override suspend fun stop(id: String) {}

        override suspend fun trace(id: String, after: Int) = Trace()

        override suspend fun upload(name: String, contentType: String, data: ByteArray) =
            HubFile("f", name)

        override suspend fun file(id: String) = byteArrayOf()

        override suspend fun hidden() = emptyList<String>()

        override suspend fun setHidden(hide: List<String>, show: List<String>) = emptyList<String>()
    }

    private val machine = Machine("mac", "My computer", true, true)
    private val info =
        MachineInfo(
            listOf("~/code"),
            "~/code/new",
            "readonly",
            "/Users/me",
            listOf(MachineAI("claude", state = "ready")),
        )

    private fun controller(
        hub: Hub,
        store: Store,
        scope: CoroutineScope,
        projectMode: Boolean = false,
        project: String? = null,
    ) =
        CreationController(hub, store, "workspace:create", scope, projectMode, project) {
            "demo".toByteArray()
        }

    private suspend fun prepare(c: CreationController) {
        c.load()
        c.edit { it.copy(machine = "mac", body = "Build a demo", title = "Website") }
    }

    @Test
    fun submittingWhileTheDraftIsSavingWaitsAndDoesNotDuplicateTheRequest() = runTest {
        for (projectMode in listOf(false, true)) {
            val server = Server()
            val store = Store().apply { saveGate = CompletableDeferred() }
            val c = controller(server, store, this, projectMode)
            prepare(c)
            runCurrent()
            val first = launch { c.run(info, machine) }
            runCurrent()
            assertTrue(
                "Submitting must be visible while the draft save is pending",
                c.state.value.busy,
            )
            assertFalse("Submission must wait for the pending draft", first.isCompleted)
            val duplicate = launch { c.run(info, machine) }
            runCurrent()
            assertTrue("A second click must not queue another submission", duplicate.isCompleted)
            assertTrue(server.effects.isEmpty())
            store.saveGate!!.complete(Unit)
            advanceUntilIdle()
            assertTrue(c.state.value.draft.done)
            assertFalse(c.state.value.busy)
            if (projectMode) assertEquals(1, server.effects.count { it.startsWith("project:") })
            else {
                assertEquals(1, server.spawns)
                assertEquals(1, server.effects.count { it == "send" })
            }
        }
    }

    @Test
    fun cancellingASubmissionWaitingForTheDraftAllowsALaterSubmission() = runTest {
        val server = Server()
        val store = Store().apply { saveGate = CompletableDeferred() }
        val c = controller(server, store, this, true)
        prepare(c)
        runCurrent()
        val first = launch { c.run() }
        runCurrent()
        first.cancelAndJoin()
        assertFalse(c.state.value.busy)
        store.saveGate!!.complete(Unit)
        advanceUntilIdle()
        c.run()
        assertTrue(c.state.value.draft.done)
        assertEquals(1, server.effects.count { it.startsWith("project:") })
    }

    @Test
    fun repickingPreservesConfirmedFilesAndCannotReplaceThem() = runTest {
        val store =
            Store().apply {
                value =
                    CreationDraft(
                        requestId = "frozen",
                        files =
                            listOf(
                                CreationFile("content://a", "a.txt", "text/plain", uploaded = true),
                                CreationFile("content://b", "b.txt", "text/plain"),
                            ),
                    )
            }
        val c = controller(Server(), store, this, true)
        c.load()
        c.repick(listOf(CreationFile("content://new-b", "b.txt", "text/plain")))
        assertEquals("content://a", store.value!!.files.first().uri)
        assertEquals("content://new-b", store.value!!.files.last().uri)
        try {
            c.repick(listOf(CreationFile("content://new-a", "a.txt", "text/plain")))
            fail("Confirmed files are immutable")
        } catch (_: IllegalArgumentException) {}
    }

    @Test
    fun aFailedClearKeepsTheFrozenIntentAndCannotStartASecondCopy() = runTest {
        val server = Server().apply { loseSpawn = true }
        val store = Store()
        val c = controller(server, store, this)
        prepare(c)
        runCurrent()
        c.run(info, machine)
        store.fail = true
        c.clear()
        store.fail = false
        assertTrue(c.state.value.unknownSpawn)
        c.run(info, machine)
        assertEquals(1, server.spawns)
    }

    @Test
    fun titleAddressAndFolderRulesMatchThePhoneContract() {
        assertEquals("First useful line", CreationRules.title("\n First   useful line\nMore"))
        assertEquals("p-ab12", CreationRules.address("中文项目", "ab12"))
        assertEquals("website-redesign-ab12", CreationRules.address("Website redesign", "ab12"))
        assertEquals(
            "~/code/new/claude-1205-1030",
            CreationRules.newFolder("claude", info, LocalDateTime.of(2026, 12, 5, 10, 30)),
        )
        assertTrue(CreationRules.inside("/Users/me/code/demo", info))
        assertFalse(CreationRules.inside("~/code-other", info))
        assertFalse(CreationRules.inside("~/code/../private", info))
        assertFalse(CreationRules.inside("~/code/./demo", info))
        assertTrue(
            CreationRules.inside("C:\\Users\\me\\code\\demo", info.copy(home = "C:\\Users\\me"))
        )
    }

    @Test
    fun startsWithCappedAccessAndJoinsBeforeTheFirstTask() = runTest {
        val server = Server()
        val store = Store()
        val c = controller(server, store, this, project = "team")
        prepare(c)
        runCurrent()
        c.run(info, machine)
        assertTrue(c.state.value.draft.done)
        assertTrue(server.effects.first().startsWith("spawn:readonly:~/code/new/claude-"))
        assertEquals(listOf("join:member", "join:coordinator", "send"), server.effects.drop(1))
        assertEquals("team", server.sent!!.project)
        assertFalse(server.sent!!.idempotencyKey.isNullOrBlank())
    }

    @Test
    fun aLostSpawnResponseCannotCreateAnotherSessionEvenAfterReopening() = runTest {
        val server = Server().apply { loseSpawn = true }
        val store = Store()
        val c = controller(server, store, this)
        prepare(c)
        runCurrent()
        c.run(info, machine)
        val reopened = controller(server, store, this)
        reopened.load()
        reopened.run(info, machine)
        assertEquals(1, server.spawns)
        assertTrue(reopened.state.value.unknownSpawn)
        assertNull(server.sent)
    }

    @Test
    fun aFailedJoinResumesTheConfirmedSessionWithoutSpawningAgain() = runTest {
        val server = Server().apply { failJoin = true }
        val store = Store()
        val c = controller(server, store, this, project = "p")
        prepare(c)
        runCurrent()
        c.run(info, machine)
        assertNull(server.sent)
        server.failJoin = false
        val next = controller(server, store, this, project = "p")
        next.load()
        next.run()
        assertEquals(1, server.spawns)
        assertTrue(next.state.value.draft.done)
    }

    @Test
    fun aLostFirstTaskResponseReusesTheSameRequestAndDoesNotAllowEdits() = runTest {
        val server = Server().apply { loseSend = true }
        val store = Store()
        val c = controller(server, store, this)
        prepare(c)
        runCurrent()
        c.run(info, machine)
        val first = server.sent!!
        c.edit { it.copy(body = "Do something else") }
        runCurrent()
        server.loseSend = false
        val next = controller(server, store, this)
        next.load()
        next.run()
        assertEquals(first, server.sent)
        assertEquals(1, server.spawns)
    }

    @Test
    fun aFailedDurableWritePreventsEveryNetworkSideEffect() = runTest {
        val server = Server()
        val store = Store()
        val c = controller(server, store, this)
        prepare(c)
        runCurrent()
        store.fail = true
        c.run(info, machine)
        assertTrue(server.effects.isEmpty())
        assertFalse(c.state.value.draft.done)
    }

    @Test
    fun offlineMissingAiAndOutsideFoldersCannotStartAConversation() = runTest {
        for (bad in listOf("offline", "ai", "folder")) {
            val server = Server()
            val c = controller(server, Store(), this)
            prepare(c)
            if (bad == "folder") c.edit { it.copy(folder = "~/private") }
            runCurrent()
            c.run(
                if (bad == "ai") info.copy(ais = listOf(MachineAI("claude", state = "signed_out")))
                else info,
                if (bad == "offline") machine.copy(online = false) else machine,
            )
            assertTrue(server.effects.isEmpty())
            assertNotNull(c.state.value.error)
        }
    }

    @Test
    fun aLostProjectResponseUsesTheFrozenAddressAndRecoversItsFiles() = runTest {
        val server = Server().apply { loseProject = true }
        val store = Store()
        val c = controller(server, store, this, true)
        prepare(c)
        runCurrent()
        c.run()
        val address = store.value!!.address
        val next = controller(server, store, this, true)
        next.load()
        next.run()
        assertEquals(address, next.state.value.draft.project)
        assertTrue(next.state.value.draft.done)
        assertEquals(2, server.effects.count { it == "project:$address" })
    }

    @Test
    fun partialFileUploadsResumeOnlyTheUnfinishedFilesInTheSameProject() = runTest {
        val server = Server().apply { uploadFail = true }
        val store = Store()
        val c = controller(server, store, this, true)
        prepare(c)
        c.edit {
            it.copy(
                files =
                    listOf(
                        CreationFile("content://a", "a.txt", "text/plain"),
                        CreationFile("content://b", "b.txt", "text/plain"),
                    )
            )
        }
        runCurrent()
        c.run()
        assertTrue(c.state.value.draft.projectMade)
        assertFalse(c.state.value.draft.done)
        server.uploadFail = false
        val next = controller(server, store, this, true)
        next.load()
        next.run()
        assertEquals(1, server.effects.count { it.startsWith("project:") })
        assertEquals(1, server.effects.count { it == "file:a.txt" })
        assertEquals(2, server.effects.count { it == "file:b.txt" })
        assertTrue(next.state.value.draft.done)
    }
}
