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
/** GET /v1/wakes/{id}/note; agent credentials, only the recipient's own wake. */
export interface WakeNote { id: string; name: string; note: string }
export interface WakeInput { cmd?: string; match?: string; every_sec?: number; cooldown_sec?: number; each_match?: boolean; in_sec?: number; name?: string; note: string; project?: string; cron?: string; tz?: string; at?: string; starts?: string; ends?: string; busy?: WakeBusy }
/** A one-off wake put off because its agent was busy: due at since,
 *  delivered when the agent is free, at until at the latest (GET exchanges,
 *  in the agent's owner's chat, and in the chat of whoever set it for an
 *  agent they do not own; hubs from v0.24.19). */
export interface DeferredWake { id: string; name: string; since: string; until: string }
/** A wake's runs, newest first (GET /app/hubs/{id}/wakes/{wid}/runs; hubs after v0.24.19). */
export interface WakeRuns { runs: AutomationRun[] }
export interface WakeResult { wake?: Wake; status: string; approval_id?: string; run?: AutomationRun }

/** A task a wake delivered, read apart: the note it carries, and the
 *  footer the hub adds for the agent ("Scheduled by itself: <name>
 *  (<trigger>)…", or "Self wakeup: … Set up for you by coordinator <c>
 *  (project <p>)", then Next, Pause and for a condition Last check), which
 *  the App shows as a chip, not as text. null when it has no such footer. */
export interface WakeTask { note: string; /** the footer as the agent reads it */ footer: string; name: string; trigger: string; coordinator?: string; project?: string; next?: string; lastCheck?: string; unchanged?: boolean; sequence?: string; triggeredAt?: string }
export function parseWakeTask(body: string): WakeTask | null {
  const m = /\n*-{3,}\n(?:Scheduled by itself|Self wakeup): ([\s\S]*?) \(([^()\n]+)\)\.([^\n]*)((?:\n[^\n]*)*)$/.exec(body);
  if (!m || !/\nPause: myco wake pause \S+/.test(m[4])) return null;
  const by = /Set up for you by coordinator (.+?) \(project ([^)]*)\)/.exec(m[3]);
  const line = (k: string) => new RegExp(`\\n${k}: ([^\\n]*)`).exec(m[4])?.[1]?.trim();
  const next = line("Next");
  return { unchanged: line("Content unchanged") === "true", sequence: line("Trigger number"), triggeredAt: line("Triggered at"), note: body.slice(0, m.index).trimEnd(), footer: body.slice(m.index).replace(/^\s*-{3,}\n/, "").trim(), name: m[1], trigger: m[2], ...(by ? { coordinator: by[1], project: by[2] } : {}),
    ...(next && next !== "none" ? { next } : {}), ...(line("Last check") ? { lastCheck: line("Last check") } : {}) };
}
