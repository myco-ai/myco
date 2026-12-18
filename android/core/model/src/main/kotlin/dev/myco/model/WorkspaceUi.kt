package dev.myco.model

import kotlinx.serialization.Serializable

/** Device-local choices, isolated by workspace/account identity; never shared page data. */
@Serializable
data class WorkspaceUi(
    val pinned: List<String> = emptyList(),
    val tint: Int? = null,
    val mark: String = "",
    val photo: String? = null,
)

interface WorkspaceUiStore {
    suspend fun workspaceUi(workspace: String): WorkspaceUi

    suspend fun updateWorkspaceUi(
        workspace: String,
        change: (WorkspaceUi) -> WorkspaceUi,
    ): WorkspaceUi
}
