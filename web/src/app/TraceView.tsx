import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import { Brain, Check, ChevronRight, FileText, Globe, Loader2, Pencil, Search, SquareTerminal, Wrench, X } from "lucide-react";
import { appApi, isOldHub } from "@/appapi";
import type { Attachment, Message, TraceEvent, TraceStep } from "@/api";
import { cn } from "@/lib/utils";
import { recall, remember } from "@/lib/memo";
import { L, locale, E } from "@/lib/i18n";
import { Elapsed, Mushroom, useVerb, waitingLine } from "@/app/Working";
import { pausedRun, isChore, runningTasks, startupPhase, isAgentLog } from "@/app/run-state";
import { useReportsOnly } from "@/app/quietRuns";
import { TranslatableBody } from "@/app/translate";
import { MessageContent, filesBelow, filesFor } from "@/app/Markdown";
import { MessageAttachments } from "@/app/attachments";
import { PageCards } from "@/app/pages";
import { AskCard } from "@/app/AskCard";
import { drafted, grown, Reveal } from "@/app/Reveal";
import { latencyMark, latencyPending } from "@/lib/latency";

/** When this App first had each thing an agent said in a run. */
const sayFirstSeen = new Map<string, number>();
// A running trace's steps, as last read, while the App is open: back in a
// chat, they show at once (then only newer steps are asked for) instead of
// an empty run for a second. Finished ones are kept on disk (remember).
const liveTraces = new Map<string, TraceEvent[]>();
const LIVE_TRACES_MAX = 60;
function keepLive(key: string, events: TraceEvent[]) {
  liveTraces.delete(key);
  liveTraces.set(key, events);
  if (liveTraces.size > LIVE_TRACES_MAX) liveTraces.delete(liveTraces.keys().next().value as string);
}

const POLL_MS = 1500;
const isOpen = (s: string) => s === "queued" || s === "pending" || s === "delivered" || s === "acked" || s === "held";

/** Whether you opened a run's whole process: kept while the page is open,
 *  so a run you opened does not fold again when its answer arrives. */
const processOpen = new Map<string, boolean>();

/** "12 分钟": how long the run took, from its own report or the clock. */
function tookLine(ms: number): string {
  if (!Number.isFinite(ms) || ms < 0) ms = 0;
  const s = Math.round(ms / 1000);
  if (s < 60) return L(E`${s} 秒`, E`${s}s`);
  const m = Math.floor(s / 60);
  if (m < 60) return L(E`${m} 分钟`, E`${m} min`);
  return L(E`${Math.floor(m / 60)} 小时 ${m % 60} 分`, E`${Math.floor(m / 60)}h ${m % 60}m`);
}

/** A tool call with its result, or another step. */
type Row =
  | { kind: "tool"; key: string; at?: string; call: TraceStep; result?: TraceStep }
  | { kind: "thinking" | "text" | "error"; key: string; at?: string; step: TraceStep; delta?: boolean; streamed?: boolean };

function rowsOf(events: TraceEvent[]): { rows: Row[]; usage?: TraceStep } {
  const rows: Row[] = [];
  const calls = new Map<string, Extract<Row, { kind: "tool" }>>();
  let usage: TraceStep | undefined;
  const deltas = new Map<string, Extract<Row, { step: TraceStep }>>();
  const replaceDeltas = (stream?: string) => {
    let replaced: string | undefined;
    for (const [id, row] of deltas) {
      if (stream && row.kind !== stream) continue;
      rows.splice(rows.indexOf(row), 1);
      deltas.delete(id);
      replaced ??= row.key;
    }
    return replaced;
  };
  for (const e of [...events].sort((a, b) => a.seq - b.seq)) {
    const s = e.data;
    if (s.kind === "delta") {
      if (!s.id || (s.stream !== "text" && s.stream !== "thinking")) continue;
      const key = `d:${s.stream}:${s.id}`;
      const row = deltas.get(key);
      if (row) row.step.text = (row.step.text || "") + (s.text || "");
      else {
        const next: Extract<Row, { step: TraceStep }> = { kind: s.stream, key, at: e.at, delta: true, step: { ...s, kind: s.stream } };
        deltas.set(key, next);
        rows.push(next);
      }
    } else if (s.kind === "tool") {
      replaceDeltas();
      const r = { kind: "tool" as const, key: `t${e.seq}`, at: e.at, call: s };
      rows.push(r);
      if (s.id) calls.set(s.id, r);
    } else if (s.kind === "tool_result") {
      const r = s.id ? calls.get(s.id) : undefined;
      if (r) r.result = s;
    } else if (s.kind === "usage") {
      usage = s;
    } else if (s.kind === "error" && isAgentLog(s.text)) {
      continue;
    } else if (s.kind === "thinking" || s.kind === "text" || s.kind === "error") {
      const streamed = replaceDeltas(s.kind);
      rows.push({ kind: s.kind, key: streamed || `s${e.seq}`, at: e.at, step: s, streamed: !!streamed });
    }
  }
  return { rows, usage };
}

/** Leaves out the turns a session that receives in its conversation woke
 *  for only to keep listening (its wait timed out and it started it again):
 *  newer CLIs do not upload them (turnGate), older ones do. The first turn
 *  (the one that took the task) is always kept. */
export function withoutChores(events: TraceEvent[]): TraceEvent[] {
  const out: TraceEvent[] = [];
  let turn: TraceEvent[] = [];
  let first = true;
  const close = () => {
    const tools = turn.filter((e) => e.data.kind === "tool");
    const chores = tools.length > 0 && tools.every((e) => isChore(e.data.input));
    if (first || !chores) out.push(...turn);
    else out.push(...turn.filter((e) => e.data.kind === "usage"));
    first = false;
    turn = [];
  };
  for (const e of events) {
    turn.push(e);
    if (e.data.kind === "turn_end") close();
  }
  // The turn still going, after one ended: shown once it does something
  // (until then it may be only that).
  if (turn.length && (first || turn.some((e) => e.data.kind === "tool" && !isChore(e.data.input)))) out.push(...turn);
  else out.push(...turn.filter((e) => e.data.kind === "usage")); // (what the run cost stays)
  return out.length === events.length ? events : out;
}

const msOf = (iso?: string) => (iso ? new Date(iso).getTime() || 0 : 0);

const READ = new Set(["Read", "NotebookRead"]);
const EDIT = new Set(["Edit", "Write", "MultiEdit", "NotebookEdit"]);
const SEARCH = new Set(["Grep", "Glob", "LS"]);
const WEB = new Set(["WebFetch", "WebSearch"]);

function toolIcon(tool = "") {
  if (tool === "Bash") return SquareTerminal;
  if (READ.has(tool)) return FileText;
  if (EDIT.has(tool)) return Pencil;
  if (SEARCH.has(tool)) return Search;
  if (WEB.has(tool)) return Globe;
  return Wrench;
}

function toolLabel(tool = ""): string {
  if (tool === "Bash") return L("运行", "Run");
  if (READ.has(tool)) return L("读取", "Read");
  if (EDIT.has(tool)) return L("修改", "Edit");
  if (SEARCH.has(tool)) return L("搜索", "Search");
  if (tool === "WebFetch") return L("打开网页", "Fetch");
  if (tool === "WebSearch") return L("搜索网页", "Web search");
  if (tool === "TodoWrite") return L("计划", "Plan");
  if (tool === "Task" || tool === "Agent") return L("子任务", "Subtask");
  return tool;
}

/** "读了 3 个文件、跑了 2 条命令、改了 1 个文件". */
function summaryOf(rows: Row[]): string {
  let read = 0, run = 0, edit = 0, other = 0, failed = 0;
  const files = new Set<string>();
  for (const r of rows) {
    if (r.kind !== "tool") continue;
    const t = r.call.tool || "";
    if (r.result?.failed) failed++;
    if (READ.has(t)) read++;
    else if (t === "Bash") run++;
    else if (EDIT.has(t)) { edit++; if (r.call.input) files.add(r.call.input); }
    else other++;
  }
  const parts: string[] = [];
  if (rows.some((r) => r.kind === "thinking")) parts.push(L("想了一下", "thought"));
  if (read) parts.push(L(E`读了 ${read} 个文件`, (read > 1 ? E`read ${read} files` : E`read ${read} file`)));
  if (run) parts.push(L(E`跑了 ${run} 条命令`, (run > 1 ? E`ran ${run} commands` : E`ran ${run} command`)));
  if (edit) parts.push(L(E`改了 ${files.size || edit} 个文件`, ((files.size || edit) > 1 ? E`edited ${files.size || edit} files` : E`edited ${files.size || edit} file`)));
  if (other) parts.push(L(E`另外 ${other} 次操作`, (other > 1 ? E`${other} other steps` : E`${other} other step`)));
  if (failed) parts.push(L(E`${failed} 次失败`, E`${failed} failed`));
  return parts.join(L("、", ", "));
}

/** One item of a plan the agent is working through. */
export type PlanItem = { text: string; state: "done" | "doing" | "todo" };

/** A plan written as a checklist: lines like "[x] done", "[~] doing",
 *  "[ ] to do", or a markdown task list ("- [x] …"). At least two items,
 *  every line one of them; otherwise it is not a plan. */
const PLAN_ITEM = /^(?:[-*+]\s+)?\[( |x|X|~|-)\]\s+(.+)$/;

function itemOf(line: string): PlanItem | null {
  const m = PLAN_ITEM.exec(line.trim());
  return m ? { text: m[2].trim(), state: m[1] === " " ? "todo" : m[1] === "~" || m[1] === "-" ? "doing" : "done" } : null;
}

/** A checklist (two items or more), and what was said around it: an agent
 *  often writes a line before its plan ("好，计划：") or after it. */
export function splitPlan(text: string): { items: PlanItem[]; rest: string } | null {
  const lines = text.split("\n");
  let best: { from: number; to: number } | null = null;
  for (let i = 0; i < lines.length; i++) {
    if (!itemOf(lines[i])) continue;
    let j = i;
    while (j + 1 < lines.length && (itemOf(lines[j + 1]) || !lines[j + 1].trim())) j++;
    while (j > i && !lines[j].trim()) j--;
    if (!best || j - i > best.to - best.from) best = { from: i, to: j };
    i = j;
  }
  if (!best) return null;
  const items = lines.slice(best.from, best.to + 1).map(itemOf).filter((x): x is PlanItem => !!x);
  if (items.length < 2) return null;
  const rest = [...lines.slice(0, best.from), ...lines.slice(best.to + 1)].join("\n").trim();
  return { items, rest };
}

/** A message that is only a checklist. */
export function parsePlan(text: string): PlanItem[] | null {
  const p = splitPlan(text);
  return p && !p.rest ? p.items : null;
}

function usageLine(u?: TraceStep): string {
  if (!u) return "";
  const parts: string[] = [];
  if (u.duration_ms) {
    const s = Math.round(u.duration_ms / 1000);
    parts.push(s >= 60 ? L(E`${Math.floor(s / 60)} 分 ${s % 60} 秒`, E`${Math.floor(s / 60)}m ${s % 60}s`) : L(E`${s} 秒`, E`${s}s`));
  }
  const tokens = (u.input_tokens || 0) + (u.output_tokens || 0);
  if (tokens) parts.push(tokens >= 10000 ? L(E`${(tokens / 10000).toFixed(1)} 万 token`, E`${(tokens / 1000).toFixed(1)}k tokens`) : `${tokens} token${tokens > 1 ? "s" : ""}`);
  if (u.cost_usd) parts.push(`$${u.cost_usd.toFixed(2)}`);
  return parts.join(" · ");
}

/**
 * What the agent did for a task: what it said along the way, in the open,
 * and between, each run of steps (thinking, tool calls with their results)
 * as one line that opens, as the runner reported them. Live while the task
 * runs: the newest steps say what it is doing now.
 */
/** Whether an element has come near the chat's view (within a screen or
 *  so of it, in its scroll box): a finished run's steps are fetched only
 *  then, so opening a long chat asks the hub for the page, not for every
 *  run on it. Once near, it stays so. */
function useNear(): [(el: Element | null) => void, boolean] {
  const [near, setNear] = useState(false);
  const io = useRef<IntersectionObserver | null>(null);
  const ref = useCallback((el: Element | null) => {
    io.current?.disconnect();
    io.current = null;
    if (!el || near) return;
    if (typeof IntersectionObserver === "undefined") { setNear(true); return; }
    const root = el.closest(".conv-scroll");
    const o = new IntersectionObserver((es) => {
      if (es.some((e) => e.isIntersecting)) { setNear(true); o.disconnect(); }
    }, { root, rootMargin: "600px 0px" });
    o.observe(el);
    io.current = o;
  }, [near]);
  useEffect(() => () => io.current?.disconnect(), []);
  return [ref, near];
}

function startupLabel(step: TraceStep): string | undefined {
  switch (step.status) {
    case "processing": return L("处理中…", "Working…");
    case "connecting": return L("正在连接…", "Connecting…");
    case "initializing": return L("正在初始化…", "Initializing…");
    case "opening_session": return L("正在打开会话…", "Opening the conversation…");
    case "resuming_session": return L("正在恢复会话…", "Restoring the conversation…");
    case "connecting_tools": return L("正在连接工具…", "Connecting tools…");
    case "waiting_for_response": return L("正在等待模型回复…", "Waiting for the model’s reply…");
    default: return step.text?.split(/\r?\n/, 1)[0].trim() || undefined;
  }
}

export function TraceView({ hubId, task, onGrow, answered, quiet, footed, onPaused, onActivity, onWaiting, onStartup, from, until, borrow, said, steers, onUsage, answers, canAnswer, onAnswer, onLate, others, cli, onStatus, queueText, queueAction, onPlan, activityReports }: {
  hubId: string; task: Message; onGrow?: () => void;
  /** told the plan this run is working through (and when it was written),
   *  for the bar at the top of the chat (PlanBar); null when it has none */
  onPlan?: (key: string, taskId: string, plan: { items: PlanItem[]; at: string } | null) => void;
  cli?: string;
  queueText?: string;
  /** beside queueText: e.g. raise the computer's limit (its owner) */
  queueAction?: React.ReactNode;
  onStatus?: (taskId: string, status: string) => void;
  /** Uncut progress, used for lifecycle even when this trace shows an older part. */
  activityReports?: Message[];
  /** where the finished run's time, tokens and cost go (next to the
   *  answer's time and copy); without it they end the run */
  onUsage?: (taskId: string, line: string) => void;
  /** what the agent reported on this task (myco message progress): part of
   *  the run, in time order, as it says things between its steps */
  said?: Message[];
  /** the steers that answered its questions, by question id */
  answers?: Map<string, Message>;
  /** you may answer its questions (asked of a task you sent): for this
   *  run's task, or, as a function, for the task each question is on */
  canAnswer?: boolean | ((task: Message) => boolean);
  /** a choice made after nothing waits on the question */
  onLate?: (ask: Message, text: string, idempotencyKey: string) => Promise<void>;
  /** answers a question, for the task it was asked on */
  onAnswer?: (text: string, task: Message, questionId: string, idempotencyKey: string) => Promise<void>;
  /** other tasks whose reports show here (the open run this part cut, the
   *  earlier ones it goes on with): a question one of them asks is open,
   *  and answered, for that task, not this one */
  others?: Message[];
  /** its answer is in the conversation: done, even if its status lags */
  answered?: boolean;
  /** a newer run in the chat is the one at work on screen: this one, still
   *  open, does not move (one loading at a time) */
  quiet?: boolean;
  /** later messages sit under this run (tasks it handed out, your
   *  supplements): its loading is at the foot of the chat, not here */
  footed?: boolean;
  /** told whenever it stops or goes back to work (pausedRun) */
  onPaused?: (taskId: string, paused: boolean) => void;
  /** told when its last step was, and whether it ended its turn or set the
   *  task aside (then it waits; it is not stuck) */
  onActivity?: (taskId: string, at: number, ended: boolean) => void;
  /** What the run waits for (its helpers, background commands), said in a
   *  line, or undefined: for the working line at the foot of the chat. */
  onWaiting?: (taskId: string, line: string | undefined) => void;
  onStartup?: (taskId: string, line: string | undefined) => void;
  /** your next message: steps after it show under that one, not here */
  until?: string;
  /** shown under something you added later (drawn where it was sent): only
   *  this run's steps from then on (the ones before are above it) */
  from?: string;
  /** earlier tasks still open whose steps since this one was sent (since)
   *  show here (an agent in one long session goes on under the first) */
  borrow?: { ids: string[]; since: string; label?: string };
  /** what you added to the task (steer): in the run at the time you sent
   *  it, so what it did after is under it */
  steers?: Message[];
}) {
  const running = isOpen(task.status) && !answered;
  // What it says that arrives after this run was first drawn grows in.
  const openedAt = useRef(Date.now());
  const sayGrows = (key: string) => {
    if (grown.has(key)) return false;
    if (!sayFirstSeen.has(key)) sayFirstSeen.set(key, Date.now());
    return running && sayFirstSeen.get(key)! - openedAt.current > 2000;
  };
  // A question is open on the task it was asked on: this run's, or another
  // whose reports show here.
  const ownerOf = (ask: Message): Message => (ask.reply_to ? others?.find((o) => o.id === ask.reply_to) : undefined) || task;
  const askOpen = (ask: Message): boolean => {
    const o = ownerOf(ask);
    return o === task ? running && task.asking === ask.id : isOpen(o.status) && o.asking === ask.id;
  };
  const mayAnswer = (ask: Message) => (typeof canAnswer === "function" ? canAnswer(ownerOf(ask)) : !!canAnswer);
  // Waiting on a question to its sender: not at work, no loading.
  const asking = running && (!!task.asking || !!said?.some((p) => p.ask && p.reply_to !== task.id && askOpen(p)));
  // A finished run does not change: kept (and saved with the page data).
  const memoKey = `trace\u0000${hubId}\u0000${task.id}`;
  const [rawEvents, setEvents] = useState<TraceEvent[] | null>(() => {
    if (running) return liveTraces.get(memoKey) || null;
    // (one kept before steps were taken once each may hold some twice)
    const kept = recall<TraceEvent[]>(memoKey);
    return kept ? kept.filter((e, i, all) => all.findIndex((x) => x.seq === e.seq) === i) : null;
  });
  const [gone, setGone] = useState(false);
  // The whole process in one line: open while it works, folded once the
  // answer is in; once you click, your choice holds for this run.
  const [chosen, setChosen] = useState<boolean | undefined>(() => processOpen.get(task.id));
  const [showAll, setShowAll] = useState(false);
  const [traceStatus, setTraceStatus] = useState<string>();
  const last = useRef(rawEvents?.length ? rawEvents[rawEvents.length - 1].seq : 0);
  const finalLoaded = useRef(!running && rawEvents !== null);
  // (a finished run's steps: fetched once it comes near the view)
  const [nearRef, nearView] = useNear();
  const wanted = running || nearView;
  // (without the turns it woke for only to keep listening)
  const ownEvents = useMemo(() => rawEvents && withoutChores(rawEvents), [rawEvents]);
  // An agent in one long session (it receives in its conversation) picks up
  // what you sent next and goes on, its steps still filed under the task it
  // took first, which is still open. Shown in time: this run shows its own
  // steps up to your next message (until), and the steps filed under those
  // earlier tasks since this one was sent (borrow); not all above.
  const borrowKey = borrow ? borrow.ids.join(",") : "";
  const [borrowed, setBorrowed] = useState<Record<string, TraceEvent[]>>({});
  useEffect(() => {
    if (!borrow || !borrow.ids.length || !wanted) return;
    let off = false;
    const after: Record<string, number> = {};
    const load = async () => {
      for (const id of borrow.ids) {
        try {
          const r = await appApi.trace(hubId, id, after[id] || 0);
          if (off || !r.events.length) continue;
          after[id] = Math.max(after[id] || 0, r.events[r.events.length - 1].seq);
          setBorrowed((b) => {
            const have = new Set((b[id] || []).map((e) => e.seq));
            const fresh = r.events.filter((e) => !have.has(e.seq));
            return fresh.length ? { ...b, [id]: [...(b[id] || []), ...fresh] } : b;
          });
        } catch { /* that run is not readable: its own place shows why */ }
      }
    };
    void load();
    if (!running) return () => { off = true; };
    const t = window.setInterval(() => void load(), POLL_MS);
    return () => { off = true; window.clearInterval(t); };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [hubId, borrowKey, running, wanted]);
  const since = borrow?.since;
  const extra = useMemo(() => {
    const s = msOf(since);
    return Object.values(borrowed).flatMap((list) => withoutChores(list)).filter((e) => e.at && msOf(e.at) >= s);
  }, [borrowed, since]);
  const events = useMemo(() => {
    if (!ownEvents) return ownEvents;
    const u = msOf(until) || Infinity;
    const f = from ? msOf(from) : 0;
    const own = until || from ? ownEvents.filter((e) => (!e.at ? !from : msOf(e.at) < u && msOf(e.at) >= f)) : ownEvents;
    const more = extra.filter((e) => msOf(e.at) < u);
    if (!more.length) return own;
    // (in time, numbered anew: steps of two runs do not share numbers)
    return [...own, ...more].sort((a, b) => msOf(a.at) - msOf(b.at) || a.seq - b.seq).map((e, i) => ({ ...e, seq: i + 1 }));
  }, [ownEvents, extra, until, from]);
  const body = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (borrow?.ids.length || !latencyPending(hubId, task.id)) return;
    const root = body.current;
    if (!root) return;
    let first = 0, second = 0, observed = false;
    // Reveal can insert its first character after this parent's effect runs,
    // without another trace event. Observe that actual DOM change as well.
    const observer = new MutationObserver(() => inspect());
    const inspect = () => {
      if (observed) return;
      const text = root.querySelector(".trace-say");
      if (!text?.textContent?.trim() || !text.getClientRects().length) return;
      observed = true;
      observer.disconnect();
      latencyMark(hubId, task.id, "app_text_dom");
      // A paint opportunity is observable; actual pixels on a hidden/occluded
      // native window are not. Keep that distinction in performance reports.
      first = requestAnimationFrame(() => {
        second = requestAnimationFrame(() => latencyMark(hubId, task.id, "app_paint_opportunity"));
      });
    };
    observer.observe(root, { childList: true, subtree: true, characterData: true });
    inspect();
    return () => { observer.disconnect(); cancelAnimationFrame(first); cancelAnimationFrame(second); };
  }, [hubId, task.id, events, borrow]);
  // New steps while live: follow them, inside the block and in the chat.
  useEffect(() => {
    if (!running || !events) return;
    const el = body.current;
    if (el) el.scrollTop = el.scrollHeight;
    onGrow?.();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [events?.length, said?.length, running]);

  // Loaded while it runs (polled) and once when it has finished, folded or
  // not: whether there is anything to show depends on it.
  useEffect(() => {
    if (gone || (!running && finalLoaded.current) || !wanted) return;
    let off = false;
    let loading = false;
    const load = async () => {
      if (loading) return;
      loading = true;
      try {
        const r = await appApi.trace(hubId, task.id, last.current);
        if (off) return;
        if (r.events.some((e) => e.data.text && (e.data.kind === "text" || e.data.kind === "delta" && e.data.stream === "text"))) {
          latencyMark(hubId, task.id, "app_trace_received");
        }
        if (r.status) {
          setTraceStatus(r.status);
          onStatus?.(task.id, r.status);
        }
        if (!running) finalLoaded.current = true;
        if (r.events.length) {
          last.current = Math.max(last.current, r.events[r.events.length - 1].seq);
          setEvents((prev) => {
            // Each step once, in order: a page that comes twice (two
            // requests for the same steps) adds nothing the second time.
            const have = new Set((prev || []).map((e) => e.seq));
            const fresh = r.events.filter((e) => !have.has(e.seq));
            if (!fresh.length && prev) return prev;
            const next = [...(prev || []), ...fresh].sort((a, b) => a.seq - b.seq);
            if (!running) { remember(memoKey, next); liveTraces.delete(memoKey); } else keepLive(memoKey, next);
            return next;
          });
        } else {
          setEvents((prev) => {
            const next = prev || [];
            if (!running) { remember(memoKey, next); liveTraces.delete(memoKey); } else keepLive(memoKey, next);
            return next;
          });
        }
      } catch (e) {
        // A hub without traces, or a task you may not see the run of.
        if (!off && (isOldHub(e) || (e as { code?: string }).code === "not_found")) setGone(true);
      } finally {
        loading = false;
      }
    };
    void load();
    if (!running) return () => { off = true; };
    const t = window.setInterval(() => void load(), POLL_MS);
    return () => { off = true; window.clearInterval(t); };
  }, [hubId, task.id, running, gone, onStatus, wanted]);
  // While nothing says what it is doing: a playful verb (the pixel mushroom
  // is at work).
  // Stopped (its turn over or set aside): no
  // loading, a still line saying what it waits for. Checked as time passes.
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    if (!running) return;
    // (5s: a run that just ended counts as stopped once its answer is late)
    const t = window.setInterval(() => setNow(Date.now()), 5_000);
    return () => window.clearInterval(t);
  }, [running]);
  // Display windows end at a supplement or a later task; execution does not.
  const activityEvents = useMemo(() => extra.length
    ? [...(ownEvents || []), ...extra].sort((a, b) => msOf(a.at) - msOf(b.at)) : ownEvents || [], [ownEvents, extra]);
  const paused = running && !asking && !gone && pausedRun(activityEvents, task, activityReports || said || [], now);
  useEffect(() => { onPaused?.(task.id, paused); }, [onPaused, task.id, paused]);
  useEffect(() => {
    if (!onActivity || !running || !ownEvents) return;
    // (all it did: its own steps, cut or not, and the ones shown here)
    const all = extra.length ? [...ownEvents, ...extra].sort((a, b) => msOf(a.at) - msOf(b.at)) : ownEvents;
    let at = 0;
    for (const e of all) at = Math.max(at, msOf(e.at));
    const last = all[all.length - 1]?.data.kind;
    onActivity(task.id, at, (traceStatus || task.status) === "held" || last === "turn_end" || last === "usage");
  }, [onActivity, task.id, running, ownEvents, extra, traceStatus, task.status]);
  // Waiting on helpers it started in the background: said, not a verb.
  const waiting = running && !paused ? waitingLine(runningTasks(activityEvents)) : undefined;
  useEffect(() => { onWaiting?.(task.id, waiting); }, [onWaiting, task.id, waiting]);
  const verb = useVerb(running && !queueText && !quiet && !paused && !footed && !waiting);
  // 只看进度 (Settings): only what it reported, not its steps.
  const onlyReports = useReportsOnly();
  // Still open, but not the newest at work: no loading, a quiet line.
  const moving = running && !quiet && !paused;
  // At work, with its loading here (not at the foot of the chat).
  const movingHere = moving && !footed;
  // Only this task's trace can describe its startup. A conversation can
  // also show older tasks' steps here, but their phases never carry over.
  const phase = useMemo(() => rawEvents && startupPhase(rawEvents), [rawEvents]);
  const phaseLabel = moving && !asking && !queueText && !gone
    && (traceStatus || task.status) === "acked" && phase
    && (!phase.at || msOf(phase.at) >= msOf(task.updated_at))
    && (!from || msOf(phase.at) >= msOf(from))
    ? startupLabel(phase.data) : undefined;
  const footStartup = footed ? phaseLabel : undefined;
  useLayoutEffect(() => {
    if (!onStartup || !footStartup) return;
    onStartup(task.id, footStartup);
    return () => onStartup(task.id, undefined);
  }, [onStartup, task.id, footStartup]);
  // A finished run's time, tokens and cost go with its answer.
  useEffect(() => {
    if (!onUsage || running || !ownEvents) return;
    const u = rowsOf(ownEvents).usage;
    if (u) onUsage(task.id, usageLine(u));
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [ownEvents, running, task.id]);

  // Not started yet (queued or delivered but not acknowledged: the node is
  // offline, its session is busy, or it has only pulled the task): a quiet
  // line saying why, not a spinner. Once it reports progress it is at it.
  const reports = said || [];
  const steerList = steers || [];
  // Where the run has nothing else to show, what you added still shows,
  // before its state.
  // Until the run comes near the view, a mark to watch for (its steps are
  // fetched then); what it reported shows meanwhile.
  const mark = wanted ? null : <span ref={nearRef} className="trace-lazy" aria-hidden />;
  const withSteers = (node: React.ReactNode) => (steerList.length || mark
    ? <>{mark}{steerList.map((m) => <SteerBubble key={m.id} hubId={hubId} msg={m} />)}{node}</>
    : node);
  if (!wanted && rawEvents === null && !reports.length) return withSteers(null);
  if (running && isOpen(traceStatus || task.status) && queueText) return withSteers(
    <div className="trace" data-testid="runner-queue"><div className="trace-head trace-wait"><span className="trace-title">{queueText}</span>{queueAction}</div></div>
  );
  if (running && (traceStatus || task.status) !== "acked" && (traceStatus || task.status) !== "held" && !events?.length && !reports.length) {
    // (said under your message, not as a line here: ConversationDetail)
    return withSteers(null);
  }
  const starting = !events?.length && !reports.length && (traceStatus || task.status) === "acked";
  const startup = cli?.startsWith("claude") ? L("Claude Code 已接手，正在处理", "Claude Code is working on it")
    : cli?.startsWith("codex") ? L("Codex 已接手，正在处理", "Codex is working on it")
    : L("已接手，正在处理", "Picked up, working on it");
  // At work with no steps to show yet (none so far, or a hub that does not
  // keep them): the mushroom at work, startup or a playful verb, and time.
  // This round's clock: from the latest of when the task came, what you
  // added to it last, and its first step after it last stopped (turn_end);
  // not from the first message of a long task.
  const turnSince = (() => {
    let t = new Date(task.created_at).getTime() || 0;
    const later = (iso?: string) => { const v = iso ? new Date(iso).getTime() : 0; if (v > t) t = v; };
    for (const m of steers || []) later(m.created_at);
    later(from);
    const evs = events || [];
    for (let k = evs.length - 1; k >= 0; k--) {
      if (evs[k].data.kind === "turn_end") { later(evs[k + 1]?.at); break; }
    }
    return new Date(t).toISOString();
  })();
  // Stopped, or not the newest still open: nothing here. It is a message,
  // not a state: what it said last stands, as in a chat.
  const atWork = !moving || footed ? null : (
    <div className="trace is-live">
      <div className="trace-head trace-wait">
        <Mushroom />
        {phaseLabel
          ? <span className="trace-title" role="status" data-testid="run-startup">{phaseLabel}</span>
          : <span key={waiting || verb} className="trace-title is-shimmer is-verb" data-testid={waiting ? "run-waiting" : undefined}>{starting ? startup : waiting || verb}</span>}
        <Elapsed since={turnSince} className="trace-usage" />
      </div>
    </div>
  );
  const { rows, usage } = gone ? { rows: [] as Row[], usage: undefined } : rowsOf(events || []);
  const usageText = !running && usage ? usageLine(usage) : "";
  // The process is thinking, tool calls and errors. What the agent says is
  // the reply (shown as the message); text between steps stays as context,
  // text after the last step is the reply itself and is left out.
  const steps = rows.filter((x) => x.kind !== "text" || x.delta).length;
  let end = rows.length;
  while (end > 0 && rows[end - 1].kind === "text") end--;
  // While it works, what it is writing now shows at once (it may be the
  // start of the answer); once the answer is in, it is the message.
  // (Not while messages sit under this run: its answer comes down there.)
  const reportedStartup = rawEvents?.some((event) => event.data.kind === "status");
  const writing = running && !asking && !footed && !onlyReports && end < rows.length
    && (steps > 0 || drafted.has(task.id) || reportedStartup);
  if (writing) {
    end = rows.length;
    drafted.add(task.id);
  }
  const shown = rows.slice(0, end);
  // Nothing but a reply (or no record at all): no process to show.
  if (!reports.length) {
    if (onlyReports) return withSteers(running ? atWork : null);
    if (gone) return withSteers(running ? atWork : null);
    if (!running && (events === null || steps === 0)) return withSteers(null);
    if (running && steps === 0 && !writing) return withSteers(atWork);
  }

  // The plan it is working through, as Claude Code's to-do list and
  // Codex's plan are: the latest one, from its steps (TodoWrite) or what it
  // reported (a checklist in myco message progress), at the top of the run,
  // ticked off as it goes. A report that is only the plan is not repeated
  // in the timeline.
  let plan: { items: PlanItem[]; at: string } | null = null;
  // Reports that carried the plan: what else they said, if anything.
  const planReports = new Map<string, string>();
  for (const r of onlyReports ? [] : rows) {
    if (r.kind !== "tool" || r.call.tool !== "TodoWrite") continue;
    const items = parsePlan(r.call.input || "");
    if (items && (!plan || (r.at || "") >= plan.at)) plan = { items, at: r.at || "" };
  }
  for (const p of reports) {
    const split = splitPlan(p.body);
    if (!split) continue;
    planReports.set(p.id, split.rest);
    if (!plan || p.created_at >= plan.at) plan = { items: split.items, at: p.created_at };
  }

  // As Claude Code and Codex show a run: what it says between steps is
  // text, in the open (what it reported with myco message progress too, by
  // time); each run of steps in between folds into one line ("跑了 3 条命令、
  // 改了 1 个文件") that opens to show them. The newest steps, while it runs,
  // say what it is doing now; at the very end, while it works, the mushroom.
  type Item = { at?: string; say?: { key: string; text: string; report?: boolean; when?: string; files?: Attachment[] }; ask?: Message; steer?: Message; row?: Row };
  const items: Item[] = onlyReports ? [] : shown.map((r) => ({ at: r.at, row: r }));
  for (const p of reports) {
    // The plan is the card at the top; what was said with it stays here.
    if (planReports.has(p.id) && !planReports.get(p.id)) continue;
    const body = planReports.get(p.id) || p.body;
    const it: Item = p.ask ? { at: p.created_at, ask: p }
      : { at: p.created_at, say: { key: p.id, text: body, report: true, when: p.created_at, files: p.attachments } };
    // after the last step made before it (steps without a time: at the end)
    let i = items.length;
    if (items.every((x) => x.at)) {
      const t = new Date(p.created_at).getTime();
      i = items.findIndex((x) => new Date(x.at!).getTime() > t);
      if (i < 0) i = items.length;
    }
    items.splice(i, 0, it);
  }
  for (const m of steerList) {
    const it: Item = { at: m.created_at, steer: m };
    let i = items.length;
    if (items.every((x) => x.at)) {
      const t = new Date(m.created_at).getTime();
      i = items.findIndex((x) => new Date(x.at!).getTime() > t);
      if (i < 0) i = items.length;
    }
    items.splice(i, 0, it);
  }
  type Report = { key: string; text: string; when: string; files?: Attachment[] };
  type Segment = { kind: "say"; key: string; text: string; delta?: boolean; streamed?: boolean }
    | { kind: "ask"; msg: Message }
    | { kind: "steer"; msg: Message }
    | { kind: "reports"; items: Report[] }
    | { kind: "steps"; rows: Row[] };
  const segments: Segment[] = [];
  for (const it of items) {
    if (it.ask) { segments.push({ kind: "ask", msg: it.ask }); continue; }
    if (it.steer) { segments.push({ kind: "steer", msg: it.steer }); continue; }
    if (it.say?.report) {
      const lastSeg = segments[segments.length - 1];
      const r = { key: it.say.key, text: it.say.text, when: it.say.when || "", files: it.say.files };
      if (lastSeg?.kind === "reports") lastSeg.items.push(r);
      else segments.push({ kind: "reports", items: [r] });
      continue;
    }
    if (it.say) { segments.push({ kind: "say", key: it.say.key, text: it.say.text }); continue; }
    const r = it.row!;
    if (r.kind === "text") {
      if (r.step.text?.trim()) segments.push({ kind: "say", key: r.key, text: r.step.text, delta: r.delta, streamed: r.streamed });
      continue;
    }
    // Thinking is part of the process: folded into the line of steps
    // ("想了一下、跑了 2 条命令"), there on a click, not grey prose in between.
    if (r.kind === "thinking" && !r.step.text?.trim()) continue;
    const lastSeg = segments[segments.length - 1];
    if (lastSeg?.kind === "steps") lastSeg.rows.push(r);
    else segments.push({ kind: "steps", rows: [r] });
  }
  // What you added while it worked is not part of its process: the steps
  // before it fold on their own line, your message stays in the open, and
  // the process after it goes on below (as a turn you interrupt reads in
  // Claude Code). Folding never hides what you said.
  const before: { segs: Segment[]; steer: Message }[] = [];
  let after: Segment[] = [];
  for (const seg of segments) {
    if (seg.kind === "steer") { before.push({ segs: after, steer: seg.msg }); after = []; } else after.push(seg);
  }
  // When the first part began: its first step (else the task).
  const partStart = (segs: Segment[]) => {
    for (const x of segs) {
      const t = x.kind === "steps" ? msOf(x.rows[0]?.at) : 0;
      if (t) return t;
    }
    return new Date(from || task.created_at).getTime() || 0;
  };
  const stepsIn = (segs: Segment[]) => segs.reduce((n, x) => n + (x.kind === "steps" ? x.rows.filter((r) => r.kind !== "text").length : 0), 0);
  const endsWithSay = after[after.length - 1]?.kind !== "steps";

  // Not started on this one yet: what is here goes on with the one before
  // (shown after your message, in time), and says so.
  const carryOn = !!borrow?.label && !ownEvents?.length && extra.length > 0;

  // The whole process folds into one line: "过程 · 6 步 · 1 分钟". Open
  // while it works (the newest few things, the rest behind one line),
  // folded once the answer is in. A click either way holds for this run.
  const foldable = !onlyReports && (before.length ? after.some((x) => x.kind === "steps") : steps > 0);
  const open = !foldable || (chosen ?? running);
  const toggleOpen = () => {
    const next = !open;
    processOpen.set(task.id, next);
    setChosen(next);
  };
  // Steps and thoughts, once each; what it is still writing is not a step.
  const stepCount = before.length ? stepsIn(after) : rows.filter((r) => r.kind !== "text").length;
  // The time: what it reported, or how long it has been at it.
  const began = new Date(turnSince).getTime() || 0;
  let ended: number;
  if (usage?.duration_ms) ended = began + usage.duration_ms;
  else if (!running && events?.length) ended = msOf(events[events.length - 1].at) || new Date(task.updated_at).getTime();
  else ended = running ? Date.now() : new Date(task.updated_at).getTime();
  const took = tookLine(ended - began);
  // While it runs, only the newest few things show; earlier ones fold into
  // one line above them. A question it waits on is never behind that line.
  const KEEP = 3;
  let keep: Set<number> | null = null;
  if (foldable && open && running && !showAll && after.length > KEEP) {
    keep = new Set<number>();
    for (let i = Math.max(0, after.length - KEEP); i < after.length; i++) keep.add(i);
    after.forEach((s, i) => {
      if (s.kind === "ask" && askOpen(s.msg)) keep!.add(i);
    });
  }
  const hidden = keep ? after.length - keep.size : 0;
  // Waiting on you: the card stays out even if the rest is folded.
  const waitAsk = after.filter((s): s is Extract<Segment, { kind: "ask" }> => s.kind === "ask" && askOpen(s.msg));

  // One piece of the process; last: the newest of the whole run.
  const renderSeg = (seg: Segment, last: boolean): React.ReactNode => (seg.kind === "say" ? (
            <Said key={seg.key} text={seg.text} delta={!!seg.delta} live={!!seg.delta && movingHere}>
              {/* What it says while you watch grows in; what was there, is. */}
              {/* (something newer after it: all of it at once) */}
              {seg.delta ? <Reveal body={seg.text} foldId={seg.key} streaming intervalMs={POLL_MS} onGrow={onGrow} cursor={movingHere} finish={!last || !movingHere} /> : !seg.streamed && sayGrows(seg.key) ? <Reveal body={seg.text} foldId={seg.key} finish={!last} onDone={() => grown.add(seg.key)} /> : <TranslatableBody id={seg.key} body={seg.text} />}
            </Said>
          ) : seg.kind === "steer" ? (
            <SteerBubble key={seg.msg.id} hubId={hubId} msg={seg.msg} />
          ) : seg.kind === "ask" ? (
            <AskCard key={seg.msg.id} hubId={hubId} ask={seg.msg} answer={answers?.get(seg.msg.id)}
              open={askOpen(seg.msg)} canAnswer={mayAnswer(seg.msg)} onAnswer={onAnswer && ((text, key) => onAnswer(text, ownerOf(seg.msg), seg.msg.id, key))}
              onLate={onLate && ((text, key) => onLate(seg.msg, text, key))} />
          ) : seg.kind === "reports" ? (
            // What it reported (myco message progress): a small timeline of its
            // own, quieter than the answer, each with when.
            <ol key={seg.items[0].key} className="trace-reports" aria-label={L("进展", "Progress")}>
              {seg.items.map((r, j) => (
                <li key={r.key} className={cn("trace-report", movingHere && last && j === seg.items.length - 1 && "is-latest")}>
                  <span className="trace-report-dot" aria-hidden />
                  <div className="trace-report-text">
                    <TranslatableBody id={r.key} body={r.text} files={filesFor(hubId, r.files)} />
                    {/* What it showed along the way: a screenshot, a draft
                        (less those its text already shows). */}
                    {(() => {
                      const rest = filesBelow(r.text, filesFor(hubId, r.files));
                      return rest.length > 0 ? <div className="trace-report-files"><MessageAttachments hubId={hubId} items={rest} /></div> : null;
                    })()}
                    <PageCards body={r.text} />
                  </div>
                  {r.when && <time className="trace-report-time" dateTime={r.when}>{clock(r.when)}</time>}
                </li>
              ))}
            </ol>
          ) : (
            <StepGroup key={seg.rows[0].key} onGrow={onGrow} rows={seg.rows} live={movingHere && last} since={turnSince} />
          ));

  return (
    <div className={cn("trace is-flow", movingHere && !asking && "is-live")} ref={body}>
      {mark}
      {carryOn && <div className="trace-carry">{L(E`接着做上一件：${borrow!.label}`, E`Still on the one before: ${borrow!.label}`)}</div>}
      {/* The plan is not part of the process: it stays at the top, always
          out, whether the steps below it are folded or not. */}
      {plan && <PlanCard items={plan.items} live={moving} />}
      {onPlan && <PlanReport id={`${task.id}\u0000${from || ""}`} taskId={task.id} plan={plan} onPlan={onPlan} />}
      {before.map((part, k) => (
        <EarlierSteps key={part.steer.id} steps={stepsIn(part.segs)}
          took={tookLine(new Date(part.steer.created_at).getTime() - (k ? new Date(before[k - 1].steer.created_at).getTime() : partStart(part.segs)))}
          waiting={part.segs.filter((x): x is Extract<Segment, { kind: "ask" }> => x.kind === "ask" && askOpen(x.msg)).map((x) => renderSeg(x, false))}>
          {part.segs.map((seg) => renderSeg(seg, false))}
          <SteerBubble hubId={hubId} msg={part.steer} />
        </EarlierSteps>
      ))}
      {foldable && (
        <button type="button" className="trace-head trace-fold" onClick={toggleOpen} aria-expanded={open}>
          {/* Folded, its own line shows it is still working; open, the steps do. */}
          {movingHere && !asking && !open ? <Mushroom /> : <ChevronRight className="trace-chev" />}
          <span className="trace-title">{stepCount > 0
            ? L(E`过程 · ${stepCount} 步 · ${took}`, E`Steps · ${stepCount} · ${took}`)
            : L(E`过程 · ${took}`, E`Steps · ${took}`)}</span>
        </button>
      )}
      {!open && waitAsk.map((seg) => (
        <AskCard key={seg.msg.id} hubId={hubId} ask={seg.msg} answer={answers?.get(seg.msg.id)}
          open canAnswer={mayAnswer(seg.msg)} onAnswer={onAnswer && ((text, key) => onAnswer(text, ownerOf(seg.msg), seg.msg.id, key))}
          onLate={onLate && ((text, key) => onLate(seg.msg, text, key))} />
      ))}
      {open && (
        <>
          {hidden > 0 && (
            <button type="button" className="trace-head trace-more" onClick={() => setShowAll(true)} aria-expanded={false}>
              <ChevronRight className="trace-chev" />
              <span className="trace-title">{L(E`更早的 ${hidden} 段`, E`${hidden} earlier`)}</span>
            </button>
          )}
          {after.map((seg, i) => (!keep || keep.has(i)) && renderSeg(seg, i === after.length - 1))}
          {phaseLabel ? atWork : movingHere && !asking && endsWithSay && (
            <div className="trace-head trace-wait">
              <Mushroom />
              <span key={waiting || verb} className="trace-title is-shimmer is-verb">{waiting || verb}</span>
              <Elapsed since={turnSince} className="trace-usage" />
            </div>
          )}
        </>
      )}
      {!open && phaseLabel && atWork}
      {usageText && !onUsage && <div className="trace-foot">{usageText}</div>}
    </div>
  );
}

/** What it said between its steps: markdown. A long one shows its first
 *  lines, fading out, with 展开全文 under it; it is held short only when it
 *  really runs past (measured, not counted in newlines: a cut with nothing
 *  to say so read as text lost). Thinking reads the same way. */
function Said({ text, delta, live, children }: {
  text: string; delta: boolean; live: boolean; children: React.ReactNode;
}) {
  const [open, setOpen] = useState(false);
  const [over, setOver] = useState(true);
  const box = useRef<HTMLDivElement>(null);
  const long = text.trim().split("\n").length > 6 || text.length > 480;
  const held = long && !live && !open;
  useEffect(() => {
    const el = box.current;
    if (!held || !el) return;
    const check = () => setOver(el.scrollHeight > el.clientHeight + 2);
    check();
    const ro = new ResizeObserver(check);
    ro.observe(el);
    for (const c of Array.from(el.children)) ro.observe(c);
    return () => ro.disconnect();
  }, [held, text]);
  const clamp = held && over;
  return (
    <>
      <div ref={box} className={cn("trace-say", delta && "trace-delta", held && "is-long", clamp && "is-clamped")}
        title={clamp ? L("点开看全文", "Show all of it") : undefined}
        onClick={clamp ? () => setOpen(true) : undefined}>
        {children}
      </div>
      {clamp && (
        <button type="button" className="trace-say-more" onClick={() => setOpen(true)}>
          {L("展开全文", "Show all")}<ChevronRight />
        </button>
      )}
    </>
  );
}

function clock(iso: string): string {
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return "";
  return d.toLocaleTimeString(locale(), { hour: "2-digit", minute: "2-digit", hour12: false });
}

/** A run of steps between two things it said: one line, open to see them.
 *  The newest, while it runs, says what it is doing now. */
/** The steps before something you added while it worked: folded on their
 *  own line (a question waiting on you stays out), then your message,
 *  always in the open. */
function EarlierSteps({ steps, took, waiting, children }: {
  steps: number; took: string; waiting: React.ReactNode[]; children: [React.ReactNode, React.ReactNode];
}) {
  const [open, setOpen] = useState(false);
  const [segs, steer] = children;
  return (
    <>
      {steps > 0 && (
        <button type="button" className="trace-head trace-fold" onClick={() => setOpen((o) => !o)} aria-expanded={open}>
          <ChevronRight className="trace-chev" />
          <span className="trace-title">{L(E`过程 · ${steps} 步 · ${took}`, E`Steps · ${steps} · ${took}`)}</span>
        </button>
      )}
      {(open || steps === 0) ? segs : waiting}
      {steer}
    </>
  );
}

/** Something you added to the task, where you sent it in the run. */
function SteerBubble({ hubId, msg }: { hubId: string; msg: Message }) {
  return (
    <div className="conv-msg is-me trace-steer" data-msg={msg.id}>
      <div className="conv-bubble">
        {msg.unreadable
          ? <span className="conv-unreadable">{L("已加密，只有双方的主人能看", "Encrypted: only the owners of both sides can read it")}</span>
          : <MessageContent body={msg.body} files={filesFor(hubId, msg.attachments)} />}
        {(() => {
          const rest = msg.unreadable ? msg.attachments || [] : filesBelow(msg.body, filesFor(hubId, msg.attachments));
          return rest.length > 0 ? <MessageAttachments hubId={hubId} items={rest} /> : null;
        })()}
      </div>
    </div>
  );
}

/** A run of steps. Past, it folds to one line (what it did); a click
 *  opens them. In hand, its line is the step being taken (the mushroom,
 *  the time), and the steps it took before it are listed above that line,
 *  the newest few with the rest behind one line, so the tool calls show as
 *  they happen; a click on the line folds them away (or back). */
function StepGroup({ rows, live, since, onGrow }: { rows: Row[]; live: boolean; since: string; onGrow?: () => void }) {
  const [chosen, setChosen] = useState<boolean | null>(null);
  const [all, setAll] = useState(false);
  const last = rows[rows.length - 1];
  const doing = !last ? L("正在处理", "Working")
    : last.kind === "tool" ? `${toolLabel(last.call.tool)} ${(last.call.input || "").split("\n")[0]}`.trim()
    : last.kind === "thinking" ? last.delta ? L("正在想…", "Thinking…") : L("正在思考", "Thinking")
    : L("正在处理", "Working");
  const head = live ? doing : summaryOf(rows) || L("过程", "Steps");
  // In hand: the steps before the one its line names; opened by hand, that
  // one too (to read what it is thinking as it goes).
  const said = rows.filter((r) => r.kind !== "text" || !!r.step.text);
  const before = live ? (chosen ? said : said.filter((r) => r !== last)) : [];
  const open = chosen ?? (live && before.length > 0);
  const KEEP = 5;
  const cut = live && !all && before.length > KEEP ? before.length - KEEP : 0;
  const line = (
    <button type="button" className="trace-head" onClick={() => setChosen(!open)} aria-expanded={open}>
      {live ? <Mushroom /> : <ChevronRight className="trace-chev" />}
      <span className={cn("trace-title", live && "is-shimmer")}>{head}</span>
      {live && <Elapsed since={since} className="trace-usage" />}
    </button>
  );
  if (live) {
    return (
      <div className={cn("trace-group is-live", open && before.length > 0 && "is-open")}>
        {open && before.length > 0 && (
          <div className="trace-body is-before" data-testid="trace-live-steps">
            {cut > 0 && (
              <button type="button" className="trace-line trace-earlier" onClick={() => setAll(true)}>
                <ChevronRight className="trace-chev" />
                <span className="trace-name">{L(E`更早的 ${cut} 步`, E`${cut} earlier steps`)}</span>
              </button>
            )}
            {before.slice(cut).map((r) => <TraceRow key={r.key} row={r} live={live} onGrow={onGrow} />)}
          </div>
        )}
        {line}
      </div>
    );
  }
  return (
    <div className={cn("trace-group", open && "is-open")}>
      {line}
      {open && (
        <div className="trace-body">
          {rows.map((r) => <TraceRow key={r.key} row={r} live={live} onGrow={onGrow} />)}
        </div>
      )}
    </div>
  );
}

function TraceRow({ row, live, onGrow }: { row: Row; live: boolean; onGrow?: () => void }) {
  const [open, setOpen] = useState(false);
  if (row.kind === "thinking") {
    return (
      <div className={cn("trace-row is-thinking", open && "is-open")}>
        <button type="button" className="trace-line" onClick={() => setOpen((o) => !o)}>
          <Brain /><span className="trace-name">{L("思考", "Thinking")}</span>
          {!open && row.step.text && <span className="trace-arg">{row.step.text.split("\n")[0]}</span>}
        </button>
        {open && row.step.text && <div className="trace-detail is-prose">{row.delta ? <Reveal body={row.step.text} streaming intervalMs={POLL_MS} plain onGrow={onGrow} /> : row.step.text}</div>}
      </div>
    );
  }
  if (row.kind === "text") {
    return row.step.text ? <div className="trace-row is-text">{row.step.text}</div> : null;
  }
  if (row.kind === "error") {
    return <div className="trace-row is-error"><X />{row.step.text}</div>;
  }
  const tool = row as Extract<Row, { kind: "tool" }>;
  const Icon = toolIcon(tool.call.tool);
  const r = tool.result;
  return (
    <div className={cn("trace-row is-tool", open && "is-open", r?.failed && "is-failed")}>
      <button type="button" className="trace-line" onClick={() => setOpen((o) => !o)} disabled={!r?.output && !tool.call.input}>
        <Icon />
        <span className="trace-name">{toolLabel(tool.call.tool)}</span>
        {tool.call.input && <span className="trace-arg mono">{tool.call.input.split("\n")[0]}</span>}
        <span className="trace-state">
          {r ? (r.failed ? <X className="is-bad" /> : null) : live ? <Loader2 className="trace-spin" /> : null}
        </span>
      </button>
      {open && (
        <div className="trace-detail">
          {tool.call.input && tool.call.input.includes("\n") && <pre className="trace-pre">{tool.call.input}</pre>}
          {r?.output ? <pre className="trace-pre">{r.output}</pre> : <div className="trace-note">{L("没有输出", "No output")}</div>}
        </div>
      )}
    </div>
  );
}

/** Tells the chat the plan shown here (and that it is gone, when this run
 *  is no longer drawn). */
function PlanReport({ id, taskId, plan, onPlan }: {
  id: string; taskId: string; plan: { items: PlanItem[]; at: string } | null;
  onPlan: (key: string, taskId: string, plan: { items: PlanItem[]; at: string } | null) => void;
}) {
  const sig = plan ? JSON.stringify(plan) : "";
  const cb = useRef(onPlan);
  cb.current = onPlan;
  useEffect(() => { cb.current(id, taskId, sig ? JSON.parse(sig) : null); }, [id, taskId, sig]);
  useEffect(() => () => cb.current(id, taskId, null), [id, taskId]);
  return null;
}

/** The plan: a short list being ticked off. Done items are checked and
 *  struck through; the one in hand is marked while it runs. */
export function PlanCard({ items, live }: { items: PlanItem[]; live: boolean }) {
  const done = items.filter((x) => x.state === "done").length;
  return (
    <div className="trace-plan">
      <div className="trace-plan-head">
        <span>{L("计划", "Plan")}</span>
        <span className="trace-plan-count">{L(E`${done} / ${items.length} 完成`, E`${done} of ${items.length} done`)}</span>
      </div>
      <ul className="trace-plan-list">
        {items.map((x, i) => (
          <li key={`${x.text}:${items.slice(0, i).filter((item) => item.text === x.text).length}`} className={cn("trace-plan-item", `is-${x.state}`, live && x.state === "doing" && "is-live")}>
            <span className="trace-plan-box" aria-hidden><Check /></span>
            <span className="trace-plan-text">{x.text}</span>
          </li>
        ))}
      </ul>
    </div>
  );
}
