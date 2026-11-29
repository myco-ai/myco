import { useState } from "react";
import { ChevronDown, Target } from "lucide-react";
import { goalOutcomeWords, goalWaitingWords } from "@/app/Goals";
import { L, E, locale } from "@/lib/i18n";
import { cn } from "@/lib/utils";

/*
 * What a goal says in its chat (internal/app/goals.go), read as itself
 * instead of the hub's English text. Two kinds:
 *
 * A turn, the task the hub sends the agent in your name each round:
 *   Goal turn 3/16 · gol_…
 *   READ-ONLY OBJECTIVE: …
 *   DONE WHEN: …
 *   Deadline: 2026-11-29T13:38:14Z
 *   Previous summary: …
 *   Next step: …
 *   Advance this goal … (how to report: for the agent)
 *
 * The end (or a pause), the note the agent's goal sends you:
 *   Goal gol_…: achieved
 *   Objective: …
 *   Rounds: 4/16
 *   Progress: …
 *   Next step: …
 *   Reason: …
 *   [Waiting: …]
 *   [请决定下一步怎么做… / Please decide…]
 *
 * Both are the workspace's, not yours or the agent's words: a quiet card
 * (the workflow cards' look), a grey head line with the round, then what
 * matters in the App's language; the agent's instructions folded.
 */
export type GoalTurn = {
  id: string; round: number; max: number;
  objective: string; doneWhen: string; deadline: string;
  previous: string; next: string; rest: string;
};
export type GoalNote = {
  id: string; state: string; objective: string; round: number; max: number;
  progress: string; next: string; reason: string; waiting: string;
};

const TURN = /^Goal turn (\d+)\/(\d+) · (\S+)\nREAD-ONLY OBJECTIVE: ([\s\S]*?)\nDONE WHEN: ([\s\S]*?)\nDeadline: (\S*)\nPrevious summary: ([\s\S]*?)\nNext step: ([\s\S]*?)\n(Advance this goal[\s\S]*)$/;
const NOTE = /^Goal (\S+): (\w+)\nObjective: ([\s\S]*?)\nRounds: (\d+)\/(\d+)\nProgress: ([\s\S]*?)\nNext step: ([\s\S]*?)\nReason: ([\s\S]*?)(?:\nWaiting: ([\s\S]*?))?(?:\n请决定下一步怎么做[\s\S]*)?$/;

export function parseGoalTurn(body: string): GoalTurn | null {
  const m = TURN.exec(body.trim());
  if (!m) return null;
  return { round: +m[1], max: +m[2], id: m[3], objective: m[4].trim(), doneWhen: m[5].trim(), deadline: m[6], previous: m[7].trim(), next: m[8].trim(), rest: m[9].trim() };
}

export function parseGoalNote(body: string): GoalNote | null {
  const m = NOTE.exec(body.trim());
  if (!m) return null;
  return { id: m[1], state: m[2], objective: m[3].trim(), round: +m[4], max: +m[5], progress: m[6].trim(), next: m[7].trim(), reason: m[8].trim(), waiting: (m[9] || "").trim() };
}

const at = (iso: string) => {
  const d = new Date(iso);
  return Number.isNaN(d.getTime()) ? "" : d.toLocaleString(locale(), { month: "numeric", day: "numeric", hour: "2-digit", minute: "2-digit", hour12: false });
};

function Head({ round, max, deadline }: { round: number; max: number; deadline?: string }) {
  const due = deadline ? at(deadline) : "";
  const words = [L("目标", "Goal"), L(E`第 ${round}/${max} 轮`, E`round ${round} of ${max}`), due ? L(E`截止 ${due}`, E`due ${due}`) : ""].filter(Boolean).join(" · ");
  return (
    <div className="wfn-head goalm-head">
      <Target className="goalm-icon" aria-hidden />
      <span className="wfn-where" title={words}>{words}</span>
    </div>
  );
}

function Facts({ rows }: { rows: [string, string][] }) {
  const shown = rows.filter(([, v]) => v);
  if (!shown.length) return null;
  return (
    <dl className="goal-facts goalm-facts">
      {shown.map(([k, v]) => <div key={k} className="goalm-fact"><dt>{k}</dt><dd>{v}</dd></div>)}
    </dl>
  );
}

/** A round's task: what the goal is, what done means, where the last
 *  round got to; how the agent is to report, folded. */
export function GoalTurnCard({ turn }: { turn: GoalTurn }) {
  const [open, setOpen] = useState(false);
  return (
    <div className="wfn goalm" data-testid="goal-turn">
      <Head round={turn.round} max={turn.max} deadline={turn.deadline} />
      <div className="goalm-objective">{turn.objective}</div>
      <Facts rows={[
        [L("完成标准", "Done when"), turn.doneWhen],
        [L("上一轮", "Last round"), turn.previous],
        [L("下一步", "Next step"), turn.next],
      ]} />
      <button type="button" className="wfn-fold" aria-expanded={open} onClick={() => setOpen((o) => !o)} data-testid="goal-turn-more">
        <ChevronDown className="wfn-chev" /><span>{L("给 agent 的说明", "Instructions for the agent")}</span>
      </button>
      {/* (as written: a command's <summary> is not markup) */}
      {open && <div className="wfn-rest goalm-rest">{turn.rest}</div>}
    </div>
  );
}

/** How a goal ended (or paused, waiting on you): said in words, with the
 *  last progress and what was next. */
export function GoalNoteCard({ note }: { note: GoalNote }) {
  const rounds = note.reason === "round_limit";
  const word = note.state === "achieved" ? L("目标达成", "Goal achieved")
    : note.state === "abandoned" ? L("目标放弃了", "Goal given up")
    : note.state === "paused" ? L("目标暂停了，等你决定", "Goal paused, waiting for you")
    : rounds ? L("目标轮次用完了", "Goal out of rounds")
    : note.state === "expired" ? L("目标到期了", "Goal out of time")
    : note.state === "stopped" ? L("目标停止了", "Goal stopped")
    : note.state === "blocked" ? L("目标卡住了", "Goal blocked")
    : L(E`目标：${note.state}`, E`Goal: ${note.state}`);
  const why = rounds ? "" : note.reason;
  return (
    <div className={cn("wfn goalm goalm-note", `is-${note.state}`)} data-testid="goal-note">
      <Head round={note.round} max={note.max} />
      <div className="goalm-outcome"><b>{word}</b>{L(E`：${note.objective}`, E`: ${note.objective}`)}</div>
      <Facts rows={[
        [L("进展", "Progress"), note.progress],
        [L("下一步", "Next step"), note.next],
        [L("原因", "Why"), why && why !== note.progress ? goalOutcomeWords(why) : ""],
        [L("在等", "Waiting"), note.waiting ? goalWaitingWords(note.waiting) : ""],
      ]} />
      {note.state === "paused" && <div className="goal-note is-paused goalm-ask">{L("请决定下一步怎么做，确认后再恢复目标。", "Decide how to go on, then resume the goal.")}</div>}
    </div>
  );
}
