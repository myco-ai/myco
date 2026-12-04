package dev.myco.model

import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable

@Serializable
data class Quota(
    val provider: String? = null,
    val plan: String? = null,
    val status: String? = null,
    val at: String? = null,
    @SerialName("checked_at") val checkedAt: String? = null,
    @SerialName("profile_ref") val profileRef: String? = null,
    val shared: Boolean = false,
    @SerialName("shared_at") val sharedAt: String? = null,
    val windows: List<QuotaWindow> = emptyList(),
)

@Serializable
data class QuotaWindow(
    val name: String = "",
    val label: String? = null,
    @SerialName("duration_sec") val durationSec: Long? = null,
    val used: Double? = null,
    @SerialName("resets_at") val resetsAt: String? = null,
    val status: String? = null,
)
