import { useState } from "react";
import { AlertTriangle, CheckCircle2, CircleHelp, Loader2, MessageSquare } from "lucide-react";
import type { Message } from "@/api";
import type { AgentRow } from "@/app/types";
import { Avatar, stateWords } from "@/app/persona";
import { nodeName, personLabel } from "@/app/nodes";
import { runnerUpdating } from "@/lib/runner-state";
import { summarize } from "@/app/summary";
import { cn, timeAgo } from "@/lib/utils";
import { L } from "@/lib/i18n";

/** A message that wants a person: a question, a task waiting on one, a failure. */
const wants = (m: Message) => !!m.ask || !!m.asking || m.status === "failed";

function kindOf(m: Message): { icon: typeof MessageSquare; word: string; tone: string } {
  if (m.ask || m.asking) return { icon: CircleHelp, word: L("在问你", "Asks you"), tone: "ask" };
  if (m.status === "failed") return { icon: AlertTriangle, word: L("失败了", "Failed"), tone: "bad" };
  if (m.status === "running" || m.status === "delivered") return { icon: Loader2, word: L("进行中", "In progress"), tone: "run" };
  if (m.status === "done" || m.status === "acked") return { icon: CheckCircle2, word: m.status === "done" ? L("完成", "Done") : L("已接收", "Accepted"), tone: "ok" };
  if (m.status === "queued" || m.status === "held" || m.status === "waiting") return { icon: MessageSquare, word: L("排队中", "Queued"), tone: "wait" };
  return { icon: MessageSquare, word: "", tone: "" };
}

function dayOf(iso: string, now: number): "today" | "yesterday" | "earlier" {
  const t = new Date(iso);
  const d = new Date(now);
  const start = new Date(d.getFullYear(), d.getMonth(), d.getDate()).getTime();
  if (t.getTime() >= start) return "today";
  if (t.getTime() >= start - 86400000) return "yesterday";
  return "earlier";
}

/** 活动: a notification centre for one computer. What its agents are doing
 *  now, then what came and went for them lately (tasks, replies, questions,
 *  failures), newest first and by day; 需要你 keeps the ones that want a
 *  person. A notification opens its agent. */
export function ComputerActivity({ rows, now, onOpen }: { rows: AgentRow[]; now: number; onOpen: (r: AgentRow) => void }) {
  const [only, setOnly] = useState<"all" | "you">("all");
  const byName = new Map(rows.map((r) => [r.st.agent.name, r]));
  const hub = rows[0]?.hub;
  const seen = new Set<string>();
  const all = (hub?.overview?.recent || [])
    .filter((m) => byName.has(m.from) || byName.has(m.to))
    .filter((m) => (seen.has(m.id) ? false : (seen.add(m.id), true)))
    .sort((a, b) => Date.parse(b.updated_at) - Date.parse(a.updated_at))
    .slice(0, 60);
  const asking = all.filter(wants);
  const shown = only === "you" ? asking : all;
  const busy = rows.filter((r) => r.st.state === "working" || r.st.in_progress > 0 || r.st.queued > 0);
  const groups = (["today", "yesterday", "earlier"] as const)
    .map((d) => ({ d, items: shown.filter((m) => dayOf(m.updated_at, now) === d) }))
    .filter((g) => g.items.length);
  const dayName = { today: L("今天", "Today"), yesterday: L("昨天", "Yesterday"), earlier: L("更早", "Earlier") };
  const label = (n: string) => {
    const r = byName.get(n);
    return r ? nodeName(r.st.agent, r.hub) : personLabel(n, hub);
  };
  return (
    <div className="pcact" data-testid="pc-activity">
      <section className="pcact-now" aria-label={L("现在", "Now")}>
        <h3 className="pcact-h">{L("现在", "Now")}</h3>
        {busy.length ? (
          <div className="pcact-busy">
            {busy.map((r) => (
              <button key={r.st.agent.name} type="button" className="pcact-live" onClick={() => onOpen(r)}>
                <Avatar agent={r.st.agent} size={28} state={r.st.state} />
                <span className="pcact-live-who">
                  <span className="pcact-live-name">{nodeName(r.st.agent, r.hub)}</span>
                  <span className="pcact-live-what">{stateWords(r.st.state, r.st.agent.status_text, runnerUpdating(r.st.agent))}</span>
                </span>
                {(r.st.queued > 0) && <span className="pcact-count" title={L("排队的任务", "Tasks queued")}>+{r.st.queued}</span>}
              </button>
            ))}
          </div>
        ) : <p className="pcact-quiet">{rows.length ? L("这台电脑上的 agent 都闲着。", "Every agent on this computer is idle.") : L("这台电脑上还没有 agent。", "No agents on this computer yet.")}</p>}
      </section>
      <div className="pcact-bar">
        <h3 className="pcact-h">{L("通知", "Notifications")}</h3>
        <div className="seg seg-sm" role="radiogroup" aria-label={L("显示", "Show")}>
          <button type="button" role="radio" aria-checked={only === "all"} className={cn("seg-btn", only === "all" && "active")} onClick={() => setOnly("all")} data-testid="pc-activity-all">{L("全部", "All")}</button>
          <button type="button" role="radio" aria-checked={only === "you"} className={cn("seg-btn", only === "you" && "active")} onClick={() => setOnly("you")} data-testid="pc-activity-you">
            {L("需要你", "For you")}{asking.length > 0 && <small>{asking.length}</small>}
          </button>
        </div>
      </div>
      {!groups.length && (
        <p className="pcact-quiet pcact-none">{only === "you" ? L("没有等你处理的事。", "Nothing is waiting on you.") : L("最近这台电脑上没有动静。", "Nothing has happened on this computer lately.")}</p>
      )}
      {groups.map((g) => (
        <section key={g.d} className="pcact-group">
          <h4 className="pcact-day">{dayName[g.d]}</h4>
          {g.items.map((m) => {
            const r = byName.get(m.to) || byName.get(m.from)!;
            const k = kindOf(m);
            const Icon = k.icon;
            return (
              <button key={m.id} type="button" className={cn("pcact-note", wants(m) && "is-wants")} onClick={() => onOpen(r)} data-testid="pc-activity-note">
                <Avatar agent={r.st.agent} size={30} badge={false} />
                <span className="pcact-note-main">
                  <span className="pcact-note-top">
                    <span className="pcact-note-who">{label(m.from)} <span className="pcact-arrow">→</span> {label(m.to)}</span>
                    <span className="pcact-note-at">{timeAgo(m.updated_at, now)}</span>
                  </span>
                  <span className="pcact-note-body">{m.asking || summarize(m)}</span>
                  {k.word && <span className={cn("pcact-tag", `is-${k.tone}`)}><Icon className={cn(k.tone === "run" && "is-spinning")} />{k.word}</span>}
                </span>
              </button>
            );
          })}
        </section>
      ))}
    </div>
  );
}
