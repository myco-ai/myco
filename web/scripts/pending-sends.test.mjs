import assert from "node:assert/strict";
import { build } from "esbuild";

const built = await build({ entryPoints: [new URL("../src/app/pendingSends.ts", import.meta.url).pathname], bundle: true, write: false, format: "esm" });
const { setPendingSend, clearPendingSend, landPendingSend } = await import(`data:text/javascript;base64,${Buffer.from(built.outputFiles[0].text).toString("base64")}`);
globalThis.window = new EventTarget();
globalThis.CustomEvent ??= class extends Event {
  constructor(type, options) { super(type); this.detail = options.detail; }
};
const events = [];
window.addEventListener("myco-pending-send", (event) => events.push(event.detail));
const key = "workspace/conversation";
// Identical values are still different requests: timestamps and body text
// cannot identify which send owns the slot after a view is remounted.
const older = { body: "same text", files: [], at: 123 };
const newer = { body: "same text", files: [], at: 123 };
setPendingSend(key, older);
setPendingSend(key, newer);
const before = events.length;
assert.equal(clearPendingSend(key, older), false, "an older ACK must not clear the newer request");
assert.equal(events.length, before, "stale cleanup must not announce a state change");
landPendingSend(key, { id: "older-ack" });
assert.equal(events.at(-1).landed.id, "older-ack", "the old message still lands in its conversation");
assert.equal(clearPendingSend(key, newer), true, "the newer request must still own its slot");
assert.equal(clearPendingSend(key, newer), false, "cleanup is idempotent");

setPendingSend(key, older);
setPendingSend("another-conversation", newer);
assert.equal(clearPendingSend(key, newer), false, "ownership is scoped to the conversation");
assert.equal(clearPendingSend(key, older), true);
assert.equal(clearPendingSend("another-conversation", newer), true);
console.log("Pending sends retain request ownership across overlapping ACKs.");
