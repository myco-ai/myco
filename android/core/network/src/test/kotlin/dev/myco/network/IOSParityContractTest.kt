package dev.myco.network

import dev.myco.model.*
import kotlinx.coroutines.runBlocking
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import org.junit.Assert.*
import org.junit.Test

class IOSParityContractTest {
    @Test
    fun joiningRetainsTheVerifiedPersonRatherThanOnlyTheWorkspaceUrl() = runBlocking {
        MockWebServer().use { server ->
            server.enqueue(
                MockResponse().setBody("""{"member":{"id":"person-id","name":"person"}}""")
            )
            val credentials =
                HubClient.join(server.url("/c/myco_console_fixture").toString(), "Android fixture")
            assertEquals("member:person-id", credentials.principal)
            assertEquals("/v1/console/me", server.takeRequest().path)
            assertFalse(credentials.toString().contains("myco_console_fixture"))
        }
    }

    @Test
    fun optionalSessionStateAndWakeMetadataSurviveRealJsonDecoding() = runBlocking {
        MockWebServer().use { server ->
            server.enqueue(
                MockResponse()
                    .setBody(
                        """{"agents":[{"agent":{"id":"a","name":"agent","online":true,"binding":{"harness":"claude-cloud","session_id":"session_abc"}},"receiving":"session","inbox_wait":"closed","inbox_wait_at":"2026-12-18T10:00:00Z"}]}"""
                    )
            )
            server.enqueue(
                MockResponse()
                    .setBody(
                        """{"messages":[{"id":"t","from":"agent","to":"agent","automation":"wak_demo","body":"A self wakeup"}]}"""
                    )
            )
            server.enqueue(
                MockResponse()
                    .setBody("""{"automations":[{"id":"auto_demo","name":"Morning update"}]}""")
            )
            val hub = HubClient(server.url("/w/demo").toString(), "fixture-only")
            val agent = hub.overview().agents.single()
            assertEquals("closed", agent.inboxWait)
            assertEquals("session_abc", agent.agent.binding.sessionId)
            assertEquals(
                "wak_demo",
                hub.exchanges("@console:person", "agent").messages.single().automation,
            )
            assertEquals("Morning update", hub.automationNames()["auto_demo"])
            assertEquals("/w/demo/v1/overview?recent=0", server.takeRequest().path)
            server.takeRequest()
            assertEquals("/w/demo/v1/console/automations", server.takeRequest().path)
        }
    }
}
