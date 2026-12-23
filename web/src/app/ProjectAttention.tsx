import { useEffect, useRef, useState, type ReactNode } from "react";
import { ChevronDown, CircleHelp, KeyRound, ShieldQuestion, TriangleAlert } from "lucide-react";
import type { Approval, Message } from "@/api";
import type { TaskWaitingItem } from "@/lib/task-waiting";
import type { TaskOrigin } from "@/app/ConversationDetail";
import type { AgentRow } from "@/app/types";
import { AskCard, parseAsk } from "@/app/AskCard";
import { isSecretApproval, SecretApprovalCard, useSecretApprovals } from "@/app/SecretApprovalCard";
import { ApprovalStrip } from "@/app/Superagent";
import { Avatar } from "@/app/persona";
import { nodeName } from "@/app/nodes";
import { useContextMenu } from "@/app/ContextMenu";
import { ErrorText } from "@/app/dialogs";
import { ApiError, appApi, isOldHub } from "@/appapi";
import { E, L } from "@/lib/i18n";
import { cn } from "@/lib/utils";

function waitingFor(since: string, now: number): string {
  const seconds = Math.max(0, Math.floor((now - Date.parse(since)) / 1000));
  if (!Number.isFinite(seconds)) return L("等待中", "Waiting");
  if (seconds < 60) return L("刚开始等待", "Just started waiting");
  const minutes = Math.floor(seconds / 60);
  if (minutes < 60) return L(E`已等 ${minutes} 分钟`, E`Waiting ${minutes} min`);
  const hours = Math.floor(minutes / 60);
  if (hours < 48) return L(E`已等 ${hours} 小时`, E`Waiting ${hours} h`);
  const days = Math.floor(hours / 24);
  return L(E`已等 ${days} 天`, E`Waiting ${days} d`);
}

/** Presentation data from the Hub's attention query; never inferred from a
 * partial conversation history or a pending-approvals list in the browser. */
export interface AttentionEntry {
  id: string;
  kind: "ask" | "approval" | "secret";
  agent: string;
  since: string;
  summary: string;
  task: TaskOrigin;
  questionId?: string;
  approvalId?: string;
  encrypted?: boolean;
  agentLabel?: string;
}
type AttentionPage = { items: AttentionEntry[]; truncated: boolean };

function entryOf(item: TaskWaitingItem): AttentionEntry {
  return { id: item.id, kind: item.kind === "question" ? "ask" : item.kind, agent: item.agent?.name || item.to,
    agentLabel: item.agent?.display_name, since: item.since, summary: item.summary, questionId: item.question_id,
    approvalId: item.approval_id, encrypted: item.encrypted,
    task: { id: item.task_id, thread_id: item.thread_id, from: item.from, to: item.to } };
}

export function ProjectAttention({ hubId, project, place, ...props }: {
  hubId: string; project: string; rows: AgentRow[]; now: number;
  /** "head": a button among a conversation header's tools, its items in a
   *  panel under it; "page": a section of the project page. */
  place: "head" | "page";
  onOpenTask: (task: TaskOrigin) => void;
  onOpenConversation: (task: TaskOrigin) => void;
}) {
  return <ProjectAttentionPanel key={`${hubId}/${project}`} hubId={hubId} project={project} place={place} rows={props.rows} now={props.now}
    query={async (signal) => { const result = await appApi.taskWaiting(hubId, project, undefined, 100, signal); return { items: result.items.map(entryOf), truncated: result.truncated }; }}
    onAnswer={async (item, text, key) => { if (!item.questionId) throw new Error(L("问题已发生变化", "The question changed")); await appApi.answerQuestion(hubId, item.task.id, item.questionId, text, key); }}
    onOpenTask={(item) => props.onOpenTask(item.task)} onOpenConversation={(item) => props.onOpenConversation(item.task)} />;
}

/** One bounded read at a time; changing projects cancels old reads. The
 * callback is a ref because the parent has a one-second display clock. */
export function useProjectAttention(hub: string, project: string, query: (signal: AbortSignal) => Promise<AttentionPage>) {
  const key = `${hub}\u0000${project}`;
  const [state, setState] = useState<{ key: string; items: AttentionEntry[]; truncated: boolean; loading: boolean; error?: unknown; unsupported?: boolean }>({ key, items: [], truncated: false, loading: true });
  const latest = useRef(query); latest.current = query;
  const reload = useRef<() => Promise<AttentionEntry[] | undefined>>(async () => undefined);
  useEffect(() => {
    let live = true;
    let unsupported = false;
    let active: AbortController | undefined;
    const load = async (force = false) => {
      if (!live) return;
      if (active && !force) return;
      active?.abort();
      const controller = new AbortController(); active = controller;
      try {
        const result = await latest.current(controller.signal);
        if (live && !controller.signal.aborted) {
          unsupported = false;
          setState({ key, ...result, loading: false });
          return result.items;
        }
      } catch (error) {
        if (live && !controller.signal.aborted) {
          unsupported = isOldHub(error) || error instanceof ApiError && error.status === 404 && /no such route|unknown (?:route|endpoint)/i.test(error.message);
          setState((old) => ({ key, items: old.key === key ? old.items : [], truncated: old.key === key && old.truncated, loading: false,
            error: unsupported ? undefined : error, unsupported }));
        }
      } finally { if (active === controller) active = undefined; }
    };
    reload.current = () => {
      if (live) setState((old) => ({ ...old, loading: true }));
      return load(true);
    };
    setState({ key, items: [], truncated: false, loading: true });
    void load();
    const timer = window.setInterval(() => { if (!unsupported && document.visibilityState === "visible") void load(); }, 4000);
    const focus = () => void load();
    window.addEventListener("focus", focus);
    return () => { live = false; active?.abort(); window.clearInterval(timer); window.removeEventListener("focus", focus); };
  }, [hub, project, key]);
  return { ...(state.key === key ? state : { key, items: [], truncated: false, loading: true, error: undefined, unsupported: false }), refresh: () => reload.current() };
}

export function ProjectAttentionPanel({ hubId, project, place, query, onAnswer, ...props }: {
  hubId: string; project: string; place: "head" | "page"; query: (signal: AbortSignal) => Promise<AttentionPage>;
  rows: AgentRow[]; now: number;
  onAnswer: (item: AttentionEntry, text: string, key: string) => Promise<void>;
  onOpenTask: (item: AttentionEntry) => void;
  onOpenConversation: (item: AttentionEntry) => void;
}) {
  const state = useProjectAttention(hubId, project, query);
  const failed = !!state.error && <div className="project-attention-failed" role="alert"><ErrorText error={state.error} />
    <button type="button" className="app-kv-link" disabled={state.loading} onClick={() => void state.refresh()}>{L("重试", "Retry")}</button></div>;
  const list = state.items.length > 0 && <ProjectAttentionList {...props} hubId={hubId} items={state.items} truncated={state.truncated}
    onAnswer={async (item, text, key) => { try { await onAnswer(item, text, key); } finally { await state.refresh(); } }} onHandled={() => void state.refresh()} />;
  if (place === "head") return <AttentionButton count={state.items.length} truncated={state.truncated} failed={failed}>{list}</AttentionButton>;
  if (state.unsupported) return <p className="project-attention-section secret-note">{L("工作区需升级后才能显示待处理事项。", "Update this workspace to see what needs you.")}</p>;
  if (!list && !failed) return null;
  return <section className="app-group project-attention-section" data-testid="project-attention" aria-label={L("等你处理", "Needs you")}>
    <div className="app-group-title"><span className="name">{L("等你处理", "Needs you")}</span>{list && <span>{countText(state.items.length, state.truncated)}</span>}</div>
    {failed}
    {list && <div className="app-list">{list}</div>}
  </section>;
}

function countText(n: number, truncated: boolean): string {
  return `${n}${truncated ? "+" : ""}`;
}

/** Nothing waiting: nothing in the header. Otherwise a button saying how
 * many, and under it the panel to handle them in. The panel only hides when
 * closed: a half-written answer is still there when it opens again. */
function AttentionButton({ count, truncated, failed, children }: { count: number; truncated: boolean; failed: ReactNode; children: ReactNode }) {
  const [open, setOpen] = useState(false);
  const button = useRef<HTMLButtonElement>(null);
  const panel = useRef<HTMLDivElement>(null);
  const any = count > 0 || !!failed;
  useEffect(() => { if (!any) setOpen(false); }, [any]);
  useEffect(() => {
    if (!open) return;
    // (a menu or picture opened from the panel sits on the page's own layer)
    const above = () => document.querySelector(".conv-menu, .app-portal[role=dialog], .app-modal");
    const down = (e: MouseEvent) => {
      const at = e.target as Element;
      if (!panel.current?.contains(at) && !button.current?.contains(at) && !at.closest?.(".app-portal") && !above()) setOpen(false);
    };
    const key = (e: KeyboardEvent) => {
      if (e.key !== "Escape" || e.isComposing || above()) return;
      e.preventDefault(); e.stopPropagation();
      setOpen(false); button.current?.focus();
    };
    window.addEventListener("mousedown", down);
    window.addEventListener("keydown", key, true);
    return () => { window.removeEventListener("mousedown", down); window.removeEventListener("keydown", key, true); };
  }, [open]);
  if (!any) return null;
  const n = countText(count, truncated);
  const label = count > 0 ? L(E`${n} 件等你处理`, E`${n} waiting on you`) : L("待处理事项没读到", "Couldn't check what needs you");
  return <>
    <button ref={button} type="button" className={cn("app-btn project-attention-button", open && "is-open")} data-testid="project-attention-button"
      aria-expanded={open} aria-haspopup="dialog" title={label} aria-label={label} onClick={() => setOpen((o) => !o)}>
      {count > 0 ? <><span className="dot pending" aria-hidden />{label}</> : <TriangleAlert />}
    </button>
    <div ref={panel} className="project-attention" data-testid="project-attention" role="dialog" aria-label={L("等你处理", "Needs you")} hidden={!open}>
      {failed}
      {children}
    </div>
  </>;
}

export function ProjectAttentionList({ hubId, items, truncated, rows, now, onAnswer, onHandled, onOpenTask, onOpenConversation }: {
  hubId: string; items: AttentionEntry[]; truncated: boolean; rows: AgentRow[]; now: number;
  onAnswer: (item: AttentionEntry, text: string, key: string) => Promise<void>;
  onHandled: () => void;
  onOpenTask: (item: AttentionEntry) => void;
  onOpenConversation: (item: AttentionEntry) => void;
}) {
  // The only one waiting is open from the start: there is nothing to pick.
  const [expanded, setExpanded] = useState<AttentionEntry | undefined>(items.length === 1 ? items[0] : undefined);
  const menu = useContextMenu();
  const actions = (item: AttentionEntry) => [
    ...(item.task ? [{ label: L("查看任务", "Open task"), onSelect: () => onOpenTask(item) }] : []),
    { label: L("打开会话", "Open conversation"), onSelect: () => onOpenConversation(item) },
  ];
  return <>
    {truncated && <p className="secret-note project-attention-note">{L("先显示最早的事项；处理后会显示更多。", "Showing the oldest items first; more appear as you handle them.")}</p>}
    {items.map((item) => {
      const row = rows.find((r) => r.hub.id === hubId && r.st.agent.name === item.agent);
      const who = row ? nodeName(row.st.agent, row.hub) : item.agentLabel || item.agent;
      const open = expanded?.id === item.id || !!item.task && item.kind === "ask" && expanded?.kind === "ask" && expanded.task?.id === item.task.id;
      const form = open && expanded?.kind === "ask" ? expanded : item;
      const changed = open && item.kind === "ask" && form.questionId !== item.questionId;
      const Kind = item.kind === "ask" ? CircleHelp : item.kind === "secret" ? KeyRound : ShieldQuestion;
      const summary = item.encrypted ? L("加密的请求", "Encrypted request") : parseAsk(item.summary).question.split("\n").find((x) => x.trim()) || item.summary;
      return <div key={item.kind === "ask" && item.task ? `ask:${item.task.id}` : item.id} className={cn("project-attention-item", open && "is-open")} data-attention={item.id} data-attention-kind={item.kind} onContextMenu={(e) => menu.open(e, actions(item))}>
        <button type="button" className="app-row project-attention-toggle" onClick={() => setExpanded(open ? undefined : item)} aria-expanded={open} aria-controls={`attention-${item.id}`}>
          {row ? <Avatar agent={row.st.agent} size={24} badge={false} /> : <span className="project-attention-kind"><Kind /></span>}
          <span className="app-row-main">
            <span className="project-attention-who"><span className="app-row-title">{who}</span><span className="project-attention-age" title={new Date(item.since).toLocaleString()}>{waitingFor(item.since, now)}</span></span>
            {!open && <span className="app-row-sub"><span className="txt">{summary}</span></span>}
          </span>
          <ChevronDown className={cn("project-attention-chevron", open && "is-open")} />
        </button>
        {open && <div id={`attention-${item.id}`} className="project-attention-detail">
          {changed && <p className="secret-note" role="status"><span data-testid="attention-question-changed">{L("问题已更新，你的回答草稿仍留在原问题下。", "The question changed. Your draft stays with the original question.")}</span> <button type="button" className="app-kv-link" onClick={() => setExpanded(item)}>{L("查看新问题", "Review new question")}</button></p>}
          <AttentionDetail key={item.kind === "ask" ? form.questionId : item.approvalId} hubId={hubId} item={form} who={who} now={now} blocked={changed} onAnswer={onAnswer} onHandled={onHandled} />
          <div className="project-attention-links">{item.task && <button type="button" className="app-kv-link" onClick={() => onOpenTask(item)}>{L("查看任务", "Open task")}</button>}
            <button type="button" className="app-kv-link" onClick={() => onOpenConversation(item)}>{L("打开会话", "Open conversation")}</button></div>
        </div>}
      </div>;
    })}
    {menu.element}
  </>;
}

function AttentionDetail({ hubId, item, who, now, blocked, onAnswer, onHandled }: {
  hubId: string; item: AttentionEntry; who: string; now: number; blocked: boolean;
  onAnswer: (item: AttentionEntry, text: string, key: string) => Promise<void>; onHandled: () => void;
}) {
  const [state, setState] = useState<{ ask?: Message; approval?: Approval; error?: unknown; loading: boolean }>({ loading: true });
  const [retry, setRetry] = useState(0);
  useEffect(() => {
    const controller = new AbortController();
    setState({ loading: true });
    void (async () => {
      try {
        if (item.kind === "ask") {
          const result = await appApi.thread(hubId, item.task.thread_id, undefined, controller.signal);
          const task = result.messages.find((m) => m.id === item.task.id);
          const ask = result.messages.find((m) => m.id === item.questionId && m.ask);
          if (!task || !ask || task.asking !== ask.id || task.to !== item.task.to || task.from !== item.task.from)
            throw new Error(L("这个问题已发生变化，请重新查看待处理事项。", "This question changed. Check the pending items again."));
          if (ask.unreadable || task.unreadable) throw new Error(L("这台电脑无法读取这个问题，请在能读取它的电脑上打开会话。", "This computer cannot read the question. Open the conversation on a computer that can."));
          if (!controller.signal.aborted) setState({ loading: false, ask });
        } else {
          const approval = await appApi.approval(hubId, item.approvalId!, controller.signal);
          if (approval.agent !== item.agent) throw new Error(L("请求已发生变化，请重新查看待处理事项。", "The request changed. Check the pending items again."));
          if (!controller.signal.aborted) setState({ loading: false, approval });
        }
      } catch (error) { if (!controller.signal.aborted) setState({ loading: false, error }); }
    })();
    return () => controller.abort();
  }, [hubId, item.kind, item.task.id, item.task.from, item.task.to, item.task.thread_id, item.questionId, item.approvalId, retry]);
  if (state.loading) return <div className="secret-status" role="status"><span className="app-spinner" />{L("加载中…", "Loading…")}</div>;
  if (state.error) return <><ErrorText error={state.error} /><button type="button" className="app-kv-link" onClick={() => setRetry((n) => n + 1)}>{L("重试", "Retry")}</button></>;
  if (state.ask) return <AskCard hubId={hubId} ask={state.ask} open canAnswer blocked={blocked} onAnswer={(text, key) => onAnswer(item, text, key)} />;
  if (state.approval) return isSecretApproval(state.approval)
    ? <AttentionSecret hubId={hubId} approval={state.approval} who={who} now={now} onHandled={onHandled} />
    : <ApprovalStrip hubId={hubId} agent={item.agent} name={who} approval={state.approval} onHandled={onHandled} />;
  return null;
}

function AttentionSecret({ hubId, approval, who, now, onHandled }: { hubId: string; approval: Approval; who: string; now: number; onHandled: () => void }) {
  const state = useSecretApprovals(hubId, approval.agent, true);
  const current = state.items.find((a) => a.id === approval.id) || approval;
  return <SecretApprovalCard hubId={hubId} approval={current} secret={state.secrets.find((s) => s.approval_id === approval.id)} who={who} now={now}
    onHandled={(a, commands) => { state.handled(a, commands); onHandled(); }} onCheck={async () => (await state.retry())?.find((a) => a.id === approval.id)} />;
}
