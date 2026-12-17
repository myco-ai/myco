import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import { smokeSteps, shardCuts } from "./ui-smoke-shards.mjs";

const { labels, independent } = smokeSteps(await readFile(new URL("./ui-smoke.mjs", import.meta.url), "utf8"));
const weights = JSON.parse(await readFile(new URL("./ui-smoke-weights.json", import.meta.url), "utf8"));
assert(labels.length > 200, "the complete smoke inventory must be present");
assert.equal(new Set(labels).size, labels.length, "duplicate labels make shard assignment ambiguous");
assert.deepEqual(Object.keys(weights), labels.filter(label => Object.hasOwn(weights, label)), "measured weights must follow source order, without retired scenarios");
for (const weight of Object.values(weights)) assert(Number.isFinite(weight) && weight > 0);
for (const parts of [1, 2, 3, 4]) {
  const cuts = shardCuts(labels, independent, weights, parts);
  assert.equal(cuts.length, parts + 1);
  const covered = [];
  for (let i = 0; i < parts; i++) {
    assert(cuts[i] < cuts[i + 1], "each supported shard must contain scenarios");
    if (i) assert(independent.has(labels[cuts[i]]), "a shard must establish its own navigation");
    covered.push(...labels.slice(cuts[i], cuts[i + 1]));
  }
  assert.deepEqual(covered, labels, "all scenarios must run exactly once and in order");
}
const group = ["start", "dependent", "next", "dependent-next"];
assert.deepEqual(shardCuts(group, new Set(["start", "next"]), { start: 5, dependent: 100, next: 5, "dependent-next": 5 }, 2), [0, 2, 4]);
assert.deepEqual(shardCuts(group, new Set(["start", "next"]), {}, 1), [0, 4]);
assert.deepEqual(shardCuts(group, new Set(["start", "next"]), {}, 2), [0, 2, 4], "unmeasured scenarios retain the existing default weight");
assert.throws(() => shardCuts(group, new Set(), {}, 0), /positive integer/);
console.log(`UI shard coverage: ${labels.length} scenarios, independent boundaries, no omissions or duplication`);
