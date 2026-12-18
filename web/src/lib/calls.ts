/** Owner-scoped Hub call contracts. Phone is reserved and has no provider yet. */
export interface AgentCall {
  id: string; agent: string; task_id: string; question_id?: string;
  event: "question" | "task_failed" | "task_update";
  reason: string; channel: "app_call" | "phone"; urgency: "normal" | "urgent";
  state: "requested" | "ringing" | "connected" | "rejected" | "timed_out" | "cancelled" | "failed" | "ended";
  detail?: string; quiet_until?: string; quiet_zone?: string; needs_approval: boolean;
  connected_at?: string; created_at: string; expires_at: string; updated_at: string;
}
/** Agent-authenticated lookup; outcome describes delivery, never approval. */
export interface CallStatus extends AgentCall { outcome: string; outcome_at: string; summary: string }
export interface CallGrant { channel: "app_call"; agent_id: string; agent: string; event: AgentCall["event"]; urgent: boolean; bypass_quiet: boolean }
export interface CallQuietEditor { agent: string; agent_id: string }
export interface CallPolicy { quiet_editors?: CallQuietEditor[]; version: number; enabled: boolean; daily_limit?: number; used_today?: number; zone: string; quiet_from: number; quiet_to: number; grants: CallGrant[] }

/** Agent-scoped quiet-hours DTOs intentionally exclude quota, consent and grants. */
export interface CallQuietPolicy { version: number; quiet_from: number; quiet_to: number; zone: string; can_edit: boolean }
export interface SetCallQuietHours { version: number; quiet_from: number; quiet_to: number }

/** An authenticated, connected device can read only this call's originating task. */
export interface CallConversation {
  call: AgentCall; agent_name: string; agent_display_name: string; agent_description?: string;
  task: import("@/api").Message; messages: import("@/api").Message[];
}
/** Stored as a closed consultation note; never dispatched as work or approval. */
export interface CallTranscriptRequest { entry_id: string; body: string }
