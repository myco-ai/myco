/** Local, bounded conversation diagnostics. Saved records contain only clocks,
 * counts and random request IDs, never names, message text, URLs or credentials. */
type Stage = "view_ready" | "peer_ready" | "history_received" | "dom_ready" | "paint_opportunity";
type Switch = { n: number; mode: "project" | "loose"; started: number; stages: Partial<Record<Stage, number>>; cache?: boolean; messages?: number };
const switches = new Map<string, Switch>();
const summaries = new Map<number, object>();
let serial = 0, marks = 0;
const LIMIT = 32;
const key = (hub: string, agent: string) => `${hub}\u0000${agent}`;
function mark(name: string, detail: object) {
  try {
    if (++marks > 256) { performance.clearMarks("myco.conversation-switch"); performance.clearMarks("myco.conversation-request"); marks = 1; }
    performance.mark(name, { detail });
  } catch { /* Older web views still retain the bounded summary. */ }
}
export function beginConversationSwitch(hub: string, agent: string, mode: Switch["mode"]) {
  const entry: Switch = { n: ++serial, mode, started: performance.now(), stages: {} };
  switches.delete(key(hub, agent)); switches.set(key(hub, agent), entry);
  if (switches.size > LIMIT) switches.delete(switches.keys().next().value as string);
  mark("myco.conversation-switch", { n: entry.n, mode, stage: "selected", elapsed_ms: 0 });
  return entry.n;
}
export function conversationStage(hub: string, agent: string, stage: Stage, extra?: { cache?: boolean; messages?: number }, ticket?: number) {
  const entry = switches.get(key(hub, agent));
  if (!entry || (ticket !== undefined && ticket !== entry.n) || entry.stages[stage] !== undefined || performance.now() - entry.started > 60_000) return;
  Object.assign(entry, extra);
  entry.stages[stage] = Math.round(performance.now() - entry.started);
  const summary = { n: entry.n, mode: entry.mode, ...entry.stages, cache: entry.cache, messages: entry.messages };
  mark("myco.conversation-switch", { ...summary, stage });
  summaries.set(entry.n, summary);
  if (summaries.size > LIMIT) summaries.delete(summaries.keys().next().value as number);
  if (stage === "paint_opportunity" || (stage === "peer_ready" && entry.stages.paint_opportunity !== undefined)) {
    // Do not put synchronous storage writes on the switch/render path.
    window.setTimeout(() => { try { localStorage.setItem("myco.conversation-timings", JSON.stringify([...summaries.values()])); } catch { /* Storage is optional. */ } }, 0);
  }
}
export function conversationRequest(path: string, requestId: string, started: number, headersAt: number, bodyAt: number, parsedAt: number, status: number) {
  const kind = /\/exchanges(?:\?|$)/.test(path) ? "exchanges" : /\/threads\//.test(path) ? "thread" : /\/recent(?:\?|$)/.test(path) ? "recent" : "";
  if (!kind) return;
  mark("myco.conversation-request", { kind, request_id: requestId, status, fetch_ms: Math.round(headersAt-started), body_ms: Math.round(bodyAt-headersAt), parse_ms: Math.round(parsedAt-bodyAt), total_ms: Math.round(parsedAt-started) });
}
