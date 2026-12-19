import assert from "node:assert/strict";
import { build } from "esbuild";

const built = await build({ entryPoints: [new URL("../src/app/run-state.ts", import.meta.url).pathname], bundle: true, write: false, format: "esm" });
const { pausedRun, currentWorkStatus, runningTasks, startupPhase, isAgentLog } = await import(`data:text/javascript;base64,${Buffer.from(built.outputFiles[0].text).toString("base64")}`);
const now = Date.UTC(2026, 10, 29);
const iso = (age) => new Date(now - age).toISOString();
const task = { id: "task", status: "acked", created_at: iso(300_000), updated_at: iso(300_000) };
const event = (kind, age, input) => ({ seq: 1, at: iso(age), data: { kind, input } });
const report = (age, body = "Current work") => ({ created_at: iso(age), body });

// No new output is not an execution-state signal, including a slow model or
// a progress-only agent. These failed under the old two-minute heuristic.
for (const kind of ["text", "thinking", "delta", "tool", "tool_result"]) {
  assert.equal(pausedRun([event(kind, 180_000, "make test")], task, [], now), false, kind);
}
assert.equal(pausedRun([], task, [report(180_000)], now), false, "quiet progress does not stop execution");
assert.equal(pausedRun([], task, [], now), false, "accepted task without trace");
for (const kind of ["usage", "turn_end"]) {
  assert.equal(pausedRun([event(kind, 5_000)], task, [], now), false, "answer handover grace");
  assert.equal(pausedRun([event(kind, 20_000)], task, [], now), true, "explicit end still stops");
  assert.equal(pausedRun([event(kind, 20_000)], task, [report(1_000)], now), false, "new progress resumes");
}
assert.equal(pausedRun([event("turn_end", 30_000), event("tool", 20_000, "make test")], task, [], now), false, "new execution after prior turn");
assert.equal(pausedRun([event("turn_end", 30_000), event("tool", 20_000, "myco inbox wait")], task, [], now), true, "inbox upkeep stays paused");
const held = { ...task, status: "held", updated_at: iso(10_000) };
for (const kind of ["usage", "turn_end"]) {
  const justHeld = { ...held, updated_at: iso(100) };
  assert.equal(pausedRun([event(kind, 1_000)], justHeld, [], now), true, "an explicit hold is not an answer still on its way");
  assert.equal(pausedRun([event("tool", 9_000, "make test"), event(kind, 1_000)], held, [], now + 20_000), true, "resumed work can end again");
}
assert.equal(pausedRun([], held, [report(1_000)], now), true, "held progress alone does not resume");
assert.equal(pausedRun([event("tool", 1_000, "myco message progress --body waiting")], held, [], now), true);
assert.equal(pausedRun([event("tool", 1_000, "make test")], held, [], now), false);

const agent = (age, text = "Session work") => ({ status_at: iso(age), status_text: text });
assert.equal(currentWorkStatus(task, [], agent(3600_000), now), undefined, "hour-old session status");
assert.equal(currentWorkStatus(task, [], agent(301_000), now), undefined, "status from an earlier task");
assert.equal(currentWorkStatus({ ...task, created_at: iso(30_000) }, [], agent(40_000), now), undefined, "recent status still belongs to an earlier task");
assert.equal(currentWorkStatus(task, [], { status_text: "undated" }, now), undefined);
assert.equal(currentWorkStatus(task, [report(180_000)], agent(3600_000), now), undefined, "expired progress becomes generic work");
assert.equal(currentWorkStatus(task, [report(30_000, "Latest\nDetails"), report(50_000, "Earlier")], agent(40_000), now), "Latest");
assert.equal(currentWorkStatus(task, [report(30_000)], agent(1_000), now), "Session work", "newer session observation supersedes older progress");
assert.equal(currentWorkStatus(task, [report(30_000)], agent(40_000), now, iso(10_000)), undefined, "a later supplement starts a new caption window");
assert.equal(currentWorkStatus(task, [report(1_000)], agent(3600_000), now, iso(10_000)), "Current work");
assert.equal(currentWorkStatus(task, [], agent(-60_000), now), undefined, "invalid future timestamps");
// Background tasks: running until their end; a run waiting on one is at
// work even after its run reported usage.
const taskStep = (age, data) => ({ seq: 1, at: iso(age), data: { kind: "task", ...data } });
const helpers = [
  taskStep(60_000, { id: "a", tool: "local_agent", input: "service", status: "running" }),
  taskStep(59_000, { id: "b", tool: "local_bash", input: "dev server", status: "running" }),
  taskStep(58_000, { id: "c", tool: "local_agent", input: "frontend", status: "running" }),
  taskStep(30_000, { id: "c", status: "completed", output: "done" }),
];
assert.deepEqual(runningTasks(helpers), [{ id: "a", what: "service", helper: true }, { id: "b", what: "dev server", helper: false }]);
assert.equal(pausedRun([...helpers, event("usage", 20_000)], task, [], now), false, "waiting on helpers is at work");
assert.equal(pausedRun([...helpers, taskStep(25_000, { id: "a", status: "failed" }), taskStep(25_000, { id: "b", status: "stopped" }), event("usage", 20_000)], task, [], now), true, "helpers ended");
const phase = (status, text) => ({ data: { kind: "status", status, text } });
const processing = phase("processing");
const waiting = phase("waiting_for_response");
const future = phase("future_phase", "Working on a future phase");
assert.equal(startupPhase([processing, waiting, future]), future, "latest phase with fallback");
assert.equal(startupPhase([processing, { data: { kind: "delta", stream: "thinking", id: "summary", text: "" } }]), processing);
for (const step of [
  { kind: "text", text: "First words" },
  { kind: "thinking", text: "Reasoning summary" },
  { kind: "delta", stream: "thinking", id: "summary", text: "First reasoning" },
  { kind: "delta", stream: "text", id: "answer", text: "First words" },
  { kind: "tool" },
  { kind: "tool_result" },
  { kind: "turn_end" },
  { kind: "usage" },
  { kind: "error" },
]) {
  const events = [processing, { data: step }, waiting];
  assert.equal(startupPhase(events), undefined, step.kind + " clears and late phases stay hidden");
  assert.equal(startupPhase([...events, processing, waiting]), waiting, "a new invocation has its own phase");
}
assert.equal(startupPhase([]), undefined, "another task cannot inherit a phase");
assert.equal(pausedRun([event("turn_end", 30_000), { ...processing, at: iso(1_000) }], task, [], now), false);
console.log("Run lifecycle and caption freshness regressions passed");

// Codex's own log, coloured or not, is not an error to show; a real one is.
assert.equal(isAgentLog("\x1b[2m2026-12-11T23:13:33.945489Z\x1b[0m \x1b[31mERROR\x1b[0m \x1b[2mrmcp::transport::worker\x1b[0m\x1b[2m:\x1b[0m worker quit with fatal: Transport channel closed"), true);
assert.equal(isAgentLog("[2m2026-12-11T23:13:33.945489Z[0m [31mERROR[0m [2mrmcp::transport::worker[0m[2m:[0m worker quit"), true);
assert.equal(isAgentLog("2026-11-21T22:55:01.029382Z ERROR codex_core::session: failed to record rollout items"), true);
assert.equal(isAgentLog("ERROR: unexpected status 401 Unauthorized"), false);
assert.equal(isAgentLog(undefined), false);
