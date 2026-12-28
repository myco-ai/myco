/** 推进中的事 (myco track): what an agent pushes forward, a few steps each.
 *  The agent ticks them; a person's step waits for their OK. Older hubs
 *  have no /v1/tracks. */
export interface Track {
  id: string;
  agent: string;
  project?: string;
  title: string;
  state: "active" | "done" | "dropped";
  steps: TrackStep[];
  /** the person ("@console:ann") the first step in hand waits for; with
   *  several in hand look at each (waitsFor) */
  waiting_for?: string;
  /** why it ended, in the agent's words */
  outcome?: string;
  created_at: string;
  updated_at: string;
  ended_at?: string;
}
export interface TrackStep {
  id: string;
  title: string;
  state: "todo" | "doing" | "done" | "skipped";
  /** it goes on at the same time as the step before it */
  together?: boolean;
  /** an agent, or a person's sender; absent: the track's agent */
  who?: string;
  note?: string;
  /** what to look at: a web address or a message's id */
  link?: string;
  /** how often a person was asked */
  round?: number;
  /** they wanted changes: it is with the agent again */
  returned?: { by: string; note: string; at: string };
  by?: string;
  /** ticked by the person's own OK */
  approved?: boolean;
  started_at?: string;
  done_at?: string;
}
/** The steps in hand: one, or several that go on together. */
export const inHand = (t: Track): TrackStep[] => t.steps.filter((s) => s.state === "doing");
/** The person whose OK a step waits for now, "" when it is with an agent. */
export const waitsFor = (t: Track, s: TrackStep): string =>
  t.state === "active" && s.state === "doing" && !s.returned && s.who?.startsWith("@console:") ? s.who : "";
/** The steps in groups: those that go on together in one, others alone. */
export function groups(steps: TrackStep[]): TrackStep[][] {
  const out: TrackStep[][] = [];
  for (const s of steps) {
    if (s.together && out.length) out[out.length - 1].push(s);
    else out.push([s]);
  }
  return out;
}
export interface TrackList { tracks: Track[] }
export interface TrackDecideRequest {
  step: string;
  round?: number;
  approve: boolean;
  /** what to change (required without approve) */
  note?: string;
  /** what the agent is told, in the App's language */
  body?: string;
}
