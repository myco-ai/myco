import assert from "node:assert/strict";
import { build } from "esbuild";

// The hub's goal messages (internal/app/goals.go), exactly as it writes
// them, read into their parts by goalText.ts.
const built = await build({
  entryPoints: [new URL("../src/app/goalText.ts", import.meta.url).pathname],
  bundle: true,
  write: false,
  format: "esm",
});
const { parseGoalTurn, parseGoalNote } = await import(`data:text/javascript;base64,${Buffer.from(built.outputFiles[0].text).toString("base64")}`);

const instructions = "Advance this goal while respecting the owner's permissions. Important actions still require human approval. Before finishing this turn, run myco goal report --id gol_x --summary <summary> --progressed (or --no-progress). For success use --achieved --reason <reason>; if impossible use --abandoned --reason <reason>; if blocked use --blocked. Do not wait for another user message. Report is bound to MYCO_MESSAGE_ID; do not report on behalf of another turn.";

// A first round: no previous summary, no next step (empty values).
const first = parseGoalTurn(`Goal turn 1/16 · gol_x\nREAD-ONLY OBJECTIVE: 看看进度，跟进到上线\nDONE WHEN: 第一版上线\nDeadline: 2026-11-29T13:38:14Z\nPrevious summary: \nNext step: \n${instructions}`);
assert.ok(first, "a first round is read");
assert.equal(first.round, 1);
assert.equal(first.max, 16);
assert.equal(first.id, "gol_x");
assert.equal(first.objective, "看看进度，跟进到上线");
assert.equal(first.doneWhen, "第一版上线");
assert.equal(first.deadline, "2026-11-29T13:38:14Z");
assert.equal(first.previous, "");
assert.equal(first.next, "");
assert.ok(first.rest.startsWith("Advance this goal"));

// Stopped with nothing next and no reason: the message ends in "Reason: ",
// whose space trimming takes (the case seen in the App).
const stopped = parseGoalNote("Goal gol_x: stopped\nObjective: 看看进度\nRounds: 1/16\nProgress: 代码已在 main；上线卡在令牌授权。\nNext step: \nReason: ");
assert.ok(stopped, "a note ending in an empty reason is read");
assert.equal(stopped.state, "stopped");
assert.equal(stopped.round, 1);
assert.equal(stopped.progress, "代码已在 main；上线卡在令牌授权。");
assert.equal(stopped.next, "");
assert.equal(stopped.reason, "");

// Achieved, with a reason; progress over two lines.
const done = parseGoalNote("Goal gol_y: achieved\nObjective: 改成能重入\nRounds: 4/16\nProgress: 加了锁文件\n和测试\nNext step: \nReason: 第 4 轮：重复启动只会留一个进程");
assert.equal(done.state, "achieved");
assert.equal(done.progress, "加了锁文件\n和测试");
assert.equal(done.reason, "第 4 轮：重复启动只会留一个进程");

// Paused: what it waits on, and the bilingual line asking you to decide.
const paused = parseGoalNote("Goal gol_z: paused\nObjective: 让 CI 跑通\nRounds: 4/16\nProgress: 排不到构建机\nNext step: 换一台\nReason: blocked or four rounds without progress\nWaiting: agent busy: 2 open tasks\n请决定下一步怎么做，确认后再恢复目标。 / Please decide how to continue; resume the goal after your decision.");
assert.equal(paused.state, "paused");
assert.equal(paused.reason, "blocked or four rounds without progress");
assert.equal(paused.waiting, "agent busy: 2 open tasks");
assert.equal(paused.next, "换一台");

// Anything else is not a goal's.
assert.equal(parseGoalNote("Goal: ship it"), null);
assert.equal(parseGoalTurn("Goal turn soon"), null);

console.log("goal text: rounds and notes, empty values and trailing labels passed");
