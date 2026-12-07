package dev.myco.network

import kotlinx.serialization.json.*

/**
 * Save to read later (稍后读): a link shared from any app goes to the
 * person's read-later page (hubs from v0.24.19, POST /v1/read-later). The hub
 * makes the page the first time, dedups the link (internal/readlater) and
 * hands it to the page's agent.
 */
object ReadLater {
    private val linkInText = Regex("""(?i)\bhttps?://[^\s<>"'“”‘’（）【】]+""")
    private val bareHost = Regex("""(?i)^[^\s/@]+\.[a-z]{2,}(/\S*)?$""")
    private val trailing = Regex("""[.,;:!?。，；：！？)\]}》」]+$""")

    /** The first web link in shared text ("Look at this https://…, great"). */
    fun findUrl(text: String): String? {
        linkInText.find(text)?.let { return it.value.replace(trailing, "") }
        val t = text.trim()
        return if (bareHost.matches(t)) t else null
    }

    /** What was shared: the link, and the rest as a note (the share sheet's subject as its title). */
    data class Shared(val url: String, val title: String, val note: String)

    fun fromShare(text: String?, subject: String?): Shared? {
        val body = text.orEmpty()
        val url = findUrl(body) ?: findUrl(subject.orEmpty()) ?: return null
        val note = body.replaceFirst(url, "").trim()
        val title = subject.orEmpty().trim().takeIf { it.isNotEmpty() && !it.contains(url) }
            ?: note.lineSequence().firstOrNull()?.trim()?.takeIf { it.length in 1..200 }
            ?: ""
        return Shared(url, title, if (note == title) "" else note)
    }

    /** What saving did. */
    data class Saved(val page: String, val pageName: String, val id: String, val result: String, val pageCreated: Boolean, val handedTo: String)

    suspend fun save(hub: HubClient, shared: Shared, source: String = "share"): Saved {
        val body = buildJsonObject {
            put("url", shared.url)
            if (shared.title.isNotEmpty()) put("title", shared.title)
            if (shared.note.isNotEmpty()) put("note", shared.note)
            put("source", source)
        }
        val out = hub.request("POST", listOf("v1", "read-later"), body = body).jsonObject
        val page = out["page"]?.jsonObject
        fun JsonObject?.text(key: String) = this?.get(key)?.jsonPrimitive?.contentOrNull.orEmpty()
        return Saved(
            page = page.text("id"),
            pageName = page.text("name"),
            id = out.text("id"),
            result = out.text("result"),
            pageCreated = out["page_created"]?.jsonPrimitive?.booleanOrNull == true,
            handedTo = out.text("handed_to"),
        )
    }
}
