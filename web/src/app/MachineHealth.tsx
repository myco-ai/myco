import { useEffect, useRef, useState } from "react";
import type { Machine, MachineProcess } from "@/api";
import { appApi } from "@/appapi";
import { AlertTriangle, CheckCircle2, Clock, Info } from "lucide-react";
import { ConfirmDialog, ErrorText } from "@/app/dialogs";
import { ProblemCard } from "@/app/ProblemCard";
import { timeAgo } from "@/lib/utils";
import { L, E } from "@/lib/i18n";

export function healthState(machine: Machine, now = Date.now()): "unknown" | "healthy" | "alert" {
  const h = machine.machine_health;
  if (!machine.online || !h?.complete || !Number.isFinite(Date.parse(h.at)) || now - Date.parse(h.at) > 120_000 || Date.parse(h.at) > now + 30_000) return "unknown";
  return h.alert ? "alert" : "healthy";
}

/** A quiet line in the computer's header: how it is doing, at a glance.
 *  The details (processes, ending one) are on its own tab. */
export function MachineHealthChip({ machine, onOpen }: { machine: Machine; onOpen: () => void }) {
  const h = machine.machine_health;
  if (!h) return null;
  const state = healthState(machine);
  const suspects = (h.processes || []).filter((p) => p.suspicious).length;
  const mem = h.memory_total ? `${(100 * h.memory_available / h.memory_total).toFixed(0)}%` : "—";
  const text = state === "unknown" ? L("健康数据已过期", "Health data stale")
    : state === "alert" ? (suspects ? L(E`需要关注 · ${suspects} 个可疑进程`, E`Needs attention · ${suspects} suspect processes`) : L("需要关注", "Needs attention"))
    : L(E`负载 ${(h.load_ratio * 100).toFixed(0)}% · 内存可用 ${mem}`, E`Load ${(h.load_ratio * 100).toFixed(0)}% · ${mem} memory free`);
  return <button type="button" className={`pcd-health is-${state}`} data-testid="machine-health-chip" onClick={onOpen} title={L("看机器健康", "See machine health")}>
    <span className={`dot ${state === "alert" ? "pending" : state === "unknown" ? "offline" : "idle"}`} />{text}
  </button>;
}

const LOAD_HIGH = 0.7; // processwatch: load above 70% for a while needs attention
const MEMORY_LOW = 0.1; // processwatch: under 10% available is pressure

/** Bytes for people: one decimal from GB down, none for KB. */
export function size(n: number): string {
  if (!Number.isFinite(n) || n <= 0) return "—";
  const g = n / 1024 ** 3;
  if (g >= 1) return `${g >= 100 ? g.toFixed(0) : g.toFixed(1)} GB`;
  const m = n / 1024 ** 2;
  if (m >= 1) return `${m >= 100 ? m.toFixed(0) : m.toFixed(1)} MB`;
  return `${Math.max(1, Math.round(n / 1024))} KB`;
}

/** One meter, as in a system monitor: a big figure, a thin bar with the
 *  line where it starts to need attention, and a line of detail. Amber
 *  (with the word 偏高) only past that line; the colour never says it alone. */
function Gauge({ label, value, shown, high, highWord, detail, testid }: {
  label: string; value: number | null; shown: string; high: number; highWord: string; detail: string; testid: string;
}) {
  const over = value != null && value > high;
  const pct = value == null ? 0 : Math.min(100, Math.max(0, value * 100));
  return <div className={`mh-gauge${over ? " is-high" : ""}${value == null ? " is-unknown" : ""}`} data-testid={testid}>
    <div className="mh-gauge-top">
      <span className="mh-gauge-label">{label}</span>
      {over && <span className="mh-gauge-flag"><AlertTriangle aria-hidden />{highWord}</span>}
    </div>
    <b className="mh-gauge-value">{shown}</b>
    <div className="mh-bar" role="meter" aria-label={label} aria-valuemin={0} aria-valuemax={100} aria-valuenow={value == null ? undefined : Math.round(pct)}>
      <span className="mh-bar-fill" style={{ width: `${pct}%` }} />
      <span className="mh-bar-mark" style={{ left: `${high * 100}%` }} title={L(E`超过 ${Math.round(high * 100)}% 算偏高`, E`Above ${Math.round(high * 100)}% counts as high`)} />
    </div>
    <span className="mh-gauge-detail">{detail}</span>
  </div>;
}

/** Only a fresh server-authorized process reference enables a destructive action. */
export function MachineHealthPanel({ hubId, machine, onChanged }: { hubId: string; machine: Machine; onChanged: () => void }) {
  const viewKey = `${hubId}/${machine.id}`;
  const currentKey = useRef(viewKey); currentKey.current = viewKey;
  const generation = useRef(0);
  const [now, setNow] = useState(Date.now);
  const [selected, setSelected] = useState<MachineProcess | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>(null);
  const [ended, setEnded] = useState<string[]>([]);
  useEffect(() => { const timer = setInterval(() => setNow(Date.now()), 10_000); return () => clearInterval(timer); }, []);
  useEffect(() => { generation.current++; setSelected(null); setError(null); setEnded([]); setBusy(false); return () => { generation.current++; }; }, [hubId, machine.id]);
  const h = machine.machine_health;
  const state = healthState(machine, now);
  const canEnd = (p: MachineProcess) => !!(state !== "unknown" && machine.can_stop_process && p.agent && p.suspicious && p.ref && !ended.includes(p.ref)
    && h?.processes?.some((current) => current.ref === p.ref && current.pid === p.pid && current.created === p.created && current.agent === p.agent && current.suspicious));
  useEffect(() => {
    if (selected && !busy && !canEnd(selected)) { setSelected(null); setError(new StaleObservation(L("观测已变化或过期，请查看最新列表。", "The observation changed or expired. Check the latest list."))); }
  }, [now, machine.machine_health, machine.can_stop_process, selected, busy]);
  const stop = async () => {
    if (!selected || !canEnd(selected) || !selected.ref || busy) return;
    const started = generation.current;
    const stillHere = () => generation.current === started && currentKey.current === viewKey;
    setBusy(true); setError(null);
    try { await appApi.stopMachineProcess(hubId, machine.id, selected.ref); if (stillHere()) { setEnded((old) => [...old, selected.ref!]); setSelected(null); onChanged(); } }
    catch (e) { if (stillHere()) setError(e); }
    finally { if (stillHere()) setBusy(false); }
  };
  if (!h) return null;
  const known = state !== "unknown";
  const load = known ? h.load_ratio : null;
  const used = known && h.memory_total ? (h.memory_total - h.memory_available) / h.memory_total : null;
  const processes = [...(h.processes || [])].sort((a, b) => b.cpu - a.cpu);
  const suspects = processes.filter((p) => p.suspicious && !(p.ref && ended.includes(p.ref)));
  const loadHigh = load != null && load > LOAD_HIGH;
  const memoryLow = used != null && 1 - used < MEMORY_LOW;
  const title = !known ? L("数据已过期", "Health data stale") : state === "alert" ? L("需要关注", "Needs attention") : L("运行正常", "Running normally");
  const sub = !known
    ? (machine.online ? L("这次采样不完整或已过期，等它下次上报（大约一分钟）。", "This sample is incomplete or old. The next report comes in about a minute.")
      : L("这台电脑离线了，下面是它最后一次上报的样子。", "This computer is offline. Below is what it last reported."))
    : suspects.length ? L(E`${suspects.length} 个疑似孤儿进程在占用 CPU。确认是遗留的话，可以在下面结束它。`, E`${suspects.length} suspected orphan processes are using CPU. If they are left over, you can end them below.`)
    : loadHigh ? L("CPU 负载一直偏高，看看下面最忙的进程。", "CPU load has stayed high. See the busiest processes below.")
    : memoryLow ? L("可用内存不多了，看看下面占用多的进程。", "Memory is running low. See the processes below.")
    : state === "alert" ? L("刚才负载或内存偏高，正在恢复。", "Load or memory was high a moment ago and is recovering.")
    : L("负载和内存都在正常范围。", "Load and memory are both in the normal range.");
  const Icon = !known ? Clock : state === "alert" ? AlertTriangle : CheckCircle2;
  return <section className={`mh is-${state}`} data-testid="machine-health">
    <header className="mh-head" data-testid="machine-health-state">
      <span className="mh-head-icon" aria-hidden><Icon /></span>
      <div className="mh-head-main">
        <b className="mh-head-title">{title}</b>
        <span className="mh-head-sub">{sub}</span>
      </div>
      <span className="mh-head-at" title={new Date(h.at).toLocaleString()}>{L("更新于", "Updated")} {timeAgo(h.at, now)}</span>
    </header>
    <div className="mh-gauges">
      <Gauge testid="machine-health-load" label={h.load_metric === "cpu_busy" ? L("CPU 占用", "CPU usage") : L("CPU 负载", "CPU load")}
        value={load} shown={load == null ? "—" : `${Math.round(load * 100)}%`} high={LOAD_HIGH} highWord={L("偏高", "High")}
        detail={h.load_metric === "cpu_busy" ? L(E`${h.cores} 核合计`, E`Across ${h.cores} cores`) : L(E`1 分钟平均 · 按 ${h.cores} 核折算`, E`1-minute average · per ${h.cores} cores`)} />
      <Gauge testid="machine-health-memory" label={L("内存", "Memory")}
        value={used} shown={used == null ? "—" : `${Math.round(used * 100)}%`} high={1 - MEMORY_LOW} highWord={L("紧张", "Low")}
        detail={used == null ? L(E`共 ${size(h.memory_total)}`, E`${size(h.memory_total)} total`) : L(E`已用 ${size(h.memory_total - h.memory_available)} / ${size(h.memory_total)} · 可用 ${size(h.memory_available)}`, E`${size(h.memory_total - h.memory_available)} of ${size(h.memory_total)} used · ${size(h.memory_available)} free`)} />
    </div>
    <div className="mh-procs" role="table" aria-label={L("最忙的进程", "Busiest processes")}>
      <div className="mh-procs-title">{L("最忙的进程", "Busiest processes")}<span>{L("按 CPU 排序", "By CPU")}</span></div>
      {processes.length ? <>
        <div className="mh-proc mh-proc-head" role="row">
          <span role="columnheader">{L("进程", "Process")}</span>
          <span role="columnheader" className="mh-c-source">{L("来源", "Started by")}</span>
          <span role="columnheader" className="mh-c-num">CPU</span>
          <span role="columnheader" className="mh-c-num">{L("内存", "Memory")}</span>
          <span role="columnheader" className="mh-c-act" aria-label={L("操作", "Action")} />
        </div>
        {processes.map((p) => {
          const gone = !!(p.ref && ended.includes(p.ref));
          return <div className={`mh-proc${p.suspicious && !gone ? " is-suspect" : ""}${gone ? " is-ended" : ""}`} role="row" key={`${p.pid}/${p.created}`} data-testid={`machine-health-process-${p.pid}`}>
            <span role="cell" className="mh-c-name">
              <b>{p.name}</b>
              {p.suspicious && !gone && <span className="mh-flag"><AlertTriangle aria-hidden />{L("疑似孤儿进程", "Suspected orphan")}</span>}
              {gone && <span className="mh-flag is-done">{L("已结束", "Ended")}</span>}
              <span className="mh-proc-sub"><span className="mono">PID {p.pid}</span><span className="mh-proc-source-inline"> · {p.agent || L("来源未知", "Unknown source")}</span></span>
            </span>
            <span role="cell" className={`mh-c-source${p.agent ? "" : " is-unknown"}`}>{p.agent || L("来源未知", "Unknown source")}</span>
            <span role="cell" className="mh-c-num">{known ? `${p.cpu.toFixed(0)}%` : "—"}</span>
            <span role="cell" className="mh-c-num">{size(p.memory)}</span>
            <span role="cell" className="mh-c-act">{canEnd(p) ? <button type="button" className="app-btn app-btn-small app-btn-danger" onClick={() => { setSelected(p); setError(null); }}>{L("结束", "End")}</button> : null}</span>
          </div>;
        })}
      </> : <div className="mh-procs-empty">{L("没有特别占资源的进程。", "No process stands out.")}</div>}
    </div>
    {error && !selected ? <div className="mh-problem"><ProblemCard compact tone={error instanceof StaleObservation ? "info" : "bad"} icon={error instanceof StaleObservation ? <Clock /> : <AlertTriangle />}
      title={error instanceof StaleObservation ? L("列表刚更新过", "The list just changed") : L("没能结束这个进程", "Couldn't end this process")}
      text={error instanceof Error ? ((error as { suggestion?: string }).suggestion || error.message) : String(error)} error={error instanceof StaleObservation ? undefined : error} testid="machine-health-error" /></div> : null}
    <p className="mh-note"><Info aria-hidden />{L("只告警，不会自动结束进程。来源未知的进程计入整机负载，但不能在这里结束。", "Alerts never stop processes automatically. Unknown processes count toward machine load but cannot be ended here.")}</p>
    <ConfirmDialog open={!!selected} onOpenChange={(open) => { if (!open && !busy) setSelected(null); }} title={L("结束这个进程？", "End this process?")} subject={selected && <span>{selected.name} · PID {selected.pid}</span>}
      description={L("会再次核对进程归属；这个操作可能中断后台工作。", "Process ownership is checked again. This may interrupt background work.")}
      confirmLabel={L("结束进程", "End process")} onConfirm={() => void stop()} busy={busy} error={error ? <ErrorText error={error} /> : undefined} />
  </section>;
}

/** The list moved on under a pending confirmation: not a failure. */
class StaleObservation extends Error {}
