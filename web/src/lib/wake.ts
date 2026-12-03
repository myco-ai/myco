import type { AutomationRun } from "@/api";
export interface Wake {
  id: string; agent: string; name: string; note: string; project?: string;
  cron?: string; tz?: string; at?: string; starts_at?: string; ends_at?: string;
  enabled: boolean; busy: "skip" | "queue"; disabled_reason?: string;
  next_run_at?: string; last_run?: AutomationRun;
}
export interface WakeInput { in_sec?: number; name?: string; note: string; project?: string; cron?: string; tz?: string; at?: string; starts?: string; ends?: string; busy?: "skip" | "queue" }
export interface WakeResult { wake?: Wake; status: string; approval_id?: string; run?: AutomationRun }
