import assert from "node:assert/strict";
import { build } from "esbuild";
const built = await build({ entryPoints: [new URL("../src/lib/ime.ts", import.meta.url).pathname], bundle: true, write: false, format: "esm" });
const { createImeGuard } = await import(`data:text/javascript;base64,${Buffer.from(built.outputFiles[0].text).toString("base64")}`);
let time = 1000;
const enter = { key: "Enter", isComposing: false, keyCode: 13 };
const guard = () => createImeGuard(() => time);
// Chromium ordering: Enter belongs to an ongoing composition. Never cancel
// the IME's default commit, even if its native flag is missing.
let ime = guard();
ime.start();
assert.equal(ime.keyDown(enter), "composition");
ime.end();
ime.release();
assert.equal(ime.keyDown(enter), undefined, "the next physical Enter sends immediately");
// WebKit ordering: commit happens first; isComposing=false, keyCode=13.
ime = guard();
ime.start();
ime.end();
assert.equal(ime.keyDown(enter), "commit");
time += 1000;
assert.equal(ime.keyDown(enter), "commit", "holding the confirming key cannot send via repeat");
ime.release();
assert.equal(ime.keyDown(enter), undefined);
// Dispatch times identify the same gesture even if rendering delayed delivery,
// or WebKit delivered an older key event after compositionend.
ime = guard(); ime.end({ timeStamp: 2000 }); time += 5000;
assert.equal(ime.keyDown({ ...enter, timeStamp: 1999 }), "commit");
ime.release();
assert.equal(ime.keyDown({ ...enter, timeStamp: 2001 }), undefined);
// Native compatibility signals also work without compositionstart.
for (const event of [{ ...enter, isComposing: true }, { ...enter, keyCode: 229 }]) {
  ime = guard();
  assert.equal(ime.keyDown(event), "composition");
  ime.release();
  assert.equal(ime.keyDown(enter), undefined);
}
// Space/number selection, pointer selection, blur and another edit must not
// swallow the next send. Nor may a commit without keyup block Enter forever.
for (const finish of [i => i.release(), i => i.reset(), i => i.keyDown({ key: "a", isComposing: false, keyCode: 65 })]) {
  ime = guard(); ime.start(); ime.end(); finish(ime);
  assert.equal(ime.keyDown(enter), undefined);
}
ime = guard(); ime.end(); time += 100;
assert.equal(ime.keyDown(enter), undefined, "fallback expires without keyup");
// Each editor owns its state; one composition cannot block another editor.
ime = guard(); ime.start();
assert.equal(guard().keyDown(enter), undefined);
console.log("IME: both event orders, native flags/229, immediate second Enter, repeat, release, blur, expiry and input isolation passed");
