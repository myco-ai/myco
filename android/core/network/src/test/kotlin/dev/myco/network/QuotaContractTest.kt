package dev.myco.network

import dev.myco.model.*
import kotlinx.coroutines.runBlocking
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import org.junit.Assert.*
import org.junit.Test

class QuotaContractTest {
    @Test
    fun overviewRetainsSharedNumbersAndLocalAuthenticationFailures() = runBlocking {
        MockWebServer().use { server ->
            server.enqueue(
                MockResponse()
                    .setBody(
                        """{"agents":[{"agent":{"id":"a","name":"agent","runtime":{"quota":{"provider":"codex","status":"auth_required","at":"2026-12-04T12:00:00Z","shared":true,"shared_at":"2026-12-04T13:00:00Z","windows":[{"name":"primary","used":0.75,"status":"allowed"},{"name":"secondary"}]}}},"state":"idle"}]}"""
                    )
            )
            val hub = HubClient(server.url("/").toString(), "fixture-only")
            val quota = hub.overview().agents.single().agent.runtime!!.quota!!
            assertTrue(quota.shared)
            assertEquals("auth_required", quota.status)
            assertNull(quota.windows.last().used)
            assertEquals("2026-12-04T12:00:00Z", quota.at)
            assertEquals(.75, quota.windows.first().used!!, 0.0)
            assertEquals("/v1/overview?recent=0", server.takeRequest().path)
        }
    }
}
