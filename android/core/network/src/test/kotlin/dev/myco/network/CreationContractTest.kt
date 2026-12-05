package dev.myco.network

import dev.myco.model.*
import kotlinx.coroutines.runBlocking
import kotlinx.serialization.json.*
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import org.junit.Assert.*
import org.junit.Test

class CreationContractTest {
    @Test
    fun computerInfoUsesSnakeCaseAndKeepsTheWorkspacePrefix() = runBlocking {
        MockWebServer().use { server ->
            server.enqueue(
                MockResponse()
                    .setBody(
                        """{"machines":[{"id":"m","name":"Studio","online":true,"can_spawn":true,"myco_version":"v0.24.10"}]}"""
                    )
            )
            server.enqueue(
                MockResponse()
                    .setBody(
                        """{"info":{"dirs":["~/code"],"new_dir":"~/code/new","max_access":"readonly","home":"/Users/me","ais":[{"cli":"codex","name":"Codex","state":"ready"}]}}"""
                    )
            )
            val hub = HubClient(server.url("/w/team").toString(), "fixture-only")
            assertTrue(hub.machines().single().canSpawn)
            val info = hub.spawn("m", SpawnRequest("info")).info!!
            assertEquals("~/code/new", info.newDir)
            assertEquals("readonly", info.maxAccess)
            assertEquals("/w/team/v1/machines", server.takeRequest().path)
            val request = server.takeRequest()
            assertEquals("/w/team/v1/machines/m/spawn", request.path)
            assertEquals(
                "info",
                HubJson.parseToJsonElement(request.body.readUtf8())
                    .jsonObject["cli"]!!
                    .jsonPrimitive
                    .content,
            )
        }
    }

    @Test
    fun firstTaskCarriesAStableKeyAndMembershipAndFilesUseTheirOwnEndpoints() = runBlocking {
        MockWebServer().use { server ->
            server.enqueue(
                MockResponse().setBody("""{"name":"demo","title":"Demo","goal":"Ship"}""")
            )
            server.enqueue(
                MockResponse()
                    .setBody("""{"name":"demo","members":[{"name":"agent","role":"member"}]}""")
            )
            server.enqueue(MockResponse().setBody("{}"))
            server.enqueue(
                MockResponse()
                    .setBody("""{"message":{"id":"task","from":"@console:person","to":"agent"}}""")
            )
            val hub = HubClient(server.url("/w/team").toString(), "fixture-only")
            assertEquals("Demo", hub.createProject("demo", "Demo", "Ship").title)
            hub.setProjectMember("demo", "agent")
            hub.uploadProjectFile("demo", "需求.txt", "text/plain", "bytes".toByteArray())
            hub.send(SendRequest("agent", "First", project = "demo", idempotencyKey = "stable-key"))
            assertEquals("/w/team/v1/projects", server.takeRequest().path)
            val join = server.takeRequest()
            assertEquals("PUT", join.method)
            assertEquals("/w/team/v1/projects/demo/members/agent", join.path)
            assertEquals("{}", join.body.readUtf8())
            val file = server.takeRequest()
            assertTrue(file.path!!.startsWith("/w/team/v1/projects/demo/files/"))
            assertEquals("bytes", file.body.readUtf8())
            val send = server.takeRequest()
            val body = HubJson.parseToJsonElement(send.body.readUtf8()).jsonObject
            assertEquals("stable-key", body["idempotency_key"]!!.jsonPrimitive.content)
            assertEquals("demo", body["project"]!!.jsonPrimitive.content)
        }
    }

    @Test
    fun spawnDenialsRetainTheHubErrorAndDoNotRetryThePost() = runBlocking {
        MockWebServer().use { server ->
            server.enqueue(
                MockResponse()
                    .setResponseCode(403)
                    .setBody(
                        """{"error":"permission_denied","message":"Not your computer","retryable":false}"""
                    )
            )
            try {
                HubClient(server.url("/").toString(), "fixture-only")
                    .spawn("m", SpawnRequest("codex", "~/code"))
                fail("must refuse")
            } catch (e: HubException) {
                assertEquals(403, e.status)
                assertEquals("permission_denied", e.failure.error)
            }
            assertEquals(1, server.requestCount)
        }
    }
}
