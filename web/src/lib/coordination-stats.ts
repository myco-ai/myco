import type { QuotaWindow } from '@/api'

// Read-only Hub contracts; see docs/coordination-statistics.md for the formulas.
export type TimingSummary = { samples: number; median_seconds: number | null; p90_seconds: number | null }
export type AgentTaskStats = {
  name: string; tasks: number; done: number; failed: number; stopped: number
  success_rate: number | null; redone: number; redone_share: number | null
  receipt_to_reply: TimingSummary; queue_wait: TimingSummary; common_task_types: string[]
}
export type AgentStatsList = {
  version: 1; since: string; until: string; scope: 'all' | 'participant_messages'; agents: AgentTaskStats[]
}
export type AgentPick = {
  name: string; score: number; available: boolean; online: boolean; queued: number; in_progress: number
  runner_slots_free: number | null; quota: 'unknown' | 'available' | 'blocked'; reason: string; stats: AgentTaskStats
  /** the agent's access and model, and whether they meet the `access` and
   *  `model` asked for (hubs from v0.25.15; true when none was asked) */
  access?: string; model?: string; access_fit?: boolean; model_fit?: boolean
}
export type AgentPickList = {
  version: 1; generated_at: string; scope: 'all' | 'participant_messages'; candidates: AgentPick[]
}
export type CoordinatorStats = {
  version: 1; name: string; since: string; until: string; scope: 'all' | 'participant_messages'
  person_tasks: number; receipt_to_reply: TimingSummary; delegated_tasks: number; queue_samples: number
  delegated_queued_share: number | null; reassigned: number; withdrawn: number; person_followups: number
  reassignment_method: string
  /** person threads finished without delegating vs delegated, and the owner's
   *  unlocks of the coordinator limits (hubs from v0.25.26; absent before) */
  self_completed?: number; delegated_threads?: number; self_share?: number | null
  unlocks?: number; unlocked_seconds?: number
}

// GET /v1/roster (Hubs from v0.25.15); see docs/api.md "Roster".
export type RosterQuota = {
  availability: 'available' | 'blocked' | 'unknown' | 'not_applicable'; visible: boolean
  at?: string; age_seconds?: number; status?: string; plan?: string; remaining?: number
  windows?: QuotaWindow[]; pool?: string
}
export type RosterMember = {
  name: string; display_name?: string; kind: 'agent' | 'human' | 'shell' | 'machine'
  role?: string; note?: string; group?: string; description?: string; capabilities?: string[]; labels?: string[]
  machine_id?: string; machine?: string; environment?: string
  cli?: string; model?: string; effort?: string; access?: string; max_access?: string
  state: string; online: boolean; away?: string
  queued: number; in_progress: number; held: number; stale: number; open_tasks: number
  quota: RosterQuota
}
export type QuotaPool = {
  id: string; provider?: string; plan?: string; members: string[]
  availability: RosterQuota['availability']; at?: string; age_seconds?: number; remaining?: number
  windows?: QuotaWindow[]
}
export type Roster = { version: 1; generated_at: string; project?: string; members: RosterMember[]; pools: QuotaPool[] }
