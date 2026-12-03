import { useCallback, useEffect, useRef, useState } from "react";
import { Clock, MoreHorizontal, Pause, Play, Trash2 } from "lucide-react";
import { appApi, errorMessage } from "@/appapi";
import type { Wake, WakeInput } from "@/api";
import { L, E } from "@/lib/i18n";
import { ConfirmDialog, Modal } from "@/app/dialogs";
import type { MenuItem } from "@/app/ContextMenu";
import { useContextMenu } from "@/app/ContextMenu";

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
const when = (iso?: string) => iso ? new Date(iso).toLocaleString(undefined, { month: "short", day: "numeric", hour: "2-digit", minute: "2-digit" }) : "";

export function WakeBar({ hubId, wakes, onChanged }: { hubId: string; wakes: Wake[]; onChanged: () => void }) {
  const [error, setError] = useState("");
  const [busy, setBusy] = useState("");
  const [remove, setRemove] = useState<Wake | null>(null);
  const menu = useContextMenu();
  const act = async (wake: Wake, action: "pause" | "resume" | "remove" | "run") => {
    setBusy(wake.id); setError("");
    try { await appApi.wakeAction(hubId, wake.id, action); onChanged(); setRemove(null); }
    catch (e) { setError(errorMessage(e)); } finally { setBusy(""); }
  };
  const items = (w: Wake): MenuItem[] => [
    { label: w.enabled ? L("暂停", "Pause") : L("继续", "Resume"), icon: w.enabled ? Pause : Play, disabled: !!busy, onSelect: () => void act(w, w.enabled ? "pause" : "resume") },
    { label: L("移除", "Remove"), icon: Trash2, danger: true, disabled: !!busy, onSelect: () => setRemove(w) },
  ];
  if (!wakes.length) return null;
  return <div className="wake-list" data-testid="wake-bar">
    {wakes.map((w) => <div key={w.id} className="watch-bar wake-row" data-wake={w.id} onContextMenu={(e) => menu.open(e, items(w))}>
      <Clock size={14} className="wake-icon" />
      <div className="wake-copy"><b>{w.name}</b><span>{w.enabled ? (w.next_run_at ? L(E`下次 ${when(w.next_run_at)}`, E`Next ${when(w.next_run_at)}`) : L("已启用", "Enabled")) : L("已暂停", "Paused")}</span>
        <small>{w.cron ? `${w.cron} · ${w.tz || "UTC"}` : when(w.at)}{w.last_run && <> · {L("上次", "Last")} {when(w.last_run.at)} · {w.last_run.outcome === "sent" ? L("已唤醒", "Delivered") : w.last_run.outcome === "skipped" ? L("已跳过", "Skipped") : L("失败", "Failed")}</>}</small>
      </div>
      <button type="button" className="app-btn app-btn-small" disabled={!!busy} onClick={() => void act(w, "run")}>{L("运行", "Run")}</button>
      <button type="button" className="app-btn app-btn-plain" title={L("唤醒操作", "Wakeup actions")} disabled={!!busy} aria-label={L("唤醒操作", "Wakeup actions")} onClick={(e) => menu.openUnder(e.currentTarget, items(w))}><MoreHorizontal size={15} /></button>
    </div>)}
    {error && <div className="app-error-text">{error}</div>}
    {menu.element}
    <ConfirmDialog open={!!remove} onOpenChange={(o) => { if (!o) setRemove(null); }} title={L("移除定时唤醒", "Remove wakeup")} description={remove?.name || ""} confirmLabel={L("移除", "Remove")} onConfirm={() => { if (remove) void act(remove, "remove"); }} />
  </div>;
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
export function WakeDialog({ open, onOpenChange, hubId, agent, project, onAdded }: { open: boolean; onOpenChange: (open: boolean) => void; hubId: string; agent: string; project?: string; onAdded: () => void }) {
  const [mode, setMode] = useState<"in" | "at" | "cron">("in");
  const [name, setName] = useState(""); const [note, setNote] = useState("");
  const [delay, setDelay] = useState("45"); const [at, setAt] = useState(""); const [cron, setCron] = useState("0 9 * * 1-5"); const [tz, setTZ] = useState(() => Intl.DateTimeFormat().resolvedOptions().timeZone || "UTC");
  const [error, setError] = useState(""); const [busy, setBusy] = useState(false);
  useEffect(() => { if (open) setError(""); }, [open]);
  const add = async () => {
    setBusy(true); setError("");
    try {
      const input: WakeInput = { name: name.trim(), note: note.trim(), ...(project ? { project } : {}) };
      if (mode === "cron") { input.cron = cron; input.tz = tz; }
      else { const time = mode === "in" ? Date.now() + Number(delay) * 60000 : Date.parse(at); if (!Number.isFinite(time) || (mode === "in" ? Number(delay) < 1 : time < Date.now() + 60000) || time > Date.now() + 90 * 86400000) throw new Error(L("请选择 1 分钟到 90 天后的时间。", "Choose a time from 1 minute to 90 days ahead.")); if (mode === "in") input.in_sec = Math.ceil(Number(delay) * 60); else input.at = new Date(time).toISOString(); }
      await appApi.addWake(hubId, agent, input); onAdded(); onOpenChange(false); setNote(""); setName("");
    } catch (e) { setError(errorMessage(e)); } finally { setBusy(false); }
  };
  return <Modal open={open} onOpenChange={onOpenChange} title={L("定时唤醒", "Wakeups")} className="goal-dialog wake-dialog" description={L("到时间把这条便条交给它；正忙时默认跳过。", "Deliver this note at the scheduled time; skip while busy by default.")}>
    <label className="app-field"><span className="app-field-label">{L("名称", "Name")}</span><input className="app-input" value={name} onChange={(e) => setName(e.target.value)} maxLength={80} /></label>
    <label className="app-field"><span className="app-field-label">{L("给自己的便条", "Note for itself")}</span><textarea className="app-input goal-textarea" rows={3} value={note} onChange={(e) => setNote(e.target.value)} /></label>
    <div className="seg">{([["in", L("一会儿后", "After a delay")], ["at", L("指定时间", "At a time")], ["cron", L("重复", "Recurring")]] as const).map(([value, text]) => <button type="button" key={value} aria-pressed={mode === value} className={`seg-btn${mode === value ? " active" : ""}`} onClick={() => setMode(value)}>{text}</button>)}</div>
    {mode === "in" && <label className="app-field"><span className="app-field-label">{L("多少分钟后", "Minutes from now")}</span><input className="app-input" type="number" min={1} max={129600} value={delay} onChange={(e) => setDelay(e.target.value)} /></label>}
    {mode === "at" && <label className="app-field"><span className="app-field-label">{L("本机时间", "Local time")}</span><input className="app-input" type="datetime-local" value={at} onChange={(e) => setAt(e.target.value)} /></label>}
    {mode === "cron" && <><label className="app-field"><span className="app-field-label">{L("Cron 表达式（最短 30 分钟）", "Cron expression (at least 30 minutes apart)")}</span><input className="app-input" value={cron} onChange={(e) => setCron(e.target.value)} /></label><label className="app-field"><span className="app-field-label">{L("时区", "Time zone")}</span><input className="app-input" value={tz} onChange={(e) => setTZ(e.target.value)} /></label></>}
    {error && <div className="app-error-text">{error}</div>}
    <div className="app-modal-actions"><button type="button" className="app-btn" onClick={() => onOpenChange(false)} disabled={busy}>{L("取消", "Cancel")}</button><button type="button" className="app-btn app-btn-primary" disabled={!note.trim() || busy} onClick={() => void add()}>{L("添加", "Add")}</button></div>
  </Modal>;
}
