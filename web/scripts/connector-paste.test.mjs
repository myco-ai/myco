import assert from "node:assert/strict";
import { build } from "esbuild";

const built = await build({ entryPoints: [new URL("../src/lib/connectorPaste.ts", import.meta.url).pathname], bundle: true, write: false, format: "esm" });
const { parseConnectorPaste: parse } = await import(`data:text/javascript;base64,${Buffer.from(built.outputFiles[0].text).toString("base64")}`);
const one = (text) => { const entries = parse(text); assert.equal(entries.length, 1); return entries[0]; };

assert.equal(one("https://mcp.linear.app/mcp").server.name, "linear");
assert.equal(one("https://mcp.linear.app/mcp/").server.auth, "oauth");
assert.equal(one('claude mcp add --transport http linear https://mcp.linear.app/mcp').preset, true);
assert.equal(one('claude mcp add linear --transport=http https://mcp.linear.app/mcp').server.name, "linear");
assert.deepEqual(one('claude mcp add --transport stdio -e API_KEY="private value" tracker -- npx -y @example/tracker').server.env, ["API_KEY"]);
assert.deepEqual(one('codex mcp add tracker --env API_KEY=private-value -- node "a file.js"').server.args, ["a file.js"]);
assert.equal(one('codex mcp add linear --url https://mcp.linear.app/mcp').server.auth, "oauth");
assert.equal(one('claude mcp add --transport http -H "Authorization: Bearer private-header" github https://api.githubcopilot.com/mcp/').server.header, "Authorization");
assert.deepEqual(one('{"mcpServers":{"tracker":{"command":"npx","args":["-y","package"],"env":{"TOKEN":"private-json"}}}}').server.env, ["TOKEN"]);
assert.equal(one('{"url":"https://example.com/mcp","headers":{"X-Key":"private-json-header"}}').server.auth, "header");
assert.equal(parse('{"mcpServers":{"one":{"command":"first"},"two":{"url":"https://example.com/mcp"}}}').length, 2);
assert.equal(one('https://custom.example.com/mcp').needsAdvanced, true);
assert.equal(one('{"url":"https://example.com/mcp","headers":{"X-One":"private-one","X-Two":"private-two"}}').issue, "multiple_headers");
assert.equal(one('claude mcp add -e TOKEN=private-env -H "Authorization: private-header" service https://example.com/mcp').issue, "mixed_auth");

const secretCases = [
  'claude mcp add -e TOKEN=private-one s -- node server.js',
  'codex mcp add s --env=TOKEN=private-two -- node server.js',
  'claude mcp add -H "X-Key: private-three" s https://example.com/mcp',
  '{"name":"s","command":"node","args":[],"env":{"TOKEN":"private-four"},"client_secret":"private-five","access_token":"private-six"}',
  '{"name":"s","url":"https://example.com/mcp","headers":{"Authorization":"private-seven"},"password":"private-eight"}',
];
for (const raw of secretCases) {
  const result = one(raw);
  assert.doesNotMatch(JSON.stringify(result), /private-/);
  assert.equal("client_secret" in result.server, false);
}
for (const raw of [
  "", "not a configuration", "http://external.example/mcp", "https://user:password@example.com/mcp",
  "https://example.com/mcp?token=private-url", "https://example.com/mcp#private-fragment",
  'claude mcp add x -- npx tool | sh', 'claude mcp add x -- npx $(whoami)',
  'claude mcp add -e TOKEN=private x -- node "unfinished',
  'codex mcp add x --env BAD-NAME=private -- node app.js',
  '{"mcpServers":{"ok":{"command":"node"},"bad":{"unknown":"value"}}}',
  '{"name":"s","command":"docker","args":["run","-e","TOKEN=private"]}',
  '{"name":"s","url":"https://example.com/mcp","headers":{"Bad Header":"private"}}',
  '{"name":"s","command":"node","args":[1]}', "x".repeat(65_537),
]) assert.deepEqual(parse(raw), [], "invalid input must not become a definition");

console.log("Connector paste recognition and credential redaction passed");

const statusBuilt = await build({ entryPoints: [new URL("../src/lib/connectorStatus.ts", import.meta.url).pathname], bundle: true, write: false, format: "esm" });
const { summarizeConnector } = await import(`data:text/javascript;base64,${Buffer.from(statusBuilt.outputFiles[0].text).toString("base64")}`);
const computer = (status, online = true, canOperate = true, local = false) => ({ machine: { online }, status, canOperate, local });
assert.equal(summarizeConnector({ enabled: true }, [computer("ok"), computer("expired", false)]).status, "ok", "offline expired status must not override an online computer");
assert.equal(summarizeConnector({}, [computer("ok"), computer("expired", true, false)]).status, "ok", "non-owned status must not override manageable computers");
assert.equal(summarizeConnector({}, [computer("needs_key"), computer("expired"), computer("unreachable")]).status, "expired");
assert.equal(summarizeConnector({}, [computer("ok"), computer("needs_sign_in")]).status, "needs_sign_in");
assert.equal(summarizeConnector({}, [computer("expired", false)]).status, "offline");
assert.equal(summarizeConnector({ enabled: false }, [computer("expired")]).status, "disabled");
assert.equal(summarizeConnector({}, [computer("ok", true, false)]).status, "unavailable");
const local = computer("needs_key", true, true, true);
assert.equal(summarizeConnector({}, [computer("needs_key"), local]).computer, local, "equal severity prioritizes this computer");
console.log("Connector summary priorities and offline/ownership rules passed");
