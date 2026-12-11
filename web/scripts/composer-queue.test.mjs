import assert from "node:assert/strict";
import { build } from "esbuild";
const built = await build({ entryPoints: [new URL("../src/lib/composer-queue.ts", import.meta.url).pathname], bundle: true, write: false, format: "esm" });
const { composerQueue } = await import(`data:text/javascript;base64,${Buffer.from(built.outputFiles[0].text).toString("base64")}`);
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
