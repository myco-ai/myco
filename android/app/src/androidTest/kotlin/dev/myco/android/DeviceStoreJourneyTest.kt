package dev.myco.android

import androidx.test.platform.app.InstrumentationRegistry
import dev.myco.model.WorkspaceUi
import dev.myco.storage.DeviceStore
import java.util.UUID
import kotlinx.coroutines.*
import org.junit.Assert.*
import org.junit.Rule
import org.junit.Test

class DeviceStoreJourneyTest {
    @get:Rule val firstFailure = NativeJourneyFailure()

    @Test
    fun separateStoreInstancesPreserveConcurrentUpdatesWhileAnotherInstanceReads() = runBlocking {
        val context = InstrumentationRegistry.getInstrumentation().targetContext
        val id = "storage" + UUID.randomUUID().toString().replace("-", "")
        val stores = List(6) { DeviceStore(context) }
        try {
            stores.first().updateWorkspaceUi(id) { WorkspaceUi() }
            coroutineScope {
                val reader =
                    launch(Dispatchers.Default) {
                        while (isActive) {
                            DeviceStore(context).workspaceUi(id)
                            yield()
                        }
                    }
                try {
                    (0 until 30)
                        .map { n ->
                            launch(Dispatchers.Default) {
                                stores[n % stores.size].updateWorkspaceUi(id) {
                                    it.copy(pinned = it.pinned + "chat-$n")
                                }
                            }
                        }
                        .joinAll()
                } finally {
                    reader.cancelAndJoin()
                }
            }
            val saved = DeviceStore(context).workspaceUi(id)
            assertEquals((0 until 30).map { "chat-$it" }.toSet(), saved.pinned.toSet())
            assertEquals(30, saved.pinned.size)
        } finally {
            withContext(NonCancellable) { stores.first().remove(id) }
        }
    }
}
