package dev.myco.network

import kotlinx.coroutines.test.runTest
import kotlinx.serialization.json.*
import okhttp3.mockwebserver.*
import org.junit.Assert.*
import org.junit.Test

class ReadLaterTest {
    @Test
    fun findsTheLinkInSharedText() {
        assertEquals("https://example.com/a?b=1", ReadLater.findUrl("Look at this https://example.com/a?b=1, great"))
        assertEquals("https://mp.weixin.qq.com/s/abc", ReadLater.findUrl("【标题】 https://mp.weixin.qq.com/s/abc。"))
        assertEquals("example.com/x", ReadLater.findUrl("example.com/x"))
        assertNull(ReadLater.findUrl("no link here"))
        assertNull(ReadLater.findUrl("a@b.com"))
    }

    @Test
    fun sharedTextBecomesTitleAndNote() {
        val s = ReadLater.fromShare("The case for slow reading https://example.com/slow", "The case for slow reading")!!
        assertEquals("https://example.com/slow", s.url)
        assertEquals("The case for slow reading", s.title)
        assertEquals("", s.note)
        val t = ReadLater.fromShare("https://example.com/x", null)!!
        assertEquals("", t.title)
        assertNull(ReadLater.fromShare("nothing to save", "nor here"))
    }

    @Test
    fun savesThroughTheHubContract() = runTest {
        MockWebServer().use { server ->
            server.enqueue(
                MockResponse()
                    .setResponseCode(201)
                    .setBody(
                        """{"page":{"id":"pg_1","name":"Read later"},"page_created":true,"id":"rl-0caaf24ab1","collection":"articles","result":"saved","handed_to":"helper"}"""
                    )
            )
            val hub = HubClient(server.url("/w/team").toString(), "test-device")
            val saved = ReadLater.save(hub, ReadLater.Shared("https://example.com", "Example", ""))
            assertEquals("pg_1", saved.page)
            assertEquals("rl-0caaf24ab1", saved.id)
            assertEquals("saved", saved.result)
            assertTrue(saved.pageCreated)
            assertEquals("helper", saved.handedTo)
            val request = server.takeRequest()
            assertEquals("/w/team/v1/read-later", request.path)
            assertEquals("POST", request.method)
            val body = Json.parseToJsonElement(request.body.readUtf8()).jsonObject
            assertEquals("https://example.com", body["url"]!!.jsonPrimitive.content)
            assertEquals("share", body["source"]!!.jsonPrimitive.content)
            assertEquals("Example", body["title"]!!.jsonPrimitive.content)
            assertNull(body["note"])
        }
    }
}
