import assert from "node:assert/strict";
import { build } from "esbuild";

// The App's read-later helper: the link in shared text (read-later-link.ts).
// (A proposed automation's schedule in words is checked by the UI smoke.)
const built = await build({
  entryPoints: [new URL("../src/app/read-later-link.ts", import.meta.url).pathname],
  bundle: true, write: false, format: "esm",
});
const { findLink } = await import(`data:text/javascript;base64,${Buffer.from(built.outputFiles[0].text).toString("base64")}`);

assert.equal(findLink("Look at this https://example.com/a?b=1, great"), "https://example.com/a?b=1");
assert.equal(findLink("【标题】 https://mp.weixin.qq.com/s/abc。"), "https://mp.weixin.qq.com/s/abc");
assert.equal(findLink("  example.com/x "), "example.com/x");
assert.equal(findLink("no link here"), "");
assert.equal(findLink("a@b.com"), "");

console.log("Read later: links in shared text pass");
