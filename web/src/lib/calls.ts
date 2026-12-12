/** Owner-scoped Hub call contracts. Phone is reserved and has no provider yet. */
export interface AgentCall {
  id: string; agent: string; task_id: string; question_id?: string;
  event: "question" | "task_failed" | "task_update";
  reason: string; channel: "app_call" | "phone"; urgency: "normal" | "urgent";
  state: "requested" | "ringing" | "connected" | "rejected" | "timed_out" | "cancelled" | "failed" | "ended";
  detail?: string; needs_approval: boolean;
  connected_at?: string; created_at: string; expires_at: string; updated_at: string;
}
export interface CallGrant { channel: "app_call"; agent_id: string; agent: string; event: AgentCall["event"]; urgent: boolean; bypass_quiet: boolean }
export interface CallPolicy { version: number; enabled: boolean; zone: string; quiet_from: number; quiet_to: number; grants: CallGrant[] }
