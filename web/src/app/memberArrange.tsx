import { useEffect, useState } from "react";
import type { ReactNode } from "react";
import { ChevronRight } from "lucide-react";
import type { AgentRow } from "@/app/types";
import { asksYou, nodeName } from "@/app/nodes";
import { useSet } from "@/app/MemberGroups";
import { L } from "@/lib/i18n";
import { localPreferences, PREFERENCES_CHANGED } from "@/lib/localPreferences";
import { cn } from "@/lib/utils";

/*
 * How a project's conversation list is laid out (the column on the right):
 * grouped or not (by state, as Claude Code's project list does, or by the
 * project's own groups) and in which order within. Kept on this computer,
 * the same for every project; the coordinator always comes first.
 */
export type ArrangeGroup = "none" | "state" | "custom";
export type ArrangeSort = "busy" | "recent" | "name";
export type Arrange = { group?: ArrangeGroup; sort: ArrangeSort };

const KEY = "myco-members-arrange";
const CHANGED = "myco-members-arrange-changed";
function read(): Arrange {
  try {
    const v = JSON.parse(localPreferences.getItem(KEY) || "null") as Partial<Arrange> | null;
    const group = v?.group === "none" || v?.group === "state" || v?.group === "custom" ? v.group : undefined;
    const sort = v?.sort === "recent" || v?.sort === "name" ? v.sort : "busy";
    return { group, sort };
  } catch { return { sort: "busy" }; }
}
/** The arrangement, kept with the App's preferences (not only this
 *  window's storage, which may not keep it), the same in every list open. */
export function useArrange(): [Arrange, (a: Arrange) => void] {
  const [a, setA] = useState<Arrange>(read);
  useEffect(() => {
    const again = () => setA((old) => { const n = read(); return n.group === old.group && n.sort === old.sort ? old : n; });
    window.addEventListener(CHANGED, again);
    window.addEventListener(PREFERENCES_CHANGED, again);
    return () => { window.removeEventListener(CHANGED, again); window.removeEventListener(PREFERENCES_CHANGED, again); };
  }, []);
  return [a, (next) => {
    try { localPreferences.setItem(KEY, JSON.stringify(next)); } catch { /* not kept */ }
    setA(next);
    window.dispatchEvent(new Event(CHANGED));
  }];
}

/** Where a conversation stands, for grouping by state: waiting on your
 *  answer first, then at work, maybe stuck, with work queued, idle, those
 *  whose workspace cannot be reached now (what they show is old), away. */
export type StateGroup = "asking" | "working" | "stuck" | "queued" | "idle" | "unreached" | "offline";
const STATES: StateGroup[] = ["asking", "working", "stuck", "queued", "idle", "unreached", "offline"];
export function stateGroupOf(r: AgentRow): StateGroup {
  // (its workspace did not answer: its state is as it was then, not now;
  // grouped as idle, one hard at work would read as free)
  if (r.hub.stale) return "unreached";
  if (asksYou(r)) return "asking";
  if (r.st.state === "working") return "working";
  // (its session back to waiting for messages: left open, not stuck; it is
  // free for the next thing)
  if ((r.st.stale || 0) > 0) return r.st.inbox_wait === "open" && r.st.state !== "offline" ? "idle" : "stuck";
  if (r.st.state === "offline") return "offline";
  if ((r.st.queued || 0) > 0) return "queued";
  return "idle";
}
const stateLabel = (s: StateGroup) => s === "asking" ? L("等你回复", "Needs your input")
  : s === "working" ? L("在干活", "Working")
  : s === "stuck" ? L("可能卡住", "May be stuck")
  : s === "queued" ? L("有活在排队", "Work queued")
  : s === "offline" ? L("不在线", "Offline")
  : s === "unreached" ? L("连不上，状态是旧的", "Can't reach · state may be old")
  : L("空闲", "Idle");

/** The rows in the order asked for (busy first is the list as it came:
 *  orderMembers' order). */
export function sortRows(rows: AgentRow[], sort: ArrangeSort, activeAt: (r: AgentRow) => number): AgentRow[] {
  if (sort === "name") return [...rows].sort((a, b) => nodeName(a.st.agent, a.hub).localeCompare(nodeName(b.st.agent, b.hub)));
  if (sort === "recent") return [...rows].sort((a, b) => activeAt(b) - activeAt(a));
  return rows;
}

/** The rows by state, in STATES' order, the empty states left out. */
export function byState(rows: AgentRow[]): { name: string; state: StateGroup; rows: AgentRow[] }[] {
  return STATES.map((s) => ({ name: stateLabel(s), state: s, rows: rows.filter((r) => stateGroupOf(r) === s) })).filter((g) => g.rows.length);
}

/** The list by state: a folding heading for each state that has anyone,
 *  in STATES' order. */
export function StateGroups({ rows, row, lead }: { rows: AgentRow[]; row: (r: AgentRow) => ReactNode; lead?: ReactNode }) {
  const [folded, toggle] = useSet("myco-member-states-folded");
  return (
    <div className="mg mg-fold-style" data-testid="member-states">
      {lead}
      {byState(rows).map(({ state: s, rows: rs }) => {
        const open = !folded.has(s);
        return (
          <div key={s} className={cn("mg-group", open && "is-open", `is-state-${s}`)} data-state={s}>
            <button type="button" className="mg-head" aria-expanded={open} onClick={() => toggle(s)}>
              <ChevronRight className="mg-chev" />
              <span className={cn("mg-state-dot", `is-${s}`)} aria-hidden />
              <span className="mg-name">{stateLabel(s)}</span>
              <span className="mg-count">{rs.length}</span>
            </button>
            {open && rs.map(row)}
          </div>
        );
      })}
    </div>
  );
}
