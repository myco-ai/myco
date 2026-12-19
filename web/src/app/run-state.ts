import type { Agent, Message, TraceEvent, TraceStep } from "@/api";

/** A run that just ended (usage, turn_end) on a task still open: its
 *  answer is usually a second or two behind (the runner sends it after the
 *  run). It stays at work this long, so the loading hands over to the
 *  answer instead of vanishing first. */
const ANSWER_ON_ITS_WAY_MS = 10_000;

/** Whether a run still open has stopped, not at work: its session ended
 *  its turn (turn_end is its latest step) or its run (usage), it was put
 *  aside (held) and
 *  nothing came after. Silence alone never proves the worker stopped. */
export function pausedRun(events: TraceEvent[], task: Message, reports: Message[], now: number): boolean {
  const lastAt = (iso?: string) => (iso ? new Date(iso).getTime() || 0 : 0);
  // Waiting on its helpers (background tasks it started): at work, though
  // it may say nothing until they are done.
  if (runningTasks(events).length) return false;
  // Set aside (held): waiting, until a step after it was held does some
  // work. What it says it waits for (a progress), the work it hands out,
  // the hold itself: none of these (an agent holds, then says so).
  if (task.status === "held") {
    const heldAt = lastAt(task.updated_at);
    if (!events.some((e) => lastAt(e.at) > heldAt && e.data.kind === "tool" && !isWaitStep(e.data.input))) return true;
  }
  // The answer-handover grace below applies only while it has not explicitly
  // held, or work actually resumed after that hold.
  const ev = events[events.length - 1];
  const report = reports.reduce<Message | undefined>((last, p) => !last || p.created_at > last.created_at ? p : last, undefined);
  // Its run over (usage ends a runner's run: the answer is on its way),
  // a while ago: just now, it is still on it (see ANSWER_ON_ITS_WAY_MS).
  if (ev?.data.kind === "usage" && lastAt(report?.created_at) <= lastAt(ev.at)) return now - lastAt(ev.at) > ANSWER_ON_ITS_WAY_MS;
  // Its turn over, and not at work since: after a turn ends, only a step
  // that does something (not a chore, not only words) or a new report says
  // it is at it again.
  let end = -1;
  for (let k = events.length - 1; k >= 0; k--) if (events[k].data.kind === "turn_end") { end = k; break; }
  if (end >= 0 && lastAt(report?.created_at) <= lastAt(events[end].at)
    && !events.slice(end + 1).some((e) => (e.data.kind === "tool" && !isChore(e.data.input)) || (e.data.kind === "status" && e.data.status === "processing"))) return now - lastAt(events[end].at) > ANSWER_ON_ITS_WAY_MS;
  return false;
}

/** The runner opens each invocation with processing. Prepare can report
 * phases before connecting, so connecting alone does not reset output. */
export function startupPhase(events: TraceEvent[]): TraceEvent | undefined {
  let phase: TraceEvent | undefined;
  let pastStartup = false;
  for (const event of events) {
    const step = event.data;
    if (step.kind === "status" && step.status === "processing") {
      pastStartup = false;
      phase = event;
    } else if (step.kind === "turn_end" || step.kind === "usage" || step.kind === "error" || hasRunContent(step)) {
      pastStartup = true;
      phase = undefined;
    } else if (!pastStartup && step.kind === "status" && step.status) {
      phase = event;
    }
  }
  return phase;
}

function hasRunContent(step: TraceStep): boolean {
  return step.kind === "tool" || step.kind === "tool_result"
    || ((step.kind === "text" || step.kind === "thinking") && !!step.text?.trim())
    || (step.kind === "delta" && !!step.id && (step.stream === "text" || step.stream === "thinking") && !!step.text?.trim());
}

/** A background task an agent started (a helper agent, a command left
 *  running): what it is for, and whether it is a helper (an agent). */
export interface BackgroundTask { id: string; what: string; helper: boolean }

/** The background tasks of a run still going (task steps: started, then
 *  completed, failed or stopped), in the order they started. Steps from
 *  before a turn that ended are not left out: a helper outlives its turn. */
export function runningTasks(events: TraceEvent[]): BackgroundTask[] {
  const tasks = new Map<string, BackgroundTask & { on: boolean }>();
  for (const e of events) {
    const s = e.data;
    if (s.kind !== "task" || !s.id) continue;
    const t = tasks.get(s.id) || { id: s.id, what: "", helper: false, on: false };
    if (s.input) t.what = s.input;
    if (s.tool) t.helper = /agent|workflow/.test(s.tool);
    t.on = s.status === "running";
    tasks.set(s.id, t);
  }
  return [...tasks.values()].filter((t) => t.on).map(({ on: _on, ...t }) => t);
}

/** A command that only keeps a session listening (myco inbox wait/pull,
 *  myco message ack/done/release, a cd before them): not work on a task.
 *  (The same as the CLI's isChore, trace_chores.go.) */
export function isChore(input = ""): boolean {
  return onlyMyco(input, /^myco\s+(?:inbox\s+(?:wait|pull)|message\s+(?:ack|done|release))(?:\s|$)/);
}

/** A command that only says where things stand or hands work out (myco
 *  message hold/progress/send/ask/answer, or a chore): not work on the task
 *  itself. After a task was set aside (held), such steps do not make it at
 *  work again: the skill has an agent hold and then say what it waits for. */
export function isWaitStep(input = ""): boolean {
  return isChore(input) || onlyMyco(input, /^myco\s+(?:message\s+(?:hold|progress|send|ask|answer|ack|done|release)|inbox\s+(?:wait|pull))(?:\s|$)/);
}

// Every part of the command (a cd before it aside) is one the pattern takes.
function onlyMyco(input: string, pattern: RegExp): boolean {
  const cmd = input.trim().replace(/^(?:\/\S*\/)?(?:ba|z)?sh\s+-l?c\s+/, "").trim().replace(/^["']+|["']+$/g, "");
  if (!cmd) return false;
  let seen = false;
  for (const part of cmd.split(/&&|\|\||;|\n/)) {
    const p = part.split("|")[0].trim();
    if (!p || /^cd(?:\s|$)/.test(p)) continue;
    if (pattern.test(p)) { seen = true; continue; }
    return false;
  }
  return seen;
}

/** A loading caption describes recent work in this task, never a persistent
 *  session status from an earlier task. Its age does not stop the spinner. */
export function currentWorkStatus(task: Message, reports: Message[], agent: Agent | undefined, now: number, since = task.created_at): string | undefined {
  const start = Math.max(Date.parse(task.created_at), Date.parse(since));
  const recent = (at?: string) => {
    const t = Date.parse(at || "");
    return Number.isFinite(t) && t >= start && t <= now + 5_000 && now - t <= 120_000;
  };
  const report = reports.filter((p) => recent(p.created_at))
    .reduce<Message | undefined>((last, p) => !last || p.created_at > last.created_at ? p : last, undefined);
  const status = agent?.status_text && recent(agent.status_at) ? agent.status_text : undefined;
  if (report?.body.trim() && (!status || report.created_at >= agent!.status_at!)) return report.body.split("\n")[0];
  return status;
}

/** A line of an agent CLI's own tracing log ("2026-12-11T23:13:33Z ERROR
 *  rmcp::transport::worker: ..."), maybe in colour: its bookkeeping, which
 *  older runners passed on as an error. Not shown. */
export function isAgentLog(text: string | undefined): boolean {
  if (!text) return false;
  const plain = text.replace(/\x1b?\[[0-9;?]*m/g, "").trim();
  return /^\d{4}-\d\d-\d\dT[0-9:.]+Z?\s+(TRACE|DEBUG|INFO|WARN|ERROR)\s+[a-z0-9_]+(::[a-z0-9_]+)*:/.test(plain);
}
