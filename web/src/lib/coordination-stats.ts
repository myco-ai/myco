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
  /** hubs from v0.25.26: its CLI, projects, and whether it works for
   *  another project (only with include_external) */
  cli?: string; projects?: string[]; external?: boolean
  /** who serves its model: "anthropic", "openai" or a third party's host name
   *  ("claude → api.deepseek.com" in provider_label); hubs from v0.25.26 */
  provider?: string; third_party?: boolean; provider_label?: string
  /** `model` was asked and its provider is known not to have it */
  model_unavailable?: boolean; available_models?: string[]
  /** a blocked quota: when it resets (the latest blocking window) */
  quota_recovers_at?: string; quota_recovers_in_seconds?: number
}
/** a suggested command with its arguments filled in (hubs from v0.25.26) */
export type NextStep = { kind: 'send' | 'force' | 'add' | 'fork' | 'invite'; command: string; note?: string }
export type AgentPickList = {
  version: 1; generated_at: string; scope: 'all' | 'participant_messages'; candidates: AgentPick[]
  /** how to add someone when nobody is available */
  next_steps?: NextStep[]
}
/** why the Hub held back a project coordinator's task: the `dispatch` of an
 *  error wrong_project, overloaded or target_unavailable (hubs from v0.25.26) */
export type DispatchCheck = {
  check: 'wrong_project' | 'overloaded' | 'target_unavailable'; target: string; project: string
  target_projects?: string[]; reasons: string[]
  candidates: { name: string; queued: number; in_progress: number; quota: 'unknown' | 'available' | 'blocked'
    quota_age_seconds?: number; model?: string; cli?: string; skills?: string[] }[]
  next_steps?: NextStep[]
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
  /** tasks sent with --force past a dispatch check (hubs from v0.25.26) */
  forced?: number; forced_by_check?: Record<string, number>
}

// GET /v1/roster (Hubs from v0.25.15); see docs/api.md "Roster".
export type RosterQuota = {
  availability: 'available' | 'blocked' | 'unknown' | 'not_applicable'; visible: boolean
  at?: string; age_seconds?: number; status?: string; plan?: string; remaining?: number
  windows?: QuotaWindow[]; pool?: string
  /** a blocked quota: when it resets (hubs from v0.25.26) */
  recovers_at?: string
}
export type RosterMember = {
  name: string; display_name?: string; kind: 'agent' | 'human' | 'shell' | 'machine'
  role?: string; note?: string; group?: string; description?: string; capabilities?: string[]; labels?: string[]
  /** hubs from v0.25.26: projects it is in (visible to you), the one it
   *  works for, and whether that is not the project read for */
  projects?: string[]; home_project?: string; external?: boolean
  machine_id?: string; machine?: string; environment?: string
  cli?: string; model?: string; effort?: string; access?: string; max_access?: string
  /** who serves its model: "anthropic", "openai" or a third party's host name;
   *  third parties are flagged and list their models (hubs from v0.25.26) */
  provider?: string; third_party?: boolean; provider_label?: string; models?: string[]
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
