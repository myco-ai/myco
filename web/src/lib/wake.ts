import type { AutomationRun } from "@/api";
export interface Wake {
  id: string; agent: string; name: string; note: string; project?: string; created_by?: string;
  cron?: string; tz?: string; at?: string; starts_at?: string; ends_at?: string;
  skipped_count?: number; last_skip_reason?: string;
  enabled: boolean; busy: "skip" | "queue"; disabled_reason?: string;
  next_run_at?: string; last_run?: AutomationRun; cmd?: string; match?: string; every_sec?: number; cond_mode?: "edge" | "each"; cooldown_sec?: number; last_check?: { at: string; result?: string; matched: boolean }; waiting_reason?: string;
}
export interface WakeInput { cmd?: string; match?: string; every_sec?: number; cooldown_sec?: number; each_match?: boolean; in_sec?: number; name?: string; note: string; project?: string; cron?: string; tz?: string; at?: string; starts?: string; ends?: string; busy?: "skip" | "queue" }
export interface WakeResult { wake?: Wake; status: string; approval_id?: string; run?: AutomationRun }
