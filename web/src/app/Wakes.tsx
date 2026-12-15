import { useCallback, useEffect, useId, useRef, useState } from "react";
import { ChevronDown, ChevronRight, Clock, History, MessageSquare, MoreHorizontal, Pause, Pencil, Play, Trash2, Zap } from "lucide-react";
import { appApi, errorMessage } from "@/appapi";
import type { Automation, AutomationRun, Wake, WakeBusy, WakeInput, WakeTask } from "@/api";
import { automationBy, automationWhen, openAutomation } from "@/app/automationsOf";
import { L, E } from "@/lib/i18n";
import { ConfirmDialog, Modal } from "@/app/dialogs";
import type { MenuItem } from "@/app/ContextMenu";
import { useContextMenu } from "@/app/ContextMenu";
import { describe, fromCron, localZone, soonLabel, toCron } from "@/app/schedule";
import { MarkdownField } from "@/app/MarkdownField";
import { ScheduleEditor, createScheduleDraft, scheduleEvery } from "@/app/ScheduleEditor";

export function useWakes(hubId: string, agent: string) {
  const [list, setList] = useState<Wake[]>([]);
  const [supported, setSupported] = useState(true);
  const generation = useRef(0);
  const absent = useRef(false);
  const request = useRef(0);
  const refresh = useCallback(async () => {
    if (absent.current) return;
    const gen = generation.current, seq = ++request.current;
    try { const r = await appApi.wakes(hubId, agent); if (gen === generation.current && seq === request.current) setList(r.wakes || []); }
    catch (e) { if (gen === generation.current && ["unsupported", "not_found"].includes((e as { code?: string }).code || "")) { absent.current = true; setSupported(false); } }
  }, [hubId, agent]);
  useEffect(() => {
    generation.current++; absent.current = false; setList([]); setSupported(true); void refresh();
    const timer = window.setInterval(() => void refresh(), 5000);
    return () => { generation.current++; window.clearInterval(timer); };
  }, [refresh]);
  return { list, supported, refresh };
}
const conditionState = (w: Wake) => w.waiting_reason === "waiting_for_runner" ? L("等待 runner", "Waiting for runner") : w.waiting_reason === "policy_off" ? L("策略已关闭", "Policy is off") : w.waiting_reason === "not_started" ? L("尚未开始", "Not started") : w.waiting_reason === "unavailable" ? L("条件不可用", "Condition unavailable") : "";
/** Why a run was put off, in words ("" when it gives no reason we know). */
const skipWords = (reason: string) => reason === "busy" ? L("等它忙完", "Waiting until idle")
  : reason === "quota" ? L("等待额度恢复", "Waiting for quota")
    : reason === "policy off" ? L("策略已关闭", "Policy is off")
      : reason === "daily limit" ? L("达到每日唤醒上限", "Daily wakeup limit reached")
        : reason === "expired" ? L("已过期", "Expired") : "";
function deferredState(w: Wake) {
  if (w.last_run?.outcome !== "skipped") return "";
  const reason = w.last_skip_reason || w.last_run.error?.replace(/^skipped: /, "") || "";
  const label = skipWords(reason) || L("唤醒已推迟", "Wakeup deferred");
  const count = Math.max(1, w.skipped_count || 0);
  return `${label} · ${count === 1 ? L("已推迟 1 次", "Deferred once") : L(E`已推迟 ${count} 次`, E`Deferred ${count} times`)}`;
}
/** A wake's moment in the App's language: 今天 07:00, 明天 07:00, 12月5日 07:00. */
const when = (iso?: string) => {
  const t = iso ? Date.parse(iso) : NaN;
  return Number.isFinite(t) ? soonLabel(new Date(t), new Date()) : "";
};
/** How often or when it wakes, in words; the zone only when it is not this computer's. */
const scheduleOf = (w: Wake) => w.cmd ? conditionInterval(w.every_sec)
  : w.cron ? ((w.tz || "UTC") !== localZone() ? `${describe(w.cron)} · ${w.tz || "UTC"}` : describe(w.cron))
    : w.at ? L(E`一次 · ${when(w.at)}`, E`Once · ${when(w.at)}`) : "";

function conditionInterval(seconds = 0) {
  if (seconds >= 3600 && seconds % 3600 === 0) return L(E`每 ${seconds / 3600} 小时检查条件`, E`Check condition every ${seconds / 3600} hr`);
  if (seconds >= 60) return L(E`每 ${Number((seconds / 60).toFixed(2))} 分钟检查条件`, E`Check condition every ${Number((seconds / 60).toFixed(2))} min`);
  return L(E`每 ${seconds} 秒检查条件`, E`Check condition every ${seconds} sec`);
}

/** Long-lived wake settings belong in the header, apart from live work. */
export function WakeButton({ wakes, automations = [], onClick }: { wakes: Wake[]; automations?: Automation[]; onClick: () => void }) {
  const tooltipId = useId();
  if (!wakes.length && !automations.length) return null;
  if (!wakes.length) return <AutomationsButton automations={automations} onClick={onClick} />;
  const enabled = wakes.filter((w) => w.enabled);
  const next = enabled.map((w) => w.next_run_at).filter((at): at is string => !!at && Number.isFinite(Date.parse(at))).sort((a, b) => Date.parse(a) - Date.parse(b))[0];
  const status = !enabled.length ? L("已全部暂停", "All paused") : next ? L(E`下次 ${when(next)}`, E`Next ${when(next)}`) : L("等待下次唤醒", "Waiting for the next wakeup");
  const count = wakes.length === 1 ? L(E`1 个定时唤醒 · ${status}`, E`1 wakeup · ${status}`) : L(E`${wakes.length} 个定时唤醒 · ${status}`, E`${wakes.length} wakeups · ${status}`);
  const label = wakes.length === 1 && wakes[0].cron ? `${count} · ${describe(wakes[0].cron)}` : count;
  const warning = enabled.some((w) => !!w.cmd && !!w.waiting_reason && w.waiting_reason !== "paused");
  const shown = wakes.slice(0, 4);
  // One hover card (no title attribute: the system's own tooltip would show beside it).
  return <button type="button" className="app-btn app-btn-plain conv-head-find wake-head-button" data-testid="wake-open" aria-label={label} aria-describedby={tooltipId} aria-haspopup="dialog" onClick={onClick}>
    <Clock /><span>{wakes.length}</span>{warning && <span className="dot is-warn wake-warning" data-testid="wake-warning" aria-hidden="true" />}
    <span role="tooltip" id={tooltipId} className="wake-tooltip">
      <span className="wake-tip-head">{count}</span>
      {shown.map((w) => <span key={w.id} className={`wake-tip-row${w.enabled ? "" : " is-off"}`}>
        <span className="wake-tip-name">{w.name || L("定时唤醒", "Wakeup")}</span>
        <span className="wake-tip-meta">{[scheduleOf(w), !w.enabled ? L("已暂停", "Paused") : w.next_run_at ? L(E`下次 ${when(w.next_run_at)}`, E`Next ${when(w.next_run_at)}`) : ""].filter(Boolean).join(" · ")}</span>
      </span>)}
      {wakes.length > shown.length && <span className="wake-tip-more">{L(E`还有 ${wakes.length - shown.length} 个`, E`${wakes.length - shown.length} more`)}</span>}
      <span className="wake-tip-foot">{L("点击管理", "Click to manage")}</span>
    </span>
  </button>;
}

/** No wakeups, but automations send it tasks: the same clock, saying so. */
function AutomationsButton({ automations, onClick }: { automations: Automation[]; onClick: () => void }) {
  const tooltipId = useId();
  const on = automations.filter((a) => a.enabled);
  const next = on.map((a) => a.next_run_at).filter((at): at is string => !!at && Number.isFinite(Date.parse(at))).sort((a, b) => Date.parse(a) - Date.parse(b))[0];
  const status = !on.length ? L("已全部暂停", "All paused") : next ? L(E`下次 ${when(next)}`, E`Next ${when(next)}`) : "";
  const count = [automations.length === 1 ? L("1 个自动化发任务给它", "1 automation sends it tasks") : L(E`${automations.length} 个自动化发任务给它`, E`${automations.length} automations send it tasks`), status].filter(Boolean).join(" · ");
  return <button type="button" className="app-btn app-btn-plain conv-head-find wake-head-button" data-testid="wake-open" aria-label={count} aria-describedby={tooltipId} aria-haspopup="dialog" onClick={onClick}>
    <Clock /><span>{automations.length}</span>
    <span role="tooltip" id={tooltipId} className="wake-tooltip">
      <span className="wake-tip-head">{count}</span>
      {automations.slice(0, 4).map((a) => <span key={a.id} className={`wake-tip-row${a.enabled ? "" : " is-off"}`}>
        <span className="wake-tip-name">{a.name || L("自动化", "Automation")}</span>
        <span className="wake-tip-meta">{[automationWhen(a), !a.enabled ? L("已暂停", "Paused") : a.next_run_at ? L(E`下次 ${when(a.next_run_at)}`, E`Next ${when(a.next_run_at)}`) : ""].filter(Boolean).join(" · ")}</span>
      </span>)}
      {automations.length > 4 && <span className="wake-tip-more">{L(E`还有 ${automations.length - 4} 个`, E`${automations.length - 4} more`)}</span>}
      <span className="wake-tip-foot">{L("点击查看", "Click to see them")}</span>
    </span>
  </button>;
}

/** Automations that send this agent tasks (the 自动化 page's, in its
 *  owner's name; a project's coordinator may have set one up): each with
 *  when it runs and how it last went; a click opens it there, with its
 *  runs. They are changed on that page, not here. */
function AutomationRows({ hubId, automations, onLeave }: { hubId: string; automations: Automation[]; onLeave: () => void }) {
  if (!automations.length) return null;
  const last = (r: AutomationRun) => `${L("上次", "Last")} ${when(r.at)} · ${r.outcome === "sent" ? L("已发出", "Sent") : r.outcome === "skipped" ? L("跳过", "Skipped") : L("失败", "Failed")}`;
  return <div className="wake-autos" data-testid="wake-automations">
    <div className="wake-autos-title">{L("发任务给它的自动化", "Automations that send it tasks")}</div>
    {automations.map((a) => <button key={a.id} type="button" className="watch-bar wake-row wake-auto-row" data-testid="wake-automation" onClick={() => { onLeave(); openAutomation(hubId, a.id); }}
      title={L("在「自动化」里打开，看每次运行", "Open it in Automations, with each run")}>
      <Zap size={14} className="wake-icon" />
      <div className="wake-copy"><b>{a.name || L("自动化", "Automation")}</b><span>{a.enabled ? (a.next_run_at ? L(E`下次 ${when(a.next_run_at)}`, E`Next ${when(a.next_run_at)}`) : L("已启用", "Enabled")) : L("已暂停", "Paused")}</span>
        <small>{[automationWhen(a), a.last_run ? last(a.last_run) : ""].filter(Boolean).join(" · ")}</small>
        {automationBy(a) && <small>{automationBy(a)}</small>}
      </div>
      <ChevronRight size={15} className="wake-auto-go" />
    </button>)}
  </div>;
}

/** A task an automation sent in its owner's name (the hub ran it; a
 *  coordinator may have set it up): which automation and when it runs, 打开
 *  to see it and its runs on the 自动化 page, then what it sent. */
export function AutomationTaskCard({ hubId, id, automation: a, children }: { hubId: string; id: string; automation?: Automation; children: React.ReactNode }) {
  const words = [L("自动化", "Automation"), a?.name, a && automationWhen(a), a && automationBy(a)].filter(Boolean).join(" · ");
  return <div className="wfn waket" data-testid="automation-task">
    <div className="wfn-head goalm-head">
      <Zap className="goalm-icon" aria-hidden />
      <span className="wfn-where" title={[words, a?.next_run_at ? L(E`下次 ${new Date(a.next_run_at).toLocaleString()}`, E`Next ${new Date(a.next_run_at).toLocaleString()}`) : ""].filter(Boolean).join("\n")}>{words}</span>
      {a && <button type="button" className="wfn-open" onClick={() => openAutomation(hubId, id)} data-testid="automation-task-open">{L("打开", "Open")}<ChevronRight /></button>}
    </div>
    <div className="wfn-prompt">{children}</div>
  </div>;
}

/** The wakes as rows: each with run now, and in its menu pause or resume,
 *  edit, its run history and remove. onJump opens the task a run sent, in
 *  the chat it shows in (only where the rows sit beside that chat). */
export function WakeBar({ hubId, wakes, onChanged, onJump }: { hubId: string; wakes: Wake[]; onChanged: () => void; onJump?: (messageId: string) => void }) {
  const [error, setError] = useState("");
  const [busy, setBusy] = useState("");
  const [remove, setRemove] = useState<Wake | null>(null);
  const [editing, setEditing] = useState<Wake | null>(null);
  const [history, setHistory] = useState<Wake | null>(null);
  const [menuHost, setMenuHost] = useState<HTMLElement | null>(null);
  const menu = useContextMenu("wake-menu", menuHost);
  const attachList = useCallback((node: HTMLDivElement | null) => setMenuHost(node?.closest<HTMLElement>(".wake-manager") || null), []);
  const act = async (wake: Wake, action: "pause" | "resume" | "remove" | "run") => {
    setBusy(wake.id); setError("");
    try { await appApi.wakeAction(hubId, wake.id, action); onChanged(); setRemove(null); }
    catch (e) { setError(errorMessage(e)); } finally { setBusy(""); }
  };
  const items = (w: Wake): MenuItem[] => [
    { label: w.enabled ? L("暂停", "Pause") : L("继续", "Resume"), icon: w.enabled ? Pause : Play, disabled: !!busy, onSelect: () => void act(w, w.enabled ? "pause" : "resume") },
    { label: L("编辑", "Edit"), icon: Pencil, disabled: !!busy, onSelect: () => setEditing(w) },
    { label: L("运行记录", "Run history"), icon: History, onSelect: () => setHistory(w) },
    { label: L("移除", "Remove"), icon: Trash2, danger: true, disabled: !!busy, onSelect: () => setRemove(w) },
  ];
  if (!wakes.length) return null;
  return <div ref={attachList} className="wake-list" data-testid="wake-bar">
    {wakes.map((w) => <div key={w.id} className="watch-bar wake-row" data-wake={w.id} onContextMenu={(e) => menu.open(e, items(w))}>
      <Clock size={14} className="wake-icon" />
      <div className="wake-copy"><b>{w.name}</b><span>{w.enabled ? (conditionState(w) || deferredState(w) || (w.next_run_at ? L(E`下次 ${when(w.next_run_at)}`, E`Next ${when(w.next_run_at)}`) : L("已启用", "Enabled"))) : L("已暂停", "Paused")}</span>
        <small>{scheduleOf(w)}{w.last_run && <> · <button type="button" className="wake-last-link" data-testid="wake-history-open" title={L("运行记录", "Run history")} onClick={() => setHistory(w)}>{L("上次", "Last")} {when(w.last_run.at)} · {w.last_run.outcome === "sent" ? L("已唤醒", "Delivered") : w.last_run.outcome === "skipped" ? L("已推迟", "Deferred") : L("失败", "Failed")}</button></>}</small>
        {w.created_by && w.created_by !== w.agent && <small>{L(E`由 ${w.created_by} 设置`, E`Set by ${w.created_by}`)}</small>}
        {w.cmd && <small className="wake-condition" title={w.cmd}><code>{w.cmd}</code>{w.last_check && <> · {L("上次检查", "Last check")} {when(w.last_check.at)}: {w.last_check.result || (w.last_check.matched ? L("已匹配", "Matched") : L("未匹配", "Not matched"))}</>}</small>}
      </div>
      <button type="button" className="app-btn app-btn-small" disabled={!!busy} onClick={() => void act(w, "run")}>{L("运行", "Run")}</button>
      <button type="button" className="app-btn app-btn-plain" title={L("唤醒操作", "Wakeup actions")} disabled={!!busy} aria-label={L("唤醒操作", "Wakeup actions")} onClick={(e) => menu.openUnder(e.currentTarget, items(w))}><MoreHorizontal size={15} /></button>
    </div>)}
    {error && <div className="app-error-text">{error}</div>}
    {menu.element}
    <ConfirmDialog open={!!remove} onOpenChange={(o) => { if (!o) setRemove(null); }} title={L("移除定时唤醒", "Remove wakeup")} description={remove?.name || ""} confirmLabel={L("移除", "Remove")} onConfirm={() => { if (remove) void act(remove, "remove"); }} />
    {editing && <WakeDialog open onOpenChange={(o) => { if (!o) setEditing(null); }} hubId={hubId} agent={editing.agent} project={editing.project} onAdded={onChanged} wakes={[]} editing={editing} />}
    {history && <WakeRunsDialog hubId={hubId} wake={wakes.find((w) => w.id === history.id) || history} onClose={() => setHistory(null)} onJump={onJump && ((id) => { setHistory(null); onJump(id); })} onEdit={() => { const w = history; setHistory(null); setEditing(w); }} />}
  </div>;
}

export const wakeTriggerWords = (t: string) => t === "schedule" ? L("到点", "On schedule") : t === "manual" ? L("手动", "By hand") : t === "condition matched" ? L("条件满足", "Condition met") : t;
const runTone = (r: AutomationRun) => r.outcome === "sent" ? "is-ok" : r.outcome === "failed" ? "is-bad" : "is-skip";
function runWords(r: AutomationRun) {
  if (r.outcome === "sent") return L("已唤醒", "Delivered");
  const reason = (r.error || "").replace(/^skipped: /, "");
  if (r.outcome === "skipped") { const why = skipWords(reason) || reason; return why ? L(E`已推迟：${why}`, E`Deferred: ${why}`) : L("已推迟", "Deferred"); }
  return reason ? L(E`失败：${reason}`, E`Failed: ${reason}`) : L("失败", "Failed");
}
/** Every time a wake ran (the hub keeps its last 200): when, why, how it
 *  went; a delivered one opens the task it sent. Old hubs have no history. */
function WakeRunsDialog({ hubId, wake, onClose, onJump, onEdit }: { hubId: string; wake: Wake; onClose: () => void; onJump?: (messageId: string) => void; onEdit: () => void }) {
  const [runs, setRuns] = useState<AutomationRun[] | null>(null);
  const [error, setError] = useState("");
  const latest = wake.last_run?.id || "";
  useEffect(() => {
    let off = false;
    appApi.wakeRuns(hubId, wake.id, 50).then((r) => { if (!off) { setRuns(r.runs || []); setError(""); } },
      (e) => { if (!off) setError((e as { code?: string }).code === "unsupported" ? L("这个 Hub 还不能查看运行记录，请让管理员升级 Hub。", "This Hub cannot show run history yet; ask an administrator to upgrade the Hub.") : errorMessage(e)); });
    return () => { off = true; };
  }, [hubId, wake.id, latest]);
  return <Modal open onOpenChange={(o) => { if (!o) onClose(); }} title={L("运行记录", "Run history")} description={wake.name || L("定时唤醒", "Wakeup")} className="goal-dialog wake-runs-dialog">
    <p className="app-field-hint wake-runs-sum">{[scheduleOf(wake), !wake.enabled ? L("已暂停", "Paused") : wake.next_run_at ? L(E`下次 ${when(wake.next_run_at)}`, E`Next ${when(wake.next_run_at)}`) : ""].filter(Boolean).join(" · ")}</p>
    <div className="wake-runs" data-testid="wake-runs">
      {error ? <div className="app-error-text">{error}</div>
        : runs === null ? <p className="app-empty-note">{L("正在读取…", "Loading…")}</p>
          : !runs.length ? <p className="app-empty-note">{L("还没有运行过。到时间或点「运行」后，每一次都会记在这里。", "It has not run yet. Each run, on time or by hand, is listed here.")}</p>
            : runs.map((r) => <div key={r.id} className="wake-run" data-testid="wake-run">
              <span className={`au-last wake-run-what ${runTone(r)}`} title={runWords(r)}><i aria-hidden /><span>{runWords(r)}</span></span>
              <span className="aud-run-trigger">{wakeTriggerWords(r.trigger)}</span>
              <span className="wake-run-when" title={new Date(r.at).toLocaleString()}>{when(r.at)}</span>
              {onJump && r.outcome === "sent" && r.message_id && <button type="button" className="app-btn app-btn-quiet app-btn-small" onClick={() => onJump(r.message_id!)}><MessageSquare />{L("看任务", "Task")}</button>}
            </div>)}
      {runs && runs.length >= 50 && <p className="app-small-note">{L("显示最近 50 次。", "Showing the last 50 runs.")}</p>}
    </div>
    <div className="app-modal-actions"><button type="button" className="app-btn" onClick={onEdit}><Pencil size={14} />{L("编辑", "Edit")}</button><button type="button" className="app-btn app-btn-primary" onClick={onClose}>{L("关闭", "Close")}</button></div>
  </Modal>;
}
export function AgentWakes({ hubId, agent }: { hubId: string; agent: string }) {
  const wakes = useWakes(hubId, agent);
  if (!wakes.supported) return null;
  return <section className="app-group"><div className="app-group-title"><span className="name">{L("定时唤醒", "Wakeups")}</span></div>
    {wakes.list.length ? <WakeBar hubId={hubId} wakes={wakes.list} onChanged={wakes.refresh} /> : <p className="app-empty-note">{L("它可以用 myco wake add 给自己定唤醒。", "It can schedule its own wakeups with myco wake add.")}</p>}
  </section>;
}
export function WakePolicy({ hubId, agent }: { hubId: string; agent: string }) {
  const revision = useRef(0);
  const [saving, setSaving] = useState(false);
  const [policy, setPolicy] = useState<"allow" | "ask" | "off" | null>(null);
  const [error, setError] = useState("");
  useEffect(() => { let off = false; revision.current++; setSaving(false); setError(""); setPolicy(null); appApi.wakePolicy(hubId, agent).then((r) => { if (!off) setPolicy(r.policy); }, () => {}); return () => { off = true; }; }, [hubId, agent]);
  if (!policy) return null;
  return <div className="app-field wake-policy" data-testid="wake-policy"><span className="app-field-label">{L("可以给自己定唤醒", "May schedule its own wakeups")}</span>
    <div className="seg">{([ ["allow", L("允许", "Allow")], ["ask", L("每次问我", "Ask each time")], ["off", L("关闭", "Off")] ] as const).map(([value, text]) => <button type="button" key={value} aria-pressed={policy === value} disabled={saving} className={`seg-btn${policy === value ? " active" : ""}`} onClick={() => { const rev = ++revision.current; setSaving(true); setError(""); void appApi.setWakePolicy(hubId, agent, value).then((r) => { if (rev === revision.current) setPolicy(r.policy); }, (e) => { if (rev === revision.current) setError(errorMessage(e)); }).finally(() => { if (rev === revision.current) setSaving(false); }); }}>{text}</button>)}</div>
    {error && <span className="app-error-text">{error}</span>}
  </div>;
}
/** A useful local wall-clock default, including when an hour crosses DST. */
function defaultWakeAt() {
  const d = new Date(); d.setHours(d.getHours() + 1);
  d.setMinutes(Math.ceil((d.getMinutes() + d.getSeconds() / 60) / 5) * 5, 0, 0);
  const pad = (n: number) => String(n).padStart(2, "0");
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}T${pad(d.getHours())}:${pad(d.getMinutes())}`;
}

/** datetime-local's value for a moment, in this computer's time. */
const localInput = (iso: string) => {
  const d = new Date(iso), pad = (n: number) => String(n).padStart(2, "0");
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}T${pad(d.getHours())}:${pad(d.getMinutes())}`;
};

/** The wakes of a chat's agent and a new one; with editing, that wake's
 *  form, filled in (a condition wake keeps its condition: a new condition
 *  is a new wake). onJump opens the task a run sent. */
export function WakeDialog({ open, onOpenChange, hubId, agent, project, onAdded, wakes, automations = [], editing, onJump }: { open: boolean; onOpenChange: (open: boolean) => void; hubId: string; agent: string; project?: string; onAdded: () => void; wakes: Wake[]; automations?: Automation[]; editing?: Wake; onJump?: (messageId: string) => void }) {
  const [adding, setAdding] = useState(false);
  // Snapshot the entry view on opening; background refreshes keep drafts intact.
  // (straight to a new one only when nothing wakes it: no wakeups, and no
  // automation sends it tasks)
  useEffect(() => { if (open) setAdding(!!editing || (!wakes.length && !automations.length)); }, [open, hubId, agent]);
  const [mode, setMode] = useState<"in" | "at" | "cron" | "condition">("in");
  const [name, setName] = useState(""); const [note, setNote] = useState("");
  const [delayChoice, setDelayChoice] = useState("30"); const [delay, setDelay] = useState("45");
  const [at, setAt] = useState(defaultWakeAt); const [atEdited, setAtEdited] = useState(false);
  const [schedule, setSchedule] = useState(() => createScheduleDraft({ kind: "weekdays", hour: 9, minute: 0 }));
  const tz = editing?.cron && editing.tz ? editing.tz : localZone();
  const [now, setNow] = useState(Date.now);
  useEffect(() => {
    if (!open || !adding || mode === "condition") return;
    setNow(Date.now());
    const timer = window.setInterval(() => setNow(Date.now()), 1000);
    return () => window.clearInterval(timer);
  }, [open, adding, mode]);
  const [command, setCommand] = useState(""); const [interval, setInterval] = useState("5"); const [match, setMatch] = useState(""); const [cooldown, setCooldown] = useState("30"); const [each, setEach] = useState(false);
  const [error, setError] = useState(""); const [busy, setBusy] = useState(false);
  // While it is busy on a task: queue by default, as a person's message.
  const [whenBusy, setWhenBusy] = useState<WakeBusy>("queue");
  useEffect(() => { if (open) setError(""); }, [open]);
  // Editing: the form starts as the wake is (read once, on opening).
  useEffect(() => {
    if (!open || !editing) return;
    const w = editing;
    setName(w.name || ""); setNote(w.note || ""); setWhenBusy(w.busy || "queue");
    if (w.cmd) {
      setMode("condition"); setCommand(w.cmd); setMatch(w.match || "");
      setInterval(String(Number(((w.every_sec || 60) / 60).toFixed(2)))); setCooldown(String(Number(((w.cooldown_sec || 0) / 60).toFixed(2)))); setEach(w.cond_mode === "each");
    } else if (w.cron) { setMode("cron"); setSchedule(createScheduleDraft(fromCron(w.cron))); }
    else { setMode("at"); setAtEdited(true); setAt(w.at ? localInput(w.at) : defaultWakeAt()); }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open, editing?.id]);
  const lockedCondition = !!editing?.cmd;
  const add = async () => {
    setBusy(true); setError("");
    try {
      // (sent even when queue: older hubs took no busy as skip)
      const input: WakeInput = { name: name.trim(), note: note.trim(), busy: whenBusy, ...(project ? { project } : {}) };
      if (editing) {
        // What the form does not show stays as it was.
        if (mode !== "at" && mode !== "in") { if (editing.starts_at && !editing.at) input.starts = editing.starts_at; if (editing.ends_at) input.ends = editing.ends_at; }
        else if (editing.ends_at) input.ends = editing.ends_at;
      }
      if (mode === "condition" && editing?.cmd) {
        input.cmd = editing.cmd; input.every_sec = editing.every_sec; input.match = editing.match || ""; input.cooldown_sec = editing.cooldown_sec; input.each_match = editing.cond_mode === "each";
      }
      else if (mode === "condition") {
        const every = Number(interval), cool = Number(cooldown);
        if (!Number.isFinite(every) || every < 1 || !Number.isFinite(cool) || cool < 0 || !command.trim()) throw new Error(L("请填写命令，检查间隔至少 1 分钟，冷却时间不能为负。", "Enter a command, an interval of at least 1 minute, and a nonnegative cooldown."));
        input.cmd = command; input.every_sec = Math.ceil(every * 60); input.match = match; input.cooldown_sec = Math.ceil(cool * 60); input.each_match = each;
      }
      else if (mode === "cron") { input.cron = toCron(scheduleEvery(schedule)); input.tz = tz; }
      else {
        const start = Date.now(), tomorrow = new Date(start); tomorrow.setDate(tomorrow.getDate() + 1);
        const seconds = delayChoice === "tomorrow" ? (tomorrow.getTime() - start) / 1000 : Number(delayChoice === "custom" ? delay : delayChoice) * 60;
        const time = mode === "in" ? start + seconds * 1000 : Date.parse(at);
        if (!Number.isFinite(time) || time < start + 60000 || time > start + 90 * 86400000) throw new Error(L("请选择 1 分钟到 90 天后的时间。", "Choose a time from 1 minute to 90 days ahead."));
        if (mode === "in") input.in_sec = Math.ceil(seconds); else input.at = new Date(time).toISOString();
      }
      if (editing) { await appApi.editWake(hubId, editing.id, input); onAdded(); onOpenChange(false); return; }
      await appApi.addWake(hubId, agent, input); onAdded(); onOpenChange(false); setNote(""); setName(""); setWhenBusy("queue"); setAtEdited(false); setAt(defaultWakeAt());
    } catch (e) { setError((e as { code?: string }).code === "unsupported" && editing ? L("这个 Hub 还不能编辑定时唤醒，请让管理员升级 Hub；也可以移除后重新添加。", "This Hub cannot edit wakeups yet; ask an administrator to upgrade the Hub, or remove this one and add it again.") : errorMessage(e)); } finally { setBusy(false); }
  };
  if (!adding) return <Modal open={open} onOpenChange={onOpenChange} title={L("定时唤醒", "Wakeups")} className="goal-dialog wake-manager">
    <div className="wake-manager-list"><WakeBar hubId={hubId} wakes={wakes} onChanged={onAdded} onJump={onJump && ((id) => { onOpenChange(false); onJump(id); })} />
      {!wakes.length && <p className="app-empty-note">{L("还没有定时唤醒。", "No wakeups yet.")}</p>}
      <AutomationRows hubId={hubId} automations={automations} onLeave={() => onOpenChange(false)} />
    </div>
    <div className="app-modal-actions"><button type="button" className="app-btn" onClick={() => onOpenChange(false)}>{L("关闭", "Close")}</button><button type="button" className="app-btn app-btn-primary" onClick={() => setAdding(true)}>{L("添加", "Add")}</button></div>
  </Modal>;
  const soon = mode === "in" ? (() => {
    const start = now, tomorrow = new Date(start); tomorrow.setDate(tomorrow.getDate() + 1);
    const minutes = delayChoice === "tomorrow" ? (tomorrow.getTime() - start) / 60000 : Number(delayChoice === "custom" ? delay : delayChoice);
    return Number.isFinite(minutes) && minutes >= 1 ? soonLabel(new Date(start + minutes * 60000), new Date(start)) : "";
  })() : mode === "at" && Number.isFinite(Date.parse(at)) ? soonLabel(new Date(Date.parse(at)), new Date(now)) : "";
  const submit = () => { if (note.trim() && !busy) void add(); };
  return <Modal open={open} onOpenChange={onOpenChange} title={editing ? L("编辑定时唤醒", "Edit wakeup") : L("新建定时唤醒", "New wakeup")} className="goal-dialog wake-dialog" description={mode === "condition" ? L("条件满足时把下面的内容发给它；它正忙时先排队，忙完就处理。", "When the condition is met, send it the prompt below; if it is busy, it waits in line and is taken up once it is free.") : L("到时间把下面的内容发给它；它正忙时先排队，忙完就处理。", "At the set time, send it the prompt below; if it is busy, it waits in line and is taken up once it is free.")}>
    <label className="app-field"><span className="app-field-label">{L("名称", "Name")}</span><input className="app-input" value={name} onChange={(e) => setName(e.target.value)} maxLength={80} placeholder={L("例如：每天早上看一下邮件", "e.g. Check the inbox every morning")} /></label>
    <div className="app-field wake-when"><span className="app-field-label">{L("什么时候", "When")}</span>
    <div className="seg">{([["in", L("一会儿后", "After a delay")], ["at", L("指定时间", "At a time")], ["cron", L("重复", "Recurring")], ["condition", L("条件", "Condition")]] as const).map(([value, text]) => <button type="button" key={value} aria-pressed={mode === value} disabled={!!editing && (lockedCondition ? value !== "condition" : value === "condition")} className={`seg-btn${mode === value ? " active" : ""}`} onClick={() => { if (value === "at" && !atEdited) setAt(defaultWakeAt()); setMode(value); }}>{text}</button>)}</div>
    </div>
    {mode === "in" && <div className="app-field">
      <div className="au-chips" role="radiogroup" aria-label={L("多久后唤醒", "Wake after")}>
        {[["15", L(E`${15} 分钟`, E`${15} min`)], ["30", L(E`${30} 分钟`, E`${30} min`)], ["60", L(E`${1} 小时`, E`${1} h`)], ["120", L(E`${2} 小时`, E`${2} h`)], ["240", L(E`${4} 小时`, E`${4} h`)], ["tomorrow", L("明天这个时候", "This time tomorrow")], ["custom", L("自定义", "Custom")]].map(([value, text]) => <button key={value} type="button" role="radio" aria-checked={delayChoice === value} className={`au-chip${delayChoice === value ? " is-on" : ""}`} onClick={() => setDelayChoice(value)}>{text}</button>)}
      </div>
      {delayChoice === "custom" && <label className="app-field"><span className="app-field-label">{L("多少分钟后", "Minutes from now")}</span><input className="app-input" type="number" min={1} max={129600} value={delay} onChange={(e) => setDelay(e.target.value)} /></label>}
    </div>}
    {mode === "at" && <label className="app-field"><span className="app-field-label">{L("本机时间", "Local time")}</span><input className="app-input" type="datetime-local" value={at} onChange={(e) => { setAtEdited(true); setAt(e.target.value); }} /></label>}
    {mode === "cron" && <ScheduleEditor value={schedule} onChange={setSchedule} tz={tz} now={now} disabled={busy} allowCustom={!!editing?.cron && fromCron(editing.cron).kind === "cron"} />}
    {mode === "condition" && <div className="wake-cond">
      {lockedCondition
        ? <p className="app-field-hint" data-testid="wake-condition-locked">{L("条件不能改：要换命令、间隔或匹配方式，请新建一个定时唤醒，再移除这个。名称和唤醒内容可以改。", "The condition cannot change: for a new command, interval or match, add a new wakeup and remove this one. The name and prompt can change.")}</p>
        : <p className="app-field-hint">{L("它的全权限本地 runner 按间隔运行这条命令，结果符合时唤醒它。适合 agent 或熟悉命令的人设置。", "Its full-access local runner runs this command at each interval and wakes it when the result matches. Best set up by an agent or someone at home with commands.")}</p>}
      <label className="app-field"><span className="app-field-label">{L("检查命令", "Check command")}</span><input className="app-input is-mono" value={command} disabled={lockedCondition} readOnly={lockedCondition} onChange={(e) => setCommand(e.target.value)} spellCheck={false} autoCapitalize="off" autoCorrect="off" placeholder="gh pr checks 42 --json state -q '.[].state'" /></label>
      {(!lockedCondition || match) && <label className="app-field"><span className="app-field-label">{L("匹配输出（可选）", "Match output (optional)")}</span><input className="app-input is-mono" value={match} disabled={lockedCondition} readOnly={lockedCondition} onChange={(e) => setMatch(e.target.value)} spellCheck={false} autoCapitalize="off" autoCorrect="off" placeholder="^failure$" /></label>}
      {!lockedCondition && <span className="app-field-hint">{L("正则，对命令的输出匹配；留空时，命令成功（退出码 0）就算符合。", "A regular expression run on the command's output; empty means the command succeeding (exit code 0) counts.")}</span>}
      <div className="wake-cond-row">
        <label className="app-field"><span className="app-field-label">{L("检查间隔", "Check every")}</span><span className="wake-unit"><input className="app-input" aria-label={L("检查间隔", "Check every")} type="number" min={1} value={interval} disabled={lockedCondition} readOnly={lockedCondition} onChange={(e) => setInterval(e.target.value)} /><span aria-hidden="true">{L("分钟", "min")}</span></span></label>
        <div>
          <label className="app-field"><span className="app-field-label">{L("冷却时间", "Cooldown")}</span><span className="wake-unit"><input className="app-input" aria-label={L("冷却时间", "Cooldown")} type="number" min={0} value={cooldown} disabled={lockedCondition} readOnly={lockedCondition} onChange={(e) => setCooldown(e.target.value)} /><span aria-hidden="true">{L("分钟", "min")}</span></span></label>
          {!lockedCondition && <span className="app-field-hint">{L("唤醒一次后，至少隔这么久才会再唤醒。", "After a wake, it waits at least this long before the next one.")}</span>}
        </div>
      </div>
      {!lockedCondition && <label className="app-check-line"><input type="checkbox" checked={each} onChange={(e) => setEach(e.target.checked)} /><span>{L("每次符合都唤醒", "Wake on every match")}<small>{L("默认只在从不符合变成符合时唤醒一次。", "By default it wakes once, when the result starts to match.")}</small></span></label>}
    </div>}
    <div className="app-field wake-busy"><span className="app-field-label">{L("它正忙时", "If it is busy")}</span>
      <div className="seg" role="radiogroup" aria-label={L("它正忙时", "If it is busy")}>{([["queue", L("排队", "Queue")], ["steer", L("插入当前任务", "Add to its current task")], ["skip", L("推迟", "Put off")]] as const).map(([value, text]) => <button type="button" key={value} role="radio" aria-checked={whenBusy === value} data-testid={`wake-busy-${value}`} className={`seg-btn${whenBusy === value ? " active" : ""}`} onClick={() => setWhenBusy(value)}>{text}</button>)}</div>
      <p className="app-field-hint" data-testid="wake-busy-hint">{whenBusy === "queue" ? L("像你发的消息一样进它的收件箱，忙完就处理。", "Goes to its inbox like a message from you; it takes it up once it is free.")
        : whenBusy === "steer" ? L("直接插进它手上正在做的任务，像你在聊天里补充一句；它空闲时就是一条新任务。", "Goes straight into the task it is working on, like a note you add in the chat; if it is free, it is a new task.")
          : L("等它忙完再送；一次性的最多等 30 分钟，重复的这次跳过。", "Waits until it is free; a one-off waits at most 30 minutes, a recurring one skips this time.")}</p>
    </div>
    {soon && <p className="app-field-hint wake-soon" data-testid="wake-soon">{L(E`将在 ${soon} 唤醒`, E`Wakes ${soon}`)}</p>}
    <MarkdownField label={L("唤醒内容", "Wakeup prompt")} value={note} onChange={setNote} rows={7} maxLength={8192} disabled={busy} onSubmit={submit} testId="wake-note"
      placeholder={L("到时间它会收到这段话，像你发给它的一条消息。\n\n例如：\n## 看一下邮件\n- 有新的合作邮件就起草回复\n- [ ] 把要我决定的列出来", "It gets this when it wakes, like a message from you.\n\nFor example:\n## Check the inbox\n- Draft replies to new partnership emails\n- [ ] List what needs my decision")} />
    {error && <div className="app-error-text">{error}</div>}
    <div className="app-modal-actions"><button type="button" className="app-btn" onClick={() => wakes.length || automations.length ? setAdding(false) : onOpenChange(false)} disabled={busy}>{wakes.length || automations.length ? L("返回", "Back") : L("取消", "Cancel")}</button><button type="button" className="app-btn app-btn-primary" data-testid="wake-submit" disabled={!note.trim() || busy} onClick={() => void add()}>{editing ? L("保存", "Save") : L("添加", "Add")}</button></div>
  </Modal>;
}

/** A task a wakeup delivered, as the workspace's card (like a workflow's
 *  step or a goal's round), not as something the agent said: which wakeup
 *  and why it ran, 管理 to open the wakeups, the note (children), and the
 *  hub's footer for the agent folded away. */
export function WakeTaskCard({ task, onOpen, children }: { task: WakeTask; onOpen: () => void; children: React.ReactNode }) {
  const [open, setOpen] = useState(false);
  const words = [L("定时唤醒", "Wakeup"), task.name, wakeTriggerWords(task.trigger), task.coordinator ? L(E`由 ${task.coordinator} 设置`, E`Set by ${task.coordinator}`) : ""].filter(Boolean).join(" · ");
  return <div className="wfn waket" data-testid="wake-task">
    <div className="wfn-head goalm-head">
      <Clock className="goalm-icon" aria-hidden />
      <span className="wfn-where" title={[words, task.next ? L(E`下次 ${new Date(task.next).toLocaleString()}`, E`Next ${new Date(task.next).toLocaleString()}`) : ""].filter(Boolean).join("\n")}>{words}</span>
      <button type="button" className="wfn-open" onClick={onOpen} data-testid="wake-task-open">{L("管理", "Manage")}<ChevronRight /></button>
    </div>
    <div className="wfn-prompt">{task.unchanged ? <p>{L("内容和上次一样；需要时可在「管理」中查看。", "Same instructions as last time; open Manage if you need to read them.")}</p> : children}</div>
    {/* (the first delivery is not counted: a one-shot wake, set up anew
        each time, is always its first, and "#1" read as a stuck count) */}
    {task.sequence && task.triggeredAt && <div className="waket-check">{task.sequence === "1"
      ? L(E`触发于 ${new Date(task.triggeredAt).toLocaleString()}`, E`Triggered ${new Date(task.triggeredAt).toLocaleString()}`)
      : L(E`第 ${task.sequence} 次触发 · ${new Date(task.triggeredAt).toLocaleString()}`, E`Trigger #${task.sequence} · ${new Date(task.triggeredAt).toLocaleString()}`)}</div>}
    {task.lastCheck && <div className="waket-check" data-testid="wake-task-check">{L(E`上次检查：${task.lastCheck}`, E`Last check: ${task.lastCheck}`)}</div>}
    <button type="button" className="wfn-fold" aria-expanded={open} onClick={() => setOpen((o) => !o)} data-testid="wake-task-more">
      <ChevronDown className="wfn-chev" /><span>{L("给 agent 的说明", "Instructions for the agent")}</span>
    </button>
    {open && <div className="wfn-rest waket-rest">{task.footer}</div>}
  </div>;
}
