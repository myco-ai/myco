/*
 * The hub's goal messages (internal/app/goals.go), read into their parts:
 * a round's task and the note when a goal ends or pauses. Plain text, no
 * UI, so it is tested on its own (scripts/goal-text.test.mjs). The hub
 * writes "Label: value"; a value may be empty, and an empty last one
 * loses its space when the message is trimmed, so each space after a
 * colon is optional.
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

const TURN = /^Goal turn (\d+)\/(\d+) · (\S+)\nREAD-ONLY OBJECTIVE: ?([\s\S]*?)\nDONE WHEN: ?([\s\S]*?)\nDeadline: ?(\S*)\nPrevious summary: ?([\s\S]*?)\nNext step: ?([\s\S]*?)\n(Advance this goal[\s\S]*)$/;
const NOTE = /^Goal (\S+): (\w+)\nObjective: ?([\s\S]*?)\nRounds: ?(\d+)\/(\d+)\nProgress: ?([\s\S]*?)\nNext step: ?([\s\S]*?)\nReason: ?([\s\S]*?)(?:\nWaiting: ?([\s\S]*?))?(?:\n请决定下一步怎么做[\s\S]*)?$/;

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

