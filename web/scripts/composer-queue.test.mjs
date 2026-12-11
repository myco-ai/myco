import assert from "node:assert/strict";
import { build } from "esbuild";
const built = await build({ entryPoints: [new URL("../src/lib/composer-queue.ts", import.meta.url).pathname], bundle: true, write: false, format: "esm" });
const { composerQueue, queuedEditNeedsUpgrade, queuedEditRouteUnavailable } = await import(`data:text/javascript;base64,${Buffer.from(built.outputFiles[0].text).toString("base64")}`);
const current = { id: "running", type: "task", status: "acked", from: "@console:alice", to: "worker", attempts: 1 };
const next = { ...current, id: "next", status: "queued", attempts: 0, after: current.id };
const peerFirst = { ...current, id: "peer-first", from: "sender-agent" };
const peer = { ...next, id: "peer", from: "sender-agent", after: peerFirst.id };
const otherPerson = { ...next, id: "bob", from: "@console:bob" };
const mine = (sender) => sender === "@console:alice";
// Actual agent-to-agent task shape from message send: the dependency is open,
// but it belongs in the conversation, never in the viewer's draft queue.
assert.deepEqual(composerQueue([peerFirst, peer], "worker", mine), []);
assert.deepEqual(composerQueue([current, peerFirst, next, peer, otherPerson], "worker", mine), [next]);
for (const change of [
  { status: "delivered", attempts: 1 }, { status: "acked" }, { status: "held" },
  { status: "done" }, { status: "failed" }, { attempts: 1 },
  { ever_delivered: true }, { type: "note" }, { to: "another-worker" }, { after: "unknown" },
]) assert.deepEqual(composerQueue([current, { ...next, ...change }], "worker", mine), [], JSON.stringify(change));
assert.deepEqual(composerQueue([{ ...current, status: "done" }, next], "worker", mine), []);
const tail = { ...next, id: "tail", after: next.id };
assert.deepEqual(composerQueue([current, next, tail], "worker", mine), [next, tail]);
console.log("composer queue: sender, recipient, claim history, dependency and chain isolation passed");

for (const version of ["0.24.25", "v0.24.30", "0.19.23"]) assert.equal(queuedEditNeedsUpgrade(version), true, version);
for (const version of [undefined, "", "dev", "0.24.31", "v0.24.31-2-gabc123", "0.25.0"]) assert.equal(queuedEditNeedsUpgrade(version), false, version);
assert.equal(queuedEditNeedsUpgrade(undefined, true), true);
assert.equal(queuedEditRouteUnavailable({ status: 404, code: "not_found", message: "no route for POST /v1/console/messages/msg_queue/withdraw" }), true);
assert.equal(queuedEditRouteUnavailable({ status: 409, code: "hub_too_old" }), true);
assert.equal(queuedEditRouteUnavailable({ status: 404, code: "not_found", message: "message not found" }), false);
assert.equal(queuedEditRouteUnavailable({ status: 404, code: "not_found", message: "no route for POST /v1/console/messages/msg_queue/stop" }), false);
assert.equal(queuedEditRouteUnavailable({ status: 409, code: "invalid_state" }), false);
console.log("queued edit: old workspace preflight and missing-route guidance passed");
