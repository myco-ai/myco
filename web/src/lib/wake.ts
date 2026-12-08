import type { AutomationRun } from "@/api";
/** What a wake does when its agent is busy on a task: queue (delivered at
 *  once, taken when free; the default from v0.24.20), steer (into the task
 *  it is working on; hubs from v0.24.20) or skip (put off; older hubs'
 *  default). */
export type WakeBusy = "queue" | "steer" | "skip";
export interface Wake {
  id: string; agent: string; name: string; note: string; project?: string; created_by?: string;
  cron?: string; tz?: string; at?: string; starts_at?: string; ends_at?: string;
  skipped_count?: number; last_skip_reason?: string;
  enabled: boolean; busy: WakeBusy; disabled_reason?: string;
  next_run_at?: string; last_run?: AutomationRun; cmd?: string; match?: string; every_sec?: number; cond_mode?: "edge" | "each"; cooldown_sec?: number; last_check?: { at: string; result?: string; matched: boolean }; waiting_reason?: string;
}
export interface WakeInput { cmd?: string; match?: string; every_sec?: number; cooldown_sec?: number; each_match?: boolean; in_sec?: number; name?: string; note: string; project?: string; cron?: string; tz?: string; at?: string; starts?: string; ends?: string; busy?: WakeBusy }
/** A one-off wake put off because its agent was busy: due at since,
 *  delivered when the agent is free, at until at the latest (GET exchanges,
 *  in the agent's owner's chat, and in the chat of whoever set it for an
 *  agent they do not own; hubs from v0.24.19). */
export interface DeferredWake { id: string; name: string; since: string; until: string }
/** A wake's runs, newest first (GET /app/hubs/{id}/wakes/{wid}/runs; hubs after v0.24.19). */
export interface WakeRuns { runs: AutomationRun[] }
export interface WakeResult { wake?: Wake; status: string; approval_id?: string; run?: AutomationRun }
