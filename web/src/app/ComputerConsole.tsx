import { useEffect, useMemo, useRef, useState } from "react";
import { ArrowDownToLine, FileText, Pause, Play, RefreshCw, Search, X } from "lucide-react";
import type { Machine } from "@/api";
import { ApiError, appApi, type MachineLog } from "@/appapi";
import { CopyButton } from "@/app/copy";
import { ComputerProblem } from "@/app/Problem";
import { ProblemCard } from "@/app/ProblemCard";
import { cn, timeAgo } from "@/lib/utils";
import { L, E } from "@/lib/i18n";

type Level = "debug" | "info" | "warn" | "error";
type Line = { n: number; at: string; level: Level; msg: string; rest: string; raw: string };

// slog's text form (time=… level=… msg="…" k=v …), else a time and a level
// word at the start, else the line as it is, its level guessed from words.
const SLOG = /^time=(\S+)\s+level=(\w+)\s+msg=("(?:[^"\\]|\\.)*"|\S+)\s*(.*)$/;
const PLAIN = /^(\d{4}[-/]\d\d[-/]\d\d[T ][\d:.]+Z?)\s+(DEBUG|INFO|WARN(?:ING)?|ERROR)?\s*(.*)$/i;

function levelOf(word: string | undefined, text: string): Level {
  const w = (word || "").toLowerCase();
  if (w.startsWith("err")) return "error";
  if (w.startsWith("warn")) return "warn";
  if (w === "debug") return "debug";
  if (w === "info") return "info";
  if (/\b(panic|fatal|error|failed)\b/i.test(text)) return "error";
  if (/\bwarn(ing)?\b/i.test(text)) return "warn";
  return "info";
}

export function parseLogLine(raw: string, n: number): Line {
  const s = SLOG.exec(raw);
  if (s) {
    let msg = s[3];
    if (msg.startsWith("\"")) { try { msg = JSON.parse(msg); } catch { msg = msg.slice(1, -1); } }
    return { n, at: s[1], level: levelOf(s[2], raw), msg, rest: s[4], raw };
  }
  const p = PLAIN.exec(raw);
  if (p) return { n, at: p[1], level: levelOf(p[2], p[3]), msg: p[3], rest: "", raw };
  return { n, at: "", level: levelOf(undefined, raw), msg: raw, rest: "", raw };
}

function clockOf(at: string): string {
  const t = Date.parse(at.replace(" ", "T").replace(/\//g, "-"));
  if (!Number.isFinite(t)) return at.slice(11, 19) || at;
  return new Date(t).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit", second: "2-digit", hour12: false });
}

const POLL = 3000;

/** 控制台: the computer's background runner log, as a system's console
 *  shows it: one line each, its time, a level, the message and its
 *  details; follows the end while you are at it (scrolling up pauses),
 *  filters by level and words. Secrets were masked on the computer. */
export function ComputerConsole({ hubId, machine, here, owns, now }: { hubId: string; machine: Machine; here: boolean; owns: boolean; now: number }) {
  const [log, setLog] = useState<MachineLog | null>(null);
  const [error, setError] = useState<unknown>(null);
  const [busy, setBusy] = useState(false);
  const [follow, setFollow] = useState(true);
  const [level, setLevel] = useState<"all" | "warn" | "error">("all");
  const [q, setQ] = useState("");
  const [again, setAgain] = useState(0);
  const pane = useRef<HTMLDivElement>(null);
  const atEnd = useRef(true);
  useEffect(() => {
    if (!machine.online) return;
    let off = false;
    let timer: ReturnType<typeof setTimeout> | undefined;
    const read = async () => {
      setBusy(true);
      let ok = false;
      try {
        const l = await appApi.machineLog(hubId, machine.id);
        if (!off) { setLog(l); setError(null); ok = true; }
      } catch (e) {
        if (!off) setError(e);
      } finally {
        if (!off) setBusy(false);
      }
      // A failed read is not asked again on its own: Retry does that.
      if (!off && follow && ok) timer = setTimeout(read, POLL);
    };
    void read();
    return () => { off = true; clearTimeout(timer); };
  }, [hubId, machine.id, machine.online, follow, again]);
  const lines = useMemo(() => (log?.lines || []).map(parseLogLine), [log]);
  const words = q.trim().toLowerCase();
  const shown = lines.filter((l) => (level === "all" || (level === "warn" ? l.level === "warn" || l.level === "error" : l.level === "error"))
    && (!words || l.raw.toLowerCase().includes(words)));
  // Following: kept at the end as lines come.
  useEffect(() => {
    const el = pane.current;
    if (el && follow) el.scrollTop = el.scrollHeight;
  }, [shown.length, follow, log]);
  const onScroll = () => {
    const el = pane.current;
    if (!el) return;
    const end = el.scrollHeight - el.scrollTop - el.clientHeight < 24;
    if (atEnd.current && !end && follow) setFollow(false);
    atEnd.current = end;
  };
  const counts = { warn: lines.filter((l) => l.level === "warn").length, error: lines.filter((l) => l.level === "error").length };
  const levelName = (lv: Level) => lv === "error" ? L("错误", "Error") : lv === "warn" ? L("警告", "Warning") : lv === "debug" ? L("调试", "Debug") : L("信息", "Info");
  const noLog = error instanceof ApiError && /no runner log yet/i.test(error.message);
  const problem = noLog && machine.online ? (
    <ProblemCard tone="info" icon={<FileText />} testid="pc-console-none"
      title={L("这台电脑还没有运行日志", "This computer has no runner log yet")}
      text={L("只有 runner 作为后台服务运行时才会写日志。在那台电脑上运行这条命令装成后台服务，日志就会出现在这里：",
        "The runner writes its log only when it runs as a background service. Run this on that computer to install it as one, and its log shows here:")}
      actions={<button type="button" className="app-btn app-btn-small" onClick={() => setAgain((n) => n + 1)}>{L("重试", "Retry")}</button>}>
      <div className="app-command"><code>myco runner service install</code><CopyButton value="myco runner service install" /></div>
    </ProblemCard>
  ) : !machine.online || (error && !log)
    ? <ComputerProblem error={machine.online ? error : null} place={{ hubId, machine, here, owns, what: "log", retry: () => setAgain((n) => n + 1) }} />
    : null;
  return (
    <div className="pccon" data-testid="pc-console">
      <div className="pccon-bar" role="toolbar" aria-label={L("控制台", "Console")}>
        <div className="seg seg-sm pccon-levels" role="radiogroup" aria-label={L("级别", "Level")}>
          {([["all", L("全部", "All")], ["warn", L("警告", "Warnings")], ["error", L("错误", "Errors")]] as const).map(([k, label]) => (
            <button key={k} type="button" role="radio" aria-checked={level === k} className={cn("seg-btn", level === k && "active")} onClick={() => setLevel(k)} data-testid={`pc-console-level-${k}`}>
              {label}{k !== "all" && counts[k] > 0 && <small>{counts[k]}</small>}
            </button>
          ))}
        </div>
        <label className="pcf-find pccon-find">
          <Search />
          <input value={q} onChange={(e) => setQ(e.target.value)} placeholder={L("搜索", "Search")} aria-label={L("搜索日志", "Search the log")} data-testid="pc-console-search" />
          {q && <button type="button" onClick={() => setQ("")} aria-label={L("清除", "Clear")}><X size={12} /></button>}
        </label>
        <span className="pccon-gap" />
        <button type="button" className={cn("pcf-tool", follow && "is-on")} onClick={() => setFollow((f) => !f)} aria-pressed={follow}
          title={follow ? L("暂停（不再自动刷新）", "Pause (stop refreshing)") : L("跟随最新", "Follow the newest")} aria-label={follow ? L("暂停", "Pause") : L("跟随最新", "Follow the newest")} data-testid="pc-console-follow">
          {follow ? <Pause /> : <Play />}
        </button>
        <button type="button" className="pcf-tool" onClick={() => setAgain((n) => n + 1)} disabled={busy} title={L("刷新", "Refresh")} aria-label={L("刷新", "Refresh")}><RefreshCw className={cn(busy && "is-spinning")} /></button>
      </div>
      {problem ? <div className="pccon-problem">{problem}</div> : (
        <div ref={pane} className="pccon-lines" onScroll={onScroll} role="log" aria-live="off" data-testid="pc-console-lines">
          {log?.truncated && <div className="pccon-more">{L(E`只显示最后 ${lines.length} 行`, E`Only the last ${lines.length} lines`)}</div>}
          {!log && <div className="pccon-wait"><span className="app-spinner" /><span>{L("正在读这台电脑的日志……", "Reading the computer's log…")}</span></div>}
          {log && !shown.length && <div className="pccon-wait">{lines.length ? L("没有符合条件的行。", "No line matches.") : L("日志是空的。", "The log is empty.")}</div>}
          {shown.map((l) => (
            <div key={l.n} className={cn("pccon-line", `is-${l.level}`)} title={l.at || undefined}>
              <span className="pccon-at">{l.at ? clockOf(l.at) : ""}</span>
              <span className="pccon-level">{levelName(l.level)}</span>
              <span className="pccon-msg">{l.msg}{l.rest && <span className="pccon-rest"> {l.rest}</span>}</span>
            </div>
          ))}
        </div>
      )}
      {!follow && log && !problem && (
        <button type="button" className="pccon-jump" onClick={() => { atEnd.current = true; setFollow(true); }} data-testid="pc-console-jump"><ArrowDownToLine />{L("回到最新", "Jump to newest")}</button>
      )}
      <div className="pccon-foot">
        <span className="mono">{log?.path || "~/.myco/runner.log"}</span>
        {log && <span>{L(E`${shown.length} / ${lines.length} 行`, E`${shown.length} of ${lines.length} lines`)}</span>}
        {log && <span>{follow ? L("实时", "Live") : L("已暂停", "Paused")} · {L("读取于", "Read")} {timeAgo(log.at, now)}</span>}
        <span className="pccon-gap" />
        {log && <CopyButton value={shown.map((l) => l.raw).join("\n")} />}
      </div>
    </div>
  );
}
