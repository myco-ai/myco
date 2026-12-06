package dev.myco.model

import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable

@Serializable
data class Machine(
    val id: String,
    val name: String,
    val online: Boolean = false,
    @SerialName("can_spawn") val canSpawn: Boolean = false,
    @SerialName("myco_version") val version: String = "",
)

@Serializable
data class MachineAI(
    val cli: String,
    val name: String = "",
    val state: String = "unknown",
    val install: String? = null,
    val login: String? = null,
)

@Serializable
data class MachineInfo(
    val dirs: List<String> = emptyList(),
    @SerialName("new_dir") val newDir: String? = null,
    @SerialName("max_access") val maxAccess: String? = null,
    val home: String? = null,
    val ais: List<MachineAI> = emptyList(),
)

@Serializable
data class SpawnRequest(
    val cli: String,
    val dir: String = "",
    @SerialName("display_name") val displayName: String? = null,
    val access: String? = null,
)

@Serializable
data class SpawnResult(
    val agent: String? = null,
    val denied: Boolean = false,
    val error: String? = null,
    val info: MachineInfo? = null,
    val reply: String? = null,
)

/** Only references to documents picked by the person; never Hub-provided URIs. */
@Serializable
data class CreationFile(
    val uri: String,
    val name: String,
    val contentType: String,
    val fileId: String? = null,
    val uploaded: Boolean = false,
)

/** Frozen intent and confirmed results, encrypted atomically before each side effect. */
@Serializable
data class CreationDraft(
    val title: String = "",
    val body: String = "",
    val machine: String = "",
    val cli: String = "claude",
    val folder: String = "",
    val access: String = "workspace",
    val project: String? = null,
    val address: String = "",
    val requestId: String = "",
    val agent: String? = null,
    val spawnAttempted: Boolean = false,
    val messageAttempted: Boolean = false,
    val projectMade: Boolean = false,
    val done: Boolean = false,
    val files: List<CreationFile> = emptyList(),
)

interface CreationStore {
    suspend fun creation(key: String): CreationDraft?

    suspend fun saveCreation(key: String, draft: CreationDraft)
}
