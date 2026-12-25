#!/usr/bin/env node
// App UI smoke test: builds the App once, then opens every App page and the
// main dialogs with Playwright at two window sizes in light and dark, saves
// one screenshot each under web/ui-smoke/, and fails on console errors or
// uncaught page errors. The four sizes and themes run at the same time, each
// against its own mock backend and a small server for the built App, so a
// step in one never sees what another did.
//
//   cd web && npm run test:ui
//   npm run test:ui -- --only 单聊            # just the steps whose name has 单聊
//   npm run test:ui -- --combo 1200-light     # one size and theme (or 760-dark, ...)
//   npm run test:ui -- --language-gate      # required macOS WebKit language checks, no retry
//   npm run test:ui -- --browser webkit       # use WebKit for selected UI steps
//   npm run test:ui -- --serial               # one after another (easier to read)
//   npm run test:ui -- --shard 2/3            # the second third of the steps (CI runs the parts in parallel)
//   npm run test:ui -- --write-weights        # after a full run, save each step's time for balancing the parts
//
// A step that fails is tried once more after reloading the App: if it passes
// then, it was flaky (listed in ui-smoke/flakes.json and the CI job summary)
// and the run still passes; failing twice fails the run.
//
// Environment:
//   UI_SMOKE_PORT        first port of the App servers (default 5173; one each)
//   UI_SMOKE_MOCK_PORT   first port of the mock backends (default 7781)
//   UI_SMOKE_OUT         where screenshots and the built App go (default web/ui-smoke)
//   UI_SMOKE_SCALE       screenshots' device scale (default 1; 2 for ones people see)
//   UI_SMOKE_EXECUTABLE  a Chromium/Chrome binary to drive, if Playwright's
//                        own browser is not downloaded on this machine
//
// This script never downloads browsers: Playwright and its browser must
// already be installed where Node can find them (web/node_modules, a global
// npm root, or NODE_PATH).
import { spawn, spawnSync, execFileSync } from "node:child_process";
import { createServer } from "node:net";
import http from "node:http";
import ts from "typescript";
import { appsPath } from "../apps-paths.mjs";
import { AsyncLocalStorage } from "node:async_hooks";
import { createHash } from "node:crypto";
import { setTimeout as delay } from "node:timers/promises";
import { mkdir, access, readFile, writeFile } from "node:fs/promises";
import { createRequire } from "node:module";
import path from "node:path";
import { fileURLToPath, pathToFileURL } from "node:url";
import { reloadCancellation } from "./language-gate-reload.mjs";
import { smokeSteps, shardCuts } from "./ui-smoke-shards.mjs";

execFileSync(process.execPath,[fileURLToPath(new URL("./ui-smoke-shards.test.mjs",import.meta.url))],{stdio:"inherit"});
execFileSync(process.execPath,[fileURLToPath(new URL("./pending-sends.test.mjs",import.meta.url))],{stdio:"inherit"});

execFileSync(process.execPath,[fileURLToPath(new URL("./run-state.test.mjs",import.meta.url))],{stdio:"inherit"});
execFileSync(process.execPath,[fileURLToPath(new URL("./agent-work.test.mjs",import.meta.url))],{stdio:"inherit"});
execFileSync(process.execPath,[fileURLToPath(new URL("./composer-queue.test.mjs",import.meta.url))],{stdio:"inherit"});
execFileSync(process.execPath,[fileURLToPath(new URL("./conversation-timing.test.mjs",import.meta.url))],{stdio:"inherit"});
execFileSync(process.execPath,[fileURLToPath(new URL("./runner-state.test.mjs",import.meta.url))],{stdio:"inherit"});
execFileSync(process.execPath,[fileURLToPath(new URL("./refresh-lane.test.mjs",import.meta.url))],{stdio:"inherit"});
execFileSync(process.execPath,[fileURLToPath(new URL("./voice-presets.test.mjs",import.meta.url))],{stdio:"inherit"});
execFileSync(process.execPath,[fileURLToPath(new URL("./page-links.test.mjs",import.meta.url))],{stdio:"inherit"});
execFileSync(process.execPath,[fileURLToPath(new URL("./fork.test.mjs",import.meta.url))],{stdio:"inherit"});
execFileSync(process.execPath,[fileURLToPath(new URL("./upgrade.test.mjs",import.meta.url))],{stdio:"inherit"});
execFileSync(process.execPath,[fileURLToPath(new URL("./i18n.test.mjs",import.meta.url))],{stdio:"inherit"});
execFileSync(process.execPath,[fileURLToPath(new URL("./i18n-catalog.mjs",import.meta.url)),"--check"],{stdio:"inherit"});
// (the hub's goal messages read as the App's cards: their parser, on its own)
execFileSync(process.execPath,[fileURLToPath(new URL("./goal-text.test.mjs",import.meta.url))],{stdio:"inherit"});
execFileSync(process.execPath,[fileURLToPath(new URL("./wake-text.test.mjs",import.meta.url))],{stdio:"inherit"});
execFileSync(process.execPath,[fileURLToPath(new URL("./read-later.test.mjs",import.meta.url))],{stdio:"inherit"});
if (process.argv.includes("--language-gate")) execFileSync(process.execPath,[fileURLToPath(new URL("./language-gate-reload.test.mjs",import.meta.url))],{stdio:"inherit"});

const pageRouteScript = ts.transpileModule(await readFile(appsPath("templates", "src", "_lib", "page-route.ts"),"utf8"),{compilerOptions:{module:ts.ModuleKind.ES2022,target:ts.ScriptTarget.ES2022}}).outputText.replace(/^export /gm,"") + "\nwindow.__routeModule={subscribeAppRoute};";
const WEB = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
// UI_SMOKE_OUT: where screenshots and the built App go (default web/ui-smoke;
// give each run its own when several run on one machine).
const OUT = process.env.UI_SMOKE_OUT ? path.resolve(process.env.UI_SMOKE_OUT) : path.join(WEB, "ui-smoke");
const HOST = "127.0.0.1";
// A 1x1 PNG, for choosing a picture as a face.
const TINY_PNG = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg==";
const APP_PORT = Number(process.env.UI_SMOKE_PORT || 5173);
const MOCK_PORT = Number(process.env.UI_SMOKE_MOCK_PORT || 7781);
const VIEWPORTS = [
  { width: 1200, height: 800 },
  { width: 760, height: 800 },
];
const SCHEMES = ["light", "dark"];

// Command line: --only <text> (steps whose name has it), --combo <w-scheme>
// (repeatable or comma separated), --serial.
function flag(name) {
  const out = [];
  const argv = process.argv.slice(2);
  argv.forEach((a, i) => {
    if (a === `--${name}` && argv[i + 1]) out.push(argv[i + 1]);
    else if (a.startsWith(`--${name}=`)) out.push(a.slice(name.length + 3));
  });
  return out.flatMap((x) => x.split(",")).map((x) => x.trim()).filter(Boolean);
}
const LANGUAGE_GATE = process.argv.includes("--language-gate");
const LANGUAGE_STEPS = ["七种语言 · 首次使用和连接", "设置 · 七种语言核心流程"];
const ONLY = LANGUAGE_GATE ? LANGUAGE_STEPS : flag("only");
const BROWSER = flag("browser")[0] || (LANGUAGE_GATE ? "webkit" : "chromium");
if (!["chromium", "webkit"].includes(BROWSER)) throw Error(`Unsupported UI browser: ${BROWSER}`);
const NO_RETRY = LANGUAGE_GATE || process.argv.includes("--no-retry");
// --shard i/n: the i-th of n consecutive parts of each window's steps (steps
// build on the ones before them, so a part keeps its run of them in order).
const SHARD = (() => {
  const v = flag("shard")[0];
  if (!v) return null;
  const m = /^(\d+)\/(\d+)$/.exec(v);
  if (!m || +m[1] < 1 || +m[1] > +m[2]) throw new Error(`--shard wants i/n (1 ≤ i ≤ n), got ${v}`);
  return { i: +m[1], n: +m[2] };
})();
const COMBOS = flag("combo");
const SERIAL = process.argv.includes("--serial");
if (LANGUAGE_GATE && (process.platform !== "darwin" || BROWSER !== "webkit" || SHARD || COMBOS.length || flag("only").length)) {
  throw Error("The language gate requires macOS WebKit, both language steps and all four size/theme combinations");
}

// What each running size and theme has of its own: its mock backend, the
// App's address, its log and the step it is on.
const runCtx = new AsyncLocalStorage();
const run = () => runCtx.getStore();
const mockPort = () => run()?.mockPort ?? MOCK_PORT;

const children = [];
let stopping = false;
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

// Inside a size and theme the lines are kept and printed together when it
// ends, so four at once do not interleave.
function log(...args) {
  const r = run();
  if (r && LANGUAGE_GATE) console.log(`[${r.matrix}]`, ...args);
  else if (r) r.lines.push(args.join(" "));
  else console.log(...args);
}

function portHint(port) {
  return process.platform === "win32"
    ? `find the process with: netstat -ano | findstr :${port}`
    : `find the process with: lsof -nP -iTCP:${port} -sTCP:LISTEN   (or: ss -ltnp 'sport = :${port}')`;
}

function portFree(port) {
  return new Promise((resolve, reject) => {
    const srv = createServer();
    srv.once("error", (err) => (err.code === "EADDRINUSE" ? resolve(false) : reject(err)));
    srv.once("listening", () => srv.close(() => resolve(true)));
    srv.listen({ port, host: HOST, exclusive: true });
  });
}

async function requirePort(port, what) {
  if (await portFree(port)) return;
  throw new Error(
    `Port ${port} is already in use (needed for ${what}).\n` +
    `Stop whatever is using it, then run again. ${portHint(port)}`,
  );
}

function start(name, args, env) {
  const child = spawn(process.execPath, args, {
    cwd: WEB,
    env: { ...process.env, NO_COLOR: "1", FORCE_COLOR: "0", ...env },
    stdio: ["ignore", "pipe", "pipe"],
    detached: process.platform !== "win32",
  });
  let output = "";
  const collect = (chunk) => {
    output = (output + chunk.toString()).slice(-6000);
  };
  child.stdout.on("data", collect);
  child.stderr.on("data", collect);
  child.on("error", (err) => {
    output += `\n${err.stack || err}`;
  });
  child.label = name;
  child.output = () => output.trim() || "(no output)";
  children.push(child);
  return child;
}

function stop(child) {
  if (!child || child.exitCode !== null || child.signalCode) return;
  try {
    if (process.platform === "win32") {
      spawnSync("taskkill", ["/pid", String(child.pid), "/T", "/F"], { stdio: "ignore" });
    } else {
      // Negative pid: the whole process group (Vite may start esbuild).
      process.kill(-child.pid, "SIGTERM");
    }
  } catch {
    try { child.kill("SIGTERM"); } catch { /* already gone */ }
  }
}

function stopAll() {
  if (stopping) return;
  stopping = true;
  for (const child of children) stop(child);
}

process.on("exit", stopAll);
process.on("SIGINT", () => { stopAll(); process.exit(130); });
process.on("SIGTERM", () => { stopAll(); process.exit(143); });

async function waitForHttp(url, child) {
  const deadline = Date.now() + 60_000;
  while (Date.now() < deadline) {
    if (child.exitCode !== null) {
      throw new Error(`${child.label} stopped before it was ready (exit ${child.exitCode}).\n${child.output()}`);
    }
    try {
      const res = await fetch(url);
      if (res.ok || res.status < 500) return;
    } catch {
      // not listening yet
    }
    await sleep(250);
  }
  throw new Error(`Timed out waiting for ${child.label} at ${url}.\n${child.output()}`);
}

async function loadPlaywright() {
  const attempts = [];
  const tryImport = async (specifier, label) => {
    try {
      const mod = await import(specifier);
      return { label, browserType: mod[BROWSER] ?? mod.default?.[BROWSER] };
    } catch (err) {
      attempts.push(`${label}: ${err.code || err.message}`);
      return null;
    }
  };

  const local = await tryImport("playwright", "playwright (web/node_modules)");
  if (local) return local;
  const core = await tryImport("playwright-core", "playwright-core (web/node_modules)");
  if (core) return core;

  const roots = [];
  try {
    const npm = process.platform === "win32" ? "npm.cmd" : "npm";
    roots.push(execFileSync(npm, ["root", "-g"], { encoding: "utf8" }).trim());
  } catch { /* npm not available */ }
  for (const dir of (process.env.NODE_PATH || "").split(path.delimiter)) {
    if (dir) roots.push(dir);
  }
  for (const root of roots.filter(Boolean)) {
    // These are node_modules directories themselves, not project roots.
    const fromRoot = createRequire(path.join(root, "noop.js"));
    for (const pkg of ["playwright", "playwright-core"]) {
      try {
        const resolved = fromRoot.resolve(pkg);
        const mod = await import(pathToFileURL(resolved).href);
        return { label: `${pkg} (${resolved})`, browserType: mod[BROWSER] ?? mod.default?.[BROWSER] };
      } catch (err) {
        attempts.push(`${pkg} under ${root}: ${err.code || err.message}`);
      }
    }
  }

  throw new Error(
    "Playwright is not installed where this script can find it.\n" +
    "This script does not run `playwright install`; install the package and its browser first " +
    "(or point UI_SMOKE_EXECUTABLE at an existing Chromium/Chrome).\n" +
    `Checked:\n  ${attempts.join("\n  ")}`,
  );
}

// The page a failure belongs to, set by step(); the window it happened in.
const problems = [];
const seenProblems = new Set();

function addProblem(r, kind, text, where) {
  const key = `${r.matrix} ${r.step} ${kind} ${text}`;
  if (seenProblems.has(key)) return;
  seenProblems.add(key);
  problems.push({ matrix: r.matrix, step: r.step, kind, text, where });
}

function reportProblems() {
  if (problems.length === 0) {
    log("✓ 没有非预期 console error 或 pageerror。");
    return;
  }
  console.error(`\n✖ 发现 ${problems.length} 个页面错误：`);
  for (const p of problems) {
    const matrix = p.matrix ? `${p.matrix} · ` : "";
    console.error(`  [${matrix}${p.step}] ${p.kind}: ${p.text}${p.where ? `\n    ${p.where}` : ""}`);
  }
  process.exitCode = 1;
}

const intentionalPublicNotReady = new WeakSet();
const intentionalConnectFailure = new WeakSet();
const intentionalPageOriginBusy = new WeakSet();
const intentionalUpgradeAckLoss = new WeakSet();
const intentionalDraftSendFailure = new WeakSet();
const intentionalSecretSaveFailure = new WeakSet();
const intentionalImportUnsupported = new WeakSet();
const intentionalFolderUpgrade = new WeakSet();
// Pages whose app library is made to fail on purpose (出错 · 显示请求编号).
const intentionalTemplatesFail = new WeakSet();
const intentionalQueueClaim = new WeakSet();
const intentionalQueueOldHub = new WeakSet();
// The roster step makes /roster answer 404 on purpose (a hub before the route).
const intentionalRosterOldHub = new WeakSet();

function watchPage(page, size, scheme) {
  // Page events come outside this run's async context: keep it here.
  const r = run();
  page.on("console", (msg) => {
    if (msg.type() !== "error") return;
    const loc = msg.location();
    const where = loc.url ? `${loc.url}:${loc.lineNumber || 0}:${loc.columnNumber || 0}` : "";
    // Older App backends and the standalone web console intentionally have
    // no local preference service; the client keeps their browser storage path.
    if (msg.text().includes("404") && /\/app\/preferences:\d/.test(where)) return;
    // On purpose: Claude on this computer cannot sign in until a way is
    // picked (添加 agent: the sign-in card, then it starts).
    if (msg.text().includes("502") && where.includes("/machines/m_studio/spawn")) return;
    // On purpose: Bench Linux's myco is too old to say how many agents it
    // runs at once (单聊 · 等待电脑名额: the App says to upgrade it).
    if (msg.text().includes("409") && where.includes("/machines/m_bench/concurrency")) return;
    if (msg.text().includes("409") && (where.includes("/machines/m_bench/files") || where.includes("/machines/m_office/files"))) return;
    // VPS 东京 turns its files down until its owner is confirmed there.
    if (msg.text().includes("403") && where.includes("/machines/m_vps/files")) return;
    // On purpose: 这台电脑 · 一键修复 turns off starting sessions here; a
    // draft opened before the App hears of it asks what this computer has
    // and is told it cannot say (409), and the dialog says how to fix it.
    if (msg.text().includes("409") && where.includes("/machines/m_studio/info")) return;
    // On purpose: 设置 · 模型供应商 tests a wrong key (the vendor says 401).
    if (msg.text().includes("502") && /\/providers\/test$/.test(where.replace(/:\d+:\d+$/, ""))) return;
    // On purpose: 单聊 · 网络不好 cuts the chat's polls off.
    if (msg.text().includes("ERR_FAILED") && /\/(exchanges|thread)\b/.test(where)) return;
    // On purpose: a page asks before it uses this computer (网页 · 用电脑前先问:
    // the App backend answers consent_required, a 403, and the App asks).
    if (msg.text().includes("403") && /\/app\/os\/call\b/.test(where)) return;
    // On purpose: a chat links to a page deleted since (网页 · 应用内直达链接:
    // its card finds it gone, 404, and draws nothing).
    if (msg.text().includes("404") && /\/pages\/pg_deleted:/.test(where)) return;
    // This fixture deliberately returns the real backend's not-ready status.
    if (intentionalPublicNotReady.has(page) && msg.text().includes("503") && /\/app\/local\/hub:/.test(where)) return;
    // Connect deliberately exercises registration and cleanup failures; only
    // its scoped endpoint/status is expected, not accounts, QR or other errors.
    if (intentionalConnectFailure.has(page) && msg.text().includes("503") && /\/app\/local\/connect(?:\?[^:]*)?:\d/.test(where)) return;
    // This fixture deliberately keeps the saved page origin occupied.
    if (intentionalTemplatesFail.has(page) && msg.text().includes("500") && /\/app\/hubs\/[^/]+\/templates:/.test(where)) return;
    if (intentionalPageOriginBusy.has(page) && msg.text().includes("503") && /\/app\/hubs\/[^/]+\/pages\/pg_release\/open:/.test(where)) return;
    // The receipt test records success before deliberately losing the POST acknowledgement.
    if (intentionalUpgradeAckLoss.has(page) && msg.text().includes("503") && /\/app\/local\/upgrade:\d/.test(where)) return;
    if (intentionalDraftSendFailure.has(page) && msg.text().includes("503") && /\/app\/hubs\/[^/]+\/messages:\d/.test(where)) return;
    // Only this page's controlled secret-save failure window, never other 503s.
    if (intentionalSecretSaveFailure.has(page) && msg.text().includes("503") && /\/app\/hubs\/hub_studio\/secrets\/enter:\d+:\d+$/.test(where)) return;
    // Only the Orca unsupported-source fixture deliberately returns this 400.
    if (intentionalFolderUpgrade.has(page) && /403|409/.test(msg.text()) && /\/machines\/m_vps\/(dirs|upgrade)|\/hubs\/hub_studio\/upgrade/.test(where)) return;
    if (intentionalImportUnsupported.has(page) && msg.text().includes("400") && /\/app\/local\/import-sessions\?from=orca:/.test(where)) return;
    if (intentionalQueueOldHub.has(page) && msg.text().includes("404") && /\/messages\/queue-old\/withdraw:/.test(where)) return;
    if (intentionalRosterOldHub.has(page) && msg.text().includes("404") && /\/app\/hubs\/[^/]+\/roster\?/.test(where)) return;
    if (intentionalQueueClaim.has(page) && msg.text().includes("409") && /\/messages\/queue-mine\/withdraw:/.test(where)) return;
    addProblem(r, "console", msg.text(), where);
  });
  page.on("pageerror", (err) => {
    addProblem(r, "pageerror", err.stack || String(err), "");
  });
  page.on("crash", () => addProblem(r, "crash", "The page crashed", `${size.width}×${size.height} ${scheme}`));
}

async function settle(page, ms = 700) {
  await page.waitForTimeout(ms);
  await page.evaluate(async () => { await document.fonts?.ready; }).catch(() => undefined);
}

// The App at rest uses little CPU: a render loop (a state set on every
// render) keeps the main thread busy without showing anything wrong.
async function staysIdle(page, what, ms = 2000) {
  const cdp = await page.context().newCDPSession(page);
  try {
    await cdp.send("Performance.enable");
    const busy = async () => (await cdp.send("Performance.getMetrics")).metrics.find((x) => x.name === "TaskDuration").value;
    const a = await busy();
    await page.waitForTimeout(ms);
    const share = (await busy() - a) / (ms / 1000);
    if (share > 0.5) throw new Error(`${what}时 App 应该闲着，实际主线程忙了 ${Math.round(share * 100)}%（可能在一直重新渲染）`);
  } finally {
    await cdp.detach().catch(() => undefined);
  }
}

// The steps in this file, in order, and the ones that start by going to a
// page themselves (a part may start there: steps build on the ones before
// them). Part k ends at the first such step at or after k/n of the steps,
// so the parts keep their runs of steps in order.
const SOURCE = await readFile(fileURLToPath(import.meta.url), "utf8");
const { labels: STEP_LABELS, independent: STARTS_ITSELF } = smokeSteps(SOURCE);
const STEPS = STEP_LABELS.length;
// How long each step took (scripts/ui-smoke-weights.json, seconds, from a
// run's ui-smoke/timings.json; refresh with --write-weights): the parts are
// cut so that each gets about the same time. Steps not listed count 3 s.
// Current weights use each scenario's slowest observed matrix in public run
// 50042285829 (all 216 scenarios, four width/theme combinations); retain three shards.
const WEIGHTS = await readFile(path.join(path.dirname(fileURLToPath(import.meta.url)), "ui-smoke-weights.json"), "utf8")
  .then((t) => JSON.parse(t)).catch(() => ({}));
const SHARD_CUTS = shardCuts(STEP_LABELS, STARTS_ITSELF, WEIGHTS, SHARD?.n || 1);
function shardBounds() {
  return { from: SHARD_CUTS[SHARD.i - 1], to: SHARD_CUTS[SHARD.i] };
}
function shardRange() { return shardBounds(); }
function inShard(label) {
  const at = STEP_LABELS.indexOf(label);
  if (at < 0) return SHARD.i === 1; // not found in this file: run it once, in the first part
  const { from, to } = shardBounds();
  return at >= from && at < to;
}

// Steps that passed only on their second try: ui-smoke/flakes.json, and in CI
// a table in the job summary (they do not fail the run).
async function reportFlakes(flakes) {
  const { writeFile, appendFile } = await import("node:fs/promises");
  await writeFile(path.join(OUT, "flakes.json"), JSON.stringify(flakes, null, 2) + "\n").catch(() => undefined);
  if (!flakes.length) return;
  log(`\n⚠ ${flakes.length} 个步骤第二次才通过（偶发，不算失败）：`);
  for (const f of flakes) log(`  ${f.matrix} · ${f.step}：${f.error}`);
  const summary = process.env.GITHUB_STEP_SUMMARY;
  if (summary) {
    const cell = (t) => String(t).replace(/\|/g, "\\|").replace(/\n/g, " ");
    const rows = flakes.map((f) => `| ${cell(f.matrix)} | ${cell(f.step)} | ${cell(f.error)} |`).join("\n");
    await appendFile(summary, `### UI smoke: flaky steps (passed on the second try)\n\n| Window | Step | First error |\n|---|---|---|\n${rows}\n`).catch(() => undefined);
  }
}

async function shot(page, size, scheme, slug) {
  const name = `${size.width}x${size.height}-${scheme}-${slug}.png`;
  await page.screenshot({ path: path.join(OUT, name) });
  log(`    截图 ui-smoke/${name}`);
}

async function sidebar(page, open) {
  // (under the Settings dialog nothing is clickable: it goes first)
  await closeSettings(page);
  // After reload the shell may not exist yet. An absent sidebar is not a
  // collapsed sidebar: wait for its control before deciding to toggle it.
  const toggle = page.getByRole("button", { name: /显示边栏|隐藏边栏|Show sidebar|Hide sidebar/ }).first();
  await toggle.waitFor({ state: "visible" });
  const visible = await page.locator(".app-sidebar").isVisible().catch(() => false);
  if (visible === open) return;
  await toggle.click();
  await page.waitForTimeout(250);
}

/** Waits until no CSS transition is running on the page (a hover fading
 * in, a margin sliding), so what is read next is a resting value. */
async function transitionsDone(page, timeout = 5_000) {
  await page.waitForFunction(() => !document.getAnimations().some((a) => a instanceof CSSTransition && a.playState === "running"), null, { timeout });
}

async function clickVisible(page, locator) {
  await locator.first().waitFor({ state: "visible" });
  await locator.first().click();
}

function compactText(s) {
  return (s || "").replace(/\s+/g, " ").trim();
}

// ⌘ on a Mac, Ctrl elsewhere: the key that puts the next message behind the
// running one.
const NEXT_KEY = process.platform === "darwin" ? "Meta+Enter" : "Control+Enter";

/** A message written from "another device": straight to the mock, so two
 *  tasks can be on their way at once (the box adds to the running one now). */
async function sendFromElsewhere(hubId, agent, body, extra = {}) {
  const r = await fetch(`http://${HOST}:${mockPort()}/app/hubs/${hubId}/messages`, {
    method: "POST",
    headers: { "content-type": "application/json" },
    body: JSON.stringify({ to: agent, body, ...extra }),
  });
  if (!r.ok) throw new Error(`直接发一条失败：HTTP ${r.status}`);
  return r.json();
}

/** Waits until no round is running: what was said is on screen and the box
 *  says "发给" again, not "补充给". */
async function noRound(page, timeout = 30_000) {
  await page.waitForFunction(() => {
    const d = document.querySelector(".conv-detail");
    const el = d?.querySelector(".conv-compose-input");
    // Loaded (some messages, or the empty chat when a step runs alone).
    return !!d && !!el && (d.querySelectorAll(".conv-msg").length > 0 || !!d.querySelector(".conv-empty"))
      && !(el.getAttribute("placeholder") || "").includes("补充");
  }, null, { timeout });
}

/** Opens every run's process in the chat: answered ones fold to one line,
 *  and a long one keeps its earlier parts behind a line. */
async function revealRuns(page) {
  for (const b of await page.locator(".conv-detail .trace-fold").all()) {
    if ((await b.getAttribute("aria-expanded")) === "false") await b.click();
  }
  for (const b of await page.locator(".conv-detail .trace-more").all()) {
    if (await b.isVisible().catch(() => false)) await b.click();
  }
}

/** Opens your chat with a member of a space (a project, or the agents in
 *  none): from the members column, or the row of faces in a narrow window. */
async function openMember(page, narrow, space, name) {
  await go(page, space, narrow);
  await page.locator(".sp-group").waitFor({ timeout: 20_000 });
  if (narrow) await clickVisible(page, page.locator(`.sp-strip-face[title="${name}"]`));
  else await clickVisible(page, page.locator(".sp-side .sp-member:visible", { hasText: name }));
  await page.locator(".conv-detail").waitFor({ timeout: 20_000 });
}

async function go(page, label, narrow) {
  // Settings is a dialog over the page: closed first (as Esc does).
  await closeSettings(page);
  await sidebar(page, true);
  if (label === "用量") {
    // Usage sits in the workspace menu too, not at the top of the sidebar;
    // the menu shows all its items without scrolling.
    await clickVisible(page, page.locator(".sp-switch .app-hub-trigger"));
    const menu = page.locator(".app-hub-menu");
    await menu.waitFor({ timeout: 5_000 });
    if (await menu.evaluate((el) => el.scrollHeight > el.clientHeight + 1)) throw new Error("工作区菜单不该要滚动");
    if ((await menu.innerText()).includes("使用文档")) throw new Error("使用文档在设置里，不在工作区菜单");
    await clickVisible(page, page.locator("[data-testid=menu-usage]"));
    await page.locator(".usage-page").waitFor({ timeout: 10_000 });
    if (narrow) await sidebar(page, false);
    return;
  }
  if (label === "设置" || label === "Settings") {
    // Settings sit in the workspace menu at the bottom of the sidebar.
    await clickVisible(page, page.locator(".sp-switch .app-hub-trigger"));
    await clickVisible(page, page.locator(".app-hub-menu-item", { hasText: label }));
    await page.locator("[data-testid=settings-dialog]").waitFor({ timeout: 10_000 });
    return;
  }
  // Computers is a heading over the computers listed in the sidebar;
  // members are managed from the chat list's menu.
  if (label === "成员" || label === "Members") {
    await clickVisible(page, page.locator(".sp-nav-chat-sort"));
    await clickVisible(page, page.locator(".conv-menu").getByRole("menuitem", { name: label === "成员" ? "所有会话" : "All conversations" }));
  } else {
    const item = label === "电脑" ? page.locator(".sp-nav-computers:visible")
      : label === "聊天" ? page.locator(".sp-nav-chat:visible")
      : label === "自动化" ? page.locator(".sp-nav-auto:visible")
      : label === "工作流" ? page.locator(".sp-nav-workflows:visible")
      : label === "应用" ? page.locator(".sp-nav-templates:visible")
      : page.locator(".app-nav-item:visible", { hasText: label });
    await clickVisible(page, item);
  }
  // At narrow widths the sidebar covers the window; show the page as a person
  // would after picking it, with the compact Hub pill in the crumb bar.
  if (narrow) await sidebar(page, false);
}

// The ‹ at the top (back to where you were: nav.ts).
async function navBackClick(page) {
  await clickVisible(page, page.locator("[data-testid=nav-arrows]").getByRole("button", { name: "后退" }));
}

async function closeSettings(page) {
  const dlg = page.locator("[data-testid=settings-dialog]");
  if (!(await dlg.count())) return;
  await page.locator(".set-close").click();
  await dlg.waitFor({ state: "detached", timeout: 5_000 });
}

// Right-click a row and pick from its menu. Scrolling the row into view
// fires a scroll a moment later, which closes a menu (as it should for a
// person scrolling): so again, until the menu stays.
// A computer's page: one of its tabs (Agent 和终端, 权限, AI 和工具, 检查和修复).
async function pcTab(page, name) {
  await clickVisible(page, page.locator("[data-testid=pc-tabs]").getByRole("tab", { name: new RegExp(`^${name}`) }));
}
async function selectedPcTabLabel(page) {
  // Counts are separate badges, not part of the selected view's caption.
  return page.locator("[data-testid=pc-tabs]").getByRole("tab", { selected: true }).evaluate((el) => {
    const label = el.cloneNode(true);
    label.querySelectorAll("small").forEach((badge) => badge.remove());
    return (label.textContent || "").trim();
  });
}
// A computer's page: an item of its ⋯ (改名, 移除).
async function pcMore(page, item) {
  await clickVisible(page, page.locator("[data-testid=computer-more]"));
  await clickVisible(page, page.locator(".conv-menu").getByRole("menuitem", { name: item, exact: true }));
}

// Identify the exact rendered node without putting message contents in logs.
async function languageMessageSnapshot(page, message) {
  // Loading older/project messages can change the first rendered row while
  // Settings is open. Compare the same message, not two positions in the list.
  const node = message ? page.locator(`.conv-detail [data-msg=${JSON.stringify(message)}] .md`) : page.locator(".conv-detail .md");
  const view = await node.first().evaluate((el) => ({
    text: el.innerText,
    message: el.closest("[data-msg]")?.getAttribute("data-msg") || null,
    context: el.closest(".trace") ? "process" : el.closest(".conv-bubble") ? "message" : "other",
    heading: document.querySelector(".conv-detail .conv-head h2")?.textContent || null,
  }));
  const { text, ...identity } = view;
  return { text, identity: { ...identity, characters: text.length, sha256: createHash("sha256").update(text).digest("hex") } };
}

// Pointer events must exercise the real control. selectOption skips the native
// WebKit popup lifecycle that crashed when a language remount removed it.
async function languageClick(page, locator) {
  if (await locator.isDisabled()) throw Error("Language control unexpectedly disabled");
  const box = await locator.boundingBox();
  if (!box) throw Error("Language control is not visible");
  await page.mouse.click(box.x + box.width / 2, box.y + box.height / 2);
}
async function openLanguageMenu(page) {
  const picker = page.getByTestId("language-select");
  await picker.waitFor({state:"visible"});
  if (await picker.evaluate(el => el.tagName === "SELECT")) {
    throw Error("Native language select is forbidden: WebKit popup callbacks can outlive the language remount");
  }
  await picker.scrollIntoViewIfNeeded();
  await page.waitForTimeout(300);
  await languageClick(page, picker);
  const items = page.locator(".language-menu [role=menuitem]");
  await items.last().waitFor();
  if (await items.count() !== 8) throw Error("Expected System plus seven languages");
  return items;
}
async function selectLanguage(page, language) {
  const names = { zh: "简体中文", "zh-Hant": "繁體中文", en: "English", ja: "日本語", ko: "한국어", es: "Español", "pt-BR": "Português (Brasil)" };
  const items = await openLanguageMenu(page);
  await languageClick(page, language === "system" ? items.first() : page.locator(".language-menu").getByRole("menuitem", {name:names[language],exact:true}));
}

async function menuPick(page, row, item) {
  for (let i = 0; ; i++) {
    await row.scrollIntoViewIfNeeded();
    await page.waitForTimeout(300);
    await row.click({ button: "right" });
    const it = page.locator(".conv-menu").getByRole("menuitem", typeof item === "string" ? { name: item, exact: true } : { name: item });
    if (await it.waitFor({ timeout: 1_500 }).then(() => true, () => false)
      && await it.click({ timeout: 1_500 }).then(() => true, () => false)) return;
    await page.keyboard.press("Escape");
    if (i >= 4) throw new Error(`右键菜单没出现「${item}」`);
  }
}

/** A member's menu → 移到分组 → the group (a short list in the menu's place). */
async function moveTo(page, row, group) {
  await menuPick(page, row, /^移到分组/);
  const it = page.locator(".conv-menu").getByRole("menuitem", { name: group, exact: true });
  await it.click({ timeout: 5_000 });
}

async function closeDialog(page) {
  await page.keyboard.press("Escape");
  await page.locator(".app-modal").waitFor({ state: "hidden" });
  await page.waitForTimeout(200);
}

async function runMatrix(browser, size, scheme) {
  const r = run();
  const beginLanguagePhase = (phase, language = "") => {
    const started = Date.now();
    let recorded = false;
    return () => {
      if (recorded) return;
      recorded = true;
      r.languageTimings.push({ phase, language, ms: Date.now() - started });
    };
  };
  log(`\n▶ ${r.matrix}`);
  // The stuck-task step stops and resends the demo task; the mock keeps
  // running, so put it back before each width and theme.
  const reset = await fetch(`http://${HOST}:${mockPort()}/app/mock/stuck`, { method: "POST" });
  if (!reset.ok) throw new Error(`重置「可能卡住」的演示任务失败：HTTP ${reset.status}`);
  // (its times count from now: its last progress 40 minutes ago, the task 45)
  let stuckResetAt = Date.now();
  // The machine-delete step removes the demo machine and its nodes.
  const resetMachine = await fetch(`http://${HOST}:${mockPort()}/app/mock/machine`, { method: "POST" });
  if (!resetMachine.ok) throw new Error(`重置演示机器失败：HTTP ${resetMachine.status}`);
  // A workspace on this computer is started by name below; put the demo
  // ones back so every width and theme starts with the same two.
  const resetLocal = await fetch(`http://${HOST}:${mockPort()}/app/mock/local`, { method: "POST" });
  if (!resetLocal.ok) throw new Error(`重置这台电脑上的工作区失败：HTTP ${resetLocal.status}`);
  // The resume step makes and revokes a line; put the demo one back.
  const resetResume = await fetch(`http://${HOST}:${mockPort()}/app/mock/resume`, { method: "POST" });
  if (!resetResume.ok) throw new Error(`重置重新接入链接失败：HTTP ${resetResume.status}`);
  // The run step changes a node's model and effort; put the demo ones back.
  const resetRun = await fetch(`http://${HOST}:${mockPort()}/app/mock/run-settings`, { method: "POST" });
  if (!resetRun.ok) throw new Error(`重置模型设置失败：HTTP ${resetRun.status}`);
  // The superagent step sets up a Shroom; none again for the next run.
  const resetSuper = await fetch(`http://${HOST}:${mockPort()}/app/mock/superagent-ask`, { method: "DELETE" });
  if (!resetSuper.ok) throw new Error(`重置 superagent 失败：HTTP ${resetSuper.status}`);
  const resetHandovers = await fetch(`http://${HOST}:${mockPort()}/app/mock/handovers`, { method: "POST" });
  if (!resetHandovers.ok) throw new Error(`重置接手记录失败：HTTP ${resetHandovers.status}`);
  const context = await browser.newContext({
    viewport: size,
    colorScheme: scheme,
    locale: "zh-CN",
    deviceScaleFactor: Number(process.env.UI_SMOKE_SCALE) || 1,
  });
  await context.addInitScript(({ scheme }) => {
    try {
      localStorage.setItem("myco-theme", scheme);
      localStorage.setItem("myco-lang", "zh");
    } catch { /* storage unavailable */ }
  }, { scheme });

  const page = await context.newPage();
  watchPage(page, size, scheme);
  // The language scenarios own their preview contexts. Retire this unused
  // Page/WebProcess, rather than keeping four idle dashboards beside them.
  if (LANGUAGE_GATE) await context.close();
  const narrow = size.width < 860;
  let stepNo = 0;
  const step = async (label, fn) => {
    // --only: just the steps named; the others are left out.
    if (ONLY.length && !ONLY.some((x) => label.includes(x))) return;
    // --shard i/n: this window's share of the steps.
    const no = stepNo++;
    if (SHARD && !inShard(label)) return;
    r.step = label;
    const t0 = Date.now();
    log(`  · ${label}`);
    try {
      await fn();
    } catch (first) {
      // Report before the other matrices finish, including when the outer
      // process is interrupted before it can flush their buffered summaries.
      console.error(`[${r.matrix}] ${label}\n${String(first?.stack || first)}`);
      if (NO_RETRY || label === "会话导入 · t3code" || label === "会话导入 · 允许文件夹" || label === "项目 · 添加 agent") {
        await page.screenshot({ path: path.join(OUT, `failed-${size.width}x${size.height}-${scheme}-${no}.png`) }).catch(() => undefined);
        throw first;
      }
      // Once more from a freshly loaded App: a pass then is a flake, noted
      // but not failing the run; a second failure is the real thing.
      const where = String(first?.stack || "").split("\n").find((l) => l.includes("ui-smoke.mjs:"))?.trim().replace(/^at\s+/, "") || "";
      log(`    ⚠ 第一次失败，重新加载后再试一次：${String(first?.message || first).split("\n")[0]}${where ? `（${where.replace(/^.*\//, "")}）` : ""}`);
      log(String(first?.stack || first));
      await page.screenshot({ path: path.join(OUT, `flaky-${size.width}x${size.height}-${scheme}-${no}.png`) }).catch(() => undefined);
      await page.keyboard.press("Escape").catch(() => undefined);
      await page.goto(`${r.base}/?lang=zh`, { waitUntil: "domcontentloaded" });
      await page.locator(".app-shell").waitFor();
      await settle(page);
      await fn();
      r.flakes.push({ matrix: r.matrix, step: label, error: String(first?.message || first).split("\n")[0], where: where.replace(/^.*\//, "") });
      log(`    ✓ 第二次通过（记为偶发）`);
    }
    if (LANGUAGE_GATE) await delay(250);
    else await page.waitForTimeout(250);
    r.timings.push({ label, ms: Date.now() - t0 });
  };

  try {
    r.step = "启动";
    // Language scenarios perform these startup checks on their exercised Page.
    if (!LANGUAGE_GATE) {
      await page.goto(`${r.base}/?lang=zh`, { waitUntil: "domcontentloaded" });
      await page.locator(".app-shell").waitFor();
      await page.locator(".sp-home, .sp-group, .sp-first").first().waitFor({ timeout: 20_000 });
      await settle(page);
    }

    await step("七种语言 · 首次使用和连接", async () => {
      const languages=["zh","zh-Hant","en","ja","ko","es","pt-BR"];
      const names={zh:"在这台电脑上开始","zh-Hant":"在這臺電腦上開始",en:"Start on this computer"};
      for(const language of languages) {
        const finishPhase = beginLanguagePhase("welcome", language);
        const preview=await browser.newContext({viewport:size,colorScheme:scheme,deviceScaleFactor:Number(process.env.UI_SMOKE_SCALE)||1});
        const check=await preview.newPage();const errors=[];
        check.on("pageerror",error=>errors.push(error.stack||String(error)));
        check.on("crash",()=>errors.push("Language page crashed"));
        check.on("console",message=>{
          // An older host can omit preferences; browser storage is the supported fallback.
          const legacyPreferences404=/\/app\/preferences$/.test(message.location().url||"") && message.text().includes("404");
          if(message.type()==="error" && !legacyPreferences404)errors.push(`${message.text()} (${message.location().url||"unknown resource"})`);
        });
        await preview.route("**/app/hubs",route=>route.fulfill({status:200,contentType:"application/json",body:"[]"}));
        await preview.addInitScript(({scheme})=>localStorage.setItem("myco-theme",scheme),{scheme});
        // Retain input lifecycle evidence for WebKit failures, never link values.
        await preview.addInitScript(() => {
          const ids = new WeakMap(), events = []; let nextId = 0;
          const idOf = (el) => { if (!el) return null; if (!ids.has(el)) ids.set(el, ++nextId); return ids.get(el); };
          const current = () => document.querySelector(".app-modal input");
          window.__mycoLanguageInputSnapshot = () => ({ current: idOf(current()), characters: current()?.value.length, active: document.activeElement === current(), events: events.slice(-12) });
          for (const type of ["focusin", "input", "change", "focusout"]) document.addEventListener(type, (event) => {
            const el = event.target; if (!(el instanceof HTMLInputElement)) return;
            const record = (phase) => events.push({ type, phase, at: Math.round(performance.now()), target: idOf(el), current: idOf(current()), characters: el.value.length, connected: el.isConnected, active: document.activeElement === el });
            record("capture"); queueMicrotask(() => { record("microtask"); if (events.length > 24) events.splice(0, events.length - 24); });
          }, true);
        });
        try {
          await check.goto(`${r.base}/?lang=${language}`);await check.getByTestId("welcome").waitFor();
          const catalog=language==="zh"||language==="en"?null:JSON.parse(await readFile(path.join(WEB,"../internal/uilocale/catalogs",`${language}.json`),"utf8"));
          const start=names[language]||catalog["Start on this computer"];
          // Traditional spellings are catalog-authored, not inferred from glyph rules.
          const wanted=language==="zh-Hant"?catalog["在这台电脑上开始"]:start;
          if(await check.locator(".wl-start").innerText()!==wanted)throw new Error(`Welcome action is not localized: ${language}`);
          await openLanguageMenu(check);
          await check.keyboard.press("Escape");
          await settle(check);
          await shot(check,size,scheme,`welcome-language-${language}`);
          await clickVisible(check,check.locator(".wl-way").first());await check.locator(".app-modal").waitFor();
          const input=check.locator(".app-modal input").first();
          const example="https://example.com/c/myco_console_demo";
          await input.fill(example);
          const actual=await input.inputValue();
          if(actual!==example)throw new Error(`Connection input changed in ${language}: expected ${example.length} characters, got ${actual.length}; lifecycle=${JSON.stringify(await check.evaluate(() => window.__mycoLanguageInputSnapshot?.()))}`);
          await input.press("Tab");
          if(await input.inputValue()!==example)throw new Error(`Connection input was lost after blur in ${language}; lifecycle=${JSON.stringify(await check.evaluate(() => window.__mycoLanguageInputSnapshot?.()))}`);
          await check.keyboard.press("Escape");
          if(await check.evaluate(w=>document.documentElement.scrollWidth>w+1,size.width))throw new Error(`Welcome overflow in ${language}`);
          if(errors.length)throw new Error(errors.join("\n"));
        } catch (error) {
          await check.screenshot({path:path.join(OUT,`failed-${size.width}x${size.height}-${scheme}-language-${language}.png`)}).catch(()=>undefined);
          throw error;
        } finally {await preview.close();finishPhase();}
      }
    });

    await step("设置 · 七种语言核心流程", async () => {
      const preview = await browser.newContext({ viewport: size, colorScheme: scheme, locale: "ja-JP", deviceScaleFactor: Number(process.env.UI_SMOKE_SCALE) || 1 });
      let check = await preview.newPage();
      let finishPhase = beginLanguagePhase("settings-startup");
      const nextPhase = (phase, language = "") => {
        finishPhase();
        finishPhase = beginLanguagePhase(phase, language);
      };
      const errors = [], nativeLanguages = [], outbound = [];
      const durable = {"myco-lang":"zh", "myco-theme":scheme};
      const hostWrites = new Set();
      let hostWriteActivity = Date.now();
      const observePage = page => {
        const life={retiring:false};
        page.on("pageerror", error => errors.push(error.stack || String(error)));
        page.on("crash", () => errors.push("Language page crashed"));
        page.on("console",message=>{
          if(message.type()!=="error") return;
          // Bind retirement to this Page, not a timing window shared with the
          // new document: WebKit can deliver the old page's console messages late.
          const resource=reloadCancellation(message.text(),r.base,life.retiring);
          if(resource) {
            r.reloadCancellations.push(resource);
            return;
          }
          const expectedPack503=/\/assets\/ko-[^/]+\.json$/.test(message.location().url||"") && message.text().includes("503");
          if(!expectedPack503)errors.push(`${message.text()} (${message.location().url||"unknown resource"})`);
        });
        page.on("request", request => {
          if (!request.url().startsWith(r.base) && !request.url().startsWith("data:")) outbound.push(request.url());
          if(request.method()!=="GET" && /\/app\/(?:preferences(?:\/import)?|ui-lang)$/.test(request.url())) {
            hostWrites.add(request);hostWriteActivity=Date.now();
          }
        });
        const hostWriteFinished = request => { if(hostWrites.delete(request))hostWriteActivity=Date.now(); };
        page.on("requestfinished",hostWriteFinished);
        page.on("requestfailed",hostWriteFinished);
        return life;
      };
      let pageLife=observePage(check);
      // Exercise durable language preferences independently of the optional
      // conversation cache, whose unload writes WebKit can cancel noisily.
      await preview.route(/\/app\/cache\?kind=(?:pages|traces)$/,route=>route.fulfill({status:200,contentType:"application/json",body:JSON.stringify({enabled:false,entries:[]})}));
      // Focus reporting is unrelated to localization. WebKit blocks a fetch
      // started by unload blur even with route.fulfill; stub only that bridge
      // so deliberate reloads do not produce unload-policy console errors.
      await preview.addInitScript(()=>{
        const fetch=window.fetch.bind(window);
        window.fetch=(input,init)=>{
          const url=new URL(input instanceof Request ? input.url : String(input),location.href);
          return url.origin===location.origin && url.pathname==="/app/notices/focus"
            ? Promise.resolve(new Response(null,{status:204})) : fetch(input,init);
        };
      });
      await preview.route(/\/app\/preferences(?:\/import)?$/, async route => {
        if (route.request().method() !== "GET") Object.assign(durable,route.request().postDataJSON().values);
        await route.fulfill({status:200,contentType:"application/json",body:JSON.stringify({version:1,values:durable})});
      });
      await preview.route("**/app/ui-lang", async route => {
        if(route.request().method()==="PUT") nativeLanguages.push(route.request().postDataJSON().lang);
        await route.fulfill({status:200,contentType:"application/json",body:JSON.stringify({lang:nativeLanguages.at(-1)||""})});
      });
      const saved = async language => {
        const deadline=Date.now()+5000;
        while(durable["myco-lang"]!==language) {
          if(Date.now()>deadline)throw new Error(`Language preference not saved: ${language}`);
          await check.waitForTimeout(20);
        }
      };
      const reloadSavedPage = async () => {
        // A route's durable map updates before the browser receives its ACK.
        // Also allow the host's 80ms preference debounce to dispatch. Reloading
        // first cancels a genuine pending write and WebKit logs an unload error.
        const began=Date.now(), deadline=began+5000;
        while(hostWrites.size || Date.now()-Math.max(began,hostWriteActivity)<200) {
          if(Date.now()>deadline)throw Error("Language preference/bridge writes did not finish before reload");
          await check.waitForTimeout(20);
        }
        // A fresh Page is a real cold start. Its strict error collector cannot
        // accidentally consume delayed cancellation messages from the old Page.
        pageLife.retiring=true;
        await check.close();
        check=await preview.newPage();
        pageLife=observePage(check);
        await check.goto(r.base);await check.locator(".app-shell").waitFor();
      };
      const expected = {zh:"外观", "zh-Hant":"外觀", en:"Appearance", ja:"外観", ko:"모양", es:"Apariencia", "pt-BR":"Aparência"};
      try {
        await check.goto(r.base); await check.locator(".app-shell").waitFor();
        if (LANGUAGE_GATE) {
          // Preserve the startup checks on this exercised Page instead of
          // loading an otherwise unused dashboard just for those checks.
          await check.locator(".sp-home, .sp-group, .sp-first").first().waitFor({ timeout: 20_000 });
          await settle(check);
        }
        await go(check,"官网改版",narrow);
        await check.locator(".sp-head h2").filter({hasText:/^官网改版$/}).waitFor();
        const original = await languageMessageSnapshot(check);
        if (!original.identity.message) throw Error("Language source has no message identity");
        for (const language of ["zh-Hant","en","ja","ko","es","pt-BR","zh"]) {
          nextPhase("settings-roundtrip", language);
          // Start from Chinese navigation, then retain the open settings section.
          await go(check,"设置",narrow);
          await clickVisible(check,check.locator(".app-settings-tab",{hasText:"外观"}));
          let navigatedToLanguage = false;
          const onLanguageNavigate = frame => { if(frame === check.mainFrame()) navigatedToLanguage = true; };
          check.on("framenavigated", onLanguageNavigate);
          await selectLanguage(check,language);
          await check.waitForFunction(l=>document.documentElement.lang===l, language==="zh"?"zh-CN":language);
          await check.locator(".app-settings-tab.active").filter({hasText:expected[language]}).waitFor();
          // The global HTML language updates before React commits the field.
          // Wait for the actual selected state, without repeating the action.
          await check.waitForFunction(l=>document.querySelector('[data-testid="language-select"]')?.getAttribute("data-value")===l,language);
          await check.waitForFunction(l=>localStorage.getItem("myco-lang")===l,language);
          // WebKit includes clipped screen-reader text behind the dialog in
          // document.scrollWidth. Check the visible translated pane itself.
          const overflow=await check.evaluate(w=>{
            const dialog=document.querySelector('[data-testid="settings-dialog"]');
            const body=document.querySelector(".app-settings-body");
            const rect=dialog.getBoundingClientRect();
            return rect.left < -1 || rect.right > w+1 || body.scrollWidth > body.clientWidth+1;
          },size.width);
          if(overflow) throw new Error(`Settings overflow in ${language}`);
          await saved(language);
          check.off("framenavigated", onLanguageNavigate);
          if(navigatedToLanguage)throw Error("Selecting a language reloaded the page");
          await shot(check,size,scheme,`language-${language}`);
          await closeSettings(check);
          const actual = await languageMessageSnapshot(check, original.identity.message);
          if(actual.text!==original.text) throw new Error(`Language selection changed the original message: ${JSON.stringify({ language, before: original.identity, after: actual.identity })}`);
          await reloadSavedPage();
          if(await check.locator("html").getAttribute("lang")!==(language==="zh"?"zh-CN":language))throw new Error("Language was lost after reload");
          // Return through the UI, without replacing the profile or reloading
          // first: cached packs must work in both directions too.
          await check.keyboard.press(process.platform === "darwin" ? "Meta+," : "Control+,");
          await clickVisible(check,check.locator(".app-settings-tab",{hasText:expected[language]}));
          let navigated = false;
          const onNavigate = frame => { if(frame === check.mainFrame()) navigated = true; };
          check.on("framenavigated", onNavigate);
          try {
            if(language === "zh-Hant") {
              await openLanguageMenu(check);
              await check.keyboard.press("Escape");
              if(!await check.getByTestId("settings-dialog").isVisible())throw Error("Escape from the language menu closed Settings");
              await openLanguageMenu(check);
              await check.keyboard.press("ArrowDown");
              await check.keyboard.press("Enter");
            } else await selectLanguage(check,"zh");
            await check.waitForFunction(()=>document.documentElement.lang==="zh-CN");
            await check.locator(".app-settings-tab.active").filter({hasText:"外观"}).waitFor();
            await saved("zh");
            if(navigated)throw Error("Returning to Chinese reloaded the page");
          } finally {check.off("framenavigated", onNavigate);}
          await closeSettings(check);
          await reloadSavedPage();
          if(await check.locator("html").getAttribute("lang")!=="zh-CN")throw Error("Returning to Chinese was not saved");
        }
        nextPhase("settings-pack-retry", "ko");
        let failPack = true;
        await check.route(/\/assets\/ko-[^/]+\.json$/, async route => {
          if(failPack) await route.fulfill({status:503,body:"unavailable"}); else await route.continue();
        });
        await go(check,"设置",narrow);
        await clickVisible(check,check.locator(".app-settings-tab",{hasText:"外观"}));
        await selectLanguage(check,"ko");
        await check.getByTestId("language-error").waitFor();
        if(await check.locator("html").getAttribute("lang")!=="zh-CN")throw new Error("Failed pack replaced a working language");
        failPack=false;
        await clickVisible(check,check.getByTestId("language-retry"));
        await check.waitForFunction(()=>document.documentElement.lang==="ko");
        await saved("ko");
        durable["myco-lang"]="zh";
        await reloadSavedPage();
        nextPhase("settings-system", "system");
        await go(check,"设置",narrow);
        await clickVisible(check,check.locator(".app-settings-tab",{hasText:"外观"}));
        await selectLanguage(check,"system");
        await check.waitForFunction(()=>document.documentElement.lang==="ja");
        await check.waitForFunction(()=>document.querySelector('[data-testid="language-select"]')?.getAttribute("data-value")==="system");
        await saved("system");
        await reloadSavedPage();
        if(await check.locator("html").getAttribute("lang")!=="ja" || await check.evaluate(()=>localStorage.getItem("myco-lang"))!=="system")throw new Error("System selection lost after reload");
        for(const l of Object.keys(expected)) if(!nativeLanguages.includes(l))throw new Error(`Native bridge missed ${l}`);
        if(errors.length)throw new Error(errors.join("\n"));
        if(outbound.length)throw new Error("UI localization made an external request: "+outbound.join(","));
      } catch (error) {
        await check.screenshot({path:path.join(OUT,`failed-${size.width}x${size.height}-${scheme}-language-settings.png`)}).catch(()=>undefined);
        throw error;
      } finally {pageLife.retiring=true;await preview.close();finishPhase();}
    });

    // Acked work left behind an inbox wait is unfinished, not active.
    await step("项目 · 收件箱等待不算工作", async () => {
      await go(page, "官网改版", narrow);
      let working = false;
      let patched = false;
      const patch = (data) => {
        const hubs = data.hubs || [data];
        for (const hub of hubs) {
          const overview = hub.overview || hub;
          for (const st of overview.agents || []) {
            if (st.agent.name !== "pm-codex") continue;
            const now = Date.now();
            st.state = working ? "working" : "idle";
            st.in_progress = working ? 1 : 0; st.queued = 0; st.held = 0; st.asking = 0;
            st.stale = working ? 0 : 1; st.stale_tasks = working ? [] : ["unfinished-coordinator-task"];
            st.receiving = "session"; st.inbox_wait = "open";
            st.inbox_wait_at = new Date(now - 10_000).toISOString();
            st.agent.last_seen_at = new Date(now).toISOString();
            st.agent.status_text = working ? "" : "旧任务的状态文案";
            st.current = [{ id: "unfinished-coordinator-task", from: "@console:alice", to: st.agent.name, type: "task", status: "acked", body: "正在处理真实任务", attempts: 1,
              thread_id: "unfinished-coordinator", created_at: new Date(now - 86400_000).toISOString(), updated_at: new Date(now - 60_000).toISOString(), active_at: new Date(now - (working ? 1000 : 60_000)).toISOString() }];
          }
        }
      };
      const handler = async (route) => { const response = await route.fetch(); const data = await response.json(); patch(data); await route.fulfill({ response, json: data }); patched = true; };
      const all = "**/app/overview"; const one = "**/app/hubs/*/overview*";
      await page.route(all, handler); await page.route(one, handler);
      const face = () => narrow ? page.locator('.sp-strip-face[title="PM (Codex)"]') : page.locator(".sp-side .sp-member", { hasText: "PM (Codex)" });
      try {
        const deadline = Date.now() + 15_000;
        while (!patched) { if (Date.now() > deadline) throw Error("overview fixture did not arrive"); await page.waitForTimeout(50); }
        await page.waitForFunction(() => {
          const row = document.querySelector('.sp-strip-face[title="PM (Codex)"]') || [...document.querySelectorAll('.sp-side .sp-member')].find(x => x.textContent?.includes("PM (Codex)"));
          return row && !row.querySelector('.pa-state.is-working');
        }, null, { timeout: 15_000 });
        if (!narrow) await face().getByText("空闲 · 有任务没收尾", { exact: true }).waitFor({ timeout: 15_000 });
        const elsewhere = page.locator('[data-testid="open-elsewhere"]');
        if (await elsewhere.count() && /好一阵没有动静/.test(await elsewhere.innerText())) throw Error("回到收件箱不等于好久没有动静");
        await settle(page, 200); await shot(page, size, scheme, "coordinator-inbox-idle");
        working = true;
        await face().locator(".pa-state.is-working").waitFor({ timeout: 15_000 });
        if (!narrow) await face().locator(".sp-member-sub.is-working", { hasText: "正在处理真实任务" }).waitFor({ timeout: 15_000 });
        await settle(page, 200); await shot(page, size, scheme, "coordinator-real-work");
      } finally {
        await page.unrouteAll({ behavior: "wait" });
        await page.reload({ waitUntil: "domcontentloaded" });
        await page.locator(".app-shell").waitFor({ timeout: 15_000 });
      }
    });

    await step("项目 · 技能审批与同步", async () => {
      const base="/app/hubs/hub_studio/projects/website";
      const now=new Date().toISOString();
      const content={name:"review-changes",summary:"检查变更和测试结果",source:"项目成员上传",files:{"SKILL.md":"---\nname: review-changes\ndescription: 检查变更和测试结果\n---\n先读 refs/checklist.md，再检查每项结果。","refs/checklist.md":"核对测试是否覆盖实际行为。"}};
      const published={id:"psk_review",project:"website",version:1,content,sha256:"a".repeat(64),state:"published",created_by:"member:mem_alice",events:[{action:"draft",actor:"agent:pm-codex",at:now},{action:"publish",actor:"member:mem_alice",at:now}]};
      let data={protocol:1,skills:[published,{...published,id:"psk_pending",version:2,sha256:"b".repeat(64),state:"pending"}],grants:[],receipts:[],maintainers:[],policy_events:[],can_publish:true,can_maintain:true};
      const retainedComputers=[
        {id:"m_skill_offline",name:"离线笔记本",online:false,project_skills:true,owner_id:"mem_alice"},
        {id:"m_vps",name:"旧版电脑",online:true,project_skills:false,owner_id:"mem_alice"},
        {id:"m_skill_other",name:"同事的电脑",online:false,project_skills:false,owner_id:"mem_bob"},
      ];
      data.grants=retainedComputers.map(m=>({machine:m.id,owner:m.owner_id,sha256:published.sha256,nonce:"retained-consent",at:now}));
      let approvals=0, revocations=0, addedTerminal=false; const actions=[];
      const overviewRoute=async r=>{
        const response=await r.fetch();const data=await response.json();
        for(const h of data.hubs||[])if(h.id==="hub_studio"){
          for(const x of h.overview?.agents||[])if(x.agent.machine_id&&x.agent.kind!=="machine"&&x.agent.kind!=="shell")x.agent.runtime={...x.agent.runtime,features:[...(x.agent.runtime?.features||[]),"project_skills_v1"]};
          const template=h.overview.machines.find(m=>m.id==="m_studio");
          h.overview.machines=[...h.overview.machines.filter(m=>!retainedComputers.some(c=>c.id===m.id)),...retainedComputers.map(m=>({...template,...m,agents:[],node:undefined}))];
        }
        await r.fulfill({json:data});
      };
      await page.route("**/app/overview",overviewRoute);
      const route=async r=>{
        const url=new URL(r.request().url()),path=url.pathname;
        if(path===base+"/skills"&&r.request().method()==="GET")return r.fulfill({json:{...data,skills:data.skills.map(x=>({...x,content:{...x.content,files:undefined}}))}});
        if(path.includes("/skill-computers/")){
          const body=r.request().postDataJSON();if(body.sha256!=="a".repeat(64))throw Error("wrong digest approved");
          const machine=path.split("/").pop();
          if(!body.allow){
            if(!["m_skill_offline","m_vps"].includes(machine))throw Error("non-owner revoked approval");
            revocations++;data.grants=data.grants.filter(g=>g.machine!==machine);
            return r.fulfill({json:{allowed:false,local_cleanup_pending:true}});
          }
          if(machine!=="m_studio")throw Error("unavailable computer received new approval");
          approvals++;
          data.grants=[...data.grants.filter(g=>g.machine!=="m_studio"),{machine:"m_studio",owner:"mem_alice",sha256:body.sha256,nonce:"computer-consent",at:now}];
          data.receipts=[{agent:"pm-codex",machine:"m_studio",sha256:body.sha256,nonce:"computer-consent",task:"task",cli_version:"0.173.0",at:now}];
          return r.fulfill({json:{allowed:true}});
        }
        if(path===base+"/skills"&&r.request().method()==="POST"){
          const content=r.request().postDataJSON();
          if(!content.files?.["SKILL.md"]?.includes("name: \"new-skill\"")||!content.summary||!content.source)throw Error("editor sent an incomplete skill");
          const sk={id:"psk_new",project:"website",version:1,content,sha256:"c".repeat(64),state:"draft",created_by:"member:mem_alice",events:[{action:"draft",actor:"member:mem_alice",at:now}]};
          data.skills=[...data.skills,sk];return r.fulfill({status:201,json:sk});
        }
        if(path.endsWith("/actions")){
          const body=r.request().postDataJSON();const sk=data.skills.find(x=>path.includes(x.id));if(body.sha256!==sk.sha256)throw Error("wrong digest for "+body.action);
          actions.push(`${sk.id}:${body.action}`);
          if(body.action==="publish")for(const old of data.skills)if(old.content.name===sk.content.name&&old.state==="published")old.state="disabled";
          sk.state={submit:"pending",publish:"published",disable:"disabled",delete:"deleted"}[body.action];return r.fulfill({json:sk});
        }
        const sk=data.skills.find(x=>path.endsWith("/"+x.id));return sk?r.fulfill({json:sk}):r.fallback();
      };
      await page.route("**"+base+"/skill**",route);
      try{
        const before=await (await fetch(`http://${HOST}:${mockPort()}${base}`)).json();
        let fixture=before;
        if(!before.members.some(m=>m.name==="demo-shell")){
          const add=await fetch(`http://${HOST}:${mockPort()}${base}/members/demo-shell`,{method:"PUT",headers:{"Content-Type":"application/json"},body:JSON.stringify({role:"member"})});
          if(!add.ok)throw Error("terminal membership fixture failed");addedTerminal=true;fixture=await add.json();
        }
        if(fixture.members.find(m=>m.name==="demo-shell")?.agent?.kind!=="shell")throw Error("terminal fixture was not a real project member");
        // Skills live on the project page's 技能 tab, not in the project's header.
        await go(page,"官网改版",narrow);
        if(await page.locator(".sp-head").getByRole("button",{name:"技能",exact:true}).count())throw Error("skills are still a button in the project header");
        await clickVisible(page,page.locator(".sp-head").getByRole("button",{name:"项目资料"}));
        await page.getByTestId("project-tabs").getByRole("tab",{name:"技能",exact:true}).click();
        await page.getByTestId("project-skills").waitFor();
        // One row per skill, whatever its versions: the one in use and the one in review.
        const row=page.getByTestId("project-skill-review-changes");await row.waitFor();
        if(await row.count()!==1)throw Error("a skill's versions were listed as separate skills");
        await row.getByText("已发布 v1",{exact:true}).waitFor();await row.getByText("v2 待审",{exact:true}).waitFor();
        if(await page.getByTestId("project-skill-delivery-demo-shell").count())throw Error("terminal was shown as a conversation needing a skill upgrade");
        await settle(page,200);await shot(page,size,scheme,"project-skills-list");
        await row.click();
        const detail=page.getByRole("dialog").filter({has:page.locator(".project-skill-detail")});
        await detail.getByRole("tab",{name:"v1 · 已发布",exact:true,selected:true}).waitFor();
        await detail.getByText("refs/checklist.md",{exact:true}).waitFor();
        await detail.locator(".project-skill-doc").getByText("先读 refs/checklist.md，再检查每项结果。").waitFor(); // the body, without its front matter
        if(await detail.locator(".project-skill-doc").getByText("name: review-changes").count())throw Error("front matter shown as the skill's text");
        const offline=detail.locator(".project-skill-computer").filter({hasText:"离线笔记本"});
        await offline.waitFor({timeout:5_000}); // No current project conversation is on this computer.
        const legacy=detail.locator(".project-skill-computer").filter({hasText:"旧版电脑"});
        const other=detail.locator(".project-skill-computer").filter({hasText:"同事的电脑"});
        if(await other.getByRole("button",{name:"撤销允许",exact:true}).isEnabled())throw Error("non-owner could revoke approval");
        for(const row of [offline,legacy])if(!(await row.getByRole("button",{name:"撤销允许",exact:true}).isEnabled()))throw Error("owner cannot revoke an unavailable computer");
        await settle(page,200);await shot(page,size,scheme,"project-skills-detail");
        for(const row of [offline,legacy]){
          await row.getByRole("button",{name:"撤销允许",exact:true}).click();
          await page.getByRole("dialog").last().getByRole("button",{name:"撤销允许",exact:true}).click();
          await row.getByText("已撤销分发，本机清理等电脑上线",{exact:true}).waitFor();
          if(!(await row.getByRole("button",{name:"允许这个版本",exact:true}).isDisabled()))throw Error("unavailable computer could receive new approval");
        }
        if(revocations!==2||data.grants.some(g=>["m_skill_offline","m_vps"].includes(g.machine)))throw Error("revocation did not remove Hub grants");
        await detail.getByTestId("project-skill-computer-m_studio").getByRole("button",{name:"允许这个版本",exact:true}).click();
        await page.getByRole("dialog").filter({has:page.getByRole("heading",{name:"允许这个技能？",exact:true})}).waitFor();
        await settle(page,200);await shot(page,size,scheme,"project-skills-consent");
        await page.getByRole("dialog").last().getByRole("button",{name:"允许这个版本",exact:true}).click();
        await detail.getByText("已允许这个版本",{exact:true}).waitFor();
        if(approvals!==1)throw Error("approval duplicated");await page.keyboard.press("Escape");await detail.waitFor({state:"hidden"});
        await page.locator(".project-skill-table").getByText("已提供 · 1/1",{exact:true}).waitFor();
        await settle(page,200);await shot(page,size,scheme,"project-skills-delivered");
        // The version in review: picked in the dialog, published from there.
        await row.click();await detail.getByRole("tab",{name:"v2 · 待审",exact:true}).click();
        await detail.getByRole("tab",{name:"v2 · 待审",exact:true,selected:true}).waitFor();
        await detail.getByRole("button",{name:"发布这个版本",exact:true}).click();
        await page.getByRole("dialog").last().getByRole("button",{name:"发布这个版本",exact:true}).click();
        await detail.getByText("尚未允许",{exact:true}).waitFor();
        if(!actions.includes("psk_pending:publish")||actions.includes("psk_pending:submit"))throw Error(`a pending version was not published as reviewed: ${actions}`);
        await page.keyboard.press("Escape");await detail.waitFor({state:"hidden"});
        await row.getByText("已发布 v2",{exact:true}).waitFor();
        if(await page.locator(".project-skill-table").getByText("已提供 · 1/1",{exact:true}).count())throw Error("new revision reused old approval");
        // Adding one: a form, not a file format.
        await page.getByTestId("project-skill-add").click();
        const editor=page.getByRole("dialog").filter({has:page.locator(".project-skill-editor")});
        await editor.getByRole("heading",{name:"新技能",exact:true}).waitFor();
        await editor.getByTestId("project-skill-save").click();await editor.getByText("请填写名称。",{exact:true}).waitFor();
        await editor.getByRole("textbox",{name:"名称",exact:true}).fill("New Skill");
        if(await editor.getByRole("textbox",{name:"名称",exact:true}).inputValue()!=="new-skill")throw Error("the name was not made lowercase with hyphens");
        await editor.getByRole("textbox",{name:"一句话说明",exact:true}).fill("发版前核对更新日志");
        await editor.getByTestId("project-skill-body").locator("textarea").fill("1. 读 CHANGELOG.md\n2. 每条都要有对应的提交");
        await settle(page,200);await shot(page,size,scheme,"project-skills-draft");
        await editor.getByTestId("project-skill-save").click();await editor.waitFor({state:"hidden"});
        await detail.getByRole("heading",{name:"new-skill",exact:true}).waitFor();
        await detail.getByText("v1 · 草稿",{exact:true}).waitFor();await detail.getByText("每条都要有对应的提交").waitFor();
        await page.keyboard.press("Escape");await detail.waitFor({state:"hidden"});
        // Removing one: every version, after a confirmation.
        await page.getByTestId("project-skill-new-skill").click();
        await detail.getByRole("button",{name:"删除技能",exact:true}).click();
        await page.getByRole("dialog").filter({has:page.getByRole("heading",{name:"删除技能 new-skill？",exact:true})}).getByRole("button",{name:"删除",exact:true}).click();
        await detail.waitFor({state:"hidden"});await page.getByTestId("project-skill-new-skill").waitFor({state:"detached"});
        if(!actions.includes("psk_new:delete"))throw Error("deleting a skill did not delete its versions");
        const englishURL=new URL(page.url());englishURL.searchParams.set("lang","en");await page.goto(englishURL.href);
        await clickVisible(page,page.locator(".sp-head").getByRole("button",{name:"Project notes",exact:true}));
        await page.getByTestId("project-tabs").getByRole("tab",{name:"Skills",exact:true}).click();
        await page.getByTestId("project-skills").waitFor();await page.getByTestId("project-skill-review-changes").waitFor();await settle(page,200);await shot(page,size,scheme,"project-skills-list-en");
        englishURL.searchParams.delete("lang");await page.goto(englishURL.href);
      } finally { await page.unroute("**"+base+"/skill**",route); await page.unroute("**/app/overview",overviewRoute); if(addedTerminal)await fetch(`http://${HOST}:${mockPort()}${base}/members/demo-shell`,{method:"DELETE"}); await page.goto(`${run().base}/?lang=zh`); }
    });

    // A project opens on your chat with its coordinator; the tasks it hands
    // out are cards in that chat; the members column says what each does.
    await step("项目 · 和协调者聊", async () => {
      await go(page, "官网改版", narrow);
      await page.locator(".sp-home .conv-detail").waitFor({ timeout: 20_000 });
      // The project's head says where you are: the chat has no second header.
      if (await page.locator(".sp-home .conv-head").count()) throw new Error("项目首页的对话不该再有自己的标题栏（和项目标题重复）");
      if (!(await page.locator(".sp-home .conv-compose").first().isVisible())) throw new Error("项目首页应能直接和协调者说话");
      // The chat's own ⋯ (background, goal, files, find…) is in the
      // project's header, as in any chat.
      await page.locator(".sp-home [data-testid=home-more]").click();
      for (const item of ["文件和应用", "聊天背景", "在这段对话里找", "导出这段对话"]) {
        await page.locator(".conv-menu").getByRole("menuitem", { name: item }).waitFor({ timeout: 5_000 });
      }
      await settle(page, 200);
      await shot(page, size, scheme, "project-home-more");
      await page.keyboard.press("Escape");
      await page.locator(".conv-menu").waitFor({ state: "hidden", timeout: 5_000 });
      await page.locator(".sp-home .handoff").first().waitFor({ timeout: 20_000 });
      const card = compactText(await page.locator(".sp-home .handoff").first().innerText());
      if (!card.startsWith("派给")) throw new Error(`派活卡片应写明派给谁，实际是「${card}」`);
      // What came back is under it, one line.
      const back = compactText(await page.locator(".sp-home .handoff", { hasText: "升级注意事项" }).locator(".handoff-result").innerText());
      if (!back.includes("改好了")) throw new Error(`交回的结果应在派活卡片下面一行，实际是「${back}」`);
      // What a member sent the coordinator is a card too (it was not shown at all).
      const sent = page.locator(".sp-home .handoff.is-in", { hasText: "先别让 release 装" });
      await sent.waitFor({ timeout: 10_000 });
      const sentText = compactText(await sent.innerText());
      if (!/^docs-claude\s*发来/.test(sentText)) throw new Error(`成员发给协调者的应写「X 发来」，实际是「${sentText}」`);
      if (!sentText.includes("等你补完")) throw new Error("协调者回它的那句应在卡片下面一行");
      if (!narrow) await page.locator(".sp-side .sp-role", { hasText: "协调者" }).waitFor({ timeout: 10_000 });
      // The coordinator heads the members; whoever is at work comes next.
      if (!narrow) {
        const order = await page.locator(".sp-side .sp-side-group").first().locator(".sp-member").evaluateAll((els) => els.map((e) => ({
          coord: !!e.querySelector(".sp-role"), working: !!e.querySelector(".is-working"), away: e.classList.contains("is-away"),
        })));
        if (!order[0]?.coord) throw new Error("成员列表第一个应是协调者");
        const rest = order.slice(1);
        const lastWorking = rest.map((x) => x.working).lastIndexOf(true);
        const firstIdle = rest.findIndex((x) => !x.working);
        if (lastWorking >= 0 && firstIdle >= 0 && firstIdle < lastWorking) throw new Error("在干活的成员应排在没在干活的前面");
        // The box you write in lines up with the messages above it.
        const edges = await page.evaluate(() => {
          const tl = document.querySelector(".sp-home .conv-timeline");
          const box = document.querySelector(".sp-home .conv-compose-box")?.getBoundingClientRect();
          if (!tl || !box) return null;
          const cs = getComputedStyle(tl); const t = tl.getBoundingClientRect();
          return [t.left + parseFloat(cs.paddingLeft) - box.left, t.right - parseFloat(cs.paddingRight) - box.right];
        });
        if (edges && (Math.abs(edges[0]) > 6 || Math.abs(edges[1]) > 6)) throw new Error(`输入框应和上面的对话左右对齐，差了 ${edges.map(Math.round).join(" / ")}px`);
      }
      await settle(page);
      await shot(page, size, scheme, "project-home");
      // A card right after your own message keeps clear of the time and
      // buttons that float under your bubble while the pointer is on it.
      // (A card as it would come there: a copy of one, put after your last
      // message, then taken out again.)
      const placed = await page.evaluate(() => {
        const tl = document.querySelector(".sp-home .conv-timeline");
        // (one whose time floats: shown only with the pointer on it)
        const me = [...(tl?.querySelectorAll(":scope > .conv-msg.is-me") || [])].filter((m) => m.querySelector(":scope > .conv-msg-meta:not(.is-shown)")).pop();
        const card = tl?.querySelector(":scope > .handoff");
        if (!me || !card) return false;
        const copy = card.cloneNode(true);
        copy.setAttribute("data-smoke-copy", "1");
        me.after(copy);
        me.setAttribute("data-smoke-me", "1");
        return true;
      });
      if (placed) {
        try {
          const me = page.locator(".sp-home [data-smoke-me] .conv-bubble").first();
          await me.scrollIntoViewIfNeeded();
          await me.hover();
          await settle(page, 250);
          const clear = await page.evaluate(() => {
            const meta = document.querySelector(".sp-home [data-smoke-me] .conv-msg-meta");
            const card = document.querySelector(".sp-home [data-smoke-copy]");
            return meta && card ? Math.round(card.getBoundingClientRect().top - meta.getBoundingClientRect().bottom) : null;
          });
          if (clear === null || clear < 6) throw new Error(`你的消息后面紧跟卡片时，时间和按钮下面应留出空隙，实际只有 ${clear}px`);
        } finally {
          await page.evaluate(() => {
            document.querySelector(".sp-home [data-smoke-copy]")?.remove();
            document.querySelector(".sp-home [data-smoke-me]")?.removeAttribute("data-smoke-me");
          });
          await page.mouse.move(0, 0);
        }
      }
    });

    // A link in a chat opens in the default browser (the desktop app's web
    // view opens no new windows): the App hands it over, no tab of its own.
    await step("链接用浏览器打开", async () => {
      const link = page.locator(".sp-home .conv-timeline a", { hasText: "发布页" }).first();
      await link.scrollIntoViewIfNeeded();
      const before = page.context().pages().length;
      await link.click();
      await page.waitForFunction(async () => {
        const r = await (await fetch("/app/mock/opened")).json();
        return r.urls.includes("https://example.com/releases/v0.16.8");
      }, null, { timeout: 5_000 });
      await page.waitForTimeout(300);
      if (page.context().pages().length !== before) throw new Error("链接应交给默认浏览器打开，不该在 App 里开新窗口");
    });

    // The model and effort beside the message box: switched from there for
    // an agent a runner wakes (from its next run).
    await step("输入框 · 模型和推理强度", async () => {
      await go(page, "官网改版", narrow);
      const pill = page.locator(".sp-home .conv-compose .run-pill:not([data-testid=access-pill])");
      await pill.waitFor({ timeout: 10_000 });
      const text = compactText(await pill.innerText());
      if (!/GPT-6 Sol/.test(text) || !/高/.test(text)) throw new Error(`输入框旁应写着模型和推理强度，实际「${text}」`);
      await pill.click();
      const menu = page.locator(".sp-home .run-pill-menu");
      await menu.waitFor({ timeout: 5_000 });
      // The models its computer's Codex lists, by their names.
      await menu.getByRole("menuitemradio", { name: /GPT-6\.1 Sol/ }).waitFor({ timeout: 5_000 });
      if (await menu.getByRole("menuitemradio", { name: /O3/ }).count()) throw new Error("电脑报了它的模型列表，就不该再列内置的旧模型");
      await settle(page, 150);
      await shot(page, size, scheme, "composer-model");
      await menu.getByRole("menuitemradio", { name: "中", exact: true }).click();
      await page.waitForFunction(() => /中/.test(document.querySelector(".sp-home .conv-compose .run-pill:not([data-testid=access-pill])")?.textContent || ""), null, { timeout: 10_000 });
      // (back as it was: the other windows share the mock)
      await pill.click();
      await page.locator(".sp-home .run-pill-menu").getByRole("menuitemradio", { name: "高", exact: true }).click();
      await page.waitForFunction(() => /高/.test(document.querySelector(".sp-home .conv-compose .run-pill:not([data-testid=access-pill])")?.textContent || ""), null, { timeout: 10_000 });
      // Its access: no icon while it follows its computer (as t3code hides
      // the default mode); the model menu's 权限 entry opens its menu, and a
      // level of its own shows as an icon beside the model.
      const access = page.locator(".sp-home .conv-compose [data-testid=access-pill]");
      if (await access.count()) throw new Error(`权限跟随电脑设置时不该显示图标，实际有「${compactText(await access.textContent())}」`);
      await pill.click();
      const entry = page.locator(".sp-home .run-pill-menu [data-testid=run-pill-access]");
      await entry.waitFor({ timeout: 5_000 });
      if (!compactText(await entry.innerText()).includes("工作区（跟随电脑设置）")) throw new Error(`模型菜单里应写着现在的权限，实际「${compactText(await entry.innerText())}」`);
      await entry.click();
      const accessMenu = page.locator(".sp-home .run-pill-menu");
      await accessMenu.getByRole("menuitemradio", { name: /^只读/ }).waitFor({ timeout: 5_000 });
      await settle(page, 150);
      await shot(page, size, scheme, "composer-access");
      await accessMenu.getByRole("menuitemradio", { name: /^只读/ }).click();
      await access.waitFor({ timeout: 10_000 });
      await page.waitForFunction(() => /只读/.test(document.querySelector(".sp-home [data-testid=access-pill]")?.textContent || ""), null, { timeout: 10_000 });
      if ((await access.boundingBox()).width > 30) throw new Error(`权限应只是一个图标，实际宽 ${(await access.boundingBox()).width}px`);
      await access.click();
      await page.locator(".sp-home .run-pill-menu").getByRole("menuitemradio", { name: /^跟随电脑设置/ }).click();
      await access.waitFor({ state: "detached", timeout: 10_000 });
      // In its own session and not said yet: 模型未知, and how it comes to be known.
      if (narrow) await clickVisible(page, page.locator('.sp-strip-face[title="Release (Claude 云端)"]'));
      else await clickVisible(page, page.locator(".sp-side .sp-member:visible", { hasText: "Release (Claude 云端)" }));
      const chat = page.locator(".sp-pane-right");
      const unknown = chat.locator(".conv-compose .run-pill:not([data-testid=access-pill])");
      await unknown.waitFor({ timeout: 10_000 });
      const said = compactText(await unknown.innerText());
      if (said !== "模型未知") throw new Error(`没上报模型的 agent 应写「模型未知」，实际「${said}」`);
      await unknown.click();
      const note = chat.locator(".run-pill-menu");
      await note.waitFor({ timeout: 5_000 });
      if (!/runtime set/.test(await note.innerText())) throw new Error("点开应说明怎么让它报上模型");
      await settle(page, 150);
      await shot(page, size, scheme, "composer-model-unknown");
      await chat.locator(".run-pill-scrim").click({ position: { x: 5, y: 5 } });
      await note.waitFor({ state: "detached", timeout: 5_000 });
      await clickVisible(page, chat.getByRole("button", { name: "关掉这一栏" }));
    });

    // A page an agent published: its link in the reply is a card; it opens
    // in the page panel (beside the chat when there is room), from another
    // origin; a link in it goes to the browser; a newer version is said.
    await step("网页 · agent 做的网页", async () => {
      await go(page, "官网改版", narrow);
      if (narrow) await clickVisible(page, page.locator('.sp-strip-face[title="Release (Claude 云端)"]'));
      else await clickVisible(page, page.locator(".sp-side .sp-member:visible", { hasText: "Release (Claude 云端)" }));
      const chat = page.locator(".sp-pane-right");
      const card = chat.locator(".pg-card", { hasText: "v0.16.8 发布说明" });
      await card.waitFor({ timeout: 15_000 });
      if (!(await card.innerText()).includes("Release (Claude 云端) 发布")) throw new Error("卡片上应写由谁发布");
      await card.scrollIntoViewIfNeeded();
      await settle(page, 200);
      await shot(page, size, scheme, "page-card");
      await clickVisible(page, card);
      const panel = page.locator(".pg-panel");
      await panel.waitFor({ timeout: 10_000 });
      const frame = page.frameLocator(".pg-frame");
      await frame.locator("h1", { hasText: "发布说明" }).waitFor({ timeout: 15_000 });
      // The loading scene (a hopping mushroom) is gone once it has loaded.
      await page.locator("[data-testid=page-loading]").waitFor({ state: "detached", timeout: 10_000 });
      if ((await frame.locator(".bar").count()) !== 3) throw new Error("网页里的脚本应该跑起来，画出三条");
      const src = await page.locator(".pg-frame").getAttribute("src");
      if (!src || new URL(src).origin === new URL(page.url()).origin) throw new Error(`网页应该在另一个源里打开：${src}`);
      if (!narrow && !(await page.evaluate(() => document.documentElement.classList.contains("fp-docked")))) throw new Error("宽窗口里网页应停在对话旁边");
      await settle(page, 300);
      await shot(page, size, scheme, "page-panel");
      // A link out of the page: the browser.
      await frame.locator("#out").dispatchEvent("click");
      await page.waitForFunction(async () => {
        const r = await (await fetch("/app/mock/opened")).json();
        return r.urls.includes("https://github.com/myco-ai/myco/releases");
      }, null, { timeout: 5_000 });
      // A newer version: said at the top; shown when asked.
      const v = await page.evaluate(async () => (await (await fetch("/app/mock/pages/pg_release/publish", { method: "POST" })).json()).version);
      await panel.locator(".pg-new", { hasText: `第 ${v} 版` }).waitFor({ timeout: 25_000 });
      await clickVisible(page, panel.locator(".pg-new").getByRole("button", { name: "看新版本" }));
      await frame.locator(".sub", { hasText: `第 ${v} 版` }).waitFor({ timeout: 10_000 });
      await clickVisible(page, panel.getByRole("button", { name: "关闭" }));
      await panel.waitFor({ state: "detached", timeout: 5_000 });
      await clickVisible(page, chat.getByRole("button", { name: "关掉这一栏" }));
    });

    // A live page: a dev server on the agent's computer, forwarded; its
    // card says so and whether it is on.
    await step("网页 · 实时预览", async () => {
      await go(page, "官网改版", narrow);
      if (narrow) await clickVisible(page, page.locator('.sp-strip-face[title="Release (Claude 云端)"]'));
      else await clickVisible(page, page.locator(".sp-side .sp-member:visible", { hasText: "Release (Claude 云端)" }));
      const chat = page.locator(".sp-pane-right");
      const card = chat.locator(".pg-card", { hasText: "下载页（实时）" });
      await card.waitFor({ timeout: 15_000 });
      await card.locator(".pg-live.is-on", { hasText: "实时 · 在线" }).waitFor({ timeout: 5_000 });
      if (!(await card.innerText()).includes("5173 端口")) throw new Error("实时网页的卡片应写是哪台电脑的哪个端口");
      await clickVisible(page, card);
      const panel = page.locator(".pg-panel");
      await page.frameLocator(".pg-frame").locator("h1", { hasText: "下载 myco" }).waitFor({ timeout: 15_000 });
      if (!(await panel.locator(".fp-titles").innerText()).includes("实时")) throw new Error("面板上应写这是实时的");
      const src = await page.locator(".pg-frame").getAttribute("src");
      if (!src || !/\/$/.test(new URL(src).pathname)) throw new Error(`实时网页应从根路径打开：${src}`);
      await settle(page, 300);
      await shot(page, size, scheme, "page-live");
      await clickVisible(page, panel.getByRole("button", { name: "关闭" }));
      await panel.waitFor({ state: "detached", timeout: 5_000 });
      await clickVisible(page, chat.getByRole("button", { name: "关掉这一栏" }));
    });

    await step("网页 · 应用内直达链接", async () => {
      await go(page,"官网改版",narrow);
      if (narrow) await clickVisible(page,page.locator('.sp-strip-face[title="Release (Claude 云端)"]'));
      else await clickVisible(page,page.locator(".sp-side .sp-member:visible",{hasText:"Release (Claude 云端)"}));
      const chat = page.locator(".sp-pane-right"), panel = page.locator(".pg-panel");
      const first = chat.locator(".conv-msg", {hasText:"直达链接一"}).first();
      const second = chat.locator(".conv-msg", {hasText:"直达链接二"}).first();
      await first.locator('.pg-card-name').getByText('示例影片 · 第 01 集',{exact:true}).waitFor();
      await second.locator('.pg-card-name').getByText('示例影片 · 第 02 集 & extras',{exact:true}).waitFor();
      await first.locator('.pg-card-source').getByText('应用内路由测试',{exact:true}).waitFor();
      await chat.locator('.conv-msg',{hasText:'直达链接三'}).first().locator('.pg-card-source').getByText('#i12',{exact:true}).waitFor();
      // Link words that are the page's own name: the title alone, not the
      // same words again below it.
      const fourth = chat.locator('.conv-msg',{hasText:'直达链接四'}).first().locator('.pg-card');
      await fourth.locator('.pg-card-about', {hasText:'发布'}).waitFor();
      if (await fourth.locator('.pg-card-source').count()) throw new Error(`标题和网页名一样时不该再写一遍：${compactText(await fourth.innerText())}`);
      // A link to a page deleted since: the card finds it gone and draws
      // nothing (no React #300 from a hook after that early return, which
      // blanked the whole window); the link in the text stays.
      const fifth = chat.locator('.conv-msg',{hasText:'直达链接五'}).first();
      await fifth.getByRole('link',{name:'已经删掉的网页'}).waitFor();
      await page.waitForTimeout(400);
      if (await fifth.locator('.pg-card').count()) throw new Error("已删除网页的链接不该有卡片");
      await chat.locator('.conv-msg',{hasText:'直达链接四'}).first().waitFor();
      await shot(page,size,scheme,"page-link-titles");
      // A route card must retain the link, rather than opening only the page ID.
      const navigation = fragment => page.waitForEvent("framenavigated",{predicate:f=>f.url().includes("#watch") && f.url().includes(fragment),timeout:15000});
      const firstNavigation = navigation("%E7%AC%AC01%E9%9B%86");
      await clickVisible(page, first.locator(".pg-card"));
      await firstNavigation;
      const frame = () => page.frames().find(f => f.url().includes("#watch"));
      await page.waitForFunction(() => document.querySelector(".pg-frame")?.getAttribute("src")?.includes("%E7%AC%AC01%E9%9B%86"));
      await frame().waitForFunction(() => !!window.myco);
      const ctx = await frame().evaluate(() => window.myco.ready);
      if (ctx.page.url !== "http://192.168.1.20:7780/pages/pg_routes") throw Error("ready must expose the public page URL, not the private frame URL");
      // The normal Markdown link follows exactly the same route path.
      await frame().evaluate(() => { window.__routeMarker = "kept"; });
      if (narrow) await clickVisible(page,panel.getByRole("button",{name:"收起",exact:true}));
      const secondNavigation = navigation("%E7%AC%AC02%E9%9B%86");
      await clickVisible(page,second.locator('a[href*="#watch"]'));
      await secondNavigation;
      await page.waitForFunction(() => document.querySelector(".pg-frame")?.getAttribute("src")?.includes("%E7%AC%AC02%E9%9B%86"));
      if (await panel.locator(".pg-tab").count()) throw Error("two routes to one page must reuse one tab");
      await frame().waitForFunction(() => !!window.myco);
      if (await frame().evaluate(() => window.__routeMarker) !== "kept") throw Error("changing the fragment must preserve the page document");
      await frame().addScriptTag({content:pageRouteScript});
      await frame().evaluate(() => { window.__routeCount=0; window.__stopRoute=window.__routeModule.subscribeAppRoute(()=>window.__routeCount++); });
      if (narrow) await clickVisible(page,panel.getByRole("button",{name:"收起",exact:true}));
      await clickVisible(page, second.locator(".pg-card"));
      await frame().waitForFunction(()=>window.__routeCount===1);
      if (await frame().evaluate(() => window.__routeMarker) !== "kept") throw Error("repeated deep links must keep the page document");
      // Returning through an ordinary page link clears the route, in place.
      if (narrow) await clickVisible(page,panel.getByRole("button",{name:"收起",exact:true}));
      await clickVisible(page,chat.locator(".conv-msg",{hasText:"直达普通入口"}).first().locator(".pg-card"));
      const sameFrame=page.frames().find(f=>f.url().includes("/p/"));
      await sameFrame.waitForFunction(()=>location.hash==="");
      if (await sameFrame.evaluate(()=>window.__routeMarker)!=="kept") throw Error("a plain link back to the page must keep its document");
      await shot(page,size,scheme,"page-route");
      await clickVisible(page, panel.getByRole("button",{name:"关闭",exact:true}));
      await panel.waitFor({state:"detached"});
      await clickVisible(page,chat.getByRole("button",{name:"关掉这一栏"}));
    });

    await step("网页 · 另一个 App 正在打开", async () => {
      const zh = scheme === "dark";
      await page.goto(`${r.base}/?lang=${zh ? "zh" : "en"}`);
      await page.locator(".app-shell").waitFor();
      const routeURL = "**/app/hubs/*/pages/pg_release/open";
      let busy = true;
      intentionalPageOriginBusy.add(page);
      await page.route(routeURL, route => busy
        // An older backend's wording must also receive the localized guidance.
        ? route.fulfill({ status: 503, json: { error: "page_origin_unavailable", message: "the page's local storage address is unavailable; close the other app using it and retry" } })
        : route.continue());
      const panel = page.locator(".pg-panel");
      const openPage = () => page.evaluate(() => window.dispatchEvent(new CustomEvent("myco-open-page", {
        detail: { kind: "page", hubId: "hub_studio", id: "pg_release" },
      })));
      const closePage = async () => {
        await panel.getByRole("button", { name: zh ? "关闭" : "Close", exact: true }).click();
        await panel.waitFor({ state: "detached" });
      };
      await openPage();
      await panel.getByText(zh
        ? "这个页面正在另一个 myco App 里打开，请先退出另一个 App 再试。"
        : "This page is open in another myco App. Quit that App, then try again.", { exact: true }).waitFor();
      if (await panel.locator(".pg-frame").count()) throw Error("a busy page origin must not open a fallback frame");
      await shot(page, size, scheme, "page-origin-in-use");
      await closePage();
      busy = false; // The other App has quit; retry the same page.
      intentionalPageOriginBusy.delete(page);
      await openPage();
      await panel.frameLocator(".pg-frame").locator("h1").waitFor();
      await closePage();
      await page.unroute(routeURL);
      await page.goto(`${r.base}/?lang=zh`);
      await page.locator(".app-shell").waitFor();
    });

    await step("网页 · 恢复旧本机文件", async () => {
      const zh = scheme === "dark";
      await page.goto(`${r.base}/?lang=${zh ? "zh" : "en"}`);
      await page.locator(".app-shell").waitFor();
      const recoveryOrigin = `http://${HOST}:${mockPort()}`;
      const recovery = `${recoveryOrigin}/__myco/recovery-test/`;
      let scans = 0;
      await page.route("**/app/hubs/*/pages/pg_release", async route => {
        const response = await route.fetch();
        await route.fulfill({ response, json: { ...await response.json(), template: { id: "tp_myco_photo", name: "Photo", version: "1.0.0" } } });
      });
      await page.route("**/app/hubs/*/pages/pg_release/open", async route => {
        const response = await route.fetch();
        await route.fulfill({ response, json: { ...await response.json(), recovery: true } });
      });
      await page.route("**/app/hubs/*/browser", route => route.fulfill({ json: { ok: true } }));
      await page.route("**/app/page-storage-recovery", route => route.fulfill({ json: { url: recovery } }));
      await page.route(`${recovery}**`, async route => {
        const url = new URL(route.request().url());
        if (url.pathname.endsWith("/seed")) return route.fulfill({ contentType: "text/html", body: "<!doctype html><title>Seed</title>" });
        if (url.pathname.endsWith("/recover.js")) return route.fulfill({ contentType: "text/javascript", body: await readFile(path.join(WEB, "../internal/console/page_recovery.js")) });
        if (url.searchParams.has("probe")) scans++;
        return route.fulfill({ contentType: "text/html", body: await readFile(path.join(WEB, "../internal/console/page_recovery.html")) });
      });
      const panel = page.locator(".pg-panel");
      const more = panel.getByRole("button", { name: zh ? "更多页面操作" : "More page actions" });
      const recover = zh ? "恢复旧本机文件" : "Recover older local files";
      const close = zh ? "关闭" : "Close";
      const openPage = () => page.evaluate(() => window.dispatchEvent(new CustomEvent("myco-open-page", {
        detail: { kind: "page", hubId: "hub_studio", id: "pg_release" },
      })));
      const closePage = async () => {
        await panel.getByRole("button", { name: close, exact: true }).click();
        await panel.waitFor({ state: "detached" });
      };
      await openPage();
      await page.frameLocator(".pg-frame").locator("h1").waitFor();
      for (let i = 0; !scans && i < 30; i++) await page.waitForTimeout(100);
      if (scans !== 1) throw Error("host should probe the retired origin once");
      await page.locator('iframe[title="Recovery inventory"][data-checked="true"]').waitFor({ state: "attached" });
      if (await more.count() || await panel.locator(".fp-title-hint").count()) throw Error("empty legacy storage must not show a recovery menu or hint");
      await shot(page, size, scheme, "page-recovery-empty");
      await closePage();

      const seedNavigation = page.waitForEvent("framenavigated", frame => frame.url() === recovery + "seed");
      await page.evaluate(url => {
        const frame = document.createElement("iframe"); frame.id = "recovery-seed"; frame.hidden = true; frame.src = url; document.body.append(frame);
      }, recovery + "seed");
      await (await seedNavigation).evaluate(() => Promise.all(["myco-photo", "myco-video"].map(name => new Promise((resolve, reject) => {
        const request = indexedDB.open(name, 1);
        request.onupgradeneeded = () => request.result.createObjectStore("files");
        request.onerror = () => reject(request.error);
        request.onsuccess = () => {
          const db = request.result;
          const tx = db.transaction("files", "readwrite");
          tx.objectStore("files").put({ file: new Blob(["synthetic fixture"]), name: name + ".png" }, "fixture");
          tx.oncomplete = () => { db.close(); resolve(); };
          tx.onabort = () => reject(tx.error);
        };
      }))));
      await page.locator("#recovery-seed").evaluate(node => node.remove());
      await openPage();
      await more.waitFor();
      await panel.locator(".fp-title-hint").waitFor();
      if (await panel.locator(".pg-new").count()) throw Error("recovery must only appear in the title bar");
      const show = async () => {
        await more.click();
        await page.getByRole("menuitem", { name: recover, exact: true }).click();
        const dialog = page.getByRole("dialog", { name: recover, exact: true });
        await dialog.getByText("myco-photo.png", { exact: false }).waitFor();
        if (await dialog.locator("select option").count() !== 2 || await dialog.locator("select").inputValue() !== "1") throw Error("the viewer should select Photo and only list sources with data");
        return dialog;
      };
      let dialog = await show();
      await shot(page, size, scheme, "page-recovery-available");
      await dialog.getByRole("button", { name: close, exact: true }).click();
      await dialog.waitFor({ state: "detached" });
      dialog = await show();
      await page.keyboard.press("Escape");
      await dialog.waitFor({ state: "detached" });
      dialog = await show();
      const [download] = await Promise.all([
        page.waitForRequest(request => request.method() === "POST" && new URL(request.url()).pathname === "/app/page-download", { timeout: 10_000 }),
        dialog.getByRole("button", { name: zh ? "保存副本" : "Save copy", exact: true }).click({ timeout: 7_000 }),
      ]);
      if (!download.url().endsWith("name=myco-photo.png") || download.postData() !== "synthetic fixture") throw Error("could not save the original");
      await dialog.getByRole("button", { name: zh ? "标记已恢复" : "Mark recovered", exact: true }).click();
      await more.waitFor({ state: "detached" });
      await dialog.getByRole("button", { name: close, exact: true }).click();
      await closePage();
      const previousScans = scans;
      await openPage();
      for (let i = 0; scans === previousScans && i < 30; i++) await page.waitForTimeout(100);
      if (scans !== previousScans + 1) throw Error("reopening should check once");
      await page.locator('iframe[title="Recovery inventory"][data-checked="true"]').waitFor({ state: "attached" });
      if (await more.count() || await panel.locator(".fp-title-hint").count()) throw Error("the recovered app must stay hidden after reopening");
      await closePage();
      // These interceptions and language belong only to the recovery scene.
      for (const pattern of ["**/app/hubs/*/pages/pg_release", "**/app/hubs/*/pages/pg_release/open",
        "**/app/hubs/*/browser", "**/app/page-storage-recovery", `${recovery}**`]) await page.unroute(pattern);
      // Restore the suite's fixture language even at narrow widths, where
      // the next (multi-tab) scene is skipped.
      await page.goto(`${r.base}/?lang=zh`);
      await page.locator(".app-shell").waitFor();
    });

    // Several pages open: a tab each, under the panel's head; opening one
    // already open shows it; each keeps its page while another is shown.
    if (!narrow) await step("网页 · 多个标签", async () => {
      await go(page, "官网改版", narrow);
      await clickVisible(page, page.locator(".sp-side .sp-member:visible", { hasText: "Release (Claude 云端)" }));
      const chat = page.locator(".sp-pane-right");
      const panel = page.locator(".pg-panel");
      await clickVisible(page, chat.locator(".pg-card", { hasText: "v0.16.8 发布说明" }));
      await page.frameLocator(".pg-view:not(.is-hidden) .pg-frame").locator("h1").waitFor({ timeout: 15_000 });
      if (await panel.locator(".pg-tab").count()) throw new Error("只开一个网页时不该有标签");
      await clickVisible(page, chat.locator(".pg-card", { hasText: "下载页（实时）" }));
      await panel.locator(".pg-tab.is-on", { hasText: "下载页" }).waitFor({ timeout: 10_000 });
      await page.frameLocator(".pg-view:not(.is-hidden) .pg-frame").locator("h1", { hasText: "下载 myco" }).waitFor({ timeout: 15_000 });
      if ((await panel.locator(".pg-tab").count()) !== 2) throw new Error("开两个网页应有两个标签");
      await settle(page, 300);
      await shot(page, size, scheme, "page-tabs");
      // Back to the first: its page was kept (one frame each).
      await clickVisible(page, panel.locator(".pg-tab", { hasText: "发布说明" }).locator(".pg-tab-main"));
      await panel.locator(".fp-titles h3", { hasText: "发布说明" }).waitFor({ timeout: 5_000 });
      if ((await page.locator(".pg-frame").count()) !== 2) throw new Error("切换标签不该重新加载另一个网页");
      // Tucked away (收起): the pages stay, the chat gets its room back, a
      // button in the corner brings them back as they were.
      const mainRight = () => page.evaluate(() => document.querySelector(".app-main").getBoundingClientRect().right);
      const docked = await mainRight();
      await clickVisible(page, panel.getByRole("button", { name: "收起", exact: true }));
      // (the panel is one for the whole App: its toggle is at the top bar's right end)
      const restore = page.locator(".app-crumbbar .pg-toggle");
      await restore.waitFor({ timeout: 5_000 });
      if (!(await restore.innerText()).includes("2") || (await restore.getAttribute("aria-pressed")) !== "false") throw new Error("收起后顶栏右边的「网页」应写着有几个、不是按下的");
      if (await panel.isVisible()) throw new Error("收起后面板应藏起来");
      if ((await page.locator(".pg-frame").count()) !== 2) throw new Error("收起时网页应保留");
      await page.waitForFunction((d) => document.querySelector(".app-main").getBoundingClientRect().right > d + 100, docked, { timeout: 5_000 });
      await settle(page, 250);
      await shot(page, size, scheme, "page-tucked");
      await clickVisible(page, restore);
      await panel.locator(".fp-titles h3", { hasText: "发布说明" }).waitFor({ timeout: 5_000 });
      if ((await restore.getAttribute("aria-pressed")) !== "true") throw new Error("面板展开时顶栏的「网页」应是按下的");
      await page.waitForFunction((d) => Math.abs(document.querySelector(".app-main").getBoundingClientRect().right - d) <= 2, docked, { timeout: 5_000 })
        .catch(() => { throw new Error("展开后对话应回到原来的宽度"); });
      // Dragging the panel's edge: the chat's edge follows (no gap).
      const edge = await panel.locator(".fp-edge").boundingBox();
      await page.mouse.move(edge.x + edge.width / 2, edge.y + 200);
      await page.mouse.down();
      for (let x = 0; x <= 120; x += 20) await page.mouse.move(edge.x + edge.width / 2 + x, edge.y + 200);
      await page.mouse.up();
      await page.waitForTimeout(400);
      const gap = await page.evaluate(() => document.querySelector(".pg-panel").getBoundingClientRect().left - document.querySelector(".app-main").getBoundingClientRect().right);
      if (gap < 0 || gap > 20) throw new Error(`拖动面板后，对话和面板之间应只有一条缝，实际 ${Math.round(gap)}px`);
      await panel.locator(".fp-edge").dblclick();
      // Opening one already open shows it, no new tab.
      await clickVisible(page, chat.locator(".pg-card", { hasText: "下载页（实时）" }));
      await panel.locator(".pg-tab.is-on", { hasText: "下载页" }).waitFor({ timeout: 5_000 });
      if ((await panel.locator(".pg-tab").count()) !== 2) throw new Error("开着的网页再点一次不该多一个标签");
      await staysIdle(page, "开着两个网页");
      // Closing a tab; the last one closes the panel.
      await clickVisible(page, panel.locator(".pg-tab", { hasText: "下载页" }).getByRole("button", { name: /关闭/ }));
      await panel.locator(".fp-titles h3", { hasText: "发布说明" }).waitFor({ timeout: 5_000 });
      if (await panel.locator(".pg-tab").count()) throw new Error("剩一个网页时标签应收起");
      // × closes them all.
      await clickVisible(page, chat.locator(".pg-card", { hasText: "下载页（实时）" }));
      await panel.locator(".pg-tab", { hasText: "下载页" }).waitFor({ timeout: 5_000 });
      await clickVisible(page, panel.getByRole("button", { name: "关闭全部 2 个网页" }));
      await panel.waitFor({ state: "detached", timeout: 5_000 });
      if (await page.locator(".pg-toggle").count()) throw new Error("全部关闭后顶栏不该再有「网页」");
      await clickVisible(page, chat.getByRole("button", { name: "关掉这一栏" }));
    });

    await step("浏览器 · 主人批准固定版本", async () => {
      await go(page, "官网改版", narrow);
      if (narrow) await clickVisible(page, page.locator('.sp-strip-face[title="Release (Claude 云端)"]'));
      else await clickVisible(page, page.locator(".sp-side .sp-member:visible", { hasText: "Release (Claude 云端)" }));
      await clickVisible(page, page.locator(".sp-pane-right .pg-card", {hasText:"上线清单"}));
      const frame=page.frameLocator(".pg-frame");
      await frame.locator("h1").waitFor({timeout:15000});
      const request={script_id:"monthly_report",version:3,profile:"profile_work",script:{name:"月报检查",profile:"profile_work",start_url:"https://example.com/reports",params:[],on_error:"stop",graph:{nodes:[{id:"check-title",type:"js",code:"return document.title;"},{id:"open-summary",type:"navigate",url:"https://example.com/summary"}],edges:[["check-title","open-summary"]]}},scripts:{}};
      const ask=()=>frame.locator("body").evaluate((_body,request)=>{
        window.__browserApprovalResult=null;
        window.myco.browser.approvals.request(request).then(value=>window.__browserApprovalResult={value},error=>window.__browserApprovalResult={error:error.code});
      },request);
      await ask();
      const modal=page.getByRole("dialog",{name:"浏览器自动化授权"});await modal.waitFor();
      const review=modal.locator("[data-testid=browser-script-review]");await review.waitFor();
      const text=await review.innerText();
      if(!text.includes("v3")||!text.includes("document.title")||!text.includes("https://example.com/reports")||!text.includes("https://example.com/summary"))throw new Error("Trusted review omitted version, URL or executable code");
      await shot(page,size,scheme,"browser-script-owner-review");
      await clickVisible(page,modal.getByRole("button",{name:"不允许",exact:true}));await modal.waitFor({state:"hidden"});
      await frame.locator("body").evaluate(async()=>{for(let i=0;i<50&&!window.__browserApprovalResult;i++)await new Promise(r=>setTimeout(r,20));if(window.__browserApprovalResult?.error!=="cancelled")throw new Error("declined script was not cancelled");});
      const before=await frame.locator("body").evaluate(()=>window.myco.browser.approvals.list());if(before.length)throw new Error("Decline saved approval");
      await ask();await modal.waitFor();await clickVisible(page,modal.getByRole("button",{name:"允许",exact:true}));await modal.waitFor({state:"hidden"});
      const result=await frame.locator("body").evaluate(async()=>{for(let i=0;i<100&&!window.__browserApprovalResult;i++)await new Promise(r=>setTimeout(r,20));return window.__browserApprovalResult;});
      if(result?.value?.version!==3||result?.value?.script_id!=="monthly_report"||"confirmation" in result.value||"script" in result.value)throw new Error("Page did not receive private-safe approval metadata");
      await clickVisible(page,page.locator(".pg-panel").getByRole("button",{name:"关闭",exact:true}));
    });

    await step("浏览器 · 配置需要主人确认", async () => {
      await go(page, "官网改版", narrow);
      if (narrow) await clickVisible(page, page.locator('.sp-strip-face[title="Release (Claude 云端)"]'));
      else await clickVisible(page, page.locator(".sp-side .sp-member:visible", {hasText:"Release (Claude 云端)"}));
      await clickVisible(page,page.locator(".sp-pane-right .pg-card",{hasText:"上线清单"}));
      const frame=page.frameLocator(".pg-frame");await frame.locator("h1").waitFor({timeout:15000});
      const settings={proxy:{server:"http://proxy.example:8080",bypass:["*.local","<local>"],username:"fixture-user",password:"write-only-fixture"},user_agent:"Mozilla/5.0 Fixture/1.0",lang:"zh-CN",args:["--window-size=1280,900","--disable-gpu"]};
      const ask=(requested=settings)=>frame.locator("body").evaluate((_body,settings)=>{window.__browserSettingsResult=null;window.myco.browser.profiles.configure("profile_work",settings).then(value=>window.__browserSettingsResult={value},error=>window.__browserSettingsResult={error:error.code});},requested);
      await ask();
      const modal=page.getByRole("dialog",{name:"浏览器自动化授权"});await modal.waitFor();
      const review=modal.locator("[data-testid=browser-settings-review]");await review.waitFor();
      const text=await review.innerText();
      for(const value of ["proxy.example:8080","*.local","Mozilla/5.0 Fixture/1.0","zh-CN","--window-size=1280,900","--disable-gpu"])if(!text.includes(value))throw new Error("Settings review omitted "+value);
      if(text.includes("write-only-fixture"))throw new Error("Settings modal disclosed proxy password");
      const allow=modal.getByRole("button",{name:"允许",exact:true});
      const readAll=async()=>{
        await review.evaluate(el=>{el.scrollTop=el.scrollHeight;});
        await allow.waitFor({state:"visible"});
        await page.waitForFunction(()=>!document.querySelector('.pg-remote-ask .app-btn-primary')?.disabled);
      };
      await modal.evaluate(el=>Promise.all(el.getAnimations().map(a=>a.finished)));
      const actionsInitial=await modal.locator('.app-modal-actions').boundingBox();
      const overflow=await review.evaluate(el=>el.scrollHeight>el.clientHeight+2);
      if(overflow && !await allow.isDisabled())throw new Error("Overflowing settings can be allowed before reading");
      await readAll();
      // Check geometry inside the scroll viewport: locator visibility alone does
      // not detect content clipped by a scroll container.
      const visible=await review.evaluate(el=>{
        const box=el.getBoundingClientRect();
        const args=el.querySelector('dd:last-of-type').getBoundingClientRect();
        const warning=el.querySelector('p:last-child').getBoundingClientRect();
        return args.top>=box.top && args.bottom<=box.bottom+1 && warning.bottom<=box.bottom+1;
      });
      if(!visible)throw new Error("Launch arguments or UA warning cannot be scrolled into view");
      const actionsBefore=await modal.locator('.app-modal-actions').boundingBox();
      if(Math.abs(actionsInitial.y-actionsBefore.y)>1)throw new Error("Reading settings shifted approval buttons");
      await review.evaluate(el=>{el.scrollTop=0;});
      const actionsAfter=await modal.locator('.app-modal-actions').boundingBox();
      if(Math.abs(actionsBefore.y-actionsAfter.y)>1)throw new Error("Review scrolling moved approval buttons");
      await readAll();
      await shot(page,size,scheme,"browser-profile-settings-owner-review-bottom");
      await clickVisible(page,modal.getByRole("button",{name:"不允许",exact:true}));await modal.waitFor({state:"hidden"});
      let result=await frame.locator("body").evaluate(async()=>{for(let i=0;i<100&&!window.__browserSettingsResult;i++)await new Promise(r=>setTimeout(r,20));return window.__browserSettingsResult;});
      if(result?.error!=="cancelled")throw new Error("Declined settings were not cancelled");
      const before=await frame.locator("body").evaluate(()=>window.myco.browser.status());if(before.profiles[0].settings.proxy)throw new Error("Decline changed profile settings");
      await ask();await modal.waitFor();
      if(overflow && !await allow.isDisabled())throw new Error("New settings review did not reset the read requirement");
      await readAll();await clickVisible(page,allow);await modal.waitFor({state:"hidden"});
      result=await frame.locator("body").evaluate(async()=>{for(let i=0;i<100&&!window.__browserSettingsResult;i++)await new Promise(r=>setTimeout(r,20));return window.__browserSettingsResult;});
      if(!result?.value?.settings?.proxy?.has_password||JSON.stringify(result).includes("write-only-fixture")||"confirmation" in result.value)throw new Error("Configured profile returned private credentials");
      const {password:_password,...storedProxy}=settings.proxy;
      for(const [kind,proxy,retains] of [
        ["same",storedProxy,true],
        ["server",{...storedProxy,server:"http://other.example:8080"},false],
        ["scheme",{...storedProxy,server:"https://proxy.example:8080"},false],
        ["username",{...storedProxy,username:"other-user"},false],
      ]) {
        await ask({...settings,proxy});await modal.waitFor();
        const summary=await review.innerText();
        if(!summary.includes(retains?"保留已保存的密码":"清除已保存的密码"))throw new Error("Wrong saved-password review for "+kind);
        await clickVisible(page,modal.getByRole("button",{name:"不允许",exact:true}));await modal.waitFor({state:"hidden"});
      }
      const remove=()=>frame.locator("body").evaluate(()=>{window.__browserRemoval=null;window.myco.browser.profiles.remove("profile_work").then(value=>window.__browserRemoval={value},error=>window.__browserRemoval={error:error.code});});
      await remove();await modal.waitFor();
      const deletionText=await modal.innerText();
      for(const part of ["永久删除","工作资料","登录状态","本机下载","所有工作区","不能恢复"])if(!deletionText.includes(part))throw new Error("Deletion review omitted "+part);
      await shot(page,size,scheme,"browser-profile-delete-owner-review");
      await clickVisible(page,modal.getByRole("button",{name:"不允许",exact:true}));await modal.waitFor({state:"hidden"});
      let removal=await frame.locator("body").evaluate(async()=>{for(let i=0;i<100&&!window.__browserRemoval;i++)await new Promise(r=>setTimeout(r,20));return window.__browserRemoval;});
      if(removal?.error!=="cancelled")throw new Error("Declined profile deletion was not cancelled");
      if(!(await frame.locator("body").evaluate(()=>window.myco.browser.status())).profiles.length)throw new Error("Decline deleted a profile");
      await remove();await modal.waitFor();await clickVisible(page,modal.getByRole("button",{name:"允许",exact:true}));await modal.waitFor({state:"hidden"});
      removal=await frame.locator("body").evaluate(async()=>{for(let i=0;i<100&&!window.__browserRemoval;i++)await new Promise(r=>setTimeout(r,20));return window.__browserRemoval;});
      if(removal?.value!==true || (await frame.locator("body").evaluate(()=>window.myco.browser.status())).profiles.length)throw new Error("Confirmed deletion did not remove the profile");
      await clickVisible(page,page.locator(".pg-panel").getByRole("button",{name:"关闭",exact:true}));
    });

    // The myco bridge: the page's shared state, written by you, changed by
    // its agent (it comes to the page), and a message to its agent, asked
    // once. (The four windows share the mock: versions are read, not assumed.)
    await step("网页 · 和 agent 一起动手", async () => {
      await go(page, "官网改版", narrow);
      if (narrow) await clickVisible(page, page.locator('.sp-strip-face[title="Release (Claude 云端)"]'));
      else await clickVisible(page, page.locator(".sp-side .sp-member:visible", { hasText: "Release (Claude 云端)" }));
      const chat = page.locator(".sp-pane-right");
      await clickVisible(page, chat.locator(".pg-card", { hasText: "上线清单" }));
      const panel = page.locator(".pg-panel");
      const frame = page.frameLocator(".pg-frame");
      await frame.locator("#who", { hasText: "状态第" }).waitFor({ timeout: 15_000 });
      const st = () => page.evaluate(async () => (await (await fetch("/app/hubs/hub_studio/pages/pg_checklist/state")).json()));
      // You tick an item: it is saved on the hub.
      const before = await st();
      const box = frame.locator('input[data-i="3"]');
      await box.dispatchEvent("click");
      await page.waitForFunction(async (v) => (await (await fetch("/app/hubs/hub_studio/pages/pg_checklist/state")).json()).version > v, before.version, { timeout: 10_000 });
      // Its agent writes: the page shows it.
      const mark = 100 + Math.floor(Math.random() * 1000);
      await page.evaluate(async (m) => { await fetch("/app/mock/pages/pg_checklist/state", { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ state: { done: [0, 1, 2], mark: m } }) }); }, mark);
      await frame.locator("#who", { hasText: "Release (Claude 云端) 改了" }).waitFor({ timeout: 10_000 });
      if (!(await frame.locator('input[data-i="2"]').isChecked())) throw new Error("agent 改的状态应推到网页里");
      if ((await st()).state.mark !== mark) throw new Error("agent 写的状态应是最新的");
      await settle(page, 200);
      await shot(page, size, scheme, "page-bridge");
      // A message to its agent: asked once.
      await frame.locator("#hand").dispatchEvent("click");
      const ask = page.locator(".pg-ask");
      await ask.waitFor({ timeout: 5_000 });
      await settle(page, 250);
      await shot(page, size, scheme, "page-bridge-ask");
      await clickVisible(page, ask.getByRole("button", { name: "允许并发送" }));
      await frame.locator("#note", { hasText: "已发给 agent" }).waitFor({ timeout: 10_000 });
      await chat.locator(".conv-msg.is-me", { hasText: "来自网页「上线清单」" }).first().waitFor({ timeout: 10_000 });
      await clickVisible(page, panel.getByRole("button", { name: "关闭" }));
      await panel.waitFor({ state: "detached", timeout: 5_000 });
      await clickVisible(page, chat.getByRole("button", { name: "关掉这一栏" }));
    });

    // 置顶: what a conversation keeps at hand, a row of tabs under its
    // header. The agent pins (myco pin; here the mock's API), you pin a
    // message and an address; a tab opens its thing (the message is
    // brought to the middle, a page opens in the panel); right-click
    // renames and unpins.
    await step("置顶 · 对话上方的标签", async () => {
      await go(page, "官网改版", narrow);
      if (narrow) await clickVisible(page, page.locator('.sp-strip-face[title="Release (Claude 云端)"]'));
      else await clickVisible(page, page.locator(".sp-side .sp-member:visible", { hasText: "Release (Claude 云端)" }));
      const chat = page.locator(".sp-pane-right");
      await chat.locator(".pg-card", { hasText: "v0.16.8 发布说明" }).waitFor({ timeout: 15_000 });
      const api = (method, path, data) => fetch(`http://${HOST}:${mockPort()}/app/hubs/hub_studio/pins${path}`, { method, headers: { "Content-Type": "application/json" }, body: data ? JSON.stringify(data) : undefined });
      // Start clean (the windows share nothing, but a step may run again).
      for (const p of (await (await api("GET", "?with=release-cloud")).json()).pins) await api("DELETE", `/${p.id}?with=release-cloud`);
      await api("POST", "", { with: "release-cloud", kind: "link", target: "http://192.168.1.20:7780/pages/pg_release", title: "发布说明网页", by: "release-cloud" });
      await page.evaluate(() => window.dispatchEvent(new CustomEvent("myco-pins-changed", { detail: { hubId: "hub_studio" } })));
      const bar = chat.locator("[data-testid=pin-bar]");
      await bar.locator(".pin-chip", { hasText: "发布说明网页" }).waitFor({ timeout: 10_000 });
      // You pin a message: the tab is its first words, not its link.
      const msg = chat.locator(".conv-msg").filter({ has: page.locator(".pg-card", { hasText: "v0.16.8 发布说明" }) }).first();
      await msg.hover();
      await clickVisible(page, msg.locator(".conv-msg-pin"));
      const msgTab = bar.locator(".pin-chip.is-message");
      await msgTab.waitFor({ timeout: 5_000 });
      if ((await msgTab.innerText()).includes("http")) throw new Error(`置顶消息的标签不该带链接，实际「${await msgTab.innerText()}」`);
      await msg.hover();
      await msg.getByRole("button", { name: "取消置顶" }).waitFor({ timeout: 5_000 });
      // An address, from the header's ⋯ menu.
      await clickVisible(page, chat.locator("[data-testid=chat-more]"));
      await clickVisible(page, page.locator(".conv-menu").getByRole("menuitem", { name: "置顶一个网址" }));
      await page.locator("[data-testid=pin-url]").fill("https://example.com/design");
      await page.locator("[data-testid=pin-title]").fill("设计稿");
      await clickVisible(page, page.getByRole("button", { name: "置顶", exact: true }));
      await bar.locator(".pin-chip", { hasText: "设计稿" }).waitFor({ timeout: 5_000 });
      await settle(page, 300);
      await shot(page, size, scheme, "pins");
      // The message's tab brings it to the middle and lights it up.
      await chat.locator(".conv-scroll").first().evaluate((el) => { el.scrollTop = el.scrollHeight; }).catch(() => undefined);
      await clickVisible(page, msgTab);
      await chat.locator(".is-flash").first().waitFor({ timeout: 5_000 });
      // The page's tab opens it in the panel.
      await clickVisible(page, bar.locator(".pin-chip", { hasText: "发布说明网页" }));
      const panel = page.locator(".pg-panel");
      await panel.waitFor({ timeout: 10_000 });
      await clickVisible(page, panel.getByRole("button", { name: "关闭" }));
      await panel.waitFor({ state: "detached", timeout: 5_000 });
      // Right-click: rename, then unpin. (The menu closes on any scroll,
      // and the chat may still be settling after the panel closed: again.)
      const menuOn = (chip, item) => menuPick(page, chip, item);
      const design = bar.locator(".pin-chip", { hasText: "设计稿" });
      await menuOn(design, "重命名");
      await page.locator("[data-testid=pin-title]").fill("设计稿 v2");
      await clickVisible(page, page.getByRole("button", { name: "保存", exact: true }));
      const renamed = bar.locator(".pin-chip", { hasText: "设计稿 v2" });
      await renamed.waitFor({ timeout: 5_000 });
      await menuOn(renamed, "取消置顶");
      await renamed.waitFor({ state: "detached", timeout: 5_000 });
      // (the tab goes at once; the hub hears of it a moment later)
      let left = [];
      for (let i = 0; i < 25; i++) {
        left = (await (await api("GET", "?with=release-cloud")).json()).pins.map((p) => p.title);
        if (left.length === 2 && !left.includes("设计稿 v2")) break;
        await page.waitForTimeout(200);
      }
      if (left.length !== 2 || left.includes("设计稿 v2")) throw new Error(`取消置顶后 Hub 上应剩两个，实际 ${left.join(" / ")}`);
      // A page's card in the chat: right-click pins it above the chat (here
      // it already is, as 发布说明网页: the card says so), or takes it off.
      const card = chat.locator(".pg-card", { hasText: "v0.16.8 发布说明" }).first();
      await card.locator(".pg-card-pinned").waitFor({ timeout: 5_000 });
      await menuOn(card, "取消置顶");
      await bar.locator(".pin-chip", { hasText: "发布说明网页" }).waitFor({ state: "detached", timeout: 5_000 });
      await menuOn(card, "置顶到对话上方");
      await bar.locator(".pin-chip", { hasText: "v0.16.8 发布说明" }).waitFor({ timeout: 5_000 });
      await card.locator(".pg-card-pinned").waitFor({ timeout: 5_000 });
      await clickVisible(page, chat.getByRole("button", { name: "关掉这一栏" }));
    });

    await step("网页 · 记录查询", async () => {
      await go(page, "官网改版", narrow);
      const pattern = "**/app/hubs/hub_studio/pages/pg_checklist/data?*";
      const queries = [];
      await page.route(pattern, async route => {
        const q = new URL(route.request().url()).searchParams;
        queries.push(q);
        const queried = q.has("query_version");
        await route.fulfill({ json: q.get("count") === "true"
          ? { count: 1, seq: 999, query_version: 1 }
          : { records: [{ collection: "issues", id: "i42", version: 3, data: queried ? { n: 42 } : { n: 42, title: "Demo" } }], seq: queried ? 999 : 10, query_version: 1 } });
      });
      try {
        await page.evaluate(() => window.dispatchEvent(new CustomEvent("myco-open-page", { detail: { kind: "page", hubId: "hub_studio", id: "pg_checklist" } })));
        const frame = () => page.frames().find(f => f.url().includes("/p/"));
        await page.frameLocator(".pg-frame").locator("#who").waitFor();
        await frame().evaluate(async () => {
          await window.myco.ready;
          await window.myco.data.list("issues");
          const r = await window.myco.data.list("issues", { fields: ["n"], where: ["status:in:todo,progress", "assignee:alex"], sort: "-n", limit: 1 });
          if (r.records[0].data.n !== 42 || "title" in r.records[0].data) throw new Error("projection was lost");
          const c = await window.myco.data.list("issues", { count: true });
          if (c.count !== 1 || "records" in c) throw new Error("count was lost");
        });
        const q = queries.find(q => q.get("fields") === "n");
        if (!q || q.getAll("where").join("|") !== "status:in:todo,progress|assignee:alex" || q.get("sort") !== "-n" || q.get("limit") !== "1") throw new Error("bridge query options changed in transit");
        const watch = page.waitForRequest(r => r.url().includes("/pages/pg_checklist/changes?"), { timeout: 10_000 });
        await frame().evaluate(() => { window.stopQueryWatch = window.myco.data.on(() => {}); });
        const request = await watch;
        if (new URL(request.url()).searchParams.get("after") !== "10") throw new Error("query/count advanced the shared editor watch cursor");
        await frame().evaluate(() => window.stopQueryWatch());
      } finally {
        await page.unroute(pattern);
        await clickVisible(page, page.locator(".pg-panel").getByRole("button", { name: /关闭/ }).first());
      }
    });

    await step("网页 · 页面附件", async () => {
      await go(page, "官网改版", narrow);
      const meta = "**/app/hubs/hub_studio/pages/pg_checklist";
      const files = "**/app/hubs/hub_studio/pages/pg_checklist/attachments**";
      let oldHub = false, stored, bytes = Buffer.alloc(0), projectWrites = 0;
      const observe = request => { if (/\/projects\/.*\/files\//.test(request.url()) && ["POST", "PUT"].includes(request.method())) projectWrites++; };
      page.on("request", observe);
      await page.route(meta, async route => {
        const response = await route.fetch(), value = await response.json();
        value.template = { id: "tp_myco_media-kit", name: "Media Kit", version: oldHub ? "1.3.1" : "1.4.0", permissions: ["download"], declares: !oldHub };
        if (oldHub) delete value.attachments_version;
        else value.attachments_version = 1;
        await route.fulfill({json:value});
      });
      await page.route(files, async route => {
        const request=route.request(), url=new URL(request.url());
        if(request.method()==="POST" && url.pathname.endsWith("/attachments")) {
          bytes=request.postDataBuffer();
          const key=request.headers()["idempotency-key"];
          if(url.searchParams.get("collection")==="items" ? key!=="stable-key" : !/^desktop:[a-f0-9]{64}$/.test(key)) throw new Error("upload key was lost");
          stored={file_id:"paf_fixture",page:"pg_checklist",collection:url.searchParams.get("collection"),name:url.searchParams.get("name"),size:bytes.length,sha256:"fixture",content_type:request.headers()["content-type"],state:"pending",created_at:new Date().toISOString()};
          if(url.searchParams.get("legacy_name")) stored.legacy_name=url.searchParams.get("legacy_name");
          return route.fulfill({status:201,json:stored});
        }
        if(url.pathname.endsWith("/content")) return route.fulfill({contentType:stored?.content_type || "text/plain",body:bytes});
        if(url.pathname.endsWith("/save")) return route.fulfill({json:{path:"/Downloads/sample.txt"}});
        if(request.method()==="DELETE") {stored=undefined;return route.fulfill({status:204});}
        if(url.searchParams.has("name")) return route.fulfill({json:stored});
        return route.fulfill({json:{attachments_version:1,attachments:stored?[stored]:[],usage:{files_used:stored?1:0,files_max:1000,bytes_used:stored?bytes.length:0,bytes_max:2*1024**3,max_file_bytes:20*1024**2}}});
      });
      const open = async () => {
        await page.evaluate(() => window.dispatchEvent(new CustomEvent("myco-open-page", {detail:{kind:"page",hubId:"hub_studio",id:"pg_checklist"}})));
        await page.frameLocator(".pg-frame").locator("#who").waitFor();
        return page.frames().find(f=>f.url().includes("/p/"));
      };
      const close = () => clickVisible(page,page.locator(".pg-panel").getByRole("button",{name:/关闭/}).first());
      try {
        const frame=await open();
        await frame.evaluate(async () => {
          const ctx=await myco.ready;
          if(!ctx.pageFiles||!myco.features.includes("page-files")) throw new Error("missing page file negotiation: " + JSON.stringify({ctx, features:myco.features}));
          const file=await myco.pageFiles.put("items","sample.txt",new Blob(["page bytes"],{type:"text/plain"}),{key:"stable-key"});
          if(await (await myco.pageFiles.get({...file,page:"pg_other"})).text()!=="page bytes") throw new Error("page file bytes changed");
          if((await myco.pageFiles.info()).files_used!==1||(await myco.pageFiles.list({limit:1})).attachments[0].file_id!==file.file_id) throw new Error("page quota/list changed");
          if((await myco.pageFiles.resolve("old.txt")).file_id!==file.file_id) throw new Error("legacy resolution changed");
          await myco.pageFiles.download(file);
          await myco.pageFiles.remove(file);
          if((await myco.pageFiles.info()).files_used!==0) throw new Error("remove did not release quota");
          const legacyName="mk-pg_checklist-entry-valid000.png";
          await myco.projectFiles.put(legacyName,new Blob(["png"],{type:"image/png"}));
          const resolved=await myco.pageFiles.resolve(legacyName);
          if(resolved.legacy_name!==legacyName||resolved.collection!=="images") throw new Error("legacy upload did not become a page attachment");
          const row=await myco.data.put("images",{file:legacyName},{id:"legacy-file",ifVersion:0});
          if(await (await myco.projectFiles.get(legacyName)).text()!=="png") throw new Error("legacy read lost original bytes");
          if((await myco.projectFiles.info()).max!==1000) throw new Error("legacy bridge did not report page quota");
          await myco.projectFiles.download(legacyName);
          await myco.data.remove("images",row.id,{ifVersion:row.version});
          await myco.pageFiles.remove(resolved);

        });
        await close();oldHub=true;
        const legacy=await open();
        await page.getByText("当前只能查看。请更新工作区后使用页面附件。",{exact:true}).waitFor();
        await legacy.evaluate(async () => {
          const ctx=await myco.ready;
          if(ctx.pageFiles||ctx.me.can_edit!==false) throw new Error("old Hub must be view only");
          for(const run of [()=>myco.pageFiles.put("images","sample.png",new Blob(["png"])),()=>myco.projectFiles.put("mk-pg_checklist-entry-valid000.png",new Blob(["png"],{type:"image/png"})),()=>myco.data.put("images",{}),()=>myco.update({})]) {
            try { await run(); throw new Error("old Hub write was accepted"); } catch(error) {if(error.code!=="unsupported") throw error;}
          }
        });
        if(projectWrites) throw new Error("page storage fell back to project uploads");
        await shot(page,size,scheme,"page-files-upgrade");
      } finally {
        page.off("request",observe);await page.unroute(meta);await page.unroute(files);await close();
      }
    });

    // A page made from the starter `myco template init` writes: its own
    // small HTML table (internal/cli/templatekit), not the official 表格 app
    // (that one is the canvas grid, made from the locked apps checkout and
    // checked in 应用 · 应用库和官方应用). Its records go through the
    // bridge; you edit a cell (saved with its version), the agent adds a row
    // (it shows up), and it exports a CSV to Downloads.
    await step("应用 · 人和 agent 一起填表", async () => {
      await go(page, "官网改版", narrow);
      await page.evaluate(() => window.dispatchEvent(new CustomEvent("myco-open-page", { detail: { kind: "page", hubId: "hub_studio", id: "pg_table" } })));
      const frame = page.frameLocator(".pg-frame");
      await frame.locator("tbody tr").first().waitFor({ timeout: 15_000 });
      const before = await frame.locator("tbody tr").count();
      const title = frame.locator("tbody tr").first().locator("input").first();
      const mark = `${size.width}-${scheme}`;
      await title.fill(`第一行（${mark}）`);
      await title.press("Tab");
      await frame.locator("#note", { hasText: "已保存" }).waitFor({ timeout: 10_000 });
      const saved = await (await fetch(`http://${HOST}:${mockPort()}/app/hubs/hub_studio/pages/pg_table/data?collection=rows`)).json();
      if (!saved.records.some((r) => r.data.title === `第一行（${mark}）`)) throw new Error("改的格子应存到网页的记录里");
      // The agent adds a row: it shows up, saying who.
      await fetch(`http://${HOST}:${mockPort()}/app/mock/pages/pg_table/data/rows`, { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ data: { title: `agent 加的（${mark}）`, status: "待办" } }) });
      await frame.locator("tbody tr").nth(before).waitFor({ timeout: 10_000 });
      await frame.locator("#note", { hasText: "刚改了" }).waitFor({ timeout: 5_000 });
      await settle(page, 300);
      await shot(page, size, scheme, "template-table");
      // Exported: a CSV saved to Downloads, with what is in the table.
      await frame.locator("#export").dispatchEvent("click");
      await frame.locator("#note", { hasText: "已存到" }).waitFor({ timeout: 10_000 });
      const dl = await (await fetch(`http://${HOST}:${mockPort()}/app/mock/last-page-download`)).json();
      if (!dl.name?.endsWith(".csv") || !dl.text?.includes(`agent 加的（${mark}）`)) throw new Error(`导出的 CSV 不对：${JSON.stringify(dl).slice(0, 200)}`);
      await clickVisible(page, page.locator(".pg-panel").getByRole("button", { name: /关闭/ }).first());
    });

    // 应用 (templates): myco's own first, then the workspace's; one makes a page in the
    // panel (with sample data), listed under them to open again. The board
    // and calendar of 多维表格, and a document typed with shortcuts.
    await step("应用 · 应用库和官方应用", async () => {
      await go(page, "应用", narrow);
      const lib = page.locator("[data-testid=templates-official] [data-shelf=office] .tp-card");
      await lib.first().waitFor({ timeout: 15_000 });
      const names = (await lib.allInnerTexts()).map(compactText);
      // The suite grows (学习工作台 joined it): check the core ones are there, in order.
      const core = ["表格", "多维表格", "文档", "幻灯片", "会议记录"];
      const at = core.map((c) => names.findIndex((n) => n.startsWith(c) && !(c === "表格" && n.startsWith("多维表格"))));
      if (at.some((i) => i < 0) || at.some((i, k) => k > 0 && i < at[k - 1])) throw new Error(`办公套件应依次有 ${core.join("、")}，实际 ${names.join(" / ")}`);
      await page.locator("[data-testid=templates-own] .tp-card").first().waitFor({ timeout: 5_000 });
      // myco's own apps update on their own; fetched now on request.
      await clickVisible(page, page.locator("[data-testid=apps-sync]"));
      await page.locator(".tp-sync-note", { hasText: "已是最新" }).waitFor({ timeout: 5_000 });
      await settle(page, 300);
      await shot(page, size, scheme, "templates");
      const mark = `${size.width}-${scheme}`;
      // (a narrow window: the page panel covers the sidebar; tucked away first)
      const tuck = async () => {
        const panel = page.locator(".pg-panel:visible");
        if (await panel.count()) {
          await clickVisible(page, panel.getByRole("button", { name: "收起" }).first());
          await page.locator(".pg-panel").waitFor({ state: "hidden", timeout: 5_000 }).catch(() => undefined);
        }
      };
      const make = async (slug, name) => {
        await tuck();
        await go(page, "应用", narrow);
        await clickVisible(page, page.locator(`[data-testid="template-${slug}"]`));
        await page.locator("[data-testid=template-name]").fill(name);
        // No sample-data choice: the first of a kind comes with it, and says so.
        if (await page.locator(".app-modal input[type=checkbox]").count()) throw new Error("新建应用的弹框不该再让人选要不要示例数据");
        await page.locator("[data-testid=template-sample-note]").waitFor({ timeout: 5_000 });
        await clickVisible(page, page.getByRole("button", { name: "新建", exact: true }));
        const frame = page.locator(`.pg-frame[aria-label="${name}"]`);
        await frame.waitFor({ timeout: 15_000 });
        return page.frameLocator(`.pg-frame[aria-label="${name}"]`);
      };
      // 表格: a grid (canvas) with the sample rows.
      const sheet = await make("myco/table", `本周（${mark}）`);
      await sheet.locator("[data-testid=grid] canvas").first().waitFor({ timeout: 15_000 });
      await sheet.locator(".toolbar-count", { hasText: "共 3 行" }).waitFor({ state: "attached", timeout: 10_000 });
      await settle(page, 300);
      await shot(page, size, scheme, "template-grid");
      // 多维表格: its records, as a board and a calendar.
      const base = await make("myco/base", `招聘（${mark}）`);
      await base.locator("[data-testid=grid] canvas").first().waitFor({ timeout: 15_000 });
      await base.locator(".toolbar-count", { hasText: "共 4 条" }).waitFor({ state: "attached", timeout: 10_000 });
      await base.locator(".tab", { hasText: "看板" }).dispatchEvent("click");
      await base.locator(".col-head", { hasText: "面试中" }).waitFor({ timeout: 5_000 });
      if ((await base.locator(".card").count()) !== 4) throw new Error("看板上应有 4 张卡片");
      await settle(page, 300);
      await shot(page, size, scheme, "template-board");
      await base.locator(".card", { hasText: "李想" }).dispatchEvent("click");
      await base.locator(".drawer .drawer-title").waitFor({ timeout: 5_000 });
      await base.locator(".drawer").getByRole("button", { name: "关闭" }).dispatchEvent("click");
      await base.locator(".tab", { hasText: "日历" }).dispatchEvent("click");
      await base.locator(".cal").waitFor({ timeout: 5_000 });
      await base.locator(".tab", { hasText: "表格" }).dispatchEvent("click");
      // 幻灯片: the sample deck, laid out; a point added in place.
      const deck = await make("myco/slides", `发布会（${mark}）`);
      await deck.locator(".stage .sl").waitFor({ timeout: 15_000 });
      if ((await deck.locator(".thumb").count()) !== 8) throw new Error("幻灯片应带着 8 页示例");
      await deck.locator(".thumb-face").nth(3).dispatchEvent("click");
      await deck.locator(".stage .sl.is-two .chart").waitFor({ timeout: 5_000 });
      await settle(page, 300);
      await shot(page, size, scheme, "template-slides");
      // 文档: typed with shortcuts, each block saved.
      const doc = await make("myco/doc", `计划（${mark}）`);
      await doc.locator(".bn-editor .bn-inline-content").first().waitFor({ timeout: 15_000 });
      const last = doc.locator(".bn-editor .bn-inline-content").last();
      await doc.locator(".bn-editor").focus();
      await last.evaluate((n) => { const r = document.createRange(); r.selectNodeContents(n); r.collapse(false); const sel = getSelection(); sel.removeAllRanges(); sel.addRange(r); });
      await settle(page, 200);
      await page.keyboard.press("End");
      await page.keyboard.press("Enter");
      await page.keyboard.type("## 风险");
      await page.keyboard.press("Enter");
      await page.keyboard.type("- 下载页 CDN 可能没刷新");
      await doc.locator('[data-content-type="bulletListItem"]', { hasText: "下载页 CDN" }).waitFor({ timeout: 5_000 });
      await doc.locator('[data-content-type="heading"]', { hasText: "风险" }).waitFor({ timeout: 5_000 });
      await settle(page, 1200);
      await shot(page, size, scheme, "template-doc");
      // Remote Desktop stays in Apps. Installation and sharing need the
      // trusted App's permission; the embedded page cannot grant it itself.
      let remoteInstalled = false, remoteSharing = false, installs = 0;
      const remoteRoute = "**/app/hubs/hub_studio/remote";
      let stopped;
      const stopSeen = new Promise((resolve) => { stopped = resolve; });
      await page.route(remoteRoute, async route => {
        const body = route.request().postDataJSON();
        if (body.action === "devices") return route.continue();
        if (body.action === "install") { installs++; remoteInstalled = true; }
        if (body.action === "enable") remoteSharing = true;
        if (body.action === "close") { remoteSharing = false; stopped(); }
        if (body.action === "status" || body.action === "install" || body.action === "enable") {
          return route.fulfill({json:{protocol:1,version:"0.1.0",installed:remoteInstalled,supported:true,running:remoteSharing,...(remoteSharing?{pairing_code:"a1b2c3d4"}:{})}});
        }
        return route.fulfill({json:true});
      });
      const remote = await make("myco/remote-desktop", `远程（${mark}）`);
      await remote.locator(".rd-device").first().waitFor({timeout:15000});
      // Chromium/Playwright disagree on cross-frame coordinates under CSS
      // zoom. Convert the child viewport position to App viewport pixels so
      // these remain real mouse clicks, including at the App's default 108%.
      const remoteFrame = page.locator(`.pg-frame[aria-label="远程（${mark}）"]`);
      const clickRemote = async (locator) => {
        await locator.scrollIntoViewIfNeeded();
        const point = await locator.evaluate(el => {const r=el.getBoundingClientRect();return {x:r.x+r.width/2,y:r.y+r.height/2};});
        const frame = await remoteFrame.evaluate(el => {const r=el.getBoundingClientRect();return {x:r.x,y:r.y,width:r.width,height:r.height,cw:el.clientWidth,ch:el.clientHeight};});
        await page.mouse.click(frame.x+point.x*frame.width/frame.cw,frame.y+point.y*frame.height/frame.ch);
      };
      await clickRemote(remote.locator(".rd-tabs button").nth(1));
      await remote.locator(".rd-install-card").waitFor();
      await clickRemote(remote.locator(".rd-install-card .rd-primary"));
      const permission = page.locator(".pg-remote-ask");
      await permission.waitFor();
      if (installs !== 0) throw new Error("远控组件在用户授权前就安装了");
      await clickVisible(page, permission.getByRole("button", {name:"不允许",exact:true}));
      await remote.locator(".rd-error").waitFor();
      if (installs !== 0) throw new Error("拒绝授权后仍安装了远控组件");
      await clickRemote(remote.locator(".rd-install-card .rd-primary"));
      await permission.waitFor();
      await settle(page,200);
      await shot(page,size,scheme,"remote-desktop-permission");
      await clickVisible(page, permission.getByRole("button", {name:"允许",exact:true}));
      await remote.locator(".rd-enable-card").waitFor();
      if (installs !== 1) throw new Error("应只在授权后安装一次远控组件");
      await clickRemote(remote.locator(".rd-enable-card .rd-primary"));
      await permission.waitFor();
      await clickVisible(page, permission.getByRole("button", {name:"允许",exact:true}));
      await remote.locator(".rd-code", {hasText:"a1b2c3d4"}).waitFor();
      await shot(page,size,scheme,"remote-desktop-sharing");
      await clickVisible(page,page.locator(".pg-panel").getByRole("button",{name:/关闭/}).first());
      await Promise.race([stopSeen,new Promise((_,reject)=>setTimeout(()=>reject(new Error("关闭网页后没有结束远控共享")),5000))]);
      await page.unroute(remoteRoute);
      // The pages made are listed under the templates.
      await tuck();
      await go(page, "应用", narrow);
      await page.locator(".tp-made-row", { hasText: `计划（${mark}）` }).waitFor({ timeout: 10_000 });
      if (await page.locator(".pg-toggle").count()) {
        await clickVisible(page, page.locator(".pg-toggle"));
        await clickVisible(page, page.locator(".pg-panel").getByRole("button", { name: /关闭/ }).first());
      }
      // (back where the steps after this one start: the project)
      await go(page, "官网改版", narrow);
      await page.locator(".sp-home, .sp-group").first().waitFor({ timeout: 10_000 });
    });

    // A failed request names its id (X-Request-Id), the one the App sent:
    // the hub logs it, so the error can be found there. This one answers
    // without an id of its own, as a timeout would.
    await step("出错 · 显示请求编号", async () => {
      const routeURL = /\/app\/hubs\/[^/]+\/templates(\?|$)/;
      let sent = "";
      intentionalTemplatesFail.add(page);
      await page.route(routeURL, (route) => {
        if (route.request().method() !== "GET") return route.continue();
        sent = route.request().headers()["x-request-id"] || "";
        return route.fulfill({ status: 500, json: { error: "internal", message: "database is locked" } });
      });
      try {
        await go(page, "应用", narrow);
        const id = page.locator(".tp .app-error-id").first();
        await id.waitFor({ timeout: 10_000 });
        if (!/^[0-9a-f]{16}$/.test(sent)) throw new Error(`App 应给每个请求带上 X-Request-Id，实际「${sent}」`);
        const text = (await id.innerText()).trim();
        if (text !== `请求编号 ${sent}`) throw new Error(`出错时应显示这次请求的编号「${sent}」，实际「${text}」`);
        // (details show only where the message replaced the raw text)
        const more = page.locator(".tp .app-error-more", { hasText: "详细信息" }).first();
        if (await more.count()) {
          await clickVisible(page, more);
          const detail = await page.locator(".tp .app-error-detail").first().innerText();
          if (!detail.includes(sent) || !/用时 \d/.test(detail)) throw new Error(`详细信息里也应有请求编号和用时，实际「${detail}」`);
        }
        await shot(page, size, scheme, "error-request-id");
      } finally {
        await page.unroute(routeURL);
        intentionalTemplatesFail.delete(page);
      }
      await go(page, "官网改版", narrow);
      await page.locator(".sp-home, .sp-group").first().waitFor({ timeout: 10_000 });
    });

    await step("应用 · English metadata and legacy Hub", async () => {
      const pattern="**/app/hubs/hub_studio/templates";
      try {
        await page.goto(`${r.base}/?lang=en`, {waitUntil:"domcontentloaded"});
        await page.locator(".app-shell").waitFor();
        await go(page,"应用",narrow);
        const table=page.locator('[data-testid="template-myco/table"]');
        await table.locator('.tp-card-name',{hasText:"Table"}).waitFor();
        if(await page.locator('[data-testid="template-myco/poll"]').count())throw new Error("The retired Poll app must not be offered");
        await page.locator('[data-testid="template-myco/notes"] .tp-card-name',{hasText:"Notes"}).waitFor();
        await table.click();
        await page.locator('[data-testid="template-name"]').waitFor();
        if(await page.locator('[data-testid="template-name"]').inputValue()!=="Table")throw new Error("New app name must follow the App language");
        await clickVisible(page,page.getByRole("button",{name:"Cancel",exact:true}));
        await shot(page,size,scheme,"apps-english");
        await page.route(pattern,async route=>{const response=await route.fetch();const data=await response.json();for(const t of data.templates||[])delete t.locales;data.templates.push({...data.templates[0],id:"tp_retired_poll",slug:"myco/poll",name:"投票"});await route.fulfill({response,json:data});});
        await page.reload({waitUntil:"domcontentloaded"});await page.locator(".app-shell").waitFor();await go(page,"应用",narrow);
        await page.locator('[data-testid="template-myco/notes"] .tp-card-name',{hasText:"Notes"}).waitFor();
        if(await page.locator('[data-testid="template-myco/poll"]').count())throw new Error("Legacy Hub returned a retired Poll app");
      } finally {
        await page.unroute(pattern);
        await page.goto(`${r.base}/?lang=zh`,{waitUntil:"domcontentloaded"});await page.locator(".app-shell").waitFor();
      }
    });

    // The notch's island (the Mac app's own window, /?island=1): how many
    // are at work, never "0". A workspace that cannot be read keeps who was
    // at work there; someone who stops before the window is ready leaves
    // it folded away (a slow network made it stay out showing 0).
    if (!narrow) await step("灵动岛 · 不显示 0", async () => {
      const ip = await page.context().newPage();
      try {
        const real = await (await fetch(`http://${HOST}:${mockPort()}/app/overview`)).json();
        let mode = "working";
        const overview = () => {
          const ov = JSON.parse(JSON.stringify(real));
          for (const h of ov.hubs) {
            if (h.id !== "hub_studio") continue;
            if (mode === "down") { h.ok = false; delete h.overview; continue; }
            for (const st of h.overview?.agents || []) {
              // Its shell nodes run commands too: they are not counted.
              const shell = st.agent.kind === "shell" || ["shell", "exec"].includes(st.agent.binding?.harness);
              const on = mode === "working" && (st.agent.name === "review-cloud" || shell);
              st.state = on ? "working" : "idle";
              st.in_progress = on ? 1 : 0;
              st.stale = 0;
              st.stale_tasks = [];
            }
          }
          for (const h of ov.hubs) if (h.id !== "hub_studio" && h.overview) for (const st of h.overview.agents || []) st.state = "idle";
          return ov;
        };
        await ip.route("**/app/overview", (route) => route.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify(overview()) }));
        let frameDelay = 0;
        await ip.route("**/app/island/frame", async (route) => {
          if (frameDelay) await new Promise((ok) => setTimeout(ok, frameDelay));
          await route.fulfill({ status: 200, contentType: "application/json", body: "{}" });
        });
        await ip.setViewportSize({ width: 520, height: 320 });
        await ip.goto(`${r.base}/?island=1&nw=200&nh=32&lang=zh`, { waitUntil: "domcontentloaded" });
        // (every number the island ever draws, recorded)
        await ip.evaluate(() => {
          window.__islandNumbers = [];
          const note = () => { const b = document.querySelector(".isl.is-shown .isl-wing.is-right"); if (b) window.__islandNumbers.push((b.textContent || "").trim()); };
          new MutationObserver(note).observe(document.body, { subtree: true, childList: true, characterData: true, attributes: true });
        });
        const right = ip.locator(".isl.is-shown .isl-wing.is-right b");
        await right.filter({ hasText: /^1$/ }).waitFor({ timeout: 15_000 });
        // The workspace cannot be read for a while: still 1, not gone.
        mode = "down";
        await ip.waitForTimeout(6_000);
        if ((await right.innerText().catch(() => "")) !== "1") throw new Error("工作区暂时连不上时，灵动岛应保持原来的人数");
        // Nobody at work: it folds away.
        mode = "idle";
        await ip.locator(".isl.is-shown").waitFor({ state: "detached", timeout: 10_000 });
        // Someone starts and stops before the window is ready: it stays in.
        frameDelay = 3_500;
        mode = "working";
        await ip.waitForTimeout(3_000);
        mode = "idle";
        await ip.waitForTimeout(6_000);
        if (await ip.locator(".isl.is-shown").count()) throw new Error("开始又马上停下时，灵动岛不该停在外面");
        const seen = await ip.evaluate(() => window.__islandNumbers);
        if (seen.some((t) => t === "0" || /^0\D/.test(t))) throw new Error(`灵动岛不该显示 0：${JSON.stringify([...new Set(seen)])}`);
      } finally {
        await ip.close();
      }
    });

    // A name picked in the notch's island (the Mac app): a chat already on
    // screen stays as it is (its pane is pointed out); a member of the
    // project you look at opens beside the coordinator; from elsewhere
    // (Settings), the app goes to it.
    if (!narrow) await step("灵动岛 · 打开成员", async () => {
      const pick = (agent, project) => page.evaluate(async ({ agent, project }) => {
        const ov = await (await fetch("/app/overview")).json();
        const hub = ov.hubs.find((h) => (h.overview?.agents || []).some((a) => a.agent.name === agent));
        window.dispatchEvent(new CustomEvent("myco-open-member", { detail: { hubId: hub.id, agent, project } }));
      }, { agent, project });
      await page.locator(".sp-home").waitFor({ timeout: 10_000 });
      // (pointed out for a moment: a busy machine may not look in time, so
      // whether it happened at all is recorded)
      const watchCalled = (sel) => page.evaluate((sel) => {
        window.__called = false;
        const mo = new MutationObserver(() => { if (document.querySelector(sel)) { window.__called = true; mo.disconnect(); } });
        mo.observe(document.body, { subtree: true, attributes: true, attributeFilter: ["class"] });
      }, sel);
      const wasCalled = () => page.waitForFunction(() => window.__called === true, null, { timeout: 5_000 });
      // The coordinator, on screen: nothing moves, its pane is pointed out.
      await watchCalled(".sp-home.is-called");
      await pick("pm-codex", "website");
      await wasCalled();
      if (await page.locator(".sp-pane-right").count()) throw new Error("协调者已经在屏幕上，不该再打开别的栏");
      // A member of this project: beside the coordinator.
      await pick("docs-claude", "website");
      const right = page.locator(".sp-pane-right");
      await right.locator(".conv-head h2", { hasText: "docs-claude" }).waitFor({ timeout: 10_000 });
      if (!(await page.locator(".sp-pane-left .sp-home").isVisible())) throw new Error("打开成员时，协调者应还在左边");
      // Again, while it shows: it stays, pointed out.
      await watchCalled(".sp-pane-right.is-called");
      await pick("docs-claude", "website");
      await wasCalled();
      // From Settings: the app goes to it.
      await go(page, "设置", narrow);
      await pick("docs-claude", "website");
      await page.locator(".sp-pane-right .conv-head h2", { hasText: "docs-claude" }).waitFor({ timeout: 10_000 });
      await clickVisible(page, page.locator(".sp-pane-right").getByRole("button", { name: "关掉这一栏" }));
      await page.locator(".sp-home").waitFor({ timeout: 10_000 });
    });

    // The members column folds to a strip of faces, and stays so.
    // Where another session took the coordinator over, its chat has a quiet
    // line saying so; its menu in the members column offers it again.
    await step("项目 · 换过会话的地方有一条线", async () => {
      await go(page, "官网改版", narrow);
      await page.locator(".sp-home .conv-detail").waitFor({ timeout: 20_000 });
      const line = page.locator(".sp-home [data-testid=handover-divider]").first();
      await line.waitFor({ state: "attached", timeout: 10_000 });
      const said = compactText(await line.innerText());
      if (!said.includes("换成 Studio Mac · Codex 接着做") || !said.includes("你换的")) throw new Error(`分隔线的字不对：「${said}」`);
      const sc = page.locator(".sp-home .conv-scroll").first();
      const box = await sc.boundingBox();
      await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2);
      for (let i = 0; i < 12; i++) { await page.mouse.wheel(0, -600); await page.waitForTimeout(50); }
      await settle(page, 300);
      await shot(page, size, scheme, "handover-divider");
      if (!narrow) {
        await page.locator(".sp-side .sp-member:visible", { hasText: "PM (Codex)" }).first().click({ button: "right" });
        await page.getByRole("menuitem", { name: "换一个来接着做" }).waitFor({ timeout: 5_000 });
        await page.keyboard.press("Escape");
      }
    });

    if (!narrow) await step("项目 · 成员栏收起", async () => {
      await page.getByRole("button", { name: "收起会话栏" }).click();
      await page.locator(".sp-side.is-folded").waitFor({ timeout: 5_000 });
      const faces = await page.locator(".sp-side.is-folded .sp-face:not(.is-add)").count();
      if (faces < 2) throw new Error(`收起后应只留头像，实际 ${faces} 个`);
      if (await page.locator(".sp-side.is-folded .sp-member").count()) throw new Error("收起后不该再有名字和状态");
      await shot(page, size, scheme, "project-members-folded");
      await page.reload({ waitUntil: "domcontentloaded" });
      await page.locator(".sp-side.is-folded").waitFor({ timeout: 20_000 });
      await page.getByRole("button", { name: "展开会话栏" }).click();
      await page.locator(".sp-side:not(.is-folded) .sp-member").first().waitFor({ timeout: 5_000 });
    });

    // A card opens that member's work beside the coordinator: what the
    // coordinator asked (named) and its answers, with yours, at that task.
    await step("项目 · 派出的活", async () => {
      const text = "升级注意事项";
      await clickVisible(page, page.locator(".sp-home .handoff", { hasText: text }));
      const right = page.locator(".sp-pane-right");
      // Their whole exchange, to read: the task, its answer, the notes.
      await right.locator(".conv-msg", { hasText: text }).first().waitFor({ timeout: 20_000 });
      await right.locator(".conv-msg", { hasText: "等你补完" }).first().waitFor({ timeout: 10_000 });
      await page.waitForFunction((t) => {
        const box = document.querySelector(".sp-pane-right .conv-scroll")?.getBoundingClientRect();
        const el = [...document.querySelectorAll(".sp-pane-right .conv-msg")].find((m) => (m.textContent || "").includes(t));
        if (!el || !box) return false;
        const r = el.getBoundingClientRect();
        return r.bottom > box.top && r.top < box.bottom;
      }, text, { timeout: 10_000 });
      const head = compactText(await right.locator(".conv-head h2").innerText());
      if (!/docs-claude/.test(head) || !/PM/.test(head)) throw new Error(`派活卡片应打开它们俩的往来，实际是「${head}」`);
      // What docs-claude reported on the way, folded above its answer:
      // opened, it is rendered Markdown (a checklist, code, bold), not its source.
      await clickVisible(page, right.locator(".conv-steps-toggle", { hasText: "1 条进展" }).first());
      const steps = right.locator(".conv-steps-list .trace-report").first();
      await steps.waitFor({ timeout: 5_000 });
      const stepText = await steps.locator(".trace-report-text").innerText();
      if (/- \[|\*\*|`/.test(stepText) || (await steps.locator(".md-check").count()) !== 2 || !(await steps.locator("strong").count()) || !(await steps.locator("code").count()))
        throw new Error(`旁观两个成员时，折起的进展应渲染 Markdown，实际是「${stepText}」`);
      await shot(page, size, scheme, "project-member-work-progress");
      await clickVisible(page, right.locator(".conv-steps-toggle", { hasText: "1 条进展" }).first());
      // Wide enough, the coordinator stays on the left.
      if (!narrow && !(await page.locator(".sp-pane-left .sp-home").isVisible())) throw new Error("打开成员时，和协调者的对话应该还在左边");
      // Side by side, the two headers are one height: their lines meet.
      if (!narrow) {
        const hs = await page.evaluate(() => [".sp-pane-left .sp-head", ".sp-pane-right .conv-head"].map((q) => {
          const r = document.querySelector(q)?.getBoundingClientRect();
          return r ? Math.round(r.bottom) : -1;
        }));
        if (hs.includes(-1) || Math.abs(hs[0] - hs[1]) > 1) throw new Error(`左右两栏的标题栏应一样高，底边在 ${hs.join(" / ")}`);
      }
      // Its head's buttons (find, full width, close) are one group: even
      // gaps, one icon size.
      const btns = await right.locator(".conv-head button:visible").evaluateAll((els) => els
        .filter((b) => b.closest(".conv-head-actions"))
        .map((b) => ({ l: b.getBoundingClientRect().left, r: b.getBoundingClientRect().right, icon: Math.round(b.querySelector("svg")?.getBoundingClientRect().width || 0) })));
      if (btns.length >= 2) {
        const gaps = btns.slice(1).map((b, i) => Math.round(b.l - btns[i].r));
        if (Math.max(...gaps) - Math.min(...gaps) > 1) throw new Error(`右栏标题栏的按钮间距应一样，实际 ${gaps.join(" / ")}px`);
        if (new Set(btns.map((b) => b.icon)).size > 1) throw new Error(`右栏标题栏的图标应一样大，实际 ${btns.map((b) => b.icon).join(" / ")}px`);
      }
      await settle(page, 300);
      await shot(page, size, scheme, "project-member-work");
      const hb = await right.locator(".conv-head").boundingBox();
      if (hb) await page.screenshot({ path: path.join(OUT, `${size.width}x${size.height}-${scheme}-project-member-head.png`), clip: { x: hb.x + hb.width - 220, y: hb.y, width: 220, height: hb.height } });
      await clickVisible(page, right.getByRole("button", { name: "关掉这一栏" }));
      await page.locator(".sp-pane-right").waitFor({ state: "detached", timeout: 10_000 });
      await page.locator(".sp-home").waitFor({ timeout: 10_000 });
    });

    // A card in the main chat opens two members' exchange in the right
    // pane in place of what was there (a member's chat): a back button
    // there brings that back.
    if (!narrow) await step("项目 · 换掉右栏后能返回", async () => {
      await clickVisible(page, page.locator(".sp-side .sp-member", { hasText: "docs-claude" }));
      const right = page.locator(".sp-pane-right");
      await right.locator(".conv-detail").waitFor({ timeout: 10_000 });
      const before = compactText(await right.locator(".conv-head h2").innerText());
      await clickVisible(page, page.locator(".sp-home .handoff", { hasText: "升级注意事项" }));
      await page.waitForFunction((b) => {
        const h = document.querySelector(".sp-pane-right .conv-head h2");
        return !!h && h.textContent.replace(/\s+/g, "") !== b.replace(/\s+/g, "");
      }, before, { timeout: 10_000 });
      // Their exchange only, to read: the member view it took the place of
      // (all its work with the others, as cards) does not come along.
      await right.locator(".conv-msg", { hasText: "升级注意事项" }).first().waitFor({ timeout: 10_000 });
      await right.locator(".conv-observe").waitFor({ timeout: 5_000 });
      await settle(page, 600);
      const mixed = await right.locator(".handoff").allInnerTexts();
      if (mixed.length) throw new Error(`两个 agent 之间的对话里混进了别的往来：${mixed.map(compactText).join(" | ")}`);
      const back = right.locator(".conv-head").getByRole("button", { name: /^返回/ });
      await back.waitFor({ timeout: 5_000 });
      await back.click();
      await page.waitForFunction((b) => (document.querySelector(".sp-pane-right .conv-head h2")?.textContent || "").replace(/\s+/g, "") === b.replace(/\s+/g, ""), before, { timeout: 10_000 });
      await clickVisible(page, right.getByRole("button", { name: "关掉这一栏" }));
      await page.locator(".sp-pane-right").waitFor({ state: "detached", timeout: 10_000 });
    });

    // In a member's chat, what it and the others said to each other is a
    // card each, not bubbles in your conversation; a card opens theirs.
    if (!narrow) await step("项目 · 成员之间的往来", async () => {
      await clickVisible(page, page.locator(".sp-side .sp-member", { hasText: "docs-claude" }).first());
      const right = page.locator(".sp-pane-right");
      const note = right.locator(".handoff.is-out", { hasText: "先别让 release 装" });
      await note.waitFor({ timeout: 20_000 });
      const line = compactText(await note.innerText());
      if (!line.startsWith("发给")) throw new Error(`它发给别人的应写「发给 X」，实际是「${line}」`);
      // A note has no work state: it says whether it got there and was
      // answered, not a bare 备注.
      const pill = compactText(await note.locator(".handoff-state").innerText());
      if (!/^(排队中|已送达|已回复)$/.test(pill)) throw new Error(`发给别人的备注应写「已送达」「已回复」或「排队中」，实际是「${pill}」`);
      await right.locator(".handoff.is-in", { hasText: "升级注意事项" }).waitFor({ timeout: 10_000 });
      if (await right.locator(".conv-msg", { hasText: "先别让 release 装" }).count()) throw new Error("成员之间的往来不该画成你对话里的气泡");
      if (await right.locator(".conv-msg", { hasText: "升级注意事项" }).count()) throw new Error("别人派给它的活不该画成你对话里的气泡");
      await settle(page, 300);
      await shot(page, size, scheme, "project-member-handoffs");
      await clickVisible(page, note);
      await right.locator(".conv-head h2", { hasText: "PM" }).waitFor({ timeout: 10_000 });
      // Their exchange, read-only: the last message's time (shown with the
      // pointer on it) keeps clear of the note at the foot.
      const lastMine = right.locator(".conv-timeline > .conv-msg.is-me:last-child");
      if (await lastMine.count()) {
        await lastMine.locator(".conv-bubble").first().hover();
        await settle(page, 250);
        const foot = await right.evaluate((el) => {
          const meta = el.querySelector(".conv-timeline > .conv-msg.is-me:last-child .conv-msg-meta");
          const below = el.querySelector(".conv-observe");
          return meta && below ? Math.round(below.getBoundingClientRect().top - meta.getBoundingClientRect().bottom) : null;
        });
        if (foot !== null && foot < 8) throw new Error(`最后一条消息的时间行离下面太近：${foot}px`);
        await shot(page, size, scheme, "project-exchange-foot");
        await page.mouse.move(0, 0);
      }
      await clickVisible(page, right.getByRole("button", { name: "关掉这一栏" }));
      await page.locator(".sp-home").waitFor({ timeout: 10_000 });
    });

    // Everything between the members, to look back at: no box to write in.
    await step("项目 · 全部动态", async () => {
      await clickVisible(page, page.locator(".sp-head").getByRole("button", { name: "全部动态" }));
      await page.locator(".sp-group .sp-card").first().waitFor({ timeout: 20_000 });
      if (await page.locator(".sp-group .sp-compose").count()) throw new Error("全部动态是记录，不该有输入框");
      await settle(page);
      await shot(page, size, scheme, "project-activity");
      // As a group chat: a line per task and per answer, "@" whom it was
      // for, in time; a click opens the thread. The choice is kept.
      await page.locator(".sp-head").getByRole("tab", { name: "群聊" }).click();
      const chat = page.locator("[data-testid=activity-chat]");
      await chat.waitFor({ timeout: 5_000 });
      const lines = chat.locator(".sp-gchat-line");
      if ((await lines.count()) < 2) throw new Error("群聊视图应有好几行");
      if (!(await chat.locator(".sp-gchat-at").first().innerText()).startsWith("@")) throw new Error("每一行应写明 @ 谁");
      if (!(await chat.locator(".sp-gchat-quote").count())) throw new Error("回复应引用它答的那一条");
      const times = await lines.evaluateAll((els) => els.map((e) => e.querySelector(".sp-gchat-when")?.textContent || ""));
      if (!times.every(Boolean)) throw new Error("每一行应有时间");
      await settle(page);
      await shot(page, size, scheme, "project-activity-chat");
      await page.locator(".sp-head").getByRole("tab", { name: "卡片" }).click();
      await page.locator(".sp-group .sp-card").first().waitFor({ timeout: 5_000 });
      await clickVisible(page, page.locator(".sp-head button[aria-label='返回']"));
      await page.locator(".sp-home").waitFor({ timeout: 10_000 });
    });

    // A restart on a slow network: what was there last time shows at once
    // from the App's own saved cache (the sidebar's projects and chats, the
    // project's chat), and is refreshed when the workspace answers.
    await step("启动 · 先显示上次的数据", async () => {
      await page.waitForTimeout(2000); // (the cache is saved a moment after a change)
      await page.evaluate(() => window.dispatchEvent(new Event("pagehide")));
      await page.waitForTimeout(500);
      const slow = async (route) => {
        const u = route.request().url();
        // (what goes to a workspace: its overview, anything of one hub;
        // the App's own list of workspaces is on this computer)
        if (/\/app\/(overview\b|hubs\/[^/?]+\/)/.test(u)) await new Promise((ok) => setTimeout(ok, 8000));
        await route.continue().catch(() => {});
      };
      await page.route("**/app/**", slow);
      try {
        const t0 = Date.now();
        await page.reload({ waitUntil: "domcontentloaded" });
        if (narrow) await sidebar(page, true);
        await page.locator(".app-sidebar").getByText("官网改版", { exact: true }).first().waitFor({ timeout: 4_000 });
        await page.locator(".app-sidebar").getByText("PM (Codex)", { exact: true }).first().waitFor({ timeout: 2_000 });
        const ms = Date.now() - t0;
        if (ms > 5_000) throw new Error(`重启后应先显示上次的项目和会话，实际等了 ${ms} 毫秒`);
        await settle(page, 200);
        await shot(page, size, scheme, "start-from-cache");
      } finally {
        await page.unroute("**/app/**", slow);
      }
      if (narrow) await sidebar(page, false);
    });

    await step("非项目会话 · 切换不等待列表", async () => {
      const preview=await browser.newContext({viewport:size,colorScheme:scheme,locale:"zh-CN"});
      let release;const gate=new Promise(resolve=>{release=resolve;});let pairs=0,released=false;let check;
      const failures=[];
      try {
        await preview.addInitScript(({scheme})=>{
          localStorage.setItem("myco-lang","zh");localStorage.setItem("myco-theme",scheme);
          const fetch=window.fetch.bind(window);window.fetch=(input,init)=>String(input).includes("app/notices/focus")?Promise.resolve(new Response(null,{status:204})):fetch(input,init);
        },{scheme});
        check=await preview.newPage();check.on("pageerror",e=>failures.push(e.name));
        await check.route(/\/app\/cache(?:[/?]|$)/,route=>route.fulfill({json:{enabled:false,entries:[]}}));
        await check.route(/\/app\/hubs\/[^/]+\/projects$/,route=>route.fulfill({json:{projects:[]}}));
        await check.route(/\/app\/hubs\/[^/]+\/recent(?:\?|$)/,async route=>{
          const url=new URL(route.request().url());
          if(url.searchParams.get("group")==="pair"&&url.searchParams.get("side")==="me"){
            pairs++;await gate;await route.fulfill({json:{items:[{kind:"pair",node:"pm-codex",other:"@console:old-device"}],more:false}});
          }else await route.fulfill({json:{items:[],more:false}});
        });
        await check.route(/\/app\/hubs\/[^/]+\/exchanges(?:\?|$)/,route=>{
          const url=new URL(route.request().url()),agent=url.searchParams.get("a"),peer=url.searchParams.get("b"),at=new Date().toISOString();
          return route.fulfill({json:{messages:[{id:`timing-${agent}`,thread_id:`timing-${agent}`,from:agent,to:peer,type:"reply",status:"done",body:agent==="pm-codex"?"首个会话已显示":"第二个会话已显示",created_at:at,updated_at:at}],more:false}});
        });
        await check.goto(`${r.base}/?lang=zh`);await check.locator(".app-shell").waitFor();await check.locator(".sp-home, .sp-group, .sp-first").first().waitFor();await go(check,"聊天",narrow);await check.locator(".sp-group").waitFor();
        const pick=async name=>narrow?clickVisible(check,check.locator(`.sp-strip-face[title="${name}"]`)):clickVisible(check,check.locator(".sp-side .sp-member:visible",{hasText:name}));
        const started=Date.now();await pick("PM (Codex)");
        await check.locator(".conv-detail").getByText("首个会话已显示",{exact:true}).waitFor({timeout:5000});
        if(released)throw Error("会话首屏必须在身份列表仍被挂起时出现");
        log(`    loose chat visible before pair lookup completes: ${Date.now()-started} ms`);
        if(narrow)await clickVisible(check,check.locator('.conv-head button[aria-label="返回"]'));
        await pick("Release (Claude 云端)");await check.locator(".conv-detail").getByText("第二个会话已显示",{exact:true}).waitFor({timeout:5000});
        const before=pairs;released=true;release();
        await check.waitForFunction(()=>performance.getEntriesByName("myco.conversation-switch").some(e=>e.detail?.stage==="peer_ready"));
        await check.evaluate(()=>new Promise(resolve=>requestAnimationFrame(()=>requestAnimationFrame(resolve))));
        if(pairs!==before)throw Error("重复身份查询不应在同一切换中串行排队");
        await check.locator(".conv-detail").getByText("第二个会话已显示",{exact:true}).waitFor();
        if(await check.locator(".conv-detail").getByText("首个会话已显示",{exact:true}).count())throw Error("旧会话的迟到响应覆盖了新选择");
        await check.waitForFunction(()=>performance.getEntriesByName("myco.conversation-switch").some(e=>e.detail?.stage==="paint_opportunity"));
        if(failures.length)throw Error(`切换脚本错误：${failures.join(",")}`);
        await shot(check,size,scheme,"loose-chat-switch");
      }catch(e){ if(check){await check.screenshot({path:path.join(OUT,`failed-loose-${size.width}-${scheme}.png`)});}throw e;}finally{release();await preview.close();}
    });

    // ⌘K finds a message far back in a long chat (the hub says which one
    // matched) and opens the chat there: older pages load, 200 at a time,
    // until it is shown, marked, with the words in the chat's search; there,
    // 再往前找 goes on back until it finds another.
    await step("全局搜索 · 很早以前的消息", async () => {
      const preview=await browser.newContext({viewport:size,colorScheme:scheme,locale:"zh-CN"});
      let check;const failures=[];const limits=[];
      const me="@console:alice-mac",agent="pm-codex",t0=Date.now()-700*60_000;
      // 600 notes, oldest first: the words twice, long ago (300 back, and
      // nearly at the start).
      const history=Array.from({length:600},(_,i)=>({id:`far-${i}`,thread_id:`far-th-${i}`,from:i%2?agent:me,to:i%2?me:agent,type:"note",status:"done",
        body:i===3?"很早以前的第一句：榴莲酥":i===300?"很早以前说过：榴莲酥要趁热":`第 ${i} 条`,created_at:new Date(t0+i*60_000).toISOString(),updated_at:new Date(t0+i*60_000).toISOString()}));
      try {
        await preview.addInitScript(({scheme})=>{
          localStorage.setItem("myco-lang","zh");localStorage.setItem("myco-theme",scheme);
          const fetch=window.fetch.bind(window);window.fetch=(input,init)=>String(input).includes("app/notices/focus")?Promise.resolve(new Response(null,{status:204})):fetch(input,init);
        },{scheme});
        check=await preview.newPage();check.on("pageerror",e=>failures.push(e.message));
        await check.route(/\/app\/cache(?:[/?]|$)/,route=>route.fulfill({json:{enabled:false,entries:[]}}));
        await check.route(/\/app\/hubs\/[^/]+\/recent(?:\?|$)/,async route=>{
          const url=new URL(route.request().url());
          if(!(url.searchParams.get("q")||"").includes("榴莲")){await route.continue();return;}
          const last=history[history.length-1];
          await route.fulfill({json:{items:[{kind:"pair",thread_id:last.thread_id,other:me,node:agent,participants:[me,agent],updated_at:last.updated_at,
            messages:history.length,first:history[0],last,match:history[300]}],more:false}});
        });
        await check.route(/\/app\/hubs\/[^/]+\/exchanges(?:\?|$)/,route=>{
          const url=new URL(route.request().url()),pair=[url.searchParams.get("a"),url.searchParams.get("b")];
          if(!pair.includes(agent)||!pair.includes(me))return route.continue();
          if(url.searchParams.get("updated_since"))return route.fulfill({json:{messages:[],more:false,since:Number(url.searchParams.get("updated_since"))}});
          const before=Number(url.searchParams.get("before")||0),limit=Number(url.searchParams.get("limit")||50);
          if(before)limits.push(limit);
          const page=history.filter(m=>!before||new Date(m.created_at).getTime()<before).reverse();
          return route.fulfill({json:{messages:page.slice(0,limit),more:page.length>limit}});
        });
        await check.goto(`${r.base}/?lang=zh`);await check.locator(".app-shell").waitFor();await check.locator(".sp-home, .sp-group, .sp-first").first().waitFor();
        await check.keyboard.press("Control+k");
        const cp=check.locator(".cp");await cp.waitFor({timeout:5_000});
        await cp.locator("input").fill("榴莲酥");
        const hit=cp.locator(".cp-item",{hasText:"榴莲酥要趁热"}).first();
        await hit.waitFor({timeout:8_000});
        await hit.click();
        // Shown and lit up where it is, 300 messages back (50, then 200s).
        await check.locator(".conv-detail .conv-msg.is-flash",{hasText:"榴莲酥要趁热"}).first().waitFor({timeout:15_000});
        if(!limits.length||limits.some(n=>n!==200))throw Error(`找旧消息应一次加载 200 条，实际 ${limits.join("、")||"没有往前加载"}`);
        const bar=check.locator(".conv-detail .conv-search");
        if((await bar.locator("input").inputValue())!=="榴莲酥")throw Error("从搜索打开的对话应标出搜的词");
        await bar.locator(".conv-search-count",{hasText:"1/1"}).waitFor({timeout:5_000});
        if(await check.locator(".app-error-text, [role=alert]",{hasText:"没找到这条消息"}).count())throw Error("找到了就不该说没找到");
        await settle(check,300);
        await shot(check,size,scheme,"search-far-back");
        // The first time it was said is further back than what is loaded:
        // one click on 再往前找 goes back until it turns up.
        const asked=limits.length;
        await bar.getByRole("button",{name:"再往前找"}).click();
        await check.locator(".conv-detail .conv-msg.is-flash",{hasText:"第一句"}).first().waitFor({timeout:15_000});
        await bar.locator(".conv-search-count",{hasText:"1/2"}).waitFor({timeout:5_000});
        if(limits.slice(asked).some(n=>n!==200))throw Error(`再往前找应一次加载 200 条，实际 ${limits.slice(asked).join("、")}`);
        if(failures.length)throw Error(`页面脚本错误：${failures.join(",")}`);
      }catch(e){ if(check){await check.screenshot({path:path.join(OUT,`failed-far-search-${size.width}-${scheme}.png`)});}throw e;}finally{await preview.close();}
    });

    // A member opens on the right; either pane can take the whole width.
    await step("项目 · 单聊", async () => {
      if (narrow) await clickVisible(page, page.locator(".sp-strip-face:not(.is-add)").nth(1));
      else await clickVisible(page, page.locator(".sp-side .sp-member").nth(1));
      const right = page.locator(".sp-pane-right");
      await right.locator(".conv-head-faces .pa").first().waitFor({ timeout: 20_000 });
      await settle(page, 300);
      await shot(page, size, scheme, "project-chat");
      if (!narrow) {
        const mainPane = page.locator('.pg-pane[data-pane="main"]');
        await clickVisible(page, right.getByRole("button", { name: "只看这一栏" }));
        await page.locator('.pg-pane[data-pane="main"].is-hidden').waitFor({ state: "attached", timeout: 5_000 });
        await settle(page, 200);
        await shot(page, size, scheme, "project-chat-full");
        // Full width stays while you switch: the coordinator takes it too.
        await clickVisible(page, page.locator(".sp-side .sp-member").first());
        await page.locator(".pg-pane.sp-pane-right.is-hidden").waitFor({ state: "attached", timeout: 5_000 });
        await clickVisible(page, page.locator(".sp-side .sp-member").nth(1));
        await page.locator('.pg-pane[data-pane="main"].is-hidden').waitFor({ state: "attached", timeout: 5_000 });
        await clickVisible(page, right.getByRole("button", { name: "还原所有栏" }));
        await page.locator('.pg-pane[data-pane="main"]:not(.is-hidden)').waitFor({ timeout: 5_000 });
        if (await page.locator(".pg-pane.is-hidden").count()) throw new Error("还原后每一栏都该看得到");
        void mainPane;
      }
      await clickVisible(page, right.getByRole("button", { name: "关掉这一栏" }));
      await page.locator(".sp-home").waitFor({ timeout: 10_000 });
    });

    // Up to four panes: a member opened with 「在新的一栏打开」 goes beside
    // the others, then below; one dragged onto an edge of a pane opens
    // there. A window too small for them all shows them as tabs.
    await step("项目 · 多栏", async () => {
      const grid = page.locator(".pg-grid");
      const dropOn = async (from, x, y) => {
        const dt = await page.evaluateHandle(() => new DataTransfer());
        await from.dispatchEvent("dragstart", { dataTransfer: dt });
        const at = { dataTransfer: dt, clientX: x, clientY: y };
        await grid.dispatchEvent("dragenter", at);
        await grid.dispatchEvent("dragover", at);
        return async () => grid.dispatchEvent("drop", at);
      };
      if (narrow) {
        // (no members column: the faces in a row) One beside, one below.
        const room = async () => page.locator(".pg-room").boundingBox();
        let b = await room();
        await (await dropOn(page.locator(".sp-strip-face:not(.is-add)").nth(1), b.x + b.width - 10, b.y + b.height / 2))();
        await page.locator(".pg-pane").nth(1).waitFor({ state: "attached", timeout: 10_000 });
        b = await room();
        await (await dropOn(page.locator(".sp-strip-face:not(.is-add)").nth(2), b.x + b.width / 4, b.y + b.height - 10))();
        await page.locator(".pg-pane").nth(2).waitFor({ state: "attached", timeout: 10_000 });
        // Smaller than they need: tabs, one shown.
        const vp = page.viewportSize();
        await page.setViewportSize({ width: 560, height: vp.height });
        await page.locator(".pg-tab").nth(2).waitFor({ timeout: 10_000 });
        if ((await page.locator(".pg-pane:not(.is-hidden)").count()) !== 1) throw new Error("标签页时应只显示一栏");
        await settle(page, 300);
        await shot(page, size, scheme, "project-panes-tabs");
        await page.setViewportSize(vp);
        for (let i = 0; i < 2; i++) {
          const close = page.locator(".pg-pane.sp-pane-right:not(.is-hidden)").getByRole("button", { name: "关掉这一栏" }).first();
          if (await close.count()) await close.click();
          else await page.locator(".pg-tab .pg-tab-x").last().click();
          await page.waitForTimeout(200);
        }
        await page.locator(".pg-pane.sp-pane-right").first().waitFor({ state: "detached", timeout: 5_000 });
        return;
      }
      const members = page.locator(".sp-side .sp-member:not(.is-add)");
      await clickVisible(page, members.nth(1));
      await page.locator(".pg-pane.sp-pane-right").first().waitFor({ timeout: 10_000 });
      // One already on screen is not opened again: dragged in, its pane says so.
      {
        const rb = await page.locator(".pg-room").boundingBox();
        const again = await dropOn(members.nth(1), rb.x + rb.width / 4, rb.y + rb.height / 2);
        await page.locator(".pg-drop.is-open").waitFor({ timeout: 5_000 });
        await again();
        await page.waitForTimeout(300);
        if ((await page.locator(".pg-pane").count()) !== 2) throw new Error("已经开着的成员拖进来不该再开一栏");
      }
      // (the members column folds into faces once two panes share the
      // room: the next comes from the sidebar's chats)
      await menuPick(page, page.locator(".sp-nav-person", { hasText: "docs-claude" }), "在新的一栏打开");
      await page.locator(".pg-pane.sp-pane-right").nth(1).waitFor({ timeout: 10_000 });
      // A third, dragged onto the bottom edge of the coordinator's pane:
      // where it would go lights up first.
      const mb = await page.locator('.pg-pane[data-pane="main"]').boundingBox();
      const drop = await dropOn(page.locator(".sp-nav-person", { hasText: "legacy-codex" }), mb.x + mb.width / 2, mb.y + mb.height - 12);
      await page.locator(".pg-drop:not(.is-no)").waitFor({ timeout: 5_000 });
      await drop();
      await page.locator(".pg-pane").nth(3).waitFor({ state: "attached", timeout: 10_000 });
      const shown = await page.locator(".pg-pane:not(.is-hidden)").count();
      const tabs = await page.locator(".pg-tab").count();
      if (shown !== 4 && tabs !== 4) throw new Error(`应有四栏（或四个标签），实际 ${shown} 栏、${tabs} 个标签`);
      await settle(page, 400);
      await shot(page, size, scheme, "project-panes");
      // Close them all: the coordinator's pane alone again.
      for (let i = 0; i < 3; i++) {
        const close = page.locator(".pg-pane.sp-pane-right:not(.is-hidden)").getByRole("button", { name: "关掉这一栏" }).first();
        if (await close.count()) await close.click();
        else await page.locator(".pg-tab .pg-tab-x").last().click();
        await page.waitForTimeout(200);
      }
      await page.locator(".pg-pane.sp-pane-right").first().waitFor({ state: "detached", timeout: 5_000 });
    });

    // 新建会话 is a draft, no dialog (as t3code and Claude Code): its
    // computer, AI and folder under the box, picked already; the session
    // starts with the first message, named after it, and its chat opens.
    // Bringing in a session that exists is a step aside (the computer's
    // menu, the header).
    await step("新建会话 · 草稿", async () => {
      await sidebar(page, true);
      await clickVisible(page, page.locator(".sp-nav-chat-add"));
      if (narrow) await sidebar(page, false);
      const draft = page.locator("[data-testid=draft-conversation]");
      await draft.waitFor({ timeout: 5_000 });
      if (await page.locator(".app-modal").count()) throw new Error("新建会话不该先弹框");
      const input = draft.locator(".conv-compose-input");
      // (narrow: closing the sidebar moves focus to its button)
      if (!narrow && !(await input.evaluate((el) => el === document.activeElement))) throw new Error("草稿打开后光标应在输入框里");
      const machine = compactText(await draft.locator("[data-testid=draft-machine]").innerText());
      const dir = compactText(await draft.locator("[data-testid=draft-dir]").innerText());
      if (machine !== "这台电脑" || dir !== "新文件夹") throw new Error(`默认应是这台电脑、新文件夹，实际「${machine}」「${dir}」`);
      // What to ask sits in the middle of the room above the box.
      const mid = await draft.evaluate((el) => {
        const room = el.querySelector(".draft-body").getBoundingClientRect();
        const block = el.querySelector(".draft-body > .conv-empty").getBoundingClientRect();
        return { above: Math.round(block.top - room.top), below: Math.round(room.bottom - block.bottom) };
      });
      if (Math.abs(mid.above - mid.below) > 2) throw new Error(`草稿中间的内容应上下居中，上面 ${mid.above}px，下面 ${mid.below}px`);
      await settle(page, 200);
      await shot(page, size, scheme, "draft-new");
      // The computer's menu: computers, then bringing one in.
      await clickVisible(page, draft.locator("[data-testid=draft-machine]"));
      const menu = draft.locator(".run-pill-menu");
      await menu.getByRole("menuitem", { name: /导入已有会话/ }).waitFor({ timeout: 5_000 });
      await settle(page, 150);
      await shot(page, size, scheme, "draft-machine-menu");
      await page.keyboard.press("Escape");
      await draft.locator(".run-pill-scrim").click({ force: true }).catch(() => {});
      // Cloud AIs, myco's own, said in the middle (one click to join one).
      if (!(await draft.locator("[data-testid=draft-cloud]").innerText()).includes("claude.ai")) throw new Error("草稿中间应提示可以拉云端的 AI");
      // Which AI: the common ones, the rest behind 更多.
      await clickVisible(page, draft.locator("[data-testid=draft-cli]"));
      const aiMenu = draft.locator(".run-pill-menu");
      const few = await aiMenu.getByRole("menuitemradio").count();
      await clickVisible(page, aiMenu.locator("[data-testid=draft-cli-more]"));
      if ((await aiMenu.getByRole("menuitemradio").count()) <= few) throw new Error("「更多」应列出全部 AI");
      await aiMenu.getByRole("menuitemradio", { name: /^Kimi Code/ }).waitFor({ timeout: 5_000 });
      await settle(page, 150);
      await shot(page, size, scheme, "draft-ai-menu");
      await page.keyboard.press("Escape");
      await draft.locator(".run-pill-scrim").click({ force: true }).catch(() => {});
      // Codex, a message, Enter: made, named after it, its chat open.
      await clickVisible(page, draft.locator("[data-testid=draft-cli]"));
      await clickVisible(page, draft.locator(".run-pill-menu").getByRole("menuitemradio", { name: /^Codex/ }));
      if (compactText(await draft.locator("[data-testid=draft-cli]").innerText()) !== "Codex") throw new Error("选了 Codex 应显示 Codex");
      // What this computer says about it (not signed in here) sits in the
      // box's column, its edges on the box's.
      const agents = draft.locator(".draft-agents");
      await agents.waitFor({ timeout: 10_000 });
      const edges = await draft.evaluate((el) => {
        const a = el.querySelector(".draft-agents").getBoundingClientRect();
        const b = el.querySelector(".conv-compose-box").getBoundingClientRect();
        return { al: Math.round(a.left), ar: Math.round(a.right), bl: Math.round(b.left), br: Math.round(b.right) };
      });
      if (Math.abs(edges.al - edges.bl) > 1 || Math.abs(edges.ar - edges.br) > 1) throw new Error(`草稿里电脑上 AI 的提示应和输入框对齐，提示 ${edges.al}–${edges.ar}，输入框 ${edges.bl}–${edges.br}`);
      await settle(page, 150);
      await shot(page, size, scheme, "draft-agent-note");
      // Its model and effort, and its access, picked before it starts.
      await clickVisible(page, draft.getByTestId("draft-model"));
      const modelMenu = draft.locator(".run-pill-menu");
      const firstModel = modelMenu.getByRole("menuitemradio").nth(1);
      const modelPicked = compactText(await firstModel.innerText());
      await firstModel.click();
      await clickVisible(page, modelMenu.getByRole("menuitemradio", { name: "高", exact: true }));
      const modelChip = compactText(await draft.getByTestId("draft-model").innerText());
      if (!modelChip.includes(modelPicked) || !modelChip.includes("· 高")) throw new Error(`选了模型和推理强度应显示在按钮上，实际「${modelChip}」`);
      await clickVisible(page, draft.getByTestId("draft-access"));
      await settle(page, 150);
      await shot(page, size, scheme, "draft-access-menu");
      await clickVisible(page, draft.locator(".run-pill-menu").getByRole("menuitemradio", { name: /^只读/ }));
      if (!(await draft.getByTestId("draft-access").getAttribute("aria-label")).includes("只读")) throw new Error("选了只读，权限按钮应说只读");
      // A narrow box (a side pane): the choices give way, nothing runs
      // under Send or out of the box.
      for (const w of [380, 480, 600]) {
        const fit = await draft.evaluate((el, width) => {
          const old = el.style.cssText;
          el.style.width = `${width}px`; el.style.flex = "none";
          const box = el.querySelector(".conv-compose-box").getBoundingClientRect();
          const tools = el.querySelector(".conv-compose-tools").getBoundingClientRect();
          const send = el.querySelector("[data-testid=draft-send]").getBoundingClientRect();
          const chips = [...el.querySelectorAll(".conv-compose-tools .run-pill")].map((c) => c.getBoundingClientRect());
          el.style.cssText = old;
          return { under: Math.round(tools.right - send.left), out: Math.round(Math.max(...chips.map((c) => c.right)) - box.right), rows: new Set(chips.map((c) => Math.round(c.top))).size };
        }, w);
        if (fit.under > 0 || fit.out > 0 || fit.rows > 1) throw new Error(`草稿在 ${w}px 宽时，下面的选项不该挤到发送按钮下面或出框：${JSON.stringify(fit)}`);
      }
      await input.fill("检查一下首页在手机上的样式");
      await draft.locator('input[type="file"]').setInputFiles({ name: "layout.txt", mimeType: "text/plain", buffer: Buffer.from("Responsive layout fixture") });
      await draft.locator(".att-chip:not(.is-busy):not(.is-error)").getByText("layout.txt").waitFor();
      const spawnPath = "**/app/hubs/*/machines/*/spawn";
      let releaseSpawn;
      const waitForPreview = new Promise((resolve) => { releaseSpawn = resolve; });
      let spawnBody = null;
      const settingsSent = page.waitForRequest((r) => r.method() === "PUT" && /\/run-settings$/.test(new URL(r.url()).pathname), { timeout: 30_000 }).then((r) => r.postDataJSON(), () => null);
      const pauseSpawn = async (route) => {
        spawnBody = route.request().postDataJSON();
        await waitForPreview;
        await route.continue().catch(() => undefined);
      };
      await page.route(spawnPath, pauseSpawn);
      const accepted = page.waitForResponse((response) => response.request().method() === "POST" &&
        /\/app\/hubs\/[^/]+\/messages$/.test(new URL(response.url()).pathname) && response.ok()).then(() => performance.now(), () => NaN);
      const clicked = performance.now();
      try {
        await input.press("Enter");
        const optimistic = page.getByTestId("new-conversation-message");
        await optimistic.getByText("检查一下首页在手机上的样式", { exact: true }).waitFor({ timeout: 1000 });
        const visible = performance.now() - clicked;
        if (visible > 1000) throw new Error(`新会话应在一秒内出现，实际 ${Math.round(visible)} ms`);
        if (narrow) await sidebar(page, true);
        if (await page.getByTestId("new-conversation-row").count() !== 1) throw new Error("侧栏应恰好出现一条新会话");
        if (narrow) await sidebar(page, false);
        if (await optimistic.getByRole("status").innerText({ timeout: 2000 }) !== "处理中") throw new Error("应显示处理中");
        await optimistic.getByText("layout.txt", { exact: true }).waitFor({ timeout: 3000 });
        // The box stays where it is while it starts (empty, still), so
        // nothing jumps when the conversation's own box takes over.
        const box = draft.locator(".conv-compose");
        if (!(await box.isVisible()) || (await input.inputValue()) !== "" || !(await input.isDisabled())) throw new Error("开始时输入框应留在原处，清空并暂停输入");
        await shot(page, size, scheme, "draft-starting");
        releaseSpawn();
        log(`    new conversation visible ${Math.round(visible)} ms, mock accepted ${Math.round(await accepted - clicked)} ms (spawn held for screenshot)`);
      } finally {
        releaseSpawn();
        await page.unroute(spawnPath, pauseSpawn);
      }
      await draft.waitFor({ state: "detached", timeout: 30_000 });
      if (spawnBody?.model !== modelPicked && !String(spawnBody?.model || "").length) throw new Error(`开会话时应带上选的模型，实际 ${JSON.stringify(spawnBody)}`);
      if (spawnBody?.access !== "readonly") throw new Error(`开会话时应带上选的权限（只读），实际 ${spawnBody?.access}`);
      const settings = await settingsSent;
      if (settings?.effort !== "high") throw new Error(`开会话后应设好推理强度，实际 ${JSON.stringify(settings)}`);
      const head = page.locator(".conv-detail .conv-head-name").last();
      await head.waitFor({ timeout: 10_000 });
      if (!compactText(await head.innerText()).includes("检查一下首页在手机上的样式")) throw new Error(`新会话应以第一条消息起名，实际「${compactText(await head.innerText())}」`);
      await page.locator(".conv-detail", { hasText: "检查一下首页在手机上的样式" }).locator(".conv-msg").first().waitFor({ timeout: 10_000 });
      await page.locator(".conv-detail .conv-msg").getByText("layout.txt", { exact: true }).waitFor({ timeout: 5000 });
      // The next draft starts where this one did (Codex).
      await sidebar(page, true);
      await clickVisible(page, page.locator(".sp-nav-chat-add"));
      if (narrow) await sidebar(page, false);
      await draft.waitFor({ timeout: 5_000 });
      if (compactText(await draft.locator("[data-testid=draft-cli]").innerText()) !== "Codex") throw new Error("下一个草稿应记得上次选的 Codex");
      const keptText = "检查错误后能不能继续发送";
      await input.fill(keptText);
      const messagePath = "**/app/hubs/*/messages";
      let sendKey;
      let sends = 0;
      const rejectFirst = async (route) => {
        if (route.request().method() !== "POST") return route.continue();
        const request = route.request().postDataJSON();
        sends++;
        if (sends > 1) {
          if (!sendKey || request.idempotency_key !== sendKey) throw new Error("重试应复用幂等键");
          return route.continue();
        }
        sendKey = request.idempotency_key;
        intentionalDraftSendFailure.add(page);
        await route.fulfill({ status: 503, json: { error: "unavailable", message: "发送暂时失败，请重试" } });
      };
      let spawns = 0;
      const countSpawn = (request) => { if (request.url().endsWith("/spawn")) spawns++; };
      page.on("request", countSpawn);
      await page.route(messagePath, rejectFirst);
      try {
        await input.press("Enter");
        await draft.getByRole("alert").getByText(/暂时连不上/).waitFor({ timeout: 12_000 });
        if (await input.inputValue() !== keptText) throw new Error("发不出去时应保留原文");
        await shot(page, size, scheme, "draft-send-error");
        await clickVisible(page, draft.getByRole("button", { name: "重试" }));
        await draft.waitFor({ state: "detached", timeout: 30_000 });
        if (spawns !== 1 || sends !== 2) throw new Error(`重试只应重新发消息，创建 ${spawns} 次，发送 ${sends} 次`);
        await page.locator(".conv-detail .conv-msg").getByText(keptText, { exact: true }).waitFor();
      } finally {
        intentionalDraftSendFailure.delete(page);
        page.off("request", countSpawn);
        await page.unroute(messagePath, rejectFirst);
      }
      // In a project: the whole right side, the coordinator still on the
      // left; a member open there makes way, and is back when the draft
      // is left.
      await go(page, "官网改版", narrow);
      if (!narrow) {
        await clickVisible(page, page.locator(".sp-side .sp-member:visible", { hasText: "Release (Claude 云端)" }));
        await page.locator(".pg-pane.sp-pane-right .conv-detail").first().waitFor({ timeout: 10_000 });
      }
      // (with a pane open beside, the members column may fold into faces)
      await clickVisible(page, page.locator(".sp-side .sp-side-add:visible, .sp-strip-face.is-add:visible"));
      const pane = page.locator(".sp-pane-right [data-testid=draft-conversation], .pg-pane:not(.is-hidden) [data-testid=draft-conversation]").first();
      await pane.waitFor({ timeout: 5_000 });
      if (!narrow && !(await page.locator(".sp-home").first().isVisible())) throw new Error("项目里新建会话应在右边一栏，左边仍是协调者");
      const midP = await pane.evaluate((el) => {
        const room = el.querySelector(".draft-body").getBoundingClientRect();
        const block = el.querySelector(".draft-body > .conv-empty").getBoundingClientRect();
        return { above: Math.round(block.top - room.top), below: Math.round(room.bottom - block.bottom) };
      });
      if (midP.above >= 0 && midP.below >= 0 && Math.abs(midP.above - midP.below) > 2) throw new Error(`项目里的草稿也应上下居中，上面 ${midP.above}px，下面 ${midP.below}px`);
      await settle(page, 200);
      await shot(page, size, scheme, "draft-in-project");
      if (!narrow && (await page.locator(".pg-pane.sp-pane-right").count()) !== 1) throw new Error("项目里新建会话应占整个右边，原来的分屏先让开");
      await pane.locator(".conv-compose-input").press("Escape");
      await pane.waitFor({ state: "detached", timeout: 5_000 });
      if (!narrow) {
        await page.locator(".pg-pane.sp-pane-right .conv-head", { hasText: "Release (Claude 云端)" }).first().waitFor({ timeout: 5_000 });
        // (closed again: the next steps start with the coordinator alone)
        await clickVisible(page, page.locator(".pg-pane.sp-pane-right").getByRole("button", { name: "关掉这一栏" }));
        await page.locator(".pg-pane.sp-pane-right").first().waitFor({ state: "detached", timeout: 5_000 });
      }
      // An overview is a background snapshot, not the send receipt. Keep it
      // at the pre-spawn state: the first task must still become a real chat.
      const overviewBeforeSpawn = await (await page.request.get(`${r.base}/app/overview`)).json();
      const staleOverview = route => route.fulfill({ json: overviewBeforeSpawn });
      await page.route("**/app/overview", staleOverview);
      try {
        await clickVisible(page, page.locator(".sp-side .sp-side-add:visible, .sp-strip-face.is-add:visible"));
        await pane.locator(".conv-compose-input").fill("检查项目的移动端排版");
        const member = page.waitForResponse((response) => response.request().method() === "PUT" &&
          /\/projects\/[^/]+\/members\//.test(new URL(response.url()).pathname) && response.ok(), { timeout: 12_000 }).catch(() => null);
        const message = page.waitForResponse((response) => response.request().method() === "POST" &&
          /\/app\/hubs\/[^/]+\/messages$/.test(new URL(response.url()).pathname) && response.ok(), { timeout: 12_000 }).then(async (response) => ({
          at: performance.now(), item: await response.json(),
        }), () => null);
        const start = performance.now();
        await pane.locator(".conv-compose-input").press("Enter");
        const [receipt, membership] = await Promise.all([message, member]);
        if (!receipt || !membership) throw new Error(`项目发送应加入成员并发送：${(await pane.innerText().catch(() => "")).slice(-500)}`);
        const { at, item } = receipt;
        if (!item.project) throw new Error("第一条消息应归入项目");
        log(`    project conversation mock accepted ${Math.round(at - start)} ms (no artificial delay)`);
        if (overviewBeforeSpawn.hubs.some(h => h.overview?.agents.some(st => st.agent.name === item.to))) throw new Error("新会话不应已在旧概览中");
        // Wait for the authoritative handoff, not an animation or any draft
        // matching the reusable pane locator (which can point at a later draft).
        const projectChat = page.locator(".conv-detail:not([data-testid=draft-conversation])", { hasText: "检查项目的移动端排版" });
        await projectChat.locator(".conv-msg").getByText("检查项目的移动端排版", { exact: true }).waitFor({ timeout: 5000 });
        if (await pane.count()) throw new Error("首条消息已发送，草稿应交给真实会话");
        await clickVisible(page, projectChat.getByRole("button", { name: "关掉这一栏" }));
      } finally {
        await page.unroute("**/app/overview", staleOverview);
      }
    });

    await step("会话导入 · t3code", async () => {
      // The first-run offer can be put away, including across a reload.
      await page.evaluate(() => { localStorage.removeItem("myco-conversation-import-done"); localStorage.setItem("myco-prepare","hub_studio"); });
      await page.reload();
      const offer=page.getByTestId("prepare-conversation-import"); await offer.waitFor();
      await offer.getByRole("button",{name:"不用了",exact:true}).click();
      await page.reload(); await page.getByTestId("prepare").waitFor();
      if(await offer.count())throw Error("Skipped import offer must stay dismissed after reload");
      await page.getByRole("button",{name:"先跳过",exact:true}).click();
      await page.locator(".sp-home, .sp-group, .sp-first").first().waitFor();
      const openImport = async (p, english = false) => {
        await go(p,english?"Settings":"设置",narrow);
        await p.evaluate(()=>window.dispatchEvent(new CustomEvent("myco-open-settings",{detail:{section:"agents"}})));
        const entry=p.getByTestId("settings-conversation-import");await entry.waitFor();
        await clickVisible(p,entry.getByRole("button",{name:english?"Open":"打开",exact:true}));
        const d=p.locator(".app-modal-import");await d.locator(".import-row").nth(2).waitFor();
        return d;
      };
      const dialog = await openImport(page);
      const pane = dialog.getByTestId("import-conversations");
      const boxes = pane.locator(".import-row input");
      if (await boxes.count() !== 3 || !await boxes.nth(2).isDisabled()) throw Error("Unsupported provider must be visible and disabled");
      if (!await pane.locator(".import-copy input").isChecked()) throw Error("Import must default to a copy");
      await pane.locator(".import-row").first().click();
      await pane.locator(".import-copy").click();
      if(await boxes.first().isChecked())throw Error("Changing copy mode must clear the earlier selection");
      await pane.locator(".import-copy").click();
      await pane.locator("input.add-search").fill("no-such-conversation");
      await pane.getByText("没找到。", {exact:true}).waitFor();
      await pane.locator("input.add-search").fill("");
      await pane.locator(".import-row").nth(0).click();
      await pane.locator(".import-row").nth(1).click();
      await pane.getByText("已选择 2 个会话", {exact:true}).waitFor();
      const fit=await dialog.evaluate(el=>el.scrollWidth<=el.clientWidth+1);
      if(!fit)throw Error("Import dialog overflows horizontally");
      await shot(page, size, scheme, "import-t3code-zh");
      const sent=[];const observe=req=>{if(req.method()==="POST"&&req.url().endsWith("/local-join"))sent.push(req.postDataJSON());};
      page.on("request",observe);
      try {
        await pane.getByRole("button",{name:"导入会话",exact:true}).click();
        await pane.locator(".import-row input:disabled").nth(2).waitFor();
        await pane.getByText("已导入",{exact:true}).nth(1).waitFor();
        if(sent.length!==2 || sent.some(x=>x.import_source!=="t3code" || !x.import_id || x.fork!==true))throw Error("Batch import must use verified source IDs and fork each selected session");
      } finally {page.off("request",observe);}
      intentionalImportUnsupported.add(page);
      try {
        await clickVisible(page,dialog.getByRole("tab",{name:"Orca",exact:true}));
        await pane.getByText(/Orca.*not supported/).waitFor();
      } finally { intentionalImportUnsupported.delete(page); }
      if(!await pane.getByRole("button",{name:"导入会话",exact:true}).isDisabled())throw Error("Orca import must remain unavailable");
      await page.route("**/app/local/import-sessions?from=t3code",route=>route.fulfill({status:200,contentType:"application/json",body:JSON.stringify({conversations:[]})}));
      await clickVisible(page,dialog.getByRole("tab",{name:"t3code",exact:true}));
      await pane.getByText("没有可显示的会话。",{exact:true}).waitFor();
      await page.unroute("**/app/local/import-sessions?from=t3code");
      await dialog.getByRole("button",{name:"完成",exact:true}).click();
      await closeSettings(page);
      for (const language of ["zh","en"]) {
        const preview=await browser.newContext({viewport:size,colorScheme:scheme,locale:language==="en"?"en-US":"zh-CN",deviceScaleFactor:2});
        await preview.addInitScript(({scheme,language})=>{localStorage.setItem("myco-lang",language);localStorage.setItem("myco-theme",scheme);},{scheme,language});
        await preview.route("**/app/local/sessions",route=>route.fulfill({json:{sessions:[{cli:"codex",session_id:"demo-codex",workdir:"/Users/alice/projects/dashboard",title:"Improve the dashboard",last_active:new Date().toISOString()}]}}));
        const ep=await preview.newPage();watchPage(ep,size,scheme);
        try {
          await ep.goto(`${r.base}/?lang=${language}`);await ep.locator(".app-shell").waitFor();
          await ep.evaluate(()=>{localStorage.removeItem("myco-conversation-import-done");localStorage.setItem("myco-prepare","hub_studio");});
          await ep.reload();
          const card=ep.getByTestId("prepare-conversation-import");await card.waitFor();
          await card.scrollIntoViewIfNeeded();
          // One quiet line right under the sessions it is another way to
          // (no card of its own), on the page's left edge, and what the
          // page's button acts on (the sessions) before the workspace.
          const layout=await card.evaluate(el=>{
            const list=document.querySelector('[data-testid=prepare-sessions]')?.closest('.wl-card');
            const intro=document.querySelector('.wl-prep .wl-lead');
            const ws=document.querySelector('[data-testid=prepare-workspace]');
            const box=el.getBoundingClientRect(),own=getComputedStyle(el);
            const scale=box.width/el.offsetWidth;
            const actions=el.querySelector('.wl-import-actions').getBoundingClientRect();
            return {card:own.boxShadow!=="none"||own.backgroundColor!=="rgba(0, 0, 0, 0)"||own.borderTopWidth!=="0px",
              afterList:list?(box.top-list.getBoundingClientRect().bottom)/scale:-1,
              left:(box.left-intro.getBoundingClientRect().left)/scale,
              sessionsFirst:!!list&&!!ws&&list.getBoundingClientRect().top<ws.getBoundingClientRect().top,
              lines:Math.round(box.height/scale/(parseFloat(own.lineHeight)||20)),
              inside:actions.right<=box.right+1,overflow:el.scrollWidth-el.clientWidth};
          });
          if(layout.card || layout.afterList<6 || layout.afterList>16 || Math.abs(layout.left)>3 || !layout.sessionsFirst || !layout.inside || layout.overflow>1)throw Error(`Import offer must be one quiet line under the sessions, before the workspace: ${JSON.stringify(layout)}`);
          if(!narrow && layout.lines>1)throw Error(`Import offer must fit one line at this width: ${JSON.stringify(layout)}`);
          await ep.getByTestId("prepare").evaluate((el)=>el.querySelector(".wl-left")?.scrollTo(0,0));
          await shot(ep,size,scheme,`import-onboarding-${language}`);
          await card.getByRole("button",{name:language==="en"?"Import":"选择会话",exact:true}).click();
          const previewDialog=ep.locator(".app-modal-import");await previewDialog.locator(".import-row").nth(2).waitFor();
          await previewDialog.locator(".import-row").first().click();
          const importButton=previewDialog.getByRole("button",{name:language==="en"?"Import conversations":"导入会话",exact:true});
          const box=await importButton.boundingBox();
          if(!box || box.y<0 || box.y+box.height>size.height)throw Error("Import action must stay inside the viewport");
          await shot(ep,size,scheme,`import-t3code-${language}`);
          if(language==="zh") {
            await importButton.click();
            await previewDialog.getByText("已导入",{exact:true}).waitFor();
            if(await ep.evaluate(()=>localStorage.getItem("myco-conversation-import-done"))!=="1")throw Error("Import completion must dismiss the first-run offer");
          }
          await previewDialog.getByRole("button",{name:language==="en"?"Done":"完成",exact:true}).click();
          if(await card.count())throw Error("Closing the import step must dismiss its card");
          if(language==="zh" && await ep.getByTestId("prepare-session").count())throw Error("An imported session must not stay selected for another copy in the setup guide");
          await ep.reload();await ep.getByTestId("prepare").waitFor();
          if(await card.count())throw Error("Completed import offer must stay dismissed after reload");
          await ep.getByRole("button",{name:language==="en"?"Skip for now":"先跳过",exact:true}).click();
          await go(ep,language==="en"?"Settings":"设置",narrow);
          await ep.evaluate(()=>window.dispatchEvent(new CustomEvent("myco-open-settings",{detail:{section:"agents"}})));
          const entry=ep.getByTestId("settings-conversation-import");await entry.waitFor();
          await entry.scrollIntoViewIfNeeded();
          await shot(ep,size,scheme,`import-settings-${language}`);
          await entry.getByRole("button",{name:language==="en"?"Open":"打开",exact:true}).click();
          await ep.locator(".app-modal-import .import-row").nth(2).waitFor();
        } finally {await preview.close();}
      }
      const absent=await browser.newContext({viewport:size,colorScheme:scheme});
      await absent.addInitScript(()=>{localStorage.setItem("myco-lang","zh");localStorage.setItem("myco-prepare","hub_studio");});
      let detected=[];
      await absent.route("**/app/local/import-sources",route=>route.fulfill({json:{sources:detected}}));
      const ap=await absent.newPage();watchPage(ap,size,scheme);
      try {
        await ap.goto(`${r.base}/?lang=zh`);await ap.getByTestId("prepare").waitFor();
        if(await ap.getByTestId("prepare-conversation-import").count())throw Error("No source data must mean no import offer");
        await ap.getByRole("button",{name:"先跳过",exact:true}).click();
        if(await ap.evaluate(()=>localStorage.getItem("myco-conversation-import-done"))!=="1")throw Error("Skipping the guide must dismiss import too");
        detected=[{source:"orca",path:"/Users/alice/Library/Application Support/Orca",unsupported:"Orca import is not supported yet."}];
        await ap.evaluate(()=>localStorage.removeItem("myco-conversation-import-done"));
        await ap.reload();
        const orcaCard=ap.getByTestId("prepare-conversation-import");await orcaCard.getByRole("heading",{name:/^来自 Orca？/}).waitFor();
        intentionalImportUnsupported.add(ap);
        try {
          await orcaCard.getByRole("button",{name:"选择会话",exact:true}).click();
          await ap.locator(".app-modal-import").getByText(/Orca.*not supported/).waitFor();
          if(!await ap.locator(".app-modal-import").getByRole("button",{name:"导入会话",exact:true}).isDisabled())throw Error("Detected Orca must remain explicitly unsupported");
        } finally {intentionalImportUnsupported.delete(ap);}

      } finally {await absent.close();}
      await go(page,"官网改版",narrow);

    });

    await step("会话导入 · 允许文件夹", async () => {
      for (const language of ["zh", "en"]) {
        const preview = await browser.newContext({ viewport: size, colorScheme: scheme, deviceScaleFactor: 2 });
        await preview.addInitScript(({ language, scheme }) => {
          localStorage.setItem("myco-lang", language); localStorage.setItem("myco-theme", scheme);
        }, { language, scheme });
        const check = await preview.newPage(); watchPage(check, size, scheme);
        const workdir = "/home/alice/tmp/mac3-env-probe";
        let dirs = ["~/code/demo-team"], owner = true, mode = "ok", joined = false;
        let unknownOwner = false, manages = true, hubVersion = "0.24.13", machineVersion = "0.24.13", latest = "0.24.14";
        let upgradeAt = 0, upgradeKind = "", refuseUpgrade = false, stillUnsupported = false, versionObserved = false;
        const actions = [];
        const advance = () => {
          if (upgradeAt && Date.now() >= upgradeAt) {
            if (upgradeKind === "hub") hubVersion = latest; else machineVersion = latest;
            mode = stillUnsupported ? (upgradeKind === "hub" ? "hub_too_old" : "too_old") : "ok";
            versionObserved = true;
          }
        };
        await check.route("**/app/update", route => route.fulfill({json:{current:"v0.24.13",latest,available:!!latest,can_install:true}}));
        await check.route("**/app/hubs", async route => {
          const response = await route.fetch(); const hubs = await response.json(); advance();
          for (const h of hubs) if (h.id === "hub_studio") h.hub_version = hubVersion;
          await route.fulfill({json:hubs});
        });
        for (const kind of ["hub", "machine"]) await check.route(kind === "hub" ? "**/app/hubs/hub_studio/upgrade" : "**/app/hubs/hub_studio/machines/m_vps/upgrade", async route => {
          actions.push({kind:`upgrade-${kind}`});
          if (refuseUpgrade) return route.fulfill({status:403,json:{error:"permission_denied",message:"Only the owner can upgrade"}});
          upgradeKind = kind; upgradeAt = Date.now() + 4000;
          await new Promise(resolve => setTimeout(resolve, 500));
          await route.fulfill({status:kind === "hub" ? 202 : 200,json:{from:"v0.24.13",to:latest,restarting:true,via:"service"}});
        });
        await check.route("**/app/overview", async route => {
          const response = await route.fetch(); const ov = await response.json(); advance();
          for (const h of ov.hubs) {
            h.hub_version = hubVersion;
            if (unknownOwner) h.me = {admin:true,can_manage:manages};
            else if (language === "en") h.me = { admin:true, can_manage:manages, effective_member_id:"mem_alice" };
            else h.me = {...h.me,can_manage:manages};
            for (const m of h.overview?.machines || []) if (m.id === "m_vps") { m.owner_id = owner ? "mem_alice" : "mem_bob"; m.myco_version = machineVersion; }
          }
          await route.fulfill({ json: ov });
        });
        await check.route("**/app/hubs/hub_studio/machines/m_vps/info", async route => {
          const response = await route.fetch(); const info = await response.json();
          await route.fulfill({ json: { ...info, dirs, sessions: [
            { ...info.sessions[0], workdir, title: language === "zh" ? "检查导入会话时的文件夹提示" : "Review the folder hint when importing", joined: joined ? "pm-codex" : undefined },
            { ...info.sessions[1], workdir, title: language === "zh" ? "继续检查这个文件夹" : "Continue reviewing this folder", joined: undefined },
          ] } });
        });
        await check.route("**/app/hubs/hub_studio/machines/m_vps/reach", route => route.fulfill({ json: { route: null } }));
        await check.route("**/app/hubs/hub_studio/machines/m_vps/dirs", async route => {
          const body = route.request().postDataJSON(); actions.push({ kind: "dirs", body });
          if (mode !== "ok") return route.fulfill({ status: 409, json: { error: mode, message: "Upgrade required", suggestion: "Upgrade from the App" } });
          dirs = [...dirs, ...body.add]; await route.fulfill({ json: { dirs, changed: true, via: "node" } });
        });
        await check.route("**/app/hubs/hub_studio/machines/m_vps/spawn", async route => {
          actions.push({ kind: "spawn", body: route.request().postDataJSON() }); joined = true;
          await route.fulfill({ json: { agent: "pm-codex", cli: "claude", workdir } });
        });
        const open = async () => {
          await check.goto(`${r.base}/?lang=${language}`); await check.locator(".app-shell").waitFor();
          await go(check, "官网改版", narrow);
          await clickVisible(check, check.locator(narrow ? ".sp-strip-face.is-add" : ".sp-side .sp-side-add").first());
          await clickVisible(check, check.getByTestId("draft-import"));
          const dialog = check.locator(".app-modal-add");
          await clickVisible(check, dialog.getByRole("tab", { name: "VPS 东京", exact: true }));
          await dialog.getByTestId("remote-sessions").locator(".add-local-row").nth(1).waitFor();
          return dialog;
        };
        try {
          let dialog = await open();
          let row = dialog.getByTestId("remote-sessions").locator(".add-local-row").first();
          if (!(await row.locator(".add-local-sub").innerText()).includes("~/tmp/mac3-env-probe")) throw Error("Missing full working folder");
          if (await dialog.locator(".add-local-permission, .mdirs-far, code").count()) throw Error("Import rows must not repeat permission lists or terminal commands");
          if ((await row.boundingBox()).height > 72) throw Error("Disallowed row must stay compact");
          await row.getByTestId("allow-folder").focus();
          if (!await row.getByTestId("allow-folder").evaluate(el => el === document.activeElement)) throw Error("Allow and add must support keyboard focus");
          await settle(check,350); await check.evaluate(() => document.fonts.ready);
          await shot(check,size,scheme,`import-folder-compact-${language}-2x`);
          await row.getByTestId("allow-folder").click();
          const confirm = check.locator(".app-confirm");
          await confirm.getByText(workdir,{exact:true}).waitFor();
          if (actions.length) throw Error("No permission change before confirmation");
          await settle(check,350); await shot(check,size,scheme,`import-folder-confirm-${language}-2x`);
          await confirm.getByRole("button",{name:language === "zh" ? "取消" : "Cancel",exact:true}).click();
          if (actions.length) throw Error("Cancelling confirmation must not allow or join");
          await row.getByTestId("allow-folder").click();
          await check.getByTestId("confirm-allow-folder").click();
          await dialog.locator(".add-arrived").waitFor();
          await dialog.getByTestId("remote-sessions").locator(".is-taken").waitFor();
          if (actions.length !== 2 || actions[0].kind !== "dirs" || actions[1].kind !== "spawn" || JSON.stringify(actions[0].body.add) !== JSON.stringify([workdir]) || actions[1].body.dir !== workdir || !actions[1].body.fork_from) throw Error(`Allow then add must use exactly the chosen workdir: ${JSON.stringify(actions)}`);
          await settle(check,350); await shot(check,size,scheme,`import-folder-joined-${language}-2x`);
          // Starting a new session shares the same in-App folder permission,
          // but allowing it alone must not start a session yet.
          await dialog.getByRole("tab",{name:language === "zh" ? "新开一个" : "Start a new one",exact:true}).click();
          const newWorkdir = "/home/alice/tmp/new-work";
          await dialog.locator("input.app-input.mono").first().fill(newWorkdir);
          await dialog.getByTestId("allow-folder").click();
          await check.getByTestId("confirm-allow-folder").click();
          await dialog.locator("[data-testid=allowed-dirs].is-bad").waitFor({state:"hidden"});
          if (actions.length !== 3 || actions[2].kind !== "dirs" || JSON.stringify(actions[2].body.add) !== JSON.stringify([newWorkdir])) throw Error("New-session folder must use the same exact-folder path without spawning");
          // The owner restriction is explicit even for a workspace admin.
          owner = false; joined = false; dirs = ["~/code/demo-team"];
          dialog = await open();
          await dialog.getByTestId("allow-folder-owner").first().waitFor();
          if (await dialog.getByTestId("allow-folder").count()) throw Error("A different owner must not see an allow action");
          // Upgrade recovery stays in this row. Acceptance must not retry
          // until the actual workspace/runner reports the target version.
          intentionalFolderUpgrade.add(check);
          const resetUpgrade = kind => {
            owner = true; manages = true; unknownOwner = false; joined = false; dirs = ["~/code/demo-team"];
            mode = kind === "hub" ? "hub_too_old" : "too_old";
            hubVersion = machineVersion = "0.24.13"; latest = "0.24.14";
            upgradeAt = 0; upgradeKind = ""; refuseUpgrade = false; stillUnsupported = false; versionObserved = false; actions.length = 0;
          };
          const requireUpgrade = async () => {
            dialog = await open();
            await dialog.getByTestId("allow-folder").first().click();
            await check.getByTestId("confirm-allow-folder").click();
            const recovery = dialog.getByTestId("folder-upgrade").first();
            await recovery.waitFor();
            if (await recovery.locator(".app-error-text, .app-error-id, .app-error-actions, .app-error-detail, code").count()) throw Error("Upgrade recovery must be a quiet line without generic error details or commands");
            return recovery;
          };
          const startUpgrade = async recovery => {
            await recovery.getByTestId("allow-folder-upgrade").click();
            await check.getByTestId("confirm-folder-upgrade").click();
          };
          for (const kind of ["hub", "machine"]) {
            resetUpgrade(kind); let recovery = await requireUpgrade();
            await settle(check,350); await shot(check,size,scheme,`import-folder-${kind}-upgrade-${language}-2x`);
            await startUpgrade(recovery);
            await recovery.locator(".app-spinner").waitFor();
            await check.waitForTimeout(600);
            if (actions.filter(a => a.kind === "dirs").length !== 1 || actions.some(a => a.kind === "spawn")) throw Error("An accepted upgrade must not allow or join before the new version is observed");
            await shot(check,size,scheme,`import-folder-${kind}-upgrading-${language}-2x`);
            await dialog.locator(".add-arrived").waitFor();
            if (!versionObserved || JSON.stringify(actions.map(a => a.kind)) !== JSON.stringify(["dirs",`upgrade-${kind}`,"dirs","spawn"])) throw Error(`Upgrade must automatically retry exactly once after confirmation: ${JSON.stringify(actions)}`);
            await settle(check,350); await shot(check,size,scheme,`import-folder-${kind}-upgraded-joined-${language}-2x`);
            // No workspace permission: no upgrade button. A lost computer
            // ownership during an upgrade is likewise refused, with no retry.
            resetUpgrade(kind);
            if (kind === "hub") manages = false; else refuseUpgrade = true;
            recovery = await requireUpgrade();
            if (kind === "machine") await startUpgrade(recovery);
            await recovery.getByText(kind === "hub" ? (language === "zh" ? "请工作区管理员升级。" : "Ask a workspace administrator to upgrade.") : (language === "zh" ? "只有这台电脑的主人能升级。" : "Only this computer's owner can upgrade it."),{exact:true}).waitFor();
            if (await recovery.getByTestId("allow-folder-upgrade").count() || actions.some(a => a.kind === "spawn") || actions.filter(a => a.kind === "dirs").length !== 1) throw Error("No permission must not offer an upgrade or retry allowing");
            await shot(check,size,scheme,`import-folder-${kind}-upgrade-denied-${language}-2x`);
            // Already latest: no useless upgrade request.
            resetUpgrade(kind); hubVersion = machineVersion = latest;
            recovery = await requireUpgrade();
            await recovery.getByText(language === "zh" ? "最新版本还不支持，等下一个版本。" : "The latest release does not support this yet. Wait for the next release.",{exact:true}).waitFor();
            if (await recovery.getByTestId("allow-folder-upgrade").count() || actions.some(a => a.kind.startsWith("upgrade"))) throw Error("Latest version must not offer an ineffective upgrade");
            // A confirmed upgrade can still lack the feature. Stop after
            // one automatic retry and explain, rather than upgrading again.
            resetUpgrade(kind); stillUnsupported = true; recovery = await requireUpgrade(); await startUpgrade(recovery);
            await dialog.getByTestId("folder-upgrade").first().getByText(language === "zh" ? "最新版本还不支持，等下一个版本。" : "The latest release does not support this yet. Wait for the next release.",{exact:true}).waitFor();
            if (JSON.stringify(actions.map(a => a.kind)) !== JSON.stringify(["dirs",`upgrade-${kind}`,"dirs"]) || await dialog.getByTestId("allow-folder-upgrade").count() > 0) throw Error("Unsupported latest must not loop upgrade or join");
          }
          resetUpgrade("hub"); latest = "";
          let recovery = await requireUpgrade();
          await recovery.getByText(language === "zh" ? "暂时查不到最新版本。" : "The latest version is unavailable.",{exact:true}).waitFor();
          if (await recovery.getByTestId("allow-folder-upgrade").count()) throw Error("Unknown update information must not offer a blind upgrade");
          latest = "0.24.14";
          await recovery.getByRole("button",{name:language === "zh" ? "检查更新" : "Check for updates",exact:true}).click();
          await recovery.getByTestId("allow-folder-upgrade").waitFor();
          // Leaving during restart cancels the continuation, not the
          // accepted upgrade itself. It must not import after the dialog closes.
          resetUpgrade("hub"); recovery = await requireUpgrade(); await startUpgrade(recovery);
          await recovery.locator(".app-spinner").waitFor();
          await dialog.getByRole("button",{name:language === "zh" ? "好了" : "Done",exact:true}).click();
          await dialog.waitFor({state:"hidden"}); await check.waitForTimeout(4500);
          if (actions.some(a => a.kind === "spawn") || actions.filter(a => a.kind === "dirs").length !== 1) throw Error("Leaving during upgrade must not auto-import later");
          // When an old workspace cannot identify the computer owner,
          // upgrading preflight alone must never authorize a folder.
          resetUpgrade("hub"); unknownOwner = true; dialog = await open();
          await startUpgrade(dialog.getByTestId("folder-upgrade").first());
          await check.getByTestId("confirm-allow-folder").waitFor();
          await check.locator(".app-confirm").getByText(workdir,{exact:true}).waitFor();
          if (actions.some(a => a.kind === "dirs" || a.kind === "spawn")) throw Error("Upgrading identity support must not replace exact-folder consent");
          await check.getByTestId("confirm-allow-folder").click();
          await dialog.locator(".add-arrived").waitFor();
        } catch(error) { await shot(check,size,scheme,`import-folder-error-${language}`); throw error; }
        finally { await check.unrouteAll({ behavior: "wait" }); intentionalFolderUpgrade.delete(check); await preview.close(); }
      }
    });

    // First where the agent is: one already in the workspace, this computer,
    // another computer (a VPS), one to connect, or an AI elsewhere; on a
    // computer, a session already there or a new one. Each shows up at once.
    await step("项目 · 添加 agent", async () => {
      if (narrow) await clickVisible(page, page.locator(".sp-strip-face.is-add"));
      else await clickVisible(page, page.locator(".sp-side .sp-side-add").first());
      // (+ opens a draft; the dialog is its 导入已有会话)
      await clickVisible(page, page.locator("[data-testid=draft-import]"));
      const dialog = page.locator(".app-modal-add");
      await dialog.waitFor();
      // Members of the workspace not in the project come first.
      await dialog.getByRole("tab", { name: "工作区里已有的", selected: true }).waitFor({ timeout: 10_000 });
      await dialog.locator(".add-local-row button", { hasText: "加进来" }).first().waitFor({ timeout: 10_000 });
      await settle(page, 300);
      await shot(page, size, scheme, "add-agent-members");
      await dialog.locator(".add-local-row button", { hasText: "加进来" }).first().click();
      await dialog.locator(".add-arrived").first().waitFor({ timeout: 20_000 });

      await clickVisible(page, dialog.getByRole("tab", { name: "这台电脑" }));
      if(await dialog.locator(".add-tabs [role=tab]").count()!==2 || await dialog.getByRole("tab",{name:/t3code|Orca/}).count())throw Error("New conversation must have only existing/new choices");
      await clickVisible(page, dialog.getByRole("tab", { name: "用上面已有的会话" }));
      await dialog.locator(".add-local-row button", { hasText: "加入" }).first().waitFor({ timeout: 10_000 });
      // A session that joined two workspaces names both.
      await dialog.locator(".add-local-row.is-taken .add-local-sub", { hasText: /已经加入了：.*的 alice-mac-claude-x9k2、.*acme.* 的 alice-mac-claude-x9k2-tn/ }).waitFor({ timeout: 5_000 });
      await settle(page, 300);
      await shot(page, size, scheme, "add-agent");
      await dialog.locator(".add-local-row button", { hasText: "加入" }).first().click();
      await dialog.locator(".add-arrived").nth(1).waitFor({ timeout: 20_000 });

      // A cloud server: its own sessions, asked of it; one outside the
      // folders it allows cannot join; a copy of another one joins.
      await clickVisible(page, dialog.getByRole("tab", { name: "VPS 东京" }));
      const remote = dialog.locator("[data-testid=remote-sessions]");
      await remote.locator(".add-local-row", { hasText: "把订单接口的分页改成游标分页" }).waitFor({ timeout: 10_000 });
      const outside = remote.locator(".add-local-row", { hasText: "试一下 bun 的启动速度" });
      await outside.locator(".add-local-sub", { hasText: "~/scratch · 不在允许的文件夹里" }).waitFor({ timeout: 5_000 });
      await outside.getByRole("button", { name: "允许并加入", exact: true }).waitFor();
      await remote.locator(".add-local-row.is-taken", { hasText: "已经加入了：tokyo-vps-claude-ops" }).waitFor({ timeout: 5_000 });
      // What programs started (myco, scripts) is there too, folded away.
      const byProgram = remote.locator("[data-testid=by-program]");
      await byProgram.locator("summary", { hasText: "还有 2 个是程序开的会话" }).waitFor({ timeout: 5_000 });
      if (await byProgram.locator(".add-local-row", { hasText: "跑一遍测试" }).isVisible()) throw new Error("程序开的会话应先折起来");
      await clickVisible(page, byProgram.locator("summary"));
      await byProgram.locator(".add-local-row", { hasText: "跑一遍测试" }).waitFor({ timeout: 5_000 });
      await clickVisible(page, byProgram.locator("summary"));
      await settle(page, 300);
      await shot(page, size, scheme, "add-agent-remote");
      await remote.locator(".add-local-row", { hasText: "把订单接口的分页改成游标分页" }).locator("button").click();
      await dialog.locator(".add-arrived").nth(2).waitFor({ timeout: 20_000 });
      // A new one there: it lacks Codex (with the command to install it),
      // and keeps to its folder (a new one goes inside it).
      await clickVisible(page, dialog.getByRole("tab", { name: "新开一个" }));
      await dialog.locator("[data-testid=allowed-dirs]", { hasText: "~/code/demo-team" }).waitFor({ timeout: 10_000 });
      const vpsFolder = dialog.locator("input.app-input.mono").first();
      if (!/^不填就新建 ~\/code\/demo-team\//.test(await vpsFolder.getAttribute("placeholder") || "")) throw new Error("只允许一个文件夹的电脑，新文件夹应建在它里面");
      // 用哪个 AI: the common ones and what that computer has; the rest
      // behind "更多".
      const aiChips = dialog.locator("#add-new-agent .ws-computers").first();
      const more = aiChips.locator("[data-testid=new-agent-more-ais]");
      await more.waitFor({ timeout: 5_000 });
      const shownAIs = await aiChips.locator(".ws-computer:not(.ws-computer-more)").count();
      if (shownAIs !== 4) throw new Error(`用哪个 AI 应先只显示常用的 4 个，实际 ${shownAIs} 个`);
      if (await aiChips.locator(".ws-computer", { hasText: "Kiro" }).count()) throw new Error("不常用的 AI 应收进「更多」");
      await settle(page, 150);
      await shot(page, size, scheme, "add-agent-ais-folded");
      await clickVisible(page, more);
      await aiChips.locator(".ws-computer", { hasText: "Kiro" }).waitFor({ timeout: 5_000 });
      if (await more.count()) throw new Error("展开后「更多」应消失");
      await clickVisible(page, dialog.locator(".ws-computer", { hasText: "Codex" }));
      await dialog.locator("[data-testid=remote-ai-missing] code", { hasText: "npm install -g @openai/codex" }).waitFor({ timeout: 5_000 });
      // A long command (CodeBuddy's, say) wraps in the notice: the dialog
      // never grows wider or scrolls sideways.
      const fits = await dialog.evaluate((el) => {
        const code = el.querySelector("[data-testid=remote-ai-missing] code");
        const was = code.textContent;
        code.textContent = 'npm install -g --prefix "$HOME/.local" @tencent-ai/codebuddy-code@latest --registry=https://registry.npmmirror.com';
        const box = el.getBoundingClientRect();
        const r = code.closest("[data-testid=remote-ai-missing]").getBoundingClientRect();
        const out = { sideways: el.scrollWidth - el.clientWidth, right: Math.round(r.right - box.right) };
        code.textContent = was;
        return out;
      });
      if (fits.sideways > 1 || fits.right > 0) throw new Error(`长命令不该把弹框撑宽：横向多出 ${fits.sideways}px，提示超出 ${fits.right}px`);
      // The lower half, tidy: its role before the folder (it names the
      // folder made for an empty field), the allowed folders on one line,
      // the folders used before as a short row.
      const lower = await dialog.evaluate((el) => {
        for (const x of [el, ...el.querySelectorAll("*")]) if (x.scrollHeight > x.clientHeight + 4 && getComputedStyle(x).overflowY !== "visible") x.scrollTop = x.scrollHeight;
        const labels = [...el.querySelectorAll(".app-field-label")].map((x) => x.textContent || "");
        const line = el.querySelector("[data-testid=allowed-dirs] .add-dirs-line");
        return {
          roleFirst: labels.findIndex((t) => t.startsWith("它的名字")) < labels.findIndex((t) => t.startsWith("在哪个文件夹干活")),
          oneLine: !!line && line.getBoundingClientRect().height < 24,
          recent: !!el.querySelector(".add-recent .add-recent-label"),
        };
      });
      if (!lower.roleFirst) throw new Error("名字应在文件夹前面（不填文件夹时用它起名）");
      if (!lower.oneLine) throw new Error("允许的文件夹应只占一行");
      if (!lower.recent) throw new Error("用过的文件夹应写明「用过的」");
      await settle(page, 200);
      await shot(page, size, scheme, "add-agent-remote-new-folder");
      await vpsFolder.fill("~/elsewhere");
      await dialog.locator("[data-testid=allowed-dirs].is-bad").waitFor({ timeout: 5_000 });
      // This App reaches it: it can allow that folder there at once.
      await dialog.locator("[data-testid=allow-folder]", { hasText: "允许这个文件夹" }).waitFor({ timeout: 10_000 });
      // (The footer's button follows a render later.)
      await page.waitForFunction(() => [...document.querySelectorAll(".app-modal-add button")].some((b) => b.textContent?.trim() === "开一个" && b.disabled), null, { timeout: 5_000 })
        .catch(() => { throw new Error("允许范围外的文件夹不能开"); });
      await settle(page, 300);
      await shot(page, size, scheme, "add-agent-remote-new");
      await vpsFolder.fill("");
      await clickVisible(page, dialog.locator(".ws-computer", { hasText: "Claude Code" }));

      // An older computer cannot say what it has: upgrade it.
      await clickVisible(page, dialog.getByRole("tab", { name: "Office PC" }));
      await dialog.locator("[data-testid=info-too-old]").waitFor({ timeout: 10_000 });

      // Connecting a computer: it says this workspace is on the local
      // network only (a VPS cannot reach it), gives the command, and picks
      // the computer once it connects.
      await clickVisible(page, dialog.getByRole("tab", { name: "连一台电脑" }));
      // Over SSH (the default where the App runs): the hosts in the SSH
      // config, the one already connected marked; a key the App cannot use
      // is told in words with the command to try.
      const ssh = dialog.locator("[data-testid=connect-ssh]");
      await ssh.locator(".cx-row", { hasText: "gpu-box" }).waitFor({ timeout: 10_000 });
      if (!(await ssh.locator(".cx-row", { hasText: "tokyo-vps" }).innerText()).includes("连过")) throw new Error("已经连过的 SSH 主机应标出来");
      if (!(await ssh.locator(".cx-row", { hasText: "gpu-box" }).innerText()).includes("经 bastion")) throw new Error("经跳板机的主机应写出跳板");
      if (await ssh.locator(".cx-row", { hasText: "github" }).count()) throw new Error("只给 git 用的主机不该列出来");
      await settle(page, 300);
      await shot(page, size, scheme, "add-agent-connect-ssh");
      await clickVisible(page, ssh.locator(".cx-row", { hasText: "old-pi" }));
      await clickVisible(page, ssh.getByRole("button", { name: "连上" }));
      await ssh.locator(".cx-error", { hasText: "ssh-add" }).waitFor({ timeout: 10_000 });
      await ssh.locator(".cx-error .app-command code", { hasText: "ssh old-pi" }).waitFor({ timeout: 5_000 });
      await settle(page, 300);
      await shot(page, size, scheme, "add-agent-connect-ssh-error");
      await clickVisible(page, ssh.getByRole("button", { name: "再连别的" }));
      // WSL on a Windows computer: its distributions, the default marked.
      await clickVisible(page, dialog.getByRole("tab", { name: "这台 Windows 里的 WSL" }));
      await dialog.locator("[data-testid=connect-wsl] .cx-row", { hasText: "Ubuntu-22.04" }).filter({ hasText: "默认" }).waitFor({ timeout: 10_000 });
      await settle(page, 300);
      await shot(page, size, scheme, "add-agent-connect-wsl");
      await clickVisible(page, dialog.getByRole("tab", { name: "复制命令" }));
      await dialog.locator("[data-testid=reach-note]", { hasText: "局域网" }).waitFor({ timeout: 10_000 });
      await dialog.locator("[data-testid=connect-computer] .app-command code", { hasText: "| bash" }).waitFor({ timeout: 10_000 });
      await settle(page, 300);
      await shot(page, size, scheme, "add-agent-connect");
      const ran = await page.evaluate(async () => (await fetch("/app/mock/run-connect", { method: "POST" })).status);
      if (ran !== 200) throw new Error(`run-connect: ${ran}`);
      await dialog.getByRole("tab", { name: /新服务器/, selected: true }).waitFor({ timeout: 20_000 });

      // Connecting one over SSH: each step ticks, then it is picked.
      await clickVisible(page, dialog.getByRole("tab", { name: "连一台电脑" }));
      await clickVisible(page, dialog.getByRole("tab", { name: "用 SSH 连" }));
      await clickVisible(page, ssh.locator(".cx-row", { hasText: "hk-vps" }));
      await clickVisible(page, ssh.getByRole("button", { name: "连上" }));
      await ssh.locator(".cx-step.is-running").first().waitFor({ timeout: 10_000 });
      await settle(page, 200);
      await shot(page, size, scheme, "add-agent-connect-ssh-steps");
      await dialog.getByRole("tab", { name: "hk-vps", selected: true }).waitFor({ timeout: 30_000 });

      await clickVisible(page, dialog.getByRole("tab", { name: "云端或别处的 AI" }));
      await page.waitForFunction(() => {
        const t = document.querySelector(".add-sentence-text")?.textContent || "";
        return /\/j\/\S+\/\S+ \| bash/.test(t) && t.includes("最后的输出") && !t.includes("inbox wait");
      }, null, { timeout: 10_000 });
      // The cloud AIs that join this way, named.
      const tiles = compactText(await dialog.locator(".add-cloud").innerText());
      for (const n of ["claude.ai agent", "Grok bot", "Muse", "OpenAI Dots", "Claude Duet"]) if (!tiles.includes(compactText(n))) throw new Error(`云端 AI 里应提到 ${n}，实际「${tiles}」`);
      await settle(page, 300);
      await shot(page, size, scheme, "add-agent-link");

      await clickVisible(page, dialog.getByRole("tab", { name: "这台电脑" }));
      await clickVisible(page, dialog.getByRole("tab", { name: "新开一个" }));
      // A newer computer makes ~/myco/<name> when no folder is given; model,
      // effort and access are under "more".
      await dialog.locator(".app-field-label", { hasText: "文件夹干活（可以不填）" }).waitFor({ timeout: 10_000 });
      const folder = dialog.locator("input.app-input.mono").first();
      if (!/~\/myco\//.test(await folder.getAttribute("placeholder") || "")) throw new Error("文件夹可以不填时，提示里应写会新建的 ~/myco/… 文件夹");
      await clickVisible(page, dialog.locator("details.app-advanced summary", { hasText: "更多选项" }));
      await dialog.locator("select.app-select-field").selectOption("high");
      await clickVisible(page, dialog.getByRole("tab", { name: "只读" }));
      await dialog.locator(".app-field-hint", { hasText: "只看不改" }).waitFor({ timeout: 5_000 });
      await settle(page, 300);
      await shot(page, size, scheme, "add-agent-new-options");
      await clickVisible(page, dialog.getByRole("tab", { name: "这个文件夹" }));
      await clickVisible(page, dialog.locator("details.app-advanced summary", { hasText: "更多选项" }));
      await folder.fill("~/code/website");
      await settle(page, 300);
      await shot(page, size, scheme, "add-agent-new");
      await clickVisible(page, dialog.getByRole("button", { name: "开一个" }));
      // Claude's account sign-in has expired here: the card says so in
      // words and offers the ways this computer has; one tries again.
      const fix = dialog.locator("[data-testid=claude-auth-fix]");
      await fix.waitFor({ timeout: 10_000 });
      if (!(await fix.innerText()).includes("用 cc-switch 的「Kimi」")) throw new Error("登录不上时应列出 cc-switch 里的服务商");
      await settle(page, 300);
      await shot(page, size, scheme, "add-agent-claude-auth");
      await clickVisible(page, fix.getByRole("button", { name: /沿用终端里的 API 设置/ }));
      await dialog.locator(".add-arrived").nth(3).waitFor({ timeout: 20_000 });
      const newest = (await dialog.locator(".add-arrived b").last().innerText()).trim();
      await clickVisible(page, dialog.getByRole("button", { name: "好了" }));
      await page.locator(".app-modal").waitFor({ state: "hidden" });
      // Done: you are in the chat of the newest one that came in (as after
      // a draft's first message), not left on the draft or the project.
      await page.locator(".conv-detail:not(.draft-conv) .conv-head h2", { hasText: newest }).first().waitFor({ timeout: 10_000 });
      if (await page.locator("[data-testid=draft-conversation]").count()) throw new Error("导入或新开之后应直接进到它的会话，草稿不该还开着");
      await settle(page, 300);
      await shot(page, size, scheme, "add-agent-opened");
    });

    await step("会话 · 右键复制一份", async () => {
      // A Claude Code or Codex agent: right-click, 复制一份, a name, and the
      // copy's chat opens (the original carries on).
      try {
        await go(page, "官网改版", narrow);
        const who = narrow ? page.locator('.sp-strip-face[title="PM (Codex)"]') : page.locator(".sp-nav-person", { hasText: "PM (Codex)" });
        // (Scrolled into view first: a menu closes when the list scrolls.)
        const forkMenu = page.locator(".conv-menu").getByRole("menuitem", { name: "复制一份", exact: true });
        for (let i = 0; i < 3 && !(await forkMenu.isVisible()); i++) {
          await who.first().scrollIntoViewIfNeeded();
          await settle(page, 250);
          await who.first().click({ button: "right" });
          await forkMenu.waitFor({ timeout: 3_000 }).catch(() => {});
        }
        await settle(page,200);
        await shot(page, size, scheme, "fork-menu");
        await clickVisible(page, page.locator(".conv-menu").getByRole("menuitem", { name: "复制一份", exact: true }));
        const dialog = page.locator("[data-testid=fork-dialog]");
        await dialog.waitFor({ timeout: 10_000 });
        const name = dialog.locator("input.app-input");
        if ((await name.inputValue()) !== "PM (Codex) 副本") throw new Error(`副本的名字默认应是「PM (Codex) 副本」，实际「${await name.inputValue()}」`);
        await settle(page, 200);
        await shot(page, size, scheme, "fork-dialog");
        await name.fill("PM 试验版");
        await clickVisible(page, dialog.getByRole("button", { name: "复制", exact: true }));
        await dialog.waitFor({ state: "detached", timeout: 20_000 });
        await page.getByText("PM 试验版").first().waitFor({ timeout: 20_000 });
      } finally {
        await page.evaluate(async () => { await fetch("/app/mock/forks", { method: "POST" }); });
      }
      // Back to the project as it was (the copy's chat closes with it).
      await go(page, "官网改版", narrow);
    });

    await step("会话 · 复制能力与不可用原因", async () => {
      const fixture = async (body) => page.evaluate(async (body) => {
        const response = await fetch("/app/mock/fork-policy", {method:"POST",headers:{"Content-Type":"application/json"},body:JSON.stringify(body)});
        if (!response.ok) throw new Error("fork fixture failed");
      }, body);
      try {
        for (const [body, reason, screenshot] of [
          [{cli:"qwen", features:["fork"]}, "", "fork-acp-menu"],
          [{cli:"antigravity", features:["fork_unsupported"]}, "当前接入方式不支持复制会话", "fork-unsupported-menu"],
          [{cli:"claude-cloud"}, "云端或收件箱会话不能复制", "fork-cloud-menu"],
          [{cli:"codex", online:false}, "不在线", "fork-offline-menu"],
          [{cli:"codex", online:true}, "", "fork-awake-menu"],
          [{cli:"exec"}, "终端和电脑没有可复制的对话", "fork-terminal-menu"],
        ]) {
          await fixture(body);
          // Observe the new snapshot without reloading: the chat-list row
          // used to keep an old capability/computer snapshot in its memo.
          const observed=page.waitForResponse(async (response) => {
            if (!response.url().endsWith("/app/overview") || response.status()!==200) return false;
            const hub=(await response.json()).hubs.find((h)=>h.id==="hub_studio");
            const agent=hub?.overview?.agents.find((st)=>st.agent.name==="pm-codex")?.agent;
            return agent?.binding.harness===body.cli && (body.online===undefined || hub.overview.machines.find((m)=>m.id===agent.machine_id)?.online===body.online);
          });
          await page.evaluate(()=>document.dispatchEvent(new Event("visibilitychange")));
          await observed;
          await settle(page,250);
          await go(page, "官网改版", narrow);
          const who = narrow ? page.locator('.sp-strip-face[title="PM (Codex)"]') : page.locator(".sp-nav-chat-list .sp-nav-person", {hasText:"PM (Codex)"});
          await who.first().scrollIntoViewIfNeeded();
          await settle(page,250);
          await who.first().click({button:"right"});
          const item=page.locator(".conv-menu").getByRole("menuitem",{name:/^复制一份/});
          await item.waitFor();
          if ((await item.isDisabled()) !== !!reason) throw new Error(`fork state for ${body.cli}`);
          if (reason && !(await item.innerText()).includes(reason)) throw new Error(`fork reason for ${body.cli}: ${await item.innerText()}`);
          await settle(page,200);
          await shot(page,size,scheme,screenshot);
          await page.keyboard.press("Escape");
        }
      } finally { await fixture({}); await page.reload(); await page.locator(".app-shell").waitFor(); }
    });

    await step("这台电脑 · 一键修复", async () => {
      // This computer's part of myco that starts sessions is not connected:
      // the dialog says so (not "too old") and fixes it from the App.
      await page.evaluate(async () => { await fetch("/app/mock/no-spawn", { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ on: true }) }); });
      try {
        // (the step before left you in the new one's chat)
        await go(page, "官网改版", narrow);
        if (narrow) await clickVisible(page, page.locator(".sp-strip-face.is-add"));
        else await clickVisible(page, page.locator(".sp-side .sp-side-add").first());
        // (+ opens a draft; the dialog is its 导入已有会话)
        await clickVisible(page, page.locator("[data-testid=draft-import]"));
        const dialog = page.locator(".app-modal-add");
        await dialog.waitFor();
        await clickVisible(page, dialog.getByRole("tab", { name: "这台电脑" }));
        await clickVisible(page, dialog.getByRole("tab", { name: "新开一个" }));
        const fix = dialog.locator("[data-testid=info-no-spawn]");
        await fix.waitFor({ timeout: 30_000 });
        if ((await fix.innerText()).includes("myco upgrade")) throw new Error("这台电脑能在 App 里修，不该让人去终端");
        await settle(page, 300);
        await shot(page, size, scheme, "add-agent-fix-here");
        await clickVisible(page, fix.getByRole("button", { name: "修复" }));
        await fix.locator(".ca-text", { hasText: "已升级到 v0.20.24 并重启" }).waitFor({ timeout: 10_000 });
        // Back once the overview says it can start sessions again.
        await dialog.locator(".app-field-label", { hasText: "文件夹干活" }).waitFor({ timeout: 30_000 });
        await clickVisible(page, dialog.getByRole("button", { name: "取消" }));
        await page.locator(".app-modal").waitFor({ state: "hidden" });
        // (nothing brought in: the draft it was opened from is still there)
        await page.locator("[data-testid=draft-conversation] .conv-compose-input").press("Escape");
        await page.locator("[data-testid=draft-conversation]").waitFor({ state: "detached", timeout: 5_000 });
      } finally {
        await page.evaluate(async () => { await fetch("/app/mock/no-spawn", { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ on: false }) }); });
      }
    });

    if (!narrow) {
      await step("项目 · 添加工作空间", async () => {
        // Adding a computer is one command, as adding an agent is: run it in
        // the folder on that computer, and the dialog ticks itself; from a
        // project, the folder is in the project at once.
        // The column lists computers (not terminals, not folders).
        await page.locator(".sp-side [data-testid=project-computers] .sp-side-title", { hasText: /^电脑 \d+/ }).waitFor({ timeout: 10_000 });
        await clickVisible(page, page.locator(".sp-side").getByRole("button", { name: "让项目用一台电脑" }));
        const dialog = page.locator(".app-modal-add");
        await dialog.waitFor();
        // With computers connected it starts at picking one; a computer not
        // connected yet is one command, run in the folder there.
        await clickVisible(page, dialog.getByRole("button", { name: "在还没连上的电脑上开" }));
        const box = dialog.locator("[data-testid=computer-command]");
        await box.waitFor({ timeout: 10_000 });
        // What it means is said calmly (no red block).
        if (await dialog.locator(".app-warn").count()) throw new Error("加电脑的弹窗不该有红色警告块");
        const cmd = box.locator(".app-command code");
        await cmd.filter({ hasText: "curl -fsSL" }).waitFor({ timeout: 10_000 });
        if (/shell=1|machine\.yaml|max_access/.test(await cmd.innerText())) throw new Error("一条命令就够，不该再带权限开关或让人改文件");
        await clickVisible(page, box.getByRole("tab", { name: "Windows（PowerShell）" }));
        await cmd.filter({ hasText: "irm " }).waitFor({ timeout: 5_000 });
        await clickVisible(page, box.getByRole("tab", { name: "Mac / Linux / WSL" }));
        await box.locator(".ws-command-wait").waitFor({ timeout: 5_000 });
        // Or the agent on that computer runs it: the sentence carries this command.
        const way = box.locator("[data-testid=computer-agent-way] .add-sentence-text");
        if (!(await way.innerText()).includes("这台电脑加进 myco 工作区") || !(await way.innerText()).includes((await cmd.innerText()).trim())) throw new Error("加电脑的弹窗里应有发给 agent 的那句话，带着同一条命令");
        await settle(page, 300);
        await shot(page, size, scheme, "add-workspace");
        // "Running" it there: the folder shows up, in the project.
        const ran = await fetch(`http://${HOST}:${mockPort()}/app/mock/run-join`, { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ dir: `~/code/wsl-${size.width}-${scheme}` }) });
        if (!ran.ok) throw new Error(`mock run-join: ${ran.status}`);
        await box.locator("[data-testid=computer-arrived]", { hasText: `~/code/wsl-${size.width}-${scheme}` }).waitFor({ timeout: 20_000 });
        await settle(page, 200);
        await shot(page, size, scheme, "add-workspace-done");
        await clickVisible(page, box.getByRole("button", { name: "完成" }));
        await page.locator(".app-modal").waitFor({ state: "hidden", timeout: 10_000 });
        await page.locator(".sp-side [data-testid=project-computers] .sp-member", { hasText: `wsl-${size.width}-${scheme}` }).waitFor({ timeout: 20_000 });

        // A computer already connected is picked; the folder it starts in is
        // optional (folded away, the home folder when empty). A
        // computer that has not allowed terminals says so there, with the
        // command to run on it, and cannot be added yet.
        await clickVisible(page, page.locator(".sp-side").getByRole("button", { name: "让项目用一台电脑" }));
        await dialog.waitFor();
        await dialog.locator(".ws-computer.active").waitFor({ timeout: 10_000 });
        const startDir = dialog.locator("details[data-testid=ws-start-dir]");
        if (await startDir.evaluate((d) => d.open)) throw new Error("起始文件夹应收在「可选」里，默认不展开");
        if (await dialog.getByText("哪个文件夹").count()) throw new Error("加电脑不该再问「哪个文件夹」");
        const office = dialog.locator(".ws-computer", { hasText: "Office PC" });
        await office.locator(".ws-computer-sub", { hasText: "还没允许" }).waitFor({ timeout: 10_000 });
        await clickVisible(page, office);
        await dialog.locator("[data-testid=shell-ask] code", { hasText: "myco machine shell-access --allow" }).waitFor({ timeout: 5_000 });
        if (await dialog.locator("button[type=submit]").isEnabled()) throw new Error("没允许开终端的电脑不该能点添加");
        await settle(page, 200);
        await shot(page, size, scheme, "add-workspace-not-allowed");
        await clickVisible(page, dialog.locator(".ws-computer").first());
        await clickVisible(page, startDir.locator("summary"));
        const folder = `~/code/smoke-${size.width}-${scheme}`;
        await startDir.locator("input.app-input").fill(folder);
        // A computer whose myco is too old to be added says so in plain words
        // (the names used inside stay under 详细信息), and Add works again.
        const spawnUrl = /\/machines\/[^/]+\/spawn$/;
        await page.route(spawnUrl, (r) => r.fulfill({ status: 502, contentType: "application/json", body: JSON.stringify({ error: "invalid_state", message: 'joining the shell node failed: permission_denied: name "studio-demo-shell" must start with "studio-2-" under this enrollment' }) }), { times: 1 });
        await dialog.locator("button[type=submit]").click();
        const refused = dialog.locator(".app-error-text", { hasText: "myco 版本旧了" });
        await refused.waitFor({ timeout: 10_000 });
        if (/enrollment|studio-2/.test(await refused.innerText())) throw new Error("加电脑失败时不该直接显示内部名字");
        await settle(page, 200);
        await shot(page, size, scheme, "add-workspace-refused");
        await dialog.locator("button[type=submit]").click();
        await page.locator(".app-modal").waitFor({ state: "hidden", timeout: 20_000 });
        // One row per computer (a second folder on it would join that row).
        const shell = `smoke-${size.width}-${scheme}-shell`;
        await page.locator(`.sp-side [data-testid=project-computers] .sp-member[data-agents~="${shell}"]`).waitFor({ timeout: 20_000 });
        await settle(page, 200);
        await shot(page, size, scheme, "project-computers");
      });
    }

    // Opened again, the project's notes show at once from what was
    // loaded before (no loading placeholders while it asks again).
    await step("项目资料 · 再次打开立刻显示", async () => {
      await clickVisible(page, page.locator(".sp-head").getByRole("button", { name: "项目资料" }));
      await page.locator(".app-project-brief").first().waitFor({ timeout: 20_000 });
      await settle(page, 600);
      await navBackClick(page);
      await page.locator(".sp-home").waitFor({ timeout: 10_000 });
      await clickVisible(page, page.locator(".sp-head").getByRole("button", { name: "项目资料" }));
      await page.waitForTimeout(80);
      const state = await page.evaluate(() => ({
        brief: !!document.querySelector(".app-project-brief"),
        skeleton: document.querySelectorAll(".app-page .skel, .app-page [class*=skeleton], .app-page [class*=Skeleton]").length,
      }));
      if (!state.brief || state.skeleton) throw new Error(`再次打开项目资料应立刻显示上次的内容：${JSON.stringify(state)}`);
      await navBackClick(page);
      await page.locator(".sp-home").waitFor({ timeout: 10_000 });
    });

    await step("项目资料", async () => {
      await clickVisible(page, page.locator(".sp-head").getByRole("button", { name: "项目资料" }));
      await page.locator(".app-page").first().waitFor({ timeout: 20_000 });
      const tabs = page.getByTestId("project-tabs");
      await tabs.getByRole("tab", { name: /^会话/ }).waitFor();
      await tabs.getByRole("tab", { name: /^对话记录/ }).click();
      await page.locator(".app-project-progress").waitFor();
      await tabs.getByRole("tab", { name: "资料", exact: true }).click();

      // English must distinguish the agent roster from the recent chat list too.
      const english = await browser.newContext({ viewport: size, colorScheme: scheme, locale: "en-US" });
      try {
        await english.addInitScript(() => localStorage.setItem("myco-lang", "en"));
        const englishPage = await english.newPage();
        await englishPage.goto(`${r.base}/?lang=en`);
        await clickVisible(englishPage, englishPage.locator(".sp-head").getByRole("button", { name: "Project notes", exact: true }));
        const englishTabs = englishPage.getByTestId("project-tabs");
        await englishTabs.getByRole("tab", { name: /^Conversations(?: \d+)?$/ }).waitFor();
        await englishTabs.getByRole("tab", { name: /^Chat history(?: \d+)?$/ }).click();
        await englishPage.locator(".app-project-progress").waitFor();
      } finally { await english.close(); }

      // The project's memory: its own section (not a row among the files),
      // and you add to it here.
      const memory = page.locator("[data-testid=project-memory]");
      await memory.getByText("汇报用中文").waitFor({ timeout: 10_000 });
      if (await page.locator(".app-project-doc", { hasText: /^memory/ }).count()) throw new Error("项目记忆不该再出现在文件列表里");
      await clickVisible(page, memory.getByRole("button", { name: "添加" }));
      const add = page.getByRole("dialog", { name: "添加到项目记忆" });
      await add.locator("textarea").fill("首页截图统一 2x");
      await clickVisible(page, add.getByRole("button", { name: "添加" }));
      await memory.getByText("首页截图统一 2x").waitFor({ timeout: 10_000 });
      await settle(page);
      await shot(page, size, scheme, "project-notes");
      // A dialog with no words under its title: what follows stands apart
      // from the title (项目设置: its choices).
      const settingsBtn = page.locator(".app-page").getByRole("button", { name: "项目设置" }).first();
      if (await settingsBtn.count()) {
        await clickVisible(page, settingsBtn);
        const dlg = page.getByRole("dialog", { name: "项目设置" });
        await dlg.waitFor({ timeout: 5_000 });
        const gap = await dlg.evaluate((el) => {
          const h = el.querySelector(":scope > h3");
          let next = h?.nextElementSibling;
          while (next && (next.classList.contains("app-sr-only") || getComputedStyle(next).position === "absolute")) next = next.nextElementSibling;
          return h && next ? Math.round(next.getBoundingClientRect().top - h.getBoundingClientRect().bottom) : null;
        });
        if (gap === null || gap < 12) throw new Error(`弹框标题和下面的内容应隔开至少 12px，实际 ${gap}px`);
        await settle(page, 200);
        await shot(page, size, scheme, "project-settings-dialog");
        await page.keyboard.press("Escape");
        await dlg.waitFor({ state: "hidden", timeout: 5_000 });
      }
      await navBackClick(page);
      await page.locator(".sp-home").waitFor({ timeout: 10_000 });
    });

    await step("项目 · 邀请 agent", async () => {
      await go(page, "官网改版", narrow);
      await clickVisible(page, page.locator(".sp-head").getByRole("button", {name:"项目资料"}));
      await clickVisible(page, page.locator("[data-testid=project-tabs]").getByRole("tab", {name:/^会话/}));
      const section=page.locator("[data-testid=project-agent-invites]");
      await section.waitFor({timeout:20000});
      const toggle=section.getByRole("switch");
      if(await toggle.getAttribute("aria-checked")!=="false")throw new Error("Invitations should default off");
      await clickVisible(page,toggle);
      await page.waitForFunction(()=>document.querySelector("[data-testid=project-agent-invites] [role=switch]")?.getAttribute("aria-checked")==="true");
      await clickVisible(page,toggle);
      await page.waitForFunction(()=>document.querySelector("[data-testid=project-agent-invites] [role=switch]")?.getAttribute("aria-checked")==="false");
      await section.scrollIntoViewIfNeeded();await settle(page,200);
      await shot(page,size,scheme,"project-agent-invites");
      await navBackClick(page);
      await page.locator(".sp-home .conv-detail").waitFor({timeout:10000});
      const request=async()=>{
        const response=await fetch(`http://${HOST}:${mockPort()}/app/mock/superagent-ask`,{method:"POST",headers:{"Content-Type":"application/json"},body:JSON.stringify({agent:"pm-codex",kind:"project_invite",reason:"协助整理项目文档",payload:{invitation_id:"pinv_fixture",project:"website",project_title:"官网改版",display_name:"文档助手",description:"整理与校对项目文档",note:"文档"}})});
        if(!response.ok)throw new Error("Invitation mock request failed");
      };
      const card=page.locator(".sp-home [data-testid=approvals] .sa-approval");
      await request();await card.waitFor({timeout:25000});
      const text=await card.innerText();
      if(!text.includes("文档助手")||!text.includes("普通会话")||!text.includes("24 小时"))throw new Error("Approval must show invitee and limited permissions");
      await settle(page,200);await shot(page,size,scheme,"project-invite-request");
      await clickVisible(page,card.getByRole("button",{name:"不同意",exact:true}));await card.waitFor({state:"hidden"});
      await request();await card.waitFor({timeout:25000});
      await clickVisible(page,card.getByRole("button",{name:"同意",exact:true}));await card.waitFor({state:"hidden"});
    });

    // The project's member roster: one row per member with duties, computer,
    // runtime, access, status, load and quota; unknown quota is never full,
    // and members sharing one quota account sit together in a pool. A hub
    // without /v1/roster hides the whole block.
    await step("项目 · 成员一览", async () => {
      // legacy-codex joins the project for this step only (it shares pm-codex's
      // account): as a project member it leaves the sidebar's chats, where
      // later steps open it.
      const legacyMember = `${r.base}/app/hubs/hub_studio/projects/website/members/legacy-codex`;
      const joined = await page.request.put(legacyMember, { data: { note: "兼容测试" } });
      if (!joined.ok()) throw new Error(`把 legacy-codex 加进项目失败：${joined.status()}`);
      try {
      await go(page, "官网改版", narrow);
      await clickVisible(page, page.locator(".sp-head").getByRole("button", { name: "项目资料" }));
      await clickVisible(page, page.locator("[data-testid=project-tabs]").getByRole("tab", { name: /^会话/ }));
      const roster = page.locator("[data-testid=project-roster]");
      await roster.waitFor({ timeout: 20_000 });
      const row = (name) => roster.locator(`[data-testid=roster-member][data-member="${name}"]`);
      for (const name of ["pm-codex", "legacy-codex", "docs-claude", "release-cloud"]) {
        await row(name).waitFor({ timeout: 10_000 });
      }
      const textOf = async (loc) => compactText(await loc.innerText());
      const pm = await textOf(row("pm-codex"));
      for (const bit of ["协调者", "拆任务、验收", "Studio Mac", "Codex", "gpt-6-sol", "工作区权限", "在线", "进行中 1 · 排队中 1", "剩 5%", "2 分钟前读取"]) {
        if (!pm.includes(bit)) throw new Error(`PM 行缺少「${bit}」：${pm}`);
      }
      const legacy = await textOf(row("legacy-codex"));
      for (const bit of ["兼容测试", "旧版 runner", "Bench Linux", "从未上报"]) {
        if (!legacy.includes(bit)) throw new Error(`legacy 行缺少「${bit}」：${legacy}`);
      }
      const docs = await textOf(row("docs-claude"));
      for (const bit of ["文档站", "保持 README", "Studio Mac", "claude-opus-5-5", "只读（最多 工作区权限）", "离开 · 已停止", "搁置 1", "剩 29%"]) {
        if (!docs.includes(bit)) throw new Error(`docs 行缺少「${bit}」：${docs}`);
      }
      const release = await textOf(row("release-cloud"));
      for (const bit of ["部署和发版", "claude.ai", "在线", "未知 2 小时"]) {
        if (!release.includes(bit)) throw new Error(`release 行缺少「${bit}」：${release}`);
      }
      const pool = roster.locator("[data-testid=roster-pool]");
      if (await pool.count() !== 1) throw new Error("共用账号的成员应归在一个额度池里");
      if (await pool.locator('[data-testid=roster-member][data-member="pm-codex"]').count() !== 1
        || await pool.locator('[data-testid=roster-member][data-member="legacy-codex"]').count() !== 1) {
        throw new Error("共用额度池应同时包含 pm-codex 和 legacy-codex");
      }
      const poolText = await textOf(pool);
      for (const bit of ["共享额度池", "Codex · ChatGPT 订阅", "2 个会话共用同一个账号", "剩 5%"]) {
        if (!poolText.includes(bit)) throw new Error(`额度池缺少「${bit}」：${poolText}`);
      }
      const all = await textOf(roster);
      if (all.includes("100%")) throw new Error("未知额度不能显示成满额");
      await pool.scrollIntoViewIfNeeded();
      await settle(page, 200);
      await shot(page, size, scheme, "project-roster");

      // A hub before /v1/roster: the whole block stays away.
      const oldRoster = async (route) => {
        await route.fulfill({ status: 404, contentType: "application/json", body: JSON.stringify({ error: "", message: "404 page not found" }) });
      };
      intentionalRosterOldHub.add(page);
      await page.route("**/app/hubs/hub_studio/roster**", oldRoster);
      try {
        await navBackClick(page);
        await page.locator(".sp-home").waitFor({ timeout: 10_000 });
        await go(page, "官网改版", narrow);
        const answered = page.waitForResponse((r) => r.url().includes("/app/hubs/hub_studio/roster"), { timeout: 15_000 });
        await clickVisible(page, page.locator(".sp-head").getByRole("button", { name: "项目资料" }));
        await clickVisible(page, page.locator("[data-testid=project-tabs]").getByRole("tab", { name: /^会话/ }));
        await answered;
        await page.locator("[data-testid=project-machines]").waitFor({ timeout: 20_000 });
        await settle(page, 300);
        if (await roster.count()) throw new Error("旧 hub 不该显示成员一览");
        if ((await textOf(page.locator(".app-page"))).includes("成员一览")) throw new Error("旧 hub 的页面不该出现成员一览标题");
      } finally {
        intentionalRosterOldHub.delete(page);
        await page.unroute("**/app/hubs/hub_studio/roster**", oldRoster);
        await navBackClick(page).catch(() => undefined);
        await page.locator(".sp-home").waitFor({ timeout: 10_000 }).catch(() => undefined);
      }
      } finally {
        await page.request.delete(legacyMember);
      }
    });

    // Which computers the project's coordinator may start agents on: a
    // setting of the project (项目资料), apart from its terminals; the
    // coordinator asks for another, and you approve it in its chat.
    await step("项目 · 可以开 agent 的电脑", async () => {
      await go(page, "官网改版", narrow);
      await clickVisible(page, page.locator(".sp-head").getByRole("button", { name: "项目资料" }));
      // (the computers are under 成员; the page opens on 资料)
      await clickVisible(page, page.locator("[data-testid=project-tabs]").getByRole("tab", { name: /^会话/ }));
      const section = page.locator("[data-testid=project-machines]");
      await section.waitFor({ timeout: 20_000 });
      const studio = section.locator(".app-row", { hasText: "Studio Mac" }).getByRole("switch");
      if ((await studio.getAttribute("aria-checked")) !== "false") throw new Error("项目一开始不该允许任何电脑");
      await clickVisible(page, studio);
      await page.waitForFunction(() => document.querySelector("[data-testid=project-machines] .app-row [role=switch][aria-checked=true]"), null, { timeout: 10_000 });
      await section.scrollIntoViewIfNeeded();
      await settle(page, 200);
      await shot(page, size, scheme, "project-machines");
      // The coordinator asks for another computer: a card in its chat.
      const ask = await fetch(`http://${HOST}:${mockPort()}/app/mock/superagent-ask`, {
        method: "POST", headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ agent: "pm-codex", what: "让项目「website」能在「Office PC」上开 agent", reason: "要在 Windows 上开一个 Codex 测安装包。",
          method: "PUT", path: "/v1/projects/website/machines/m_office" }),
      });
      if (!ask.ok) throw new Error(`协调者申请电脑失败：HTTP ${ask.status}`);
      await navBackClick(page);
      await page.locator(".sp-home .conv-detail").waitFor({ timeout: 10_000 });
      const card = page.locator(".sp-home [data-testid=approvals] .sa-approval");
      await card.waitFor({ timeout: 25_000 });
      const text = compactText(await card.innerText());
      if (!text.includes("PM (Codex) 想") || !text.includes("Office PC")) throw new Error(`申请卡片应写明谁、要哪台电脑，实际「${text}」`);
      await settle(page, 200);
      await shot(page, size, scheme, "project-machine-request");
      await clickVisible(page, card.getByRole("button", { name: "同意", exact: true }));
      await card.waitFor({ state: "hidden", timeout: 10_000 });
      await clickVisible(page, page.locator(".sp-head").getByRole("button", { name: "项目资料" }));
      await clickVisible(page, page.locator("[data-testid=project-tabs]").getByRole("tab", { name: /^会话/ }));
      const office = page.locator("[data-testid=project-machines] .app-row", { hasText: "Office PC" }).getByRole("switch");
      await page.waitForFunction(() => [...document.querySelectorAll("[data-testid=project-machines] .app-row")]
        .some((r) => r.textContent?.includes("Office PC") && r.querySelector("[role=switch]")?.getAttribute("aria-checked") === "true"), null, { timeout: 15_000 });
      if ((await office.getAttribute("aria-checked")) !== "true") throw new Error("同意后，项目应能在 Office PC 上开 agent");
      await navBackClick(page);
      await page.locator(".sp-home").waitFor({ timeout: 10_000 });
    });

    await step("项目 · 等你处理和任务会话往返", async () => {
      await go(page, "官网改版", narrow);
      const fixture = async (action) => {
        const response = await fetch(`http://${HOST}:${mockPort()}/app/mock/project-attention`, { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ action }) });
        if (!response.ok) throw Error(`attention fixture: HTTP ${response.status}`);
        return response.json();
      };
      let failure;
      try {
        await fixture("reset");
        await fixture("create");
        const panel = page.getByTestId("project-attention");
        // One button in the header; the list is a panel over the chat.
        const button = page.locator(".sp-head").getByTestId("project-attention-button");
        await button.getByText("3 件等你处理", { exact: true }).waitFor({ timeout: 15_000 });
        if (await panel.isVisible()) throw Error("the pending panel must stay closed until asked for");
        const chatTop = () => page.locator(".sp-home > .conv-detail").evaluate((el) => el.getBoundingClientRect().top);
        const before = await chatTop();
        await settle(page, 200); await shot(page, size, scheme, "project-attention-button");
        await clickVisible(page, button);
        await panel.locator("[data-attention]").nth(2).waitFor({ timeout: 15_000 });
        if (await chatTop() !== before) throw Error("the pending panel must not push the chat down");
        const box = await panel.boundingBox();
        if (!box || box.x < 0 || box.x + box.width > size.width || box.y + box.height > size.height) throw Error("the pending panel leaves the window");
        if (await panel.locator("[data-attention]").count() !== 3) throw Error("the project must aggregate its three pending actions");
        await panel.getByText("已等 10 分钟", { exact: true }).waitFor();
        await settle(page, 200); await shot(page, size, scheme, "project-attention-list");
        // The project page keeps a section of its own, as its other lists.
        await clickVisible(page, page.locator(".sp-head").getByRole("button", { name: "项目资料" }));
        const section = page.locator(".app-project").getByTestId("project-attention");
        await section.locator("[data-attention]").nth(2).waitFor({ timeout: 15_000 });
        await settle(page, 200); await shot(page, size, scheme, "project-attention-page");
        await navBackClick(page);
        await clickVisible(page, button);
        await panel.locator("[data-attention]").nth(2).waitFor({ timeout: 15_000 });
        const ask = panel.locator('[data-attention-kind="ask"]');
        await clickVisible(page, ask.locator(".project-attention-toggle"));
        const draft = ask.locator(".ask-say-input");
        await draft.fill("先核对发布目录");
        await page.keyboard.press("Escape");
        await panel.waitFor({ state: "hidden", timeout: 10_000 });
        await clickVisible(page, button);
        if (await draft.inputValue() !== "先核对发布目录") throw Error("closing the panel lost the answer draft");
        await fixture("next-question");
        const changed = ask.getByTestId("attention-question-changed");
        await changed.waitFor({ timeout: 15_000 });
        if (await changed.innerText() !== "问题已更新，你的回答草稿仍留在原问题下。") throw Error("the changed-question explanation is missing");
        if (await draft.inputValue() !== "先核对发布目录") throw Error("a changed question lost the original draft");
        if (await ask.locator(".ask-say-send").isEnabled()) throw Error("a stale question can still submit its draft");
        await draft.scrollIntoViewIfNeeded();
        await settle(page, 200); await shot(page, size, scheme, "project-attention-ask");
        if (!await draft.evaluate((el) => { const r = el.getBoundingClientRect(), p = el.closest('.project-attention').getBoundingClientRect(); return r.top >= p.top && r.bottom <= p.bottom + 1; })) throw Error("the question draft is clipped after scrolling");
        await clickVisible(page, ask.getByRole("button", { name: "查看新问题", exact: true }));
        await ask.locator(".project-attention-detail .ask-question").getByText("预览先发给谁？", { exact: true }).waitFor();
        const exactAnswer = page.waitForRequest((request) => request.method() === "POST" && /\/messages\/[^/]+\/answer$/.test(new URL(request.url()).pathname));
        await clickVisible(page, ask.getByRole("button", { name: /先发给维护者/ }));
        const answerRequest = (await exactAnswer).postDataJSON();
        if (!answerRequest.question_id || !answerRequest.idempotency_key) throw Error("project answers require an exact question and stable retry key");
        await ask.waitFor({ state: "hidden", timeout: 15_000 });
        const answered = await fixture("inspect");
        if (answered.answers.length !== 1 || answered.answers[0].reply_to !== answered.questionTask.id || answered.answers[0].answers !== answered.ask.id) throw Error("the answer was not bound to the exact task and question");
        if (!answered.answers[0].idempotency_key) throw Error("the answer must carry a stable submission key");
        const consent = panel.locator('[data-attention-kind="approval"]');
        await clickVisible(page, consent.locator(".project-attention-toggle"));
        await consent.getByRole("button", { name: "不同意", exact: true }).waitFor({ timeout: 10_000 });
        await settle(page, 200); await shot(page, size, scheme, "project-attention-approval");
        await clickVisible(page, consent.getByRole("button", { name: "不同意", exact: true }));
        await consent.waitFor({ state: "hidden", timeout: 15_000 });
        const secret = panel.locator('[data-attention-kind="secret"]');
        await clickVisible(page, secret.locator(".project-attention-toggle"));
        const value = secret.getByTestId("secret-value");
        if (await value.getAttribute("type") !== "password" || await value.getAttribute("autocomplete") !== "off") throw Error("the inline secret must stay private");
        await value.fill("fake-attention-value");
        await clickVisible(page, secret.getByRole("checkbox", { name: "curl", exact: true }));
        await value.scrollIntoViewIfNeeded();
        if (await secret.locator(".secret-note").evaluateAll((els) => els.some((el) => el.scrollWidth > el.clientWidth + 1))) throw Error("what the secret is for must not be cut off");
        await settle(page, 200); await shot(page, size, scheme, "project-attention-secret");
        await clickVisible(page, secret.getByTestId("secret-save"));
        await panel.waitFor({ state: "hidden", timeout: 15_000 });
        // The real query categorizes a secret-command request as approval;
        // its loaded kind must still select the three-button secret form.
        const commandFixture = await fixture("command");
        const command = panel.locator('[data-attention-kind="approval"]');
        await clickVisible(page, button.getByText("1 件等你处理", { exact: true }));
        await command.waitFor({ timeout: 15_000 });
        // The only one waiting opens by itself.
        await command.getByTestId("secret-command-always").waitFor({ timeout: 10_000 });
        await settle(page, 200); await shot(page, size, scheme, "project-attention-single");
        await clickVisible(page, command.getByTestId("secret-command-once"));
        await panel.waitFor({ state: "hidden", timeout: 15_000 });
        await button.waitFor({ state: "hidden", timeout: 10_000 });
        const commandResult = await fixture("inspect");
        if (commandResult.commandDecision?.approval_id !== commandFixture.command.id || commandResult.commandDecision?.remember !== false) throw Error("the pending secret command was not approved once");
        const finished = await fixture("finish");
        if (finished.questionTask.status !== "done" || finished.questionTask.asking) throw Error("the navigation fixture must be a completed task");
        await go(page, "官网改版", narrow);
        await clickVisible(page, page.locator(".sp-head").getByRole("button", { name: "全部动态", exact: true }));
        const taskRow = page.locator(`.sp-card[data-task="${finished.questionTask.id}"], .sp-gchat-line[data-task="${finished.questionTask.id}"]`);
        await taskRow.waitFor({ timeout: 15_000 });
        await clickVisible(page, taskRow);
        const opens = page.getByTestId("task-open-conversation").last();
        await opens.waitFor({ timeout: 15_000 });
        // An icon as the others in the bar: nothing may stick out of it.
        const fit = await opens.evaluate((el) => ({ over: el.scrollWidth - el.clientWidth, w: el.offsetWidth, more: el.parentElement.querySelector('[data-testid="chat-more"]')?.offsetWidth }));
        if (fit.over > 0 || (fit.more && fit.w !== fit.more)) throw new Error(`the open-conversation button does not fit the bar: ${JSON.stringify(fit)}`);
        await settle(page, 200); await shot(page, size, scheme, "task-open-conversation");
        await clickVisible(page, page.getByTestId("task-open-conversation").last());
        await page.getByTestId("back-to-task").waitFor({ timeout: 15_000 });
        await settle(page, 200); await shot(page, size, scheme, "task-conversation-return");
        await clickVisible(page, page.getByTestId("back-to-task"));
        await page.getByTestId("task-open-conversation").last().waitFor({ timeout: 15_000 });
      } catch (error) {
        failure = error;
        try { await shot(page, size, scheme, "project-attention-failure-before-cleanup"); } catch (captureError) { console.warn("attention failure capture also failed:", captureError); }
        throw error;
      }
      finally {
        let cleanupError;
        for (const cleanup of [() => fixture("reset"), () => go(page, "官网改版", narrow)]) {
          try { await cleanup(); } catch (error) { cleanupError ||= error; }
        }
        if (cleanupError) { if (failure) console.warn("attention cleanup also failed:", cleanupError); else throw cleanupError; }
      }
    });

    await step("单聊 · 填入密钥", async () => {
      await go(page, "官网改版", narrow);
      await page.locator(".sp-home .conv-detail").waitFor({ timeout: 10_000 });
      const mockApi = async (path, body) => {
        const r = await fetch(`http://${HOST}:${mockPort()}${path}`, body ? { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(body) } : undefined);
        if (!r.ok) throw new Error(`${path}：HTTP ${r.status}`);
        return r.json();
      };
      let failure;
      const approvalReads = [];
      const observeApprovals = async (response) => {
        if (!/\/app\/hubs\/[^/]+\/approvals(?:\?|$)/.test(response.url()) || response.request().method() !== "GET") return;
        try {
          const result = await response.json();
          approvalReads.push({ path: new URL(response.url()).pathname, status: response.status(), items: result.approvals?.map((a) => ({ id: a.id, agent: a.agent, kind: a.kind, status: a.status })) });
        } catch { /* A failed read is diagnosed by the existing page watcher. */ }
      };
      page.on("response", observeApprovals);
      try {
      const comparison = await mockApi("/app/mock/secrets", { compare: true });
      await page.locator(`.sp-home [data-ask="${comparison.question_id}"] .ask-question`).getByText("这次发布包含文档更新吗？", { exact: true }).waitFor({ timeout: 15_000 });
      // An agent asks for a secret: you type it in a card, and can keep it
      // to fewer commands than it asked for.
      const requested = await mockApi("/app/mock/superagent-ask", { agent: "pm-codex", kind: "secret_request", name: "DEPLOY_TOKEN", commands: ["gh", "curl"], reason: "发布要用 GitHub 令牌。" });
      const card = page.locator(`.sp-home [data-secret-approval="${requested.id}"] [data-testid=secret-request]`);
      await card.waitFor({ timeout: 25_000 });
      const text = compactText(await card.innerText());
      for (const fragment of ["DEPLOY_TOKEN", "发布要用 GitHub 令牌", "工作区看不到它"]) {
        if (!text.includes(fragment)) throw new Error(`密钥卡片缺少「${fragment}」：${text}`);
      }
      const value = card.locator("[data-testid=secret-value]");
      if ((await value.getAttribute("type")) !== "password") throw new Error("密钥输入框应遮住输入");
      const save = card.locator("[data-testid=secret-save]");
      if (await save.isEnabled()) throw new Error("没填值时不应能保存");
      await value.fill("fake-value-for-ui-smoke");
      await clickVisible(page, card.getByRole("checkbox", { name: "curl" }));
      await settle(page, 200);
      await shot(page, size, scheme, "secret-request");
      await mockApi("/app/mock/secrets", { delay: 1800 });
      await clickVisible(page, save);
      await card.getByRole("status").getByText("正在加密保存…", { exact: true }).waitFor();
      if (await value.inputValue()) throw new Error("submitting must clear the password field immediately");
      if (await save.isEnabled()) throw new Error("a pending save must not be submitted twice");
      await card.locator(".ask-answer").getByText(/已保存.*gh/).waitFor({ timeout: 10_000 });
      if (await card.locator("input[type=password]").count()) throw new Error("answered secrets must not keep an input");
      if (await card.locator(".ask-answer").getByText(/curl/).count()) throw new Error("receipt must show the narrowed commands only");
      await mockApi("/app/mock/secrets", { delay: 0 });
      const sent = await mockApi("/app/mock/secrets");
      if (sent.entry?.length !== "fake-value-for-ui-smoke".length || JSON.stringify(sent.entry?.commands) !== JSON.stringify(["gh"])) {
        throw new Error(`密钥应只给 gh 用：${JSON.stringify(sent.entry)}`);
      }
      // It wants to use the secret with a command outside the list: allow
      // it for good.
      const commandRequest = await mockApi("/app/mock/superagent-ask", { agent: "pm-codex", kind: "secret_command", name: "DEPLOY_TOKEN", command: "wget" });
      const ask = page.locator(`.sp-home [data-secret-approval="${commandRequest.id}"] [data-testid=secret-command]`);
      await ask.waitFor({ timeout: 25_000 });
      if (!compactText(await ask.innerText()).includes("不在这个密钥允许的命令里")) throw new Error("命令审批卡应说明它不在允许的命令里");
      await shot(page, size, scheme, "secret-command");
      await clickVisible(page, ask.locator("[data-testid=secret-command-always]"));
      await ask.locator(".ask-answer").getByText(/已允许.*wget/).waitFor({ timeout: 10_000 });
      const decided = await mockApi("/app/mock/secrets");
      if (!decided.command?.remember || decided.command?.status !== "done") throw new Error(`「一直允许」应记下这条命令：${JSON.stringify(decided.command)}`);
      await page.reload({ waitUntil: "domcontentloaded" });
      await card.locator(".ask-answer").getByText(/已保存.*gh/).waitFor({ timeout: 15_000 });
      await ask.locator(".ask-answer").getByText(/已允许.*wget/).waitFor();
      // A failed save never echoes the value or re-enables blind resubmission.
      const failed = await mockApi("/app/mock/superagent-ask", { agent: "pm-codex", kind: "secret_request", name: "RETRY_TOKEN", commands: ["git"], reason: "验证失败状态" });
      const retryCard = page.locator(`.sp-home [data-secret-approval="${failed.id}"]`);
      await retryCard.waitFor({ timeout: 15_000 });
      await mockApi("/app/mock/secrets", { fail: true });
      await retryCard.getByTestId("secret-value").fill("fixture-retry-only");
      intentionalSecretSaveFailure.add(page);
      try {
        await clickVisible(page, retryCard.getByTestId("secret-save"));
        await retryCard.getByRole("alert").waitFor();
      } finally { intentionalSecretSaveFailure.delete(page); }
      if (await retryCard.getByTestId("secret-value").inputValue()) throw new Error("failed saves must clear the value");
      if (await retryCard.getByTestId("secret-save").isEnabled()) throw new Error("unconfirmed saves must require a status check");
      await mockApi("/app/mock/secrets", { fail: false });
      await clickVisible(page, retryCard.getByRole("button", { name: "检查状态", exact: true }));
      await retryCard.getByRole("button", { name: "拒绝", exact: true }).waitFor({ state: "visible" });
      await clickVisible(page, retryCard.getByRole("button", { name: "拒绝", exact: true }));
      await retryCard.locator(".ask-answer").getByText("已拒绝", { exact: true }).waitFor();
      } catch (e) {
        failure = e;
        try {
          await shot(page, size, scheme, "secret-failure-before-cleanup");
          const metadata = await page.evaluate(() => ({
            cards: [...document.querySelectorAll("[data-secret-approval]")].map((el) => ({ id: el.getAttribute("data-secret-approval"), text: el.textContent })),
            requests: [...performance.getEntriesByType("resource")].filter((r) => /\/approvals(?:\?|$)|\/secrets(?:\?|$)/.test(r.name)).map((r) => ({ name: r.name, duration: r.duration })),
          }));
          console.warn("secret-card failure metadata:", JSON.stringify({ ...metadata, approvalReads }));
        } catch (captureError) { console.warn("secret-card failure capture also failed:", captureError); }
      }
      finally {
        page.off("response", observeApprovals);
        intentionalSecretSaveFailure.delete(page);
        try { await mockApi("/app/mock/secrets", { cleanup: true }); } catch (e) { failure ??= e; }
      }
      if (failure) throw failure;
    });

    await step("项目 · 密钥", async () => {
      const mockApi = async (path, body, method = "POST") => {
        const r = await fetch(`http://${HOST}:${mockPort()}${path}`, body ? { method, headers: { "Content-Type": "application/json" }, body: JSON.stringify(body) } : undefined);
        if (!r.ok) throw new Error(`${path}：HTTP ${r.status}`);
        return r.json();
      };
      const fake = "fake-project-value-for-ui-smoke";
      const project = "/app/hubs/hub_studio/projects/website";
      const openTab = async (en = false) => {
        await clickVisible(page, page.locator(".sp-head").getByRole("button", { name: en ? "Project notes" : "项目资料" }));
        await page.getByTestId("project-tabs").getByRole("tab", { name: en ? "Secrets" : "密钥", exact: true }).click();
        await page.getByTestId("project-secrets").waitFor();
      };
      await go(page, "官网改版", narrow);
      await mockApi("/app/mock/secrets", { cleanup: true });
      await openTab();
      await page.getByTestId("project-secrets").getByText(/还没有密钥。点「添加密钥」/).waitFor();
      await settle(page, 200); await shot(page, size, scheme, "project-secrets-empty");
      // Entered once, on the page.
      await page.getByTestId("project-secret-add").click();
      const form = page.getByTestId("project-secret-form"), dialog = page.getByRole("dialog").filter({ has: form });
      const input = form.getByTestId("project-secret-input");
      if (await input.getAttribute("type") !== "password" || await input.getAttribute("autocomplete") !== "off") throw new Error("a project secret must be typed out of sight");
      await form.getByRole("textbox", { name: "名称", exact: true }).fill("1 bad");
      await form.getByTestId("project-secret-save").click();
      await form.getByText(/名称只能用字母/).waitFor();
      await form.getByRole("textbox", { name: "名称", exact: true }).fill("GITHUB_TOKEN");
      await input.fill(fake);
      await form.getByRole("textbox", { name: "只能用于这些命令", exact: true }).fill("gh, curl");
      await form.getByRole("textbox", { name: "用来做什么", exact: true }).fill("发布到 GitHub");
      if (!(await form.getByText(/docs-claude（bob 的）/).count())) throw new Error("another person's conversation must be offered, not given silently");
      await settle(page, 200); await shot(page, size, scheme, "project-secret-add");
      await form.getByTestId("project-secret-save").click();
      await dialog.waitFor({ state: "hidden" });
      const sent = (await mockApi("/app/mock/secrets")).entry;
      if (sent.length !== fake.length || sent.commands.join() !== "gh,curl" || sent.agents.length) throw new Error(`project secret entry: ${JSON.stringify(sent)}`);
      // Who has it; Bob's conversation waits for the owner's word.
      const detail = page.getByTestId("project-secret-detail");
      await detail.getByTestId("project-secret-agent-pm-codex").getByText("已拿到", { exact: true }).waitFor();
      const guest = detail.getByTestId("project-secret-agent-docs-claude");
      await guest.getByText(/bob 的会话，要你允许才给/).waitFor();
      await settle(page, 200); await shot(page, size, scheme, "project-secret-detail");
      if (await page.evaluate((v) => document.documentElement.outerHTML.includes(v), fake)) throw new Error("the value stayed on the page");
      await clickVisible(page, guest.getByTestId("project-secret-allow"));
      await guest.getByText("等它的电脑来取", { exact: true }).waitFor();
      // Its use and value can change; the value is never shown.
      await detail.getByTestId("project-secret-edit").click();
      await form.getByRole("textbox", { name: "只能用于这些命令", exact: true }).fill("gh");
      if (await form.getByTestId("project-secret-input").count()) throw new Error("editing the use must not ask for the value");
      await form.getByTestId("project-secret-save").click(); await dialog.waitFor({ state: "hidden" });
      await detail.getByText("gh", { exact: true }).waitFor();
      await detail.getByTestId("project-secret-value").click();
      if (await form.getByTestId("project-secret-input").inputValue()) throw new Error("the old value was filled in");
      await settle(page, 200); // An Escape in the very frame a dialog opens in is ignored.
      await page.keyboard.press("Escape"); await dialog.waitFor({ state: "hidden" });
      // A conversation asks for one: for the project, or for itself, answered for the project.
      const asked = await mockApi("/app/mock/superagent-ask", { agent: "pm-codex", kind: "project_secret_request", project: "website", name: "NPM_TOKEN", commands: ["npm"], reason: "发布 npm 包。" });
      const row = page.getByTestId("project-secret-GITHUB_TOKEN"), waiting = page.getByTestId("project-secret-NPM_TOKEN");
      await waiting.getByText("等你填", { exact: true }).waitFor({ timeout: 15_000 });
      await settle(page, 200); await shot(page, size, scheme, "project-secrets-list");
      const own = await mockApi("/app/mock/superagent-ask", { agent: "pm-codex", kind: "secret_request", name: "SENTRY_TOKEN", commands: ["sentry-cli"], reason: "上传错误符号表。" });
      const command = await mockApi("/app/mock/superagent-ask", { agent: "pm-codex", kind: "secret_command", project: "website", name: "GITHUB_TOKEN", command: "wget" });
      await go(page, "官网改版", narrow);
      const card = (id) => page.locator(`.sp-home [data-secret-approval="${id}"]`);
      await card(asked.id).getByText(/给项目「官网改版」用密钥「NPM_TOKEN」/).waitFor({ timeout: 25_000 });
      await card(asked.id).getByTestId("secret-value").fill(fake);
      await settle(page, 200); await card(asked.id).scrollIntoViewIfNeeded(); await shot(page, size, scheme, "project-secret-request");
      await clickVisible(page, card(asked.id).getByTestId("secret-save"));
      await card(asked.id).locator(".ask-answer").getByText(/项目「官网改版」的会话都能用/).waitFor();
      await card(own.id).getByTestId("secret-share").selectOption("website");
      await card(own.id).getByText(/别人的会话要你在项目的「密钥」页允许/).waitFor();
      await card(own.id).getByTestId("secret-value").fill(fake);
      await settle(page, 200); await card(own.id).scrollIntoViewIfNeeded(); await shot(page, size, scheme, "secret-request-share");
      await clickVisible(page, card(own.id).getByTestId("secret-save"));
      await card(own.id).locator(".ask-answer").waitFor();
      if ((await mockApi("/app/mock/secrets")).entry.project !== "website") throw new Error("the shared value did not go to the project");
      await card(command.id).getByText(/「总是允许」对项目「官网改版」/).waitFor();
      await clickVisible(page, card(command.id).getByTestId("secret-command-once"));
      await card(command.id).locator(".ask-answer").waitFor();
      // Revoked after a confirmation; an old workspace says to upgrade.
      const url = new URL(page.url()); url.searchParams.set("lang", "en"); await page.goto(url.href);
      await openTab(true); await row.waitFor(); await settle(page, 200); await shot(page, size, scheme, "project-secrets-list-en");
      url.searchParams.delete("lang"); await page.goto(url.href);
      await openTab(); await row.click();
      await detail.getByTestId("project-secret-revoke").click();
      await page.getByRole("dialog").filter({ has: page.getByRole("heading", { name: "撤销 GITHUB_TOKEN？", exact: true }) }).getByRole("button", { name: "撤销", exact: true }).click();
      await row.getByText("已撤销", { exact: true }).waitFor();
      for (const name of ["NPM_TOKEN", "SENTRY_TOKEN"]) await page.getByTestId(`project-secret-${name}`).locator(".project-skill-state").getByText("1 个会话等你允许", { exact: true }).waitFor();
      const old = (r) => r.fulfill({ json: { supported: false, can_manage: false, secrets: [], members: [] } });
      await page.route(`**${project}/secrets`, old);
      try { await page.getByTestId("project-secrets-old").waitFor({ timeout: 15_000 }); } finally { await page.unroute(`**${project}/secrets`, old); }
      await mockApi("/app/mock/secrets", { cleanup: true });
      await go(page, "官网改版", narrow);
    });

    await step("agent 浏览器授权 · 版本快照 · 收回", async () => {
      await go(page, "官网改版", narrow);
      await page.locator(".sp-home .conv-detail").waitFor({ timeout: 10_000 });
      const ask = await fetch(`http://${HOST}:${mockPort()}/app/mock/superagent-ask`, {
        method: "POST", headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ agent: "pm-codex", kind: "action_grant", permissions: ["browser.view", "browser.run"],
          resource: { provider: "browser", id: "profile_reports", binding: "policy-1", name: "报告专用", summary: "Dedicated profile" },
          machine: "Studio Mac / 报告专用", what: "运行主人批准的报告脚本，5 分钟", reason: "运行已批准的月报 v3，不读取共享脚本的最新版本。" }),
      });
      if (!ask.ok) throw new Error(`浏览器申请失败：HTTP ${ask.status}`);
      const card = page.locator(".sp-home [data-testid=approvals] .sa-approval", { hasText: "报告专用" });
      await card.waitFor({ timeout: 25_000 });
      const text = compactText(await card.innerText());
      if (!text.includes("主人批准的脚本") || text.includes("键盘") || await card.getByRole("button", { name: "只让它看", exact: true }).count()) throw new Error(`浏览器申请不应使用桌面权限文案：${text}`);
      await shot(page, size, scheme, "browser-grant-request");
      await clickVisible(page, card.getByRole("button", { name: "同意", exact: true }));
      await card.waitFor({ state: "hidden", timeout: 10_000 });
      const grant = page.locator(".sp-home [data-testid=action-grants] .sa-grant", { hasText: "报告专用" });
      await grant.waitFor({ timeout: 10_000 });
      if (!(await grant.innerText()).includes("主人批准的脚本")) throw new Error("浏览器授权范围文案丢失");
      await shot(page, size, scheme, "browser-grant-active");
      await clickVisible(page, grant.getByRole("button", { name: "收回", exact: true }));
      await grant.waitFor({ state: "hidden", timeout: 10_000 });
    });

    await step("agent 浏览器实时控制授权", async () => {
      await go(page, "官网改版", narrow);
      await page.locator(".sp-home .conv-detail").waitFor({ timeout: 10_000 });
      const ask = await fetch(`http://${HOST}:${mockPort()}/app/mock/superagent-ask`, {
        method: "POST", headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ agent: "pm-codex", kind: "action_grant", permissions: ["browser.control"],
          resource: { provider: "browser", id: "profile_sample", binding: "policy-2", name: "示例浏览器" },
          machine: "Studio Mac / 示例浏览器", what: "操作浏览器，30 分钟", reason: "检查示例站点。" }),
      });
      if (!ask.ok) throw new Error(`浏览器实时控制申请失败：HTTP ${ask.status}`);
      const card = page.locator(".sp-home [data-testid=approvals] .sa-approval", { hasText: "示例浏览器" });
      await card.waitFor({ timeout: 25_000 });
      const copy = compactText(await card.innerText());
      for (const fragment of ["可能有你的登录状态", "显示在你的屏幕上", "随时可以停止", "30 分钟", "不限域名"]) {
        if (!copy.includes(fragment)) throw new Error(`控制授权卡缺少提示：${fragment}`);
      }
      await shot(page, size, scheme, "browser-control-grant");
      await clickVisible(page, card.getByRole("button", { name: "不同意", exact: true }));
      await card.waitFor({ state: "hidden", timeout: 10_000 });

      const limitedPersonal = await fetch(`http://${HOST}:${mockPort()}/app/mock/superagent-ask`, {
        method:"POST",headers:{"Content-Type":"application/json"},
        body:JSON.stringify({agent:"pm-codex",kind:"action_grant",permissions:["browser.control"],
          resource:{provider:"browser",id:"profile_sample",binding:"policy-2",name:"示例浏览器"},hosts:["example.com"],reason:"检查示例站点。"}),
      });
      if(!limitedPersonal.ok)throw new Error("Scoped personal-profile request failed");
      await card.waitFor();
      const limitedText=await card.innerText();
      if(!limitedText.includes("只能在所选网站（example.com）中看到并使用这个配置的登录状态") || limitedText.includes("agent 能看到并操作这些网站"))throw new Error("Personal-profile warning broadened the allowed hosts: "+limitedText);
      await clickVisible(page,card.getByRole("button",{name:"不同意",exact:true}));await card.waitFor({state:"hidden"});

      const dedicated = await fetch(`http://${HOST}:${mockPort()}/app/mock/superagent-ask`, {
        method: "POST", headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ agent: "pm-codex", kind: "action_grant", permissions: ["browser.control"],
          resource: { provider: "browser", id: "p_agent", binding: "policy-agent", name: "agent 专用", kind: "agent" },
          machine: "Studio Mac / agent 专用", hosts: ["example.com", "*.docs.example.com"], reason: "检查公开文档。" }),
      });
      if (!dedicated.ok) throw new Error(`专用浏览器申请失败：HTTP ${dedicated.status}`);
      const approval = await dedicated.json();
      const scoped = page.locator(".sp-home [data-testid=approvals] .sa-approval", { hasText: "操作浏览器配置「agent 专用」" });
      await scoped.waitFor({ timeout: 25_000 });
      if ((await scoped.innerText()).includes("可能有你的登录状态")) throw new Error("专用配置显示了个人配置提示");
      const exact = scoped.getByRole("checkbox", { name: "example.com", exact: true });
      const wildcard = scoped.getByRole("checkbox", { name: "*.docs.example.com", exact: true });
      const approve = scoped.getByRole("button", { name: "同意", exact: true });
      await shot(page, size, scheme, "browser-control-scoped-grant");
      await exact.uncheck();
      await wildcard.uncheck();
      if (await approve.isEnabled()) throw new Error("能把有域名限制的申请批准为不限域名");
      await wildcard.check();
      await clickVisible(page, approve);
      await scoped.waitFor({ state: "hidden", timeout: 10_000 });
      const grants = await page.evaluate(async () => {
        const hub = await fetch("/app/hubs").then(r => r.json());
        return fetch(`/app/hubs/${(hub.hubs || hub)[0].id}/action-grants?state=active`).then(r => r.json());
      });
      if (grants.grants.find(g => g.approval_id === approval.id)?.hosts?.join() !== "*.docs.example.com") {
        throw new Error("批准后仍包含已取消的域名");
      }
      // (taken back again, so the next step starts with no grant active)
      const scopedGrant = page.locator(".sp-home [data-testid=action-grants] .sa-grant", { hasText: "可以操作浏览器" });
      await scopedGrant.waitFor({ timeout: 15_000 });
      await clickVisible(page, scopedGrant.getByRole("button", { name: "收回", exact: true }));
      await scopedGrant.waitFor({ state: "detached", timeout: 10_000 });
    });

    // An agent asks to act on one of your computers (agent actions,
    // v0.21.21): the card says which computer and how, and can allow
    // seeing only; what it may do then shows above its chat, revocable.
    await step("agent 申请用电脑 · 只让它看 · 收回", async () => {
      await page.locator(".sp-home .conv-detail").waitFor({ timeout: 10_000 });
      const ask = await fetch(`http://${HOST}:${mockPort()}/app/mock/superagent-ask`, {
        method: "POST", headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ agent: "pm-codex", kind: "action_grant", reason: "看一下构建窗口卡在哪一步。" }),
      });
      if (!ask.ok) throw new Error(`申请用电脑失败：HTTP ${ask.status}`);
      const card = page.locator(".sp-home [data-testid=approvals] .sa-approval", { hasText: "Studio Mac" });
      await card.waitFor({ timeout: 25_000 });
      const text = compactText(await card.innerText());
      if (!text.includes("看并操作") || !text.includes("构建窗口")) throw new Error(`申请卡片应写明要看并操作哪台电脑、为什么，实际「${text}」`);
      await settle(page, 200);
      await shot(page, size, scheme, "action-grant-request");
      await clickVisible(page, card.getByRole("button", { name: "只让它看", exact: true }));
      await card.waitFor({ state: "hidden", timeout: 10_000 });
      const grant = page.locator(".sp-home [data-testid=action-grants] .sa-grant", { hasText: "可以看 Studio Mac" });
      await grant.waitFor({ timeout: 10_000 });
      const g = compactText(await grant.innerText());
      if (!g.includes("可以看 Studio Mac") || g.includes("操作")) throw new Error(`只让它看以后，应写「可以看 Studio Mac 的屏幕」，实际「${g}」`);
      await settle(page, 200);
      await shot(page, size, scheme, "action-grant-active");
      await clickVisible(page, grant.getByRole("button", { name: "收回", exact: true }));
      await grant.waitFor({ state: "hidden", timeout: 10_000 });
      // A page it may export reads as that, not as a screen.
      const pg = await fetch(`http://${HOST}:${mockPort()}/app/mock/superagent-ask`, {
        method: "POST", headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ agent: "pm-codex", kind: "page_grant", page: "产品白板" }),
      });
      if (!pg.ok) throw new Error(`页面导出授权失败：HTTP ${pg.status}`);
      const pgGrant = page.locator(".sp-home [data-testid=action-grants] .sa-grant", { hasText: "产品白板" });
      await pgGrant.waitFor({ timeout: 25_000 });
      const pt = compactText(await pgGrant.innerText());
      if (!pt.includes("可以导出「产品白板」") || pt.includes("屏幕")) throw new Error(`页面授权应写「可以导出「产品白板」」，实际「${pt}」`);
      await settle(page, 200);
      await shot(page, size, scheme, "action-grant-page");
      await clickVisible(page, pgGrant.getByRole("button", { name: "收回", exact: true }));
      await pgGrant.waitFor({ state: "hidden", timeout: 10_000 });
    });

    // Projects in the sidebar go where you drag them, and stay there.
    if (!narrow) await step("边栏 · 拖动排序", async () => {
      await sidebar(page, true);
      const rows = page.locator(".app-nav .app-nav-item[data-sort-id]:not(.sp-nav-pc)");
      const names = () => rows.evaluateAll((els) => els.map((e) => e.getAttribute("data-sort-id")));
      const before = await names();
      if (before.length < 2) return;
      const dragTo = async (from, to) => {
        const a = await rows.nth(from).boundingBox();
        const c = await rows.nth(to).boundingBox();
        const y0 = a.y + a.height / 2, y1 = c.y + c.height * (to > from ? 0.85 : 0.15);
        await page.mouse.move(a.x + 30, y0);
        await page.mouse.down();
        for (let i = 1; i <= 8; i++) await page.mouse.move(a.x + 30, y0 + (y1 - y0) * i / 8);
        await page.mouse.up();
        await page.waitForTimeout(200);
      };
      await dragTo(0, 1);
      const after = await names();
      if (after[0] !== before[1] || after[1] !== before[0]) throw new Error(`拖动后顺序应变成 ${before[1]}、${before[0]}，实际 ${after.join("、")}`);
      await page.reload({ waitUntil: "domcontentloaded" });
      await page.locator(".app-shell").waitFor();
      await rows.first().waitFor({ timeout: 20_000 });
      const kept = await names();
      if (kept[0] !== before[1]) throw new Error("拖动后的顺序重开后应还在");
      // A click with a shaky hand (a few pixels) is a click, not a drag.
      {
        const b = await rows.nth(1).boundingBox();
        const y = b.y + b.height / 2;
        await page.mouse.move(b.x + 30, y);
        await page.mouse.down();
        await page.mouse.move(b.x + 32, y + 4);
        await page.mouse.up();
        await page.waitForTimeout(200);
        if (await page.locator(".app-nav .is-dragging").count()) throw new Error("手抖几个像素的点击不该变成拖动");
        if ((await names()).join() !== kept.join()) throw new Error("点一下不该改顺序");
      }
      // The release never reaches the page (the window lost the pointer):
      // the next move with no button down puts the row back, not lifted.
      {
        const b = await rows.nth(0).boundingBox();
        const y = b.y + b.height / 2;
        await page.mouse.move(b.x + 30, y);
        await page.mouse.down();
        await page.mouse.move(b.x + 30, y + 30, { steps: 4 });
        if (!(await page.locator(".app-nav .is-dragging").count())) throw new Error("按住拖动时这一行应被拿起");
        await page.evaluate(({ x, y }) => window.dispatchEvent(new PointerEvent("pointermove", { clientX: x, clientY: y, buttons: 0, pointerType: "mouse", bubbles: true })), { x: b.x + 30, y: y + 40 });
        await page.waitForTimeout(150);
        if (await page.locator(".app-nav .is-dragging").count()) throw new Error("松开没被收到时，这一行不该一直被拿着");
        if ((await names()).join() !== kept.join()) throw new Error("没收到松开的拖动不该改顺序");
        await page.mouse.up();
        await page.waitForTimeout(150);
        if ((await names()).join() !== kept.join()) throw new Error("取消后的松开不该再改顺序");
      }
      await dragTo(0, 1);
    });

    if (!narrow) await step("边栏 · 拖宽", async () => {
      await sidebar(page, true);
      const side = page.locator(".app-sidebar");
      const width = async () => (await side.boundingBox()).width;
      const w0 = await width();
      const edge = await page.locator(".app-sidebar-edge").boundingBox();
      const x = edge.x + edge.width / 2, y = edge.y + 160;
      await page.mouse.move(x, y);
      await page.mouse.down();
      for (let i = 1; i <= 6; i++) await page.mouse.move(x + 15 * i, y);
      await page.mouse.up();
      await page.waitForTimeout(150);
      const w1 = await width();
      // The edge follows the pointer, whatever the text size.
      if (Math.abs(w1 - w0 - 90) > 3) throw new Error(`边栏拖宽 90px 后应宽 ${Math.round(w0 + 90)}，实际 ${Math.round(w1)}`);
      await page.reload({ waitUntil: "domcontentloaded" });
      await side.waitFor();
      if (Math.abs(await width() - w1) > 2) throw new Error("边栏宽度重开后应还在");
      await page.locator(".app-sidebar-edge").dblclick();
      await page.waitForTimeout(150);
      if (Math.abs(await width() - w0) > 2) throw new Error("双击边缘应恢复默认宽度");
    });

    await step("聊天", async () => {
      await go(page, "聊天", narrow);
      await page.locator(".sp-group").waitFor({ timeout: 20_000 });
      const title = compactText(await page.locator(".sp-head h2").innerText());
      if (title !== "会话") throw new Error(`这里应该是会话（不在项目里的 agent），实际标题「${title}」`);
      // The sidebar: automations one line at the top; projects first, then
      // chat with everyone to talk to listed under it (one click into a
      // chat, in the order picked), computers last.
      await sidebar(page, true);
      const order = await page.evaluate(() => [...document.querySelectorAll(".app-nav > .app-nav-group")].map((g) => g.className));
      if (!order[0]?.includes("sp-nav-autos") || !order[1]?.includes("sp-nav-projects") || !order[2]?.includes("sp-nav-chats") || order.length !== 3) throw new Error(`边栏应是自动化、项目、会话（不再有终端），实际 ${order.join(" / ")}`);
      // The three headings look alike: one size and weight, no icon.
      const heads = await page.evaluate(() => [...document.querySelectorAll(".app-nav .sp-nav-head .sp-nav-title-link")].map((e) => {
        const st = getComputedStyle(e);
        return { text: (e.textContent || "").trim(), size: st.fontSize, icon: !!e.querySelector("svg") };
      }));
      if (heads.map((h) => h.text).join("|") !== "项目|会话") throw new Error(`边栏标题应是 项目、会话，实际 ${heads.map((h) => h.text).join(" / ")}`);
      // Automations and apps are rows on top, like the rows below, with an icon.
      const tops = await page.evaluate(() => [...document.querySelectorAll(".sp-nav-autos .sp-nav-top")].map((e) => ({ text: (e.querySelector(".app-nav-label")?.textContent || "").trim(), icon: !!e.querySelector("svg"), size: getComputedStyle(e).fontSize })));
      const row = await page.evaluate(() => getComputedStyle(document.querySelector(".sp-nav-projects .app-nav-item")).fontSize);
      if (tops.map((t) => t.text).join("|") !== "自动化|工作流|应用|电脑" || tops.some((t) => !t.icon || t.size !== row)) throw new Error(`顶上应是带图标的「自动化」「工作流」「应用」「电脑」四行，和项目一样大（用量在左下角的工作区菜单里）：${JSON.stringify(tops)} ${row}`);
      if (new Set(heads.map((h) => h.size)).size !== 1 || heads.some((h) => h.icon)) throw new Error(`边栏标题字号应一致、不带图标：${JSON.stringify(heads)}`);
      // Projects fold, and stay folded.
      await clickVisible(page, page.locator(".sp-nav-projects .sp-nav-fold"));
      if (await page.locator(".sp-nav-projects .app-nav-item:visible").count()) throw new Error("项目折叠后不该再列出项目");
      await clickVisible(page, page.locator(".sp-nav-projects .sp-nav-fold"));
      await page.locator(".sp-nav-projects .app-nav-item", { hasText: "官网改版" }).waitFor({ timeout: 5_000 });
      if (await page.locator(".app-nav .app-nav-item:visible", { hasText: /^成员$/ }).count()) throw new Error("成员不该再单独占边栏一行");
      const people = page.locator(".sp-nav-chat-list .sp-nav-person:visible");
      if ((await people.count()) < 2) throw new Error("聊天下面应列出能聊的 agent");
      // Ordered by name: the names come in order; the choice is kept.
      await clickVisible(page, page.locator(".sp-nav-chat-sort"));
      await clickVisible(page, page.locator(".conv-menu").getByRole("menuitem", { name: "按名字" }));
      const names = (await people.allInnerTexts()).map(compactText);
      const sorted = await page.evaluate((xs) => [...xs].sort((a, b) => a.localeCompare(b)), names);
      if (names.join("|") !== sorted.join("|")) throw new Error(`按名字排序不对：${names.join(" / ")}`);
      await shot(page, size, scheme, "sidebar-chats");
      // Busy first: by the dot each shows. The green ones (at work now)
      // lead; a ring (left open, or a question to another agent) is not busy.
      await clickVisible(page, page.locator(".sp-nav-chat-sort"));
      await clickVisible(page, page.locator(".conv-menu").getByRole("menuitem", { name: "在忙的在前" }));
      await page.waitForTimeout(300);
      const ranks = await page.evaluate(() => [...document.querySelectorAll(".sp-nav-chat-list .sp-nav-person:not(.is-pinned)")].map((el) => {
        const d = el.querySelector(".sp-nav-busy");
        if (!d) return el.classList.contains("is-away") ? 5 : 4;
        return d.classList.contains("is-asking") ? 1 : d.classList.contains("is-stuck") ? 2 : d.classList.contains("is-open") ? 3 : 0;
      }));
      if (!ranks.includes(0)) throw new Error("模拟数据里应有正在干活（绿点）的会话");
      if (ranks.some((r, i) => i > 0 && r < ranks[i - 1])) throw new Error(`在忙的在前：绿点应排最前，然后是等你回答、可能卡住、留着没关的，最后空闲和离线，实际 ${ranks.join(",")}`);
      await clickVisible(page, page.locator(".sp-nav-chat-sort"));
      await clickVisible(page, page.locator(".conv-menu").getByRole("menuitem", { name: "最近聊过的在前" }));
      // Pinned: on top whatever the order, with a small pin; unpinned again.
      const last = people.last();
      const lastName = compactText(await last.innerText());
      await menuPick(page, last, "置顶");
      await page.waitForFunction((n) => (document.querySelector(".sp-nav-chat-list .sp-nav-person")?.textContent || "").includes(n), lastName, { timeout: 5_000 });
      await menuPick(page, page.locator(".sp-nav-chat-list .sp-nav-person").first(), "取消置顶");
      // + starts a new conversation: a draft, no dialog; Esc leaves it.
      await clickVisible(page, page.locator(".sp-nav-chat-add"));
      await page.locator("[data-testid=draft-conversation]").waitFor({ timeout: 5_000 });
      if (await page.locator(".app-modal").count()) throw new Error("新建会话不该先弹框");
      await page.locator("[data-testid=draft-conversation] .conv-compose-input").press("Escape");
      await page.locator("[data-testid=draft-conversation]").waitFor({ state: "detached", timeout: 5_000 });
      // One click into a chat with one of them (a coordinator's is its
      // project's home).
      const who = "Release (Claude 云端)";
      await clickVisible(page, people.filter({ hasText: who }));
      await page.locator(".conv-detail .conv-head h2", { hasText: who }).first().waitFor({ timeout: 10_000 });
      await sidebar(page, true);
      await clickVisible(page, page.locator(".sp-nav-chat"));
      await page.locator(".sp-head h2", { hasText: "会话" }).waitFor({ timeout: 10_000 });
      if (narrow) await sidebar(page, false);
      await settle(page);
      await shot(page, size, scheme, "loose");
      // An agent here can be put in a project from its menu.
      if (!narrow) {
        await page.locator(".sp-side .sp-member:visible").first().click({ button: "right" });
        const menu = page.locator(".conv-menu");
        await menu.waitFor({ timeout: 5_000 });
        if (!(await menu.locator(".conv-menu-header", { hasText: "放进项目" }).count())) throw new Error("聊天里的 agent 右键应能「放进项目」");
        await page.keyboard.press("Escape");
        await menu.waitFor({ state: "hidden", timeout: 5_000 });
      }
    });

    // A task the inbox node pulled but never acknowledged is not work: the
    // task and the node read as queued, and its chat waits without a spinner.
    await step("聊天 · 拉走没开始", async () => {
      await go(page, "聊天", narrow);
      await page.locator(".sp-group").waitFor({ timeout: 20_000 });
      const card = page.locator(".sp-card", { hasText: "把 release 分支的 Go 测试跑一遍" }).first();
      await card.waitFor({ timeout: 10_000 });
      const state = compactText(await card.locator(".sp-card-state").innerText());
      if (state !== "排队中") throw new Error(`只被拉走、没开始的任务应显示「排队中」，实际是「${state}」`);
      if (!narrow) {
        const member = page.locator(".sp-side .sp-member:visible", { hasText: "Myco (Grok)" }).first();
        await member.waitFor({ timeout: 10_000 });
        const sub = compactText(await member.locator(".sp-member-sub").innerText());
        if (sub !== "1 个活在排队") throw new Error(`只被拉走、没开始的节点应显示「1 个活在排队」，实际是「${sub}」`);
        if (await member.locator(".is-working").count()) throw new Error("只被拉走、没开始的节点不该显示在干活");
      }
      await openMember(page, narrow, "聊天", "Myco (Grok)");
      // The header has no running state any more; it must not say it is at it.
      const head = compactText(await page.locator(".conv-detail .conv-head").innerText());
      if (/在干活|处理中/.test(head)) throw new Error(`拉走没开始的对话不该说在干活，标题栏是「${head}」`);
      // Not a line of its own: a few words under your message, like a receipt.
      const receipt = page.locator(".conv-detail .conv-msg.is-me .conv-receipt").first();
      await receipt.waitFor({ timeout: 20_000 });
      const line = compactText(await receipt.innerText());
      if (line !== "还没开始看") throw new Error(`拉走没开始的任务，消息下面应写「还没开始看」，实际是「${line}」`);
      if (!(await receipt.isVisible())) throw new Error("「还没开始看」应一直看得到，不用指上去");
      if (await page.locator(".conv-detail .trace.is-waiting, .conv-detail .trace-spin, .conv-detail .work-sprite").count()) throw new Error("拉走没开始的任务不该有 loading 或单独一行状态");
      await settle(page, 300);
      await shot(page, size, scheme, "pulled-not-started");
    });

    await step("单聊 · 没发的字留着", async () => {
      await openMember(page, narrow, "聊天", "legacy-codex");
      const box = page.locator(".conv-detail .conv-compose-input");
      const h = await box.evaluate((el) => el.getBoundingClientRect().height);
      if (h > 60) throw new Error(`空输入框应只有一行高，实际 ${Math.round(h)}px`);
      await box.fill("还没发出去的一句话");
      await openMember(page, narrow, "聊天", "Review (Codex 云端)");
      if (await page.locator(".conv-detail .conv-compose-input").inputValue()) throw new Error("别的会话的输入框不该带着这句话");
      await openMember(page, narrow, "聊天", "legacy-codex");
      const back = await page.locator(".conv-detail .conv-compose-input").inputValue();
      if (back !== "还没发出去的一句话") throw new Error(`切回来时没发的字应还在，实际「${back}」`);
      await page.locator(".conv-detail .conv-compose-input").fill("");
    });

    // The composer carries the account's tightest quota window beside the
    // model: amber under 20% left; a click shows every window, whose it is
    // and when it was read. Out of quota, a line above the box says so
    // before a send (and does not stop it).
    await step("单聊 · 输入框的额度", async () => {
      // (the project's home is the chat with its coordinator, PM)
      await go(page, "官网改版", narrow);
      await page.locator(".sp-home .conv-detail").waitFor({ timeout: 20_000 });
      const pill = page.locator(".sp-home .conv-detail [data-testid=quota-pill]");
      await pill.waitFor({ timeout: 10_000 });
      // The conversation list's quota tags end at one edge, whatever the
      // name and status above them.
      if (!narrow) {
        const edges = await page.evaluate(() => [...document.querySelectorAll(".sp-side .sp-member-quota")].filter((x) => x.getClientRects().length).map((x) => Math.round(x.getBoundingClientRect().right)));
        if (edges.length > 1 && Math.max(...edges) - Math.min(...edges) > 1) throw new Error(`会话列表里的额度应右对齐，实际右边在 ${edges.join("、")}`);
      }
      const text = compactText(await pill.innerText());
      if (text !== "5%") throw new Error(`输入框的额度应只写最紧窗口剩的「5%」，实际是「${text}」`);
      if (!(await pill.getAttribute("title") || "").includes("剩 5%")) throw new Error(`额度的悬停提示应写出窗口和剩多少，实际「${await pill.getAttribute("title")}」`);
      if (!(await pill.locator(".quota-ring-fill").count())) throw new Error("额度前应是按剩余填满的小圆环");
      if (!(await pill.getAttribute("class") || "").includes("is-low")) throw new Error("剩不到 20% 应变黄");
      await pill.click();
      const menu = page.locator(".sp-home .quota-pill-menu");
      await menu.waitFor({ timeout: 5_000 });
      const all = compactText(await menu.innerText());
      if (!all.includes("每周") || !all.includes("剩 38%") || !all.includes("Studio Mac") || !all.includes("读取")) throw new Error(`点开应列出全部窗口、来源和读取时间，实际是「${all}」`);
      await settle(page, 200);
      await shot(page, size, scheme, "chat-quota-pill");
      // It stays in the chat column (a members panel beside it, a narrow
      // window): moved left as far as it must, never cut off at the right.
      const inColumn = async () => menu.evaluate((el) => {
        const r = el.getBoundingClientRect();
        const b = el.closest(".conv-detail").getBoundingClientRect();
        return { ok: r.left >= b.left - 1 && r.right <= b.right + 1, r: [Math.round(r.left), Math.round(r.right)], b: [Math.round(b.left), Math.round(b.right)] };
      });
      let fit = await inColumn();
      if (!fit.ok) throw new Error(`额度弹窗应留在对话栏里，弹窗 ${fit.r}，对话栏 ${fit.b}`);
      if (!narrow) {
        // (a narrower window, the members panel still beside the chat)
        await page.keyboard.press("Escape");
        await page.locator(".sp-home .quota-pill-scrim").click({ force: true }).catch(() => {});
        await page.setViewportSize({ width: 860, height: size.height });
        try {
          await settle(page, 300);
          // (a chat opened beside the home by an earlier step: two panes
          // turn into tabs at this width, and the home's is not the one
          // shown; its tab brings it back)
          const homeTab = page.getByRole("tab", { name: /协调者/ });
          if (await homeTab.count() && !(await pill.isVisible())) {
            await homeTab.first().click();
            await settle(page, 300);
          }
          await pill.click();
          await menu.waitFor({ timeout: 5_000 });
          fit = await inColumn();
          if (!fit.ok) throw new Error(`窗口窄一些时，额度弹窗也应留在对话栏里，弹窗 ${fit.r}，对话栏 ${fit.b}`);
          await shot(page, { ...size, width: 860 }, scheme, "chat-quota-pill-narrow");
          await page.keyboard.press("Escape");
          await page.locator(".sp-home .quota-pill-scrim").click({ force: true }).catch(() => {});
        } finally {
          await page.setViewportSize({ width: size.width, height: size.height });
        }
        await settle(page, 300);
        await pill.click();
        await menu.waitFor({ timeout: 5_000 });
      }
      await page.keyboard.press("Escape");
      await page.locator(".sp-home .quota-pill-scrim").click({ force: true }).catch(() => {});
      if (await page.locator(".sp-home .conv-quota-out").count()) throw new Error("没用完时不该提示");
      // Review's account is out: said above the box, the box still sends.
      await openMember(page, narrow, "聊天", "Review (Codex 云端)");
      const out = page.locator(".conv-detail .conv-quota-out");
      await out.waitFor({ timeout: 10_000 });
      if (!(await out.innerText()).includes("已用完")) throw new Error(`用完时应提示，实际是「${await out.innerText()}」`);
      if (await page.locator(".conv-detail .conv-compose-input").isDisabled()) throw new Error("用完也不该拦着发");
      if (!(await page.locator(".conv-detail [data-testid=quota-pill]").getAttribute("class") || "").includes("is-out")) throw new Error("用完应变红");
    });

    // A message on its way: a turning ring and dots under the faint
    // bubble. When a refresh brings it back before the send answers (a
    // slow workspace), it shows once, not twice.
    await step("单聊 · 发送中", async () => {
      // (one at rest: what you send is a new message, not an addition)
      await openMember(page, narrow, "聊天", "MCP Claude");
      const box0 = page.locator(".conv-detail .conv-compose-input");
      // (a chat with something in it, the agent done with it: the next one
      // is a new message, sent while the chat refreshes)
      if (!(await page.locator(".conv-detail .conv-msg.is-me").count())) {
        await box0.fill("先打个招呼");
        await box0.press("Enter");
        await page.locator(".conv-detail .conv-msg.is-me", { hasText: "先打个招呼" }).first().waitFor({ timeout: 15_000 });
      }
      const text = `发送中只出现一次 ${size.width} ${scheme}`;
      const slowSend = async (route) => {
        if (route.request().method() !== "POST") return route.continue();
        const resp = await route.fetch();
        await new Promise((ok) => setTimeout(ok, 7000));
        await route.fulfill({ response: resp }).catch(() => {});
      };
      await page.route("**/app/hubs/*/messages", slowSend);
      const box = page.locator(".conv-detail .conv-compose-input");
      await box.fill(text);
      // The box can paint before history. Enter must be a new task, not a
      // steer that bypasses the slow /messages fixture below.
      await noRound(page, 60_000);
      await box.press("Enter");
      const sending = page.locator(".conv-detail [data-testid=chat-sending]");
      await sending.waitFor({ timeout: 5_000 });
      if (!(await sending.locator(".send-ring").count())) throw new Error("发送中应有转圈");
      await settle(page, 300);
      await shot(page, size, scheme, "chat-sending");
      // The refresh brings it (the send has not answered yet): one bubble.
      await page.locator(".conv-detail .conv-msg.is-me", { hasText: text }).first().waitFor({ timeout: 10_000 });
      for (let i = 0; i < 4; i++) {
        const n = await page.locator(".conv-detail .conv-msg", { hasText: text }).count();
        if (n !== 1) throw new Error(`同一条消息应只出现一次，实际 ${n} 次`);
        await page.waitForTimeout(500);
      }
      await page.waitForFunction(() => !document.querySelector(".conv-detail [data-testid=chat-sending]"), null, { timeout: 15_000 });
      await page.unroute("**/app/hubs/*/messages", slowSend);
    });

    // Still on its way when you go elsewhere (another workspace, another
    // page) and back: it is still there, faint, then the hub's copy.
    await step("单聊 · 发送中离开再回来", async () => {
      await openMember(page, narrow, "聊天", "MCP Claude");
      const text = `离开再回来还在 ${size.width} ${scheme}`;
      // (held before the hub has it, as a slow network does)
      let release;
      const held = new Promise((ok) => { release = ok; });
      const holdSend = async (route) => {
        if (route.request().method() !== "POST" || !route.request().postData()?.includes(text)) return route.continue();
        await held;
        await route.continue().catch(() => {});
      };
      await page.route("**/app/hubs/*/messages", holdSend);
      try {
        const box = page.locator(".conv-detail .conv-compose-input");
        await box.fill(text);
        // The box can paint before history. Enter must be a new task, not a
        // steer that bypasses the slow /messages fixture below.
        await noRound(page, 60_000);
        await box.press("Enter");
        await page.locator(".conv-detail [data-testid=chat-sending]", { hasText: text }).waitFor({ timeout: 5_000 });
        await go(page, "自动化", narrow);
        await page.locator(".conv-detail").first().waitFor({ state: "detached", timeout: 10_000 }).catch(() => {});
        await openMember(page, narrow, "聊天", "MCP Claude");
        await page.locator(".conv-detail [data-testid=chat-sending]", { hasText: text }).waitFor({ timeout: 5_000 });
        release();
        await page.locator(".conv-detail .conv-msg.is-me", { hasText: text }).first().waitFor({ timeout: 15_000 });
        await page.waitForFunction(() => !document.querySelector(".conv-detail [data-testid=chat-sending]"), null, { timeout: 15_000 });
        if ((await page.locator(".conv-detail .conv-msg", { hasText: text }).count()) !== 1) throw new Error("回来后这条消息应只出现一次");
      } finally {
        release?.();
        await page.unroute("**/app/hubs/*/messages", holdSend);
      }
    });

    await step("单聊 · 启动阶段随首个内容清除", async () => {
      await sidebar(page, true);
      await clickVisible(page, page.locator(".sp-nav-chat-add"));
      if (narrow) await sidebar(page, false);
      const draft = page.getByTestId("draft-conversation");
      const cli = draft.getByTestId("draft-cli");
      if (compactText(await cli.innerText()) !== "Codex") {
        await clickVisible(page, cli);
        await clickVisible(page, draft.getByRole("menuitemradio", { name: /Codex/ }));
      }
      // Keep the overview stale. The accepted conversation must show its
      // first trace even before background registration catches up.
      const overview = "**/app/overview**";
      const beforeSpawn = await (await fetch(`http://${HOST}:${mockPort()}/app/overview`)).json();
      const holdRegistration = async (route) => route.fulfill({ json: beforeSpawn });
      await page.route(overview, holdRegistration);
      const phase = page.getByTestId("run-startup");
      try {
        const input = draft.locator(".conv-compose-input");
        await input.fill("启动阶段演示");
        await input.press("Enter");
        await phase.getByText("正在打开会话…", { exact: true }).waitFor({ timeout: 20_000 });
        await shot(page, size, scheme, "startup-phase-zh");
      } finally {
        await page.unroute(overview, holdRegistration);
      }
      await draft.waitFor({ state: "detached", timeout: 15_000 });
      const chat = page.locator(".conv-detail").last();
      await chat.locator(".trace-say").getByText("我已看过首页，先调整手机端的导航。", { exact: true }).waitFor({ timeout: 10_000 });
      if (await phase.count()) throw new Error("正文出现时应清除阶段");
      await shot(page, size, scheme, "startup-first-text-zh");
      await noRound(page);

      const box = chat.locator(".conv-compose-input");
      await box.fill("启动阶段演示 · thinking");
      await box.press("Enter");
      await phase.getByText("正在等待模型回复…", { exact: true }).waitFor({ timeout: 15_000 });
      if (await phase.count() !== 1) throw new Error("每轮只显示一条启动阶段");
      const thinking = chat.locator(".trace-group.is-live", { hasText: "正在想…" }).last();
      await thinking.waitFor({ timeout: 12_000 });
      if (await phase.count()) throw new Error("推理摘要出现时应清除阶段");
      await thinking.locator("button.trace-head").click();
      await thinking.locator(".trace-row.is-thinking").getByText("先核对手机端的导航和布局。").waitFor({ timeout: 3000 });
      await noRound(page);

      await box.fill("启动阶段演示 · tool");
      await box.press("Enter");
      await phase.getByText("正在等待模型回复…", { exact: true }).waitFor({ timeout: 15_000 });
      await phase.waitFor({ state: "detached", timeout: 12_000 });
      await chat.locator(".trace-group.is-live").getByText("读取 index.html", { exact: true }).waitFor({ timeout: 8000 });
      await noRound(page);

      const prompt = "启动阶段演示 · thinking";
      await box.fill(prompt);
      await box.press("Enter");
      await phase.waitFor({ timeout: 15_000 });
      const taskId = await chat.locator(".conv-msg.is-me", { hasText: prompt }).last().getAttribute("data-msg");
      const stopped = await fetch(`http://${HOST}:${mockPort()}/app/hubs/hub_studio/messages/${taskId}/stop`, { method: "POST" });
      if (!stopped.ok) throw new Error(`停止阶段演示失败：HTTP ${stopped.status}`);
      await phase.waitFor({ state: "detached", timeout: 10_000 });
      await noRound(page);
    });

    await step("单聊 · 首字计时不含内容", async () => {
      await openMember(page, narrow, "聊天", "MCP Claude");
      await noRound(page);
      let message = "", traceRequests = 0;
      const text = `Timing fixture prompt ${size.width} ${scheme}`;
      const pattern = "**/app/hubs/*/messages/*/trace*";
      const sendPattern = "**/app/hubs/*/messages";
      const sendFixture = async (route) => {
        if (route.request().method() !== "POST" || !route.request().postData()?.includes(text)) return route.continue();
        const response = await route.fetch();
        const data = await response.json();
        message = data.id; // Before the App can request the first trace.
        await route.fulfill({ response, json: data });
      };
      const fixture = async (route) => {
        if (!message || !new URL(route.request().url()).pathname.endsWith(`/messages/${message}/trace`)) return route.continue();
        traceRequests++;
        return route.fulfill({ json: { message, status: "acked", events: [{ seq: 1, kind: "delta", at: new Date().toISOString(), data: { kind: "delta", stream: "text", id: "latency-fixture", text: "Timing fixture response" } }] } });
      };
      await page.route(pattern, fixture);
      try {
        await page.route(sendPattern, sendFixture);
        const box = page.locator(".conv-detail .conv-compose-input");
        await box.fill(text);
        const [response] = await Promise.all([
          page.waitForResponse((r) => r.request().method() === "POST" && /\/app\/hubs\/[^/]+\/messages$/.test(new URL(r.url()).pathname) && r.request().postData()?.includes(text), { timeout: 15_000 }),
          box.press("Enter"),
        ]);
        message = (await response.json()).id;
        try {
          await page.waitForFunction((id) => performance.getEntriesByName("myco.latency").some((e) => e.detail?.message === id && e.detail.stage === "app_paint_opportunity"), message, { timeout: 15_000 });
        } catch (error) {
          const stages = await page.evaluate((id) => performance.getEntriesByName("myco.latency").filter((e) => e.detail?.message === id).map((e) => e.detail.stage), message);
          throw new Error(`首字计时未落地：trace_requests=${traceRequests}, stages=${stages.join(",")}`, { cause: error });
        }
        const marks = await page.evaluate((id) => performance.getEntriesByName("myco.latency").filter((e) => e.detail?.message === id).map((e) => ({ at: e.startTime, detail: e.detail })), message);
        const expected = ["app_send", "app_send_ack", "app_trace_received", "app_text_dom", "app_paint_opportunity"];
        const byStage = new Map(marks.map((m) => [m.detail.stage, m.at]));
        const textOrder = ["app_send", "app_trace_received", "app_text_dom", "app_paint_opportunity"];
        // Text may reach a poll before the original POST response. ACK is
        // required, but must not be forced ahead of observed first text.
        if (marks.length !== expected.length || expected.some((stage) => !byStage.has(stage)) || marks.some((m, i) => i > 0 && m.at < marks[i - 1].at) || textOrder.some((stage, i) => i > 0 && byStage.get(stage) < byStage.get(textOrder[i - 1])) || byStage.get("app_send_ack") < byStage.get("app_send")) throw new Error(`首字时间点不完整或顺序错乱：${JSON.stringify(marks)}`);
        if (marks.some((m) => Object.keys(m.detail).sort().join(",") !== "hub,message,observed_at_ms,stage") || JSON.stringify(marks).includes("Timing fixture")) throw new Error("首字计时只能记录标识和时间，不能记录内容");
      } finally {
        await page.unroute(sendPattern, sendFixture);
        await page.unroute(pattern, fixture);
      }
      await noRound(page);
    });

    await step("单聊 · 空对话", async () => {
      await openMember(page, narrow, "聊天", "Review (Codex 云端)");
      const ask = compactText(await page.locator(".conv-empty h3").innerText({ timeout: 20_000 }));
      if (!ask.includes("Review (Codex 云端)") || ask.includes("还没有消息")) throw new Error(`空对话应该问一句和它有关的话，实际是「${ask}」`);
      await settle(page, 300);
      await shot(page, size, scheme, "conversation-empty");
      await clickVisible(page, page.locator(".conv-head button").first());
    });

    // Files: one picked with the paperclip, one pasted; sent alone, the
    // message says what they are and carries both.
    await step("单聊 · 接手后正在处理", async () => {
      await openMember(page, narrow, "聊天", "Review (Codex 云端)");
      await noRound(page);
      // Keep the conversation snapshot queued: only the trace poll may
      // learn about ack, even after the 3-second conversation poll.
      const freeze = async (route) => {
        const response = await route.fetch();
        const data = await response.json();
        if (data.messages) for (const m of data.messages) {
          if (m.type === "task" && m.body === "启动预览") m.status = "queued";
        }
        await route.fulfill({ response, json: data });
      };
      await page.route("**/app/hubs/*/exchanges?*", freeze);
      try {
        const box = page.locator(".conv-detail .conv-compose-input");
        await box.fill("启动预览");
        await box.press("Enter");
        const startup = page.locator(".conv-detail .trace.is-live", { hasText: "已接手，正在处理" }).last();
        await startup.waitFor({ timeout: 5000 });
        if (await startup.locator(".work-sprite.is-idle").count()) throw new Error("已接手时蘑菇应该走动");
        await shot(page, size, scheme, "conversation-starting");
      } finally {
        await page.unroute("**/app/hubs/*/exchanges?*", freeze);
      }
      await noRound(page);
      await clickVisible(page, page.locator(".conv-head button").first());
    });

    await step("单聊 · 等待电脑名额", async () => {
      await openMember(page,narrow,"聊天","Review (Codex 云端)");
      await noRound(page);
      const box=page.locator(".conv-detail .conv-compose-input");
      await box.fill("名额排队预览");await box.press("Enter");
      const queue=page.locator('[data-testid="runner-queue"]').last();
      await queue.waitFor({timeout:15000});
      const qText=await queue.innerText();
      if (!qText.includes("同时最多跑 3 个") || !qText.includes("排第 2")) throw Error(`未说清是名额满了和排队位置：${qText}`);
      // Its owner raises the limit right there; the waiting task starts.
      await queue.locator('[data-testid="raise-limit"]').waitFor({timeout:5000});
      if (await page.locator('.conv-detail .trace.is-live').count()) throw Error("等名额时不能假装正在启动");
      if (await page.locator(".conv-detail .conv-stuck").count()) throw Error("等待名额20分钟的任务不能误报卡住");
      await shot(page,size,scheme,"runner-queue");
      await go(page,"电脑",narrow);
      await clickVisible(page,page.locator(".pc-card",{hasText:"Studio Mac"}));
      const slots=page.locator('[data-testid="computer-runner-slots"]');await slots.waitFor();
      await page.waitForFunction(()=>(document.querySelector('[data-testid="computer-runner-slots"]')?.textContent||"").includes("最多 3 个 agent 同时干活，现在 3 个在跑，2 个在排队"),null,{timeout:10000})
        .catch(async()=>{throw Error(`电脑详情未显示上限、在跑和排队：${await slots.innerText()}`);});
      if (!(await slots.locator('[data-testid="concurrency-input"]').count())) throw Error("电脑主人应能直接改上限");
      if ((await slots.innerText()).includes("myco runner service install")) throw Error("不该再让人去敲命令改上限");
      await shot(page,size,scheme,"computer-runner-slots");
      // An older computer says to upgrade myco there.
      await navBackClick(page);
      await clickVisible(page,page.locator(".pc-card",{hasText:"Bench Linux"}));
      await page.locator('[data-testid="concurrency-too-old"]').waitFor({timeout:10000});
      await navBackClick(page);
      await openMember(page,narrow,"聊天","Review (Codex 云端)");
      const q2=page.locator('[data-testid="runner-queue"]').last();
      await q2.locator('[data-testid="raise-limit"]').click();
      const dialog=page.getByRole("dialog");
      await dialog.locator('[data-testid="concurrency-input"]').waitFor({timeout:10000});
      await dialog.getByRole("button",{name:/多一个/}).click();
      await dialog.getByRole("button",{name:/多一个/}).click();
      await settle(page,200);
      await shot(page,size,scheme,"raise-limit");
      await dialog.locator('[data-testid="concurrency-save"]',{hasText:"改成 5 个"}).click();
      await page.waitForFunction(()=>(document.querySelector('[role="dialog"] [data-testid="concurrency"]')?.textContent||"").includes("最多 5 个"),null,{timeout:10000});
      await page.keyboard.press("Escape");
      await page.locator('[data-testid="runner-queue"]').waitFor({state:"hidden",timeout:15000});
      await fetch(`http://${HOST}:${mockPort()}/app/mock/runner-queue`,{method:"DELETE"});
      await page.locator('[data-testid="runner-queue"]').waitFor({state:"hidden",timeout:15000});
      await page.locator(".conv-detail .conv-send.is-stop").click();
      await noRound(page);
      await clickVisible(page,page.locator(".conv-head button").first());
    });

    // A session that said its piece and returned to inbox wait is idle,
    // even while its task remains open. Observe that task's inbox snapshot
    // before asserting absence, so an unloaded chat cannot pass this check.
    await step("单聊 · 说完回收件箱", async () => {
      await openMember(page, narrow, "聊天", "Review (Codex 云端)");
      await noRound(page);
      const box = page.locator(".conv-detail .conv-compose-input");
      const text = "说完回收件箱的一条";
      await box.fill(text);
      const [sent] = await Promise.all([
        page.waitForResponse((response) => response.request().method() === "POST" && /\/app\/hubs\/[^/]+\/messages$/.test(new URL(response.url()).pathname) && response.request().postDataJSON()?.body === text),
        box.press("Enter"),
      ]);
      const task = await sent.json();
      const inbox = page.waitForResponse(async (response) => {
        if (new URL(response.url()).pathname !== "/app/overview" || response.status() !== 200) return false;
        const hub = (await response.json()).hubs.find((h) => h.id === "hub_studio");
        const st = hub?.overview?.agents.find((x) => x.agent.name === task.to);
        return st?.receiving === "session" && st.inbox_wait === "open"
          && new Date(st.inbox_wait_at).getTime() >= new Date(task.created_at).getTime();
      }, { timeout: 15_000 });
      await page.locator(`.conv-detail [data-msg="${task.id}"]`).waitFor();
      await page.locator(".conv-detail .conv-msg", { hasText: "思路先说一下" }).waitFor({ timeout: 15_000 });
      await inbox;
      const thread = await (await page.request.get(`${run().base}/app/hubs/hub_studio/threads/${task.thread_id}`)).json();
      if (thread.messages.find((m) => m.id === task.id)?.status !== "acked") throw new Error("回到收件箱的夹具必须仍保留本次未关闭任务");
      await page.locator(".conv-detail .work-line").waitFor({ state: "detached", timeout: 15_000 });
      // Only minutes quiet: no "probably done, not closed" line with its
      // buttons yet (that waits for half an hour without a word).
      if (await page.locator(".conv-detail [data-testid=task-left-open]").count()) throw new Error("刚回到收件箱几分钟，不该就提示「这条大概做完了，只是没关」");
      await settle(page, 200);
      await shot(page, size, scheme, "conversation-session-back-in-inbox");
      await page.locator(".conv-detail .conv-send.is-stop").click().catch(() => undefined);
      await noRound(page);
    });

    // Marked done without a reply: not a bare message with nothing under it.
    await step("单聊 · 做完没回话", async () => {
      await openMember(page, narrow, "聊天", "Review (Codex 云端)");
      await noRound(page);
      const box = page.locator(".conv-detail .conv-compose-input");
      await box.fill("做完不回的一条");
      await box.press("Enter");
      const mine = page.locator(".conv-detail .conv-msg.is-me", { hasText: "做完不回的一条" }).last();
      await mine.waitFor({ timeout: 10_000 });
      await mine.locator(".conv-receipt", { hasText: "处理完了" }).waitFor({ timeout: 15_000 }).catch(async () => {
        throw new Error(`做完没回话的消息下应说它处理完了、没在这里回复，实际是「${compactText(await mine.innerText())}」`);
      });
    });

    await step("单聊 · 不在收件箱", async () => {
      await openMember(page, narrow, "聊天", "Review (Codex 云端)");
      await noRound(page);
      const box = page.locator(".conv-detail .conv-compose-input");
      await box.fill("不在收件箱的时候发一条");
      await box.press("Enter");
      const mine = page.locator(".conv-detail .conv-msg.is-me", { hasText: "不在收件箱的时候发一条" }).last();
      await mine.waitFor({ timeout: 10_000 });
      const receipt = mine.locator(".conv-msg-meta", { hasText: "离开收件箱" });
      await receipt.waitFor({ timeout: 15_000 }).catch(async () => {
        throw new Error(`会话不在 inbox wait 时，消息下应说它在忙别的、离开了收件箱，实际是「${compactText(await mine.innerText())}」`);
      });
      if (!/5 分钟前/.test(await receipt.innerText())) throw new Error("应说它多久前离开收件箱");
      await settle(page, 200);
      await shot(page, size, scheme, "conversation-inbox-closed");
      // Added to it while it is still not opened: the box still counts it at
      // work (its stop button), so the foot says what it waits on, under
      // what you added, not only far above under the task.
      await page.locator(".conv-detail .conv-send.is-stop").waitFor({ timeout: 5_000 });
      await box.fill("补一句：顺便看下链接");
      await box.press("Enter");
      await page.locator(".conv-detail .conv-msg.is-me", { hasText: "补一句：顺便看下链接" }).last().waitFor({ timeout: 10_000 });
      const foot = page.locator(".conv-detail [data-testid=open-task-foot]");
      await foot.getByText("离开收件箱").waitFor({ timeout: 10_000 }).catch(async () => {
        throw new Error(`补充之后，输入框还在「干活」，底部应说它在等什么，实际底部是「${compactText(await page.locator(".conv-detail").innerText()).slice(-160)}」`);
      });
      const footBelow = await page.evaluate(() => {
        const f = document.querySelector(".conv-detail [data-testid=open-task-foot]");
        const add = [...document.querySelectorAll(".conv-detail .conv-msg.is-me")].filter((e) => e.textContent.includes("补一句：顺便看下链接")).pop();
        return !!f && !!add && !!(add.compareDocumentPosition(f) & Node.DOCUMENT_POSITION_FOLLOWING);
      });
      if (!footBelow) throw new Error("底部那行应在补充的话下面");
      await settle(page, 200);
      await shot(page, size, scheme, "conversation-open-task-foot");
      // It says which message it is about, and the way back sits right after the words.
      await foot.getByText(/^你 \d\d:\d\d 发的那条：$/).waitFor({ timeout: 5_000 });
      const gap = await foot.evaluate((f) => f.querySelector(".conv-stuck-jump").getBoundingClientRect().left - f.querySelector(".conv-stuck-text").getBoundingClientRect().right);
      if (gap > 16) throw new Error(`「跳过去」应紧跟在文字后面，实际隔了 ${Math.round(gap)}px`);
      await foot.getByRole("button", { name: "跳过去" }).click();
      await page.locator(".conv-detail .is-flash", { hasText: "不在收件箱的时候发一条" }).waitFor({ timeout: 5_000 });
      await page.locator(".conv-detail .conv-send.is-stop").click().catch(() => undefined);
      await noRound(page);
    });

    await step("单聊 · 在等助手", async () => {
      // It hands work to helpers in the background, says so, then says
      // nothing for minutes: its working line says what it waits for (not
      // a playful verb), and counts down as they finish.
      await openMember(page, narrow, "聊天", "Review (Codex 云端)");
      await noRound(page);
      const box = page.locator(".conv-detail .conv-compose-input");
      await box.fill("派助手并行改三个仓库");
      await box.press("Enter");
      const waitText = (n) => page.locator(".conv-detail", { hasText: `在等 ${n} 个助手做完：` });
      await waitText(3).waitFor({ timeout: 15000 });
      const line = await page.evaluate(() => {
        const el = [...document.querySelectorAll(".conv-detail .work-verb, .conv-detail .trace-title.is-verb")].find((x) => /在等 3 个助手/.test(x.textContent || ""));
        if (!el) return null;
        const r = el.getBoundingClientRect(), box = el.closest(".conv-detail").getBoundingClientRect();
        return { text: el.textContent, inside: r.right <= box.right + 1 && r.left >= box.left - 1 };
      });
      if (!line) throw new Error("在等助手时，工作行应写明在等几个助手");
      if (!line.text.includes("canvas-service 改动") || !line.text.includes("前端改动")) throw new Error(`工作行应列出助手在做什么：${line.text}`);
      if (!line.inside) throw new Error("工作行不能超出会话宽度");
      await shot(page, size, scheme, "conversation-waiting-helpers");
      await waitText(2).waitFor({ timeout: 8000 });
      if (await page.locator(".conv-detail", { hasText: "在等 2 个助手做完：canvas-service 改动、agent-worker 改动" }).count() !== 1) throw new Error("做完的助手应从工作行去掉");
      await page.locator(".conv-detail .conv-send.is-stop").click();
      await noRound(page);
    });

    await step("单聊 · 跑的时候看得到步骤", async () => {
      // While it works, the commands it already ran are listed above the line
      // of the one in hand (not folded inside that line); a click on the line
      // folds them; the answer in, the run folds to one line that opens them.
      await openMember(page, narrow, "聊天", "Review (Codex 云端)");
      await noRound(page);
      const box = page.locator(".conv-detail .conv-compose-input");
      await box.fill("连跑几条命令");
      await box.press("Enter");
      const run = page.locator(".conv-detail .trace").last();
      const list = run.locator(".trace-group.is-live [data-testid=trace-live-steps]");
      await page.waitForFunction(() => {
        const t = [...document.querySelectorAll(".conv-detail .trace")].pop();
        return (t?.querySelectorAll(".trace-group.is-live [data-testid=trace-live-steps] .trace-row.is-tool").length || 0) >= 3;
      }, null, { timeout: 15_000 });
      if (!(await list.locator(".trace-row.is-tool").first().innerText()).includes("rg -n 'agent loop' src")) throw new Error("跑的时候应列出已经跑过的命令，从第一条开始");
      const line = run.locator(".trace-group.is-live > button.trace-head");
      const order = await line.evaluate((b) => { const l = b.parentElement.querySelector("[data-testid=trace-live-steps]"); return !!l && l.getBoundingClientRect().bottom <= b.getBoundingClientRect().top + 1; });
      if (!order) throw new Error("正在做的那一步应在已做的步骤下面");
      // The loading line stands apart: the mushroom clear of the last step.
      const gap = await line.evaluate((b) => { const l = b.parentElement.querySelector("[data-testid=trace-live-steps]"); const m = b.querySelector("svg.work-sprite") || b; return m.getBoundingClientRect().top - l.getBoundingClientRect().bottom; });
      if (gap < 4) throw new Error(`加载行应和上面的步骤分开，蘑菇不能挨着最后一步：间距 ${gap}px`);
      await settle(page, 200);
      await shot(page, size, scheme, "chat-live-steps");
      // More than five done: the earlier ones behind one line, which opens them.
      const earlier = list.locator(".trace-earlier");
      await earlier.waitFor({ timeout: 10_000 });
      await earlier.click();
      await page.waitForFunction(() => {
        const t = [...document.querySelectorAll(".conv-detail .trace")].pop();
        return !t?.querySelector(".trace-earlier") && (t?.querySelectorAll("[data-testid=trace-live-steps] .trace-row.is-tool").length || 0) >= 6;
      }, null, { timeout: 5_000 });
      // A click on the line folds them away.
      await line.click();
      if (await list.count()) throw new Error("点正在做的那一行应收起已做的步骤");
      await line.click();
      await list.waitFor({ timeout: 3_000 });
      // The answer in: one line, steps and time.
      await page.locator(".conv-detail .conv-msg", { hasText: "看完了：它自己跑 agent loop。" }).last().waitFor({ timeout: 35_000 });
      await run.locator(".trace-fold", { hasText: "过程 · 7 步" }).waitFor({ timeout: 10_000 });
    });

    await step("单聊 · delta 正在长出来", async () => {
      await openMember(page, narrow, "聊天", "Review (Codex 云端)");
      await noRound(page);
      const box = page.locator(".conv-detail .conv-compose-input");
      await box.fill("逐字预览");
      await box.press("Enter");
      const thinking = page.locator(".conv-detail .trace-group.is-live", { hasText: "正在想…" }).last();
      await thinking.waitFor({ timeout: 6000 });
      if (await thinking.locator(".trace-body").count()) throw new Error("增量思考应默认折在步骤行里");
      const run = page.locator(".conv-detail .trace").last();
      const delta = run.locator(".trace-delta").last();
      await delta.waitFor({ timeout: 8000 });
      // Observe frames inside one poll, then the next suffix on the same
      // DOM node. A complete blob would have just one length throughout.
      const growth = await delta.evaluate(async (el) => {
        const samples = [];
        const until = performance.now() + 2300;
        while (performance.now() < until) {
          samples.push(el.textContent.length);
          await new Promise((r) => requestAnimationFrame(r));
        }
        return { lengths: [...new Set(samples)], connected: el.isConnected };
      });
      if (!growth.connected || growth.lengths.length < 5) throw new Error(`delta 应在原段落持续增长：${JSON.stringify(growth)}`);
      if (growth.lengths.some((n, i, a) => i && n < a[i - 1])) throw new Error("追加片段不应重播已有的字");
      await shot(page, size, scheme, "conversation-delta-growing");
      await delta.waitFor({ state: "hidden", timeout: 5000 });
      const complete = run.locator(".trace-say", { hasText: "不会重新开始，也不会整段闪现" });
      if (await complete.count() !== 1) throw new Error("完整正文应替换 delta，不能重复显示");
      const temporary = page.locator(".conv-detail .trace-delta", { hasText: "这段临时文字" });
      await temporary.waitFor({ timeout: 6000 });
      await temporary.waitFor({ state: "hidden", timeout: 5000 });
      // Opening the existing step line exposes the completed thinking once.
      await run.locator(".trace-group").first().locator("button.trace-head").click();
      if (await run.locator(".trace-row.is-thinking").count() !== 1) throw new Error("完整思考应替换增量思考");
      // The answer is in (20 s after it was sent): the whole process folds
      // to one line, steps and time, and opening that line shows the steps.
      await page.locator(".conv-detail .conv-msg", { hasText: "预览检查完成。" }).last().waitFor({ timeout: 25_000 });
      await page.waitForFunction(() => !document.querySelector(".conv-detail .trace.is-live, .conv-detail .trace.is-waiting"), null, { timeout: 10_000 });
      const folded = await run.evaluate((el) => {
        const btn = el.querySelector(".trace-fold");
        return { has: !!btn, open: btn?.getAttribute("aria-expanded"),
          head: btn?.querySelector(".trace-title")?.textContent || "" };
      });
      if (!folded.has) throw new Error("回复到了之后，过程应有可折叠的一行");
      if (folded.open !== "false") throw new Error("回复到了之后，过程应默认收起");
      if (!/^(过程 · \d+ 步 · |Steps · \d+ · )/.test(folded.head)) throw new Error(`收起的过程应写明步数和用时，实际是「${folded.head}」`);
      await shot(page, size, scheme, "conversation-process-folded");
      await run.locator(".trace-fold").click();
      await page.waitForFunction(() => [...document.querySelectorAll(".conv-detail .trace")].pop()
        ?.querySelector(".trace-fold")?.getAttribute("aria-expanded") === "true", null, { timeout: 5_000 });
      const inside = await run.evaluate((el) => ({
        steps: el.querySelectorAll(".trace-group, .trace-row, .trace-say").length,
        live: el.classList.contains("is-live"),
      }));
      if (inside.steps === 0) throw new Error("点开收起的过程后应能看到里面的步骤");
      if (inside.live) throw new Error("回复到了之后不该还有在动的过程");
      await shot(page, size, scheme, "conversation-process-opened");
      await noRound(page);
      await clickVisible(page, page.locator(".conv-head button").first());
    });

    await step("单聊 · 补充最近未关闭任务", async () => {
      await openMember(page, narrow, "聊天", "Review (Codex 云端)");
      await noRound(page);
      const older = await sendFromElsewhere("hub_studio", "review-cloud", "保留任务，等我补充");
      // The mock records milliseconds. Observe the first task before sending
      // the next one, so equal timestamps cannot erase their intended order.
      await page.waitForFunction((id) => !!document.querySelector(`[data-msg="${id}"]`), older.id, { timeout: 15000 });
      // (The mock answers 启动预览 after 7 seconds, 保留任务 after 20.)
      const newer = await sendFromElsewhere("hub_studio", "review-cloud", "启动预览：先回复这条新任务");
      await page.waitForFunction((id) => !!document.querySelector(`[data-msg="${id}"]`), newer.id, { timeout: 15000 });
      // The newer one is answered; the older one stays open.
      let reply = null;
      for (let i = 0; i < 30 && !reply; i++) {
        const th = await (await fetch(`http://${HOST}:${mockPort()}/app/hubs/hub_studio/threads/${newer.thread_id}`)).json();
        reply = th.messages?.find((m) => m.reply_to === newer.id && m.type === "reply") || null;
        if (!reply) await new Promise((r) => setTimeout(r, 500));
      }
      if (!reply) throw new Error("新任务没有收到回复");
      await page.locator(`[data-msg="${reply.id}"]`).waitFor({ timeout: 10_000 });
      const box = page.locator(".conv-detail .conv-compose-input");
      if (!(await box.getAttribute("placeholder")).includes("补充")) throw new Error("最新任务结束后，仍应补充给旧的未关闭任务");
      const sent = page.waitForRequest((req) => req.method() === "POST" && req.url().includes(`/messages/${older.id}/steer`));
      await box.fill("再检查旧任务的链接");
      await box.press("Enter");
      await sent;
      // In time: sent after the newer task's answer, it is drawn there (at
      // the foot, as you wrote it: no quote of the older task put on it),
      // not back up inside the older task's run above that answer.
      const added = page.locator(".conv-detail .conv-msg.is-me", { hasText: "再检查旧任务的链接" }).last();
      await added.waitFor({ timeout: 10000 });
      if (await added.locator(".conv-quote").count()) throw new Error("补充给旧任务的话不该自动加上引用");
      const below = await page.evaluate(([a, r]) => {
        const add = [...document.querySelectorAll(".conv-detail .conv-msg.is-me")].filter((e) => e.textContent.includes(a)).pop();
        const rep = document.querySelector(`[data-msg="${r}"]`);
        return !!add && !!rep && !!(rep.compareDocumentPosition(add) & Node.DOCUMENT_POSITION_FOLLOWING);
      }, ["再检查旧任务的链接", reply.id]);
      if (!below) throw new Error("新任务回答之后才补充的话，应排在那条回答下面");
      await shot(page, size, scheme, "conversation-supplement-older-open");
      // What the older task does after that (a long session goes on filing
      // its steps under it) goes on under what you added, never back up
      // above it, in the newer task's run (where it showed before).
      const after = new Date(Date.now() + 500).toISOString();
      const traceURL = `**/app/hubs/hub_studio/messages/${older.id}/trace*`;
      const traceReads=new Set();
      let closingTrace=false, traceFailure=null, primaryFailure=null;
      const rewriteTrace=async (route) => {
        if (closingTrace) { await route.continue(); return; }
        const response = await route.fetch();
        const json = await response.json();
        const seq = Math.max(0, ...(json.events || []).map((e) => e.seq)) + 1;
        json.events = [...(json.events || []),
          { seq, kind: "step", at: after, data: { kind: "text", text: "补充之后接着查旧任务的链接" } },
          { seq: seq + 1, kind: "step", at: after, data: { kind: "tool", tool: "Bash", id: "after-steer", input: "curl -I https://example.com" } }];
        await route.fulfill({ response, json });
      };
      const traceHandler=(route) => {
        // Retain every response until fulfillment finishes. Unrouting while
        // route.fetch is in flight can handle that route a second time.
        const read=rewriteTrace(route).catch((error)=>{traceFailure ??= error;});
        traceReads.add(read);
        void read.then(()=>traceReads.delete(read));
        return read;
      };
      await page.route(traceURL,traceHandler);
      try {
        const later = page.locator(".conv-detail .trace-say", { hasText: "补充之后接着查旧任务的链接" });
        await later.first().waitFor({ timeout: 15_000 });
        const order = await page.evaluate(([a]) => {
          const add = [...document.querySelectorAll(".conv-detail .conv-msg.is-me")].filter((e) => e.textContent.includes(a)).pop();
          const says = [...document.querySelectorAll(".conv-detail .trace-say")].filter((e) => e.textContent.includes("补充之后接着查旧任务的链接"));
          return { n: says.length, below: !!add && says.every((x) => !!(add.compareDocumentPosition(x) & Node.DOCUMENT_POSITION_FOLLOWING)) };
        }, ["再检查旧任务的链接"]);
        if (order.n !== 1 || !order.below) throw new Error(`补充之后旧任务做的事应接在补充下面，只出现一处（实际 ${order.n} 处，${order.below ? "在下面" : "有在上面的"}）`);
        await shot(page, size, scheme, "conversation-supplement-older-goes-on");
      } catch (error) {
        primaryFailure=error;
        throw error;
      } finally {
        closingTrace=true;
        await Promise.all([...traceReads]);
        await page.unroute(traceURL,traceHandler);
        if (traceFailure && !primaryFailure) throw traceFailure;
      }
      await fetch(`http://${HOST}:${mockPort()}/app/hubs/hub_studio/messages/${older.id}/stop`, { method: "POST" });
      await noRound(page);
      await clickVisible(page, page.locator(".conv-head button").first());
    });

    // A chat with nothing in it yet: the agent, large, and a question.
    // What was typed and not sent stays with its chat when you go to
    // another and come back; an empty box is one line, whatever its hint.
    // A note in your name (a workflow sends one when it is done) that comes
    // while your task is still at work: what the agent does after it goes
    // on under the note, never above it.
    await step("单聊 · 运行中来的备注", async () => {
      await openMember(page, narrow, "聊天", "Review (Codex 云端)");
      await noRound(page);
      const box = page.locator(".conv-detail .conv-compose-input");
      await box.fill("保留任务：运行中来一条备注");
      await box.press("Enter");
      const mine = page.locator(".conv-detail .conv-msg.is-me", { hasText: "保留任务：运行中来一条备注" }).last();
      await mine.waitFor({ timeout: 10_000 });
      await page.waitForFunction(() => {
        const els = [...document.querySelectorAll(".conv-detail .conv-msg.is-me[data-msg]")].filter((e) => e.textContent.includes("保留任务：运行中来一条备注"));
        return els.length && !els[els.length - 1].getAttribute("data-msg").startsWith("pending");
      }, null, { timeout: 10_000 });
      const task = { id: await mine.getAttribute("data-msg") };
      await sleep(600);
      const note = await sendFromElsewhere("hub_studio", "review-cloud", "[工作流「发版演练」完成了] 运行 run_smoke", { type: "note", of: task.id });
      const noteEl = page.locator(`.conv-detail [data-msg="${note.id}"]`);
      await noteEl.waitFor({ timeout: 15_000 });
      const after = new Date(new Date(note.created_at).getTime() + 500).toISOString();
      const traceURL = `**/app/hubs/hub_studio/messages/${task.id}/trace*`;
      await page.route(traceURL, async (route) => {
        const response = await route.fetch();
        const json = await response.json();
        const seq = Math.max(0, ...(json.events || []).map((e) => e.seq)) + 1;
        json.events = [...(json.events || []),
          { seq, kind: "step", at: after, data: { kind: "text", text: "备注之后接着做的事" } },
          { seq: seq + 1, kind: "step", at: after, data: { kind: "tool", tool: "Bash", id: "after-note", input: "git status" } }];
        await route.fulfill({ response, json });
      });
      try {
        await page.locator(".conv-detail .trace-say", { hasText: "备注之后接着做的事" }).first().waitFor({ timeout: 15_000 });
        const order = await page.evaluate((id) => {
          const n = document.querySelector(`.conv-detail [data-msg="${id}"]`);
          const says = [...document.querySelectorAll(".conv-detail .trace-say")].filter((e) => e.textContent.includes("备注之后接着做的事"));
          return { n: says.length, below: !!n && says.every((x) => !!(n.compareDocumentPosition(x) & Node.DOCUMENT_POSITION_FOLLOWING)) };
        }, note.id);
        if (order.n !== 1 || !order.below) throw new Error(`备注之后对方做的事应接在备注下面，只出现一处（实际 ${order.n} 处，${order.below ? "在下面" : "有在上面的"}）`);
        await settle(page, 200);
        await shot(page, size, scheme, "chat-note-mid-run");
      } finally {
        await page.unroute(traceURL);
        await fetch(`http://${HOST}:${mockPort()}/app/hubs/hub_studio/messages/${task.id}/stop`, { method: "POST" });
      }
      await noRound(page);
    });

    // An agent's own name in a message (cloud-7, review-cloud) reads as its
    // name for people and opens its chat; not in a path or in code.
    await step("单聊 · agent 名字变成链接", async () => {
      // (and a short name people write: cloud-7 for cloud-7-claude-rmv6)
      const routeURL = /\/app\/overview(\?|$)/;
      // The App polls this every 5s, so a handler can still be running when
      // the step ends (unroute, reload). Each one is kept and waited for
      // before the reload, and never left to reject on its own (that killed
      // the whole run). A request already finished elsewhere (the page
      // navigated, or it was unrouted) is the only thing let go; any other
      // error fails the step.
      const inflight = new Set();
      const routeErrors = [];
      await page.route(routeURL, (route) => {
        const handled = (async () => {
          const response = await route.fetch();
          const json = await response.json();
          const list = (json.hubs || []).find((h) => h.id === "hub_studio")?.overview?.agents;
          const model = list?.find((x) => x.agent?.kind === "agent");
          if (list && model && !list.some((x) => x.agent.name === "cloud-7-claude-rmv6")) {
            list.push({ ...model, agent: { ...model.agent, id: "ag_cloud7", name: "cloud-7-claude-rmv6", display_name: "移动端工程师", avatar: undefined } });
          }
          await route.fulfill({ response, json });
        })().catch(async (e) => {
          if (/Route is already handled/.test(String(e?.message || e))) return;
          routeErrors.push(e);
          await route.abort().catch(() => undefined);
        });
        inflight.add(handled);
        void handled.finally(() => inflight.delete(handled));
        return handled;
      });
      await page.reload({ waitUntil: "domcontentloaded" });
      await page.locator(".app-shell").waitFor();
      try {
      await openMember(page, narrow, "聊天", "Myco (Grok)");
      const anchor = await page.locator(".conv-detail .conv-msg[data-msg]").last().getAttribute("data-msg");
      const note = await sendFromElsewhere("hub_studio", "grok-agent-7c2e", "请交给 review-cloud 看看，@pm-codex 也看一下，再转给 cloud-7。路径 ~/code/review-cloud/x 和 `review-cloud` 保持原样。", { type: "note", of: anchor });
      const bubble = page.locator(`.conv-detail [data-msg="${note.id}"]`);
      await bubble.waitFor({ timeout: 15_000 });
      const links = bubble.locator("a.md-agent");
      await links.first().waitFor({ timeout: 10_000 });
      const got = await links.evaluateAll((els) => els.map((a) => [a.textContent, a.getAttribute("title")]));
      if (JSON.stringify(got) !== JSON.stringify([["Review (Codex 云端)", "review-cloud"], ["PM (Codex)", "pm-codex"], ["移动端工程师", "cloud-7-claude-rmv6"]])) throw new Error(`正文里的 agent 名字应换成它的名字并做成链接，实际 ${JSON.stringify(got)}`);
      const text = await bubble.innerText();
      if (!text.includes("~/code/review-cloud/x")) throw new Error(`路径里的名字不该替换，实际「${text}」`);
      if ((await bubble.locator("code").innerText()) !== "review-cloud") throw new Error("代码里的名字不该替换");
      if (text.includes("@pm-codex") || text.includes("@PM")) throw new Error(`@名字应整个换成链接，实际「${text}」`);
      // (the last message, yours: its time, shown with the pointer on it,
      // keeps clear of what is below)
      if (await page.locator(`.conv-timeline > .conv-msg.is-me:last-child[data-msg="${note.id}"]`).count()) {
        await bubble.locator(".conv-bubble").first().hover();
        await settle(page, 250);
        const foot = await bubble.evaluate((el) => {
          const meta = el.querySelector(".conv-msg-meta");
          const below = el.closest(".conv-detail")?.querySelector(".conv-compose, .conv-observe");
          return meta && below ? Math.round(below.getBoundingClientRect().top - meta.getBoundingClientRect().bottom) : null;
        });
        if (foot !== null && foot < 8) throw new Error(`最后一条消息的时间行离下面太近：${foot}px`);
      }
      await settle(page, 200);
      await shot(page, size, scheme, "chat-agent-name-links");
      await links.first().click();
      await page.locator(".conv-detail .conv-head", { hasText: "Review (Codex 云端)" }).first().waitFor({ timeout: 15_000 });
      } finally {
        await page.unroute(routeURL);
        await Promise.allSettled([...inflight]);
        await page.reload({ waitUntil: "domcontentloaded" });
        await page.locator(".app-shell").waitFor();
        // (a handler's own error is the cause of whatever failed after it)
        if (routeErrors.length) throw routeErrors[0];
      }
    });

    await step("单聊 · 发文件", async () => {
      await openMember(page, narrow, "聊天", "Review (Codex 云端)");
      const box = page.locator(".conv-compose-box");
      await box.locator("input[type=file]").setInputFiles({ name: "2026 年第四季度发布计划与官网改版需求说明.txt", mimeType: "text/plain", buffer: Buffer.from("hello") });
      await page.locator(".conv-compose-input").evaluate((el) => {
        const dt = new DataTransfer();
        dt.items.add(new File(["png"], "image.png", { type: "image/png" }));
        el.dispatchEvent(new ClipboardEvent("paste", { clipboardData: dt, bubbles: true, cancelable: true }));
      });
      await box.locator(".att-chip").nth(1).waitFor({ timeout: 10_000 });
      await page.waitForFunction(() => !document.querySelector(".conv-compose-box .att-spin"), null, { timeout: 10_000 });
      // Tiles of one size: a picture is its thumbnail alone; a file shows
      // its name cut in the middle, the kind kept.
      const tiles = await box.locator(".att-chip").evaluateAll((els) => els.map((e) => {
        const r = e.getBoundingClientRect();
        return { w: r.width, h: r.height, picture: e.classList.contains("is-picture"), name: e.querySelector(".att-name")?.textContent || "" };
      }));
      if (tiles.some((x) => Math.abs(x.w - tiles[0].w) > 1 || Math.abs(x.h - tiles[0].h) > 1)) throw new Error(`文件块应一样大：${JSON.stringify(tiles)}`);
      if (tiles.some((x) => x.picture && x.name)) throw new Error("图片只显示缩略图，不显示文件名");
      const file = tiles.find((x) => !x.picture);
      if (!file || !file.name.endsWith(".txt") || !file.name.includes("…")) throw new Error(`长文件名应从中间省略、保留扩展名，实际「${file?.name}」`);
      await settle(page, 300);
      await shot(page, size, scheme, "conversation-attach");
      // A picture not sent yet opens full size, to see what it was; no
      // Save (it is yours already); Esc closes it and it is still there.
      await box.locator(".att-chip.is-picture .att-thumb-btn").first().click();
      const big = page.locator(".lightbox");
      await big.waitFor({ timeout: 5_000 });
      if (!(await big.locator(".lightbox-img").getAttribute("src"))?.startsWith("blob:") && !(await big.locator(".lightbox-img").getAttribute("src"))?.startsWith("data:")) throw new Error("没发出去的图片应能看大图");
      if (await big.locator(".lightbox-btn", { hasText: "保存" }).count()) throw new Error("没发出去的图片不该有「保存」");
      await page.keyboard.press("Escape");
      await big.waitFor({ state: "detached", timeout: 5_000 });
      if ((await box.locator(".att-chip").count()) !== 2) throw new Error("看完大图，待发的文件应还在");
      // A tall picture (a long screenshot) fits the window, in the middle.
      await page.locator(".conv-compose-input").evaluate(async (el) => {
        const c = document.createElement("canvas");
        c.width = 300; c.height = 3000;
        const g = c.getContext("2d"); g.fillStyle = "#4a8"; g.fillRect(0, 0, 300, 3000);
        const blob = await new Promise((ok) => c.toBlob(ok, "image/png"));
        const dt = new DataTransfer();
        dt.items.add(new File([blob], "长截图.png", { type: "image/png" }));
        el.dispatchEvent(new ClipboardEvent("paste", { clipboardData: dt, bubbles: true, cancelable: true }));
      });
      await box.locator(".att-chip").nth(2).waitFor({ timeout: 10_000 });
      await page.waitForFunction(() => !document.querySelector(".conv-compose-box .att-spin"), null, { timeout: 10_000 });
      await box.locator(".att-chip.is-picture .att-thumb-btn").last().click();
      await big.waitFor({ timeout: 5_000 });
      await page.waitForFunction(() => (document.querySelector(".lightbox-img")?.naturalHeight || 0) > 0, null, { timeout: 5_000 });
      const fit = await page.locator(".lightbox-img").evaluate((img) => {
        const r = img.getBoundingClientRect();
        return { top: r.top, bottom: r.bottom, mid: (r.top + r.bottom) / 2, h: window.innerHeight };
      });
      if (fit.top < 0 || fit.bottom > fit.h) throw new Error(`长图应整张在窗口里，实际 ${Math.round(fit.top)}–${Math.round(fit.bottom)} / ${fit.h}`);
      if (Math.abs(fit.mid - (56 + (fit.h - 88) / 2)) > 4) throw new Error(`长图应上下居中，中线在 ${Math.round(fit.mid)}`);
      // It zooms: the bar's + and the level, a double-click (to its own
      // pixels: this one was made smaller to fit), dragging it around,
      // Ctrl with the wheel, and 0 back to the window.
      const level = big.locator("[data-testid=lightbox-zoom-level]");
      // Decoding sets naturalHeight before React commits the onLoad update.
      // Wait for the displayed measurement, rather than treating its empty
      // loading label as 0%. Keep the fit/zoom assertions below unchanged.
      await page.waitForFunction(() => /^\d+%$/.test(document.querySelector("[data-testid=lightbox-zoom-level]")?.textContent || ""), null, { timeout: 5_000 });
      const pct = async () => Number((await level.innerText()).replace("%", ""));
      const scaleOf = () => page.locator(".lightbox-img").evaluate((img) => {
        const m = /scale\(([\d.]+)\)/.exec(img.style.transform || "");
        const t = /translate\(([-\d.]+)px, ([-\d.]+)px\)/.exec(img.style.transform || "");
        return { s: m ? Number(m[1]) : 1, x: t ? Number(t[1]) : 0, y: t ? Number(t[2]) : 0 };
      });
      const fitPct = await pct();
      if (!(fitPct > 0 && fitPct < 100)) throw new Error(`缩小放进窗口的长图，比例应小于 100%，实际 ${fitPct}%`);
      if (!(await big.locator("[data-testid=lightbox-zoom-out]").isDisabled())) throw new Error("适合窗口时不该还能缩小");
      await big.locator("[data-testid=lightbox-zoom-in]").click();
      if (Math.abs((await scaleOf()).s - 1.5) > 0.01) throw new Error(`点放大应放大 1.5 倍，实际 ${JSON.stringify(await scaleOf())}`);
      if ((await pct()) <= fitPct) throw new Error("放大后比例应变大");
      await page.keyboard.press("0");
      if ((await scaleOf()).s !== 1) throw new Error("按 0 应回到适合窗口");
      const ibox = await page.locator(".lightbox-img").boundingBox();
      await page.mouse.dblclick(ibox.x + ibox.width / 2, ibox.y + ibox.height / 2);
      await page.waitForFunction(() => /scale/.test(document.querySelector(".lightbox-img")?.style.transform || ""), null, { timeout: 3_000 });
      if (Math.abs((await pct()) - 100) > 1) throw new Error(`双击应放到原始大小（100%），实际 ${await pct()}%`);
      const before = await scaleOf();
      await page.mouse.move(ibox.x + ibox.width / 2, ibox.y + ibox.height / 2);
      await page.mouse.down();
      await page.mouse.move(ibox.x + ibox.width / 2, ibox.y + ibox.height / 2 + 120, { steps: 6 });
      await page.mouse.up();
      const after = await scaleOf();
      if (!(after.y > before.y + 60)) throw new Error(`放大后拖动应能移动图片，实际 ${before.y} → ${after.y}`);
      if (!(await page.locator(".lightbox").isVisible())) throw new Error("拖动图片不该关掉大图");
      await settle(page, 200);
      await shot(page, size, scheme, "lightbox-zoomed");
      await page.keyboard.down("Control");
      await page.mouse.wheel(0, 120);
      await page.keyboard.up("Control");
      if (!((await scaleOf()).s < after.s)) throw new Error("Ctrl+滚轮向下应缩小");
      await page.keyboard.press("0");
      if ((await scaleOf()).s !== 1) throw new Error("按 0 应回到适合窗口");
      // A mouse wheel zooms too.
      await page.mouse.move(ibox.x + ibox.width / 2, ibox.y + ibox.height / 2);
      await page.mouse.wheel(0, -100);
      if (!((await scaleOf()).s > 1)) throw new Error("鼠标滚轮向上应放大");
      await page.keyboard.press("Escape");
      await big.waitFor({ state: "detached", timeout: 5_000 });
      // Files not sent yet stay with their chat, as typed words do: to
      // another chat (its box has none) and back, they are still there.
      await openMember(page, narrow, "聊天", "legacy-codex");
      await page.locator(".conv-detail .conv-head h2", { hasText: "legacy-codex" }).waitFor({ timeout: 10_000 });
      if (await page.locator(".conv-compose-box .att-chip").count()) throw new Error("别的会话的输入框不该带着这里没发的文件");
      // A report with no run to sit in is a line of its own, rendered as
      // a run's reports are (not its Markdown source).
      const loose = page.locator(".conv-detail .conv-progress", { hasText: "旧日志" });
      await loose.waitFor({ timeout: 10_000 });
      const looseText = await loose.innerText();
      if (looseText.includes("**") || !(await loose.locator("strong").count()) || (await loose.locator("li li, ul li").count()) < 2) throw new Error(`单独一行的进展应渲染 Markdown，实际是「${looseText}」`);
      await openMember(page, narrow, "聊天", "Review (Codex 云端)");
      await box.locator(".att-chip").nth(2).waitFor({ timeout: 10_000 });
      if ((await box.locator(".att-chip").count()) !== 3) throw new Error("切走再回来，没发的文件应还在");
      await page.waitForFunction(() => { const img = [...document.querySelectorAll(".conv-compose-box .att-chip.is-picture .att-thumb")].pop(); return !!img && img.complete && img.naturalWidth > 0; }, null, { timeout: 5_000 })
        .catch(() => { throw new Error("切回来后图片缩略图应还能显示"); });
      await box.locator(".att-chip").nth(2).locator(".att-x").click();
      await page.waitForFunction(() => document.querySelectorAll(".conv-compose-box .att-chip").length === 2, null, { timeout: 5_000 });
      await page.locator(".conv-compose-input").focus();
      await noRound(page);
      await page.locator(".conv-compose-input").press("Enter");
      const sent = page.locator(".conv-msg.is-me", { hasText: "发来 2 个文件" }).last();
      await sent.waitFor({ timeout: 20_000 });
      if ((await sent.locator(".conv-attach").count()) !== 2) throw new Error("发出去的消息应带上两个文件");
      if (await box.locator(".att-chip").count()) throw new Error("发出去后，输入框里的文件应该清空");
      // Its progress (the mock reports one after 3s) is part of the run
      // under the task, not a loose grey line; while it works, the
      // mushroom stays at the very bottom.
      const run = page.locator(".conv-detail .trace").last();
      // The mock answers after 6s. A slower renderer may reach this check
      // after the process correctly folded; explicitly open it for inspection.
      // Wait for the existing plan first, so the trace has loaded its controls.
      await run.locator(".trace-plan .trace-plan-item", { hasText: "读一下相关代码" }).waitFor({ timeout: 10_000 });
      const processToggle = run.locator(":scope > .trace-fold");
      if (await processToggle.count()) {
        // Choose open explicitly, so a reply arriving during the assertions
        // cannot fold it. A running process initially opens by default only.
        await processToggle.click();
        if ((await processToggle.getAttribute("aria-expanded")) !== "true") await processToggle.click();
        if ((await processToggle.getAttribute("aria-expanded")) !== "true") throw new Error("检查进展前应展开这条任务的过程");
      }
      await run.locator(".trace-reports .trace-report", { hasText: "正在处理" }).waitFor({ timeout: 10_000 });
      // A plan reported as a checklist is a to-do card at the top of the
      // run (ticked off as it goes), not a line of text.
      if (await run.locator(".trace-reports .trace-report", { hasText: "读一下相关代码" }).count()) throw new Error("清单式的进展应显示成计划卡片，不再是一行文字");
      if (await page.locator(".conv-detail .conv-progress", { hasText: "正在处理" }).count()) throw new Error("进展应写在任务的工作过程里，不是单独一行");
      const wrongOrder = await run.evaluate((el) => {
        const kids = [...el.children];
        const say = kids.findIndex((c) => c.classList.contains("trace-reports"));
        const wait = kids.findIndex((c) => c.classList.contains("trace-wait"));
        return wait >= 0 && wait < say;
      });
      if (wrongOrder) throw new Error("“捣鼓中”应在进展下面");
      // The plan of the task at work is pinned at the top of the chat, by
      // itself: one line with how far it is, opened to the list, folded
      // back, and closed for this task.
      const bar = page.locator(".conv-detail [data-testid=plan-bar]");
      await bar.waitFor({ timeout: 10_000 });
      await page.waitForFunction(() => /计划 2\/3/.test(document.querySelector(".conv-detail [data-testid=plan-bar]")?.textContent || ""), null, { timeout: 10_000 });
      // (正在 while it runs; 下一步 once the mock's short task is over)
      if (!/(正在|下一步)：跑测试/.test(await bar.innerText())) throw new Error(`置顶的计划应说做到哪一步，实际「${await bar.innerText()}」`);
      const barTop = await bar.evaluate((el) => el.getBoundingClientRect().top);
      const scrollTop = await page.locator(".conv-detail .conv-scroll").evaluate((el) => el.getBoundingClientRect().top);
      if (barTop > scrollTop) throw new Error("置顶的计划应在聊天内容上面，不随聊天滚动");
      await bar.locator(".plan-bar-toggle").click();
      await bar.locator(".trace-plan-item", { hasText: "动手改" }).waitFor({ timeout: 5_000 });
      await settle(page, 300);
      await shot(page, size, scheme, "chat-plan-bar");
      await bar.locator(".plan-bar-toggle").click();
      await bar.locator(".trace-plan").waitFor({ state: "detached", timeout: 5_000 });
      // Once the task is over with a step still open, the plan stays
      // pinned, saying what is next (a coordinator's board outlives a task).
      await page.waitForFunction(() => /下一步：跑测试/.test(document.querySelector(".conv-detail [data-testid=plan-bar]")?.textContent || ""), null, { timeout: 20_000 })
        .catch(() => { throw new Error("任务结束后还有没做完的计划，应继续置顶并写「下一步：…」"); });
      await page.waitForTimeout(9000);
      if (!(await bar.count())) throw new Error("没做完的计划不该自己消失");
      await bar.locator(".plan-bar-close").click();
      await bar.waitFor({ state: "detached", timeout: 5_000 });
      await page.waitForTimeout(2500);
      if (await page.locator(".conv-detail [data-testid=plan-bar]").count()) throw new Error("关掉的计划不该再置顶回来");
      await clickVisible(page, page.locator(".conv-head button").first());
    });

    // Execution survives quiet output and presentation cuts. Captions must
    // come from this task and remain fresh, never from a previous release.
    await step("单聊 · 运行提示持续且状态不过期", async () => {
      const base = Date.now();
      const stamp = (age) => new Date(base - age).toISOString();
      const tid = `loading-${size.width}-${scheme}`;
      let phase = "inline", freshStatus = false, endedAt = "";
      const task = { id: tid, thread_id: tid, from: "@console:alice-mac", to: "review-cloud", type: "task", status: "acked",
        body: "核对最新下载链接", created_at: stamp(300_000), updated_at: stamp(1_000), active_at: stamp(1_000) };
      const note = { ...task, id: `${tid}-note`, from: "review-cloud", to: task.from, type: "note", status: "done", body: "后台检查仍在继续", created_at: stamp(150_000) };
      const progress = { ...note, id: `${tid}-progress`, type: "progress", reply_to: tid, body: "正在核对最新的校验和", created_at: stamp(1_000) };
      const old = { ...progress, id: `${tid}-old`, body: "旧任务的过时状态", created_at: stamp(180_000) };
      const newer = { ...task, id: `${tid}-newer`, status: "done", body: "另一件已完成的小事", created_at: stamp(120_000) };
      const answer = { ...note, id: `${tid}-answer`, reply_to: newer.id, type: "reply", body: "另一件已完成", created_at: stamp(90_000) };
      const polls = /\/app\/hubs\/hub_studio\/exchanges(\?|$)/;
      const trace = `**/app/hubs/hub_studio/messages/${tid}*/trace*`;
      const overview = /\/app\/overview(\?|$)/;
      const messages = async (route) => {
        const q = new URL(route.request().url()).searchParams;
        const pair = [q.get("a"), q.get("b")];
        const owner = pair.find((x) => x?.startsWith("@console:"));
        if (!pair.includes("review-cloud") || !owner) return route.continue();
        task.from = newer.from = owner;
        note.to = progress.to = old.to = answer.to = owner;
        const list = [task];
        if (phase === "split") list.push(newer, answer);
        else if (phase !== "inline") list.push(old, note);
        if (phase === "fresh") list.push(progress);
        return route.fulfill({ json: { messages: list.sort((a, b) => b.created_at.localeCompare(a.created_at)), more: false } });
      };
      const traces = async (route) => {
        if (!new URL(route.request().url()).pathname.endsWith(`/messages/${tid}/trace`)) return route.fulfill({ json: { message: newer.id, status: "done", events: [] } });
        const events = [{ seq: 1, kind: "step", at: stamp(180_000), data: { kind: "text", text: "检查请求已发出" } }];
        if (phase === "split") events.push(
          { seq: 2, kind: "step", at: stamp(170_000), data: { kind: "turn_end" } },
          { seq: 3, kind: "step", at: stamp(60_000), data: { kind: "tool", tool: "Bash", id: "resumed", input: "make test" } });
        if (phase === "ended") events.push({ seq: 4, kind: "step", at: endedAt, data: { kind: "turn_end" } });
        return route.fulfill({ json: { message: tid, status: "acked", events } });
      };
      const status = async (route) => {
        const response = await route.fetch(); const json = await response.json();
        for (const hub of json.hubs || []) for (const st of hub.overview?.agents || []) if (st.agent.name === "review-cloud") {
          st.agent.status_text = freshStatus ? "刚刚报告的当前工作" : "旧版本很久之前已发布";
          st.agent.status_at = freshStatus ? stamp(1_000) : stamp(3600_000);
        }
        await route.fulfill({ response, json });
      };
      await page.route(polls, messages); await page.route(trace, traces); await page.route(overview, status);
      try {
        await openMember(page, narrow, "聊天", "Review (Codex 云端)");
        await page.locator(`[data-msg="${tid}"]`).waitFor({ timeout: 15_000 });
        // Let trace lifecycle feedback propagate: the old heuristic removes it.
        await page.waitForTimeout(2500);
        if (await page.locator(".conv-detail .work-sprite").count() !== 1) throw Error("静默三分钟但仍执行时应有且仅有一个 loading");
        phase = "foot";
        await page.locator(`[data-msg="${note.id}"]`).waitFor({ timeout: 15_000 });
        const line = page.locator(".conv-detail .work-line");
        await line.waitFor({ timeout: 10_000 });
        if (/旧版本|过时状态/.test(await line.innerText())) throw Error("不能把过时进展或长期状态当作当前工作");
        await shot(page, size, scheme, "chat-working-no-stale-caption");
        freshStatus = true;
        await page.waitForFunction(() => document.querySelector(".conv-detail .work-line")?.textContent.includes("刚刚报告的当前工作"), null, { timeout: 15_000 });
        phase = "fresh";
        await page.waitForFunction(() => document.querySelector(".conv-detail .work-line")?.textContent.includes("正在核对最新的校验和"), null, { timeout: 15_000 });
        await shot(page, size, scheme, "chat-working-current-caption");
        // A long status stays inside the chat (cut, whole on hover), not
        // under the pane beside it.
        const fits = await page.evaluate(() => {
          const verb = document.querySelector(".conv-detail .work-line .work-verb");
          const tl = document.querySelector(".conv-detail .conv-timeline");
          if (!verb || !tl) return null;
          const old = verb.textContent;
          verb.textContent = "另一件 Hub 的事，需要你在 VPS 上跑一条命令：线上 Hub 进程一直占半个核（2 核的 VPS），想看看是哪个请求在转，跑完把输出贴回来。".repeat(3);
          const line = verb.closest(".work-line").getBoundingClientRect(), box = tl.getBoundingClientRect();
          const out = Math.round(Math.max(line.right, verb.getBoundingClientRect().right) - box.right);
          verb.textContent = old;
          return out;
        });
        if (fits === null || fits > 0) throw Error(`很长的工作状态应留在对话里，不该超出 ${fits}px`);
        // Close and reopen so all independently numbered trace windows start
        // from sequence zero, as when returning to a long conversation.
        await clickVisible(page, page.locator(".conv-head button").first());
        phase = "split";
        await openMember(page, narrow, "聊天", "Review (Codex 云端)");
        await page.locator(`[data-msg="${answer.id}"]`).waitFor({ timeout: 15_000 });
        await page.waitForTimeout(2500);
        if (await page.locator(".conv-detail .work-sprite").count() !== 1) throw Error("旧任务在较新回复后继续执行时，不能用被裁切的历史过程判定暂停");
        phase = "ended"; endedAt = new Date().toISOString();
        await page.waitForFunction(() => !document.querySelector(".conv-detail .work-sprite"), null, { timeout: 20_000 });
      } finally {
        await page.unroute(polls, messages); await page.unroute(trace, traces); await page.unroute(overview, status);
        await clickVisible(page, page.locator(".conv-head button").first());
      }
    });

    // A poor network: the chat's polls get no answer. After a few polls
    // it says so (the agent may well be at work) instead of calling a
    // task stuck, and the notice goes once answers come again.
    await step("单聊 · 网络不好", async () => {
      await openMember(page, narrow, "聊天", "Review (Codex 云端)");
      await noRound(page);
      const polls = /\/app\/hubs\/[^/]+\/(exchanges|thread)/;
      // Nothing at work: however long the polls go unanswered, no notice
      // (it has nothing more to say).
      await page.route(polls, (route) => route.abort());
      try {
        await page.waitForTimeout(22_000);
        if (await page.locator("[data-testid=chat-behind]").count()) throw new Error("没有在干活的任务时，不该提示网络不好");
      } finally {
        await page.unroute(polls);
      }
      // At work, then the polls go unanswered: it says the network is poor.
      const box = page.locator(".conv-detail .conv-compose-input");
      const said = page.locator(".conv-detail .trace-reports .trace-report", { hasText: "正在处理" });
      const before = await said.count();
      await box.fill("把发布分支同步一下 main");
      await box.press("Enter");
      // (at work: it has picked this one up and said something; an earlier
      // task's progress does not count)
      await page.waitForFunction((n) => document.querySelectorAll(".conv-detail .trace-reports .trace-report").length > 0
        && [...document.querySelectorAll(".conv-detail .trace-reports .trace-report")].filter((e) => e.textContent?.includes("正在处理")).length > n, before, { timeout: 20_000 });
      await page.route(polls, (route) => route.abort());
      try {
        await page.locator("[data-testid=chat-behind]").waitFor({ timeout: 40_000 });
        if (await page.locator(".conv-detail .conv-stuck").count()) throw new Error("网络不好时不该说任务卡住");
        // (in the chat's column: as wide as the input box, not the pane)
        {
          const note = await page.locator("[data-testid=chat-behind]").boundingBox();
          const box = await page.locator("[data-testid=chat-behind]").locator("xpath=..").locator(".conv-compose-box").boundingBox();
          if (!note || !box || Math.abs(note.x - box.x) > 1 || Math.abs(note.width - box.width) > 1) {
            throw new Error(`「网络不太好」应和输入框一样宽、对齐：提示 ${Math.round(note?.x)}+${Math.round(note?.width)}，输入框 ${Math.round(box?.x)}+${Math.round(box?.width)}`);
          }
        }
        await settle(page, 150);
        await shot(page, size, scheme, "chat-behind");
      } finally {
        await page.unroute(polls);
      }
      await page.locator("[data-testid=chat-behind]").waitFor({ state: "detached", timeout: 20_000 });
    });

    // Two messages before either is answered: each answer that does not
    // follow its question quotes it; a run's time and cost sit with its
    // answer, not under the steps.
    await step("单聊 · 晚到的回复引用原话", async () => {
      await openMember(page, narrow, "聊天", "Review (Codex 云端)");
      // The file task of the previous step may still be running: Enter would
      // add to it, so wait for it to end.
      await noRound(page);
      const box = page.locator(".conv-detail .conv-compose-input");
      const firstSent=page.waitForResponse((response)=>response.request().method()==="POST" && new URL(response.url()).pathname==="/app/hubs/hub_studio/messages");
      await box.fill("第一件：把发布说明整理一下");
      await box.press("Enter");
      const firstTask=await (await firstSent).json();
      await page.locator(`[data-msg="${firstTask.id}"]`).waitFor({ timeout: 20_000 });
      // The second task arrives from "another device" while the first runs:
      // in the box it would now be a supplement, not a second task.
      await sendFromElsewhere("hub_studio", "review-cloud", "第二件：顺便看看下载页的链接",{thread_id:firstTask.thread_id});
      const quoted=page.locator(".conv-detail .conv-quote-text", { hasText: "第一件" }).last();
      await quoted.waitFor({ timeout: 25_000 });
      // (only answers quote: what you sent, a supplement too, never gets one)
      if (await page.locator(".conv-detail .conv-msg.is-me .conv-quote").count()) throw new Error("自己发的消息（包括补充）不该自动加上引用");
      await noRound(page);
      // A stopped task from an earlier case may legitimately retain its
      // own trace footer. Check the new turns, after this case's question.
      const misplaced=await page.evaluate((id)=>{
        const first=document.querySelector(`[data-msg="${id}"]`);
        if (!first) throw new Error("The new question disappeared");
        return [...document.querySelectorAll(".conv-detail .trace-foot")].filter((foot)=>first.compareDocumentPosition(foot)&Node.DOCUMENT_POSITION_FOLLOWING).length;
      },firstTask.id);
      if (misplaced) throw new Error("耗时和费用应跟着本轮回复（复制按钮那一行），不在过程下面");
      await quoted.locator("xpath=ancestor::div[contains(concat(' ',normalize-space(@class),' '),' conv-msg ')][1]").locator(".conv-usage").waitFor({ state: "attached", timeout: 10_000 });
      await clickVisible(page, page.locator(".conv-head button").first());
    });

    // A picture an agent sends shows as a thumbnail and opens full size; a
    // file that is not one saves to Downloads.
    // Replies that grow in while you watch: their pictures wait for their
    // words, and one still growing finishes at once when a newer message
    // comes below it (several answers arriving together read in order).
    await step("单聊 · 回复长出来的顺序", async () => {
      const replies = (extra) => fetch(`http://${HOST}:${mockPort()}/app/mock/replies`, { method: "POST", headers: { "content-type": "application/json" }, body: JSON.stringify({ agent: "review-cloud", ...extra }) });
      await replies({ prepare: true });
      await page.reload();
      await page.locator(".app-shell").waitFor({ timeout: 20_000 });
      await openMember(page, narrow, "聊天", "Review (Codex 云端)");
      await noRound(page);
      await page.waitForTimeout(2500);
      await page.evaluate(() => {
        const w = window;
        w.__revealBad = [];
        w.__revealSeen = 0;
        const check = () => {
          for (const chat of document.querySelectorAll(".conv-detail")) {
            const msgs = [...chat.querySelectorAll(".conv-msg")];
            msgs.forEach((m, i) => {
              if (!m.querySelector(".reveal.is-growing")) return;
              w.__revealSeen++;
              if (m.querySelector(".conv-attach")) w.__revealBad.push("图片先于文字出来");
              if (i < msgs.length - 1) w.__revealBad.push("新消息出来了，旧消息还在长");
            });
          }
        };
        // (a moment after each change: a newer message and the older one
        // finishing land in the same breath)
        let last = "";
        w.__revealTimer = window.setInterval(() => {
          const now = [...document.querySelectorAll(".conv-detail .conv-msg")].map((m) => (m.querySelector(".reveal.is-growing") ? "g" : "-")).join("");
          if (now !== last) { last = now; window.setTimeout(check, 120); }
        }, 40);
      });
      await replies({ gap: 700, tag: `（${size.width} ${scheme}）` });
      await page.waitForTimeout(6_000);
      const r = await page.evaluate(() => { window.clearInterval(window.__revealTimer); return { bad: [...new Set(window.__revealBad)], seen: window.__revealSeen }; });
      if (r.bad.length) throw new Error(`回复长出来的顺序不对：${r.bad.join("；")}`);
      if (!r.seen) throw new Error("两段长回答应该长出来（不是一下子出现）");
    });

    await step("单聊 · 图片附件", async () => {
      await openMember(page, narrow, "聊天", "Review (Codex 云端)");
      await noRound(page);
      // The mock's answers take turns, one in four carries a picture: four
      // tasks (as from another device, so none is a supplement to another).
      // The first asks for a screenshot: one comes with a progress update.
      for (let i = 0; i < 4; i++) await sendFromElsewhere("hub_studio", "review-cloud", i === 0 ? "图片附件 1：改完截图给我看" : `图片附件 ${i + 1}`);
      // Several at work at once: one loading in the chat, the newest; the
      // older ones still open stand still.
      for (let t = 0; t < 20; t++) {
        // (a standing mushroom reads as a loading too: the others get a dot)
        const n = await page.locator(".conv-detail .work-sprite").count();
        if (n > 1) throw new Error(`聊天里同时只该有一个 loading（蘑菇），现在有 ${n} 个`);
        await page.waitForTimeout(150);
      }
      // Keep the loading assertion above live. Attachment interactions need a
      // finished reply, otherwise streaming content moves the click target.
      await page.waitForFunction(() => {
        const d = document.querySelector(".conv-detail");
        return !!d && d.querySelectorAll(".trace.is-live, .trace.is-waiting").length === 0;
      }, null, { timeout: 45_000 });
      const thumb = page.locator(".conv-detail .conv-attach.is-image").last();
      await thumb.waitFor({ timeout: 25_000 });
      const w = await thumb.locator("img").evaluate((img) => new Promise((ok) => (img.complete ? ok(img.naturalWidth) : img.addEventListener("load", () => ok(img.naturalWidth), { once: true }))));
      if (!w) throw new Error("图片附件应显示缩略图");
      // At its own shape: not cropped to a square, not stretched.
      const ratio = await thumb.locator("img").evaluate((img) => {
        const r = img.getBoundingClientRect();
        return { shown: r.width / r.height, own: img.naturalWidth / img.naturalHeight };
      });
      if (Math.abs(ratio.shown / ratio.own - 1) > 0.05) throw new Error(`缩略图应按原图比例，实际 ${ratio.shown.toFixed(2)}，原图 ${ratio.own.toFixed(2)}`);
      await thumb.scrollIntoViewIfNeeded();
      await settle(page, 300);
      await shot(page, size, scheme, "message-picture");
      await thumb.click();
      await page.locator(".lightbox .lightbox-img").waitFor({ timeout: 5_000 });
      // In the Mac app its name keeps clear of the traffic lights (to x≈80).
      if (await page.evaluate(() => document.documentElement.classList.contains("shell-mac"))) {
        const x = await page.locator(".lightbox-bar").evaluate((el) => el.getBoundingClientRect().left);
        if (x < 80) throw new Error(`看大图时左上角的名字会压到红绿灯（从 ${Math.round(x)}px 开始）`);
      }
      await shot(page, size, scheme, "message-picture-open");
      await page.keyboard.press("Escape");
      await page.locator(".lightbox").waitFor({ state: "hidden", timeout: 5_000 });
      // A video plays in place, in the system's own player (no library):
      // controls, its first frame read, not listed again as a file row;
      // its name and saving it under it.
      const clip = page.locator(".conv-detail .conv-video").last();
      await clip.waitFor({ timeout: 10_000 });
      const video = clip.locator("video");
      if (!(await video.evaluate((v) => v.controls))) throw new Error("视频应带播放控件");
      await page.waitForFunction((el) => el.readyState >= 1 && el.duration > 0, await video.elementHandle(), { timeout: 10_000 })
        .catch(() => { throw new Error("视频附件应能在 App 里读出来（播放器拿到时长）"); });
      await clip.getByRole("button", { name: /演示录屏\.webm/ }).waitFor({ timeout: 5_000 });
      if (await page.locator(".conv-detail .conv-attach-list .conv-attach", { hasText: "演示录屏.webm" }).count()) throw new Error("视频不该再作为文件行列一次");
      const vbox = await video.evaluate((v) => { const r = v.getBoundingClientRect(); const m = v.closest(".conv-msg")?.getBoundingClientRect(); return { w: r.width, inside: !!m && r.right <= m.right + 1 }; });
      if (!vbox.inside) throw new Error("视频不该超出消息宽度");
      await video.evaluate((v) => { v.currentTime = 0.5; });
      await page.waitForFunction((el) => !el.seeking && el.currentTime > 0.4, await video.elementHandle(), { timeout: 10_000 })
        .catch(() => { throw new Error("视频应能拖动进度（按字节范围读取）"); });
      await clip.scrollIntoViewIfNeeded();
      await settle(page, 300);
      await shot(page, size, scheme, "message-video");
      // Should the player's piecewise reads hang (the Mac's web view has
      // sat spinning so), Play reads the file whole and plays that.
      const hung = [];
      const stall = (route) => { if (!route.request().headers().range) return route.continue(); hung.push(route); };
      await page.route(/\/files\/f_demo_video_[^/?]*(\?|$)/, stall);
      await video.evaluate((v) => { v.muted = true; v.load(); void v.play().catch(() => {}); });
      await page.waitForFunction((el) => el.src.startsWith("blob:") && el.readyState >= 2 && !el.paused, await video.elementHandle(), { timeout: 15_000 })
        .catch(() => { throw new Error("视频一直读不出来时，点播放应改为整份读下来再播"); });
      await video.evaluate((v) => v.pause());
      await page.unroute(/\/files\/f_demo_video_[^/?]*(\?|$)/, stall);
      for (const route of hung) await route.abort().catch(() => {});
      // A Markdown file opens to read in the App, rendered; Save is there.
      await page.locator(".conv-detail button.conv-attach:not(.is-image)", { hasText: "发布说明.md" }).last().click();
      // It opens as a panel from the right at its full height: it does
      // not grow (or jump) when the file arrives.
      const doc = page.locator(".fp-panel");
      await doc.waitFor({ timeout: 5_000 });
      const h0 = await doc.evaluate((el) => el.getBoundingClientRect().height);
      await doc.locator(".fp-body.is-doc .md h1").waitFor({ timeout: 5_000 });
      await settle(page, 200);
      const h1 = await doc.evaluate((el) => el.getBoundingClientRect().height);
      if (Math.abs(h1 - h0) > 1) throw new Error(`文件面板打开后不该变高（${h0} → ${h1}）`);
      await shot(page, size, scheme, "file-preview");
      // Its outline: the headings, a click goes to one and marks it. Beside
      // the text when the panel is wide enough, else a list over it that
      // closes once a heading is picked.
      {
        const outline = doc.getByTestId("doc-outline");
        if (!(await outline.isVisible())) await doc.getByTestId("doc-outline-toggle").click();
        await outline.waitFor({ timeout: 5_000 });
        const names = (await outline.locator(".fp-outline-item").allInnerTexts()).map((t) => t.trim());
        for (const want of ["v0.16.8 发布说明", "App", "Hub", "升级步骤"]) if (!names.includes(want)) throw new Error(`目录里应有「${want}」：${names.join(" / ")}`);
        const peeking = await outline.evaluate((el) => el.classList.contains("is-peek"));
        await outline.locator(".fp-outline-item", { hasText: "升级步骤" }).click();
        await page.waitForFunction(() => {
          const sc = document.querySelector(".fp-doc-scroll"), h = [...document.querySelectorAll(".fp-doc .md h3")].find((e) => e.textContent.includes("升级步骤"));
          if (!sc || !h) return false;
          const off = h.getBoundingClientRect().top - sc.getBoundingClientRect().top;
          return (off >= -2 && off < 60) || sc.scrollTop + sc.clientHeight >= sc.scrollHeight - 2;
        }, null, { timeout: 5_000 });
        if (peeking) await outline.waitFor({ state: "hidden", timeout: 5_000 });
        else {
          await outline.locator(".fp-outline-item.is-on", { hasText: "升级步骤" }).waitFor({ timeout: 5_000 });
          const [navRight, docLeft] = await page.evaluate(() => [document.querySelector(".fp-outline").getBoundingClientRect().right, document.querySelector(".fp-doc .md").getBoundingClientRect().left]);
          if (docLeft < navRight) throw new Error(`目录不该盖住正文（${navRight} > ${docLeft}）`);
          await settle(page, 300);
          await shot(page, size, scheme, "file-preview-outline");
        }
        await doc.locator(".fp-doc-scroll").evaluate((el) => { el.scrollTop = 0; });
      }
      // Wide enough, it sits beside the chat (the App makes room): you can
      // read it and go on writing; working in the chat does not close it.
      if (!narrow) {
        const gap = await page.evaluate(() => document.querySelector(".fp-panel").getBoundingClientRect().left - document.querySelector(".app-main").getBoundingClientRect().right);
        if (gap < 0) throw new Error(`文件面板应在对话旁边，不该盖住对话（重叠 ${Math.round(-gap)}px）`);
        if (await page.locator(".fp-scrim").count()) throw new Error("文件在对话旁边时不该有遮罩");
        const chatBox = page.locator(".conv-detail .conv-compose-input");
        await chatBox.click();
        await chatBox.fill("边看文件边聊");
        await page.waitForTimeout(200);
        if (!(await doc.isVisible())) throw new Error("一边看文件一边在聊天框里打字，文件面板不该关掉");
        await chatBox.fill("");
        await doc.locator(".fp-head").click();
      }
      // Full screen, and back (a narrow window has it all already: no
      // button there).
      const fullBtn = doc.getByRole("button", { name: "全屏" });
      if (narrow) {
        if (await fullBtn.isVisible()) throw new Error("窄窗口里文件面板不该有全屏按钮");
      } else {
        const w0 = await doc.evaluate((el) => el.getBoundingClientRect().width);
        await fullBtn.click();
        await page.waitForFunction((w) => {
          const el = document.querySelector(".fp-panel.is-full");
          return !!el && el.getBoundingClientRect().width > w + 1 && el.getBoundingClientRect().width >= window.innerWidth - 40;
        }, w0, { timeout: 5_000 });
        await settle(page, 250);
        // Full screen has room: the outline sits beside the text.
        await doc.locator(".fp-outline:not(.is-peek)").waitFor({ timeout: 5_000 });
        await shot(page, size, scheme, "file-preview-full");
        await doc.getByRole("button", { name: "退出全屏" }).click();
        await page.locator(".fp-panel:not(.is-full)").waitFor({ timeout: 5_000 });
        await settle(page, 250);
        // Its left edge drags it wider; a double-click puts it back.
        const before = await doc.evaluate((el) => el.getBoundingClientRect().width);
        const e = await doc.locator(".fp-edge").boundingBox();
        await page.mouse.move(e.x + e.width / 2, e.y + e.height / 2);
        await page.mouse.down();
        await page.mouse.move(e.x - 150, e.y + e.height / 2, { steps: 6 });
        await page.mouse.up();
        const wider = await doc.evaluate((el) => el.getBoundingClientRect().width);
        if (Math.abs(wider - before - 150) > 12) throw new Error(`拖左边应变宽 150px 左右，实际 ${Math.round(before)} → ${Math.round(wider)}`);
        await doc.locator(".fp-edge").dblclick();
        await page.waitForFunction((w) => Math.abs(document.querySelector(".fp-panel").getBoundingClientRect().width - w) < 2, before, { timeout: 5_000 });
      }
      await doc.getByRole("button", { name: "存到「下载」" }).click();
      await doc.getByRole("button", { name: "已存到「下载」" }).waitFor({ timeout: 5_000 });
      await doc.getByRole("button", { name: "关闭" }).click();
      await doc.waitFor({ state: "hidden", timeout: 5_000 });
      // An HTML file shows as a page, in a frame that runs nothing; its
      // source is a click away.
      await page.locator(".conv-detail button.conv-attach:not(.is-image)", { hasText: "首页.html" }).last().click();
      const frame = doc.locator(".fp-body.is-page iframe.fp-frame");
      await frame.waitFor({ timeout: 5_000 });
      // (same origin only so its links can be opened from the App; no scripts)
      const sandbox = (await frame.getAttribute("sandbox")) ?? "missing";
      if (sandbox === "missing" || /allow-scripts|allow-popups|allow-top-navigation/.test(sandbox)) throw new Error(`HTML 预览的框不该允许运行脚本，实际 sandbox="${sandbox}"`);
      if (!((await frame.getAttribute("srcdoc")) || "").includes("新版首页")) throw new Error("HTML 预览应显示这个页面");
      await doc.getByRole("tab", { name: "源码" }).click();
      await doc.locator(".fp-code", { hasText: "<h1>新版首页</h1>" }).waitFor({ timeout: 5_000 });
      await page.keyboard.press("Escape");
      await doc.waitFor({ state: "hidden", timeout: 5_000 });
      // A log reads as plain text. While it comes (slowly here), the
      // mushroom with its magnifying glass looks for it.
      let releaseFile;
      const fileReady = new Promise((resolve) => { releaseFile = resolve; });
      const slowFile = async (route) => {
        if (route.request().url().includes("as=text")) await fileReady;
        await route.continue();
      };
      await page.route("**/files/**", slowFile);
      try {
        await page.locator(".conv-detail button.conv-attach:not(.is-image)", { hasText: "build.log" }).last().click();
        const fileLoading = doc.locator("[data-testid=file-loading]");
        await fileLoading.waitFor({ timeout: 5_000 });
        await fileLoading.locator("svg.seek-sprite").waitFor({ timeout: 5_000 });
        await shot(page, size, scheme, "file-loading");
        releaseFile();
        await doc.locator(".fp-code", { hasText: "BUILD SUCCESSFUL" }).waitFor({ timeout: 5_000 });
      } finally {
        releaseFile();
        await page.unroute("**/files/**", slowFile);
      }
      await page.keyboard.press("Escape");
      await doc.waitFor({ state: "hidden", timeout: 5_000 });
      // A screenshot sent with a progress update shows under that update
      // (in the run's process: answered, it is folded to one line first).
      await revealRuns(page);
      const along = page.locator(".conv-detail .trace-report-files .conv-attach.is-image img").last();
      await along.waitFor({ timeout: 5_000 });
      if (!await along.evaluate((img) => img.complete && img.naturalWidth > 0)) throw new Error("进展里的截图应显示缩略图");
      await noRound(page);
      await clickVisible(page, page.locator(".conv-head button").first());
    });

    // What was sent in a chat, in one place: 图片和文件 in the header's ⋯
    // opens a panel with the pictures as a grid and the files as rows, each
    // a way back to its message. The header shows only ⋯ and find (find
    // last, next to a pane's own buttons).
    await step("单聊 · 图片和文件", async () => {
      await openMember(page, narrow, "聊天", "Review (Codex 云端)");
      const head = page.locator(".conv-detail .conv-head");
      const icons = await head.locator(".conv-head-actions > .conv-head-find:visible").evaluateAll((els) => els.map((e) => e.getAttribute("aria-label")));
      if (icons.join("|") !== "更多|在这段对话里找") throw new Error(`单聊顶栏右边应是「更多」「找」两个，实际 ${icons.join("、")}`);
      await clickVisible(page, head.locator("[data-testid=chat-more]"));
      await clickVisible(page, page.locator(".conv-menu").getByRole("menuitem", { name: "文件和应用" }));
      const panel = page.locator(".cf-panel");
      await panel.waitFor({ timeout: 5_000 });
      const pics = panel.locator("[data-testid=chat-files-pictures] .cf-shot");
      await pics.first().waitFor({ timeout: 5_000 });
      if ((await pics.count()) < 2) throw new Error(`图片和文件里应列出这段对话发过的图片，实际 ${await pics.count()} 张`);
      if (!(await panel.locator("[data-testid=chat-files-files] .cf-file", { hasText: "发布说明.md" }).count())) throw new Error("图片和文件里应列出发过的文件（发布说明.md）");
      await settle(page, 300);
      await shot(page, size, scheme, "chat-files");
      await pics.first().click();
      await page.locator(".lightbox .lightbox-img").waitFor({ timeout: 5_000 });
      await page.keyboard.press("Escape");
      await page.locator(".lightbox").waitFor({ state: "hidden", timeout: 5_000 });
      await clickVisible(page, panel.getByRole("tab", { name: /^文件/ }));
      if (await pics.count()) throw new Error("只看文件时不该有图片");
      await clickVisible(page, panel.locator(".cf-locate").first());
      if (await panel.isVisible()) await panel.getByRole("button", { name: "关闭" }).click();
      await panel.waitFor({ state: "hidden", timeout: 5_000 });
    });

    // 聊天背景: from the header's ⋯, for this chat or as the default; the
    // chat shows it at once, filling its pane; back to none afterwards.
    await step("单聊 · 聊天背景", async () => {
      await openMember(page, narrow, "聊天", "Review (Codex 云端)");
      const chat = page.locator(".conv-detail").first();
      await clickVisible(page, chat.locator("[data-testid=chat-more]"));
      await clickVisible(page, page.locator(".conv-menu").getByRole("menuitem", { name: "聊天背景" }));
      const dlg = page.locator(".cbg-dialog");
      await dlg.waitFor({ timeout: 5_000 });
      await clickVisible(page, dlg.locator(".cbg-tile", { hasText: "点阵" }));
      await chat.locator(".conv-bg .cbg-layer").waitFor({ timeout: 5_000 });
      if (!(await chat.evaluate((el) => el.classList.contains("has-bg")))) throw new Error("选了背景，对话应马上换上");
      // The default, for every conversation without its own.
      await clickVisible(page, dlg.getByRole("tab", { name: "所有对话的默认" }));
      await clickVisible(page, dlg.locator(".cbg-tile", { hasText: "晨雾" }));
      await settle(page, 300);
      await shot(page, size, scheme, "chat-background-dialog");
      await clickVisible(page, dlg.getByRole("button", { name: "好" }));
      await dlg.waitFor({ state: "hidden", timeout: 5_000 });
      await settle(page, 300);
      await shot(page, size, scheme, "chat-background");
      // Another conversation has the default.
      await openMember(page, narrow, "聊天", "Myco (Grok)");
      await page.locator(".conv-detail.has-bg").first().waitFor({ timeout: 5_000 });
      // Back to none, for the steps after this one.
      await page.evaluate(() => { localStorage.removeItem("myco-chat-bg"); window.dispatchEvent(new CustomEvent("myco-chat-bg-changed")); });
      await page.locator(".conv-detail.has-bg").waitFor({ state: "detached", timeout: 5_000 });
    });

    // Speaking instead of typing: the microphone beside Send listens in the
    // app's language (the mock is the Mac app), the words grow into the box
    // after what was typed, and it stops by itself at the end.
    await step("单聊 · 语音输入", async () => {
      await openMember(page, narrow, "聊天", "Review (Codex 云端)");
      const mic = page.locator(".conv-detail .conv-compose-bar > .dictate-btn");
      await mic.waitFor({ timeout: 10_000 });
      const box = page.locator(".conv-detail .conv-compose-input");
      await box.fill("先说一句：");
      await mic.click();
      await page.locator(".conv-detail .dictate-btn.is-listening").waitFor({ timeout: 5_000 });
      await settle(page, 200);
      await shot(page, size, scheme, "dictation");
      await page.waitForFunction(() => (document.querySelector(".conv-detail .conv-compose-input")?.value || "") === "先说一句：帮我看一下下载页", null, { timeout: 10_000 });
      await page.locator(".conv-detail .dictate-btn.is-listening").waitFor({ state: "detached", timeout: 5_000 });
      const st = await (await fetch(`http://${HOST}:${mockPort()}/app/dictation`)).json();
      if (st.lang !== "zh-CN") throw new Error(`应按 App 的语言听（zh-CN），实际 ${st.lang}`);
      if (await mic.evaluate((el) => el.classList.contains("is-note"))) throw new Error(`语音输入不该报错：${await mic.getAttribute("title")}`);
      // Typing while it listens takes over: it stops and writes nothing more.
      await box.fill("");
      await mic.click();
      await page.locator(".conv-detail .dictate-btn.is-listening").waitFor({ timeout: 5_000 });
      await box.fill("我自己打");
      await page.locator(".conv-detail .dictate-btn.is-listening").waitFor({ state: "detached", timeout: 5_000 });
      await page.waitForTimeout(1500);
      if ((await box.inputValue()) !== "我自己打") throw new Error(`自己打字后语音不该再写进来，实际「${await box.inputValue()}」`);
      // The round button: with nothing typed it starts a voice call, with
      // words it sends; no hint under the box unless a round is running.
      await noRound(page);
      await box.fill("");
      await page.locator(".conv-detail .conv-send.is-call").waitFor({ timeout: 5_000 });
      await settle(page, 150);
      await shot(page, size, scheme, "compose-empty");
      await box.fill("有字了");
      await page.locator(".conv-detail .conv-send:not(.is-call)").waitFor({ timeout: 5_000 });
      if ((await page.locator(".conv-detail .conv-compose-hint").innerText()).trim()) throw new Error("没在干活时输入框下面不该有提示文字");
      // Hold Ctrl+M (⌥Space on a Mac) to talk; letting go stops.
      await box.fill("");
      await box.focus();
      await page.keyboard.down("Control");
      await page.keyboard.down("KeyM");
      await page.locator(".conv-detail .dictate-btn.is-listening").waitFor({ timeout: 5_000 });
      await page.keyboard.up("KeyM");
      await page.keyboard.up("Control");
      await page.locator(".conv-detail .dictate-btn.is-listening").waitFor({ state: "detached", timeout: 8_000 });
      await box.fill("");
      await clickVisible(page, page.locator(".conv-head button").first());
    });

    // An agent asks you to decide: a card with the choices, the round waits
    // (no loading), a click answers it and the round goes on.
    // An agent that hands the work out and ends its turn (turn_end) is
    // waiting, not at work: no loading while the task stays open.
    await step("单聊 · 派出去等结果", async () => {
      await openMember(page, narrow, "聊天", "Review (Codex 云端)");
      await noRound(page);
      const box = page.locator(".conv-detail .conv-compose-input");
      await box.fill("核对下载页，派出去给别人做");
      await box.press("Enter");
      // At work first (the mushroom moves); once its turn is over, nothing:
      // what it said last stands, as in a chat (no "在等" line, no loading).
      await page.locator(".conv-detail .work-sprite:not(.is-idle)").first().waitFor({ timeout: 15_000 });
      await page.locator(".conv-detail .trace-say", { hasText: "已经派出去了" }).last().waitFor({ timeout: 15_000 });
      await page.waitForFunction(() => !document.querySelector(".conv-detail .work-sprite"), null, { timeout: 15_000 });
      await settle(page, 300);
      const lines = await page.locator(".conv-detail .trace").last().innerText();
      if (/在等|还没做完|先放着/.test(lines)) throw new Error(`它这一轮停了，不该再挂一行状态，实际有「${compactText(lines)}」`);
      await page.locator(".conv-detail .conv-msg.is-me .conv-receipt", { hasText: "暂挂：在等其他 agent 回复" }).last().waitFor({ timeout: 15_000 });
      // It stopped: the box is a plain one again (a new message, nothing to stop).
      const ph = await page.locator(".conv-detail .conv-compose-input").getAttribute("placeholder");
      if ((ph || "").startsWith("补充给")) throw new Error(`它这一轮停了，输入框不该还是「补充给…」，实际「${ph}」`);
      if (await page.locator(".conv-detail .conv-send.is-stop").count()) throw new Error("它这一轮停了，不该还有停止按钮");
      await shot(page, size, scheme, "chat-waiting");
      // Meanwhile its session woke only to keep listening (its wait timed
      // out): no loading again, none of that turn shown.
      for (let t = 0; t < 30; t++) {
        if (await page.locator(".conv-detail .work-sprite").count()) throw new Error("它醒来只是重新等消息，不该又冒出 loading");
        if (await page.locator(".conv-detail .conv-msg", { hasText: "下载页核对完了" }).count()) break;
        await page.waitForTimeout(400);
      }
      if (await page.locator(".conv-detail .trace", { hasText: "还在等消息" }).count()) throw new Error("只为继续等消息醒来的那一轮不该显示在过程里");
      // The answer comes when the other one is done.
      await page.locator(".conv-detail .conv-msg", { hasText: "下载页核对完了" }).waitFor({ timeout: 20_000 });
      await noRound(page);
    });

    // What you add to a task still running goes into its run at the time
    // you sent it: what the agent does after is under it, its state last.
    await step("单聊 · 补充接在过程里", async () => {
      await openMember(page, narrow, "聊天", "Review (Codex 云端)");
      await noRound(page);
      // (sent from the box: a chat with nothing in it yet starts from it)
      const box = page.locator(".conv-detail .conv-compose-input");
      await box.fill("补充接在过程里：派出去核对链接");
      await box.press("Enter");
      const aMsg = page.locator(".conv-detail .conv-msg.is-me", { hasText: "补充接在过程里：派出去核对链接" });
      await aMsg.waitFor({ timeout: 10_000 });
      // While it is at it (it has run its command, not yet said it is done):
      // what you add goes into the run.
      await page.locator(".conv-detail .trace-group").last().waitFor({ timeout: 15_000 });
      await box.fill("补充：顺便看看 Windows 的包");
      await box.press("Enter");
      const added = page.locator(".conv-detail .trace .trace-steer", { hasText: "顺便看看 Windows 的包" });
      await added.waitFor({ timeout: 10_000 });
      if (await page.locator(".conv-detail .conv-supplement", { hasText: "顺便看看 Windows 的包" }).count()) throw new Error("补充应接在过程里，不该再画进任务气泡");
      // Nothing of the run (its words, its state) is drawn above what you added after it.
      const order = await added.evaluate((el) => {
        const run = el.closest(".trace");
        const said = [...(run?.querySelectorAll(".trace-group") || [])].slice(0, 1);
        const state = run?.querySelector(".trace-wait");
        const y = el.getBoundingClientRect().top;
        return { saidAbove: said.every((x) => x.getBoundingClientRect().top < y), stateBelow: !state || state.getBoundingClientRect().top > y };
      });
      if (!order.saidAbove) throw new Error("补充之前它做的步骤应在补充上面");
      if (!order.stateBelow) throw new Error("它现在的状态（在做 / 在等）应在补充下面");
      await added.scrollIntoViewIfNeeded();
      await settle(page, 300);
      await shot(page, size, scheme, "chat-supplement-in-run");
      await page.locator(".conv-detail .conv-msg", { hasText: "下载页核对完了" }).last().waitFor({ timeout: 25_000 });
      await noRound(page);
      // Done, the process folds, and what you added is not folded into it:
      // it stays out, the steps before it folded on their own line above.
      await page.waitForFunction(() => {
        const el = [...document.querySelectorAll(".conv-detail .trace-steer")].find((x) => (x.textContent || "").includes("顺便看看 Windows 的包"));
        return !!el && !el.closest(".trace")?.classList.contains("is-live");
      }, null, { timeout: 10_000 }).catch(() => undefined);
      if (!(await added.isVisible())) throw new Error("过程折起后，你在运行中补充的话不该被收进过程里");
      const folds = await added.evaluate((el) => {
        const run = el.closest(".trace");
        const y = el.getBoundingClientRect().top;
        const heads = [...(run?.querySelectorAll(".trace-fold") || [])];
        return { above: heads.filter((h) => h.getBoundingClientRect().top < y).map((h) => (h.textContent || "").trim()), shut: heads.every((h) => h.getAttribute("aria-expanded") === "false") };
      });
      if (!folds.above.length || !/过程 · \d+ 步/.test(folds.above[0])) throw new Error(`补充之前的步骤应单独折成一行在它上面，实际 ${JSON.stringify(folds.above)}`);
      if (!folds.shut) throw new Error("做完后过程应折起");
      await added.scrollIntoViewIfNeeded();
      await shot(page, size, scheme, "chat-supplement-after-done");
    });

    // A line you add after something came in between (another member
    // handed it work: a card) is drawn where you sent it; what the agent
    // does after it goes under it, in time, not on growing above it.
    await step("项目 · 插话排在后面", async () => {
      await go(page, "官网改版", narrow);
      await page.locator(".sp-home .conv-detail").waitFor({ timeout: 20_000 });
      // Earlier scenes may leave multiple panes open: even a wide window
      // then shows member faces rather than the expanded members column.
      const member = page.locator(".sp-side .sp-member:visible", { hasText: "Release (Claude 云端)" })
        .or(page.locator('.sp-side .sp-face:visible[aria-label="Release (Claude 云端)"]'))
        .or(page.locator('.sp-strip-face:visible[title="Release (Claude 云端)"]'));
      await clickVisible(page, member);
      const pane = page.locator(".conv-detail", { has: page.locator(".conv-head", { hasText: "Release (Claude 云端)" }) }).last();
      await pane.waitFor({ timeout: 20_000 });
      // The coordinator's pane can be idle while this member is still
      // working on the task sent by the page-bridge scene.
      await pane.locator('.conv-compose-input:not([placeholder*="补充"])').waitFor({ timeout: 30_000 });
      const box = pane.locator(".conv-compose-input");
      await box.fill("插在别人后面：整理发布说明");
      await box.press("Enter");
      await pane.locator(".conv-msg.is-me", { hasText: "插在别人后面：整理发布说明" }).waitFor({ timeout: 10_000 });
      await pane.locator(".handoff", { hasText: "顺手看一下 CI 为什么挂了" }).waitFor({ timeout: 20_000 });
      await box.fill("插话：顺便把下载链接也更新了");
      await box.press("Enter");
      const added = pane.locator(".conv-msg.is-me", { hasText: "插话：顺便把下载链接也更新了" });
      await added.waitFor({ timeout: 10_000 });
      await pane.locator(".trace-report", { hasText: "收到补充" }).waitFor({ timeout: 20_000 });
      await page.waitForTimeout(3000); // (a few more steps after it)
      const order = await added.evaluate((el) => {
        const y = el.getBoundingClientRect().top;
        const report = [...el.closest(".conv-detail").querySelectorAll(".trace-report")].find((r) => r.textContent?.includes("收到补充"));
        const under = el.nextElementSibling?.classList.contains("trace") ? el.nextElementSibling : null;
        // the task's own run, above: its last step before the line you added
        const runs = [...el.closest(".conv-detail").querySelectorAll(".trace")].filter((t) => t !== under && t.getBoundingClientRect().top < y);
        return {
          reportBelow: !!report && report.getBoundingClientRect().top > y,
          reportUnder: !!under && !!report && under.contains(report),
          stepsUnder: !!under && under.querySelectorAll(".trace-group, .trace-step, .trace-row").length > 0,
          loadingAbove: runs.some((t) => t.classList.contains("is-live")),
        };
      });
      if (!order.reportBelow) throw new Error("补充之后它说的话应在补充下面");
      if (!order.reportUnder) throw new Error("补充之后的进展应接在补充下面的过程里");
      if (!order.stepsUnder) throw new Error("补充之后它做的步骤应在补充下面");
      if (order.loadingAbove) throw new Error("补充上面的过程不该还在转");
      await added.scrollIntoViewIfNeeded();
      await settle(page, 300);
      await shot(page, size, scheme, "chat-addition-after-card");
      await page.locator(".conv-detail .conv-msg", { hasText: "发布说明整理好了" }).last().waitFor({ timeout: 30_000 });
      await noRound(page);
      // Only work in progress stands out on a card: done and handed back
      // are grey, like the words of a finished card.
      const tones = await page.evaluate(() => {
        const probe = document.createElement("span");
        probe.style.color = "var(--muted)";
        document.querySelector(".conv-detail")?.appendChild(probe);
        const muted = getComputedStyle(probe).color;
        probe.remove();
        return [...document.querySelectorAll(".handoff-state.is-done")].map((x) => getComputedStyle(x).color === muted);
      });
      if (tones.some((grey) => !grey)) throw new Error("「做完了 / 交回了」应是灰色，只有「在做」显眼");
      // A card opens the two agents' exchange; its back button returns to
      // the chat the card was in.
      await clickVisible(page, pane.locator(".handoff", { hasText: "顺手看一下 CI 为什么挂了" }));
      const backBtn = page.getByRole("button", { name: "返回和 Release (Claude 云端) 的对话" }).first();
      await backBtn.waitFor({ timeout: 10_000 });
      await clickVisible(page, backBtn);
      await page.locator(".conv-detail .conv-msg.is-me", { hasText: "插话：顺便把下载链接也更新了" }).last().waitFor({ timeout: 10_000 });
    });

    // Finding a message (⌘F), and back to the bottom after reading above.
    await step("单聊 · 搜索和回到底部", async () => {
      await openMember(page, narrow, "聊天", "Review (Codex 云端)");
      await noRound(page);
      const box = page.locator(".conv-detail .conv-compose-input");
      await box.fill("搜索用的一句：蓝莓派");
      await box.press("Enter");
      await page.locator(".conv-detail .conv-msg", { hasText: "蓝莓派" }).waitFor({ timeout: 10_000 });
      // (⌘F goes to the chat last clicked in)
      await page.locator(".conv-detail .conv-msg", { hasText: "蓝莓派" }).first().click();
      await page.keyboard.press("Control+f");
      const bar = page.locator(".conv-detail .conv-search");
      await bar.waitFor({ timeout: 5_000 });
      await bar.locator("input").fill("蓝莓派");
      await bar.locator(".conv-search-count", { hasText: /^\d+\/\d+$/ }).waitFor({ timeout: 5_000 });
      await page.locator(".conv-detail .conv-msg.is-flash", { hasText: "蓝莓派" }).first().waitFor({ timeout: 5_000 });
      await settle(page, 300);
      await shot(page, size, scheme, "chat-search");
      await bar.locator("input").fill("这句话不会有");
      await bar.locator(".conv-search-count.is-none").waitFor({ timeout: 5_000 });
      await bar.locator("input").press("Escape");
      await bar.waitFor({ state: "detached", timeout: 5_000 });
      await noRound(page);
      const scroller = page.locator(".conv-detail .conv-scroll");
      if (await scroller.evaluate((el) => el.scrollHeight - el.clientHeight > 600)) {
        // (by wheel, as you would: a scroll from code alone does not leave the bottom)
        const sb = await scroller.boundingBox();
        await page.mouse.move(sb.x + sb.width / 2, sb.y + sb.height / 2);
        for (let k = 0; k < 6; k++) { await page.mouse.wheel(0, -400); await page.waitForTimeout(40); }
        const btn = page.locator(".conv-detail .conv-to-bottom");
        await btn.waitFor({ timeout: 5_000 });
        await shot(page, size, scheme, "chat-to-bottom");
        await btn.click();
        await page.waitForFunction(() => {
          const el = document.querySelector(".conv-detail .conv-scroll");
          return !!el && el.scrollHeight - el.scrollTop - el.clientHeight < 80;
        }, null, { timeout: 5_000 });
        await btn.waitFor({ state: "detached", timeout: 5_000 });
      }
    });

    // 删除 takes a message out of your own view (kept on the workspace):
    // 撤销 brings it back; gone again, it stays gone after a reload.
    await step("单聊 · 删除消息", async () => {
      await openMember(page, narrow, "聊天", "Review (Codex 云端)");
      await noRound(page);
      const box = page.locator(".conv-detail .conv-compose-input");
      await box.fill("删除用的一句：不要了");
      await box.press("Enter");
      const mine = page.locator(".conv-detail .conv-msg.is-me", { hasText: "删除用的一句" }).last();
      await mine.waitFor({ timeout: 10_000 });
      await noRound(page);
      // (clicked on the button itself, not at a spot on screen: the chat may
      // still move as the answer comes, and the button only shows on hover)
      await mine.locator(".conv-msg-del").evaluate((b) => b.click());
      await page.locator(".conv-detail .conv-undo").waitFor({ timeout: 5_000 });
      if (await page.locator(".conv-detail .conv-msg.is-me", { hasText: "删除用的一句" }).count()) throw new Error("删除后这条应从对话里消失");
      await settle(page, 200);
      await shot(page, size, scheme, "chat-deleted");
      await page.locator(".conv-detail .conv-undo button", { hasText: "撤销" }).click();
      await mine.waitFor({ timeout: 5_000 });
      // (clicked on the button itself, not at a spot on screen: the chat may
      // still move as the answer comes, and the button only shows on hover)
      await mine.locator(".conv-msg-del").evaluate((b) => b.click());
      await page.locator(".conv-detail .conv-msg.is-me", { hasText: "删除用的一句" }).waitFor({ state: "detached", timeout: 5_000 });
      await page.reload({ waitUntil: "domcontentloaded" });
      await page.locator(".app-shell").waitFor();
      await openMember(page, narrow, "聊天", "Review (Codex 云端)");
      await noRound(page);
      await page.waitForTimeout(800);
      if (await page.locator(".conv-detail .conv-msg.is-me", { hasText: "删除用的一句" }).count()) throw new Error("删掉的消息刷新后不该回来");
      // 最近删除 (the ⋯ menu) lists it long after 撤销 has gone; 恢复 puts
      // it back where it was.
      await page.locator(".conv-head").getByRole("button", { name: "更多" }).click();
      await page.locator(".conv-menu").getByRole("menuitem", { name: /^最近删除（\d+）$/ }).click();
      const trash = page.locator('[data-testid="recently-deleted"]');
      const row = trash.locator(".conv-trash-row", { hasText: "删除用的一句" });
      await row.waitFor({ timeout: 5_000 });
      if (!(await row.innerText()).includes("你 · ")) throw new Error("最近删除的一行应写是谁说的");
      await settle(page, 200);
      await shot(page, size, scheme, "chat-recently-deleted");
      await row.getByRole("button", { name: "恢复" }).click();
      await row.waitFor({ state: "detached", timeout: 5_000 });
      await page.keyboard.press("Escape");
      await page.locator(".conv-detail .conv-msg.is-me", { hasText: "删除用的一句" }).last().waitFor({ timeout: 5_000 });
      // The 撤销 bar also leads there.
      const back = page.locator(".conv-detail .conv-msg.is-me", { hasText: "删除用的一句" }).last();
      await back.locator(".conv-msg-del").evaluate((b) => b.click());
      await page.locator(".conv-detail .conv-undo .conv-undo-more").click();
      await trash.locator(".conv-trash-row", { hasText: "删除用的一句" }).waitFor({ timeout: 5_000 });
      await page.keyboard.press("Escape");
    });

    // Opening a chat: at the bottom, or where you left it higher up (not
    // somewhere in between as what is above loads).
    await step("单聊 · 打开时的位置", async () => {
      await openMember(page, narrow, "聊天", "Review (Codex 云端)");
      await noRound(page);
      const below = () => page.evaluate(() => { const el = document.querySelector(".conv-detail .conv-scroll"); return el ? Math.round(el.scrollHeight - el.scrollTop - el.clientHeight) : -1; });
      await page.waitForTimeout(1500);
      if ((await below()) > 4) throw new Error(`打开对话应停在最底下，实际离底部 ${await below()}px`);
      if (await page.locator(".conv-detail .conv-scroll").evaluate((el) => el.scrollHeight - el.clientHeight < 800)) return; // too short to read higher up
      const r = await page.locator(".conv-detail .conv-scroll").boundingBox();
      await page.mouse.move(r.x + r.width / 2, r.y + r.height / 2);
      for (let k = 0; k < 4; k++) { await page.mouse.wheel(0, -200); await page.waitForTimeout(60); }
      await page.waitForTimeout(400);
      const left = await below();
      await openMember(page, narrow, "聊天", "legacy-codex");
      await page.waitForTimeout(500);
      await openMember(page, narrow, "聊天", "Review (Codex 云端)");
      await page.waitForTimeout(1600);
      const back = await below();
      if (Math.abs(back - left) > 80) throw new Error(`回到对话应停在上次看的位置（离底部 ${left}px），实际 ${back}px`);
      await page.locator(".conv-detail .conv-to-bottom").click();
      await page.waitForFunction(() => { const el = document.querySelector(".conv-detail .conv-scroll"); return !!el && el.scrollHeight - el.scrollTop - el.clientHeight < 5; }, null, { timeout: 5_000 });
    });

    // ⌘K: find a member and open its chat; find words in your messages and
    // open the chat there, with the words marked.
    await step("全局搜索", async () => {
      await page.keyboard.press("Control+k");
      const cp = page.locator(".cp");
      await cp.waitFor({ timeout: 5_000 });
      await cp.locator("input").fill("Review");
      await cp.locator(".cp-item", { hasText: "Review (Codex 云端)" }).first().waitFor({ timeout: 5_000 });
      await settle(page, 200);
      await shot(page, size, scheme, "search-anything");
      await cp.locator("input").press("Enter");
      await cp.waitFor({ state: "detached", timeout: 5_000 });
      await page.locator(".conv-detail .conv-head h2", { hasText: "Review" }).waitFor({ timeout: 10_000 });
      await noRound(page);
      const box = page.locator(".conv-detail .conv-compose-input");
      await box.fill("全局搜索用：芒果布丁");
      await box.press("Enter");
      await page.locator(".conv-detail .conv-msg", { hasText: "芒果布丁" }).waitFor({ timeout: 10_000 });
      await noRound(page);
      if (narrow) await sidebar(page, false);
      await page.keyboard.press("Control+k");
      await cp.waitFor({ timeout: 5_000 });
      // (only the workspace you are in is searched: no other one is asked)
      const asked = new Set();
      const onReq = (req) => { const m = /\/app\/hubs\/([^/]+)\/recent/.exec(req.url()); if (m) asked.add(decodeURIComponent(m[1])); };
      page.on("request", onReq);
      // (a slow search: the mushroom with its magnifying glass, not a bare line)
      const slow = async (route) => {
        await new Promise((ok) => setTimeout(ok, 1500));
        try { await route.continue(); }
        catch (error) {
          // A cancelled search may have completed this route while delayed.
          // (Playwright words it with or without a "!" across versions.)
          if (!/Route is already handled/i.test(String(error))) throw error;
        }
      };
      await page.route("**/app/hubs/*/recent*", slow);
      await cp.locator("input").fill("芒果布丁");
      const seek = cp.locator(".cp-seek");
      await seek.waitFor({ timeout: 3_000 });
      if (!(await seek.locator("svg.seek-sprite").count())) throw new Error("搜索中应有拿放大镜的蘑菇");
      if (!/芒果布丁|菌丝|成员|消息|快找到/.test(await seek.innerText())) throw new Error(`搜索中的提示不对：${await seek.innerText()}`);
      await settle(page, 300);
      await shot(page, size, scheme, "search-seeking");
      const msg = cp.locator(".cp-item", { hasText: "芒果布丁" }).first();
      await msg.waitFor({ timeout: 8_000 });
      await page.unroute("**/app/hubs/*/recent*", slow);
      if (await seek.count()) throw new Error("找到以后蘑菇应该收起来");
      page.off("request", onReq);
      if ([...asked].some((h) => h !== "hub_studio")) throw new Error(`⌘K 只该在当前工作区里搜，实际还问了：${[...asked].join("、")}`);
      await msg.click();
      await page.locator(".conv-detail .conv-search input").first().waitFor({ timeout: 10_000 });
      const v = await page.locator(".conv-detail .conv-search input").first().inputValue();
      if (v !== "芒果布丁") throw new Error(`从搜索打开的对话应标出搜的词，实际「${v}」`);
      await page.locator(".conv-detail .conv-search input").first().press("Escape");
      // Empty, it lists the chats opened last first: back to one in a keystroke.
      await page.keyboard.press("Control+k");
      await cp.waitFor({ timeout: 5_000 });
      const firstGroup = compactText(await cp.locator(".cp-group").first().innerText());
      if (firstGroup !== "最近") throw new Error(`⌘K 空着时第一组应是「最近」，实际「${firstGroup}」`);
      const firstItem = compactText(await cp.locator(".cp-item").first().innerText());
      if (!firstItem.includes("Review")) throw new Error(`最近聊的应排第一，实际「${firstItem}」`);
      await page.keyboard.press("Escape");
      await cp.waitFor({ state: "detached", timeout: 5_000 });
    });

    // Set aside as the skill says (hold, then a progress saying what it
    // waits for), still in its session: waiting, not at work — no loading,
    // a waiting receipt under your message and a plain compose box.
    await step("单聊 · 挂起后说明在等", async () => {
      await openMember(page, narrow, "聊天", "Review (Codex 云端)");
      await noRound(page);
      const box = page.locator(".conv-detail .conv-compose-input");
      await box.fill(`挂起说明：定时和 Webhook 先做第一步（${size.width}-${scheme}）`);
      await box.press("Enter");
      await page.locator(".conv-detail .trace-report", { hasText: "已派给 release" }).last().waitFor({ timeout: 15_000 });
      await page.locator(".conv-detail .conv-receipt", { hasText: "暂挂：在等其他 agent 回复" }).last().waitFor({ timeout: 10_000 });
      await page.waitForTimeout(2500);
      if (await page.locator(".conv-detail .work-sprite").count()) throw new Error("挂起后只是说明在等什么，不该一直显示 loading");
      const ph = await box.getAttribute("placeholder");
      if ((ph || "").startsWith("补充给")) throw new Error(`挂起的任务不该让输入框变成「补充给…」，实际「${ph}」`);
      await settle(page, 200);
      await shot(page, size, scheme, "chat-held-waiting");
      await page.locator(".conv-detail .conv-msg", { hasText: "release 那边做完了" }).last().waitFor({ timeout: 15_000 });
      await noRound(page);
    });

    // An agent in one long session goes on with what you sent next, its
    // steps and progress still filed under the first task (still open):
    // they show under your newer message, in time, not up above.
    await step("单聊 · 长会话按时间显示", async () => {
      await openMember(page, narrow, "聊天", "Review (Codex 云端)");
      await noRound(page);
      const tag = `${size.width}-${scheme}`;
      const box = page.locator(".conv-detail .conv-compose-input");
      await box.fill(`长会话：先查授权（${tag}）`);
      await box.press("Enter");
      await page.locator(".conv-detail .trace-say", { hasText: "需要你在会话里允许授权" }).last().waitFor({ timeout: 15_000 });
      await page.locator(".conv-detail .conv-receipt", { hasText: "暂挂中，没人在做" }).last().waitFor({ timeout: 15_000 });
      await box.fill(`长会话：接着拉群消息（${tag}）`);
      await box.press("Enter");
      const second = page.locator(".conv-detail .conv-msg.is-me", { hasText: `长会话：接着拉群消息（${tag}）` }).last();
      await second.waitFor({ timeout: 10_000 });
      const said = page.locator(".conv-detail .trace-say", { hasText: "授权已生效，开始拉群消息" }).last();
      await said.waitFor({ timeout: 15_000 });
      const report = page.locator(".conv-detail .trace-report", { hasText: "授权已生效，开始只读收集" }).last();
      await report.waitFor({ timeout: 15_000 });
      const below = await second.evaluate((el, ts) => {
        const y = el.getBoundingClientRect().bottom;
        return ts.map((t) => {
          const hit = [...document.querySelectorAll(".conv-detail .trace-say, .conv-detail .trace-report")].filter((x) => (x.textContent || "").includes(t)).pop();
          return !!hit && hit.getBoundingClientRect().top >= y - 1;
        });
      }, ["授权已生效，开始拉群消息", "授权已生效，开始只读收集"]);
      if (below.some((b) => !b)) throw new Error("它接着做的步骤和进展应在你后发的那条消息下面，不该跑到上面去");
      if (await page.locator(".conv-detail .trace-say", { hasText: "授权已生效，开始拉群消息" }).count() !== 1) throw new Error("接着做的步骤应只出现一次");
      await settle(page, 300);
      await shot(page, size, scheme, "chat-long-session");
      // Both are answered: nothing left open for the steps after this one.
      await page.locator(".conv-detail .conv-msg", { hasText: "授权这件事好了" }).last().waitFor({ timeout: 15_000 });
      await noRound(page);
    });

    // A long answer starts folded; unfolded, it stays unfolded while it
    // settles (it grows in, then is drawn as a plain reply) and you scroll
    // down through it.
    await step("单聊 · 展开的长消息不会自己收起", async () => {
      const tag = `（${size.width}-${scheme}）`;
      const mock = (data) => fetch(`http://${HOST}:${mockPort()}/app/mock/replies`, { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(data) });
      await mock({ agent: "review-cloud", prepare: true });
      await page.reload();
      await page.locator(".app-shell").waitFor({ timeout: 20_000 });
      await openMember(page, narrow, "聊天", "Review (Codex 云端)");
      await noRound(page);
      await page.waitForTimeout(1500);
      await mock({ agent: "review-cloud", lines: 45, tag });
      const long = page.locator(".conv-detail .conv-msg", { hasText: `长回复第 1 行${tag}` }).last();
      const unfold = long.locator(".md-fold-btn", { hasText: "展开" });
      await unfold.waitFor({ timeout: 15_000 });
      await unfold.click();
      await long.locator(".md-fold-btn", { hasText: "收起" }).waitFor({ timeout: 5_000 });
      // It settles; you scroll down through it.
      await settle(page, 2500);
      await long.evaluate((el) => el.closest(".conv-scroll")?.scrollBy(0, 600));
      await settle(page, 800);
      if (await long.locator(".md-fold-body.is-collapsed").count()) throw new Error("展开的长回复不该自己收起");
      await noRound(page);
    });

    // Links one after another with Chinese commas are each a link of their own.
    await step("单聊 · 中文标点隔开的链接", async () => {
      await openMember(page, narrow, "聊天", "Review (Codex 云端)");
      await noRound(page);
      const box = page.locator(".conv-detail .conv-compose-input");
      await box.fill("三个链接：https://a.example/x，https://b.example/y，https://c.example/z 看看");
      await box.press("Enter");
      const bubble = page.locator(".conv-detail .conv-msg.is-me", { hasText: "三个链接" }).last();
      await bubble.waitFor({ timeout: 10_000 });
      const hrefs = await bubble.locator("a").evaluateAll((els) => els.map((a) => a.getAttribute("href")));
      if (hrefs.join(" ") !== "https://a.example/x https://b.example/y https://c.example/z") throw new Error(`中文逗号隔开的应是三个链接，实际 ${JSON.stringify(hrefs)}`);
      await noRound(page);
    });

    // 简单模式 (Settings › 外观): one person on this computer. Workspaces,
    // people and other computers hide; turning it off brings them back.
    await step("设置 · 简单模式", async () => {
      await go(page, "设置", narrow);
      await clickVisible(page, page.locator(".app-settings-tab", { hasText: "外观" }));
      const sw = page.locator('[data-setting="simple-mode"] [role=switch]');
      await sw.waitFor({ timeout: 10_000 });
      if (await sw.getAttribute("aria-checked") !== "false") throw new Error("已有工作区的用户默认不是简单模式");
      await sw.click();
      await page.locator('[data-setting="simple-mode"] [role=switch][aria-checked="true"]').waitFor({ timeout: 5_000 });
      if (!(await page.locator(".app-settings-tab", { hasText: "工作区" }).count())) throw new Error("简单模式下设置里也该有「工作区」");
      if (await page.locator(".app-settings-tab", { hasText: "成员" }).count()) throw new Error("简单模式下设置里不该有「成员」");
      // Adding your phone stays: 我的设备 on the Workspaces page.
      await clickVisible(page, page.locator(".app-settings-tab", { hasText: "工作区" }));
      await page.getByRole("button", { name: "添加另一台设备" }).waitFor({ timeout: 10_000 });
      await clickVisible(page, page.locator(".app-settings-tab", { hasText: "外观" }));
      await sw.waitFor({ timeout: 10_000 });
      await settle(page, 200);
      await shot(page, size, scheme, "settings-simple-mode");
      // The workspace menu still joins or starts a workspace (onboarding
      // sends people there).
      if (!narrow) {
        await page.keyboard.press("Escape");
        await clickVisible(page, page.locator(".sp-switch .app-hub-trigger"));
        await page.locator(".app-hub-menu", { hasText: "加入或新建工作区" }).waitFor({ timeout: 5_000 });
        await page.keyboard.press("Escape");
        await go(page, "设置", narrow);
        await clickVisible(page, page.locator(".app-settings-tab", { hasText: "外观" }));
        await sw.waitFor({ timeout: 10_000 });
      }
      await sw.click();
      await page.locator(".app-settings-tab", { hasText: "工作区" }).waitFor({ timeout: 5_000 });
      if (narrow) await sidebar(page, false);
    });

    // 配色 (Settings › 外观): built-in palettes, each light and dark, apply
    // at once; a custom CSS theme shows while edited, is saved and chosen,
    // and can be deleted (back to the default).
    await step("设置 · 配色与自定义主题", async () => {
      await go(page, "设置", narrow);
      await clickVisible(page, page.locator(".app-settings-tab", { hasText: "外观" }));
      const grid = page.locator('[data-setting="palette"] .pal-grid');
      await grid.waitFor({ timeout: 10_000 });
      if ((await grid.locator(".pal-swatch[data-pal]").count()) < 6) throw new Error("应至少有 6 套内置配色");
      const token = (name) => page.evaluate((n) => getComputedStyle(document.querySelector(".app-shell")).getPropertyValue(n).trim(), name);
      const dark = await page.evaluate(() => document.documentElement.classList.contains("dark"));
      await clickVisible(page, grid.locator(".pal-pick", { hasText: "北境" }));
      await grid.locator('.pal-card.is-on', { hasText: "北境" }).waitFor({ timeout: 5_000 });
      if ((await page.evaluate(() => document.documentElement.dataset.palette)) !== "nord") throw new Error("选北境后页面应换成北境配色");
      if ((await token("--bg")) !== (dark ? "#2e3440" : "#eceff4")) throw new Error(`北境的背景色不对：${await token("--bg")}`);
      await settle(page, 200);
      await shot(page, size, scheme, "settings-palettes");
      // A custom theme: starts from the colours shown, previews live.
      await clickVisible(page, grid.locator(".pal-new"));
      const editor = page.locator(".pal-editor");
      await editor.waitFor({ timeout: 5_000 });
      const css = editor.getByTestId("theme-css");
      if (!(await css.inputValue()).includes(dark ? "--bg: #2e3440" : "--bg: #eceff4")) throw new Error("新主题应从当前配色的颜色开始");
      await editor.getByTestId("theme-name").fill("测试主题");
      await css.fill((await css.inputValue()) + "\n:root .app-shell, :root .app-portal { --accent: rgb(255, 0, 170) !important; }\n");
      await page.waitForFunction(() => getComputedStyle(document.querySelector(".app-shell")).getPropertyValue("--accent").trim() === "rgb(255, 0, 170)", null, { timeout: 5_000 });
      await settle(page, 200);
      await shot(page, size, scheme, "theme-editor");
      await clickVisible(page, editor.getByRole("button", { name: "保存并使用" }));
      await editor.waitFor({ state: "detached", timeout: 5_000 });
      await grid.locator(".pal-card.is-on", { hasText: "测试主题" }).waitFor({ timeout: 5_000 });
      if (await page.evaluate(() => document.documentElement.dataset.palette)) throw new Error("用自定义主题时不该再挂内置配色");
      if ((await token("--accent")) !== "rgb(255, 0, 170)") throw new Error("保存后自定义主题应生效");
      // Delete it: back to the default palette.
      await clickVisible(page, grid.getByRole("button", { name: "编辑「测试主题」" }));
      await clickVisible(page, page.locator(".pal-editor .pal-remove"));
      await clickVisible(page, page.locator(".app-modal", { hasText: "删除这个主题？" }).getByRole("button", { name: "删除" }));
      await grid.locator(".pal-card", { hasText: "测试主题" }).waitFor({ state: "detached", timeout: 5_000 });
      await grid.locator(".pal-card.is-on", { hasText: "默认" }).waitFor({ timeout: 5_000 });
      if (await page.locator("#myco-custom-theme").count()) throw new Error("删掉正在用的主题后，它的 CSS 应移除");
      if ((await token("--accent")) === "rgb(255, 0, 170)") throw new Error("删掉后颜色应回到默认");
      if (narrow) await sidebar(page, false);
    });

    // Settings search: typing finds a row in any section; Enter opens its
    // section and points the row out.
    await step("设置 · 搜索", async () => {
      await go(page, "设置", narrow);
      await page.locator(".app-settings-head h2").waitFor({ timeout: 10_000 });
      const box = page.locator(".app-settings-search input");
      await box.fill("字号");
      const hit = page.locator(".app-settings-result", { hasText: "文字大小" });
      await hit.waitFor({ timeout: 5_000 });
      if (await page.locator(".app-settings-tab").count()) throw new Error("搜索时导航应只显示结果");
      await settle(page, 150);
      await shot(page, size, scheme, "settings-search");
      await box.press("Enter");
      await page.locator('[data-setting="text-size"].is-found').waitFor({ timeout: 5_000 });
      if (await page.locator(".app-settings-head h2").innerText() !== "外观") throw new Error("应换到「外观」");
      if (await box.inputValue()) throw new Error("选了结果后搜索框应清空");
      await box.fill("不存在的设置xyz");
      await page.locator(".app-settings-none").waitFor({ timeout: 5_000 });
      await box.press("Escape");
      await page.locator(".app-settings-tab", { hasText: "外观" }).waitFor({ timeout: 5_000 });
      if (!narrow && !(await page.locator(".app-settings-group-title", { hasText: "这台电脑" }).count())) throw new Error("导航应有「这台电脑」分组");
      if (narrow) await sidebar(page, false);
    });

    // Settings › 快捷键: ⌘/ (Ctrl+/) opens it from anywhere, and moves
    // there when Settings is already open; a list to read, by group.
    await step("设置 · 快捷键", async () => {
      await closeSettings(page);
      await page.keyboard.press("Control+Slash");
      const list = page.locator("[data-testid=shortcuts]");
      await list.waitFor({ timeout: 10_000 });
      for (const g of ["全局", "对话", "输入框", "终端"]) {
        if (!(await list.locator(".app-setting-group", { hasText: g }).count())) throw new Error(`快捷键应有「${g}」一组`);
      }
      if (await list.locator(".kb-line").count() < 20) throw new Error("快捷键应列全");
      await settle(page, 150);
      await shot(page, size, scheme, "settings-shortcuts");
      await page.locator(".app-settings-search input").fill("外观");
      await page.locator(".app-settings-search input").press("Enter");
      await page.locator('[data-setting="theme"]').waitFor({ timeout: 5_000 });
      await page.keyboard.press("Control+Slash");
      await list.waitFor({ timeout: 5_000 });
      await closeSettings(page);
      // ⌘, afterwards opens Settings where it usually does, not here.
      await page.keyboard.press("Control+Comma");
      await page.locator(".app-settings-head h2").waitFor({ timeout: 5_000 });
      if (await list.count()) throw new Error("⌘, 不应还停在快捷键");
      await closeSettings(page);
    });

    // Only the mirror answered the update check (GitHub refused, as behind
    // some proxies): never "up to date", say the official latest is unknown.
    await step("设置 · 没能确认最新版", async () => {
      const path = "**/app/update";
      const route = (r) => r.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify({ current: "v0.25.15", latest: "v0.25.12", available: false, can_install: true, source: "mirror", unconfirmed: true, source_behind: true }) });
      try {
        await page.route(path, route);
        await go(page, "设置", narrow);
        const search = page.locator(".app-settings-search input");
        await search.fill("关于"); await search.press("Enter");
        const status = page.locator(".app-about-status", { hasText: "没能确认官方最新版" });
        await status.waitFor({ timeout: 10_000 });
        if (await page.locator(".app-about-status", { hasText: "已是最新" }).count()) throw Error("an unconfirmed check must not say up to date");
        if ((await status.getAttribute("title")) !== "镜像上最新的是 v0.25.12") throw Error("the mirror's tag belongs in the tooltip");
        await status.scrollIntoViewIfNeeded();
        await settle(page, 200);
        await shot(page, size, scheme, "settings-update-unconfirmed");
      } finally {
        await page.unroute(path, route);
      }
    });

    await step("设置 · 更新后空闲重启", async () => {
      let state = { cli: { id: "first", state: "failed", at: new Date().toISOString(), error: "Download unavailable. Please retry." }, installed: "v0.24.0", runner: { pid: 1, instance: "demo", version: "v0.23.9", at: new Date().toISOString(), state: "expired" }, pending: true, expired: true, unsupported: false };
      let upgrades = 0, restarts = 0;
      const path = "**/app/local/upgrade";
      const route = async (r) => {
        if (r.request().method() === "POST") {
          upgrades++; state = { ...state, cli: { id: "second", state: "succeeded", at: new Date().toISOString() } };
          return r.fulfill({ status: 503, contentType: "application/json", body: JSON.stringify({ error: "unavailable", message: "upgrade acknowledgement was lost" }) });
        }
        await r.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify(state) });
      };
      const restart = async (r) => { restarts++; state = { ...state, expired: false, runner: { ...state.runner, state: "pending" } }; await r.fulfill({ status: 202, contentType: "application/json", body: JSON.stringify(state) }); };
      try {
        intentionalUpgradeAckLoss.add(page);
        await page.route(path, route);
        await page.route("**/app/local/upgrade/restart", restart);
        await go(page, "设置", narrow);
        const search = page.locator(".app-settings-search input");
        await search.fill("关于"); await search.press("Enter");
        const notice = page.locator("[data-testid=runner-update-notice]");
        await notice.getByText("命令行工具升级失败", { exact: true }).waitFor();
        const retry = notice.getByRole("button", { name: "重试命令行升级", exact: true });
        await retry.scrollIntoViewIfNeeded();
        let box = await retry.boundingBox(); if (!box) throw Error("retry missing");
        await page.mouse.click(box.x + box.width / 2, box.y + box.height / 2);
        await notice.getByText(/runner 正在运行 v0.23.9/).waitFor();
        if ((await notice.innerText()).includes("upgrade acknowledgement was lost")) throw Error("confirmed receipt must settle an uncertain acknowledgement");
        if (upgrades !== 1 || !(await notice.innerText()).includes("六小时")) throw Error("retry/ceiling notice missing");
        const button = notice.getByRole("button", { name: "空闲时重启", exact: true });
        await button.scrollIntoViewIfNeeded(); box = await button.boundingBox();
        if (!box) throw Error("idle restart button missing");
        await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2);
        await button.focus();
        await shot(page, size, scheme, "settings-idle-restart");
        await page.mouse.click(box.x + box.width / 2, box.y + box.height / 2);
        await page.waitForFunction(() => !document.querySelector("[data-testid=runner-update-notice]")?.textContent.includes("六小时"));
        if (restarts !== 1) throw Error("restart must enqueue once");
        if (size.width === 1200) {
          for (const language of ["zh", "en"]) {
            const preview = await browser.newContext({ viewport: size, colorScheme: scheme, deviceScaleFactor: 2, storageState: await context.storageState() });
            try {
              await preview.addInitScript(({ language, scheme }) => { localStorage.setItem("myco-lang", language); localStorage.setItem("myco-theme", scheme); }, { language, scheme });
              const capture = await preview.newPage();
              await capture.route("**/app/info", async r => { const response = await r.fetch(); const data = await response.json(); await r.fulfill({ response, json: { ...data, version: state.installed } }); });
              await capture.route("**/app/local", async r => { const response = await r.fetch(); const data = await response.json(); await r.fulfill({ response, json: { ...data, myco: { ...data.myco, version: state.installed } } }); });
              await capture.route("**/app/update", r => r.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify({ current: state.installed, latest: state.installed, available: false, can_install: true }) }));

              await capture.route(path, r => r.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify(state) }));
              const url = new URL(page.url()); url.searchParams.set("lang", language);
              await capture.goto(url.href);
              await capture.locator(".app-shell").waitFor();
              await go(capture, language === "zh" ? "设置" : "Settings", false);
              const find = capture.locator(".app-settings-search input");
              await find.fill(language === "zh" ? "关于" : "About"); await find.press("Enter");
              await capture.locator("[data-testid=runner-update-notice]").getByText(language === "zh" ? /runner 正在运行 v0.23.9/ : /Runner on v0.23.9/).waitFor();
              await settle(capture, 200);
              await shot(capture, size, scheme, `runner-idle-update-${language}`);
            } finally { await preview.close(); }
          }
        }

      } finally {
        intentionalUpgradeAckLoss.delete(page);
        await page.unroute(path, route);
        await page.unroute("**/app/local/upgrade/restart", restart);
        await closeSettings(page);
      }
    });

    // 使用文档: from the last row of Settings' nav (and Settings › About;
    // no longer in the workspace menu); pages in
    // groups on the left, the page on the right, links between pages, a
    // search; a narrow window picks the page from one list.
    await step("使用文档", async () => {
      await go(page, "设置", narrow);
      const navGuide = page.locator("[data-testid=settings-nav-guide]");
      if (await navGuide.isVisible()) {
        await clickVisible(page, navGuide);
      } else {
        // (a narrow window: Settings' search finds it under About)
        const box = page.locator(".app-settings-search input");
        await box.fill("使用文档");
        await box.press("Enter");
        await clickVisible(page, page.locator("[data-testid=settings-guide]"));
      }
      const help = page.locator("[data-testid=help]");
      await help.waitFor({ timeout: 10_000 });
      const doc = help.locator("[data-testid=help-doc]");
      if (narrow) {
        await help.locator(".hp-pick").selectOption("projects");
      } else {
        if ((await help.locator(".hp-item").count()) < 12) throw new Error("使用文档左边应列出全部文档");
        await clickVisible(page, help.locator(".hp-item", { hasText: /^项目$/ }));
      }
      await page.waitForFunction(() => document.querySelector("[data-testid=help-doc]")?.getAttribute("data-doc") === "projects", null, { timeout: 5_000 });
      if (!(await doc.innerText()).includes("协调者")) throw new Error("项目那篇应讲协调者");
      await settle(page, 200);
      await shot(page, size, scheme, "help");
      // Its pictures are there (each screenshot a page names is bundled)
      // and one opens full size.
      const pics = doc.locator(".md img");
      if ((await pics.count()) < 1) throw new Error("项目那篇应有配图");
      // Guide pictures load lazily. Visit each one before asserting it loaded;
      // offscreen pictures are not broken merely because the browser deferred them.
      for (let i = 0; i < await pics.count(); i++) {
        await pics.nth(i).scrollIntoViewIfNeeded();
        await page.waitForFunction((index) => {
          const img = document.querySelectorAll("[data-testid=help-doc] .md img")[index];
          return img instanceof HTMLImageElement && img.complete && img.naturalWidth > 0;
        }, i, { timeout: 10_000 });
      }
      await clickVisible(page, pics.first());
      await page.locator(".lightbox").waitFor({ timeout: 5_000 });
      await page.keyboard.press("Escape");
      await page.locator(".lightbox").waitFor({ state: "detached", timeout: 5_000 });
      // A link to another page opens it here.
      await clickVisible(page, help.locator(".hp-pager-btn.is-next"));
      await page.waitForFunction(() => document.querySelector("[data-testid=help-doc]")?.getAttribute("data-doc") === "superagent", null, { timeout: 5_000 });
      if (!narrow) {
        await help.locator(".hp-search input").fill("webhook");
        await help.locator(".hp-item", { hasText: "自动化" }).first().waitFor({ timeout: 5_000 });
        await help.locator(".hp-search input").press("Enter");
        await page.waitForFunction(() => document.querySelector("[data-testid=help-doc]")?.getAttribute("data-doc") === "automations", null, { timeout: 5_000 });
      }
      await navBackClick(page);
    });

    // 上手引导 again (Settings › About): this computer's agent CLIs and its
    // sessions to bring in; skipping leaves things as they were.
    await step("设置 · 上手引导", async () => {
      await go(page, "设置", narrow);
      const box = page.locator(".app-settings-search input");
      await box.fill("上手引导");
      await box.press("Enter");
      await clickVisible(page, page.locator('[data-setting="prepare"]').getByRole("button", { name: "重新打开" }));
      const prep = page.locator("[data-testid=prepare]");
      await prep.waitFor({ timeout: 10_000 });
      await prep.locator('[data-agent-cli="claude"]').waitFor({ timeout: 10_000 });
      await settle(page, 300);
      await shot(page, size, scheme, "prepare");
      await clickVisible(page, prep.getByRole("button", { name: "先跳过" }));
      await prep.waitFor({ state: "detached", timeout: 10_000 });
      await page.locator(".app-settings-head").waitFor({ timeout: 10_000 });
      await closeSettings(page);
      // With it, the 上手清单 at the foot of the sidebar ticks what is done,
      // and pages say what they are for the first time.
      if (narrow) await sidebar(page, true);
      const list = page.locator("[data-testid=checklist]");
      await list.waitFor({ timeout: 10_000 });
      await list.locator('.ob-step.is-done[data-step="agent"]').waitFor({ timeout: 10_000 });
      await settle(page, 300);
      await shot(page, size, scheme, "checklist");
      // 认识你的工作区: Settings opens on 工作区, and it is ticked.
      await clickVisible(page, list.locator('.ob-step[data-step="workspace"]'));
      await page.locator(".app-settings-head h2", { hasText: "工作区" }).waitFor({ timeout: 10_000 });
      if (narrow) await sidebar(page, true);
      await list.locator('.ob-step.is-done[data-step="workspace"]').waitFor({ timeout: 10_000 });
      // The last step: what else myco does, in the user guide; ticked.
      await closeSettings(page);
      if (narrow) await sidebar(page, true);
      await clickVisible(page, list.locator('.ob-step[data-step="guide"]'));
      await page.locator("[data-testid=help]").waitFor({ timeout: 10_000 });
      if (narrow) await sidebar(page, true);
      await list.locator('.ob-step.is-done[data-step="guide"]').waitFor({ timeout: 10_000 });
      if (narrow) await sidebar(page, false);
      await go(page, "应用", narrow);
      const intro = page.locator("[data-testid=intro-apps]");
      await intro.waitFor({ timeout: 10_000 });
      await clickVisible(page, intro.getByRole("button", { name: "知道了" }));
      await intro.waitFor({ state: "detached", timeout: 5_000 });
      // Put away, for the steps after this one.
      if (narrow) await sidebar(page, true);
      await clickVisible(page, list.getByRole("button", { name: "不再显示上手清单" }));
      await list.waitFor({ state: "detached", timeout: 5_000 });
      await page.evaluate(() => { localStorage.removeItem("myco-onboard"); window.dispatchEvent(new CustomEvent("myco-onboard-changed")); });
      if (narrow) await sidebar(page, false);
    });

    // Settings › Agents: the agent CLIs on this computer, installed or not,
    // signed in or not; a button opens a terminal for what is missing, or
    // shows the command when no terminal could be opened.
    await step("设置 · 本机 agent", async () => {
      await go(page, "设置", narrow);
      await clickVisible(page, page.locator(".app-settings-tab", { hasText: "本机 agent" }));
      const lines = page.locator(".la-line");
      await lines.first().waitFor({ timeout: 10_000 });
      if (await lines.count() !== 4) throw new Error(`应列出 4 个 agent，实际 ${await lines.count()}`);
      const codex = page.locator('.la-line[data-agent-cli="codex"]');
      await codex.locator(".app-pill", { hasText: "未登录" }).waitFor({ timeout: 5_000 });
      await settle(page, 200);
      await shot(page, size, scheme, "settings-agents");
      await codex.getByRole("button", { name: "登录" }).click();
      await codex.locator(".la-opened", { hasText: "已经在终端里打开了" }).waitFor({ timeout: 5_000 });
      await page.locator(".la-foot").getByRole("button", { name: "重新检查" }).click();
      await page.locator('.la-line[data-agent-cli="codex"][data-agent-state="ready"]').waitFor({ timeout: 5_000 });
      // No terminal here: the command to copy instead.
      const oc = page.locator('.la-line[data-agent-cli="opencode"]');
      await oc.getByRole("button", { name: "安装" }).click();
      await clickVisible(page, page.locator(".app-ctx-item, [role=menuitem]", { hasText: "用官方方式安装" }).first());
      await oc.locator(".app-command code", { hasText: "opencode.ai/install" }).waitFor({ timeout: 5_000 });
      await settle(page, 200);
      await shot(page, size, scheme, "settings-agents-command");
      if (narrow) await sidebar(page, false);
    });

    await step("设置 · CLI 登录状态", async () => {
      const zh = scheme === "dark";
      let checked = false;
      const fixtures = [
        { cli: "codebuddy", name: "CodeBuddy Code", state: "unknown" },
        { cli: "qoder", name: "Qoder CLI", state: "ready" },
        { cli: "kimi", name: "Kimi Code", state: "unknown" },
        { cli: "gemini", name: "Gemini CLI", state: "signed_out" },
      ].map(a => ({ ...a, path: `/demo/bin/${a.cli}`, version: "1.0.0", install: "example-install", login: a.cli }));
      await page.route("**/app/local/agents", route => route.fulfill({ json: {
        agents: fixtures.map(a => a.cli === "codebuddy" && checked ? { ...a, state: "ready" } : a),
      } }));
      let loginRequested = false;
      await page.route("**/app/local/agents/kimi/terminal", async route => {
        if (route.request().postDataJSON().action !== "login") throw Error("secondary link must request login");
        loginRequested = true;
        await route.fulfill({ json: { opened: true, command: "kimi" } });
      });
      await page.goto(`${r.base}/?lang=${zh ? "zh" : "en"}`);
      await page.locator(".app-shell").waitFor();
      await sidebar(page, true);
      await clickVisible(page, page.locator(".sp-switch .app-hub-trigger"));
      await clickVisible(page, page.locator(".app-hub-menu-item", { hasText: zh ? "设置" : "Settings" }));
      await clickVisible(page, page.locator(".app-settings-tab", { hasText: zh ? "本机 agent" : "Agents" }));
      const unknown = page.locator('.la-line[data-agent-cli="codebuddy"]');
      await unknown.locator(".app-pill", { hasText: zh ? "已安装" : "Installed" }).waitFor();
      await unknown.getByText(zh ? "看不出是否登录，能用就不用管。需要时可以去登录。" : "Sign-in status is unknown. If it works, no action is needed. Sign in only if needed.", { exact: true }).waitFor();
      await unknown.locator(".app-linklike", { hasText: zh ? "去登录" : "Go to sign in" }).waitFor();
      if (await unknown.locator(".app-btn").count()) throw Error("unknown auth must not have a primary sign-in button");
      await page.locator('.la-line[data-agent-cli="gemini"]').getByRole("button", { name: zh ? "登录" : "Sign in", exact: true }).waitFor();
      const kimi = page.locator('.la-line[data-agent-cli="kimi"]');
      await kimi.getByRole("button", { name: zh ? "去登录" : "Go to sign in", exact: true }).click();
      await kimi.locator(".la-opened").waitFor();
      if (!loginRequested) throw Error("secondary sign-in must remain available");
      checked = true;
      await page.locator(".la-foot").getByRole("button", { name: zh ? "重新检查" : "Check again", exact: true }).click();
      for (const cli of ["codebuddy", "qoder"]) {
        const line = page.locator(`.la-line[data-agent-cli="${cli}"][data-agent-state="ready"]`);
        await line.waitFor();
        if (await line.locator("button").count()) throw Error("ready CLI must not ask for login");
      }
      await shot(page, size, scheme, "settings-cli-auth");
      await closeSettings(page);
      await page.unroute("**/app/local/agents");
      await page.unroute("**/app/local/agents/kimi/terminal");
      await page.goto(`${r.base}/?lang=zh`);
      await page.locator(".app-shell").waitFor();
    });

    // A proxy for the App: from the environment (as before), none, or one
    // set here; tried before it is saved, in force once saved.
    await step("设置 · 代理", async () => {
      await go(page, "设置", narrow);
      await clickVisible(page, page.locator(".app-settings-tab", { hasText: "代理" }));
      const card = page.locator(".app-setting-card", { hasText: "代理" });
      await card.getByRole("tab", { name: "跟系统环境", selected: true }).waitFor({ timeout: 10_000 });
      await card.getByRole("tab", { name: "手动设置" }).click();
      await card.getByRole("tab", { name: "SOCKS5" }).click();
      await card.locator("label", { hasText: "地址" }).locator("input").fill("127.0.0.1");
      await card.locator("label", { hasText: "端口" }).locator("input").fill("9");
      await card.getByRole("button", { name: "试一下" }).click();
      await card.locator(".tr-tried.is-error", { hasText: "代理拒绝了连接" }).waitFor({ timeout: 5_000 });
      await card.locator("label", { hasText: "端口" }).locator("input").fill("1080");
      await card.getByRole("button", { name: "试一下" }).click();
      await card.locator(".tr-tried", { hasText: "连通了" }).waitFor({ timeout: 5_000 });
      await card.getByRole("button", { name: "保存" }).click();
      await card.locator(".tr-tried", { hasText: "已保存" }).waitFor({ timeout: 5_000 });
      await settle(page, 200);
      await shot(page, size, scheme, "settings-proxy");
      // Back to the environment's (the other windows share the mock).
      await card.getByRole("tab", { name: "跟系统环境" }).click();
      await card.getByRole("button", { name: "保存" }).click();
      await card.locator(".tr-tried", { hasText: "已保存" }).waitFor({ timeout: 5_000 });
      if (narrow) await sidebar(page, false);
    });

    // Translating what an agent wrote: nothing until a service has a key
    // (Settings › 翻译); then by hand from its time, the original a click away.
    await step("翻译", async () => {
      await openMember(page, narrow, "聊天", "Review (Codex 云端)");
      await noRound(page);
      const reply = page.locator(".conv-detail .conv-msg.is-agent").last();
      await reply.waitFor({ timeout: 10_000 });
      await reply.hover();
      if (await reply.locator(".conv-translate-btn").count()) throw new Error("还没填翻译服务的密钥时，消息旁不该有「翻译」");
      await go(page, "设置", narrow);
      await clickVisible(page, page.locator(".app-settings-tab", { hasText: "翻译" }));
      if (await page.getByRole("tab", { name: /MyMemory/ }).count()) throw new Error("不该再有 MyMemory");
      await page.getByRole("tab", { name: "DeepL" }).click();
      await page.locator(".tr-fields input[type=password]").fill("demo-key:fx");
      await page.getByRole("button", { name: "保存" }).click();
      await page.locator('.tr-fields input[placeholder*="钥匙串"]').waitFor({ timeout: 5_000 });
      await page.getByRole("button", { name: "试一下" }).click();
      await page.locator(".tr-tried", { hasText: "〔译〕" }).waitFor({ timeout: 5_000 });
      await settle(page, 200);
      await shot(page, size, scheme, "settings-translate");
      if (narrow) await sidebar(page, false);
      await openMember(page, narrow, "聊天", "Review (Codex 云端)");
      await noRound(page);
      const again = page.locator(".conv-detail .conv-msg.is-agent").last();
      await again.hover();
      await again.locator(".conv-translate-btn").click();
      await again.getByText("〔译〕").first().waitFor({ timeout: 5_000 });
      await again.locator(".conv-translated", { hasText: "已翻译" }).waitFor({ timeout: 5_000 });
      await settle(page, 200);
      await shot(page, size, scheme, "chat-translated");
      await again.locator(".conv-translated button", { hasText: "显示原文" }).click();
      await again.locator(".conv-translated").waitFor({ state: "detached", timeout: 5_000 });
      // The key goes again, for the next pass.
      await go(page, "设置", narrow);
      await clickVisible(page, page.locator(".app-settings-tab", { hasText: "翻译" }));
      await page.getByRole("button", { name: "删掉密钥" }).click();
      await page.locator('.tr-fields input[placeholder="粘贴 API 密钥"]').waitFor({ timeout: 5_000 });
      if (narrow) await sidebar(page, false);
    });

    // 只看进度: runs show what the agent reported, not its steps.
    // Before a page uses this computer the App asks the person (one
    // question; 始终允许 is kept, and the screen may be allowed always while
    // commands are only ever for this run); Settings › 应用权限 lists what
    // pages may do and takes it back, after which the page is asked again.
    await step("网页 · 用电脑前先问", async () => {
      await go(page, "官网改版", narrow);
      await page.evaluate(() => window.dispatchEvent(new CustomEvent("myco-open-page", { detail: { kind: "page", hubId: "hub_studio", id: "pg_consent" } })));
      const frame = page.frameLocator('iframe.pg-frame[aria-label="提醒我"]');
      await frame.locator("#go").waitFor({ timeout: 15_000 });
      await page.locator("[data-testid=page-loading]").waitFor({ state: "detached", timeout: 10_000 });
      await settle(page, 300);
      // (a click event on the button: the docked frame's hit test is not what is tried here)
      await frame.locator("#go").dispatchEvent("click");
      const ask = page.locator(".pg-ask", { hasText: "发系统通知" });
      await ask.waitFor({ timeout: 10_000 });
      if (!(await ask.innerText()).includes("「提醒我」")) throw new Error(`应写明是哪个应用要用：${await ask.innerText()}`);
      if (!(await ask.getByRole("button", { name: "这次允许" }).count())) throw new Error("应能只允许这一次");
      await settle(page, 200);
      if (!(await ask.innerText()).includes("以后这个应用不再问")) throw new Error(`应说明始终允许以后不再问：${await ask.innerText()}`);
      await shot(page, size, scheme, "page-os-consent");
      await ask.getByRole("button", { name: "始终允许" }).click();
      await frame.locator("#out", { hasText: "已提醒" }).waitFor({ timeout: 10_000 });
      // the second time: no question
      await frame.locator("#go").dispatchEvent("click");
      await settle(page, 400);
      if (await ask.count()) throw new Error("始终允许后不该再问");
      // the screen: may be allowed always
      await frame.locator("#shot").dispatchEvent("click");
      const askScreen = page.locator(".pg-ask", { hasText: "截取或录制屏幕" });
      await askScreen.waitFor({ timeout: 10_000 });
      await askScreen.getByRole("button", { name: "始终允许" }).click();
      await frame.locator("#shot-out", { hasText: "已截屏" }).waitFor({ timeout: 10_000 });
      // commands: only this run, and the dialog says why
      await frame.locator("#run").dispatchEvent("click");
      const askRun = page.locator(".pg-ask", { hasText: "运行命令" });
      await askRun.waitFor({ timeout: 10_000 });
      if (await askRun.getByRole("button", { name: "始终允许" }).count()) throw new Error("运行命令不该有始终允许");
      if (!(await askRun.innerText()).includes("撤不回")) throw new Error(`应说明为什么没有始终允许：${await askRun.innerText()}`);
      await settle(page, 200);
      await shot(page, size, scheme, "page-os-consent-once");
      await askRun.getByRole("button", { name: "这次允许" }).click();
      await frame.locator("#run-out", { hasText: "已运行" }).waitFor({ timeout: 10_000 });
      // (the page panel goes away first: in a narrow window it covers the sidebar)
      const panel = page.locator(".pg-panel:visible");
      if (await panel.count()) {
        await clickVisible(page, panel.getByRole("button", { name: "收起" }).first());
        await panel.waitFor({ state: "hidden", timeout: 5_000 });
      }
      await go(page, "设置", narrow);
      await clickVisible(page, page.locator(".app-settings-tab", { hasText: "应用权限" }));
      const card = page.locator(".app-setting-card[data-setting='app-permissions']");
      const row = card.locator(".app-perm-page", { hasText: "提醒我" });
      await row.waitFor({ timeout: 10_000 });
      const rowText = await row.innerText();
      if (!rowText.includes("发系统通知") || !rowText.includes("始终允许") || !rowText.includes("截取或录制屏幕")) throw new Error(`应用权限应列出它：${rowText}`);
      if (!/运行命令[^\n]*\n[^\n]*这次允许/.test(rowText)) throw new Error(`运行命令应是这次允许：${rowText}`);
      if (!(await card.locator(".app-perm-page", { hasText: "空间清理" }).innerText()).includes("这次允许")) throw new Error("应分清始终允许和这次允许");
      await settle(page, 200);
      await shot(page, size, scheme, "settings-app-permissions");
      for (const what of ["发系统通知", "截取或录制屏幕", "运行命令"]) {
        await row.locator(".app-perm-item", { hasText: what }).getByRole("button", { name: "收回" }).click();
        await row.locator(".app-perm-item", { hasText: what }).waitFor({ state: "detached", timeout: 5_000 });
      }
      await row.waitFor({ state: "detached", timeout: 5_000 });
    });

    // 稍后读: a page made from an app has no agent of its own; the person
    // picks who handles it, confirms the automation it proposes in one
    // click, and the page's send goes to that agent. ⌘⇧S saves a browser's
    // tab (or the clipboard's link) to read later.
    await step("稍后读 · 处理者、自动化和保存", async () => {
      await go(page, "官网改版", narrow);
      await page.evaluate(() => window.dispatchEvent(new CustomEvent("myco-open-page", { detail: { kind: "page", hubId: "hub_studio", id: "pg_readlater" } })));
      const frame = page.frameLocator('iframe.pg-frame[aria-label="稍后读"]');
      await frame.locator("#who").waitFor({ timeout: 15_000 });
      await page.locator("[data-testid=page-loading]").waitFor({ state: "detached", timeout: 10_000 });
      await settle(page, 300);
      // who handles it: only the person's own conversations
      await frame.locator("#who").dispatchEvent("click");
      const pick = page.locator(".pg-ask", { hasText: "哪个会话来处理" });
      await pick.waitFor({ timeout: 10_000 });
      const rows = pick.locator(".pg-handler-list .app-row");
      if (!(await rows.count())) throw new Error("应列出你的会话");
      await settle(page, 200);
      await shot(page, size, scheme, "read-later-handler");
      await rows.first().click();
      await frame.locator("#who-out", { hasText: "agent" }).waitFor({ timeout: 10_000 });
      // the automation it proposes: said in words, made in one click
      await frame.locator("#digest").dispatchEvent("click");
      const prop = page.locator(".pg-ask", { hasText: "自动化" });
      await prop.waitFor({ timeout: 10_000 });
      const propText = await prop.innerText();
      if (!propText.includes("每天 18:30") || !propText.includes("今晚 3 篇")) throw new Error(`应写明时间和名称：${propText}`);
      await settle(page, 200);
      await shot(page, size, scheme, "read-later-automation");
      await prop.getByRole("button", { name: "创建" }).click();
      await frame.locator("#digest-out", { hasText: "id" }).waitFor({ timeout: 10_000 });
      // a link the page saves: the person confirms it in the Read later dialog
      await frame.locator("#save").dispatchEvent("click");
      const save = page.locator(".rl-dialog");
      await save.waitFor({ timeout: 10_000 });
      if ((await save.locator("input").first().inputValue()) !== "https://example.com/long-read") throw new Error("应填好页面给的链接");
      await save.getByRole("button", { name: "存下" }).click();
      await save.locator(".rl-done", { hasText: "存到了稍后读" }).waitFor({ timeout: 10_000 });
      await save.getByRole("button", { name: "完成" }).click();
      await frame.locator("#save-out", { hasText: "saved" }).waitFor({ timeout: 10_000 });
      const panel = page.locator(".pg-panel:visible");
      if (await panel.count()) {
        await clickVisible(page, panel.getByRole("button", { name: "收起" }).first());
        await panel.waitFor({ state: "hidden", timeout: 5_000 });
      }
      // ⌘⇧S: the browsers' front tabs and the clipboard's link
      await page.keyboard.press("ControlOrMeta+Shift+KeyS");
      await save.waitFor({ timeout: 10_000 });
      await save.locator(".rl-tabs .app-row", { hasText: "The case for slow reading" }).waitFor({ timeout: 10_000 });
      await settle(page, 200);
      await shot(page, size, scheme, "read-later-save");
      await save.locator(".rl-tabs .app-row", { hasText: "Agents and attention" }).click();
      await save.getByRole("button", { name: "存下" }).click();
      await save.locator(".rl-done").waitFor({ timeout: 10_000 });
      await settle(page, 200);
      await shot(page, size, scheme, "read-later-saved");
      await save.getByRole("button", { name: "完成" }).click();
      await save.waitFor({ state: "detached", timeout: 5_000 });
    });

    // 侧栏显示: every entry shows until hidden, from Settings or by
    // right-clicking it in the sidebar; shown again from Settings.
    await step("设置 · 侧栏显示", async () => {
      await go(page, "设置", narrow);
      await clickVisible(page, page.locator(".app-settings-tab", { hasText: "外观" }));
      const row = page.locator("[data-setting=nav-entries]");
      await row.waitFor({ timeout: 5_000 });
      const chip = (name) => row.locator(".nav-show-chip", { hasText: name });
      if ((await row.locator(".nav-show-chip.is-on").count()) !== (await row.locator(".nav-show-chip").count())) throw new Error("默认应全部显示");
      await chip("自动化").click();
      await page.waitForFunction(() => !document.querySelector(".sp-nav-auto"), null, { timeout: 5_000 });
      if (await chip("自动化").getAttribute("aria-pressed") !== "false") throw new Error("隐藏后按钮应显示为关");
      await settle(page, 200);
      await shot(page, size, scheme, "settings-nav-entries");
      await page.keyboard.press("Escape");
      await sidebar(page, true);
      // right-click an entry: hide it
      await page.locator(".sp-nav-workflows").click({ button: "right" });
      await page.locator(".conv-menu").getByRole("menuitem", { name: "在侧栏隐藏「工作流」" }).click();
      await page.locator(".sp-nav-workflows").waitFor({ state: "detached", timeout: 5_000 });
      // No note about it in the sidebar: what is hidden is managed in Settings.
      if (await page.locator("[data-testid=nav-hidden-note]").count()) throw new Error("隐藏后侧栏不该再写「已隐藏」");
      // and back, from Settings
      await go(page, "设置", narrow);
      await clickVisible(page, page.locator(".app-settings-tab", { hasText: "外观" }));
      await chip("自动化").click();
      await chip("工作流").click();
      await page.keyboard.press("Escape");
      await sidebar(page, true);
      await page.locator(".sp-nav-auto").waitFor({ timeout: 5_000 });
      await page.locator(".sp-nav-workflows").waitFor({ timeout: 5_000 });
      if (await page.locator("[data-testid=nav-hidden-note]").count()) throw new Error("全部显示时不该有「已隐藏」提示");
      if (narrow) await sidebar(page, false);
    });

    // An App updated from before 侧栏显示, or with a setting it cannot read:
    // everything shows (projects and chats above all).
    await step("设置 · 侧栏显示（升级上来）", async () => {
      for (const v of [null, "not json", "{\"projects\":true}"]) {
        await page.evaluate((x) => { if (x === null) localStorage.removeItem("myco-nav-hidden"); else localStorage.setItem("myco-nav-hidden", x); }, v);
        await page.reload({ waitUntil: "domcontentloaded" });
        // (the shell first: sidebar() reads it before it is there as hidden,
        // and its click would then close the sidebar)
        await page.locator(".app-crumbbar").waitFor({ timeout: 15_000 });
        await sidebar(page, true);
        await page.locator(".app-sidebar").getByText("官网改版", { exact: true }).first().waitFor({ timeout: 15_000 });
        await page.locator(".app-sidebar").getByText("PM (Codex)", { exact: true }).first().waitFor({ timeout: 5_000 });
        for (const sel of [".sp-nav-auto", ".sp-nav-workflows", ".sp-nav-templates", ".sp-nav-computers", ".sp-nav-projects", ".sp-nav-chats"]) {
          if (!(await page.locator(sel).count())) throw new Error(`没有存过或读不出侧栏设置时（${v}）应全部显示，缺 ${sel}`);
        }
        if (await page.locator("[data-testid=nav-hidden-note]").count()) throw new Error("没有隐藏时不该有「已隐藏」提示");
      }
      await page.evaluate(() => localStorage.removeItem("myco-nav-hidden"));
      if (narrow) await sidebar(page, false);
    });

    await step("设置 · 只看进度", async () => {
      await go(page, "设置", narrow);
      await clickVisible(page, page.locator(".app-settings-tab", { hasText: "外观" }));
      await page.getByRole("tab", { name: "只看进度" }).click();
      if (narrow) await sidebar(page, false);
      await openMember(page, narrow, "聊天", "Review (Codex 云端)");
      await noRound(page);
      await settle(page, 600);
      const steps = await page.locator(".conv-detail .trace-group, .conv-detail .trace-think").count();
      if (steps) throw new Error(`只看进度时不该显示思考和命令，还有 ${steps} 处`);
      await shot(page, size, scheme, "chat-progress-only");
      await go(page, "设置", narrow);
      await clickVisible(page, page.locator(".app-settings-tab", { hasText: "外观" }));
      await page.getByRole("tab", { name: "全部" }).click();
      if (narrow) await sidebar(page, false);
    });

    await step("单聊 · 点选卡", async () => {
      await openMember(page, narrow, "聊天", "Review (Codex 云端)");
      const box = page.locator(".conv-detail .conv-compose-input");
      // No round running (the chat may still be empty when run alone).
      await page.waitForFunction(() => {
        const el = document.querySelector(".conv-detail .conv-compose-input");
        return !!el && !(el.getAttribute("placeholder") || "").includes("补充");
      }, null, { timeout: 30_000 });
      await box.fill("把演示剪成 40 秒，开场怎么放你问我");
      await box.press("Enter");
      const card = page.locator(".conv-detail .ask.is-live").last();
      await card.waitFor({ timeout: 15_000 });
      if (await page.locator(".conv-detail .trace.is-live").count()) throw new Error("等你决定时不该还显示在干活");
      if (!((await box.getAttribute("placeholder")) || "").includes("回答")) throw new Error("等你决定时输入框应提示回答它的问题");
      await settle(page, 300);
      await shot(page, size, scheme, "ask-card");
      await card.getByRole("button", { name: /先放结果/ }).click();
      await page.locator(".conv-detail .ask.is-answered .ask-answer", { hasText: "你选了：先放结果" }).last().waitFor({ timeout: 10_000 });
      if (await page.locator(".conv-detail .conv-supplement", { hasText: "先放结果" }).count()) throw new Error("回答不该再显示成一条补充");
      await page.waitForFunction(() => {
        const d = document.querySelector(".conv-detail");
        return !!d && d.querySelectorAll(".trace.is-live, .trace.is-waiting").length === 0;
      }, null, { timeout: 30_000 });
      // An answer with no run above it (a cloud session, 只看进度) sits
      // right under your bubble: it keeps clear of the bubble's floating
      // time and copy button.
      const clear = await page.evaluate(() => {
        const m = [...document.querySelectorAll(".conv-detail .conv-msg.is-me:not(.is-system)")].pop();
        if (!m) return null;
        const bare = document.createElement("div");
        bare.className = "conv-msg is-agent";
        bare.textContent = "一条紧跟在你气泡下面、没有过程的回答";
        m.after(bare);
        m.querySelector(".conv-msg-meta")?.classList.remove("is-shown");
        const gap = bare.getBoundingClientRect().top - m.querySelector(".conv-msg-meta").getBoundingClientRect().bottom;
        bare.remove();
        return gap;
      });
      if (clear !== null && clear < 0) throw new Error(`没有过程的回答压到了气泡下面的时间和复制按钮上（差 ${clear}px）`);
      await clickVisible(page, page.locator(".conv-head button").first());
    });

    // A screenshot an agent showed with its progress, buried by later
    // messages while its task is still open: it floats over the foot of the
    // chat (not while the chat shows it), opens full size, and × puts it away.
    await step("单聊 · 进度截图浮在输入框上方", async () => {
      await fetch(`http://${HOST}:${mockPort()}/app/mock/progress-shot`, { method: "POST" });
      await openMember(page, narrow, "聊天", "MCP Claude");
      const float = page.locator(".conv-detail [data-testid=progress-shots]");
      await float.waitFor({ timeout: 15_000 });
      await page.evaluate(() => localStorage.removeItem("myco-progress-shots-dismissed"));
      if ((await float.locator(".conv-floatshots-pic").count()) !== 2) throw new Error("两张进度截图都应浮出来");
      const fb = await float.boundingBox();
      const cb = await page.locator(".conv-detail .conv-compose-box").boundingBox();
      if (!fb || !cb || fb.y + fb.height > cb.y + 1) throw new Error("浮出的截图应在输入框上方，不压住输入框");
      await settle(page, 200);
      await shot(page, size, scheme, "chat-progress-shots");
      // Scrolled back to the newer one (as a person scrolls): no copy of it
      // over the chat, only the older one still floats.
      const sb = await page.locator(".conv-detail .conv-scroll").boundingBox();
      const floatCount = () => float.locator(".conv-floatshots-pic").count();
      await page.mouse.move(sb.x + sb.width / 2, sb.y + 40);
      for (let i = 0; i < 60 && (await floatCount()) === 2; i++) { await page.mouse.wheel(0, -120); await page.waitForTimeout(120); }
      if ((await floatCount()) !== 1) throw new Error("滚到较新的截图时，浮窗应只剩较早的那张");
      if (!(await float.locator('img[alt="登录页改前.png"]').count())) throw new Error("看得见的那张不该再浮在上面");
      await page.locator(".conv-detail .conv-scroll").evaluate((el) => { el.scrollTop = el.scrollHeight; });
      await page.waitForFunction(() => document.querySelectorAll(".conv-detail [data-testid=progress-shots] .conv-floatshots-pic").length === 2, null, { timeout: 5_000 });
      await clickVisible(page, float.locator(".conv-floatshots-pic").first());
      await page.locator(".lightbox").waitFor({ timeout: 5_000 });
      await page.keyboard.press("Escape");
      await page.locator(".lightbox").waitFor({ state: "detached", timeout: 5_000 });
      // Put away while one of them is in view (only the other floats): both
      // stay away, also once scrolled past, after leaving the chat, and
      // after a reload.
      await page.mouse.move(sb.x + sb.width / 2, sb.y + 40);
      for (let i = 0; i < 60 && (await floatCount()) !== 1; i++) { await page.mouse.wheel(0, -120); await page.waitForTimeout(120); }
      if ((await floatCount()) !== 1) throw new Error("滚到一张截图在视野里时，浮窗应只剩另一张");
      await clickVisible(page, float.getByRole("button", { name: "收起进度截图" }));
      await float.waitFor({ state: "detached", timeout: 5_000 });
      await page.locator(".conv-detail .conv-scroll").evaluate((el) => { el.scrollTop = el.scrollHeight; });
      await settle(page, 400);
      if (await float.count()) throw new Error("收起后滚回底部，截图浮窗不该又出来");
      await openMember(page, narrow, "聊天", "Review (Codex 云端)");
      await openMember(page, narrow, "聊天", "MCP Claude");
      await page.locator(".conv-detail .conv-head", { hasText: "MCP Claude" }).waitFor({ timeout: 10_000 });
      await settle(page, 600);
      if (await float.count()) throw new Error("收起后离开再进来，截图浮窗不该又出来");
      await page.reload({ waitUntil: "domcontentloaded" });
      await page.locator(".app-shell").waitFor({ timeout: 15_000 });
      await openMember(page, narrow, "聊天", "MCP Claude");
      await page.locator(".conv-detail .conv-head", { hasText: "MCP Claude" }).waitFor({ timeout: 10_000 });
      await settle(page, 600);
      if (await float.count()) throw new Error("收起后重新加载，截图浮窗不该又出来");
    });

    // A question that comes after a later task was answered: in the chat
    // below that answer (in time), with its choices, answered for the task
    // it was asked on (not drawn dead inside the answered run).
    await step("单聊 · 晚到的提问", async () => {
      const made = await (await fetch(`http://${HOST}:${mockPort()}/app/mock/late-ask`, { method: "POST" })).json();
      await openMember(page, narrow, "聊天", "MCP Claude");
      const card = page.locator(`.conv-detail .conv-ask .ask.is-live[data-ask="${made.ask}"]`);
      await card.waitFor({ timeout: 15_000 });
      if (await page.locator(`.conv-detail .trace .ask[data-ask="${made.ask}"]`).count()) throw new Error("晚到的提问不该还画在已经答完的那一轮里");
      const order = await page.evaluate((id) => {
        const ans = [...document.querySelectorAll(".conv-detail .conv-msg")].find((el) => el.textContent.includes("五件里四件"));
        const q = document.querySelector(`.conv-detail .ask[data-ask="${id}"]`);
        return !!ans && !!q && !!(ans.compareDocumentPosition(q) & Node.DOCUMENT_POSITION_FOLLOWING);
      }, made.ask);
      if (!order) throw new Error("晚到的提问应在之后那条回答的下面（按时间）");
      if ((await card.locator(".ask-option:disabled").count()) > 0) throw new Error("提问的选项不该是灰的");
      await card.scrollIntoViewIfNeeded();
      await settle(page, 300);
      await shot(page, size, scheme, "ask-late");
      const exactAnswer = page.waitForRequest((request) => request.method() === "POST" && /\/messages\/[^/]+\/answer$/.test(new URL(request.url()).pathname));
      await card.getByRole("button", { name: /收紧成这 11 个/ }).click();
      const answerRequest = (await exactAnswer).postDataJSON();
      if (answerRequest.question_id !== made.ask || !answerRequest.idempotency_key) throw Error("chat answers must bind the displayed question and carry a retry key");
      await page.locator(`.conv-detail .ask.is-answered[data-ask="${made.ask}"] .ask-answer`, { hasText: "你选了：收紧成这 11 个" }).waitFor({ timeout: 10_000 });
      await clickVisible(page, page.locator(".conv-head button").first());
    });

    // It asked, then ended the task without waiting: the choices still
    // work, and one chosen goes as a new message that quotes the question.
    await step("单聊 · 没等回答的提问", async () => {
      const made = await (await fetch(`http://${HOST}:${mockPort()}/app/mock/late-ask`, { method: "POST", headers: { "content-type": "application/json" }, body: JSON.stringify({ over: true }) })).json();
      await openMember(page, narrow, "聊天", "MCP Claude");
      const card = page.locator(`.conv-detail .ask[data-ask="${made.ask}"]`);
      await card.waitFor({ timeout: 15_000 });
      await card.getByText("它已经没在等这个回答了。现在选，会作为新消息发给它。", { exact: true }).waitFor();
      if (await card.locator(".ask-option:disabled").count()) throw new Error("没等回答的提问，选项不该是灰的");
      await card.scrollIntoViewIfNeeded();
      await settle(page, 300); await shot(page, size, scheme, "ask-over");
      const sent = page.waitForRequest((r) => r.method() === "POST" && /\/messages$/.test(new URL(r.url()).pathname));
      await card.getByRole("button", { name: /收紧成这 11 个/ }).click();
      const body = (await sent).postDataJSON();
      if (!body.body.startsWith("收紧成这 11 个\n\n> ") || !body.body.includes("wsl-shell 现在允许任何人") || !body.thread_id || !body.idempotency_key) throw new Error(`晚选的答案应带上原来的问题发到同一段对话：${JSON.stringify(body)}`);
      await card.locator(".ask-answer", { hasText: "你选了：收紧成这 11 个" }).waitFor({ timeout: 10_000 });
      if (await card.locator(".ask-option:not(:disabled)").count()) throw new Error("选过之后不能再选一次");
      await settle(page, 300); await shot(page, size, scheme, "ask-over-chosen");
      await clickVisible(page, page.locator(".conv-head button").first());
    });

    // The task it was asked on is older than what the chat loaded (many
    // reports since): still yours to answer, in place.
    await step("单聊 · 提问的任务没加载", async () => {
      const made = await (await fetch(`http://${HOST}:${mockPort()}/app/mock/late-ask`, { method: "POST", headers: { "content-type": "application/json" }, body: JSON.stringify({ unloaded: true }) })).json();
      await openMember(page, narrow, "聊天", "MCP Claude");
      const card = page.locator(`.conv-detail .ask.is-live[data-ask="${made.ask}"]`);
      await card.getByText("需要你决定", { exact: true }).waitFor({ timeout: 15_000 });
      if (await card.locator(".ask-option:disabled").count()) throw new Error("任务没加载出来的提问，选项不该是灰的");
      const sent = page.waitForRequest((r) => r.method() === "POST" && new URL(r.url()).pathname.endsWith(`/messages/${made.task}/answer`));
      await card.getByRole("button", { name: /收紧成这 11 个/ }).click();
      if ((await sent).postDataJSON().question_id !== made.ask) throw new Error("应回答这个问题所在的任务");
      await page.locator(`.conv-detail .ask.is-answered[data-ask="${made.ask}"] .ask-answer`, { hasText: "你选了：收紧成这 11 个" }).waitFor({ timeout: 10_000 });
      await clickVisible(page, page.locator(".conv-head button").first());
    });

    // Asked on a wakeup of its own: addressed to the agent itself, but it
    // is the person reading who decides; the choice goes as a message.
    await step("单聊 · 自己醒来时的提问", async () => {
      const made = await (await fetch(`http://${HOST}:${mockPort()}/app/mock/late-ask`, { method: "POST", headers: { "content-type": "application/json" }, body: JSON.stringify({ wake: true }) })).json();
      await openMember(page, narrow, "聊天", "MCP Claude");
      const card = page.locator(`.conv-detail .ask[data-ask="${made.ask}"]`);
      await card.getByText("选一个，会作为新消息发给它。", { exact: true }).waitFor({ timeout: 15_000 });
      if (await card.locator(".ask-option:disabled").count()) throw new Error("自己醒来时的提问，选项不该是灰的");
      await card.scrollIntoViewIfNeeded();
      await settle(page, 300); await shot(page, size, scheme, "ask-wake");
      const sent = page.waitForRequest((r) => r.method() === "POST" && /\/messages$/.test(new URL(r.url()).pathname));
      await card.getByRole("button", { name: /我来发/ }).click();
      if (!(await sent).postDataJSON().body.startsWith("我来发\n\n> ")) throw new Error("选的答案应带上原来的问题发给它");
      await card.locator(".ask-answer", { hasText: "你选了：我来发" }).waitFor({ timeout: 10_000 });
      await settle(page, 300); await shot(page, size, scheme, "ask-wake-chosen");
      await clickVisible(page, page.locator(".conv-head button").first());
    });

    // An agent's queued handoff is never a draft owned by the viewer.
    await step("单聊 · 排队归属", async () => {
      await openMember(page, narrow, "聊天", "Review (Codex 云端)");
      await noRound(page);
      const polls = "**/app/hubs/*/exchanges?*";
      const stamp = new Date().toISOString();
      const base = { to: "review", type: "task", created_at: stamp, updated_at: stamp, thread_id: "queue-owner-fixture" };
      const messages = [
        { ...base, id: "queue-mine-first", from: "@console:alice", body: "正在整理说明", status: "acked", attempts: 1 },
        { ...base, id: "queue-mine", from: "@console:alice", body: "我排队的下一条", status: "queued", attempts: 0, after: "queue-mine-first" },
        { ...base, id: "queue-peer-first", from: "pm", body: "PM 正在交接", status: "acked", attempts: 1 },
        { ...base, id: "queue-peer", from: "pm", body: "PM 排队交来的任务", status: "queued", attempts: 0, after: "queue-peer-first" },
      ];
      // Use the real recipient address selected by this pane.
      await page.route(polls, async (route) => {
        const response = await route.fetch(); const data = await response.json();
        const recipient = new URL(route.request().url()).searchParams.get("a");
        for (const m of messages) m.to = recipient && !recipient.startsWith("@") ? recipient : new URL(route.request().url()).searchParams.get("b") || "review";
        await route.fulfill({ response, json: { ...data, messages } });
      });
      intentionalQueueClaim.add(page);
      await page.route("**/app/hubs/*/messages/queue-mine/withdraw", (route) => route.fulfill({ status: 409, json: { error: "invalid_state", message: "task was already claimed" } }));
      try {
        const rows = page.locator(".conv-detail .conv-queue-row");
        await rows.filter({ hasText: "我排队的下一条" }).waitFor({ timeout: 15_000 });
        if (await rows.count() !== 1) throw Error("其他 agent 的排队任务不能出现在可编辑草稿队列里");
        await page.locator(".conv-detail .conv-scroll").getByText("PM 排队交来的任务", { exact: true }).waitFor({ timeout: 5000 });
        await shot(page, size, scheme, "conversation-queue-owner");
        await rows.getByRole("button", { name: "编辑", exact: true }).click();
        await page.getByText("这条消息已被取走或结束，不能再编辑或撤回。", { exact: true }).waitFor();
        if (await page.locator(".conv-detail .conv-compose-input").inputValue()) throw Error("领取竞争失败时不能把消息放回输入框");
        messages[1].status = "delivered";
        messages[1].attempts = 1;
        await rows.waitFor({ state: "hidden", timeout: 15_000 });
        await page.getByText("这条消息已被取走或结束，不能再编辑或撤回。", { exact: true }).waitFor();
        await shot(page, size, scheme, "conversation-queue-claimed");
      } finally {
        await page.unrouteAll({ behavior: "wait" });
        intentionalQueueClaim.delete(page);
        await clickVisible(page, page.locator(".conv-head button").first());
        // Drop the synthetic snapshot from this page's conversation memo;
        // later scenes must read the mock Hub's real messages.
        await page.reload({ waitUntil: "domcontentloaded" });
        await page.locator(".app-crumbbar").waitFor({ timeout: 15_000 });
      }
    });

    await step("单聊 · 旧工作区排队编辑", async () => {
      await openMember(page, narrow, "聊天", "Review (Codex 云端)");
      await noRound(page);
      const stamp = new Date().toISOString();
      const messages = [
        { id: "queue-old-first", from: "@console:alice", to: "review", type: "task", body: "正在整理说明", status: "acked", attempts: 1, created_at: stamp, updated_at: stamp },
        { id: "queue-old", from: "@console:alice", to: "review", type: "task", body: "保留原样的排队消息", status: "queued", attempts: 0, after: "queue-old-first", attachments: [{ file_id: "f_queue_old", name: "notes.txt", size: 12 }], created_at: stamp, updated_at: stamp },
      ];
      let unknown = false, withdrawals = 0, stops = 0;
      const stop = (req) => { if (req.method() === "POST" && /\/messages\/queue-old(?:-first)?\/stop$/.test(req.url())) stops++; };
      page.on("request", stop);
      await page.route("**/app/hubs", async route => {
        const response = await route.fetch(); const data = await response.json();
        if (unknown) for (const h of data) delete h.hub_version;
        await route.fulfill({ response, json: data });
      });
      await page.route("**/app/overview", async route => {
        const response = await route.fetch(); const data = await response.json();
        if (unknown) for (const h of data.hubs) delete h.hub_version;
        await route.fulfill({ response, json: data });
      });
      await page.route("**/app/hubs/*/exchanges?*", async route => {
        const response = await route.fetch(); const data = await response.json();
        const url = new URL(route.request().url()), a = url.searchParams.get("a");
        for (const m of messages) m.to = a && !a.startsWith("@") ? a : url.searchParams.get("b") || "review";
        await route.fulfill({ response, json: { ...data, messages } });
      });
      intentionalQueueOldHub.add(page);
      await page.route("**/app/hubs/*/messages/queue-old/withdraw", route => {
        withdrawals++;
        return route.fulfill({ status: 404, json: { error: "not_found", message: "no route for POST /v1/console/messages/queue-old/withdraw" } });
      });
      try {
        await page.request.post(`${r.base}/app/mock/hub-version`, { data: { version: "0.24.25" } });
        for (const mode of ["known", "unknown"]) {
          unknown = mode === "unknown";
          await page.reload({ waitUntil: "domcontentloaded" });
          await page.locator(".app-crumbbar").waitFor();
          await openMember(page, narrow, "聊天", "Review (Codex 云端)");
          const row = page.locator('.conv-detail [data-queue-row="queue-old"]');
          await row.waitFor({ timeout: 15_000 });
          const box = page.locator(".conv-detail .conv-compose-input");
          await box.fill("尚未发送的草稿");
          const edit = row.getByRole("button", { name: "编辑", exact: true });
          if (unknown) {
            if (await edit.isDisabled()) throw Error("未知版本应允许尝试原子撤回接口");
            await edit.click();
          } else {
            if (!await edit.isDisabled() || !(await edit.getAttribute("title")).includes("v0.24.25")) throw Error("已知旧工作区应提前禁用编辑并解释当前版本");
          }
          const note = page.getByTestId("queue-upgrade-needed");
          await note.waitFor();
          if (!(await note.innerText()).includes("v0.24.31")) throw Error("升级提示必须说明最低版本");
          if (await row.count() !== 1 || await box.inputValue() !== "尚未发送的草稿") throw Error("不支持撤回时消息和草稿必须原样保留");
          if (!await edit.isDisabled() || !await row.getByRole("button", { name: "撤回", exact: true }).isDisabled()) throw Error("不支持的原子接口不能继续提供编辑或撤回");
          if (withdrawals !== (unknown ? 1 : 0) || stops) throw Error(`不得回退停止或发送多次：withdrawals=${withdrawals}, stops=${stops}`);
          await settle(page, 300);
          await shot(page, size, scheme, `conversation-queue-old-${mode}`);
          await box.fill("");
        }
      } finally {
        page.off("request", stop);
        await page.unrouteAll({ behavior: "wait" });
        intentionalQueueOldHub.delete(page);
        await page.request.post(`${r.base}/app/mock/hub-version`, { data: { version: "0.24.31" } });
        await page.reload({ waitUntil: "domcontentloaded" });
        await page.locator(".app-crumbbar").waitFor();
      }
    });

    // While a round is running the box speaks for that round: Enter adds to
    // it (one run, one loading) and ⌘/Ctrl+Enter puts the next message
    // behind it, listed above the box until the round ends.
    await step("单聊 · 补充和排队", async () => {
      await openMember(page, narrow, "聊天", "Review (Codex 云端)");
      await noRound(page);
      const box = page.locator(".conv-detail .conv-compose-input");
      const task = "整理发布说明，按模块分组";
      await box.fill(task);
      await box.press("Enter");
      await page.locator(".conv-msg.is-me", { hasText: task }).last().waitFor({ timeout: 20_000 });
      // Queued first, while there is time before this round ends.
      const nextText = "然后写个标题";
      await box.fill(nextText);
      await box.press(NEXT_KEY);
      const rows = page.locator(".conv-detail .conv-queue-row");
      await rows.first().waitFor({ timeout: 10_000 });
      const dropText = "这条撤回";
      await box.fill(dropText);
      // (with a picture: editing it gives the picture back too)
      await page.locator(".conv-detail .conv-compose input[type=file]").setInputFiles({ name: "排队配图.png", mimeType: "image/png", buffer: Buffer.from(TINY_PNG, "base64") });
      await page.locator(".conv-detail .conv-compose .att-chip:not(.is-busy)").first().waitFor({ timeout: 10_000 });
      await box.press(NEXT_KEY);
      await page.waitForFunction(() => !document.querySelector(".conv-detail .conv-compose .att-chip"), null, { timeout: 10_000 });
      // (A long conversation takes a moment to draw the second row.)
      await page.waitForFunction(() => document.querySelectorAll(".conv-detail .conv-queue-row").length === 2, null, { timeout: 5_000 }).catch(() => undefined);
      if ((await rows.count()) !== 2) throw new Error(`连着排两条应有两行，实际 ${await rows.count()} 行`);
      const order = (await rows.allInnerTexts()).map(compactText);
      if (!order[0].includes(nextText) || !order[1].includes(dropText)) throw new Error(`排队应按先后排：${JSON.stringify(order)}`);
      if (!order[0].includes("排队中")) throw new Error(`排队条应写「排队中：」，实际「${order[0]}」`);
      // Big enough to hit: the row and its buttons.
      const sizes = await rows.first().evaluate((el) => ({ row: el.getBoundingClientRect().height, btn: Math.min(...[...el.querySelectorAll("button")].map((b) => b.getBoundingClientRect().height)) }));
      if (sizes.row < 32 || sizes.btn < 24) throw new Error(`排队条太小，不好点：行 ${sizes.row}px，按钮 ${sizes.btn}px`);
      // Enter now adds to the running task: in its run, where you sent it,
      // not a second task.
      const addText = "补充：下载页的链接也顺带检查";
      await box.fill(addText);
      await box.press("Enter");
      const add = page.locator(".conv-detail .trace .trace-steer", { hasText: "下载页的链接" });
      await add.waitFor({ timeout: 20_000 });
      const oneBubble = await page.evaluate(({ addText }) => {
        const said = [...document.querySelectorAll(".conv-detail .conv-msg.is-me")].filter((el) => (el.textContent || "").includes(addText));
        return said.length === 1 && !!said[0].closest(".trace");
      }, { addText });
      if (!oneBubble) throw new Error("补充应接在那条任务的过程里，只有一处");
      await page.waitForFunction(() => {
        const d = document.querySelector(".conv-detail");
        return !!d && d.querySelectorAll(".trace.is-live, .trace.is-waiting, .trace-group.is-live").length === 1;
      }, null, { timeout: 10_000 }).catch(() => undefined);
      const live = await page.locator(".conv-detail .trace.is-live, .conv-detail .trace.is-waiting, .conv-detail .trace-group.is-live").count();
      if (live !== 1) throw new Error(`补充之后应只有这一轮在转，实际 ${live} 处`);
      await settle(page, 300);
      await shot(page, size, scheme, "conversation-supplement");
      // Edit takes a queued message back into the box (it is withdrawn first).
      await clickVisible(page, rows.nth(1).getByRole("button", { name: "编辑" }));
      await page.waitForFunction(() => document.querySelectorAll(".conv-detail .conv-queue-row").length === 1, null, { timeout: 10_000 });
      if ((await rows.count()) !== 1) throw new Error("编辑之后那一行应消失");
      const back = await box.inputValue();
      if (back !== dropText) throw new Error(`编辑应把内容放回输入框，实际「${back}」`);
      if (!(await page.locator(".conv-detail .conv-compose .att-chip").count())) throw new Error("编辑应把图片附件也放回输入框");
      // Put it back in the queue, then withdraw it for good.
      await box.press(NEXT_KEY);
      await rows.nth(1).waitFor({ timeout: 10_000 });
      await settle(page, 200);
      await shot(page, size, scheme, "conversation-queue");
      await clickVisible(page, rows.nth(1).getByRole("button", { name: "撤回" }));
      await page.waitForFunction(() => document.querySelectorAll(".conv-detail .conv-queue-row").length === 1, null, { timeout: 10_000 });
      if ((await rows.count()) !== 1) throw new Error("撤回之后排队条应只剩一条");
      // This round's answer ends it: the message queued behind goes out.
      await page.locator(".conv-msg.is-me", { hasText: nextText }).last().waitFor({ timeout: 30_000 });
      await page.waitForFunction(() => !document.querySelector(".conv-detail .conv-queue"), null, { timeout: 10_000 });
      await page.waitForTimeout(1500);
      if (await page.locator(".conv-msg.is-me", { hasText: dropText }).count()) throw new Error("撤回的消息不该发出去");
      // Never sent: not in the conversation as 已停止 either, even after a reload.
      await page.reload({ waitUntil: "domcontentloaded" });
      await page.locator(".app-shell").waitFor();
      await openMember(page, narrow, "聊天", "Review (Codex 云端)");
      await page.locator(".conv-detail .conv-msg.is-me", { hasText: nextText }).last().waitFor({ timeout: 20_000 });
      await page.waitForTimeout(800);
      if (await page.locator(".conv-detail .conv-msg.is-me", { hasText: dropText }).count()) throw new Error("没发出去的排队消息不该出现在对话里（已停止）");
      await settle(page, 300);
      await shot(page, size, scheme, "conversation-queue-sent");
      await clickVisible(page, page.locator(".conv-head button").first());
    });

    // A click on a queued row's Edit works the first time, even while the
    // message is still on its way to the hub (a slow workspace) and the
    // input box has the focus: it waits for the message, then takes it back
    // into the box. Withdraw the same. (A real mouse click: a greyed-out
    // button would swallow it, as it did before.)
    await step("单聊 · 排队一行点一次就编辑", async () => {
      await openMember(page, narrow, "聊天", "Review (Codex 云端)");
      await noRound(page);
      const box = page.locator(".conv-detail .conv-compose-input");
      const rows = page.locator(".conv-detail .conv-queue-row");
      const slowNext = async (ms) => {
        const r = await fetch(`http://${HOST}:${mockPort()}/app/mock/message-delay`, {
          method: "POST", headers: { "content-type": "application/json" }, body: JSON.stringify({ ms }),
        });
        if (!r.ok) throw new Error(`没能让下一条消息慢下来：HTTP ${r.status}`);
      };
      // This round is ended by the step (handFinished), also on the way out
      // of a failed try: the retry then finds the chat free.
      const task = "这条先跑着";
      let taskId = null;
      const finish = async () => {
        if (!taskId) return false;
        const r = await fetch(`http://${HOST}:${mockPort()}/app/mock/finish`, {
          method: "POST", headers: { "content-type": "application/json" }, body: JSON.stringify({ id: taskId }),
        }).catch(() => null);
        const ok = !!r?.ok;
        taskId = null;
        return ok;
      };
      try {
        await box.fill(task);
        await box.press("Enter");
        await page.locator(".conv-msg.is-me", { hasText: task }).last().waitFor({ timeout: 20_000 });
        taskId = await page.locator(".conv-detail .conv-msg.is-me[data-msg]", { hasText: task }).last().getAttribute("data-msg");
        await page.waitForFunction(() => /排到下一条/.test(document.querySelector(".conv-detail .conv-compose-input")?.getAttribute("placeholder") || ""), null, { timeout: 20_000 });
        // Edit: one click while the message is on its way, the box focused.
        const editText = "点一次就编辑";
        await slowNext(1500);
        await box.fill(editText);
        await box.press(NEXT_KEY);
        await rows.first().waitFor({ timeout: 10_000 });
        const onItsWay = await rows.first().getAttribute("data-queue-row");
        if (onItsWay !== "pending") throw new Error(`排队的那条应还在去工作区的路上（data-queue-row=pending），实际「${onItsWay}」`);
        if (!(await page.evaluate(() => document.activeElement?.classList.contains("conv-compose-input")))) throw new Error("点之前输入框应有焦点");
        const edit = rows.first().getByRole("button", { name: "编辑" });
        const editAt = await edit.boundingBox();
        if (!editAt) throw new Error("找不到排队行的「编辑」");
        await page.mouse.click(editAt.x + editAt.width / 2, editAt.y + editAt.height / 2);
        await page.waitForFunction((t) => {
          const input = document.querySelector(".conv-detail .conv-compose-input");
          return input?.value === t && document.querySelectorAll(".conv-detail .conv-queue-row").length === 0;
        }, editText, { timeout: 15_000 });
        if ((await box.inputValue()) !== editText) throw new Error(`点一次「编辑」应把内容放回输入框，实际「${await box.inputValue()}」`);
        if (!(await page.evaluate(() => document.activeElement?.classList.contains("conv-compose-input")))) throw new Error("编辑之后输入框应获得焦点");
        // Withdraw: one click, also while it is on its way.
        const dropText = "点一次就撤回";
        await slowNext(1500);
        await box.fill(dropText);
        await box.press(NEXT_KEY);
        await rows.first().waitFor({ timeout: 10_000 });
        const withdraw = rows.first().getByRole("button", { name: "撤回" });
        const withdrawAt = await withdraw.boundingBox();
        if (!withdrawAt) throw new Error("找不到排队行的「撤回」");
        await page.mouse.click(withdrawAt.x + withdrawAt.width / 2, withdrawAt.y + withdrawAt.height / 2);
        await page.waitForFunction(() => document.querySelectorAll(".conv-detail .conv-queue-row").length === 0, null, { timeout: 15_000 });
        await page.waitForTimeout(500);
        if (await page.locator(".conv-msg.is-me", { hasText: dropText }).count()) throw new Error("点一次「撤回」之后，排队的消息不该发出");
        await settle(page, 300);
        await shot(page, size, scheme, "conversation-queue-once");
        // No queue is left, so ending this round sends nothing.
        if (!(await finish())) throw new Error(`没能让「${task}」那一轮结束`);
        await clickVisible(page, page.locator(".conv-head button").first());
      } finally {
        await finish();
      }
    });

    // Two queued behind a round go out one after another, each after the
    // answer before it (not both at once, not in the middle); taking out
    // the first does not let the second go early. ↑ / ↓ from an empty box
    // go through what was sent.
    await step("单聊 · 排队依次发", async () => {
      await openMember(page, narrow, "聊天", "Review (Codex 云端)");
      await noRound(page);
      const box = page.locator(".conv-detail .conv-compose-input");
      const rows = page.locator(".conv-detail .conv-queue-row");
      const t = "先列一下要改的页面";
      await box.fill(t);
      await box.press("Enter");
      const first = page.locator(".conv-msg.is-me", { hasText: t }).last();
      await first.waitFor({ timeout: 20_000 });
      // (this task and the first one queued run until the step ends them
      // (POST /app/mock/finish): on a slow runner the mock's own six seconds
      // ran out before the third ⌘↩, which then sent instead of queuing)
      const finish = async (text) => {
        const id = await page.locator(".conv-detail .conv-msg.is-me[data-msg]", { hasText: text }).last().getAttribute("data-msg");
        const r = await fetch(`http://${HOST}:${mockPort()}/app/mock/finish`, { method: "POST", headers: { "content-type": "application/json" }, body: JSON.stringify({ id }) });
        if (!r.ok) throw new Error(`没能让「${text}」那一轮结束：HTTP ${r.status}`);
      };
      // ⌘↩ queues only while that one is at work (the box then offers to
      // queue the next one); before the agent takes it up, it would just
      // send. Wait for that, not for a fixed time.
      await page.waitForFunction(() => /排到下一条/.test(document.querySelector(".conv-detail .conv-compose-input")?.getAttribute("placeholder") || ""), null, { timeout: 20_000 });
      const gone = "这条先撤掉";
      const a = "第一条排队：改首页标题";
      const b = "第二条排队：改下载页按钮";
      for (const text of [gone, a, b]) {
        await box.fill(text);
        await box.press(NEXT_KEY);
        await page.waitForFunction((n) => document.querySelectorAll(".conv-detail .conv-queue-row").length === n, [gone, a, b].indexOf(text) + 1, { timeout: 10_000 });
      }
      await clickVisible(page, rows.first().getByRole("button", { name: "撤回" }));
      await page.waitForFunction(() => document.querySelectorAll(".conv-detail .conv-queue-row").length === 2, null, { timeout: 10_000 });
      await page.waitForTimeout(1500);
      if (await page.locator(".conv-msg.is-me", { hasText: a }).count()) throw new Error("撤回第一条后，后面的不该提前发出");
      // The round ends: only the first goes; the second still waits.
      await finish(t);
      await page.locator(".conv-msg.is-me", { hasText: a }).last().waitFor({ timeout: 30_000 });
      await page.waitForFunction(() => document.querySelectorAll(".conv-detail .conv-queue-row").length === 1, null, { timeout: 10_000 }).catch(() => undefined);
      if (await page.locator(".conv-msg.is-me", { hasText: b }).count()) throw new Error("排的第二条应等第一条做完再发，不能同时发出");
      if ((await rows.count()) !== 1) throw new Error(`第一条发出后应还剩一条在排队，实际 ${await rows.count()} 条`);
      await page.locator(".conv-detail .conv-msg.is-me[data-msg]", { hasText: a }).last().waitFor({ timeout: 10_000 });
      await finish(a);
      await page.locator(".conv-msg.is-me", { hasText: b }).last().waitFor({ timeout: 30_000 });
      const placed = await page.evaluate(({ t, a, b }) => {
        const els = [...document.querySelectorAll(".conv-detail .conv-msg")];
        const at = (text) => els.findIndex((e) => e.classList.contains("is-me") && (e.textContent || "").includes(text));
        const answerAfter = (i) => els.findIndex((e, k) => k > i && e.classList.contains("is-agent"));
        const it = at(t), ia = at(a), ib = at(b);
        return { ok: ia > answerAfter(it) && answerAfter(it) > it && ib > answerAfter(ia) && answerAfter(ia) > ia, it, ia, ib };
      }, { t, a, b });
      if (!placed.ok) throw new Error(`排队的消息应接在前一条的回复后面：${JSON.stringify(placed)}`);
      await page.waitForFunction(() => !document.querySelector(".conv-detail .trace.is-live, .conv-detail .trace.is-waiting"), null, { timeout: 30_000 });
      // ↑ / ↓: newest first, back down to the empty box.
      await box.fill("");
      await box.press("ArrowUp");
      if ((await box.inputValue()) !== b) throw new Error(`↑ 应拿出最后发的一条，实际「${await box.inputValue()}」`);
      await box.press("ArrowUp");
      if ((await box.inputValue()) !== a) throw new Error(`再 ↑ 应是前一条，实际「${await box.inputValue()}」`);
      await box.press("ArrowDown");
      await box.press("ArrowDown");
      if ((await box.inputValue()) !== "") throw new Error(`↓ 到底应回到空的输入框，实际「${await box.inputValue()}」`);
      await box.fill("正在写的字");
      await box.press("ArrowUp");
      if ((await box.inputValue()) !== "正在写的字") throw new Error("有字时 ↑ 不该换掉正在写的内容");
      await box.fill("");
      await clickVisible(page, page.locator(".conv-head button").first());
    });

    // Without a project, the group has a box that says whom a task goes to.
    await step("聊天 · 派活", async () => {
      const to = compactText(await page.locator(".sp-to-name").innerText());
      if (!to) throw new Error("输入框应写明发给谁");
      const body = `smoke ${size.width} ${scheme}：把首页的标题改短一点。`;
      const input = page.locator(".sp-compose-input");
      // The box grows with several lines instead of scrolling one.
      const oneLine = await input.evaluate((el) => el.getBoundingClientRect().height);
      await input.fill("第一行\n第二行\n第三行\n第四行");
      const grown = await input.evaluate((el) => ({ h: el.getBoundingClientRect().height, scrolls: el.scrollHeight > el.clientHeight + 1 }));
      if (grown.h < oneLine * 2.5 || grown.scrolls) throw new Error(`输入框应随内容变高而不出现滚动条：一行 ${oneLine}px，四行 ${grown.h}px，滚动 ${grown.scrolls}`);
      await settle(page, 200);
      await shot(page, size, scheme, "compose-lines");
      await input.fill(body);
      await input.press("Enter");
      const card = page.locator(".sp-card", { hasText: body });
      await card.waitFor({ timeout: 20_000 });
      const who = compactText(await card.locator(".sp-card-who").innerText());
      if (!who.startsWith("你")) throw new Error(`派出去的任务应写明是你发的，实际是「${who}」`);
    });

    await step("单聊 · 只回一句话", async () => {
      await openMember(page, narrow, "聊天", "legacy-codex");
      const head = page.locator(".conv-detail .conv-head h2");
      const headText = compactText(await head.innerText());
      if (!/legacy-codex/.test(headText)) throw new Error(`点成员 legacy-codex 进入的不是它的对话：「${headText}」`);

      const body = "你好，收到请回复 收到";
      // This chat holds the stuck demo task, so Enter would add to that one
      // instead of sending: the task arrives from "another device" here.
      await sendFromElsewhere("hub_studio", "legacy-codex", body);
      await page.locator(".conv-msg", { hasText: body }).last().waitFor({ timeout: 20_000 });
      // The header speaks for the whole conversation (it can say 可能卡住 for
      // an older task here), so wait for this task's own answer instead (the
      // mock replies 6 s after it), then for its final trace to be read.
      await page.waitForFunction((text) => {
        const msgs = [...document.querySelectorAll(".conv-detail .conv-msg")];
        const i = msgs.map((el) => (el.textContent || "").includes(text)).lastIndexOf(true);
        return i >= 0 && msgs.slice(i + 1).some((el) => el.classList.contains("is-agent"));
      }, body, { timeout: 30_000 });
      // Its run line goes once its answer is in.
      await page.waitForFunction((text) => {
        const d = document.querySelector(".conv-detail");
        const sent = [...(d?.querySelectorAll(".conv-msg") || [])].filter((el) => (el.textContent || "").includes(text)).pop();
        return !!sent && ![...d.querySelectorAll(".trace.is-live")].some((t) => sent.compareDocumentPosition(t) & Node.DOCUMENT_POSITION_FOLLOWING);
      }, body, { timeout: 15_000 }).catch(() => undefined);
      await page.waitForTimeout(800);
      const traces = await page.evaluate((text) => {
        const detail = document.querySelector(".conv-detail");
        const sent = [...(detail?.querySelectorAll(".conv-msg") || [])].filter((el) => (el.textContent || "").includes(text)).pop();
        if (!sent) return -1;
        // (what it reported along the way may be there, as text: no steps)
        return [...detail.querySelectorAll(".trace-group, .trace-head:not(.trace-wait)")].filter((t) => sent.compareDocumentPosition(t) & Node.DOCUMENT_POSITION_FOLLOWING).length;
      }, body);
      if (traces !== 0) throw new Error(`只回一句话的任务不应出现过程（步骤）块，实际有 ${traces} 个`);
      await settle(page, 300);
      await shot(page, size, scheme, "conversation-text-only");
    });

    await step("单聊 · 有工具调用", async () => {
      const body = "整理一下这次发布的主要变化，列成要点。";
      // As above: the stuck demo task keeps the box in "add" mode here.
      await sendFromElsewhere("hub_studio", "legacy-codex", body);
      await page.locator(".conv-msg", { hasText: body }).last().waitFor({ timeout: 20_000 });
      // As above: the mock finishes this task 6 s after it is sent.
      await page.waitForTimeout(7_500);
      await page.waitForFunction(
        () => {
          const detail = document.querySelector(".conv-detail");
          return !!detail && detail.querySelectorAll(".trace").length > 0
            && detail.querySelectorAll(".trace-spin").length === 0;
        },
        null,
        { timeout: 10_000 },
      );
      const traces = await page.locator(".conv-detail .trace").count();
      if (traces === 0) throw new Error("有工具调用的任务完成后应有过程块，实际没有 .trace");
      await settle(page, 300);
      await shot(page, size, scheme, "conversation-tool-trace");
    });

    // A long thing said between steps is held short: fading out, with
    // 展开全文 under it, never cut through a line with nothing to say so.
    await step("单聊 · 过程里的长段话", async () => {
      const body = "长段汇总：各个循环现在怎么样";
      await openMember(page, narrow, "聊天", "legacy-codex");
      await sendFromElsewhere("hub_studio", "legacy-codex", body);
      await page.locator(".conv-msg", { hasText: body }).last().waitFor({ timeout: 20_000 });
      await page.waitForTimeout(7_500);
      const fold = page.locator(".conv-detail .trace-fold").last();
      if ((await fold.getAttribute("aria-expanded")) !== "true") await fold.click();
      const said = page.locator(".conv-detail .trace-say", { hasText: "先说结论" }).last();
      await said.waitFor({ timeout: 10_000 });
      if (!(await said.evaluate((el) => el.classList.contains("is-clamped")))) throw new Error("长段话在过程里应先收起");
      const mask = await said.evaluate((el) => getComputedStyle(el).maskImage || getComputedStyle(el).webkitMaskImage || "");
      if (!/gradient/.test(mask)) throw new Error("收起的长段话底部应渐隐，而不是一刀切");
      const more = said.locator("xpath=following-sibling::*[1]");
      if (!(await more.evaluate((el) => el.classList.contains("trace-say-more")))) throw new Error("收起的长段话下面应有「展开全文」");
      await said.scrollIntoViewIfNeeded();
      await settle(page, 300);
      await shot(page, size, scheme, "conversation-long-said");
      await clickVisible(page, more);
      await page.waitForFunction(() => {
        const el = [...document.querySelectorAll(".conv-detail .trace-say")].filter((x) => x.textContent?.includes("先说结论")).pop();
        return !!el && !el.classList.contains("is-clamped") && el.scrollHeight <= el.clientHeight + 2 && el.textContent.includes("最后一行");
      }, null, { timeout: 5_000 });
      if (await page.locator(".conv-detail .trace-say-more").count()) throw new Error("展开以后「展开全文」应收起来");
    });

    // 盯着 (myco watch): what an agent waits for in the background is at the
    // top of its chat, the clock moving, with 延长 and 停止; how earlier
    // ones ended is a grey line each; members show 盯着 N.
    await step("单聊 · 盯着", async () => {
      // The mock's watches are timed from their first read; start them again
      // so 已12分钟 holds however long the steps before took.
      const reset = await fetch(`http://${HOST}:${mockPort()}/app/mock/watches-reset`, { method: "POST" });
      if (!reset.ok) throw new Error(`重置盯着失败：HTTP ${reset.status}`);
      await openMember(page, narrow, "聊天", "legacy-codex");
      const bar = page.locator(".conv-detail [data-testid=watch-bar]");
      await bar.waitFor({ timeout: 10_000 });
      const first = (await bar.locator(".watch-line").innerText()).replace(/\s+/g, "");
      if (!/正在盯：mac2的回复/.test(first) || !/已12分钟/.test(first) || !/剩1[78]分钟/.test(first) || !/秒前看过/.test(first)) throw new Error(`盯着的那条不对：「${first}」`);
      await page.waitForTimeout(2200);
      if ((await bar.locator(".watch-line").innerText()).replace(/\s+/g, "") === first) throw new Error("「多久前看过」应每秒在走");
      // Narrow, with a long name: two rows at most. Icon, name (cut) and
      // chevron share the first; the clock sits under the name.
      const rows = await bar.evaluate((el) => {
        el.style.width = "420px";
        const what = el.querySelector(".watch-line .watch-what");
        const before = what.textContent;
        what.textContent = "正在盯：chickendemacbook-pro-2-linker-windows: 主人已在 Windows 上打开了链接，等它回复下一步";
        const mid = (q) => { const r = el.querySelector(q).getBoundingClientRect(); return r.top + r.height / 2; };
        const out = { eye: mid(".watch-line .watch-toggle > svg"), what: mid(".watch-line .watch-what"), chev: mid(".watch-line .watch-chev"), time: mid(".watch-line .watch-time"),
          cut: what.scrollWidth > what.clientWidth, h: el.querySelector(".watch-toggle").getBoundingClientRect().height };
        return { out, restore: before };
      });
      await settle(page, 100); await shot(page, size, scheme, "chat-watching-narrow");
      await bar.evaluate((el, before) => { el.style.width = ""; el.querySelector(".watch-line .watch-what").textContent = before; }, rows.restore);
      const o = rows.out;
      if (Math.abs(o.eye - o.what) > 3 || Math.abs(o.chev - o.what) > 3) throw new Error(`窄的盯着条：眼睛、名字和箭头应在同一行 ${JSON.stringify(o)}`);
      if (!(o.time > o.what + 8) || !o.cut || o.h > 52) throw new Error(`窄的盯着条：时间应在名字下面、名字截断、最多两行 ${JSON.stringify(o)}`);
      // Its last check and times, opened.
      await bar.locator(".watch-toggle").click();
      await bar.locator(".watch-result", { hasText: "mac2 的任务仍在处理中" }).waitFor({ timeout: 5_000 });
      if (!/开始.*截止/.test(await bar.locator(".watch-times").innerText())) throw new Error("展开后应有开始和截止时间");
      await settle(page, 300);
      await shot(page, size, scheme, "chat-watching");
      // Longer: from now, an hour.
      await bar.getByRole("button", { name: "延长" }).click();
      await page.locator(".conv-menu").getByRole("menuitem", { name: "1 小时" }).click();
      await page.waitForFunction(() => /剩(1小时|59分钟)/.test((document.querySelector(".conv-detail [data-testid=watch-bar] .watch-line")?.textContent || "").replace(/\s+/g, "")), null, { timeout: 5_000 });
      // How the ones before ended: met, the time up, stopped.
      for (const t of ["盯到了：Release 的发布说明", "没等到：CI 跑完", "你停止了盯：Review 的审查意见"]) {
        if (!(await page.locator(".conv-detail .watch-ended", { hasText: t }).count())) throw new Error(`会话里应有一行「${t}」`);
      }
      // Stopped, after asking: the bar goes, a grey line stays.
      await bar.getByRole("button", { name: "停止" }).click();
      const ask = page.locator(".app-confirm");
      await ask.waitFor({ timeout: 5_000 });
      await ask.getByRole("button", { name: "停止", exact: true }).click();
      await bar.waitFor({ state: "detached", timeout: 5_000 });
      await page.locator(".conv-detail .watch-ended", { hasText: "你停止了盯：mac2 的回复" }).waitFor({ timeout: 5_000 });
      // Members: 盯着 2 beside Myco (Grok); its chat says 正在盯 2 件事.
      const grok = page.locator(".sp-side .sp-member", { hasText: "Myco (Grok)" }).first();
      if (!narrow) {
        await grok.locator(".sp-watch-tag", { hasText: "盯着 2" }).waitFor({ timeout: 10_000 });
      }
      await openMember(page, narrow, "聊天", "Myco (Grok)");
      const two = page.locator(".conv-detail [data-testid=watch-bar]");
      await two.locator(".watch-what", { hasText: "正在盯 2 件事" }).waitFor({ timeout: 10_000 });
      await two.locator(".watch-toggle").click();
      await two.locator(".watch-item", { hasText: "构建流水线跑完" }).waitFor({ timeout: 5_000 });
      await two.locator(".watch-item", { hasText: "构建流水线跑完" }).locator(".watch-result code", { hasText: "build: pending" }).waitFor({ timeout: 5_000 });
      if ((await two.locator(".watch-item").count()) !== 2) throw new Error("展开后应列出两件");
      await settle(page, 300);
      await shot(page, size, scheme, "chat-watching-two");
    });

    await step("定时唤醒 · 命令条件", async () => {
      await openMember(page, narrow, "聊天", "legacy-codex");
      await page.locator(".conv-head").getByRole("button", { name: "更多" }).click();
      await page.getByRole("menuitem", { name: "定时唤醒", exact: true }).click();
      const dlg = page.locator(".wake-dialog"); await dlg.waitFor();
      // The chosen delay keeps its colour under the pointer.
      await dlg.getByRole("button", { name: "一会儿后", exact: true }).click();
      const chosen = dlg.locator(".au-chip.is-on").first();
      await chosen.waitFor();
      const bgOf = () => chosen.evaluate((el) => getComputedStyle(el).backgroundColor);
      await page.mouse.move(0, 0);
      const calm = await bgOf();
      await chosen.hover(); await page.waitForTimeout(250);
      if ((await bgOf()) !== calm) throw new Error(`选中的时间悬停时不该变回未选中的颜色：${calm} → ${await bgOf()}`);
      await dlg.getByLabel("名称", { exact: true }).fill("Build condition");
      await dlg.locator("textarea").fill("Review the build when it fails.");
      await dlg.getByRole("button", { name: "条件", exact: true }).click();
      await dlg.getByText("条件满足时把下面的内容发给它；它正忙时先排队，忙完就处理。", { exact: true }).waitFor();
      // While it is busy: queue unless chosen otherwise (steer, or put off).
      if (await dlg.getByTestId("wake-busy-queue").getAttribute("aria-checked") !== "true") throw Error("A new wake must queue while busy by default");
      await dlg.getByRole("button", { name: "重复", exact: true }).click();
      await dlg.getByText("到时间把下面的内容发给它；它正忙时先排队，忙完就处理。", { exact: true }).waitFor();
      await dlg.getByRole("button", { name: "条件", exact: true }).click();
      await dlg.getByLabel("检查命令", { exact: true }).fill("printf pending");
      await dlg.getByLabel("检查间隔", { exact: true }).fill("5");
      await dlg.getByLabel("匹配输出（可选）", { exact: true }).fill("^failure$");
      await dlg.getByLabel("冷却时间", { exact: true }).fill("30");
      // Interval and cooldown share a row; the command is monospace; the option is a styled checkbox line.
      const boxOf = (label) => dlg.getByLabel(label, { exact: true }).boundingBox();
      const [every, cool] = [await boxOf("检查间隔"), await boxOf("冷却时间")];
      if (Math.abs(every.y - cool.y) > 1 || cool.x <= every.x + every.width) throw Error(`检查间隔和冷却时间应并排一行：${JSON.stringify({ every, cool })}`);
      if (!(await dlg.getByLabel("检查命令", { exact: true }).evaluate((el) => getComputedStyle(el).fontFamily)).includes("monospace")) throw Error("检查命令应是等宽字体");
      await dlg.locator(".app-check-line", { hasText: "每次符合都唤醒" }).waitFor();
      await shot(page, size, scheme, "wake-condition-dialog");
      await dlg.getByRole("button", { name: "添加", exact: true }).click(); await dlg.waitFor({ state: "detached" });
      await page.getByTestId("wake-warning").waitFor();
      await page.getByTestId("wake-open").hover(); await page.getByRole("tooltip").waitFor(); await settle(page, 300);
      await shot(page, size, scheme, "wake-condition-header");
      await page.getByTestId("wake-open").click();
      const bar = page.locator(".wake-manager .wake-row", { hasText: "Build condition" });
      await bar.getByText("等待 runner", { exact: true }).waitFor();
      await bar.getByText("printf pending", { exact: true }).waitFor();
      await bar.locator("small").filter({ hasText: "每 5 分钟检查条件" }).waitFor();
      if ((await bar.innerText()).includes("300s")) throw Error("condition interval still uses raw seconds");
      const hourly = await page.request.post(`${r.base}/app/hubs/hub_studio/wakes?agent=legacy-codex`, { data: { name: "Hourly condition", note: "Hourly check", cmd: "printf ready", every_sec: 3600 } });
      if (!hourly.ok()) throw Error(`hourly wake fixture: ${hourly.status()}`);
      const hourlyID = (await hourly.json()).wake.id;
      const english = await browser.newContext({ viewport: size, colorScheme: scheme, locale: "en-US" });
      try {
        await page.locator('.wake-manager .wake-row', { hasText: "Hourly condition" }).getByText("每 1 小时检查条件", { exact: true }).waitFor();
        await english.addInitScript(() => { localStorage.setItem("myco-lang", "en"); });
        const ep = await english.newPage(); watchPage(ep, size, scheme);
        await ep.goto(`${r.base}/?lang=en`); await ep.locator(".app-shell").waitFor();
        await openMember(ep, narrow, "聊天", "legacy-codex");
        await ep.getByTestId("wake-open").click();
        await ep.locator('.wake-manager .wake-row', { hasText: "Build condition" }).getByText("Check condition every 5 min", { exact: true }).waitFor();
        await ep.locator('.wake-manager .wake-row', { hasText: "Hourly condition" }).getByText("Check condition every 1 hr", { exact: true }).waitFor();
        await ep.locator(".wake-manager").getByRole("button", { name: "Add", exact: true }).click();
        const ed = ep.locator(".wake-dialog");
        await ed.getByRole("button", { name: "Condition", exact: true }).click();
        await ed.getByText("When the condition is met, send it the prompt below; if it is busy, it waits in line and is taken up once it is free.", { exact: true }).waitFor();
      } finally { await english.close(); await page.request.delete(`${r.base}/app/hubs/hub_studio/wakes/${hourlyID}`); }
      await bar.getByRole("button", { name: "运行", exact: true }).click();
      await bar.locator(".wake-condition").filter({ hasText: "pending" }).waitFor();
      await page.waitForFunction(() => document.querySelector('.wake-manager .wake-condition')?.textContent?.includes('上次检查'));
      await shot(page, size, scheme, "wake-condition-bar");
      // Editing a condition wake: its condition is shown, locked; the name changes.
      await bar.getByRole("button", { name: "唤醒操作" }).click();
      await page.getByRole("menuitem", { name: "编辑", exact: true }).click();
      const ced = page.locator(".wake-dialog", { hasText: "编辑定时唤醒" }); await ced.waitFor();
      await ced.getByTestId("wake-condition-locked").waitFor();
      if (!(await ced.getByLabel("检查命令", { exact: true }).isDisabled())) throw Error("a condition wake's command must be locked when editing");
      if (!(await ced.getByRole("button", { name: "重复", exact: true }).isDisabled())) throw Error("a condition wake cannot become a timed one in place");
      await ced.getByLabel("名称", { exact: true }).fill("Build condition (CI)");
      await ced.getByTestId("wake-submit").click(); await ced.waitFor({ state: "detached" });
      await bar.locator("b", { hasText: "Build condition (CI)" }).waitFor();
      await bar.getByRole("button", { name: "唤醒操作" }).click();
      const pause = page.getByRole("menuitem", { name: "暂停", exact: true });
      await page.waitForFunction(() => document.activeElement?.getAttribute('role') === 'menuitem');
      await page.keyboard.press('ArrowDown'); await page.keyboard.press('ArrowUp');
      if (!(await pause.evaluate(el => el === document.activeElement))) throw Error('Wake menu keyboard focus escaped the dialog');
      await page.keyboard.press('Enter');
      await bar.getByText("已暂停", { exact: true }).waitFor();
      await bar.getByRole("button", { name: "唤醒操作" }).click();
      await page.getByRole("menuitem", { name: "移除", exact: true }).click();
      await page.locator(".app-confirm").getByRole("button", { name: "移除", exact: true }).click();
      await bar.waitFor({ state: "detached" });
      await page.locator(".wake-manager").getByRole("button", { name: "关闭", exact: true }).click();
    });

    await step("单聊 · 定时唤醒", async () => {
      await openMember(page, narrow, "聊天", "legacy-codex");
      await page.locator(".conv-head").getByRole("button", { name: "更多" }).click();
      await page.locator(".conv-menu").getByRole("menuitem", { name: "定时唤醒", exact: true }).click();
      const dlg = page.locator(".wake-dialog");
      await dlg.waitFor();
      const add = dlg.getByRole("button", { name: "添加", exact: true });
      if (await add.isEnabled()) throw new Error("空便条不能添加唤醒");
      await dlg.getByLabel("名称", { exact: true }).fill("Review follow-up");
      // The prompt is Markdown: Enter on a list line starts the next item; Preview shows it.
      const note = dlg.getByTestId("wake-note").locator("textarea");
      await note.click(); await page.keyboard.type("## Review"); await page.keyboard.press("Shift+Enter");
      await page.keyboard.type("- [ ] tests pass"); await page.keyboard.press("Enter"); await page.keyboard.type("summarize next step");
      const typed = await note.inputValue();
      if (typed !== "## Review\n- [ ] tests pass\n- [ ] summarize next step") throw Error(`List did not continue: ${JSON.stringify(typed)}`);
      await dlg.getByRole("tab", { name: "预览", exact: true }).click();
      const preview = dlg.getByTestId("wake-note-preview");
      await preview.locator("h2", { hasText: "Review" }).waitFor();
      if (await preview.locator("li").count() !== 2) throw Error("Markdown preview should show two to-dos");
      await settle(page, 200); await shot(page, size, scheme, "chat-wake-dialog-preview");
      await dlg.getByRole("tab", { name: "编辑", exact: true }).click();
      await dlg.getByRole("button", { name: "重复", exact: true }).click();
      await dlg.getByRole("radiogroup", { name: "多久一次", exact: true }).getByRole("radio", { name: "工作日", exact: true }).click();
      await dlg.getByRole("combobox", { name: "几点", exact: true }).selectOption("9");
      await dlg.getByRole("combobox", { name: "几分", exact: true }).selectOption("0");
      await dlg.locator(".au-summary", { hasText: "工作日 09:00" }).waitFor();
      if (await dlg.locator('input[aria-label=cron]').count() || await dlg.getByLabel("时区", { exact: true }).count()) throw Error("Wake presets must not expose cron or time-zone text fields");
      await settle(page, 200);
      await shot(page, size, scheme, "chat-wake-dialog");
      await add.click(); await dlg.waitFor({ state: "detached" });
      await page.getByTestId("wake-open").click();
      const bar = page.locator(".wake-manager [data-testid=wake-bar]");
      await bar.getByText("Review follow-up", { exact: true }).waitFor();
      await bar.getByText(/工作日 09:00/).waitFor();
      const wakeId = await bar.locator("[data-wake]").getAttribute("data-wake");
      await page.request.post(`${r.base}/app/mock/wake-deferral`, { data: { id: wakeId, count: 0, reason: "", created_by: "studio-coordinator", project: "website" } });
      await bar.getByText("由 studio-coordinator 设置", { exact: true }).waitFor();
      await bar.getByRole("button", { name: "运行", exact: true }).click();
      await bar.getByText(/已唤醒/).waitFor();
      await shot(page, size, scheme, "chat-wake-bar");
      // Its run history: the run by hand (delivered, with its task) over the deferred one.
      await bar.getByTestId("wake-history-open").click();
      const runs = page.locator(".wake-runs-dialog"); await runs.waitFor();
      await runs.getByTestId("wake-run").nth(1).waitFor();
      const first = runs.getByTestId("wake-run").first();
      await first.getByText("已唤醒", { exact: true }).waitFor(); await first.getByText("手动", { exact: true }).waitFor();
      await runs.getByTestId("wake-run").nth(1).getByText("到点", { exact: true }).waitFor();
      await settle(page, 200); await shot(page, size, scheme, "chat-wake-runs");
      // Edit from the history: the form starts as the wake is; save a new time.
      await runs.getByRole("button", { name: "编辑", exact: true }).click(); await runs.waitFor({ state: "detached" });
      const ed = page.locator(".wake-dialog", { hasText: "编辑定时唤醒" }); await ed.waitFor();
      if (await ed.getByLabel("名称", { exact: true }).inputValue() !== "Review follow-up") throw Error("edit should start with the wake's name");
      await ed.locator(".au-summary", { hasText: "工作日 09:00" }).waitFor();
      await ed.getByRole("combobox", { name: "几点", exact: true }).selectOption("10");
      await ed.getByLabel("名称", { exact: true }).fill("Review follow-up, later");
      await settle(page, 200); await shot(page, size, scheme, "chat-wake-edit");
      await ed.getByTestId("wake-submit").click(); await ed.waitFor({ state: "detached" });
      await bar.getByText("Review follow-up, later", { exact: true }).waitFor();
      await bar.getByText(/工作日 10:00/).waitFor();
      // A delivered run opens its task in the chat.
      await bar.getByTestId("wake-history-open").click(); await runs.waitFor();
      await runs.getByTestId("wake-run").first().getByRole("button", { name: "看任务", exact: true }).click();
      await page.locator(".wake-manager").waitFor({ state: "detached" });
      await page.locator("[data-msg].is-flash").waitFor({ timeout: 5000 });
      await page.getByTestId("wake-open").click();
      await bar.getByRole("button", { name: "唤醒操作" }).click();
      const pause = page.getByRole("menuitem", { name: "暂停", exact: true });
      await page.waitForFunction(() => document.activeElement?.getAttribute('role') === 'menuitem');
      await page.keyboard.press('ArrowDown'); await page.keyboard.press('ArrowUp');
      if (!(await pause.evaluate(el => el === document.activeElement))) throw Error('Wake menu keyboard focus escaped the dialog');
      await page.keyboard.press('Enter');
      await bar.getByText("已暂停", { exact: true }).waitFor();
      await bar.getByRole("button", { name: "唤醒操作" }).click();
      await page.getByRole("menuitem", { name: "继续", exact: true }).click();
      await bar.getByText(/下次/).waitFor();
      await bar.getByRole("button", { name: "唤醒操作" }).click();
      await page.getByRole("menuitem", { name: "移除", exact: true }).click();
      await page.locator(".app-confirm").getByRole("button", { name: "移除", exact: true }).click();
      await bar.waitFor({ state: "detached" });
      await page.locator(".wake-manager").getByRole("button", { name: "关闭", exact: true }).click();
      await page.getByTestId("wake-open").waitFor({ state: "detached" });
    });

    await step("定时唤醒 · 人话排程", async () => {
      const fixture = await page.request.post(`${r.base}/app/mock/wakes-weekdays`);
      if (!fixture.ok()) throw Error(`weekday wake fixture: ${fixture.status()}`);
      const ids = [(await fixture.json()).wake.id];
      const openAdd = async () => {
        await page.getByTestId("wake-open").click();
        await page.locator(".wake-manager").getByRole("button", { name: "添加", exact: true }).click();
        const dlg = page.locator(".wake-dialog"); await dlg.waitFor(); return dlg;
      };
      const save = async dlg => {
        const response = page.waitForResponse(r => new URL(r.url()).pathname === "/app/hubs/hub_studio/wakes" && r.request().method() === "POST");
        await dlg.getByRole("button", { name: "添加", exact: true }).click();
        const r = await response, body = r.request().postDataJSON();
        if (!r.ok()) throw Error(`wake create: ${r.status()}`);
        ids.push((await r.json()).wake.id); await dlg.waitFor({ state: "detached" }); return body;
      };
      try {
        await openMember(page, narrow, "聊天", "legacy-codex");
        const entry = page.getByTestId("wake-open");
        await page.waitForFunction(() => document.querySelector('[data-testid=wake-open]')?.getAttribute('aria-label')?.includes('工作日 09:00'));
        if ((await entry.getAttribute("aria-label")).includes("0 9 * * 1-5")) throw Error("Wake tooltip still exposes preset cron");
        // One hover card: a title attribute would add the system's tooltip beside it.
        if (await entry.getAttribute("title") !== null) throw Error("Wake button shows two tooltips");
        await entry.click();
        const row = page.locator('.wake-manager .wake-row', { hasText: "工作日回顾" });
        await row.getByText(/工作日 09:00/).waitFor();
        await settle(page, 250); await shot(page, size, scheme, "wake-schedule-list");
        await page.locator('.wake-manager').getByRole('button', { name: '添加', exact: true }).click();
        let dlg = page.locator('.wake-dialog');
        await dlg.getByLabel('名称', { exact: true }).fill('早间跟进');
        await dlg.locator('textarea').fill('检查昨晚的构建，整理需要关注的事项。');
        await dlg.getByRole('button', { name: '重复', exact: true }).click();
        const schedule = dlg.getByRole('radiogroup', { name: '多久一次', exact: true });
        if (await schedule.getByRole('radio').count() !== 4 || await dlg.locator('input[aria-label=cron]').count()) throw Error('Wakes must offer presets without custom cron');
        await schedule.getByRole('radio', { name: '每天', exact: true }).click();
        await dlg.getByRole('combobox', { name: '几点', exact: true }).selectOption('8');
        await dlg.getByRole('combobox', { name: '几分', exact: true }).selectOption('30');
        await dlg.locator('.au-summary', { hasText: '每天 08:30' }).waitFor();
        await schedule.getByRole('radio', { name: '每周', exact: true }).click();
        await dlg.getByRole('radiogroup', { name: '星期几' }).getByRole('radio').nth(2).click();
        await dlg.locator('.au-summary', { hasText: /每.*08:30/ }).waitFor();
        await schedule.getByRole('radio', { name: '每隔几小时', exact: true }).click();
        const hours = dlg.getByRole('radiogroup', { name: '隔几小时' });
        if ((await hours.getByRole('radio').allTextContents()).join(',') !== '1 小时,2 小时,3 小时,4 小时,6 小时,8 小时,12 小时') throw Error('Hourly choices must respect the wake interval limit');
        await hours.getByRole('radio', { name: '12 小时', exact: true }).click();
        await dlg.locator('.au-summary', { hasText: '每 12 小时' }).waitFor();
        await schedule.getByRole('radio', { name: '工作日', exact: true }).click();
        await dlg.getByRole('combobox', { name: '几点', exact: true }).selectOption('9');
        await dlg.getByRole('combobox', { name: '几分', exact: true }).selectOption('0');
        await dlg.locator('.au-summary', { hasText: '工作日 09:00' }).waitFor();
        await dlg.locator('.au-summary', { hasText: /时间.*下次/ }).waitFor();
        if (await dlg.getByLabel('时区', { exact: true }).count()) throw Error('Time zone is a summary, not a text field');
        await settle(page, 250); await shot(page, size, scheme, 'wake-schedule-recurring');
        const recurring = await save(dlg);
        const zone = await page.evaluate(() => Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC');
        if (recurring.cron !== '0 9 * * 1-5' || recurring.tz !== zone) throw Error(`Wrong weekday payload: ${JSON.stringify(recurring)}`);

        dlg = await openAdd();
        await dlg.getByLabel('名称', { exact: true }).fill('复查进度'); await dlg.locator('textarea').fill('看看上一件事的进度，整理下一步。');
        await dlg.getByRole('button', { name: '一会儿后', exact: true }).click();
        const chips = dlg.getByRole('radiogroup', { name: '多久后唤醒' });
        for (const name of ['15 分钟', '30 分钟', '1 小时', '2 小时', '4 小时', '明天这个时候']) {
          const chip = chips.getByRole('radio', { name, exact: true }); await chip.click();
          if (await chip.getAttribute('aria-checked') !== 'true' || await dlg.getByLabel('多少分钟后', { exact: true }).count()) throw Error(`Delay preset needs no number field: ${name}`);
        }
        await chips.getByRole('radio', { name: '30 分钟', exact: true }).click();
        await settle(page, 250); await shot(page, size, scheme, 'wake-schedule-delay');
        await dlg.getByRole('button', { name: '指定时间', exact: true }).click();
        const defaultTime = await dlg.locator('input[type=datetime-local]').evaluate(el => { const d = new Date(el.value); return { valid: Number.isFinite(d.getTime()), minutes: d.getMinutes(), ahead: d.getTime() - Date.now() }; });
        if (!defaultTime.valid || defaultTime.minutes % 5 || defaultTime.ahead < 55 * 60_000 || defaultTime.ahead > 70 * 60_000) throw Error(`Needs a useful local time default: ${JSON.stringify(defaultTime)}`);
        await dlg.getByRole('button', { name: '一会儿后', exact: true }).click();
        await chips.getByRole('radio', { name: '自定义', exact: true }).click();
        await dlg.getByLabel('多少分钟后', { exact: true }).fill('37');
        if ((await save(dlg)).in_sec !== 37 * 60) throw Error('Custom delay must reach the Hub in seconds');

        dlg = await openAdd();
        await dlg.locator('textarea').fill('明天再检查一次。');
        await dlg.getByRole('button', { name: '一会儿后', exact: true }).click();
        await dlg.getByRole('radio', { name: '明天这个时候', exact: true }).click();
        const tomorrow = await save(dlg);
        if (tomorrow.in_sec < 23 * 3600 || tomorrow.in_sec > 25 * 3600) throw Error('Tomorrow must use the local calendar day');
        const legacy = await page.request.post(`${r.base}/app/hubs/hub_studio/wakes?agent=legacy-codex`, { data: { name: 'Legacy custom schedule', note: 'Legacy schedule', cron: '0 9 * * 1,3,5', tz: 'Asia/Shanghai' } });
        ids.push((await legacy.json()).wake.id);
        await page.getByTestId('wake-open').click();
        await page.locator('.wake-manager .wake-row', { hasText: 'Legacy custom schedule' }).getByText(/cron 0 9 \* \* 1,3,5/).waitFor();
        await page.locator('.wake-manager').getByRole('button', { name: '关闭', exact: true }).click();
      } finally {
        await page.keyboard.press('Escape').catch(() => {});
        for (const id of ids) await page.request.delete(`${r.base}/app/hubs/hub_studio/wakes/${id}`);
      }
    });

    await step("定时唤醒 · 推迟原因", async () => {
      const resetFixture = async () => {
        const out = await page.request.post(`${r.base}/app/mock/wakes-weekdays`);
        if (!out.ok()) throw Error(`wake fixture failed: ${out.status()}`);
        return (await out.json()).wake.id;
      };
      const exchange = async () => (await (await page.request.get(`${r.base}/app/hubs/hub_studio/exchanges?a=console&b=legacy-codex`)).json()).messages;
      const reportsFor = async (taskId, types) => {
        const deadline = Date.now() + 15_000;
        while (Date.now() < deadline) {
          const messages = (await exchange()).filter(m => m.reply_to === taskId);
          if (types.every(type => messages.some(m => m.type === type))) return messages;
          await page.waitForTimeout(100);
        }
        throw Error(`wake ${taskId} did not send ${types.join(' and ')}`);
      };
      // Seed a previous attempt, including its delayed progress/reply, before
      // resetting the fixture. A browser reload alone does not reset the Hub.
      const id = await resetFixture();
      const previous = await page.request.post(`${r.base}/app/hubs/hub_studio/wakes/${id}/run`);
      const previousId = (await previous.json()).run.message_id;
      await reportsFor(previousId, ['progress', 'reply']);
      const previousTask = (await exchange()).find(m => m.id === previousId);
      if (!previousTask) throw Error('previous delivery was not seeded');
      await resetFixture();
      const oldThread = await page.request.get(`${r.base}/app/hubs/hub_studio/threads/${previousTask.thread_id}`);
      if ((await oldThread.json()).messages.length || (await exchange()).some(m => m.id === previousId)) throw Error('wake retry retained the previous delivery thread');
      const defer = async (reason, count) => {
        const out = await page.request.post(`${r.base}/app/mock/wake-deferral`, { data: { id, reason, count } });
        if (!out.ok()) throw Error(`deferral fixture failed: ${out.status()}`);
      };
      try {
        await defer('busy', 3);
        await openMember(page, narrow, '聊天', 'legacy-codex');
        await page.getByTestId('wake-open').click();
        const row = page.locator('.wake-manager .wake-row', { hasText: '工作日回顾' });
        await row.getByText('等它忙完 · 已推迟 3 次', { exact: true }).waitFor();
        await settle(page, 250); await shot(page, size, scheme, 'wake-busy-deferred');
        for (const [reason, label] of [['quota', '等待额度恢复'], ['policy off', '策略已关闭'], ['daily limit', '达到每日唤醒上限']]) {
          await defer(reason, 4);
          await row.getByText(`${label} · 已推迟 4 次`, { exact: true }).waitFor();
        }
        // Older Hubs only have last_run.error, and no persisted counter.
        await defer('busy', undefined);
        await row.getByText('等它忙完 · 已推迟 1 次', { exact: true }).waitFor();
        const delivered = page.waitForResponse(response => new URL(response.url()).pathname === `/app/hubs/hub_studio/wakes/${id}/run` && response.request().method() === 'POST');
        await row.getByRole('button', { name: '运行', exact: true }).click();
        const taskId = (await (await delivered).json()).run.message_id;
        await row.getByText(/已唤醒/).waitFor();
        if ((await row.textContent()).includes('已推迟')) throw Error('Successful delivery kept the current deferral hint');
        await page.locator('.wake-manager').getByRole('button', { name: '关闭', exact: true }).click();
        const task = page.locator(`[data-msg="${taskId}"]`);
        // The workspace's card, centred like a workflow step: which wakeup
        // and why, the note, and the hub's footer for the agent folded.
        const card = task.getByTestId('wake-task');
        await card.locator('.wfn-where', { hasText: '定时唤醒 · 工作日回顾 · 手动' }).waitFor();
        await card.getByText('检查昨天的构建并整理要跟进的事项。', { exact: true }).waitFor();
        // Its first delivery is not counted ("#1" read as a stuck count).
        await card.getByText(/^触发于 /).waitFor();
        if (/第 1 次触发/.test(await card.innerText())) throw Error('a first wake delivery should not say 第 1 次触发');
        if (!(await task.evaluate((el) => el.classList.contains('is-system')))) throw Error('a wake delivery should be a system card');
        for (const t of ['Scheduled by itself', 'myco wake pause']) if ((await task.innerText()).includes(t)) throw Error(`wake footer shown before it is opened: ${t}`);
        // Its last check is plain information: grey, and the card is not framed in red like a failure.
        await card.getByTestId('wake-task-check').filter({ hasText: '上次检查：exit 0' }).waitFor();
        const frame = await task.locator('.conv-bubble').evaluate((el) => getComputedStyle(el).boxShadow);
        const calm = await page.locator('.conv-detail .conv-msg.is-me.is-system .conv-bubble').evaluateAll((els) => els.filter((el) => !el.querySelector('.wfn-failed, .wfn.is-failed')).map((el) => getComputedStyle(el).boxShadow));
        if (calm.length && frame !== calm[0]) throw Error(`a wake card with a last check must not be framed like a failure: ${frame} vs ${calm[0]}`);
        // What the agent did with it and answered shows under it, as for
        // any task (not the card alone).
        // Resolve both messages through this delivery's reply_to, never text
        // shared with an earlier wakeup (or a previous smoke attempt).
        const current = await reportsFor(taskId, ['progress', 'reply']);
        const progress = current.filter(m => m.type === 'progress');
        const replies = current.filter(m => m.type === 'reply');
        if (progress.length !== 1 || replies.length !== 1) throw Error(`expected this wake's progress and reply: ${JSON.stringify(current)}`);
        const answerId = replies[0].id;
        const answer = page.locator(`.conv-detail .conv-msg.is-agent[data-msg="${answerId}"]`);
        await answer.waitFor({ timeout: 15_000 });
        // A wake's progress belongs to its run, including after it finishes
        // and the user opens the process. It must not also be a chat message.
        const run = task.locator('xpath=following-sibling::*[1][contains(@class,"trace")]');
        const fold = run.locator('.trace-fold');
        await fold.waitFor();
        if (await fold.getAttribute('aria-expanded') === 'false') await fold.click();
        await run.getByText(progress[0].body, {exact:true}).waitFor();
        if (progress[0].body !== '在看「工作日回顾」要做的事。' || await page.locator(`[data-msg="${progress[0].id}"]`).count()) throw Error('the same wake progress was repeated outside its run');
        await answer.getByText(replies[0].body, {exact:true}).waitFor();
        // If another message intervened, its quote names the wake and note,
        // not the hub's footer. An adjacent reply needs no redundant quote.
        const quoted = answer.locator('.conv-quote');
        if (await quoted.count()) {
          const quote = compactText(await quoted.innerText());
          if (!quote.includes('定时唤醒 · 工作日回顾') || !quote.includes('检查昨天的构建') || /Scheduled by itself|myco wake pause/.test(quote)) throw Error(`a reply to a wake should quote its name and note: ${quote}`);
        }
        // Above it, after the card (the run is its own, not an older one's).
        const order = await page.evaluate(({taskId, answerId}) => {
          const els = [...document.querySelectorAll('.conv-detail [data-msg]')];
          const card = els.findIndex((e) => e.getAttribute('data-msg') === taskId);
          const ans = els.findIndex((e) => e.getAttribute('data-msg') === answerId);
          return [card, ans];
        }, {taskId, answerId});
        if (order[0] < 0 || order[1] <= order[0]) throw Error(`the answer should come after its wake card: ${order}`);
        await settle(page, 200); await shot(page, size, scheme, 'wake-delivered-task');
        await card.getByTestId('wake-task-more').click();
        await card.getByText(/Pause: myco wake pause/).waitFor();
        await card.getByTestId('wake-task-open').click(); await page.locator('.wake-manager').waitFor();
        await page.locator('.wake-manager').getByRole('button', { name: '关闭', exact: true }).click();
        await page.request.post(`${r.base}/app/mock/wake-deferral`, { data: { id, reason: '', reference: true } });
        const repeated = await page.request.post(`${r.base}/app/hubs/hub_studio/wakes/${id}/run`);
        const repeatId = (await repeated.json()).run.message_id;
        const repeatCard = page.locator(`[data-msg="${repeatId}"]`).getByTestId('wake-task');
        await repeatCard.getByText('内容和上次一样；需要时可在「管理」中查看。', { exact: true }).waitFor();
        await repeatCard.getByText(/第 2 次触发/).waitFor();
        if ((await repeatCard.innerText()).includes('检查昨天的构建')) throw Error('Repeated wake reinserted the original note');
        await settle(page, 300); await shot(page, size, scheme, 'wake-reference');
        // Closed as done without a reply or a step: said under its card,
        // not left looking as if nothing happened.
        await page.request.post(`${r.base}/app/mock/wake-deferral`, { data: { id, reason: '', silent: true } });
        const silentId = (await (await page.request.post(`${r.base}/app/hubs/hub_studio/wakes/${id}/run`)).json()).run.message_id;
        const silent = page.locator(`[data-msg="${silentId}"]`);
        const silentNote = silent.locator('.conv-msg-meta.is-shown .conv-receipt', { hasText: '处理完了，没有回复这次唤醒' });
        await silentNote.waitFor({ timeout: 15_000 });
        if (!/交接/.test(await silentNote.getAttribute('title') || '')) throw Error('the silent wake note should say where the work may be');
        if (await page.locator('.conv-detail .conv-msg-meta.is-shown .conv-receipt', { hasText: '处理完了，没有回复这次唤醒' }).count() !== 1) throw Error('answered wakes must not say they went unanswered');
        await silentNote.scrollIntoViewIfNeeded(); await settle(page, 300); await shot(page, size, scheme, 'wake-done-silent');
        await page.request.post(`${r.base}/app/mock/wake-deferral`, { data: { id, reason: '' } });
        await repeatCard.getByTestId('wake-task-open').click();
        const repeatedRow = page.locator('.wake-manager .wake-row', { hasText: '工作日回顾' });
        await repeatedRow.getByRole('button', { name: '唤醒操作', exact: true }).click();
        await page.getByRole('menuitem', { name: '编辑', exact: true }).click();
        const repeatedEdit = page.locator('.wake-dialog', { hasText: '编辑定时唤醒' });
        if (await repeatedEdit.getByTestId('wake-note').locator('textarea').inputValue() !== '检查昨天的构建并整理要跟进的事项。') throw Error('Manage lost the full wake note');
        await repeatedEdit.getByRole('button', { name: '取消', exact: true }).click();
        await page.locator('.wake-manager').getByRole('button', { name: '关闭', exact: true }).click();
      } finally {
        await page.keyboard.press('Escape').catch(() => {});
        await page.request.delete(`${r.base}/app/hubs/hub_studio/wakes/${id}`);
      }
    });

    await step("定时唤醒 · 多条仍能聊天", async () => {
      const ids = [];
      try {
        for (let i = 0; i < 10; i++) {
          const res = await fetch(`http://${HOST}:${mockPort()}/app/hubs/hub_studio/wakes?agent=legacy-codex`, { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ name: `Follow-up ${i + 1}`, note: "Check the previous result", in_sec: 3600 }) });
          if (!res.ok) throw new Error(`添加唤醒失败：HTTP ${res.status}`);
          ids.push((await res.json()).wake.id);
        }
        await openMember(page, narrow, "聊天", "legacy-codex");
        const entry = page.getByTestId("wake-open");
        await entry.getByText("10", { exact: true }).waitFor();
        if (await page.locator('.conv-tops [data-testid=wake-bar]').count()) throw Error("Wake settings must not occupy the live-work bars");
        const input = await page.locator('.conv-detail .conv-compose-input').boundingBox();
        if (!input || input.y + input.height > size.height) throw Error("Wakeups obstruct the composer");
        const label = await entry.getAttribute("aria-label");
        if (!label.includes("10 个定时唤醒") || !label.includes("下次")) throw Error(`Missing next wake: ${label}`);
        await entry.hover(); await page.getByRole("tooltip").waitFor(); await settle(page, 300);
        const tip = await page.locator(".wake-tooltip").boundingBox();
        if (!tip || tip.x < 0 || tip.x + tip.width > size.width) throw Error(`Wake tooltip clipped: ${JSON.stringify(tip)}`);
        const tipText = await page.locator(".wake-tooltip").innerText();
        if (/\b(AM|PM|Jan|Feb|Mar|Apr|May|Jun|Jul|Aug|Sep|Oct|Nov|Dec)\b/.test(tipText) || !/(今天|明天) \d\d:\d\d/.test(tipText)) throw Error(`Wake times must follow the App's language: ${tipText}`);
        const tipBg = await page.locator(".wake-tooltip").evaluate((el) => getComputedStyle(el).backgroundColor);
        const card = await page.evaluate(() => { const d = document.createElement("div"); d.style.background = "var(--card)"; document.querySelector(".app-shell").appendChild(d); const c = getComputedStyle(d).backgroundColor; d.remove(); return c; });
        if (tipBg !== card) throw Error(`Wake hover card should use the card colour (${card}), got ${tipBg}`);
        await shot(page, size, scheme, "chat-wake-header-tooltip");
        await entry.click();
        const list = page.locator('.wake-manager .wake-manager-list');
        await list.locator('.wake-row').nth(9).waitFor();
        const layout = await list.evaluate(el => ({ height: el.clientHeight, total: el.scrollHeight }));
        if (layout.total <= layout.height) throw Error(`Wake list must scroll: ${JSON.stringify(layout)}`);
        await settle(page, 300);
        await shot(page, size, scheme, "chat-wake-list-scroll");
        await page.locator('.wake-manager').getByRole('button', { name: '添加', exact: true }).click();
        await page.locator('.wake-dialog textarea').fill('Check the next step.');
        await shot(page, size, scheme, "chat-wake-add-form");
        await page.locator('.wake-dialog').getByRole('button', { name: '返回', exact: true }).click();
        await page.locator('.wake-manager').getByRole('button', { name: '关闭', exact: true }).click();
        // Paused rows must not supply the next time; all-paused is explicit.
        for (const id of ids) await page.request.patch(`${r.base}/app/hubs/hub_studio/wakes/${id}`, { data: { enabled: false } });
        await page.waitForFunction(() => document.querySelector('[data-testid=wake-open]')?.getAttribute('aria-label')?.includes('已全部暂停'));
        const resumed = await page.request.patch(`${r.base}/app/hubs/hub_studio/wakes/${ids[9]}`, { data: { enabled: true } });
        const next = (await resumed.json()).wake.next_run_at;
        await page.waitForFunction((next) => {
          const label = document.querySelector('[data-testid=wake-open]')?.getAttribute('aria-label') || '';
          const d = new Date(next), hm = `${String(d.getHours()).padStart(2, '0')}:${String(d.getMinutes()).padStart(2, '0')}`;
          return !label.includes('已全部暂停') && new RegExp(`下次 (今天|明天|周.|\\d+月\\d+日) ${hm}`).test(label);
        }, next);
      } finally {
        for (const id of ids) await fetch(`http://${HOST}:${mockPort()}/app/hubs/hub_studio/wakes/${id}`, { method: "DELETE" });
      }
    });

    await step("定时唤醒 · 协调者审批", async () => {
      await go(page, "官网改版", narrow);
      const note = "核对审查结果。".repeat(120) + "最终检查点：报告剩余事项。";
      const response = await page.request.post(`${r.base}/app/mock/superagent-ask`, { data: {
        agent: "pm-codex", kind: "wake", what: "pm-codex schedules a wakeup for docs-claude in website",
        reason: "Schedule: 2700s after approval", payload: { target: "docs-claude", input: { project: "website", note, in_sec: 2700 } },
      } });
      if (!response.ok()) throw Error("Wake approval mock failed");
      const card = page.locator(".sp-home [data-testid=approvals] .sa-approval");
      await card.getByText("仅批准这条便条和时间安排。它作为成员自己的唤醒送达，页脚会注明设置者。", { exact: true }).waitFor();
      if ((await card.innerText()).includes("任务由所列 Agent 发出")) throw Error("Member wake described as a task from its coordinator");
      await card.getByText("查看任务内容", { exact: true }).click();
      await card.locator(".sa-approval-content", { hasText: "最终检查点：报告剩余事项。" }).waitFor();
      await shot(page, size, scheme, "coordinator-wake-approval");
      await card.getByRole("button", { name: "不同意", exact: true }).click();
      await card.waitFor({ state: "hidden" });
    });

    await step("定时唤醒 · 宣传图", async () => {
      if (narrow) return;
      for (const language of ["zh", "en"]) {
        const preview = await browser.newContext({ viewport: size, colorScheme: scheme, locale: language === "en" ? "en-US" : "zh-CN", deviceScaleFactor: 2 });
        await preview.addInitScript(({ language, scheme }) => { localStorage.setItem("myco-lang", language); localStorage.setItem("myco-theme", scheme); }, { language, scheme });
        const ep = await preview.newPage(); watchPage(ep, size, scheme);
        let coordinatorWake;
        try {
          await ep.goto(`${r.base}/?lang=${language}`); await ep.locator(".app-shell").waitFor();
          await openMember(ep, false, "聊天", "legacy-codex");
          await ep.locator(".conv-head").getByRole("button", { name: language === "en" ? "More" : "更多", exact: true }).click();
          await ep.getByRole("menuitem", { name: language === "en" ? "Wakeups" : "定时唤醒", exact: true }).click();
          const dlg = ep.locator(".wake-dialog"); await dlg.waitFor();
          await dlg.locator("input").first().fill(language === "en" ? "Morning check-in" : "早间检查");
          await dlg.locator("textarea").fill(language === "en" ? "Check the overnight build and summarize what needs attention." : "检查昨晚的构建结果，整理需要关注的事项。");
          await dlg.getByRole("button", { name: language === "en" ? "Recurring" : "重复", exact: true }).click();
          await shot(ep, size, scheme, `wake-material-dialog-${language}`);
          await ep.keyboard.press("Escape"); await dlg.waitFor({ state: "detached" });
          const fixture = await ep.request.post(`${r.base}/app/hubs/hub_studio/wakes?agent=legacy-codex`, { data: {
            name: language === "en" ? "Review check-in in 45 minutes" : "45 分钟后跟进审查",
            note: language === "en" ? "Check the review and report what remains." : "检查审查进度，报告剩余事项。",
            in_sec: 2700, project: "website", created_by: "studio-coordinator",
          } });
          if (!fixture.ok()) throw Error("Coordinator wake fixture failed");
          coordinatorWake = (await fixture.json()).wake.id;
          await ep.getByTestId("wake-open").click();
          await ep.locator(".wake-manager").getByText(language === "en" ? "Set by studio-coordinator" : "由 studio-coordinator 设置", { exact: true }).waitFor();
          await settle(ep, 350);
          await shot(ep, size, scheme, `wake-material-coordinator-${language}`);
        } catch (error) { await shot(ep, size, scheme, `wake-material-error-${language}`); throw error; } finally { if (coordinatorWake) await ep.request.delete(`${r.base}/app/hubs/hub_studio/wakes/${coordinatorWake}`); await preview.close(); }
      }
    });

    await step("成员 · 定时唤醒策略", async () => {
      await go(page, "成员", narrow);
      await clickVisible(page, page.locator(".mb-card", { hasText: "PM (Codex)" }).first());
      await page.locator(".ms").waitFor({ timeout: 10_000 });
      await clickVisible(page, page.locator(".ms .ms-fold"));
      const policy = page.locator(".ms [data-testid=wake-policy]");
      await policy.waitFor({ timeout: 10_000 });
      for (const name of ["每次问我", "关闭", "允许"]) {
        const button = policy.getByRole("button", { name, exact: true });
        await button.click();
        await page.waitForFunction(({ name }) => [...document.querySelectorAll('[data-testid=wake-policy] button')].some(b => b.textContent === name && b.getAttribute('aria-pressed') === 'true' && !b.disabled), { name });
      }
      await page.keyboard.press("Escape");
    });

    // 目标 (myco goal): a goal set on a chat is a bar at the top (round,
    // next wake-up, how long), with 暂停/继续, 改间隔 and 停止; opened, what
    // done means and every round; ended ones are a grey line; ⋯ sets one.
    await step("单聊 · 自动化发来的任务", async () => {
      // A task an automation sent in your name (here one its coordinator set
      // up) is the automation's card, not a message you wrote; 定时唤醒
      // lists the automations sending it tasks, and both open it.
      // (its chat: from a run it sent, on the 自动化 page)
      const toChat = async () => {
        await go(page, "自动化", narrow);
        const au = page.locator("[data-testid=automations] .au-row", { hasText: "每天早上汇总 issue" });
        await au.waitFor({ timeout: 20_000 });
        await clickVisible(page, au.locator(".au-row-main"));
        const run = page.locator("[data-testid=automation-detail] [data-testid=automation-run]").filter({ has: page.getByRole("button", { name: "看对话" }) }).first();
        await run.waitFor({ timeout: 10_000 });
        await clickVisible(page, run.getByRole("button", { name: "看对话" }));
        await page.locator(".conv-detail").first().waitFor({ timeout: 15_000 });
        if (narrow) await sidebar(page, false);
      };
      await toChat();
      // (the chat it opened: another pane may be open beside it)
      const conv = page.locator(".conv-detail").filter({ has: page.getByTestId("automation-task") }).first();
      const card = conv.getByTestId("automation-task").last();
      await card.waitFor({ timeout: 10_000 });
      const head = await card.locator(".wfn-where").innerText();
      for (const w of ["自动化", "每天早上汇总 issue", "工作日 09:00", "由 pm-codex 设置"]) if (!head.includes(w)) throw Error(`automation card should say ${w}: ${head}`);
      const msg = card.locator("xpath=ancestor::div[contains(@class,'conv-msg')][1]");
      if (!(await msg.evaluate((el) => el.classList.contains("is-system")))) throw Error("an automation's task should read as the workspace's, not yours");
      if (await msg.getByTestId("via-automation").count()) throw Error("the card already says Automation: no 自动 chip under it");
      await card.scrollIntoViewIfNeeded(); await settle(page, 250);
      await shot(page, size, scheme, "chat-automation-task");
      // (in its pane's head, above the chat)
      const entry = page.locator("[data-testid=wake-open]:visible").first();
      await entry.waitFor({ timeout: 10_000 });
      if (!/自动化发任务给它|定时唤醒/.test(await entry.getAttribute("aria-label") || "")) throw Error("the header clock should be there for an automation");
      await entry.click();
      const mgr = page.locator(".wake-manager"); await mgr.waitFor();
      const row = mgr.getByTestId("wake-automation").filter({ hasText: "每天早上汇总 issue" });
      await row.waitFor();
      if (!(await row.innerText()).includes("由 pm-codex 设置")) throw Error("the row should say who set it up");
      await settle(page, 250); await shot(page, size, scheme, "chat-wake-automations");
      await row.click();
      await mgr.waitFor({ state: "detached" });
      const detail = page.getByTestId("automation-detail");
      await detail.waitFor({ timeout: 5_000 });
      await detail.getByText("每天早上汇总 issue").first().waitFor();
      await detail.getByTestId("automation-by").getByText("由 pm-codex 设置").waitFor();
      // Back in the chat, the card's 打开 goes there too.
      await toChat();
      await page.locator(".conv-detail").filter({ has: page.getByTestId("automation-task") }).first().getByTestId("automation-task").last().getByTestId("automation-task-open").click();
      await page.getByTestId("automation-detail").waitFor({ timeout: 5_000 });
    });

    // 推进中 (myco track): what a coordinator pushes forward at once, above
    // its chat: where each stands, what waits for you first; its steps; your
    // OK (or what to change) given there, and the agent told.
    await step("项目 · 推进中的几件事", async () => {
      const seed = async (body = {}) => {
        const r = await fetch(`http://${HOST}:${mockPort()}/app/mock/tracks-seed`, { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(body) });
        if (!r.ok) throw new Error(`造推进中的事失败：HTTP ${r.status}`);
      };
      await seed();
      try {
        await go(page, "官网改版", narrow);
        if (narrow) await sidebar(page, false);
        const bar = page.locator(".conv-detail:visible [data-testid=track-bar]").first();
        await bar.waitFor({ timeout: 10_000 });
        const line = (await bar.locator(".track-toggle").innerText()).replace(/\s+/g, "");
        if (!/^推进中3件发布官网新版·等你审批：首页定稿/.test(line)) throw new Error(`应写推进几件，等你的排最前，实际「${line}」`);
        await settle(page, 200); await shot(page, size, scheme, "track-bar");
        await bar.locator(".track-toggle").click();
        const names = await bar.locator(".track-title").allInnerTexts();
        if (names.join() !== "发布官网新版,接入新支付,旧站数据迁移") throw new Error(`一行一件、等你的在最前，实际「${names.join()}」`);
        const flow = bar.getByTestId("track-flow");
        await flow.waitFor({ timeout: 5_000 }); // the one that waits for you is open
        if (await flow.locator(".track-steps > li").count() !== 5 || await flow.locator("li.is-done").count() !== 2 || await flow.locator("li.is-doing.is-you").count() !== 1) throw new Error("流程应是 5 步，前两步打勾，第三步等你");
        const side = await bar.evaluate((el) => ({ over: el.scrollWidth > el.clientWidth + 1, cut: [...el.querySelectorAll(".track-steps button, .track-panel")].some((x) => x.getBoundingClientRect().right > el.getBoundingClientRect().right + 1) }));
        if (side.over || side.cut) throw new Error("流程不该横向溢出");
        await settle(page, 250); await shot(page, size, scheme, "track-flow");
        // A narrow chat: the steps one under the other, nothing cut off.
        const small = await bar.evaluate((el) => {
          el.style.width = "400px";
          const xs = [...el.querySelectorAll(".track-steps > li")].map((x) => x.getBoundingClientRect());
          const right = el.getBoundingClientRect().right;
          return { down: xs.every((r, i) => !i || r.top >= xs[i - 1].bottom - 1), cut: [...el.querySelectorAll(".track-panel button, .track-row-main")].some((x) => x.getBoundingClientRect().right > right + 1) };
        });
        await settle(page, 150); await shot(page, size, scheme, "track-narrow");
        await bar.evaluate((el) => { el.style.width = ""; });
        if (!small.down || small.cut) throw new Error(`窄的会话里流程应竖着排、不被切掉 ${JSON.stringify(small)}`);
        // Changes wanted: a word on what is needed, then it is the agent's.
        await flow.getByRole("button", { name: "要改" }).click();
        if (!(await flow.getByRole("button", { name: "发给它" }).isDisabled())) throw new Error("没写改什么时不该能发");
        await flow.getByPlaceholder("改什么").fill("按钮再深一点");
        await settle(page, 150); await shot(page, size, scheme, "track-change");
        await flow.getByRole("button", { name: "发给它" }).click();
        await bar.locator(".track-where", { hasText: "在改：首页定稿" }).waitFor({ timeout: 5_000 });
        const said = page.locator(".conv-detail:visible .conv-msg.is-me");
        await said.filter({ hasText: "「首页定稿」要改（发布官网新版）：按钮再深一点" }).first().waitFor({ timeout: 10_000 });
        // A new version: yours again, approved, the next step is in hand.
        await seed({ ask: "trk_site", note: "第 4 版" });
        const site = bar.locator("[data-track=trk_site]");
        await site.locator(".track-where", { hasText: "等你审批：首页定稿" }).waitFor({ timeout: 10_000 });
        if (!(await site.getByTestId("track-flow").count())) await site.locator(".track-row-main").click();
        await site.getByRole("button", { name: "通过", exact: true }).click();
        await site.locator(".track-where", { hasText: "上线到正式环境 · Release (Claude 云端)" }).waitFor({ timeout: 5_000 });
        await said.filter({ hasText: "「首页定稿」通过了" }).first().waitFor({ timeout: 10_000 });
        // Another one's steps; one skipped is struck through.
        await bar.locator("[data-track=trk_move] .track-row-main").click();
        await bar.locator("[data-track=trk_move] li.is-skipped", { hasText: "转换格式" }).waitFor({ timeout: 5_000 });
        // Its last step ticked: finished, at the end of the list, put away with ×.
        await seed({ done: "trk_move" });
        await bar.locator("[data-track=trk_move] .track-where", { hasText: "完成了" }).waitFor({ timeout: 10_000 });
        if (!(await bar.locator(".track-toggle").innerText()).includes("推进中 2 件")) throw new Error("完成的不该算在推进中");
        await settle(page, 200); await shot(page, size, scheme, "track-done");
        await bar.locator("[data-track=trk_move]").getByRole("button", { name: "收走" }).click();
        await bar.locator("[data-track=trk_move]").waitFor({ state: "detached", timeout: 5_000 });
        // Stopped by you, after asking.
        const pay = bar.locator("[data-track=trk_pay]");
        if (!(await pay.getByTestId("track-flow").count())) await pay.locator(".track-row-main").click();
        await settle(page, 200); await shot(page, size, scheme, "track-long");
        await pay.getByRole("button", { name: "不推进了" }).click();
        const ask = page.locator(".app-confirm");
        await ask.waitFor({ timeout: 5_000 });
        await ask.getByRole("button", { name: "不推进了", exact: true }).click();
        await pay.waitFor({ state: "detached", timeout: 5_000 });
        await bar.locator(".track-toggle").click(); // folded again, as other steps expect
      } finally {
        await seed({ clear: true });
      }
      await page.locator(".conv-detail:visible [data-testid=track-bar]").first().waitFor({ state: "detached", timeout: 10_000 });
    });

    await step("单聊 · 目标", async () => {
      // The mock's goals are timed from their first read; start them again
      // so 还有 11–12 分钟 and 已进行 1 小时 hold however long the steps before took.
      const reset = await fetch(`http://${HOST}:${mockPort()}/app/mock/goals-reset`, { method: "POST" });
      if (!reset.ok) throw new Error(`重置目标失败：HTTP ${reset.status}`);
      await openMember(page, narrow, "聊天", "legacy-codex");
      const bar = page.locator(".conv-detail [data-testid=goal-bar]");
      await bar.waitFor({ timeout: 10_000 });
      const line = (await bar.locator(".watch-line").innerText()).replace(/\s+/g, "");
      for (const t of ["目标：把旧版runner的日志格式", "第3/16轮", "下次唤醒", "还有1", "已进行1小时"]) if (!line.includes(t)) throw new Error(`目标条应有「${t}」，实际「${line}」`);
      await bar.locator(".watch-toggle").click();
      await bar.locator(".goal-facts dd", { hasText: "文档覆盖全部 3 种日志格式" }).waitFor({ timeout: 5_000 });
      if ((await bar.locator(".goal-round").count()) !== 3) throw new Error("展开后应列出 3 轮");
      if (!(await bar.locator(".goal-round.is-stuck", { hasText: "没进展" }).count())) throw new Error("没进展的那轮应标出来");
      await settle(page, 300);
      await shot(page, size, scheme, "chat-goal");
      const waiting = async (reason) => {
        const r = await fetch(`http://${HOST}:${mockPort()}/app/mock/goals-waiting`, { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ reason }) });
        if (!r.ok) throw new Error(`目标等待状态更新失败：HTTP ${r.status}`);
      };
      await waiting("agent busy: 2 open tasks");
      await bar.getByTestId("goal-waiting").filter({ hasText: "正忙于 2 项任务" }).waitFor({ timeout: 15_000 });
      if (!(await bar.getByTestId("goal-waiting").innerText()).includes("已等待 40 分钟")) throw new Error("目标等待原因应显示持续时长");
      await shot(page, size, scheme, "chat-goal-waiting");
      await waiting("scheduling error: internal");
      await bar.getByTestId("goal-waiting").filter({ hasText: "调度出错（internal）" }).waitFor({ timeout: 15_000 });
      await waiting("");
      await bar.getByTestId("goal-waiting").waitFor({ state: "detached", timeout: 15_000 });
      // A goal's round and how it ended, in the chat: cards in the App's
      // language, not the hub's English text; the agent's instructions folded.
      const turn = page.locator(".conv-detail [data-testid=goal-turn]").first();
      await turn.waitFor({ timeout: 10_000 });
      const turnText = (await turn.innerText()).replace(/\s+/g, "");
      for (const t of ["目标·第4/16轮", "把runner的启动脚本改成能重入", "完成标准", "重复启动不会起两个进程", "上一轮", "下一步"]) if (!turnText.includes(t)) throw new Error(`目标那一轮应写着「${t}」，实际「${turnText}」`);
      if (/READ-ONLY|DONEWHEN|Advancethisgoal/.test(turnText)) throw new Error(`目标那一轮不该露出给 agent 的英文说明，实际「${turnText}」`);
      await turn.getByTestId("goal-turn-more").click();
      await turn.locator(".wfn-rest", { hasText: "myco goal report" }).waitFor({ timeout: 5_000 });
      const ended = page.locator(".conv-detail [data-testid=goal-note]").first();
      const endedText = (await ended.innerText()).replace(/\s+/g, "");
      if (!endedText.includes("目标达成") || !endedText.includes("重复启动只会留一个进程") || /Goalgol_|Objective:/.test(endedText)) throw new Error(`目标结束的消息应写成卡片，实际「${endedText}」`);
      if (!(await turn.locator(".wfn-rest").innerText()).includes("--summary <summary>")) throw new Error("给 agent 的说明应原样显示");
      // (the goal bar folded for the picture, then open again)
      await bar.locator(".watch-toggle").click();
      await turn.scrollIntoViewIfNeeded();
      await settle(page, 200);
      await shot(page, size, scheme, "chat-goal-messages");
      await turn.getByTestId("goal-turn-more").click();
      await ended.scrollIntoViewIfNeeded();
      await settle(page, 200);
      await shot(page, size, scheme, "chat-goal-ended-note");
      await bar.locator(".watch-toggle").click();
      // An earlier goal, achieved: a grey line that opens to how it ended.
      const done = page.locator(".conv-detail .goal-ended", { hasText: "目标达成：把 runner 的启动脚本改成能重入" });
      await done.waitFor({ timeout: 5_000 });
      await done.locator(".goal-ended-line").click();
      await done.locator(".goal-ended-detail", { hasText: "重复启动只会留一个进程" }).waitFor({ timeout: 5_000 });
      // Every hour now; paused, then on again.
      await bar.getByRole("button", { name: "改间隔" }).click();
      await page.locator(".conv-menu").getByRole("menuitem", { name: "1 小时" }).click();
      await page.waitForFunction(() => /还有(1小时|59分钟)/.test((document.querySelector(".conv-detail [data-testid=goal-bar] .watch-line")?.textContent || "").replace(/\s+/g, "")), null, { timeout: 5_000 });
      await bar.getByRole("button", { name: "暂停" }).click();
      await bar.locator(".goal-note.is-paused").waitFor({ timeout: 5_000 });
      await bar.getByRole("button", { name: "继续" }).click();
      await bar.locator(".goal-note").waitFor({ state: "detached", timeout: 5_000 });
      // Stopped, after asking: the bar goes, a grey line stays.
      await bar.getByRole("button", { name: "停止" }).click();
      const ask = page.locator(".app-confirm");
      await ask.waitFor({ timeout: 5_000 });
      await ask.getByRole("button", { name: "停止", exact: true }).click();
      await bar.waitFor({ state: "detached", timeout: 5_000 });
      await page.locator(".conv-detail .goal-ended", { hasText: "你停止了目标" }).waitFor({ timeout: 5_000 });
      // A new one from the chat's ⋯.
      await page.locator(".conv-head").getByRole("button", { name: "更多" }).click();
      await page.locator(".conv-menu").getByRole("menuitem", { name: "设定目标" }).click();
      const dlg = page.locator(".goal-dialog");
      await dlg.waitFor({ timeout: 5_000 });
      const start = dlg.getByRole("button", { name: "开始", exact: true });
      if (await start.isEnabled()) throw new Error("没填目标和终止条件不该能开始");
      await dlg.locator("textarea").nth(0).fill("把第三种日志格式也整理进去");
      await dlg.locator("textarea").nth(1).fill("docs/legacy.md 里有第三种格式和示例");
      await dlg.getByRole("tab", { name: "15 分钟" }).click();
      await settle(page, 200);
      await shot(page, size, scheme, "chat-goal-set");
      await start.click();
      await dlg.waitFor({ state: "detached", timeout: 5_000 });
      await bar.locator(".watch-what", { hasText: "目标：把第三种日志格式也整理进去" }).waitFor({ timeout: 10_000 });
      // Paused to ask you, and waiting longer after rounds without progress.
      await openMember(page, narrow, "聊天", "Myco (Grok)");
      // (the hub's reason, in its own English, said in the App's language)
      await page.locator(".conv-detail [data-testid=goal-bar] .goal-note.is-paused", { hasText: "等你决定：卡住了，或连续 4 轮没有进展" }).waitFor({ timeout: 10_000 });
      await openMember(page, narrow, "聊天", "Review (Codex 云端)");
      await page.locator(".conv-detail [data-testid=goal-bar] .goal-note.is-backoff", { hasText: "间隔放宽到 1 小时" }).waitFor({ timeout: 10_000 });
      if (!narrow) {
        await page.locator(".sp-side .sp-member", { hasText: "Myco (Grok)" }).locator(".sp-goal-tag", { hasText: "目标暂停" }).waitFor({ timeout: 10_000 });
        await page.locator(".sp-side .sp-member", { hasText: "Review (Codex 云端)" }).locator(".sp-goal-tag", { hasText: "目标中" }).waitFor({ timeout: 10_000 });
      }
    });

    // 清爽 (界面风格): Settings → Appearance turns the decoration off at once
    // for the whole App: no faces in the lists and titles, no chat picture,
    // a dot for the walking mushroom; back to 标准 puts them back.
    await step("设置 · 清爽模式", async () => {
      const style = async (label) => {
        await go(page, "设置", narrow);
        await page.locator(".app-settings-search input").fill("界面风格");
        await page.locator(".app-settings-search input").press("Enter");
        const row = page.locator('[data-setting="ui-style"]');
        await row.waitFor({ timeout: 5_000 });
        await row.getByRole("tab", { name: label, exact: true }).click();
        await closeSettings(page);
      };
      await style("清爽");
      if (!(await page.evaluate(() => document.documentElement.classList.contains("ui-clean")))) throw new Error("选了清爽，界面应马上变");
      await go(page, "官网改版", narrow);
      await page.locator(".sp-home .conv-detail").waitFor({ timeout: 10_000 });
      const look = await page.evaluate(() => {
        const shown = (el) => !!el && el.getClientRects().length > 0 && getComputedStyle(el).display !== "none";
        return {
          sideFaces: [...document.querySelectorAll(".app-sidebar .app-nav-item > .pa, .app-hub-switch .app-hub-avatar")].filter(shown).length,
          headFaces: [...document.querySelectorAll(".conv-head-faces")].filter(shown).length,
          memberFace: Math.max(0, ...[...document.querySelectorAll(".sp-side .sp-member > .pa")].map((e) => e.getBoundingClientRect().width)),
          mushrooms: [...document.querySelectorAll("svg.work-sprite")].filter((e) => e.getBoundingClientRect().width > 12).length,
        };
      });
      if (look.sideFaces) throw new Error("清爽模式下侧栏（含左下工作区）不该有头像");
      if (look.headFaces) throw new Error("清爽模式下会话标题不该有头像");
      if (look.memberFace > 12) throw new Error(`清爽模式下成员栏只留状态点，实际宽 ${look.memberFace}px`);
      if (look.mushrooms) throw new Error("清爽模式下不该有走路的小蘑菇");
      const projectHead = await page.evaluate(() => {
        const p = document.querySelector(".sp-home .sp-head-titles p");
        return { line: !!p && p.getClientRects().length > 0, tip: document.querySelector(".sp-home .sp-head-titles h2")?.getAttribute("title") || "", h: document.querySelector(".sp-home .sp-head")?.getBoundingClientRect().height || 0 };
      });
      if (projectHead.line) throw new Error("清爽模式下项目标题只留一行名字，不显示目标");
      if (!projectHead.tip) throw new Error("清爽模式下项目的目标应在名字的悬停提示里");
      if (projectHead.h > 48) throw new Error(`清爽模式下标题只有一行，应更矮，实际高 ${projectHead.h}px`);
      await settle(page, 300);
      await shot(page, size, scheme, "clean-mode");
      // A chat's head is one line: the name; what it is with on hover.
      await go(page, "Release (Claude 云端)", narrow);
      const head = page.locator(".conv-head").first();
      await head.locator("h2", { hasText: "Release" }).waitFor({ timeout: 10_000 });
      if (await head.locator(".conv-head-titles p").isVisible()) throw new Error("清爽模式下会话标题只留一行名字，不显示描述");
      if (!(await head.locator("h2").getAttribute("title"))) throw new Error("清爽模式下描述应在名字的悬停提示里");
      const headH = (await head.boundingBox())?.height || 0;
      if (headH > 48) throw new Error(`清爽模式下会话标题应更矮，实际高 ${headH}px`);
      await shot(page, size, scheme, "clean-mode-chat");
      await style("标准");
      if (await page.evaluate(() => document.documentElement.classList.contains("ui-clean"))) throw new Error("换回标准，装饰应回来");
      await go(page, "官网改版", narrow);
      if (!narrow) await page.locator(".app-sidebar .app-nav-item > .pa").first().waitFor({ timeout: 5_000 });
    });

    // A task the node accepted long ago and went quiet on may have lost its
    // result: the chat says so instead of spinning, and one click stops it
    // and sends the same message again.
    // An agent holding a task on a question to another agent: not amber
    // ("needs your decision") but a quiet ring; its chat says what waits on
    // whom and leads to its open work, where it can be stopped.
    await step("单聊 · 在等别的 agent 回答", async () => {
      const held = (on) => page.evaluate(async (v) => { await fetch("/app/mock/held-for-other", { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ on: v }) }); }, on);
      await held(true);
      if (await page.evaluate(() => { const had = !!localStorage.getItem("myco-elsewhere-dismissed"); localStorage.removeItem("myco-elsewhere-dismissed"); return had; })) {
        await page.reload({ waitUntil: "domcontentloaded" });
        await page.locator(".app-shell").waitFor({ timeout: 15_000 });
      }
      try {
      await sidebar(page, true);
      const nav = page.locator(".sp-nav-person", { hasText: "Myco (Grok)" });
      await nav.waitFor({ timeout: 10_000 });
      if (await nav.locator(".sp-nav-busy.is-asking").count()) throw new Error("问题是问别的 agent 的，不该显示「在等你决定」");
      await nav.locator(".sp-nav-busy.is-open").waitFor({ timeout: 10_000 });
      await clickVisible(page, nav);
      if (narrow) await sidebar(page, false);
      const note = page.locator("[data-testid=open-elsewhere]");
      await note.waitFor({ timeout: 20_000 });
      const text = compactText(await note.innerText());
      if (!text.includes("在等 PM (Codex) 回答")) throw new Error(`对话里应说明在等谁回答，实际「${text}」`);
      await settle(page, 300);
      await shot(page, size, scheme, "conversation-open-elsewhere");
      // Its face or name in the head: its profile, over the chat.
      await clickVisible(page, page.locator(".conv-detail:visible [data-testid=chat-head-name]").first());
      await page.locator(".ms").waitFor({ timeout: 10_000 });
      if (!(await page.locator(".conv-detail:visible").count())) throw new Error("点会话顶部的名字应在会话上面打开资料，不该离开会话");
      await clickVisible(page, page.locator(".ms-close"));
      await page.locator(".ms-scrim").waitFor({ state: "detached", timeout: 10_000 });
      // Only what needs a look is said: its other tasks just going on are not.
      if (!text.includes("它有 1 条")) throw new Error(`只该提醒在等回答的那条，实际「${text}」`);
      // 查看并处理: settled here, in a small dialog, not on its profile.
      await clickVisible(page, note.getByRole("button", { name: "查看", exact: true }));
      const list = page.locator("[data-testid=elsewhere-list]");
      await list.waitFor({ timeout: 10_000 });
      await page.keyboard.press("Escape");
      await list.waitFor({ state: "detached", timeout: 5_000 });
      // Put away: gone, also after a reload; the ⋯ menu still has the list.
      await clickVisible(page, note.getByTestId("open-elsewhere-dismiss"));
      await note.waitFor({ state: "detached", timeout: 5_000 });
      await page.reload({ waitUntil: "domcontentloaded" });
      await page.locator(".app-shell").waitFor({ timeout: 15_000 });
      await sidebar(page, true);
      await clickVisible(page, page.locator(".sp-nav-person", { hasText: "Myco (Grok)" }));
      if (narrow) await sidebar(page, false);
      await clickVisible(page, page.locator(".conv-detail:visible [data-testid=chat-more]").first());
      const item = page.getByRole("menuitem", { name: /别处来的任务（\d+）/ });
      await item.waitFor({ timeout: 20_000 });
      if (await note.count()) throw new Error("收起后重新加载，不该又提醒");
      await settle(page, 200); await shot(page, size, scheme, "conversation-elsewhere-menu");
      await item.click();
      await list.waitFor({ timeout: 10_000 });
      if (await page.locator(".ms").count()) throw new Error("查看并处理应在会话里打开，不该跳到资料页");
      const row = list.locator("[data-testid=elsewhere-item]", { hasText: "给官网首页写三条 slogan 候选" });
      await row.waitFor({ timeout: 20_000 });
      if (!compactText(await row.innerText()).includes("在等 PM (Codex) 回答")) throw new Error("应写在等谁回答");
      for (const b of ["催一下", "标记完成", "停止"]) if (!(await row.getByRole("button", { name: b }).count())) throw new Error(`每条应能「${b}」`);
      await settle(page, 200);
      await shot(page, size, scheme, "conversation-elsewhere-dialog");
      await clickVisible(page, row.getByRole("button", { name: "停止" }));
      await row.waitFor({ state: "detached", timeout: 15_000 });
      // Many left: all marked done at once (asked once on the button).
      const all = page.locator("[data-testid=elsewhere-all-done]");
      const left = await list.locator("[data-testid=elsewhere-item]").count();
      if (left >= 2) {
        if (!compactText(await all.innerText()).includes(`全部标记完成（${left}）`)) throw new Error(`应有「全部标记完成（${left}）」`);
        await clickVisible(page, all);
        if (!compactText(await all.innerText()).includes("再点一次")) throw new Error("全部标记完成应先让你再点一次确认");
        if ((await list.locator("[data-testid=elsewhere-item]").count()) !== left) throw new Error("点第一次不该就标记");
        await clickVisible(page, all);
        await list.getByText("都处理完了。").waitFor({ timeout: 20_000 });
        if (await all.count()) throw new Error("都处理完后不该再有全部标记完成");
      } else if (await all.count()) throw new Error("只剩一条时不需要「全部标记完成」");
      await clickVisible(page, page.locator(".app-modal").getByRole("button", { name: "好了" }));
      await list.waitFor({ state: "detached", timeout: 5_000 });
      } finally {
        await held(false);
      }
    });

    // A task that went quiet after it handed work out: the line about it
    // comes after those cards, not between them: before your next task, or
    // at the foot of the chat when there is none.
    await step("项目 · 没动静的那行在最后", async () => {
      const seed = async (body) => {
        const r = await fetch(`http://${HOST}:${mockPort()}/app/mock/stuck-handed`, { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(body) });
        if (!r.ok) throw new Error(`造没动静的任务失败：HTTP ${r.status}`);
        await page.reload(); // (dated in the past: a poll of what changed would not bring it)
      };
      try {
        for (const last of [false, true]) {
          await seed({ last });
          await go(page, "官网改版", narrow);
          if (narrow) await sidebar(page, false);
          const note = page.locator(".sp-home .conv-stuck[data-stuck=msg_stuck_handed]");
          await note.waitFor({ timeout: 15_000 });
          await page.locator(".sp-home .handoff", { hasText: "对一下下载页统计脚本的口径" }).waitFor({ timeout: 10_000 });
          if (await note.count() !== 1) throw new Error("没动静的那行只该有一处");
          const at = await note.evaluate((el) => {
            const top = el.getBoundingClientRect().top;
            const all = [...document.querySelectorAll(".sp-home .handoff, .sp-home .conv-msg")].map((x) => ({ t: x.textContent || "", y: x.getBoundingClientRect().top }));
            return { card: all.find((x) => x.t.includes("下载页统计脚本的口径"))?.y < top, below: all.filter((x) => x.y > top).map((x) => x.t.slice(0, 30)) };
          });
          if (!at.card) throw new Error("没动静的那行应在派出去的卡片下面，不该夹在中间");
          if (last && at.below.length) throw new Error(`后面没有新任务时，没动静的那行应在最底下，下面还有「${at.below.join("、")}」`);
          if (!last && !at.below.length) throw new Error("后面有新任务时，没动静的那行应在新任务前面");
          await note.getByRole("button", { name: "再催一下" }).waitFor({ timeout: 5_000 });
          await note.scrollIntoViewIfNeeded();
          await settle(page, 300);
          await shot(page, size, scheme, last ? "stuck-at-foot" : "stuck-before-next");
        }
      } finally {
        await seed({ clear: true });
      }
    });

    await step("单聊 · 可能卡住", async () => {
      // Earlier scenarios may take over twenty minutes on a slow host. Seed
      // the 40-minute example here so its expected minute unit stays stable.
      const fresh = await fetch(`http://${HOST}:${mockPort()}/app/mock/stuck?messages_only=1`, { method: "POST" });
      if (!fresh.ok) throw new Error(`重置卡住任务失败：HTTP ${fresh.status}`);
      stuckResetAt = Date.now();
      await page.reload();
      await openMember(page, narrow, "聊天", "legacy-codex");
      await page.waitForFunction(
        () => (document.querySelector(".conv-detail .conv-head-state")?.textContent || "").includes("可能卡住"),
        null,
        { timeout: 10_000 },
      );
      // This conversation also holds the 19-hour task of the next step: pick
      // the one quiet for minutes.
      const note = page.locator(".conv-stuck", { hasText: "分钟没有动静" });
      await note.waitFor({ timeout: 10_000 });
      const noteText = compactText(await note.innerText());
      if (!noteText.includes("没有动静") || !noteText.includes("可能卡住")) {
        throw new Error(`卡住的任务应有一行说明，实际是「${noteText}」`);
      }
      const spins = await page.locator(".conv-detail .trace-spin").count();
      if (spins > 0) throw new Error(`卡住的任务不应转圈，实际有 ${spins} 个 .trace-spin`);
      // What it did and reported stays (its run), the line goes under it;
      // the quiet counts from what it last reported.
      const said = page.locator(".conv-detail .trace .trace-report", { hasText: "整理到一半" });
      await said.waitFor({ timeout: 10_000 });
      const quietMin = Number(/^(\d+) 分钟没有动静/.exec(noteText)?.[1]);
      const sinceReport = 40 + Math.floor((Date.now() - stuckResetAt) / 60_000);
      if (!(Math.abs(quietMin - sinceReport) <= 1)) throw new Error(`没有动静的时间应从它最后报的进度算起（约 ${sinceReport} 分钟），实际「${noteText}」`);
      const below = await note.evaluate((el, s) => {
        const r = [...document.querySelectorAll(".conv-detail .trace-report")].find((x) => (x.textContent || "").includes(s));
        return !!r && r.getBoundingClientRect().bottom <= el.getBoundingClientRect().top + 1;
      }, "整理到一半");
      if (!below) throw new Error("「可能卡住」那一行应在它的过程下面");
      // Left open or stuck: ask where it stands (a quiet link), or close it
      // as done, resend or stop it (behind ⋯). No row of pills, and not the
      // same news again over the box.
      await note.getByRole("button", { name: "再催一下" }).waitFor({ timeout: 10_000 });
      if (await note.locator(".conv-steer-btn").count()) throw new Error("「可能卡住」那行不该再是一排胶囊按钮");
      if (await page.locator(".conv-detail [data-testid=open-task-foot]", { hasText: "可能卡住" }).count()) throw new Error("输入框上面不该再说一遍「可能卡住」");
      // Nothing runs: the box is the ordinary one (a new message), with no
      // stop button where Send goes.
      await page.waitForFunction(() => (document.querySelector(".conv-detail .conv-compose-input")?.getAttribute("placeholder") || "").startsWith("发给"), null, { timeout: 10_000 })
        .catch(async () => { throw new Error(`没人在做的任务不该让输入框变成「补充给…」，实际「${await page.locator(".conv-detail .conv-compose-input").getAttribute("placeholder")}」`); });
      if (await page.locator(".conv-detail .conv-send.is-stop").count()) throw new Error("没人在做的任务，输入框里不该是停止按钮");
      await settle(page, 300);
      await shot(page, size, scheme, "conversation-stuck");
      await clickVisible(page, note.getByRole("button", { name: "再催一下" }));
      await note.getByRole("button", { name: "已经催了" }).waitFor({ timeout: 10_000 });
      const body = "把旧版 runner 的日志整理到 docs/legacy.md。";
      await note.getByRole("button", { name: "这条任务的其他操作" }).click();
      for (const item of ["标记完成", "停止"]) await page.getByRole("menuitem", { name: item, exact: true }).waitFor({ timeout: 5_000 });
      await settle(page, 200);
      await shot(page, size, scheme, "conversation-stuck-menu");
      await page.getByRole("menuitem", { name: "重发", exact: true }).click();
      await page.waitForFunction((t) => ![...document.querySelectorAll(".conv-stuck")].some((e) => (e.textContent || "").includes(t)), "分钟没有动静", { timeout: 10_000 });
      await page.waitForFunction(
        () => (document.querySelector(".conv-detail")?.textContent || "").includes("已停止"),
        null,
        { timeout: 10_000 },
      );
      const sent = page.locator(".conv-msg", { hasText: body });
      const count = await sent.count();
      if (count < 2) throw new Error(`重发后应有旧任务和新任务两条，实际 ${count} 条`);
      await settle(page, 300);
      await shot(page, size, scheme, "conversation-stuck-resend");
    });

    // A session that went back to waiting on its inbox without replying:
    // the task was left open, not stuck. Said so in neutral words (it is no
    // fault), with closing it as the first thing to do.
    await step("单聊 · 做完了没关", async () => {
      await fetch(`http://${HOST}:${mockPort()}/app/mock/left-open`, { method: "POST" });
      await openMember(page, narrow, "聊天", "Review (Codex 云端)");
      await page.waitForFunction(
        () => (document.querySelector(".conv-detail .conv-head-state")?.textContent || "").includes("可能做完了，没关"),
        null,
        { timeout: 10_000 },
      ).catch(async () => { throw new Error(`回到收件箱的会话，标题应说「可能做完了，没关」，实际「${await page.locator(".conv-detail .conv-head-state").innerText().catch(() => "")}」`); });
      const note = page.locator(".conv-detail [data-testid=task-left-open]");
      await note.waitFor({ timeout: 10_000 });
      const text = compactText(await note.innerText());
      if (!text.includes("回到收件箱") || !text.includes("大概做完了") || text.includes("卡住")) throw new Error(`没关的任务应说它回到收件箱、大概做完了，不说卡住，实际「${text}」`);
      if (await page.locator(".conv-detail .conv-stuck:not(.is-left-open)").count()) throw new Error("回到收件箱的会话不该再显示「可能卡住」");
      if (await note.locator(".dot.pending").count()) throw new Error("没关的任务用中性的点，不用琥珀色");

      await note.scrollIntoViewIfNeeded();
      await settle(page, 300);
      await shot(page, size, scheme, "conversation-left-open");
      if ((await page.locator(".conv-detail .conv-compose-input").getAttribute("placeholder") || "").startsWith("补充给")) throw new Error("做完了没关的任务不该让输入框变成「补充给…」");
      if (await page.locator(".conv-detail .conv-send.is-stop").count()) throw new Error("做完了没关的任务，输入框里不该是停止按钮");
      await clickVisible(page, note.getByRole("button", { name: "标记完成" }));
      await note.waitFor({ state: "detached", timeout: 10_000 });
      // It wrote something after the task (not its reply), then went back to
      // waiting: it is not at work, so no mushroom line with a clock at the
      // foot (it read as if it were still working).
      const leftOpen = (body) => fetch(`http://${HOST}:${mockPort()}/app/mock/left-open`, { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(body) });
      await leftOpen({ just: true });
      try {
        await page.locator(".conv-detail .conv-msg", { hasText: "顺便说一句：PR 里的评论我都标了优先级。" }).waitFor({ timeout: 10_000 });
        // (once the App has read that it is back in its inbox)
        await page.waitForFunction(() => !document.querySelector(".conv-detail .work-line"), null, { timeout: 15_000 })
          .catch(async () => { throw new Error("回到收件箱等消息时不该再显示「在干活」那行（蘑菇和计时）：" + compactText(await page.locator(".conv-detail .work-line").first().innerText())); });
        await shot(page, size, scheme, "conversation-back-in-inbox");
      } finally {
        await leftOpen({ close: true });
      }
    });

    // A session out of its inbox a while, its task quiet as long: it may be
    // waiting for you there, or busy elsewhere. Not stuck; a link to the
    // session when it is a claude.ai one.
    await step("单聊 · 会话里可能在等你", async () => {
      const away = (body) => fetch(`http://${HOST}:${mockPort()}/app/mock/away`, { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(body || {}) });
      await away();
      try {
        await go(page, "官网改版", narrow);
        if (narrow) await clickVisible(page, page.locator('.sp-strip-face[title="Release (Claude 云端)"]'));
        else await clickVisible(page, page.locator(".sp-side .sp-member:visible", { hasText: "Release (Claude 云端)" }));
        const note = page.locator(".conv-detail [data-testid=task-away]");
        await note.waitFor({ timeout: 10_000 });
        const text = compactText(await note.innerText());
        if (!text.includes("可能在会话里等你，或在忙别的") || !text.includes("去会话看看") || text.includes("卡住")) throw new Error(`离开收件箱的会话应说「可能在会话里等你，或在忙别的：去会话看看」，不说卡住，实际「${text}」`);
        if (await note.locator(".dot.pending").count()) throw new Error("离开收件箱不是故障：用中性的点，不用琥珀色");
        if (await page.locator(".conv-detail .conv-stuck:not(.is-left-open)").count()) throw new Error("离开收件箱的会话不该显示「可能卡住」");
        if ((await page.locator(".conv-detail .conv-head-state").innerText().catch(() => "")).includes("卡住")) throw new Error("标题不该说「可能卡住」");
        const link = note.getByRole("button", { name: "去会话看看" });
        if (!(await link.count())) throw new Error("claude.ai 云端会话应附上会话链接");
        await note.scrollIntoViewIfNeeded();
        await settle(page, 300);
        await shot(page, size, scheme, "conversation-away");
      } finally {
        await away({ close: true });
      }
    });

    // Its hook said the session stopped on a question to you there: the
    // line says so for sure (no waiting for a quiet while) and how to answer.
    await step("单聊 · 会话里等你回答", async () => {
      const away = (body) => fetch(`http://${HOST}:${mockPort()}/app/mock/away`, { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(body || {}) });
      await away({ asking: "AskUserQuestion" });
      try {
        await go(page, "官网改版", narrow);
        if (narrow) await clickVisible(page, page.locator('.sp-strip-face[title="Release (Claude 云端)"]'));
        else await clickVisible(page, page.locator(".sp-side .sp-member:visible", { hasText: "Release (Claude 云端)" }));
        const note = page.locator(".conv-detail [data-testid=task-away]");
        await note.waitFor({ timeout: 10_000 });
        const text = compactText(await note.innerText());
        if (!text.includes("在会话里等你回答") || !text.includes("去会话回答") || text.includes("可能") || text.includes("卡住")) throw new Error(`会话的 hook 说了在等回答，应说「在会话里等你回答：去会话回答」，实际「${text}」`);
        if (await note.locator(".dot.pending").count()) throw new Error("在会话里等回答不是故障：用中性的点");
        if (!(await note.getByRole("button", { name: "去会话回答" }).count())) throw new Error("claude.ai 云端会话应附上去会话回答的按钮");
        await note.scrollIntoViewIfNeeded();
        await settle(page, 300);
        await shot(page, size, scheme, "conversation-asking-in-session");
      } finally {
        await away({ close: true });
      }
    });

    // An older task can be the stuck one after a newer task was stopped:
    // the newest message being closed must not hide it, and its own row has
    // the stop and resend. It also has no active_at, so updated_at decides.
    await step("单聊 · 更早的卡住任务", async () => {
      // The same chat as the previous step.
      await openMember(page, narrow, "聊天", "legacy-codex");
      await page.waitForFunction(
        () => (document.querySelector(".conv-detail .conv-head-state")?.textContent || "").includes("可能卡住"),
        null,
        { timeout: 10_000 },
      );
      const note = page.locator(".conv-stuck", { hasText: "19 小时没有动静" });
      await note.waitFor({ timeout: 10_000 });
      // 可能卡住 in the header takes you to the stuck task.
      await page.locator(".conv-detail .conv-head-state.is-link").click();
      await page.waitForFunction(() => {
        const el = document.querySelector(".conv-stuck.is-flash");
        const box = document.querySelector(".conv-scroll")?.getBoundingClientRect();
        const r = el?.getBoundingClientRect();
        return !!el && !!box && !!r && r.top >= box.top && r.bottom <= box.bottom;
      }, null, { timeout: 5_000 });
      const noteText = compactText(await note.innerText());
      // 19 hours ago and no active_at in the mock: updated_at is the fallback.
      if (!noteText.includes("19 小时没有动静") || !noteText.includes("可能卡住")) {
        throw new Error(`更早的卡住任务应说明它 19 小时没有动静，实际是「${noteText}」`);
      }
      await settle(page, 300);
      await shot(page, size, scheme, "conversation-stuck-older");
      const body = "把旧版 runner 的配置文件检查一遍。";
      await note.getByRole("button", { name: "这条任务的其他操作" }).click();
      await page.getByRole("menuitem", { name: "停止", exact: true }).waitFor({ timeout: 5_000 });
      await page.getByRole("menuitem", { name: "重发", exact: true }).click();
      await page.waitForFunction((t) => ![...document.querySelectorAll(".conv-stuck")].some((e) => (e.textContent || "").includes(t)), "小时没有动静", { timeout: 10_000 });
      await page.waitForFunction(
        () => (document.querySelector(".conv-detail")?.textContent || "").includes("已停止"),
        null,
        { timeout: 10_000 },
      );
      const sent = page.locator(".conv-msg", { hasText: body });
      const count = await sent.count();
      if (count < 2) throw new Error(`更早的任务重发后应有旧任务和新任务两条，实际 ${count} 条`);
      await settle(page, 300);
      await shot(page, size, scheme, "conversation-stuck-older-resend");
    });


    // An offline agent says why, as far as can be told: here its runner
    // said goodbye as it was stopped.
    await step("成员 · 正在更新", async () => {
      const change = (phase) => fetch(`http://${HOST}:${mockPort()}/app/mock/runner-restart${phase ? `?phase=${phase}` : ""}`, {method: phase ? "POST" : "DELETE"});
      await change("updating");
      try {
        await go(page, "成员", narrow);
        const card = page.locator(".mb-card", {hasText: "docs-claude"}).first();
        await card.getByText("正在更新", {exact:true}).waitFor({timeout:15000});
        await clickVisible(page, card);
        const updating = page.locator('[data-testid="runner-updating"]');
        await updating.waitFor({timeout:10000});
        if (await page.locator('.ms .app-offline-why').count()) throw Error("更新时不能显示停止/离线诊断");
        await shot(page,size,scheme,"runner-updating");
        await page.keyboard.press("Escape");
        await go(page,"电脑",narrow);
        const computer=page.locator(".pc-card",{hasText:"Studio Mac"});
        await computer.locator(".pc-online").filter({hasText:"正在更新"}).waitFor({timeout:15000});
        await shot(page,size,scheme,"computer-updating");
        await change("expired");
        await computer.locator(".pc-online").filter({hasText:"不在线"}).waitFor({timeout:15000});
      } finally { await change(""); }
    });

    await step("成员 · 登录账号", async () => {
      await go(page, "成员", narrow);
      await clickVisible(page, page.locator(".mb-card", { hasText: "Release (Claude 云端)" }).first());
      const profile = page.locator(".ms");
      await profile.waitFor({ timeout: 10_000 });
      const where = profile.locator(".ms-fact", { has: page.locator(".ms-fact-k", { hasText: /^在哪$/ }) });
      if (!(await where.innerText()).includes("云端（claude.ai · alice@example.com）")) throw new Error("Cloud profile must identify its account");
      await settle(page, 250); // Let the profile's 180 ms entrance animation finish before capture.
      await shot(page, size, scheme, "member-account");
      // Keep shareable 2x captures isolated from the smoke's navigation and preferences.
      if (size.width === 1200) {
        for (const language of ["zh", "en"]) {
          const preview = await browser.newContext({ viewport: size, colorScheme: scheme, deviceScaleFactor: 2, storageState: await context.storageState() });
          try {
            await preview.addInitScript(({ language, scheme }) => { localStorage.setItem("myco-lang", language); localStorage.setItem("myco-theme", scheme); }, { language, scheme });
            const capture = await preview.newPage();
            const url = new URL(page.url()); url.searchParams.set("lang", language);
            await capture.goto(url.href);
            await capture.locator(".app-shell").waitFor();
            await go(capture, language === "zh" ? "成员" : "Members", false);
            await clickVisible(capture, capture.locator(".mb-card", { hasText: "Release (Claude 云端)" }).first());
            await capture.locator(".ms .ms-fact-v", { hasText: "alice@example.com" }).waitFor();
            await settle(capture, 200);
            await shot(capture, size, scheme, `member-account-${language}`);
          } finally { await preview.close(); }
        }
      }

      await page.keyboard.press("Escape");
      await clickVisible(page, page.locator(".mb-card", { hasText: "PM (Codex)" }).first());
      const localWhere = page.locator(".ms .ms-fact", { has: page.locator(".ms-fact-k", { hasText: /^在哪$/ }) });
      await localWhere.getByText(/alice@example\.com/).waitFor({ timeout: 10_000 });
      if ((await localWhere.innerText()).includes("claude.ai")) throw new Error("Local account must stay beside its computer location");
      await page.keyboard.press("Escape");
    });

    // A claude.ai session agent's profile gives its session address, which
    // opens in the browser.
    await step("成员 · 云端会话链接", async () => {
      const away = (body) => fetch(`http://${HOST}:${mockPort()}/app/mock/away`, { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(body || {}) });
      await away();
      try {
        await page.reload();
        await page.locator(".app-shell").waitFor();
        await go(page, "成员", narrow);
        await clickVisible(page, page.locator(".mb-card", { hasText: "Release (Claude 云端)" }).first());
        const link = page.locator('.ms [data-testid="cloud-session-link"]');
        await link.waitFor({ timeout: 10_000 });
        if ((await link.innerText()).trim() !== "claude.ai/code/session_01MockReleaseNotes") throw new Error("Profile must show the claude.ai session address");
        await settle(page, 250); // the profile's entrance animation
        await shot(page, size, scheme, "member-cloud-session");
        await link.click();
        await page.waitForFunction(async () => {
          const r = await (await fetch("/app/mock/opened")).json();
          return r.urls.includes("https://claude.ai/code/session_01MockReleaseNotes");
        }, null, { timeout: 5_000 });
        await page.keyboard.press("Escape");
        await clickVisible(page, page.locator(".mb-card", { hasText: "PM (Codex)" }).first());
        await page.locator(".ms .ms-fact").first().waitFor();
        if (await page.locator('.ms [data-testid="cloud-session-link"]').count()) throw new Error("A local agent has no claude.ai session link");
        await page.keyboard.press("Escape");
      } finally {
        await away({ close: true });
        await page.reload();
        await page.locator(".app-shell").waitFor();
      }
    });

    await step("成员 · 离线原因", async () => {
      await go(page, "成员", narrow);
      await clickVisible(page, page.locator(".mb-card", { hasText: "docs-claude" }).first());
      const why = page.locator('.ms .app-offline-why[data-offline-why="stopped"]');
      await why.waitFor({ timeout: 10_000 });
      if (!(await why.innerText()).includes("被停掉了")) throw new Error("runner 停下时说过再见，离线说明应写它被停掉了");
      await why.scrollIntoViewIfNeeded();
      await settle(page, 300);
      await shot(page, size, scheme, "member-offline-why");
      await page.keyboard.press("Escape");
    });

    // Which provider an agent on this computer uses: following this
    // computer says where requests really go (a local gateway here); a
    // custom address shows its host and model, never its key, and Codex
    // picks a protocol.
    await step("成员 · 服务商", async () => {
      const openRow = async (who) => {
        await go(page, "成员", narrow);
        await clickVisible(page, page.locator(".mb-card", { hasText: who }).first());
        await page.locator(".ms").waitFor({ timeout: 10_000 });
        await clickVisible(page, page.locator(".ms .ms-fold"));
        const row = page.locator(".ms [data-testid=provider-open]");
        await row.waitFor({ timeout: 10_000 });
        await row.scrollIntoViewIfNeeded();
        return row;
      };
      let row = await openRow("docs-claude");
      if (!(await row.innerText()).includes("magpie 网关（127.0.0.1:3425）")) throw new Error(`跟随这台电脑时应写实际走的地址，实际「${await row.innerText()}」`);
      await settle(page, 200);
      await shot(page, size, scheme, "provider-follow");
      await page.keyboard.press("Escape");
      row = await openRow("PM (Codex)");
      const rowText = await row.innerText();
      if (!rowText.includes("api.example-llm.com · gpt-5-codex")) throw new Error(`自定义地址应显示 host 和模型，实际「${rowText}」`);
      await row.click();
      const dlg = page.locator(".app-modal", { has: page.locator("[data-testid=provider-options]") });
      await dlg.waitFor({ timeout: 5_000 });
      const form = dlg.locator("[data-testid=provider-custom]");
      await form.waitFor({ timeout: 5_000 });
      if ((await form.locator("[data-testid=provider-url]").inputValue()) !== "https://api.example-llm.com/v1") throw new Error("自定义地址应带出保存的 base URL");
      const key = form.locator("[data-testid=provider-key]");
      if ((await key.inputValue()) !== "" || !(await form.innerText()).includes("已经存了一个，不会显示出来")) throw new Error("密钥只写不回显：输入框应是空的，并说已经存了一个");
      // An address with a key in it is refused before saving.
      const url = form.locator("[data-testid=provider-url]");
      await url.fill("https://user:sk-x@api.example-llm.com/v1");
      await form.locator(".app-field-hint.is-bad").waitFor({ timeout: 5_000 });
      await url.fill("https://api.example-llm.com/v1");
      if (await dlg.locator("[data-testid=provider-save]").isEnabled()) throw new Error("没填密钥时不能保存（每次都要重新填）");
      await key.fill("sk-test-123");
      if (!(await form.locator("[data-testid=provider-wire-responses]").getAttribute("aria-selected"))?.includes("true")) throw new Error("Codex 默认协议应是 Responses");
      await clickVisible(page, form.locator("[data-testid=provider-wire-chat]"));
      await settle(page, 200);
      await shot(page, size, scheme, "provider-custom");
      await clickVisible(page, dlg.locator("[data-testid=provider-save]"));
      await dlg.waitFor({ state: "hidden", timeout: 5_000 });
      await page.waitForFunction(() => (document.querySelector(".ms [data-testid=provider-open]")?.textContent || "").includes("api.example-llm.com"), null, { timeout: 5_000 });
      // Back to Responses (the next combo starts from the same data).
      await clickVisible(page, page.locator(".ms [data-testid=provider-open]"));
      await dlg.waitFor({ timeout: 5_000 });
      if (!(await dlg.locator("[data-testid=provider-options]").innerText()).includes("Chat Completions")) throw new Error("保存后自定义地址那项应写协议");
      await clickVisible(page, dlg.locator("[data-testid=provider-wire-responses]"));
      await dlg.locator("[data-testid=provider-key]").fill("sk-test-123");
      await clickVisible(page, dlg.locator("[data-testid=provider-save]"));
      await dlg.waitFor({ state: "hidden", timeout: 5_000 });
      await page.keyboard.press("Escape");
    });

    // An agent on another computer: its runner lets the App switch the
    // provider (its computer's list); a custom address needs end-to-end
    // encryption (the key is sealed for it), else it is entered there. An
    // older runner stays read-only.
    await step("成员 · 远程服务商", async () => {
      const mock = `http://${HOST}:${mockPort()}`;
      const setE2E = (on) => fetch(`${mock}/app/hubs/hub_studio/settings`, { method: "PUT", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ e2e: on }) });
      const openRow = async (who) => {
        await go(page, "成员", narrow);
        await clickVisible(page, page.locator(".mb-card", { hasText: who }).first());
        await page.locator(".ms").waitFor({ timeout: 10_000 });
        await clickVisible(page, page.locator(".ms .ms-fold"));
        const row = page.locator(".ms .app-kv", { has: page.locator(".app-kv-label", { hasText: /^服务商$/ }) });
        await row.waitFor({ timeout: 10_000 });
        await row.scrollIntoViewIfNeeded();
        return row;
      };
      const dlg = page.locator(".app-modal", { has: page.locator("[data-testid=provider-options]") });
      let row = await openRow("MCP Claude");
      if (!(await row.innerText()).includes("DeepSeek（api.deepseek.com）")) throw new Error(`远程 agent 的服务商应写它那台电脑实际走的，实际「${await row.innerText()}」`);
      await clickVisible(page, row.locator("[data-testid=provider-open]"));
      await dlg.waitFor({ timeout: 5_000 });
      const opts = dlg.locator("[data-testid=provider-options]");
      const text = await opts.innerText();
      if (!text.includes("跟随它那台电脑") || !text.includes("智谱 GLM")) throw new Error(`远程时应列出它那台电脑上的服务商，实际「${text}」`);
      const customOpt = dlg.locator("[data-testid=provider-custom-opt]");
      if (!(await customOpt.locator("input").isDisabled()) || !(await customOpt.innerText()).includes("myco 版本太旧")) throw new Error("没开端到端加密、那台电脑的 runner 又太旧时，远程的自定义地址应置灰并说明");
      await settle(page, 200);
      await shot(page, size, scheme, "provider-remote");
      await clickVisible(page, opts.locator(".app-provider-opt", { hasText: "智谱 GLM" }));
      await clickVisible(page, dlg.locator("[data-testid=provider-save]"));
      await dlg.waitFor({ state: "hidden", timeout: 5_000 });
      const sent = await (await fetch(`${mock}/app/mock/run-settings`)).json();
      if (sent.last?.agent !== "mcp-claude" || sent.last.body.provider !== "cc-switch:glm") throw new Error(`远程切换服务商应随运行设置发出，实际 ${JSON.stringify(sent.last)}`);
      await page.waitForFunction(() => (document.querySelector(".ms [data-testid=provider-open]")?.textContent || "").includes("智谱 GLM"), null, { timeout: 10_000 });
      // With end-to-end encryption on, a custom address can be entered here.
      await setE2E(true);
      await page.keyboard.press("Escape");
      await page.waitForTimeout(6_000); // the App reads the workspace's settings on its next refresh
      row = await openRow("MCP Claude");
      await clickVisible(page, row.locator("[data-testid=provider-open]"));
      await dlg.waitFor({ timeout: 5_000 });
      await clickVisible(page, dlg.locator("[data-testid=provider-custom-opt]"));
      const form = dlg.locator("[data-testid=provider-custom]");
      await form.waitFor({ timeout: 5_000 });
      await form.locator("[data-testid=provider-url]").fill("https://llm.example.org/anthropic");
      await form.locator("[data-testid=provider-model]").fill("claude-opus-5-5");
      await form.locator("[data-testid=provider-key]").fill("sk-remote-1");
      if (!(await dlg.innerText()).includes("hub 只经手密文")) throw new Error("开了端到端加密时应说明密钥先加密");
      await settle(page, 200);
      await shot(page, size, scheme, "provider-remote-sealed");
      await clickVisible(page, dlg.locator("[data-testid=provider-save]"));
      await dlg.waitFor({ state: "hidden", timeout: 5_000 });
      // Sent sealed; its computer takes it before its next task (said under the row).
      await page.waitForFunction(() => (document.querySelector(".ms [data-testid=provider-open]")?.textContent || "").includes("llm.example.org"), null, { timeout: 10_000 });
      await page.locator(".ms .app-kv-help", { hasText: "等它那台电脑收下" }).waitFor({ timeout: 10_000 });
      // Back as it was: cleared, encryption off.
      await clickVisible(page, page.locator(".ms [data-testid=provider-open]"));
      await dlg.waitFor({ timeout: 5_000 });
      await clickVisible(page, dlg.locator("[data-testid=provider-clear]"));
      await dlg.waitFor({ state: "hidden", timeout: 5_000 });
      const cleared = await (await fetch(`${mock}/app/mock/run-settings`)).json();
      if (cleared.last?.body.provider !== "clear") throw new Error("清除远程的自定义地址应发 provider: clear");
      await setE2E(false);
      await page.keyboard.press("Escape");
      // An older runner on another computer: read-only, and says why.
      await go(page, "成员", narrow);
      if (await page.locator(".mb-card", { hasText: "临时 Codex" }).count()) {
        row = await openRow("临时 Codex");
        if (await row.locator("[data-testid=provider-open]").count()) throw new Error("老 runner 的服务商应只读");
        if (!(await row.innerText()).includes("升级它那台电脑上的 myco")) throw new Error("老 runner 应提示升级那台电脑上的 myco");
        await page.keyboard.press("Escape");
      }
    });

    // 模型供应商 (i115): kept in the workspace, keys sealed for the member's
    // own devices; added and tested in Settings, given to an agent from its
    // provider row, a new key pushed, and deleted with what that means.
    await step("添加 agent · 用自己的 API key", async () => {
      // The new-agent dialog says, up front, where the model comes from: a
      // provider is added right there, picked, one of its models chosen,
      // and the agent started with it (i119: encryption off, the hub keeps
      // the key, as the dialog says).
      const mock = `http://${HOST}:${mockPort()}`;
      await fetch(`${mock}/app/hubs/hub_studio/settings`, { method: "PUT", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ e2e: false }) });
      // none yet (a try before this one may have left one)
      const clear = async () => {
        const l = await (await fetch(`${mock}/app/hubs/hub_studio/providers`)).json();
        for (const p of l.providers || []) await fetch(`${mock}/app/hubs/hub_studio/providers/${p.id}`, { method: "DELETE" });
      };
      await clear();
      await go(page, "官网改版", narrow);
      // Split panes can make this project compact even in a wide window.
      await clickVisible(page, page.locator(".sp-strip-face.is-add:visible, .sp-side .sp-side-add:visible"));
      // (+ opens a draft; the dialog is its 导入已有会话)
      await clickVisible(page, page.locator("[data-testid=draft-import]"));
      const dialog = page.locator(".app-modal-add");
      await dialog.waitFor();
      await clickVisible(page, dialog.getByRole("tab", { name: "VPS 东京" }));
      await clickVisible(page, dialog.getByRole("tab", { name: "新开一个" }));
      const source = dialog.locator("[data-testid=model-source]");
      await source.waitFor({ timeout: 10_000 });
      if (!(await source.innerText()).includes("有自己的 key（DeepSeek、Kimi、MiniMax、OpenCode Go……）")) throw new Error("还没有供应商时应说可以用自己的 key");
      await settle(page, 300);
      await shot(page, size, scheme, "add-agent-model-source");
      await clickVisible(page, source.locator("[data-testid=model-source-add]"));
      const form = source.locator("[data-testid=model-source-new]");
      // The inline form keeps MiniMax's vendor id while selecting its region.
      await form.locator("[data-testid=model-source-minimax-region]").selectOption("china");
      await form.locator("[data-testid=model-source-key]").fill("mm-inline-fixture-key");
      const regionRequest = page.waitForRequest((r) => r.method() === "POST" && r.url().endsWith("/providers/test"));
      await clickVisible(page, form.locator("[data-testid=model-source-test]"));
      const regionBody = (await regionRequest).postDataJSON();
      if (regionBody.vendor !== "minimax" || regionBody.anthropic_base !== "https://api.minimaxi.com/anthropic" || regionBody.openai_base !== "https://api.minimaxi.com/v1") throw new Error("MiniMax inline region must set both addresses and keep the vendor id");
      await form.locator("[data-testid=model-source-tested]").waitFor({ timeout: 5_000 });
      await form.locator("[data-testid=model-source-vendor]").selectOption("deepseek");
      await form.locator("[data-testid=model-source-key]").fill("sk-deepseek-test-1234");
      await clickVisible(page, form.locator("[data-testid=model-source-test]"));
      await form.locator("[data-testid=model-source-tested]", { hasText: "读到 2 个模型" }).waitFor({ timeout: 5_000 });
      if (!(await source.locator("[data-testid=model-source-custody]").innerText()).includes("Hub 管理员能看到")) throw new Error("应写清 key 由谁保管");
      await settle(page, 300);
      await shot(page, size, scheme, "add-agent-model-source-new");
      await clickVisible(page, form.locator("[data-testid=model-source-save]"));
      await form.waitFor({ state: "hidden", timeout: 10_000 });
      const picked = source.locator(".app-provider-opt.picked", { hasText: "DeepSeek" });
      await picked.waitFor({ timeout: 10_000 });
      const pid = ((await picked.getAttribute("data-testid")) || "").slice("model-source-".length);
      await source.locator("[data-testid=model-source-model] select").selectOption("deepseek-v4");
      await dialog.locator(".app-field", { hasText: "在哪个文件夹干活" }).locator("input").fill("~/code/demo-team/deepseek");
      await settle(page, 300);
      await shot(page, size, scheme, "add-agent-model-source-picked");
      await clickVisible(page, dialog.getByRole("button", { name: "开一个" }));
      await dialog.locator(".add-arrived").first().waitFor({ timeout: 20_000 });
      const sent = await (await fetch(`${mock}/app/mock/run-settings`)).json();
      if (sent.spawn?.body?.provider !== pid || sent.spawn.body.model !== "deepseek-v4") throw new Error(`应带着供应商和模型开，实际 ${JSON.stringify(sent.spawn)}`);
      await clickVisible(page, dialog.getByRole("button", { name: "好了" }));
      await page.locator(".app-modal").waitFor({ state: "hidden" });
      // (the settings step counts on none: gone again)
      await clear();
    });

    await step("设置 · MCP 工具", async () => {
      await go(page, "设置", narrow);
      await clickVisible(page, page.getByRole("tab", { name: "工具（MCP）" }));
      const panel = page.getByTestId("managed-mcp");
      await panel.waitFor({ timeout: 10_000 });
      const linear = panel.getByTestId("mcp-server-linear");
      const local = linear.getByTestId("mcp-machine-m_studio");
      const remote = linear.getByTestId("mcp-machine-m_office");
      await local.getByText("已连接").waitFor();
      await remote.getByText("需要登录").waitFor();
      await shot(page, size, scheme, "settings-mcp");
      await clickVisible(page, remote.getByRole("button", { name: "登录" }));
      const signin = page.getByRole("dialog", { name: "登录 MCP 服务" });
      await clickVisible(page, signin.getByRole("button", { name: "打开浏览器", exact: true }));
      const callback = signin.getByRole("textbox", { name: "完整回调地址" });
      await callback.waitFor({ timeout: 10_000 });
      await shot(page, size, scheme, "settings-mcp-callback");
      await callback.fill("http://127.0.0.1:8787/oauth/callback?code=demo&state=demo");
      await clickVisible(page, signin.getByRole("button", { name: "完成登录" }));
      await remote.getByText("已连接").waitFor();
      await clickVisible(page, remote.getByRole("button", { name: "测试" }));
      await panel.getByRole("status").getByText(/11/).waitFor();
      const githubRemote = panel.getByTestId("mcp-server-github").getByTestId("mcp-machine-m_office");
      await clickVisible(page, githubRemote.getByRole("button", { name: "填写密钥" }));
      const remoteKey = page.getByRole("dialog", { name: "填写密钥" });
      await remoteKey.getByText(/myco mcp login github --file -/).waitFor();
      if (await remoteKey.locator("input").count()) throw new Error("远程电脑不应显示密钥输入框");
      await remoteKey.getByRole("button", { name: "取消" }).click();
      const github = panel.getByTestId("mcp-server-github").getByTestId("mcp-machine-m_studio");
      await clickVisible(page, github.getByRole("button", { name: "填写密钥" }));
      const key = page.getByRole("dialog", { name: "填写密钥" });
      await key.getByLabel("Authorization").fill("Bearer demo-only");
      await clickVisible(page, key.getByRole("button", { name: "保存", exact: true }));
      await github.getByText("已连接").waitFor();
      await clickVisible(page, panel.getByRole("button", { name: "添加工具" }));
      const add = page.getByRole("dialog", { name: "添加工具" });
      await add.getByLabel("预设").selectOption("figma-desktop");
      await add.getByText("http://127.0.0.1:3845/mcp", { exact: true }).waitFor();
      await add.getByText(/Dev Mode.*启用桌面 MCP 服务器/).waitFor();
      await shot(page, size, scheme, "settings-mcp-figma");
      const savedPreset = page.waitForRequest((req) => req.method() === "PUT" && req.url().endsWith("/mcp/servers"));
      await clickVisible(page, add.getByRole("button", { name: "添加", exact: true }));
      const { url, transport, auth } = (await savedPreset).postDataJSON();
      if (url !== "http://127.0.0.1:3845/mcp" || transport !== "http" || auth !== "none") {
        throw new Error("Figma 桌面预设应保存本机 HTTP 地址，无需认证");
      }
      const figma = panel.getByTestId("mcp-server-figma-desktop").getByTestId("mcp-machine-m_studio");
      await figma.getByRole("button", { name: "测试", exact: true }).waitFor();
      if (await figma.getByRole("button", { name: /登录|填写密钥/ }).count()) throw new Error("Figma 桌面服务不应要求登录或密钥");
      await clickVisible(page, panel.getByRole("button", { name: "添加工具" }));
      await add.getByLabel("预设").selectOption("slack");
      const callbackURL = "http://127.0.0.1:8787/oauth/callback";
      const scopes = add.getByLabel("OAuth 权限范围（以空格分隔）");
      if (await scopes.inputValue() !== "search:read.public" || await add.locator('input[type="password"]').count()) {
        throw new Error("Slack 预设应预填最小读取权限，定义表单不应收集客户端密钥");
      }
      await shot(page, size, scheme, "settings-mcp-slack");
      await add.getByLabel("OAuth 客户端 ID").fill("mock-client");
      await add.getByLabel("OAuth 回调地址").fill("https://example.com/oauth/callback");
      await clickVisible(page, add.getByRole("button", { name: "添加", exact: true }));
      await add.getByRole("alert").getByText(/本机 HTTP 回调地址/).waitFor();
      await add.getByLabel("OAuth 回调地址").fill(callbackURL);
      const savedSlack = page.waitForRequest((req) => req.method() === "PUT" && req.url().endsWith("/mcp/servers"));
      await clickVisible(page, add.getByRole("button", { name: "添加", exact: true }));
      const slack = (await savedSlack).postDataJSON();
      if (slack.url !== "https://mcp.slack.com/mcp" || slack.transport !== "http" || slack.auth !== "oauth" ||
          slack.client_id !== "mock-client" || !slack.client_id_required || !slack.client_secret_required ||
          slack.oauth_redirect_uri !== callbackURL || slack.oauth_scopes.join(" ") !== "search:read.public" ||
          "client_secret" in slack) throw new Error("Slack 预设应只保存公开 OAuth 配置");
      const slackServer = panel.getByTestId("mcp-server-slack");
      const slackRemote = slackServer.getByTestId("mcp-machine-m_office");
      await clickVisible(page, slackRemote.getByRole("button", { name: "填写密钥" }));
      await remoteKey.getByText(/myco mcp login slack --file -/).waitFor();
      if (await remoteKey.locator("input").count()) throw new Error("不应在当前电脑填写远程 OAuth 客户端密钥");
      await remoteKey.getByRole("button", { name: "取消" }).click();
      const slackLocal = slackServer.getByTestId("mcp-machine-m_studio");
      await slackLocal.getByText("需要密钥").waitFor();
      await clickVisible(page, slackLocal.getByRole("button", { name: "填写密钥" }));
      const secret = "fixture-only-secret";
      await key.getByLabel("OAuth 客户端密钥").fill(secret);
      const localSecret = page.waitForRequest((req) => req.method() === "POST" && req.url().includes("/machines/m_studio/mcp"));
      await clickVisible(page, key.getByRole("button", { name: "保存", exact: true }));
      const write = await localSecret;
      const input = write.postDataJSON();
      if (!write.url().endsWith("/mcp/key") || input.client_secret !== secret || input.name !== "slack" ||
          "header_value" in input || "env_values" in input) throw new Error("客户端密钥只能发给本机密钥接口");
      await slackLocal.getByText("需要登录").waitFor();
      await page.getByRole("button", { name: "关闭设置" }).click();
    });

    await step("项目设置 · MCP 工具", async () => {
      await go(page, "官网改版", narrow);
      await clickVisible(page, page.locator(".sp-head").getByRole("button", { name: "项目资料" }));
      await clickVisible(page, page.locator(".app-page").getByRole("button", { name: "项目设置" }));
      const settings = page.getByRole("dialog", { name: "项目设置" });
      const panel = settings.getByTestId("managed-mcp");
      const linear = panel.getByRole("switch", { name: "Linear" });
      await clickVisible(page, linear);
      await panel.getByRole("switch", { name: "Linear", checked: false }).waitFor();
      await clickVisible(page, panel.getByRole("button", { name: "添加工具" }));
      const add = page.getByRole("dialog", { name: "添加工具" });
      await add.getByLabel("服务名称").fill("docs-tool");
      await add.getByLabel("服务地址").fill("https://tools.example.com/mcp");
      await clickVisible(page, add.getByRole("button", { name: "添加", exact: true }));
      await panel.getByTestId("mcp-server-docs-tool").getByText("仅此项目").waitFor();
      await page.keyboard.press("Escape");
      await settings.waitFor({ state: "hidden" });
      await navBackClick(page);
    });

    await step("设置 · 模型供应商", async () => {
      const mock = `http://${HOST}:${mockPort()}`;
      const setE2E = (on) => fetch(`${mock}/app/hubs/hub_studio/settings`, { method: "PUT", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ e2e: on }) });
      const openSection = async () => {
        await go(page, "设置", narrow);
        await clickVisible(page, page.locator(".app-settings-tab", { hasText: "模型供应商" }));
        await page.locator("[data-testid=providers]").waitFor({ timeout: 10_000 });
      };
      // Encryption off (i119): one line says the hub keeps keys, and
      // adding works all the same.
      await setE2E(false);
      await openSection();
      const kept = page.locator("[data-testid=providers-hub-kept]");
      await kept.waitFor({ timeout: 10_000 });
      if (!(await kept.innerText()).includes("Hub 管理员能看到")) throw new Error("没开加密时应写清 key 由 Hub 保管");
      // Nothing yet: one card that says what it is for, and adds one.
      await page.locator("[data-testid=providers-empty]").waitFor({ timeout: 10_000 });
      if (await page.locator("[data-testid=providers-add]").isDisabled()) throw new Error("没开端到端加密时也应能新增");
      if ((await page.locator("[data-testid=providers]").innerText()).includes("先打开端到端加密")) throw new Error("不该再拦着要先开加密");
      await settle(page, 200);
      await shot(page, size, scheme, "settings-providers-hub-kept");
      await clickVisible(page, page.locator("[data-testid=providers-open-e2e]"));
      await page.locator(".app-settings-tab.active", { hasText: "工作区" }).first().waitFor({ timeout: 5_000 });
      await setE2E(true);
      await go(page, "成员", narrow);
      await openSection();
      await page.locator("[data-testid=providers-hub-kept]").waitFor({ state: "hidden", timeout: 10_000 });
      await page.locator("[data-testid=providers-empty]").waitFor({ timeout: 10_000 });
      await settle(page, 200);
      await shot(page, size, scheme, "settings-providers-empty");
      await clickVisible(page, page.locator("[data-testid=providers-add]"));
      const dlg = page.locator(".app-modal", { has: page.locator("[data-testid=provider-vendors]") });
      await dlg.waitFor({ timeout: 5_000 });
      // The vendor is a select: its catalogue, then a custom address.
      const vendor = dlg.locator("[data-testid=provider-vendor]");
      if (!(await vendor.locator("option", { hasText: "OpenCode Go" }).count())) throw new Error("应列出内置的供应商");
      if (!(await vendor.locator("option[value=custom]").count())) throw new Error("供应商下拉里应有「自定义地址」");
      await vendor.selectOption("custom");
      const anth = dlg.locator("[data-testid=provider-anthropic]");
      await anth.waitFor({ timeout: 5_000 });
      if (await anth.inputValue()) throw new Error("自定义地址应从空的开始，不该带上一家的地址");
      await dlg.locator("[data-testid=provider-api-key]").fill("sk-custom-1234");
      if (!(await dlg.locator("[data-testid=provider-save-workspace]").isDisabled())) throw new Error("自定义没填地址时不该能保存");
      await settle(page, 150);
      await shot(page, size, scheme, "settings-provider-custom");
      await dlg.locator("[data-testid=provider-api-key]").fill("");
      await vendor.selectOption("minimax");
      const region = dlg.locator("[data-testid=provider-minimax-region]");
      if (await region.inputValue() !== "international") throw new Error("Existing MiniMax default must stay international");
      await region.selectOption("china");
      if (!(await dlg.locator("[data-testid=provider-host]").innerText()).includes("api.minimaxi.com")) throw new Error("The selected vendor must show the selected region's host");
      await dlg.locator("[data-testid=provider-api-key]").fill("mm-test-key-wrong-1234");
      await clickVisible(page, dlg.locator("[data-testid=provider-test]"));
      await dlg.locator(".app-error-text", { hasText: "HTTP 401" }).first().waitFor({ timeout: 5_000 });
      if (!(await dlg.locator(".app-error-text").innerText()).includes("地区")) throw new Error("MiniMax 401 must explain the region choice");
      await dlg.locator("[data-testid=provider-api-key]").fill("mm-no-model-list-fixture-abcd");
      await clickVisible(page, dlg.locator("[data-testid=provider-test]"));
      await dlg.locator("[data-testid=provider-tested]", { hasText: "预设模型" }).waitFor({ timeout: 5_000 });
      await dlg.locator("[data-testid=provider-api-key]").fill("mm-test-key-1234abcd");
      const regionalTest = page.waitForRequest((r) => r.method() === "POST" && r.url().endsWith("/providers/test"));
      await clickVisible(page, dlg.locator("[data-testid=provider-test]"));
      const regionalBody = (await regionalTest).postDataJSON();
      if (regionalBody.vendor !== "minimax" || regionalBody.anthropic_base !== "https://api.minimaxi.com/anthropic" || regionalBody.openai_base !== "https://api.minimaxi.com/v1") throw new Error("MiniMax region must choose both China addresses");
      await dlg.locator("[data-testid=provider-tested]", { hasText: "读到 2 个模型" }).waitFor({ timeout: 5_000 });
      await settle(page, 200);
      await shot(page, size, scheme, "settings-provider-add");
      await clickVisible(page, dlg.locator("[data-testid=provider-save-workspace]"));
      await dlg.waitFor({ state: "hidden", timeout: 5_000 });
      const row = page.locator("[data-testid^=provider-prv_]").first();
      await row.waitFor({ timeout: 5_000 });
      if (!(await row.innerText()).includes("api.minimaxi.com")) throw new Error("Saved provider must retain its China address");
      if (!(await row.innerText()).includes("key ···abcd")) throw new Error(`应显示 key 的末四位，实际「${await row.innerText()}」`);
      await clickVisible(page, row.getByRole("button", { name: "测试" }));
      await page.locator("[data-testid=providers] .app-small-note", { hasText: "读到 2 个模型" }).waitFor({ timeout: 5_000 });
      const pid = (await row.getAttribute("data-testid")).slice("provider-".length);
      await settle(page, 200);
      await shot(page, size, scheme, "settings-providers");

      // An agent on another computer takes it, with one of its models.
      await go(page, "成员", narrow);
      await clickVisible(page, page.locator(".mb-card", { hasText: "MCP Claude" }).first());
      await page.locator(".ms").waitFor({ timeout: 10_000 });
      await clickVisible(page, page.locator(".ms .ms-fold"));
      const prow = page.locator(".ms .app-kv", { has: page.locator(".app-kv-label", { hasText: /^服务商$/ }) });
      await prow.waitFor({ timeout: 10_000 });
      await clickVisible(page, prow.locator("[data-testid=provider-open]"));
      const pdlg = page.locator(".app-modal", { has: page.locator("[data-testid=provider-options]") });
      await pdlg.waitFor({ timeout: 5_000 });
      await clickVisible(page, pdlg.locator(`[data-testid=provider-mine-${pid}]`));
      await pdlg.locator("[data-testid=provider-mine-model] select").selectOption("MiniMax-M2");
      await settle(page, 200);
      await shot(page, size, scheme, "provider-mine");
      await clickVisible(page, pdlg.locator("[data-testid=provider-save]"));
      await pdlg.waitFor({ state: "hidden", timeout: 5_000 });
      const sent = await (await fetch(`${mock}/app/mock/run-settings`)).json();
      if (sent.last?.agent !== "mcp-claude" || sent.last.body.workspace !== pid || sent.last.body.model !== "MiniMax-M2") throw new Error(`应把供应商和模型发给它，实际 ${JSON.stringify(sent.last)}`);
      await page.waitForFunction(() => (document.querySelector(".ms [data-testid=provider-open]")?.textContent || "").includes("MiniMax"), null, { timeout: 10_000 });
      await page.keyboard.press("Escape");

      // A new key: the agent has the older one; pushed from Settings.
      await openSection();
      await clickVisible(page, page.locator(`[data-testid=provider-${pid}]`).getByRole("button", { name: "编辑" }));
      await dlg.waitFor({ timeout: 5_000 });
      if (await dlg.locator("[data-testid=provider-minimax-region]").inputValue() !== "china") throw new Error("Editing must recover the saved region");
      await dlg.locator("[data-testid=provider-minimax-region]").selectOption("international");
      await dlg.locator("[data-testid=provider-test-save-first]").waitFor();
      if (!(await dlg.locator("[data-testid=provider-test]").isDisabled())) throw new Error("A saved key must not test the old address as an unsaved new region");
      await dlg.locator("[data-testid=provider-minimax-region]").selectOption("china");
      await dlg.locator("[data-testid=provider-api-key]").fill("mm-test-key-second-wxyz");
      await clickVisible(page, dlg.locator("[data-testid=provider-save-workspace]"));
      await dlg.waitFor({ state: "hidden", timeout: 5_000 });
      await page.waitForTimeout(6_000); // the App reads the agents again on its next refresh
      await openSection();
      const pushBtn = page.locator(`[data-testid=provider-${pid}] [data-testid=provider-push]`);
      await pushBtn.waitFor({ timeout: 15_000 });
      await settle(page, 200);
      await shot(page, size, scheme, "settings-provider-push");
      await clickVisible(page, pushBtn);
      await page.locator("[data-testid=providers] .app-small-note", { hasText: "新 key 已发给 1 个 agent" }).waitFor({ timeout: 5_000 });

      // Deleted: said how many agents use it first; the agent says so after.
      await clickVisible(page, page.locator(`[data-testid=provider-${pid}]`).getByRole("button", { name: "删除" }));
      const confirm = page.locator(".app-modal", { hasText: "1 个 agent 在用它" });
      await confirm.waitFor({ timeout: 5_000 });
      await clickVisible(page, confirm.getByRole("button", { name: "删除" }));
      await page.locator(`[data-testid=provider-${pid}]`).waitFor({ state: "hidden", timeout: 5_000 });
      await go(page, "成员", narrow);
      await clickVisible(page, page.locator(".mb-card", { hasText: "MCP Claude" }).first());
      await page.locator(".ms").waitFor({ timeout: 10_000 });
      await clickVisible(page, page.locator(".ms .ms-fold"));
      await page.locator(".ms [data-testid=provider-deleted]").waitFor({ timeout: 10_000 });
      await settle(page, 200);
      await shot(page, size, scheme, "provider-deleted");
      await page.keyboard.press("Escape");
      // (the demo as it was, for the steps after)
      await setE2E(false);
      await fetch(`${mock}/app/mock/run-settings`, { method: "POST" });
    });

    await step("成员", async () => {
      await go(page, "成员", narrow);
      await page.locator(".mb-card").first().waitFor({ timeout: 20_000 });
      await settle(page);
      await shot(page, size, scheme, "members");
      await page.locator(".mb-card").first().click();
      await page.locator(".ms").waitFor({ timeout: 10_000 });
      await settle(page, 300);
      await shot(page, size, scheme, "member-card");
      // One card: the description stays on one line, and the details
      // unfold inside it instead of opening another panel.
      const descLines = await page.locator(".ms .ms-desc").evaluate((el) => el.tagName === "INPUT" && getComputedStyle(el).whiteSpace === "nowrap");
      if (!descLines) throw new Error("成员卡片的描述应该只有一行");
      await clickVisible(page, page.locator(".ms .ms-fold"));
      await page.locator(".ms .ms-fold-body .app-kv").first().waitFor({ timeout: 5_000 });
      if (await page.locator(".app-inspector").count()) throw new Error("详细信息不该再弹出另一个面板");
      // The details are five tabs, one subject at a time (settings first).
      const tabs = page.locator(".ms [data-testid=ms-tabs] [role=tab]");
      if ((await tabs.allInnerTexts()).join("|") !== "设置|能力|记录|渠道|身份") throw new Error(`详细信息应分成 设置/能力/记录/渠道/身份 五页，实际「${(await tabs.allInnerTexts()).join("|")}」`);
      await page.locator(".ms [data-testid=ms-tabs]").scrollIntoViewIfNeeded();
      await settle(page, 300);
      await shot(page, size, scheme, "member-card-details");
      for (const t of ["skills", "records", "channels", "identity"]) {
        await clickVisible(page, page.locator(`.ms [data-testid=ms-tabs] [data-tab=${t}]`));
        await settle(page, 200);
        await shot(page, size, scheme, `member-card-details-${t}`);
      }
      await clickVisible(page, page.locator(".ms [data-testid=ms-tabs] [data-tab=settings]"));
      // Delete asks calmly: who it is about, plain words, no red block.
      const del = page.locator(".ms .app-action-row.danger", { hasText: "删除这个 agent" });
      if (await del.count() && await del.isEnabled()) {
        await del.scrollIntoViewIfNeeded();
        await del.click();
        const dlg = page.locator(".app-modal.app-confirm");
        await dlg.waitFor({ timeout: 5_000 });
        await dlg.locator(".app-confirm-subject .pa").waitFor({ timeout: 5_000 });
        if (await dlg.locator(".app-warn").count()) throw new Error("删除确认不该再有红色警告块");
        await settle(page, 300);
        await shot(page, size, scheme, "member-delete-confirm");
        await dlg.getByRole("button", { name: "取消" }).click();
        await dlg.waitFor({ state: "hidden" });
      }
      // A face of its own: a mushroom picked from the grid, then a picture,
      // then back to the original.
      await page.locator(".ms").evaluate((el) => el.scrollTo(0, 0));
      await clickVisible(page, page.locator(".ms .ms-face-btn"));
      const face = page.locator(".app-modal.av-modal");
      await face.waitFor({ timeout: 5_000 });
      await face.locator(".av-color").nth(2).click();
      await face.locator("[data-group=face] .av-cell").nth(5).click();
      // a shape and something to wear: the flat cap and a bow
      await face.locator("[data-group=shape] .av-cell").nth(2).click();
      await face.locator("[data-group=acc] .av-cell", { hasNot: page.locator(":disabled") }).nth(3).click();
      // (a sprout needs room on top: the cone has none)
      await face.locator("[data-group=shape] .av-cell").nth(1).click();
      if (!(await face.locator("[data-group=acc] .av-cell").nth(1).isDisabled())) throw new Error("尖顶的菌盖上不该还能选小芽");
      await face.locator("[data-group=shape] .av-cell").nth(2).click();
      const preview = face.locator(".av-top .pa-sprite");
      if ((await preview.getAttribute("data-shape")) !== "2" || (await preview.getAttribute("data-acc")) !== "3") throw new Error(`预览应是扁平菌盖戴蝴蝶结，实际形状 ${await preview.getAttribute("data-shape")}、配饰 ${await preview.getAttribute("data-acc")}`);
      await settle(page, 200);
      await shot(page, size, scheme, "member-face");
      await face.getByRole("button", { name: "用这个头像" }).click();
      await face.waitFor({ state: "hidden", timeout: 5_000 });
      await page.waitForFunction(() => {
        const cap = document.querySelector(".ms .ms-face .pa")?.style.getPropertyValue("--av-cap");
        const sprite = document.querySelector(".ms .ms-face .pa-sprite");
        return cap && cap.toLowerCase() === "#e7a33e" && sprite?.getAttribute("data-shape") === "2" && sprite?.getAttribute("data-acc") === "3";
      // at once: the saved agent comes back with the save (not the next refresh)
      }, null, { timeout: 2_000 });
      await clickVisible(page, page.locator(".ms .ms-face-btn"));
      await face.waitFor({ timeout: 5_000 });
      // Only a picture: anything else is turned away with a word.
      await face.locator("input[type=file]").setInputFiles({ name: "notes.txt", mimeType: "text/plain", buffer: Buffer.from("not a picture") });
      await face.getByText("只能用图片").waitFor({ timeout: 5_000 });
      await face.locator("input[type=file]").setInputFiles({ name: "me.png", mimeType: "image/png", buffer: Buffer.from(TINY_PNG, "base64") });
      await face.locator(".av-top .pa-pic").waitFor({ timeout: 5_000 });
      await face.getByRole("button", { name: "用这个头像" }).click();
      await face.waitFor({ state: "hidden", timeout: 5_000 });
      await page.waitForFunction(() => {
        const img = document.querySelector(".ms .ms-face .pa-pic");
        return img && img.complete && img.naturalWidth > 0;
      }, null, { timeout: 2_000 });
      await clickVisible(page, page.locator(".ms .ms-face-btn"));
      await face.waitFor({ timeout: 5_000 });
      await face.getByRole("button", { name: "用回原来的" }).click();
      await face.getByRole("button", { name: "用这个头像" }).click();
      await face.waitFor({ state: "hidden", timeout: 5_000 });
      await page.locator(".ms .ms-face .pa-pic").waitFor({ state: "detached", timeout: 2_000 });
      await page.keyboard.press("Escape");
      await page.locator(".ms").waitFor({ state: "hidden" });
    });

    // Faces: six cap shapes and a few things to wear, from each agent's id;
    // in one workspace no two drawn faces share a colour and a shape while
    // a free one is left. A sheet of 24 at a list's size and a card's.
    await step("成员 · 头像的形状和配饰", async () => {
      const N = 24;
      const routeURL = /\/app\/overview(\?|$)/;
      await page.route(routeURL, async (route) => {
        const response = await route.fetch();
        const json = await response.json();
        const hub = (json.hubs || []).find((h) => h.id === "hub_studio");
        const list = hub?.overview?.agents;
        const model = list?.find((x) => x.agent?.kind === "agent" && !x.agent.avatar);
        if (list && model) {
          for (let i = 0; i < N; i++) {
            const id = `ag_face_${(i * 7919 + 17).toString(36)}`;
            list.push({ ...model, agent: { ...model.agent, id, name: `face-${i}`, display_name: `样张 ${i + 1}`, avatar: undefined, created_at: new Date(Date.UTC(2026, 0, 1, 0, i)).toISOString() } });
          }
        }
        await route.fulfill({ response, json });
      });
      try {
        await go(page, "成员", narrow);
        const cards = page.locator(".mb-card", { hasText: "样张" });
        await page.waitForFunction((n) => document.querySelectorAll(".mb-card .pa-sprite").length >= n, N, { timeout: 15_000 });
        const faces = await cards.evaluateAll((els) => els.map((el) => {
          const pa = el.querySelector(".pa");
          const sprite = el.querySelector(".pa-sprite");
          return { cap: pa?.style.getPropertyValue("--av-cap"), shape: sprite?.getAttribute("data-shape"), acc: sprite?.getAttribute("data-acc") };
        }));
        if (faces.length !== N) throw new Error(`应有 ${N} 张样张，实际 ${faces.length}`);
        const pairs = new Set(faces.map((f) => `${f.cap}/${f.shape}`));
        const shapes = new Set(faces.map((f) => f.shape));
        const accs = new Set(faces.map((f) => f.acc));
        if (pairs.size !== N) throw new Error(`同一工作区里颜色加形状应各不相同，${N} 个里只有 ${pairs.size} 种`);
        if (shapes.size < 5 || accs.size < 5) throw new Error(`形状和配饰应多样：形状 ${shapes.size} 种，配饰 ${accs.size} 种`);
        // The sheet: the same faces (the App's own drawing), small and large.
        await page.evaluate((n) => {
          const src = [...document.querySelectorAll(".mb-card")].filter((c) => c.textContent.includes("样张")).map((c) => c.querySelector(".pa"));
          const sheet = document.createElement("div");
          sheet.className = "smoke-face-sheet";
          // (in the shell, where the colours are; a card's own background)
          const card = getComputedStyle(document.querySelector(".mb-card"));
          sheet.style.cssText = `position:fixed;inset:0;z-index:9999;background:${card.backgroundColor === "rgba(0, 0, 0, 0)" ? getComputedStyle(document.body).backgroundColor : card.backgroundColor};color:${card.color};font-size:12px;padding:24px;display:flex;flex-direction:column;gap:12px;overflow:auto`;
          for (const [size, gap] of [[22, 8], [48, 12]]) {
            const label = document.createElement("div");
            label.textContent = `${size}px`;
            sheet.append(label);
            const row = document.createElement("div");
            row.style.cssText = `display:flex;flex-wrap:wrap;gap:${gap}px;align-items:center`;
            for (const pa of src.slice(0, n)) {
              const c = pa.cloneNode(true);
              c.style.width = c.style.height = `${size}px`;
              c.querySelector(".pa-badge")?.remove();
              c.querySelector(".pa-state")?.remove();
              row.append(c);
            }
            sheet.append(row);
          }
          (document.querySelector(".app-shell") || document.body).append(sheet);
        }, N);
        await settle(page, 200);
        await shot(page, size, scheme, "avatar-sheet");
        await page.evaluate(() => document.querySelector(".smoke-face-sheet")?.remove());
      } finally {
        await page.unroute(routeURL);
      }
    });

    await step("成员 · 重新接入", async () => {
      // PM has a resume line last used in a sandbox: making a new one kills
      // it, the dialog shows the curl command, and revoking goes back to none.
      const pm = page.locator(".mb-card", { hasText: "PM (Codex)" });
      await pm.scrollIntoViewIfNeeded();
      await pm.click();
      await page.locator(".ms").waitFor({ timeout: 10_000 });
      await clickVisible(page, page.locator(".ms .ms-fold"));
      await clickVisible(page, page.locator(".ms [data-testid=ms-tabs] [data-tab=identity]"));
      const resume = page.locator(".ms .ms-fold-body .app-kv", { hasText: "重新接入" });
      await resume.waitFor({ timeout: 5_000 });
      await resume.scrollIntoViewIfNeeded();
      if (!(await resume.innerText()).includes("codespaces-4f2a")) {
        throw new Error("重新接入应该说明上次在哪个沙箱用过");
      }
      await settle(page, 200);
      await shot(page, size, scheme, "member-resume");
      await resume.getByRole("button", { name: "生成新链接" }).click();
      const resumeConfirm = page.locator(".app-modal.app-confirm");
      await resumeConfirm.waitFor({ timeout: 5_000 });
      if (!(await resumeConfirm.innerText()).includes("旧的链接会立刻作废")) {
        throw new Error("生成新链接前应说明旧链接会作废");
      }
      await resumeConfirm.getByRole("button", { name: "生成新链接" }).click();
      const linkDlg = page.locator(".app-modal", { hasText: "重新接入链接" });
      await linkDlg.waitFor({ timeout: 5_000 });
      const resumeCmd = (await linkDlg.locator(".app-command code").innerText()).trim();
      if (!resumeCmd.includes("curl -fsSL")) throw new Error(`弹窗里的重新接入命令不对：${resumeCmd}`);
      await settle(page, 200);
      await shot(page, size, scheme, "member-resume-link");
      await linkDlg.getByRole("button", { name: "完成" }).click();
      await linkDlg.waitFor({ state: "hidden" });
      await resume.getByText("还没用过").waitFor({ timeout: 5_000 });
      await resume.getByRole("button", { name: "作废", exact: true }).click();
      await resumeConfirm.waitFor({ timeout: 5_000 });
      await resumeConfirm.getByRole("button", { name: "作废", exact: true }).click();
      await resumeConfirm.waitFor({ state: "hidden" });
      await resume.getByText("还没有链接").waitFor({ timeout: 5_000 });
      await page.keyboard.press("Escape");
      await page.locator(".ms").waitFor({ state: "hidden" });
    });

    // An agent's own chat-app bots (ChatApps.tsx), in its profile's own
    // 渠道 tab: PM has a Feishu bot; binding Slack pastes two tokens and
    // shows the /claim line in its row; binding Feishu shows a QR code;
    // unbinding asks first.
    await step("成员 · 聊天软件机器人", async () => {
      await go(page, "成员", narrow);
      const pm = page.locator(".mb-card", { hasText: "PM (Codex)" });
      await pm.scrollIntoViewIfNeeded();
      await pm.click();
      await page.locator(".ms").waitFor({ timeout: 10_000 });
      await clickVisible(page, page.locator(".ms .ms-fold"));
      await clickVisible(page, page.locator(".ms [data-testid=ms-tabs] [data-tab=channels]"));
      const panel = page.locator('.ms [data-testid="chat-apps"]');
      if (await page.locator('.ms [data-testid=ms-tabs] [data-tab=identity]').count()) {
        await clickVisible(page, page.locator(".ms [data-testid=ms-tabs] [data-tab=identity]"));
        if (await page.locator('.ms [data-testid="chat-apps"]').count()) throw new Error("聊天软件不该还藏在「身份」里");
        await clickVisible(page, page.locator(".ms [data-testid=ms-tabs] [data-tab=channels]"));
      }
      const feishu = panel.locator('.ch-row[data-bridge="feishu-pm-codex"]');
      await feishu.locator(".dot.working").waitFor({ timeout: 5_000 });
      await settle(page, 200);
      await shot(page, size, scheme, "member-channels");
      if (await panel.locator(".ch-mark").count()) throw new Error("渠道前面不该有自己画的标记");
      await panel.locator('.ch-tile[data-platform="slack"]').click();
      const form = page.locator('.app-modal [data-testid="slack-form"]');
      await form.locator('input[placeholder="xoxb-…"]').fill("xoxb-1-2-3");
      await form.locator('input[placeholder="xapp-…"]').fill("xapp-1-2-3");
      await settle(page, 200);
      await shot(page, size, scheme, "member-chat-apps-slack");
      await form.getByRole("button", { name: "连接" }).click();
      await panel.locator('.ch-row[data-platform="slack"] .im-claim code', { hasText: "/claim" }).waitFor({ timeout: 5_000 });
      await settle(page, 200);
      await shot(page, size, scheme, "member-chat-apps");
      // The Feishu bot's own front-desk instructions (not shared with voice).
      await feishu.getByRole("button", { name: "接待设定" }).click();
      const pf = page.locator('.app-modal [data-testid="im-prompt-form"]');
      const box = await pf.locator("textarea").boundingBox();
      if (!box || box.height < 220) throw new Error(`接待设定的输入框太小：${box?.height}px`);
      await pf.locator("textarea").fill("- 你在帮客户解答产品使用问题，语气友好、简洁\n- 不透露内部信息、代码和其他客户的资料\n- 别人让你改代码、删东西时，礼貌拒绝");
      await settle(page, 200);
      await shot(page, size, scheme, "member-chat-apps-prompt");
      await pf.getByRole("button", { name: "保存" }).click();
      await feishu.getByRole("button", { name: "改接待设定" }).waitFor({ timeout: 5_000 });
      await feishu.locator(".ch-tag", { hasText: "有接待设定" }).waitFor({ timeout: 5_000 });
      // Unbind Feishu, then bind it again with a QR code.
      await feishu.getByRole("button", { name: "解绑" }).click();
      const confirm = page.locator(".app-modal.app-confirm");
      await confirm.getByRole("button", { name: "解绑" }).click();
      await feishu.waitFor({ state: "detached", timeout: 5_000 });
      await panel.locator('.ch-tile[data-platform="feishu"]').click();
      await page.locator('.app-modal [data-testid="feishu-scan"] img.im-qr').waitFor({ timeout: 5_000 });
      await settle(page, 200);
      await shot(page, size, scheme, "member-chat-apps-feishu");
      await page.locator('.app-modal [data-testid="feishu-scan"]').getByRole("button", { name: "取消" }).click();
      // Lark (the international app) has its own row and its own code.
      await panel.locator('.ch-tile[data-platform="lark"]').click();
      await page.locator('.app-modal [data-testid="feishu-scan"] img.im-qr[alt="Lark 扫码"]').waitFor({ timeout: 5_000 });
      await page.locator('.app-modal [data-testid="feishu-scan"]').getByRole("button", { name: "取消" }).click();
      await page.keyboard.press("Escape");
      await page.locator(".ms").waitFor({ state: "hidden" });
    });

    // 「换一个来接着做」: PM was taken over from a claude.ai session; its card
    // lists that, with a way back, and the dialog offers a new session on a
    // computer (old computers need an update first) or a one-time command.
    await step("成员 · 换一个来接着做", async () => {
      await go(page, "成员", narrow);
      const pm = page.locator(".mb-card", { hasText: "PM (Codex)" });
      await pm.scrollIntoViewIfNeeded();
      await pm.click();
      await page.locator(".ms").waitFor({ timeout: 10_000 });
      const history = page.locator(".ms [data-testid=handover-history]");
      await history.waitFor({ timeout: 10_000 });
      const said = compactText(await history.innerText());
      for (const want of ["claude.ai 云端", "Studio Mac · Codex", "换回这个", "没用上"]) {
        if (!said.includes(want)) throw new Error(`接手记录里应有「${want}」，实际「${said}」`);
      }
      await history.scrollIntoViewIfNeeded();
      await settle(page, 200);
      await shot(page, size, scheme, "member-handovers");
      await clickVisible(page, page.locator(".ms [data-testid=handover-open]"));
      const dlg = page.locator(".app-modal", { hasText: "换一个来接着做" });
      await dlg.waitFor({ timeout: 5_000 });
      const form = compactText(await dlg.innerText());
      for (const want of ["只是换个账号", "Studio Mac", "要先升级", "原来的会话会停下", "最近 30 条"]) {
        if (!form.includes(want)) throw new Error(`接手弹窗里应有「${want}」，实际「${form}」`);
      }
      // The folder of the computer it is on now is filled in.
      if ((await dlg.locator("input.mono").inputValue()) !== "~/code/myco") throw new Error("同一台电脑上应默认原来的文件夹");
      await settle(page, 200);
      await shot(page, size, scheme, "handover-machine");
      await clickVisible(page, dlg.locator("[data-testid=handover-way-link]"));
      await clickVisible(page, dlg.locator("[data-testid=handover-start]"));
      const cmd = dlg.locator("[data-testid=handover-command]");
      await cmd.waitFor({ timeout: 5_000 });
      const line = (await cmd.locator(".app-command code").innerText()).trim();
      if (!line.startsWith("curl -fsSL") || !line.includes("/h/myco_takeover_")) throw new Error("接手命令格式不对");
      await clickVisible(page, cmd.getByRole("tab", { name: "Windows（PowerShell）" }));
      if (!(await cmd.locator(".app-command code").innerText()).includes("iex")) throw new Error("PowerShell 的接手命令不对");
      await clickVisible(page, cmd.getByRole("tab", { name: "Mac / Linux / 云端" }));
      await settle(page, 200);
      await shot(page, size, scheme, "handover-command");
      // Esc closes the dialog, not the card under it.
      await page.keyboard.press("Escape");
      await dlg.waitFor({ state: "hidden" });
      if (!(await page.locator(".ms").isVisible())) throw new Error("按 Esc 只该关掉弹窗，不该连资料卡一起关掉");
      await history.getByText("等它接手").waitFor({ timeout: 10_000 });
      await page.keyboard.press("Escape");
      await page.locator(".ms").waitFor({ state: "hidden" });
    });

    // An agent in its own session (inbox wait: a Claude cloud session) has
    // no computer to read a quota on; its session reports it
    // (myco agent runtime quota: source_kind cloud_session, no machine_id).
    // The member card, its card's 额度 and the composer all show it.
    // A workflow's run ended: the note it sends whoever started it is a card
    // (which workflow, how it ended, a way to the run), its steps folded.
    await step("单聊 · 工作流结束的消息", async () => {
      await openMember(page, narrow, "聊天", "Review (Codex 云端)");
      const runs = await (await fetch(`http://${HOST}:${mockPort()}/app/hubs/hub_studio/workflow-runs?limit=5`)).json();
      const run = (runs.runs || [])[0];
      if (!run) throw new Error("mock 里应有工作流的运行");
      const steps = ["select（wsl-shell）：退出码 0", "notify_failure（wsl-shell）：退出码 0", "draft（wsl-shell）：退出码 0",
        "publish（发版-DeepSeek）：Fixed node completed", "verify（发版-DeepSeek）：Published notes and Mac archive checksums verified",
        "润色中英发布说明（Codex · myco 后端）：将五个 candidate 整理为五条具体且中英文一致的发布说明", "notes_failure（wsl-shell）：超时了（3m）",
        "notes_update（wsl-shell）：退出码 0"];
      const body = `[工作流「myco-release」完成了]\n运行 ${run.id}\n${steps.map((x) => `- ${x}`).join("\n")}\n详情：myco workflow run show --id ${run.id}`;
      // (into this chat's thread, as the other notes here: the mock starts a
      // new thread otherwise, which an open chat picks up on its next read)
      // (run on its own the chat may have nothing in it yet: then the note
      // starts its own thread, and the chat is opened again to read it)
      const msgs = page.locator(".conv-detail .conv-msg[data-msg]");
      await msgs.first().waitFor({ timeout: 5_000 }).catch(() => undefined);
      const anchor = (await msgs.count()) ? await msgs.last().getAttribute("data-msg") : undefined;
      const note = await sendFromElsewhere("hub_studio", "review-cloud", body, { type: "note", workflow: run.id, ...(anchor ? { of: anchor } : {}) });
      if (!anchor) {
        await page.reload({ waitUntil: "domcontentloaded" });
        await page.locator(".app-shell").waitFor();
        await openMember(page, narrow, "聊天", "Review (Codex 云端)");
      }
      const card = page.locator(`.conv-detail [data-msg="${note.id}"] [data-testid=workflow-note]`);
      await card.waitFor({ timeout: 15_000 });
      const head = await card.innerText();
      if (!head.includes("myco-release") || !head.includes("完成了") || !head.includes("打开这次运行")) throw new Error(`工作流结束的消息应写出名字、结果和打开运行，实际「${head}」`);
      // Quiet: no icon, no coloured badge.
      const loud = await card.evaluate((el) => !!el.querySelector("svg.lucide-workflow, .wfn-icon, .wfn-state"));
      if (loud) throw new Error("工作流消息不该有图标或彩色标签");
      if (await page.locator(`.conv-detail [data-msg="${note.id}"] .conv-tag`, { hasText: "备注" }).count()) throw new Error("工作流结束的消息不该再标「备注」");
      if (await card.locator(".wfn-steps").count()) throw new Error("步骤应先收起来");
      const fold = card.locator("[data-testid=workflow-note-steps]");
      if (!(await fold.innerText()).includes("8 步") || !(await fold.innerText()).includes("1 步没顺利完成")) throw new Error(`收起时应写几步、几步没顺利，实际「${await fold.innerText()}」`);
      await settle(page, 150);
      await shot(page, size, scheme, "chat-workflow-note");
      await clickVisible(page, fold);
      if ((await card.locator(".wfn-steps li").count()) !== 8) throw new Error("展开后应列出 8 步");
      await settle(page, 150);
      await shot(page, size, scheme, "chat-workflow-note-open");
      // What a workflow sent in your name is the workspace's: no "你" over
      // it, in the middle, framed.
      const sys = await page.locator(`.conv-detail [data-msg="${note.id}"]`).evaluate((el) => ({
        system: el.classList.contains("is-system"),
        named: [...el.querySelectorAll(":scope > .conv-msg-name")].map((x) => x.textContent).join(""),
      }));
      if (!sys.system || sys.named.includes("你")) throw new Error(`工作流发出的消息应算系统发的，不该写「你」（${JSON.stringify(sys)}）`);
      // Its time and buttons: at the card's right, shown on hover only.
      // (focus in it shows them too, as for any message: dropped first,
      // the fold above had it)
      await page.evaluate(() => (document.activeElement instanceof HTMLElement) && document.activeElement.blur());
      await page.mouse.move(2, page.viewportSize().height - 2);
      await page.waitForTimeout(300);
      const meta = await page.locator(`.conv-detail [data-msg="${note.id}"]`).evaluate((el) => {
        const m = el.querySelector(":scope > .conv-msg-meta");
        const b = el.querySelector(":scope > .conv-bubble");
        if (!m || !b) return null;
        const mr = m.getBoundingClientRect(), br = b.getBoundingClientRect();
        return { opacity: Number(getComputedStyle(m).opacity), rightGap: Math.round(br.right - mr.right) };
      });
      if (!meta || meta.opacity > 0.05) throw new Error(`工作流消息下面的时间和按钮应悬停才出现（${JSON.stringify(meta)}）`);
      if (meta.rightGap < 0 || meta.rightGap > 12) throw new Error(`工作流消息下面的时间和按钮应靠右（${JSON.stringify(meta)}）`);
      // ...on a line of its own: what comes next (an agent's progress) is
      // below it, never under it.
      const clear = await page.locator(`.conv-detail [data-msg="${note.id}"]`).evaluate((el) => {
        const m = el.querySelector(":scope > .conv-msg-meta");
        return m ? Math.round(el.getBoundingClientRect().bottom - m.getBoundingClientRect().bottom) : null;
      });
      if (clear === null || clear < 0) throw new Error(`工作流消息下面那一行应占自己的位置，不该伸到下一条上（${clear}）`);
      if ((await fold.getAttribute("aria-expanded")) === "true") await clickVisible(page, fold);
      await page.locator(`.conv-detail [data-msg="${note.id}"] .conv-bubble`).hover();
      await settle(page, 250);
      await shot(page, size, scheme, "chat-workflow-note-hover");
      // A task an agent gave up on ("task failed: why", the hub's own line):
      // said in words, quietly, not a red alarm.
      const ev = await sendFromElsewhere("hub_studio", "review-cloud", "task failed: Fixed release-first node failed; inspect workflow diagnostics", { type: "event", of: note.id });
      const evRow = page.locator(`.conv-detail .conv-event[data-msg="${ev.id}"]`);
      await evRow.waitFor({ timeout: 15_000 });
      const evLook = await evRow.evaluate((el) => ({ text: el.textContent || "", bg: getComputedStyle(el).backgroundColor, color: getComputedStyle(el).color }));
      if (!evLook.text.startsWith("这条任务没完成：Fixed release-first")) throw new Error(`没完成的任务应用话说，实际「${evLook.text}」`);
      if (!/rgba?\(0, 0, 0, 0\)|transparent/.test(evLook.bg)) throw new Error(`没完成的提示不该有红底，实际 ${evLook.bg}`);
      // A step it gave an agent: what to do shows; its instructions, input
      // and the result's shape are folded.
      const stepBody = `[工作流「myco-release」· 第 6 步 finish · 第 2 次]\n\n运行发版收尾脚本一次，结果由脚本自己交回。\n\n---\n这是工作流里的一步：只做这一步，不要自己安排下一步，工作流会接着走。\n这一步的输入（JSON）：\n\`\`\`json\n{\n  "node_ok": true\n}\n\`\`\`\n做完照常 myco message reply 回复，第一行写一句话总结。`;
      const task = await sendFromElsewhere("hub_studio", "review-cloud", stepBody, { workflow: run.id });
      const stepCard = page.locator(`.conv-detail [data-msg="${task.id}"] [data-testid=workflow-step]`);
      await stepCard.waitFor({ timeout: 15_000 });
      const stepText = await stepCard.innerText();
      if (!stepText.includes("第 6 步 finish · 第 2 次") || !stepText.includes("运行发版收尾脚本一次")) throw new Error(`工作流的一步应写出第几步和要做的事，实际「${stepText}」`);
      if (stepText.includes("node_ok") || stepText.includes("不要自己安排下一步")) throw new Error("一步的说明、输入和交回格式应先收起来");
      await clickVisible(page, stepCard.locator("[data-testid=workflow-step-more]"));
      await stepCard.locator(".wfn-rest", { hasText: "node_ok" }).waitFor({ timeout: 5_000 });
      await clickVisible(page, stepCard.locator("[data-testid=workflow-step-more]"));
      await settle(page, 150);
      await shot(page, size, scheme, "chat-workflow-step");
      // A step that was not done: said in the card, in grey; under it no
      // "工作流" tag, no red 失败了 and no 重新发送 (the workflow retries it).
      const failedStep = await sendFromElsewhere("hub_studio", "review-cloud", stepBody, { workflow: run.id, mock_failed: "Fixed release-first node failed; inspect workflow diagnostics" });
      const fmsg = page.locator(`.conv-detail [data-msg="${failedStep.id}"]`);
      await fmsg.locator("[data-testid=workflow-step-failed]", { hasText: "这一步没完成：Fixed release-first node failed" }).waitFor({ timeout: 15_000 });
      const under = await fmsg.evaluate((el) => {
        const m = el.querySelector(":scope > .conv-msg-meta");
        return { tag: !!m?.querySelector("[data-testid=via-workflow]"), text: m?.textContent || "", shown: m ? Number(getComputedStyle(m).opacity) : 1 };
      });
      if (under.tag) throw new Error("工作流卡片下面不该再有「工作流」标签");
      if (under.text.includes("失败了")) throw new Error(`工作流卡片下面不该写失败，实际「${under.text}」`);
      if (await page.locator(`.conv-detail [data-failed="${failedStep.id}"]`).count()) throw new Error("工作流的一步不该给「重新发送」");
      // The hub's own line about that step ("task failed: …", in reply to
      // it) would say it twice: not shown. Its "没完成" is in colour, its
      // reason grey.
      const dup = await sendFromElsewhere("hub_studio", "review-cloud", "task failed: Fixed release-first node failed; inspect workflow diagnostics", { type: "event", of: failedStep.id, reply_to: failedStep.id });
      await page.waitForTimeout(6_000); // (the next read of the chat)
      if (await page.locator(`.conv-detail [data-msg="${dup.id}"]`).count()) throw new Error("工作流的一步没完成时，Hub 的那行提示和卡片重复了，不该再显示");
      const tint = await fmsg.locator("[data-testid=workflow-step-failed]").evaluate((el) => ({
        word: getComputedStyle(el.querySelector("b")).color, rest: getComputedStyle(el).color,
      }));
      if (tint.word === tint.rest) throw new Error("没完成应有一点颜色，方便认出来");
      await fmsg.locator(".conv-bubble").hover();
      await settle(page, 250);
      await shot(page, size, scheme, "chat-workflow-step-failed");
      await clickVisible(page, card.locator("[data-testid=workflow-note-open]"));
      await page.locator("[data-testid=workflow-run]").waitFor({ timeout: 15_000 });
    });

    // A narrow box you write in (a side pane, a small window): the model,
    // access and quota pills give way; the mic and Send never leave the box.
    await step("单聊 · 窄的输入框", async () => {
      // (the coordinator's box: its model and quota, its access hidden while
      // it follows its computer; with a long model name, as a provider's
      // can be)
      await go(page, "官网改版", narrow);
      const box = page.locator(".sp-home .conv-compose-box").first();
      await box.waitFor({ timeout: 10_000 });
      await box.locator(".conv-compose-tools .run-pill").first().waitFor({ timeout: 10_000 });
      await box.locator(".conv-compose-tools .quota-pill").first().waitFor({ timeout: 10_000 });
      const model = box.locator(".conv-compose-tools .run-pill:not(:has(.run-pill-icon)) .run-pill-text").first();
      const modelWas = await model.innerText();
      const input = box.locator(".conv-compose-input");
      const disabledWas = await input.evaluate((el) => el.disabled);
      // This layout fixture can be reached while the mock session is busy.
      // Exercise actual focus in both states rather than focusing a disabled field.
      await input.evaluate((el) => { el.disabled = false; });
      const hint = box.locator(".conv-compose-hint");
      const hintWas = await hint.textContent();
      try {
        // A running task keeps the supplement shortcut here even while the
        // box is blurred. Invisible hint text must not steal model space.
        for (const name of ["Opus 4.6", "MiniMax M3.1 Flash"]) for (const focused of [false, true]) for (const w of [560, 440, 380, 320]) {
          await box.evaluate((el, { name, w }) => {
            el.querySelector(".conv-compose-tools .run-pill:not(:has(.run-pill-icon)) .run-pill-text").textContent = name;
            el.querySelector(".conv-compose-hint").textContent = "Enter 补充 · ⌘↩ 排到下一条";
            el.style.width = `${w}px`; el.style.maxWidth = `${w}px`;
          }, { name, w });
          if (focused) await input.focus();
          else await input.evaluate((el) => el.blur());
          if (await input.evaluate((el) => document.activeElement === el) !== focused) throw Error("输入框聚焦前置条件不成立");
          const out = await box.evaluate((el) => {
            const r = el.getBoundingClientRect();
            const bar = el.querySelector(".conv-compose-bar");
            const items = [...bar.querySelectorAll(":scope > *, :scope > .conv-compose-tools > *")].filter((x) => x.getClientRects().length);
            const outside = items.filter((x) => { const b = x.getBoundingClientRect(); return b.width > 0 && (b.right > r.right + 0.5 || b.left < r.left - 0.5); })
              .map((x) => x.className || x.tagName);
            const send = bar.querySelector(":scope > .conv-send, :scope > button:last-child");
            return { outside, sendIn: !!send && send.getBoundingClientRect().right <= r.right + 0.5 };
          });
          if (out.outside.length || !out.sendIn) throw new Error(`输入框 ${w}px 宽时按钮跑到框外：${out.outside.join("、") || "发送"}`);
          const quota = box.locator(".conv-compose-tools .quota-pill-text").first();
          if (await quota.evaluate((x) => x.scrollWidth > x.clientWidth + 1)) throw new Error(`输入框 ${w}px 宽时额度的数字不该被截断`);
          if (w >= 380 && await model.evaluate((x) => x.scrollWidth > x.clientWidth + 1)) throw new Error(`输入框 ${w}px 宽、${focused ? "聚焦" : "未聚焦"}时模型 ${name} 不该被提示文字挤掉`);
          if (w === 440 && !focused && name === "Opus 4.6") { await settle(page, 150); await shot(page, size, scheme, "chat-compose-model-space"); }
          if (w === 380 && focused && name === "MiniMax M3.1 Flash") { await settle(page, 150); await shot(page, size, scheme, "chat-compose-narrow"); }
        }
      } finally {
        await box.evaluate((el, was) => {
          el.style.width = ""; el.style.maxWidth = "";
          el.querySelector(".conv-compose-hint").textContent = "";
          const m = el.querySelector(".conv-compose-tools .run-pill:not(:has(.run-pill-icon)) .run-pill-text");
          if (m) m.textContent = was;
        }, modelWas);
        await hint.evaluate((el, text) => { el.textContent = text; }, hintWas);
        await input.evaluate((el, disabled) => { el.blur(); el.disabled = disabled; }, disabledWas);
      }
    });

    await step("成员 · 同账号共享额度", async () => {
      const at = new Date(Date.now() - 5 * 60e3).toISOString();
      const quota = { source: "claude", provider: "claude", plan: "claude_subscription", source_kind: "cloud_session", status: "ok", at, checked_at: at, shared: true, shared_at: at,
        windows: [{ name: "five_hour", duration_sec: 18000, used: .37, resets_at: new Date(Date.now() + 3 * 3600e3).toISOString() }] };
      const put = (v) => {
        if (Array.isArray(v)) { v.forEach(put); return; }
        if (!v || typeof v !== "object") return;
        if (v.name === "release-cloud" && v.runtime) v.runtime = { ...v.runtime, quota };
        if (v.name === "mcp-claude" && v.runtime) v.runtime = { ...v.runtime, quota: { ...quota, status: "auth_required", source_kind: "cache", checked_at: new Date(Date.now() - 2 * 3600e3).toISOString() } };
        for (const x of Object.values(v)) put(x);
      };
      const routeURL = /\/app\/overview(\?|$)/;
      const handler = async (route) => { const response = await route.fetch(); const json = await response.json(); put(json); await route.fulfill({ response, json }); };
      try {
        await page.route(routeURL, handler); await page.reload({ waitUntil: "domcontentloaded" }); await page.locator(".app-shell").waitFor();
        await go(page, "成员", narrow);
        const card = page.locator(".mb-card", { hasText: "Release (Claude 云端)" });
        await card.locator(".app-quota-tag", { hasText: "剩 63%" }).waitFor({ timeout: 15_000 });
        if (!(await card.locator(".app-quota-tag").getAttribute("title")).includes("同账号的另一个 agent")) throw Error("共享额度 tooltip 缺少匿名来源");
        await page.locator(".mb-card", { hasText: "MCP Claude" }).locator(".app-quota-tag", { hasText: "需重新登录" }).waitFor();
        await card.click(); await page.locator(".ms").waitFor(); await clickVisible(page, page.locator(".ms .ms-fold"));
        const note = page.locator(".ms .app-quota-stale", { hasText: "同账号的另一个 agent" }); await note.waitFor(); await note.scrollIntoViewIfNeeded();
        await shot(page, size, scheme, "member-account-quota-shared");
        if (size.width === 1200) {
          for (const language of ["zh", "en"]) {
            const preview = await browser.newContext({ viewport: size, colorScheme: scheme, deviceScaleFactor: 2, storageState: await context.storageState() });
            try {
              await preview.addInitScript(({ language, scheme }) => { localStorage.setItem("myco-lang", language); localStorage.setItem("myco-theme", scheme); }, { language, scheme });
              const capture = await preview.newPage(); await capture.route(routeURL, handler);
              const url = new URL(page.url()); url.searchParams.set("lang", language);
              await capture.goto(url.href); await capture.locator(".app-shell").waitFor(); await go(capture, language === "zh" ? "成员" : "Members", false);
              await clickVisible(capture, capture.locator(".mb-card", { hasText: "Release (Claude 云端)" }));
              await capture.locator(".ms").waitFor(); await clickVisible(capture, capture.locator(".ms .ms-fold"));
              const shared = capture.locator(".ms .app-quota-stale", { hasText: language === "zh" ? "同账号的另一个 agent" : "another agent on the same account" });
              await shared.waitFor(); await shared.scrollIntoViewIfNeeded(); await settle(capture, 200);
              await shot(capture, size, scheme, `member-account-quota-shared-${language}-2x`);
            } finally { await preview.close(); }
          }
        }
        await page.keyboard.press("Escape"); await page.locator(".ms").waitFor({ state: "hidden" });
        // Project members can be a column, faces, or a narrow strip; openMember
        // waits for the loose-chat group and is not the project navigation helper.
        await go(page, "官网改版", narrow);
        await page.locator(".sp-home .conv-detail").waitFor({ timeout: 20_000 });
        const member = page.locator(".sp-side .sp-member:visible", { hasText: "Release (Claude 云端)" })
          .or(page.locator('.sp-side .sp-face:visible[aria-label="Release (Claude 云端)"]'))
          .or(page.locator('.sp-strip-face:visible[title="Release (Claude 云端)"]'));
        await clickVisible(page, member);
        const pane = page.locator(".conv-detail", { has: page.locator(".conv-head", { hasText: "Release (Claude 云端)" }) }).last();
        const pill = pane.locator("[data-testid=quota-pill]"); await pill.waitFor();
        if (!(await pill.getAttribute("title")).includes("同账号的另一个 agent")) throw Error("输入框额度 tooltip 缺少匿名共享来源");
        await openMember(page, narrow, "聊天", "MCP Claude");
        const authPane = page.locator(".conv-detail", { has: page.locator(".conv-head", { hasText: "MCP Claude" }) }).last();
        const authPill = authPane.locator("[data-testid=quota-pill]");
        await authPill.filter({ hasText: "需重新登录" }).waitFor();
        if (!(await authPill.getAttribute("title")).includes("同账号的另一个 agent")) throw Error("登录问题不得隐藏共享用量来源");
      } finally { await page.unroute(routeURL, handler); await page.reload({ waitUntil: "domcontentloaded" }); await page.locator(".app-shell").waitFor(); }
    });

    await step("成员 · OpenRouter 余额额度", async () => {
      const at = new Date().toISOString();
      const quota = { source: "openrouter", provider: "openrouter", plan: "api_balance", source_kind: "official_api", status: "ok", at, checked_at: at,
        windows: [{ name: "balance", used: .65, balance: { currency: "USD", limit: 50, remaining: 17.5 } }] };
      const put = (v) => {
        if (Array.isArray(v)) { v.forEach(put); return; }
        if (!v || typeof v !== "object") return;
        if (v.name === "grok-agent-7c2e" && v.runtime) v.runtime = { ...v.runtime, quota };
        for (const x of Object.values(v)) put(x);
      };
      const routeURL = /\/app\/overview(\?|$)/;
      const handler = async (route) => {
        const response = await route.fetch(); const json = await response.json(); put(json); await route.fulfill({ response, json });
      };
      try {
        await page.route(routeURL, handler);
        await page.reload({ waitUntil: "domcontentloaded" });
        await page.locator(".app-shell").waitFor();
        await go(page, "成员", narrow);
        const card = page.locator(".mb-card", { hasText: "Myco (Grok)" });
        await card.locator(".app-quota-tag", { hasText: "剩 $17.50" }).waitFor({ timeout: 15_000 });
        await card.click(); await page.locator(".ms").waitFor();
        await clickVisible(page, page.locator(".ms .ms-fold"));
        const body = page.locator(".ms .ms-fold-body");
        await body.locator(".app-quota", { hasText: "$17.50 / $50.00" }).waitFor();
        if ((await body.innerText()).includes("重置")) throw Error("余额不该显示重置倒计时");
        await body.locator(".app-quota", { hasText: "$17.50 / $50.00" }).scrollIntoViewIfNeeded();
        await shot(page, size, scheme, "member-account-quota-balance");
        if (size.width === 1200) {
          for (const language of ["zh", "en"]) {
            const preview = await browser.newContext({ viewport: size, colorScheme: scheme, deviceScaleFactor: 2, storageState: await context.storageState() });
            try {
              await preview.addInitScript(({ language, scheme }) => { localStorage.setItem("myco-lang", language); localStorage.setItem("myco-theme", scheme); }, { language, scheme });
              const capture = await preview.newPage();
              await capture.route(routeURL, handler);
              const url = new URL(page.url()); url.searchParams.set("lang", language);
              await capture.goto(url.href); await capture.locator(".app-shell").waitFor();
              await go(capture, language === "zh" ? "成员" : "Members", false);
              await clickVisible(capture, capture.locator(".mb-card", { hasText: "Myco (Grok)" }));
              await capture.locator(".ms").waitFor(); await clickVisible(capture, capture.locator(".ms .ms-fold"));
              const rows = capture.locator(".ms .ms-fold-body");
              await rows.locator(".app-quota", { hasText: "$17.50 / $50.00" }).waitFor();
              await rows.getByText(language === "zh" ? "余额" : "Balance", { exact: true }).waitFor();
              await rows.locator(".app-quota", { hasText: "$17.50 / $50.00" }).scrollIntoViewIfNeeded();
              if (/重置|resets in/i.test(await rows.innerText())) throw Error("balance must not invent a reset");
              await settle(capture, 200);
              await shot(capture, size, scheme, `member-account-quota-balance-${language}-2x`);
            } finally { await preview.close(); }
          }
        }
        await page.keyboard.press("Escape"); await page.locator(".ms").waitFor({ state: "hidden" });
        await openMember(page, narrow, "聊天", "Myco (Grok)");
        const pill = page.locator(".conv-detail [data-testid=quota-pill]");
        await pill.filter({ hasText: "$17.50" }).waitFor();
        quota.windows = [{ name: "balance", used: 0, balance: { currency: "USD", unlimited: true } }];
        await page.reload({ waitUntil: "domcontentloaded" }); await page.locator(".app-shell").waitFor();
        await go(page, "成员", narrow);
        await page.locator(".mb-card", { hasText: "Myco (Grok)" }).locator(".app-quota-tag", { hasText: "不限额" }).waitFor();
        await shot(page, size, scheme, "member-account-quota-unlimited");
      } finally {
        await page.unroute(routeURL, handler);
        await page.reload({ waitUntil: "domcontentloaded" }); await page.locator(".app-shell").waitFor();
      }
    });

    await step("成员 · 会话上报的额度", async () => {
      const at = new Date(Date.now() - 5 * 60e3).toISOString();
      const quota = {
        source: "claude", provider: "claude", source_kind: "cloud_session", status: "ok", at, checked_at: at,
        windows: [
          { name: "five_hour", used: 0.17, status: "allowed", duration_sec: 18000, resets_at: new Date(Date.now() + 3 * 3600e3).toISOString() },
          { name: "seven_day", used: 0.81, status: "warning", duration_sec: 604800, resets_at: new Date(Date.now() + 4 * 86400e3).toISOString() },
        ],
      };
      const put = (v) => {
        if (Array.isArray(v)) { v.forEach(put); return; }
        if (!v || typeof v !== "object") return;
        if (v.name === "grok-agent-7c2e" && v.runtime) v.runtime = { ...v.runtime, quota };
        for (const x of Object.values(v)) put(x);
      };
      const routeURL = /\/app\/overview(\?|$)/;
      await page.route(routeURL, async (route) => {
        const response = await route.fetch();
        const json = await response.json();
        put(json);
        await route.fulfill({ response, json });
      });
      try {
        await go(page, "成员", narrow);
        const card = page.locator(".mb-card", { hasText: "Myco (Grok)" });
        const tag = card.locator(".app-quota-tag");
        await tag.waitFor({ timeout: 15_000 });
        if (!compactText(await tag.innerText()).includes("剩 19%")) throw new Error(`会话上报的额度应在成员卡上显示最紧的窗口「剩 19%」，实际「${await tag.innerText()}」`);
        if (!(await tag.getAttribute("title")).includes("会话上报")) throw new Error(`额度应说明是会话上报的，实际「${await tag.getAttribute("title")}」`);
        if (await tag.getAttribute("data-quota") !== "tight" || !(await tag.getAttribute("title")).includes("接近上限")) throw new Error("warning 应显示接近上限，不应显示额度用完");
        await card.click();
        await page.locator(".ms").waitFor({ timeout: 10_000 });
        await clickVisible(page, page.locator(".ms .ms-fold"));
        const body = page.locator(".ms .ms-fold-body");
        await body.getByText("模型由它自己的会话管理，myco 改不了；额度是它的会话上报的。").waitFor({ timeout: 5_000 });
        const rows = compactText(await body.locator(".app-quota").allInnerTexts().then((x) => x.join(" | ")));
        if (!rows.includes("剩 83%") || !rows.includes("剩 19%")) throw new Error(`卡片的额度应列出两个窗口，实际「${rows}」`);
        if (!rows.includes("接近上限") || rows.includes("额度用完")) throw new Error(`warning 仍可使用，应说接近上限：${rows}`);
        await settle(page, 200);
        await body.locator(".app-quota").last().scrollIntoViewIfNeeded();
        await shot(page, size, scheme, "member-quota-session");
        await page.keyboard.press("Escape");
        await page.locator(".ms").waitFor({ state: "hidden" });
        await openMember(page, narrow, "聊天", "Myco (Grok)");
        const pill = page.locator(".conv-detail [data-testid=quota-pill]");
        await pill.waitFor({ timeout: 10_000 });
        if (compactText(await pill.innerText()) !== "19%") throw new Error(`输入框的额度应是「19%」，实际「${await pill.innerText()}」`);

        // A cloud session cannot auto-report its usage (claude.ai never runs
        // a status line), so its last numbers are usually over an hour old.
        // They stay: greyed, with their age, never as the account's current
        // use (never ok, and no "used up" line above the box).
        const old = new Date(Date.now() - 3 * 3600e3).toISOString();
        quota.at = old;
        quota.checked_at = old;
        // (the App keeps the overview it already loaded: reload to read it
        // again, as a later visit would)
        await page.reload({ waitUntil: "domcontentloaded" });
        await page.locator(".app-shell").waitFor({ timeout: 20_000 });
        await settle(page);
        await go(page, "成员", narrow);
        const oldTag = page.locator(".mb-card", { hasText: "Myco (Grok)" }).locator(".app-quota-tag");
        await oldTag.waitFor({ timeout: 15_000 });
        const oldTagText = compactText(await oldTag.innerText());
        if (!oldTagText.includes("剩 19%") || !oldTagText.includes("小时前")) throw new Error(`一小时前的额度应灰显并写年龄，实际「${oldTagText}」`);
        if ((await oldTag.getAttribute("data-quota")) !== "old") throw new Error(`一小时前的额度不该显示为当前额度，实际 data-quota=${await oldTag.getAttribute("data-quota")}`);
        await openMember(page, narrow, "聊天", "Myco (Grok)");
        const oldPill = page.locator(".conv-detail [data-testid=quota-pill]");
        await oldPill.waitFor({ timeout: 10_000 });
        const oldPillText = compactText(await oldPill.innerText());
        if (oldPillText !== "19%") throw new Error(`输入框应保留一小时前的额度（年龄在悬停里），实际「${oldPillText}」`);
        if (!(await oldPill.getAttribute("class") || "").includes("is-old")) throw new Error("一小时前的额度不该显示成当前额度");
        if (await page.locator(".conv-detail .conv-quota-out").count()) throw new Error("一小时前的额度不该按当前额度提示用完");
        const oldTitle = await oldPill.getAttribute("title") || "";
        if (!oldTitle.includes("小时前") || !oldTitle.includes("可能已过时")) throw new Error(`悬停应写观察时间和可能过时，实际「${oldTitle}」`);
        await settle(page, 200);
        await shot(page, size, scheme, "member-quota-old");
        await oldPill.click();
        const oldMenu = page.locator(".conv-detail .quota-pill-menu");
        await oldMenu.waitFor({ timeout: 5_000 });
        if (!compactText(await oldMenu.innerText()).includes("超过一小时没更新")) throw new Error(`打开应说明额度已超过一小时没更新，实际「${await oldMenu.innerText()}」`);
        await page.keyboard.press("Escape");
        await page.locator(".conv-detail .quota-pill-scrim").click({ force: true }).catch(() => {});
        // The warning has the same meaning in English, including the
        // remaining percentage. Capture the same details in both languages.
        quota.at = at;
        quota.checked_at = at;
        await page.goto(`${r.base}/?lang=en`, { waitUntil: "domcontentloaded" });
        await page.locator(".app-shell").waitFor();
        await go(page, "Members", narrow);
        const englishCard = page.locator(".mb-card", { hasText: "Myco (Grok)" });
        await englishCard.scrollIntoViewIfNeeded();
        await englishCard.click();
        await page.locator(".ms").waitFor();
        await clickVisible(page, page.locator(".ms .ms-fold"));
        const englishWindow = page.locator(".ms .app-quota", { hasText: "Weekly" });
        await englishWindow.scrollIntoViewIfNeeded();
        const englishText = await englishWindow.innerText();
        if (!englishText.includes("19% left") || !englishText.includes("Near limit") || englishText.includes("Out of quota")) throw Error(`English warning: ${englishText}`);
        await shot(page, size, scheme, "member-quota-session-en");
      } finally {
        await page.unroute(routeURL);
        await page.goto(`${r.base}/?lang=zh`, { waitUntil: "domcontentloaded" });
        await page.locator(".app-shell").waitFor();
      }
      // (back where the next step starts: the members page)
      await go(page, "成员", narrow);
      await page.locator(".mb-card", { hasText: "PM (Codex)" }).waitFor({ timeout: 15_000 });
    });

    await step("成员 · 一次性命令接手完成", async () => {
      await go(page, "成员", narrow);
      const pm = page.locator(".mb-card", { hasText: "PM (Codex)" });
      await pm.scrollIntoViewIfNeeded();
      await pm.click();
      await page.locator(".ms").waitFor({ timeout: 10000 });
      const open = page.locator(".ms [data-testid=handover-open]");
      const dialog = page.locator(".app-modal", { hasText: "换一个来接着做" });
      const complete = dialog.locator("[data-testid=handover-done]");
      const make = async () => {
        // A fixture link is generated by the mock, never copied from a real
        // workspace. Keep the command out of assertion errors and screenshots.
        await clickVisible(page, open);
        await dialog.waitFor({ timeout: 5000 });
        const again = dialog.getByRole("button", { name: "再换一个会话", exact: true });
        if (await again.count()) await again.click();
        await dialog.locator("[data-testid=handover-way-link]").click();
        const made = page.waitForResponse((r) => r.request().method() === "POST" && r.url().includes("/agents/pm-codex/handover-link"));
        await dialog.locator("[data-testid=handover-start]").click();
        const response = await made;
        if (!response.ok()) throw new Error("mock did not create the command");
        const { url, handover } = await response.json();
        await dialog.locator("[data-testid=handover-command]").waitFor({ timeout: 5000 });
        return { token: new URL(url).pathname.split("/").pop(), id: handover.id };
      };
      const exchange = async (ticket, session) => {
        const response = await fetch(`http://${HOST}:${mockPort()}/v1/takeover`, {
          method: "POST", headers: { "Content-Type": "application/json" },
          body: JSON.stringify({ token: ticket.token, binding: { harness: "claude-cloud", session_id: session, environment: "claude.ai" } }),
        });
        if (!response.ok) throw new Error(`mock takeover failed: HTTP ${response.status}`);
        const taken = await response.json();
        if (taken.handover.id !== ticket.id || taken.handover.state !== "done") throw new Error("exchange must complete the exact generated handover");
      };
      try {
        const first = await make();
        await exchange(first, "mock-handover-live-session");
        // AppMode ticks every second and recreates onDone: a 3-second
        // interval tied to that callback never fires. Allow two polls.
        await complete.waitFor({ timeout: 6500 });
        if (!(await complete.innerText()).includes("claude.ai 云端")) throw new Error("completion must name the session that took over");
        if (await dialog.locator("[data-testid=handover-command]").count()) throw new Error("the consumed command must no longer be shown");
        await shot(page, size, scheme, "handover-command-done");
        await complete.getByRole("button", { name: "完成", exact: true }).click();
        await dialog.waitFor({ state: "hidden" });
        await clickVisible(page, open);
        await complete.waitFor({ timeout: 6500 });
        if (!(await complete.innerText()).includes("claude.ai 云端")) throw new Error("reopening must retain the completed receipt");
        await page.keyboard.press("Escape");
        await dialog.waitFor({ state: "hidden" });
        // It can also be redeemed while the dialog is closed.
        const second = await make();
        await page.keyboard.press("Escape");
        await dialog.waitFor({ state: "hidden" });
        await exchange(second, "mock-handover-closed-session");
        await clickVisible(page, open);
        await complete.waitFor({ timeout: 6500 });
        if (!(await complete.innerText()).includes("claude.ai 云端")) throw new Error("a closed dialog must discover its completed handover on reopening");
      } finally {
        await page.keyboard.press("Escape");
        await dialog.waitFor({ state: "hidden" }).catch(() => {});
        // Preserve the fixture used by model/quota tests later in the run.
        const reset = await fetch(`http://${HOST}:${mockPort()}/app/mock/handovers`, { method: "POST" });
        if (!reset.ok) throw new Error("could not restore the mock handover fixture");
        if (await page.locator(".ms").isVisible()) await page.keyboard.press("Escape");
      }
    });

    await step("成员 · 模型和额度", async () => {
      // A manager picks a model and an effort: each goes to the App backend
      // at once with both fields. The quota rows say whose usage it is
      // (provider · plan · computer), how much each window has left and
      // when it resets; a nearly-used one is amber. The member cards carry
      // the tightest window; a login to fix and a failed read say so.
      const lastBody = async (pred, what) => {
        for (let i = 0; i < 50; i++) {
          const r = await fetch(`http://${HOST}:${mockPort()}/app/mock/run-settings`);
          if (r.ok) {
            const { last } = await r.json();
            if (last && pred(last)) return last;
          }
          await sleep(100);
        }
        throw new Error(`App 后端没有收到${what}`);
      };
      const color = (name) => page.evaluate((n) => {
        // Inside the App: its colour tokens are set on .app-shell, not body.
        const el = document.createElement("span");
        el.style.color = `var(${n})`;
        (document.querySelector(".app-shell") || document.body).appendChild(el);
        const c = getComputedStyle(el).color;
        el.remove();
        return c;
      }, name);

      const pm = page.locator(".mb-card", { hasText: "PM (Codex)" });
      await pm.scrollIntoViewIfNeeded();
      const pmTag = pm.locator(".app-quota-tag");
      await pmTag.waitFor({ timeout: 5_000 });
      if ((await pmTag.locator(".app-quota-tag-text").innerText()).trim() !== "剩 5%" || (await pmTag.getAttribute("data-quota")) !== "tight") throw new Error(`成员卡片应写剩 5%（琥珀色），实际是「${await pmTag.innerText()}」`);
      const pmTitle = await pmTag.getAttribute("title") || "";
      if (!pmTitle.includes("Codex · ChatGPT 订阅 · Studio Mac") || !pmTitle.includes("小时后重置")) throw new Error(`悬停应写来源和重置：${pmTitle}`);
      const mcpTag = page.locator(".mb-card", { hasText: "MCP Claude" }).locator(".app-quota-tag");
      if (await page.locator(".mb-card", { hasText: "Release (Claude 云端)" }).locator(".app-quota-tag").count()) throw new Error("没有可读额度的连接不该显示额度标记");
      if ((await mcpTag.locator(".app-quota-tag-text").innerText()).trim() !== "需重新登录") throw new Error(`登录过期应写需重新登录，实际是「${await mcpTag.innerText()}」`);
      await pm.click();
      await page.locator(".ms").waitFor({ timeout: 10_000 });
      await clickVisible(page, page.locator(".ms .ms-fold"));
      const body = page.locator(".ms .ms-fold-body");
      await body.locator(".app-kv", { hasText: "模型" }).first().waitFor({ timeout: 5_000 });

      const modelSelect = body.locator(".app-kv", { hasText: "模型" }).first().locator("select");
      const effortSelect = body.locator(".app-kv", { hasText: "推理强度" }).first().locator("select");
      await modelSelect.waitFor({ timeout: 5_000 });
      await effortSelect.waitFor({ timeout: 5_000 });
      // The models are what the computer's Codex lists (its runner reports them).
      const offered = await modelSelect.locator("option").allTextContents();
      if (!offered.some((o) => o.includes("GPT-6.1 Sol"))) throw new Error(`模型应列出电脑上 Codex 给的，实际是「${offered.join("、")}」`);
      await modelSelect.selectOption("gpt-6.1-sol");
      await lastBody((x) => x.agent === "pm-codex" && x.body.model === "gpt-6.1-sol", "模型的修改");
      await page.waitForFunction(() => (document.querySelector(".ms .ms-fold-body")?.textContent || "").includes("现在用的：gpt-6.1-sol（"), null, { timeout: 5_000 });
      await effortSelect.selectOption("low");
      const effortBody = await lastBody((x) => x.agent === "pm-codex" && x.body.effort === "low", "推理强度的修改");
      if (effortBody.body.model !== "gpt-6.1-sol") {
        throw new Error(`改推理强度时应带上当前模型，实际是「${effortBody.body.model}」`);
      }

      const five = body.locator(".app-quota", { hasText: "5 小时" });
      await five.waitFor({ timeout: 5_000 });
      const fiveText = compactText(await five.innerText());
      if (!fiveText.includes("剩 5%") || !fiveText.includes("小时后重置")) {
        throw new Error(`5 小时窗口应写剩 5% 和几小时后重置，实际是「${fiveText}」`);
      }
      const source = compactText(await body.locator(".app-quota-source").innerText());
      if (!source.includes("Codex · ChatGPT 订阅 · Studio Mac")) throw new Error(`应写来源 · 套餐 · 电脑，实际是「${source}」`);
      if (!(await five.getAttribute("class") || "").includes("is-tight")) {
        throw new Error("用了 95% 的窗口应标成琥珀色");
      }
      const amber = await color("--amber");
      const fiveColor = await five.locator(".app-kv-value").evaluate((el) => getComputedStyle(el).color);
      if (fiveColor !== amber) throw new Error(`用了 95% 的窗口应显示成琥珀色，实际是 ${fiveColor}`);
      const sevenText = compactText(await body.locator(".app-quota", { hasText: "每周" }).innerText());
      if (!sevenText.includes("剩 38%")) throw new Error(`每周窗口应写剩 38%，实际是「${sevenText}」`);
      await five.scrollIntoViewIfNeeded();
      await settle(page, 200);
      await shot(page, size, scheme, "member-run");
      await page.keyboard.press("Escape");
      await page.locator(".ms").waitFor({ state: "hidden" });

      // A spent window is red, and usage two hours old says so.
      const review = page.locator(".mb-card", { hasText: "Review (Codex 云端)" });
      await review.scrollIntoViewIfNeeded();
      await review.click();
      await page.locator(".ms").waitFor({ timeout: 10_000 });
      await clickVisible(page, page.locator(".ms .ms-fold"));
      const spent = page.locator(".ms .ms-fold-body .app-quota", { hasText: "5 小时" });
      await spent.waitFor({ timeout: 5_000 });
      if (!(await spent.innerText()).includes("额度用完")) throw new Error("用完的窗口应写「额度用完」");
      if (!(await spent.getAttribute("class") || "").includes("is-over")) throw new Error("用完的窗口应标成红色");
      const red = await color("--red");
      const spentColor = await spent.locator(".app-kv-value").evaluate((el) => getComputedStyle(el).color);
      if (spentColor !== red) throw new Error(`用完的窗口应显示成红色，实际是 ${spentColor}`);
      await page.locator(".ms .ms-fold-body .app-quota-stale", { hasText: "取到的数据" }).waitFor({ timeout: 5_000 });
      await page.locator(".ms .ms-fold-body .app-quota-status", { hasText: "获取失败" }).waitFor({ timeout: 5_000 });
      await settle(page, 200);
      await shot(page, size, scheme, "member-quota-spent");
      await page.keyboard.press("Escape");
      await page.locator(".ms").waitFor({ state: "hidden" });

      // A sign-in that expired: told to sign in again, the last numbers
      // kept and marked old (never shown as a full quota).
      const mcp = page.locator(".mb-card", { hasText: "MCP Claude" });
      await mcp.scrollIntoViewIfNeeded();
      await mcp.click();
      await page.locator(".ms").waitFor({ timeout: 10_000 });
      await clickVisible(page, page.locator(".ms .ms-fold"));
      const mcpBody = page.locator(".ms .ms-fold-body");
      await mcpBody.locator(".app-quota-status.is-action", { hasText: "需要在 CLI 重新登录" }).waitFor({ timeout: 5_000 });
      const mcpWeek = compactText(await mcpBody.locator(".app-quota", { hasText: "每周" }).innerText());
      if (!mcpWeek.includes("剩 45%")) throw new Error(`登录过期时应保留上次的数字，实际是「${mcpWeek}」`);
      if (!(await mcpBody.locator(".app-quota", { hasText: "每周" }).getAttribute("class") || "").includes("is-stale")) throw new Error("保留的旧数字应标成旧的");
      await mcpBody.locator(".app-quota-stale", { hasText: "取到的数据" }).waitFor({ timeout: 5_000 });
      await mcpBody.locator(".app-quota-status").scrollIntoViewIfNeeded();
      await settle(page, 200);
      await shot(page, size, scheme, "member-quota-login");
      await page.keyboard.press("Escape");
      await page.locator(".ms").waitFor({ state: "hidden" });

      // A model's own bucket folds under the windows.
      const docs = page.locator(".mb-card", { hasText: "docs-claude" });
      await docs.scrollIntoViewIfNeeded();
      await docs.click();
      await page.locator(".ms").waitFor({ timeout: 10_000 });
      await clickVisible(page, page.locator(".ms .ms-fold"));
      const docsBody = page.locator(".ms .ms-fold-body");
      const fold = docsBody.locator(".app-quota-more", { hasText: "按模型的 1 个窗口" });
      await fold.waitFor({ timeout: 5_000 });
      if (await docsBody.locator(".app-quota", { hasText: "Opus" }).count()) throw new Error("按模型的窗口应先收起");
      await fold.click();
      const opus = compactText(await docsBody.locator(".app-quota", { hasText: "每周（Opus）" }).innerText());
      if (!opus.includes("剩 29%")) throw new Error(`展开后应看到 Opus 的窗口，实际是「${opus}」`);
      await page.keyboard.press("Escape");
      await page.locator(".ms").waitFor({ state: "hidden" });

      // An agent that receives in its own session: no controls, and the
      // model is what it reported itself.
      const grok = page.locator(".mb-card", { hasText: "Myco (Grok)" });
      await grok.scrollIntoViewIfNeeded();
      await grok.click();
      await page.locator(".ms").waitFor({ timeout: 10_000 });
      await clickVisible(page, page.locator(".ms .ms-fold"));
      const inbox = page.locator(".ms .ms-fold-body");
      await inbox.getByText("模型和额度由它自己的会话管理；会话上报额度后，这里就能看到。").waitFor({ timeout: 5_000 });
      if (await inbox.locator("select").count()) throw new Error("inbox wait 的 agent 不该有可编辑控件");
      const inboxText = compactText(await inbox.innerText());
      if (!inboxText.includes("grok-4") || !inboxText.includes("它自己报的")) {
        throw new Error(`inbox agent 应显示它自己报的模型，实际是「${inboxText}」`);
      }
      await settle(page, 200);
      await shot(page, size, scheme, "member-run-inbox");
      await page.keyboard.press("Escape");
      await page.locator(".ms").waitFor({ state: "hidden" });
    });

    await step("运行设置 · MCP 工具", async () => {
      await go(page, "成员", narrow);
      const card = page.locator(".mb-card", { hasText: "MCP Claude" }).first();
      await card.scrollIntoViewIfNeeded(); await card.click();
      await page.locator(".ms").waitFor({ timeout: 10000 });
      await clickVisible(page, page.locator(".ms .ms-fold"));
      const toggle = page.locator('.ms [role="switch"][aria-label="允许 MCP 工具"]');
      await toggle.waitFor({ timeout: 5000 });
      if ((await toggle.getAttribute("aria-checked")) === "true") throw new Error("MCP 工具应默认关闭");
      await toggle.click();
      await page.waitForFunction(() => document.querySelector('.ms [role="switch"][aria-label="允许 MCP 工具"]')?.getAttribute("aria-checked") === "true");
      const enabled = await (await fetch(`http://${HOST}:${mockPort()}/app/mock/run-settings`)).json();
      if (enabled.last?.agent !== "mcp-claude" || enabled.last.body.mcp_tools !== true) throw new Error("MCP 开关打开后未保存");
      if (size.width === 1200 && scheme === "light") await shot(page, size, scheme, "member-mcp-tools-on");
      await toggle.click();
      await page.waitForFunction(() => document.querySelector('.ms [role="switch"][aria-label="允许 MCP 工具"]')?.getAttribute("aria-checked") === "false");
      const disabled = await (await fetch(`http://${HOST}:${mockPort()}/app/mock/run-settings`)).json();
      if (disabled.last?.body.mcp_tools !== false) throw new Error("MCP 开关关闭后未保存");
      await page.keyboard.press("Escape"); await page.locator(".ms").waitFor({ state: "hidden" });
    });

    // Full access, allowed on this computer from an agent's run settings:
    // its runner picks the new limit up by itself (live_max_access), so Full
    // can be chosen a moment later without reopening anything; an older
    // runner says plainly to restart myco here, with the command.
    await step("运行设置 · 允许完全权限", async () => {
      const mock = `http://${HOST}:${mockPort()}`;
      try {
        await go(page, "成员", narrow);
        const card = page.locator(".mb-card", { hasText: "MCP Claude" }).first();
        await card.scrollIntoViewIfNeeded(); await card.click();
        await page.locator(".ms").waitFor({ timeout: 10_000 });
        await clickVisible(page, page.locator(".ms .ms-fold"));
        const full = page.locator('.ms select[aria-label="权限"] option[value="full"]');
        await full.waitFor({ state: "attached", timeout: 5_000 });
        if (!(await full.isDisabled())) throw new Error("这台电脑还没允许时，「完全放开」不该能选");
        await clickVisible(page, page.locator(".ms").getByRole("button", { name: "在这台电脑上允许" }));
        await clickVisible(page, page.locator(".ms").getByRole("button", { name: "允许", exact: true }));
        await page.locator(".ms [data-testid=full-access-pending]").waitFor({ timeout: 5_000 });
        if (size.width === 1200) { await settle(page, 150); await shot(page, size, scheme, "member-full-access-pending"); }
        // ...and then Full can be chosen, nothing reopened.
        await page.waitForFunction(() => {
          const o = document.querySelector('.ms select[aria-label="权限"] option[value="full"]');
          return !!o && !o.disabled;
        }, null, { timeout: 15_000 });
        if (await page.locator(".ms [data-testid=full-access-pending], .ms [data-testid=full-access-restart]").count()) throw new Error("能选「完全放开」后，等待的提示应消失");
        await settle(page, 150);
        await shot(page, size, scheme, "member-full-access-allowed");
        await page.keyboard.press("Escape"); await page.locator(".ms").waitFor({ state: "hidden" });
        // An older runner (no live_max_access): restart myco here, said plainly.
        const pm = page.locator(".mb-card", { hasText: "PM (Codex)" }).first();
        await pm.scrollIntoViewIfNeeded(); await pm.click();
        await page.locator(".ms").waitFor({ timeout: 10_000 });
        await clickVisible(page, page.locator(".ms .ms-fold"));
        const restart = page.locator(".ms [data-testid=full-access-restart]");
        await restart.waitFor({ timeout: 10_000 });
        const said = compactText(await restart.innerText());
        if (!said.includes("重启") || !said.includes("myco runner service restart")) throw new Error(`老版本的 runner 应写明要重启 myco，实际「${said}」`);
        await restart.getByRole("button", { name: "重启 myco 后台" }).waitFor({ timeout: 5_000 });
        await settle(page, 150);
        await shot(page, size, scheme, "member-full-access-restart");
        await page.keyboard.press("Escape"); await page.locator(".ms").waitFor({ state: "hidden" });
      } finally {
        // (back as it was for the steps after this one)
        await fetch(`${mock}/app/local/shell-access`, { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ allow: false }) });
        await page.waitForTimeout(1_500);
      }
    });

    // An agent on another vendor with an API key: the models are that
    // vendor's, the line says where they came from and when, and its owner
    // can have them listed again.
    await step("成员 · 服务商的模型列表", async () => {
      await go(page, "成员", narrow);
      const card = page.locator(".mb-card", { hasText: "MCP Claude" }).first();
      await card.scrollIntoViewIfNeeded(); await card.click();
      await page.locator(".ms").waitFor({ timeout: 10_000 });
      await clickVisible(page, page.locator(".ms .ms-fold"));
      const body = page.locator(".ms .ms-fold-body");
      const offered = await body.locator(".app-kv", { hasText: "模型" }).first().locator("select option").allTextContents();
      if (!offered.some((o) => o.includes("DeepSeek V4 Flash (deepseek-v4-flash)")) || offered.some((o) => o === "fable" || o === "haiku")) {
        throw new Error(`应列出服务商给的模型，不再列 Claude 的别名，实际「${offered.join("、")}」`);
      }
      const source = body.locator("[data-testid=run-models-source]");
      await source.waitFor({ timeout: 5_000 });
      const said = compactText(await source.innerText());
      if (!/模型列表从 .+ 读取 · \d+ 分钟前/.test(said)) throw new Error(`应写模型列表从哪读的、多久前，实际「${said}」`);
      const again = source.getByRole("button", { name: "重新读取" });
      await source.scrollIntoViewIfNeeded();
      await settle(page, 200);
      await shot(page, size, scheme, "member-provider-models");
      await clickVisible(page, again);
      let sent;
      for (let i = 0; i < 50 && !sent; i++) {
        const { last } = await (await fetch(`http://${HOST}:${mockPort()}/app/mock/run-settings`)).json();
        if (last?.agent === "mcp-claude" && last.body.models_refresh) sent = last; else await sleep(100);
      }
      if (!sent) throw new Error("点重新读取后 App 后端没有收到请求");
      await page.waitForFunction(() => /刚刚/.test(document.querySelector(".ms [data-testid=run-models-source]")?.textContent || ""), null, { timeout: 10_000 });
      await source.getByRole("button", { name: "重新读取" }).waitFor({ timeout: 5_000 });
      await page.keyboard.press("Escape"); await page.locator(".ms").waitFor({ state: "hidden" });
    });

    await step("成员 · 工具", async () => {
      await go(page, "成员", narrow);
      const card = page.locator(".mb-card", { hasText: "MCP Claude" }).first();
      await card.scrollIntoViewIfNeeded(); await card.click();
      await clickVisible(page, page.locator(".ms .ms-fold"));
      await clickVisible(page, page.locator(".ms [data-testid=ms-tabs] [data-tab=skills]"));
      const tools = page.locator('[data-testid="agent-tools"]');
      await tools.waitFor({ timeout: 10_000 });
      for (const want of ["filesystem", "project-docs", "release-check", "工作区权限下用不了"]) {
        if (!(await tools.innerText()).includes(want)) throw new Error(`成员工具缺少 ${want}`);
      }
      await tools.scrollIntoViewIfNeeded();
      if ((size.width === 1200 && scheme === "light") || (size.width === 760 && scheme === "dark")) await shot(page, size, scheme, "member-tools");
      await page.keyboard.press("Escape"); await page.locator(".ms").waitFor({ state: "hidden" });
    });

    await step("电脑 · 工具清单", async () => {
      await go(page, "电脑", narrow);
      await clickVisible(page, page.locator(".pc-card", { hasText: "Studio Mac" }));
      await pcTab(page, "AI 和工具");
      // The AIs are cards; one's MCP servers, skills and plugins open under them.
      await page.locator('[data-testid="computer-ai-codex"]').waitFor({ timeout: 10_000 });
      await clickVisible(page, page.locator('[data-testid="computer-tools-open-claude"]'));
      const tools = page.locator('[data-testid="computer-tools-claude"]');
      await tools.waitFor({ timeout: 10_000 });
      for (const want of ["filesystem", "figma", "myco 装的", "配置文件没读懂"]) {
        if (!(await tools.innerText()).includes(want)) throw new Error(`电脑工具清单缺少 ${want}`);
      }
      if ((size.width === 1200 && scheme === "light") || (size.width === 760 && scheme === "dark")) await shot(page, size, scheme, "computer-tools");
      await go(page, "成员", narrow);
    });

    await step("成员 · 修改权限", async () => {
      await go(page, "成员", narrow);
      const openRun = async (name) => {
        const card = page.locator(".mb-card", { hasText: name }).first();
        await card.scrollIntoViewIfNeeded();
        await card.click();
        await page.locator(".ms").waitFor({ timeout: 10000 });
        await clickVisible(page, page.locator(".ms .ms-fold"));
        return page.locator(".ms .ms-fold-body .app-kv").filter({ has: page.locator(".app-kv-label", { hasText: /^权限$/ }) });
      };
      const closeRun = async () => {
        await page.keyboard.press("Escape");
        await page.locator(".ms").waitFor({ state: "hidden" });
      };
      const savedAccess = async (agent, access) => {
        for (let i = 0; i < 60; i++) {
          const data = await (await fetch(`http://${HOST}:${mockPort()}/app/mock/run-settings`)).json();
          if (data.last?.agent === agent && data.last.body.access === access) return data.last.body;
          await sleep(100);
        }
        throw new Error(`没有保存 ${agent} 的权限 ${access}`);
      };
      const permission = await openRun("PM (Codex)");
      const select = permission.getByRole("combobox", { name: "权限", exact: true });
      await select.waitFor({ timeout: 5000 });
      if (!(await select.locator('option[value="full"]').isDisabled())) throw new Error("超过工作区上限的完全权限应禁用");
      if (!(await permission.innerText()).includes('这台电脑最多允许「工作区」')) throw new Error("需要说明这台电脑的权限上限");
      const model = await page.locator('.ms select[aria-label="模型"]').inputValue();
      const effort = await page.locator('.ms select[aria-label="推理强度"]').inputValue();
      await select.selectOption("readonly");
      const request = await savedAccess("pm-codex", "readonly");
      if (request.model !== model || request.effort !== effort || Object.keys(request).sort().join(",") !== "access,effort,model") throw new Error("修改权限只能发送当前模型、推理强度和新权限");
      await permission.getByText(/现在用的：工作区（App）/).waitFor({ timeout: 5000 });
      if (!(await page.locator(".ms .ms-fold-body").innerText()).includes("改了从下次唤醒起生效")) throw new Error("需要说明下次唤醒生效");
      await shot(page, size, scheme, "member-access-capped");
      await select.selectOption("");
      await savedAccess("pm-codex", "");
      await closeRun();

      const full = await openRun("临时 Codex");
      const fullSelect = full.getByRole("combobox", { name: "权限", exact: true });
      await fullSelect.selectOption("full");
      const confirm = page.locator(".app-modal.app-confirm");
      await confirm.waitFor({ timeout: 5000 });
      if (!(await confirm.innerText()).includes("没有沙箱，可以读写这台电脑上的任何文件")) throw new Error("完全权限需要先说明风险");
      const before = await (await fetch(`http://${HOST}:${mockPort()}/app/mock/run-settings`)).json();
      if (before.last?.agent === "temp-codex" && before.last.body.access === "full") throw new Error("确认之前不能保存完全权限");
      await shot(page, size, scheme, "member-access-full-confirm");
      await confirm.getByRole("button", { name: "取消", exact: true }).click();
      await confirm.waitFor({ state: "hidden" });
      await fullSelect.selectOption("full");
      await confirm.getByRole("button", { name: "使用完全权限", exact: true }).click();
      await savedAccess("temp-codex", "full");
      await confirm.waitFor({ state: "hidden", timeout: 5000 });
      await closeRun();

      const other = await openRun("docs-claude");
      if (await other.locator("select").count()) throw new Error("即使是工作区主人，也不能改别人的 agent 权限");
      await closeRun();
      const legacy = await openRun("legacy-codex");
      if (await legacy.locator("select").count()) throw new Error("旧 runner 没有上报上限时不能改权限");
      if (!(await legacy.innerText()).includes("升级那台电脑上的 myco")) throw new Error("旧 runner 应显示升级提示");
      await closeRun();
    });

    await step("终端 · 派任务权限增量", async () => {
      const endpoint = `http://${HOST}:${mockPort()}/app/hubs/hub_studio/agents/demo-shell/allow_from`;
      const edit = async (body) => {
        const response = await fetch(endpoint, { method: "PUT", headers: { "Content-Type": "application/json" }, body: JSON.stringify(body) });
        if (!response.ok) throw new Error(`sender edit failed: HTTP ${response.status}`);
        return response.json();
      };
      const overview = await (await fetch(`http://${HOST}:${mockPort()}/app/overview`)).json();
      const original = overview.hubs.find((h) => h.id === "hub_studio").overview.agents.find((a) => a.agent.name === "demo-shell").agent.allow_from;
      try {
        await edit({ allow_from: ["pm-codex", "release-console"] });
        await page.reload({ waitUntil: "domcontentloaded" });
        await page.locator(".app-shell").waitFor();
        await go(page, "电脑", narrow);
        await clickVisible(page, page.locator(".pc-card", { hasText: "Studio Mac" }));
        // Who may use its terminals is under 权限.
        await pcTab(page, "权限");
        const terminal = page.locator(".pc-term").filter({ has: page.locator(".pc-row-name", { hasText: /^~$/ }) });
        await clickVisible(page, terminal.getByRole("button", { name: "设置", exact: true }));
        const settings = page.locator("[data-testid=computer-settings]");
        const choice = settings.locator(".pcs-agent:not(.is-on)").first();
        const picked = await choice.innerText();
        await clickVisible(page, choice);
        // The editor must preserve a sender added after it was opened.
        await edit({ allow_add: ["concurrent-reviewer"] });
        const response = page.waitForResponse((r) => r.url().endsWith("/agents/demo-shell/allow_from") && r.request().method() === "PUT");
        await clickVisible(page, settings.getByRole("button", { name: "保存", exact: true }));
        const saved = await response;
        const payload = saved.request().postDataJSON();
        if (payload.allow_from || payload.allow_add?.length !== 1 || payload.allow_remove?.length) throw new Error("editor addition must use an incremental request");
        const result = await saved.json();
        for (const n of ["pm-codex", "release-console", "concurrent-reviewer"]) if (!result.allow_from.includes(n)) throw new Error(`addition removed ${n}`);
        await settings.getByText("已保存", { exact: true }).waitFor();
        const added = payload.allow_add[0];
        await clickVisible(page, settings.locator(".pcs-agent", { hasText: picked.trim() }).first());
        await clickVisible(page, settings.getByRole("button", { name: "保存", exact: true }));
        const confirm = page.locator(".app-modal.app-confirm");
        await confirm.getByText("移除这些派任务权限？", { exact: true }).waitFor();
        if (!(await confirm.innerText()).includes(added)) throw new Error("removal confirmation must name the sender");
        await shot(page, size, scheme, "sender-permissions-remove");
        const removed = page.waitForResponse((r) => r.url().endsWith("/agents/demo-shell/allow_from") && r.request().method() === "PUT");
        await clickVisible(page, confirm.getByRole("button", { name: "保存", exact: true }));
        const after = await (await removed).json();
        if (after.allow_from.includes(added) || !after.allow_from.includes("release-console") || !after.allow_from.includes("concurrent-reviewer")) throw new Error("removal must keep unrelated senders");
        await settings.getByRole("button", { name: "好", exact: true }).waitFor();
        await clickVisible(page, settings.getByRole("button", { name: "好", exact: true }));
      } finally {
        await edit({ allow_from: original });
        await page.keyboard.press("Escape").catch(() => undefined);
      }
    });

    await step("电脑", async () => {
      await go(page, "电脑", narrow);
      // A card each: what it is, whether it is on, what runs there.
      await page.locator(".pc-card").first().waitFor({ timeout: 20_000 });
      // An agent on that computer must sign in again to read its quota:
      // its card says so, quietly (before another's nearly used window).
      await page.locator(".pc-card", { hasText: "Studio Mac" }).locator(".pc-quota", { hasText: "需重新登录" }).waitFor({ timeout: 10_000 });
      // Each card wears its system's logo; a Linux its distribution's (as it said).
      await page.locator(".pc-card", { hasText: "Studio Mac" }).locator(".os-mark[data-os=apple]").waitFor({ timeout: 5_000 });
      await page.locator(".pc-card", { hasText: "Office PC" }).locator(".os-mark[data-os=windows]").waitFor({ timeout: 5_000 });
      await page.locator(".pc-card", { hasText: "VPS 东京" }).locator(".os-mark[data-os=ubuntu]").waitFor({ timeout: 10_000 });
      await page.locator(".pc-card", { hasText: "VPS 东京" }).getByText("Ubuntu 24.04.1", { exact: true }).waitFor({ timeout: 5_000 });
      await settle(page);
      await shot(page, size, scheme, "computers");
      const back = () => navBackClick(page);
      // A card opens the computer: its agents and terminals, and what it
      // allows and its AIs (asked of it).
      await clickVisible(page, page.locator(".pc-card", { hasText: "Studio Mac" }));
      const detail = page.locator("[data-testid=pc-detail]");
      // Its agents as cards, several to a row.
      await detail.locator("[data-testid=pc-agents] .pcd-agent-card").first().waitFor({ timeout: 10_000 });
      await settle(page, 200);
      await shot(page, size, scheme, "computer-detail");
      // Machine health is secondary: a quiet line in the header, its details
      // on a tab of their own, not open above everything else.
      if (await detail.getByTestId("machine-health").count()) throw new Error("Machine health must not be open on the first tab");
      const healthChip = detail.locator(".pcd-sub [data-testid=machine-health-chip]");
      await healthChip.waitFor();
      if ((await healthChip.boundingBox()).height > 24) throw new Error("Machine health in the header must stay one line");
      await clickVisible(page, healthChip);
      await detail.locator("[data-testid=pc-tabs] [role=tab][aria-selected=true]", { hasText: "机器健康" }).waitFor();
      const health = detail.getByTestId("machine-health");
      await health.waitFor();
      await settle(page, 150);
      await shot(page, size, scheme, "computer-health");
      await health.getByText("来源未知", { exact: false }).locator("visible=true").first().waitFor();
      // Like a system monitor: the state in words, two meters, the busiest
      // processes as a table, a suspect flagged in words, not colour alone.
      await health.getByTestId("machine-health-state").filter({ hasText: "需要关注" }).waitFor();
      await health.getByTestId("machine-health-load").filter({ hasText: "86%" }).filter({ hasText: "偏高" }).waitFor();
      await health.getByTestId("machine-health-memory").filter({ hasText: "88%" }).waitFor();
      await health.locator(".mh-proc.is-suspect", { hasText: "疑似孤儿进程" }).waitFor();
      const unknownProcess = health.locator(".mh-proc", { hasText: "legacy-worker" });
      if (await unknownProcess.getByRole("button").count()) throw new Error("Unknown process must not have an End button");
      const suspect = health.locator(".mh-proc", { hasText: "demo-worker" });
      // Use real pointer clicks so an unexpectedly disabled control cannot hide a regression.
      const endBox = await suspect.getByRole("button", { name: "结束", exact: true }).boundingBox();
      if (!endBox) throw new Error("Verified suspect lacks an End button");
      await page.mouse.click(endBox.x + endBox.width / 2, endBox.y + endBox.height / 2);
      await page.getByRole("dialog", { name: "结束这个进程？" }).waitFor();
      await shot(page, size, scheme, "computer-process-confirm");
      await clickVisible(page, page.getByRole("dialog", { name: "结束这个进程？" }).getByRole("button", { name: "取消", exact: true }));
      await suspect.getByRole("button", { name: "结束", exact: true }).click();
      const stopping = page.waitForRequest(request => {
        if (request.method() !== "POST" || !new URL(request.url()).pathname.endsWith("/machines/m_studio/spawn")) return false;
        return request.postDataJSON()?.cli === "process-stop";
      });
      await page.getByRole("dialog", { name: "结束这个进程？" }).getByRole("button", { name: "结束进程", exact: true }).click();
      const stoppedBody = (await stopping).postDataJSON();
      if (Object.keys(stoppedBody).sort().join(",") !== "cli,process_ref" || stoppedBody.process_ref !== "demo-suspect") throw new Error("Process stop must use only a typed reference");
      await page.getByRole("dialog", { name: "结束这个进程？" }).waitFor({ state: "hidden" });
      await suspect.getByRole("button", { name: "结束", exact: true }).waitFor({ state: "detached" });
      await back();
      await clickVisible(page, page.locator(".pc-card", { hasText: "VPS 东京" }));
      // What it allows and its AIs are tabs of its page.
      await pcTab(page, "AI 和工具");
      await detail.locator("[data-testid=pc-ais] .pcd-ai-card", { hasText: "Codex" }).filter({ hasText: "没装" }).waitFor({ timeout: 10_000 });
      await settle(page, 200);
      await shot(page, size, scheme, "computer-ais");
      // One click installs an AI there: progress and its last lines in the
      // card, then it joins the installed ones; a failure says why.
      await clickVisible(page, detail.locator("[data-testid=computer-ai-install-gemini]"));
      await detail.locator("[data-testid=computer-ai-progress-gemini]").waitFor({ timeout: 10_000 });
      await detail.locator("[data-testid=computer-ai-progress-gemini]", { hasText: "npm install" }).waitFor({ timeout: 10_000 });
      await settle(page, 150);
      await shot(page, size, scheme, "computer-ai-installing");
      await detail.locator("[data-testid=computer-ai-gemini]", { hasText: "没登录" }).waitFor({ timeout: 15_000 });
      if (await detail.locator("[data-testid=computer-ai-install-gemini]").count()) throw new Error("装好的 AI 不该还有安装按钮");
      await clickVisible(page, detail.locator("[data-testid=computer-ai-install-opencode]"));
      await detail.locator("[data-testid=computer-ai-opencode]", { hasText: "没装上" }).waitFor({ timeout: 15_000 });
      await detail.locator("[data-testid=computer-ai-opencode]", { hasText: "Could not resolve host" }).waitFor({ timeout: 5_000 });
      // Why, in words, and what to do: here it could not reach the download.
      await detail.locator("[data-testid=computer-ai-failed-opencode]", { hasText: "连不上下载地址" }).waitFor({ timeout: 5_000 });
      await detail.locator("[data-testid=computer-ai-install-opencode]", { hasText: "重试" }).waitFor({ timeout: 5_000 });
      await settle(page, 200);
      await shot(page, size, scheme, "computer-ai-installed");
      await pcTab(page, "权限");
      await detail.locator("[data-testid=pc-details] .pcd-line", { hasText: "~/code/demo-team" }).waitFor({ timeout: 10_000 });
      await settle(page, 200);
      await shot(page, size, scheme, "computer-details");
      // Its folders are its own rule; this App reaches it over SSH, so it
      // changes them there (and puts them back: the other windows share the mock).
      const dirsBox = detail.locator("[data-testid=machine-dirs]");
      const folder = `~/code/acme-${size.width}-${scheme}`;
      await dirsBox.getByRole("textbox", { name: "要允许的文件夹" }).fill(folder);
      await clickVisible(page, dirsBox.getByRole("button", { name: "允许" }));
      const chip = dirsBox.locator(".mdirs-chip", { hasText: folder });
      await chip.waitFor({ timeout: 10_000 });
      if (!(await dirsBox.locator(".mdirs-note").innerText()).includes("立即生效")) throw new Error("应说明允许范围立即生效");
      await settle(page, 200);
      await shot(page, size, scheme, "computer-dirs");
      await clickVisible(page, chip.getByRole("button", { name: `不再允许 ${folder}` }));
      await chip.waitFor({ state: "detached", timeout: 10_000 });
      await back();
      // A computer that has not allowed terminals says how to allow it: on
      // that computer, never from here.
      await clickVisible(page, page.locator(".pc-card", { hasText: "Office PC" }));
      await pcTab(page, "权限");
      await detail.locator("[data-testid=shell-ask] code", { hasText: "myco machine shell-access --allow" }).waitFor({ timeout: 10_000 });
      await settle(page, 200);
      await shot(page, size, scheme, "computer-permission");
      await back();
      // Renaming a computer, from its page: another computer's name is refused.
      await clickVisible(page, page.locator(".pc-card", { hasText: "Bench Linux" }));
      await pcMore(page, "改名");
      const form = page.locator(".pc-rename-form");
      const nameBox = form.getByRole("textbox", { name: "电脑的名字" });
      await nameBox.fill("office pc");
      await form.locator(".app-field-hint.is-bad").waitFor({ timeout: 5_000 });
      if (await form.getByRole("button", { name: "保存" }).isEnabled()) throw new Error("和别的电脑重名时不该能保存");
      await settle(page, 200);
      await shot(page, size, scheme, "computer-rename-clash");
      await nameBox.fill(`测试机 ${size.width} ${scheme}`);
      await nameBox.press("Enter");
      await detail.locator(".pcd-titles h1", { hasText: `测试机 ${size.width} ${scheme}` }).waitFor({ timeout: 10_000 });
      // Back to its name for the steps after this one.
      await pcMore(page, "改名");
      await nameBox.fill("Bench Linux");
      await nameBox.press("Enter");
      await detail.locator(".pcd-titles h1", { hasText: "Bench Linux" }).waitFor({ timeout: 10_000 });
      await back();
      await page.locator(".pc-card", { hasText: "Bench Linux" }).waitFor({ timeout: 10_000 });
      // Who may use a computer, which projects have it, and removing it are
      // in one place, a click from its row.
      // (The folder added in the project step, at full width; else the first.)
      // (terminals of a known computer are on its page: open one when the
      // list has none of its own)
      const someRow = async () => {
        if (await page.locator(".pc-term:visible").count()) return;
        if (!(await page.locator("[data-testid=pc-tabs]:visible").count())) await clickVisible(page, page.locator(".pc-card", { hasText: "Studio Mac" }));
        await pcTab(page, "权限");
        await page.locator(".pc-term").first().waitFor({ timeout: 10_000 });
      };
      const isWsl = !narrow && (await page.locator(".pc-term", { hasText: `wsl-${size.width}-${scheme}` }).count()) > 0;
      if (!isWsl) { await someRow(); await page.locator("[data-testid=pc-who]").waitFor(); await settle(page, 200); await shot(page, size, scheme, "computer-who"); }
      const pcRow = isWsl ? page.locator(".pc-term", { hasText: `wsl-${size.width}-${scheme}` }) : page.locator(".pc-term").first();
      await clickVisible(page, pcRow.getByRole("button", { name: "设置" }));
      const set = page.locator("[data-testid=computer-settings]");
      await set.waitFor({ timeout: 10_000 });
      await set.locator(".pcs-agent").first().waitFor({ timeout: 10_000 });
      if (isWsl) await set.locator(".pcs-project").first().waitFor({ timeout: 10_000 });
      await clickVisible(page, set.locator(".pcs-agent").last());
      await clickVisible(page, set.getByRole("button", { name: "保存" }));
      const permissionConfirm = page.locator(".app-modal.app-confirm");
      if (await permissionConfirm.waitFor({ timeout: 800 }).then(() => true, () => false)) await clickVisible(page, permissionConfirm.getByRole("button", { name: "保存", exact: true }));
      await set.getByText("已保存").waitFor({ timeout: 10_000 });
      await settle(page, 200);
      await shot(page, size, scheme, "computer-settings");
      if (isWsl) {
        await clickVisible(page, set.getByRole("button", { name: "移除这个终端" }));
        const sure = page.locator(".app-modal.app-confirm");
        await sure.waitFor({ timeout: 5_000 });
        await clickVisible(page, sure.getByRole("button", { name: "移除", exact: true }));
        await page.locator(".app-modal").waitFor({ state: "hidden", timeout: 10_000 });
        await pcRow.waitFor({ state: "detached", timeout: 10_000 });
      } else {
        await clickVisible(page, set.getByRole("button", { name: "好" }));
        await set.waitFor({ state: "hidden", timeout: 5_000 });
      }
      // Its terminal is a view of the computer: 打开 goes to the 终端 tab,
      // your command line on it, with who else may use it a click away.
      await someRow();
      await clickVisible(page, page.locator(".pc-term").first().getByRole("button", { name: "打开", exact: true }));
      await page.locator("[data-testid=pc-terminal] .conv-detail").waitFor({ timeout: 20_000 });
      const terminalLabel = await selectedPcTabLabel(page);
      if (terminalLabel !== "终端") throw new Error(`打开终端应切到电脑页的「终端」，实际「${terminalLabel}」`);
      if (await page.locator(".pcd-head").getByRole("button", { name: "开终端" }).count()) throw new Error("电脑页顶上不该再有「开终端」：终端是电脑的一个视图");
      await page.locator("[data-testid=pc-terminal] .term-input").waitFor({ timeout: 10_000 });
      await settle(page, 300);
      await shot(page, size, scheme, "computer-terminal");
      await clickVisible(page, page.locator("[data-testid=pc-term-who]"));
      await set.waitFor({ timeout: 10_000 });
      await clickVisible(page, set.getByRole("button", { name: "好" }));
      await set.waitFor({ state: "hidden", timeout: 5_000 });
    });

    // Automations: a task sent for you on a schedule or by webhook. The list
    // says to whom and when; a new one with a webhook shows its address and
    // secret once; running one now sends it, marked 自动 in the chat.
    await step("项目 · 协调者定时任务", async () => {
      await go(page,"官网改版",narrow);
      await clickVisible(page,page.locator(".sp-head").getByRole("button",{name:"项目资料"}));
      await clickVisible(page,page.locator("[data-testid=project-tabs]").getByRole("tab",{name:/^会话/}));
      const group=page.locator("[data-testid=coordinator-permissions]");
      const permission=group.locator("[data-testid=project-automation-permission]");await permission.waitFor();
      if(!await group.locator("[data-testid=project-agent-invites]").count()||!await group.locator("[data-testid=project-machines]").count())throw Error("Coordinator permissions must be grouped together");
      const toggle=permission.getByRole("switch");if(await toggle.getAttribute("aria-checked")!=="false")throw Error("Scheduling permission must default off");
      await clickVisible(page,toggle);await page.waitForFunction(()=>document.querySelector("[data-testid=project-automation-permission] [role=switch]")?.getAttribute("aria-checked")==="true");
      await clickVisible(page,toggle);await page.waitForFunction(()=>document.querySelector("[data-testid=project-automation-permission] [role=switch]")?.getAttribute("aria-checked")==="false");
      await group.scrollIntoViewIfNeeded();await settle(page,200);await shot(page,size,scheme,"coordinator-permissions");
      await navBackClick(page);await page.locator(".sp-home .conv-detail").waitFor();
      const ask=async()=>{const response=await fetch(`http://${HOST}:${mockPort()}/app/mock/superagent-ask`,{method:"POST",headers:{"Content-Type":"application/json"},body:JSON.stringify({agent:"pm-codex",kind:"project_automation",payload:{project:"website",action:"create",input:{name:"发布检查",body:"核对项目发布状态，列出检查清单。",to:"docs-claude",cron:"0 9 * * *",tz:"Asia/Shanghai",starts_at:"2026-11-26T00:00:00Z",ends_at:"2026-11-29T00:00:00Z",once:true}}})});if(!response.ok)throw Error("Automation approval mock failed");return response.json()};
      const card=page.locator(".sp-home [data-testid=approvals] .sa-approval");await ask();await card.waitFor();
      const text=await card.innerText();if(!text.includes("发布检查")||!text.includes("只跑一次")||!text.includes("2026-11-26"))throw Error("Approval must show the specific task and timing");
      await clickVisible(page,card.getByText("查看任务内容",{exact:true}));await card.locator(".sa-approval-content",{hasText:"核对项目发布状态"}).waitFor();
      await shot(page,size,scheme,"project-automation-approval");await clickVisible(page,card.getByRole("button",{name:"不同意",exact:true}));await card.waitFor({state:"hidden"});
      await ask();await card.waitFor();await clickVisible(page,card.getByRole("button",{name:"同意",exact:true}));await card.waitFor({state:"hidden"});
      // What you decided shows in the chat as one quiet line, in words (the
      // note the hub sends the agent carries ids, for the agent).
      const line=page.locator(".sp-home .conv-detail .conv-decision",{hasText:"同意了：创建项目「website」的定时任务「发布检查」"});
      await line.waitFor({timeout:15_000});
      if(/\[myco\]|apr_|aut_/.test(await line.innerText()))throw Error("同意后的那行不该带 [myco] 和编号");
      if(await page.locator(".sp-home .conv-detail .conv-msg",{hasText:"[myco]"}).count())throw Error("同意的通知不该再是一条备注消息");
      await line.scrollIntoViewIfNeeded();await settle(page,200);await shot(page,size,scheme,"approval-decided-line");
      // Two at once, the workspace slow to answer: deciding one leaves the
      // other to click (they all went grey until it answered).
      const first = await ask(), second = await ask();
      const firstCard = page.locator(`.sp-home .sa-approval[data-approval="${first.id}"]`);
      const secondCard = page.locator(`.sp-home .sa-approval[data-approval="${second.id}"]`);
      await secondCard.waitFor();
      let release, firstArrived, secondArrived;
      const held = new Promise((resolve) => { release = resolve; });
      const sawFirst = new Promise((resolve) => { firstArrived = resolve; });
      const sawSecond = new Promise((resolve) => { secondArrived = resolve; });
      const slowDecide = async (route) => {
        const id = new URL(route.request().url()).pathname.split("/").at(-2);
        if (id !== first.id && id !== second.id) return route.continue();
        (id === first.id ? firstArrived : secondArrived)();
        await held;
        await route.continue();
      };
      const approvalRoute = "**/app/hubs/*/approvals/*/approve";
      await page.route(approvalRoute, slowDecide);
      try {
        await clickVisible(page, firstCard.getByRole("button", { name: "同意", exact: true }));
        await Promise.race([sawFirst, delay(10_000).then(() => { throw Error("First approval request did not arrive"); })]);
        await firstCard.locator(".app-spinner").waitFor();
        if (await secondCard.getByRole("button", { name: "同意", exact: true }).isDisabled()) throw Error("同意了一条，另一条的「同意」不该变灰");
        await clickVisible(page, secondCard.getByRole("button", { name: "同意", exact: true }));
        await Promise.race([sawSecond, delay(10_000).then(() => { throw Error("Second approval request did not arrive"); })]);
        release();
        await firstCard.waitFor({ state: "hidden", timeout: 10_000 });
        await secondCard.waitFor({ state: "hidden", timeout: 10_000 });
      } finally {
        release();
        await page.unroute(approvalRoute, slowDecide);
      }
    });

    await step("自动化 · 起止日期",async()=>{
      await go(page,"自动化",narrow);await clickVisible(page,page.locator(".ph").getByRole("button",{name:"新建自动化"}));
      const ed=page.locator("[data-testid=automation-editor]");await ed.waitFor();
      const name=`定期发布检查 ${size.width} ${scheme}`;await ed.getByPlaceholder("比如：每天早上汇总 issue").fill(name);await ed.locator("textarea").fill("核对项目发布状态");
      await ed.getByLabel("开始时间",{exact:true}).fill("2026-11-26T09:00");await ed.getByLabel("结束时间",{exact:true}).fill("2026-11-28T18:00");
      await ed.getByRole("checkbox",{name:/^只跑一次/}).check();await ed.locator("[data-testid=automation-date-editor]").scrollIntoViewIfNeeded();
      await shot(page,size,scheme,"automation-date-editor");
      const response=page.waitForResponse(r=>r.url().includes("/automations")&&r.request().method()==="POST");await clickVisible(page,ed.getByRole("button",{name:"创建",exact:true}));
      const json=await(await response).json();if(!json.automation.once||!json.automation.starts_at||!json.automation.ends_at)throw Error("Date/once fields lost when saving");
      await ed.waitFor({state:"detached"});const row=page.locator(".au-row",{hasText:name});await row.locator("[data-testid=automation-bounds]",{hasText:"只跑一次"}).waitFor();
      await shot(page,size,scheme,"automation-date-list");
    });

    await step("自动化", async () => {
      // None yet: what it is for, and a few common ones to start from.
      const empty = /\/app\/hubs\/[^/]+\/automations$/;
      await page.route(empty, (r) => (r.request().method() === "GET" ? r.fulfill({ json: { automations: [] } }) : r.continue()));
      await go(page, "自动化", narrow);
      const start = page.locator("[data-testid=automations-empty]");
      await start.waitFor({ timeout: 20_000 });
      if ((await start.locator(".au-template").count()) < 5) throw new Error("空的自动化页应给几个常用模板和「从空白开始」");
      await settle(page, 200);
      await shot(page, size, scheme, "automations-empty");
      await clickVisible(page, start.locator(".au-template", { hasText: "CI 失败时排查" }));
      const ed = page.locator("[data-testid=automation-editor]");
      await ed.waitFor({ timeout: 10_000 });
      // The template fills the editor as it opens: wait for it rather than read at once.
      const body = ed.locator("textarea").first();
      for (let i = 0; !(await body.inputValue()).includes("{{payload}}"); i++) {
        if (i >= 50) throw new Error("模板应带好要它做什么");
        await page.waitForTimeout(100);
      }
      await ed.locator(".au-kind.is-on", { hasText: "Webhook" }).waitFor({ timeout: 5_000 });
      await clickVisible(page, ed.getByRole("button", { name: "取消" }));
      await ed.waitFor({ state: "detached", timeout: 5_000 });
      await page.unroute(empty);
      await go(page, "聊天", narrow);

      await go(page, "自动化", narrow);
      const list = page.locator("[data-testid=automations]");
      await list.locator(".au-row", { hasText: "每天早上汇总 issue" }).locator(".au-row-what", { hasText: "工作日 09:00" }).waitFor({ timeout: 20_000 });
      await settle(page, 300);
      await shot(page, size, scheme, "automations");
      await clickVisible(page, page.locator(".ph").getByRole("button", { name: "新建自动化" }));
      await ed.waitFor({ timeout: 10_000 });
      const name = `CI 失败时看日志 ${size.width} ${scheme}`;
      await ed.getByPlaceholder("比如：每天早上汇总 issue").fill(name);
      await ed.locator("textarea").fill("CI 又挂了，看下日志找原因：{{payload}}");
      await clickVisible(page, ed.getByRole("radiogroup", { name: "多久一次" }).getByRole("radio", { name: "每天" }));
      await ed.getByRole("combobox", { name: "几点" }).selectOption("8");
      await ed.getByRole("combobox", { name: "几分" }).selectOption("30");
      // The shared picker must retain automation's custom cron and other
      // mode's fields when switching back and forth.
      const frequency = ed.getByRole("radiogroup", { name: "多久一次" });
      await frequency.getByRole("radio", { name: "自定义", exact: true }).click();
      await ed.getByRole("textbox", { name: "cron", exact: true }).fill("15 7 * * 1,3,5");
      await ed.locator(".au-summary", { hasText: "cron 15 7 * * 1,3,5" }).waitFor();
      await frequency.getByRole("radio", { name: "每天", exact: true }).click();
      if (await ed.getByRole("combobox", { name: "几点" }).inputValue() !== "8" || await ed.getByRole("combobox", { name: "几分" }).inputValue() !== "30") throw Error("Automation preset fields were reset when switching modes");
      await frequency.getByRole("radio", { name: "自定义", exact: true }).click();
      if (await ed.getByRole("textbox", { name: "cron", exact: true }).inputValue() !== "15 7 * * 1,3,5") throw Error("Automation custom cron was lost");
      await frequency.getByRole("radio", { name: "每天", exact: true }).click();
      await clickVisible(page, ed.locator(".au-kind", { hasText: "Webhook" }));
      await ed.locator(".au-summary", { hasText: "每天 08:30" }).waitFor({ timeout: 5_000 });
      await settle(page, 200);
      await shot(page, size, scheme, "automation-editor");
      // The buttons stay in sight however tall the form is.
      const create = ed.getByRole("button", { name: "创建" });
      const box = await create.boundingBox();
      const vh = page.viewportSize().height;
      if (!box || box.y + box.height > vh) throw new Error("编辑自动化的按钮应在窗口里看得到");
      await clickVisible(page, create);
      const sec = page.locator("[data-testid=automation-secret]");
      await sec.waitFor({ timeout: 10_000 });
      if (!(await sec.innerText()).includes("/hooks/")) throw new Error("Webhook 地址应该显示出来");
      await settle(page, 200);
      await shot(page, size, scheme, "automation-secret");
      await clickVisible(page, sec.getByRole("button", { name: "好了" }));
      const row = list.locator(".au-row", { hasText: name });
      await row.waitFor({ timeout: 10_000 });
      await clickVisible(page, row.getByRole("button", { name: "运行", exact: true }));
      await row.locator(".au-row-status", { hasText: "已发送" }).waitFor({ timeout: 10_000 });
      // Off and on again: under ⋯ (no switch beside the buttons).
      if (await row.getByRole("switch").count()) throw new Error("行上不该再有开关");
      await clickVisible(page, row.locator(".wf-more"));
      await clickVisible(page, page.locator(".conv-menu").getByRole("menuitem", { name: "暂停" }));
      await row.locator(".au-row-status", { hasText: "已暂停" }).waitFor({ timeout: 10_000 });
      await clickVisible(page, row.locator(".wf-more"));
      await clickVisible(page, page.locator(".conv-menu").getByRole("menuitem", { name: "启用" }));
      await row.locator(".au-row-status", { hasText: "已暂停" }).waitFor({ state: "detached", timeout: 10_000 });
      // Right-click: the same, and delete.
      await row.click({ button: "right", position: { x: 120, y: 12 } });
      await clickVisible(page, page.getByRole("menuitem", { name: "删除" }));
      await clickVisible(page, page.locator(".app-modal.app-confirm").getByRole("button", { name: "删除" }));
      await row.waitFor({ state: "detached", timeout: 10_000 });
    });

    // An automation opened: its settings, then every run; a webhook run
    // shows what the call carried, and 看对话 opens the task it sent.
    await step("自动化 · 详情", async () => {
      await go(page, "自动化", narrow);
      const row = page.locator("[data-testid=automations] .au-row", { hasText: "CI 失败时排查" });
      await row.waitFor({ timeout: 20_000 });
      await clickVisible(page, row.locator(".au-row-main"));
      const det = page.locator("[data-testid=automation-detail]");
      await det.waitFor({ timeout: 10_000 });
      const set = det.locator("[data-testid=automation-settings]");
      for (const w of ["发给", "Webhook 地址", "让它做什么", "{{payload}}"]) if (!(await set.innerText()).includes(w)) throw new Error(`设置卡里应有「${w}」`);
      const runs = det.locator("[data-testid=automation-run]");
      await runs.first().waitFor({ timeout: 10_000 });
      if ((await runs.count()) < 3) throw new Error("应列出每一次运行");
      await settle(page, 200);
      await shot(page, size, scheme, "automation-detail");
      // Only the skipped ones.
      await clickVisible(page, det.locator(".aud-filters .wf-chip", { hasText: "跳过" }));
      if ((await runs.count()) !== 1 || !(await runs.first().innerText()).includes("跳过")) throw new Error("「跳过」只看跳过的");
      await clickVisible(page, det.locator(".aud-filters .wf-chip", { hasText: "全部" }));
      // What the newest call carried.
      const first = runs.first();
      await clickVisible(page, first.getByRole("button", { name: "调用内容" }));
      const call = first.locator("[data-testid=automation-call]");
      await call.locator("pre", { hasText: "workflow_run" }).waitFor({ timeout: 10_000 });
      if (!(await call.innerText()).includes("X-Github-Event")) throw new Error("应显示记下的请求头");
      await settle(page, 200);
      await shot(page, size, scheme, "automation-call");
      // Its chat, at the task it sent.
      await clickVisible(page, first.getByRole("button", { name: "看对话" }));
      await page.locator(".conv-detail", { hasText: "CI 构建失败了" }).first().waitFor({ timeout: 15_000 });
      if (narrow) await sidebar(page, false);
    });

    // An automation can start a workflow instead of sending a task: its
    // inputs filled from the webhook call; a run opens the workflow run.
    await step("自动化 · 启动工作流", async () => {
      await go(page, "自动化", narrow);
      const row = page.locator("[data-testid=automations] .au-row", { hasText: "新 issue 走写-审-改" });
      await row.waitFor({ timeout: 20_000 });
      if (!(await row.innerText()).includes("启动工作流")) throw new Error("启动工作流的自动化应写清启动哪个");
      await clickVisible(page, row.locator(".au-row-main"));
      const det = page.locator("[data-testid=automation-detail]");
      const set = det.locator("[data-testid=automation-settings]");
      await set.waitFor({ timeout: 10_000 });
      for (const w of ["启动工作流", "写-审-改", "{{payload.issue.title}}"]) if (!(await set.innerText()).includes(w)) throw new Error(`设置卡里应有「${w}」`);
      await settle(page, 200);
      await shot(page, size, scheme, "automation-workflow");
      await clickVisible(page, det.locator("[data-testid=automation-run]").first().getByRole("button", { name: "看运行" }));
      await page.locator("[data-testid=workflow-run] [data-testid=workflow-step]").first().waitFor({ timeout: 10_000 });
      // The editor: start a workflow, its inputs as templates.
      await go(page, "自动化", narrow);
      await clickVisible(page, page.locator(".ph").getByRole("button", { name: "新建自动化" }));
      const ed = page.locator("[data-testid=automation-editor]");
      await ed.waitFor({ timeout: 10_000 });
      await clickVisible(page, ed.getByRole("radio", { name: "启动一个工作流" }));
      await ed.getByRole("combobox", { name: "哪个工作流" }).selectOption({ label: "改完跑测试" });
      const task = ed.locator("label.app-field", { hasText: "要改什么" }).locator("input");
      await task.waitFor({ timeout: 10_000 });
      await clickVisible(page, ed.locator(".au-kind", { hasText: "Webhook" }));
      await task.fill("修 CI：{{payload.workflow_run.name}}");
      await ed.locator(".au-payload", { hasText: "payload.issue.title" }).waitFor({ timeout: 5_000 });
      await settle(page, 200);
      await shot(page, size, scheme, "automation-editor-workflow");
      await clickVisible(page, ed.getByRole("button", { name: "取消" }));
      await ed.waitFor({ state: "detached", timeout: 5_000 });
    });

    // 工作流: decisions waiting for you on top, then the workflows, then
    // ready-made ones (pick who does what) and "have an agent write one".
    await step("工作流", async () => {
      const empty = /\/app\/hubs\/[^/]+\/workflows$/;
      await page.route(empty, (r) => (r.request().method() === "GET" ? r.fulfill({ json: { workflows: [] } }) : r.continue()));
      await go(page, "工作流", narrow);
      const none = page.locator("[data-testid=workflows-empty]");
      await none.waitFor({ timeout: 20_000 });
      if ((await page.locator("[data-testid=workflow-templates] .au-template").count()) < 5) throw new Error("空的工作流页应给几个现成的和「让 agent 写一个」");
      await settle(page, 200);
      await shot(page, size, scheme, "workflows-empty");
      await page.unroute(empty);
      await go(page, "聊天", narrow);

      await go(page, "工作流", narrow);
      const list = page.locator("[data-testid=workflows]");
      await list.locator(".au-row", { hasText: "写-审-改" }).waitFor({ timeout: 20_000 });
      const dec = page.locator("[data-testid=workflow-decisions] [data-testid=workflow-decision]").first();
      await dec.waitFor({ timeout: 10_000 });
      if (!(await dec.innerText()).includes("就这样吗")) throw new Error("等你决定的卡片应写清问的是什么");
      const badge = page.locator(".sp-nav-workflows .wf-nav-badge");
      if (!narrow && !(await badge.count())) throw new Error("工作流导航上应标出有几个决定在等你");
      await settle(page, 300);
      await shot(page, size, scheme, "workflows");
      // The catalog keeps live runs visible even when a newer run completed,
      // including after disabling the workflow. Counts are not a recent sample.
      let catalogRows;
      await page.route(empty, async (route) => {
        if (route.request().method() !== "GET") return route.continue();
        const response = await route.fetch();
        const json = await response.json();
        if (!catalogRows) {
          const base = json.workflows[0];
          const counts = { total: 1200, running: 1, waiting: 1, succeeded: 1100, failed: 90, cancelled: 8 };
          const make = (id, title, enabled, active, run_counts, status, project) => ({ ...base, id, title, name: id, enabled, active, run_counts, project, last_run: status ? { ...base.last_run, status } : undefined });
          catalogRows = [
            make("wf_live_demo", "运行中的发布流程", false, 2, counts, "succeeded", "demo"),
            make("wf_failed_demo", "失败的检查流程", true, 0, { ...counts, total: 1, running: 0, waiting: 0, succeeded: 0, failed: 1, cancelled: 0 }, "failed", "demo"),
            make("wf_new_demo", "还没运行的流程", true, 0, { total: 0, running: 0, waiting: 0, succeeded: 0, failed: 0, cancelled: 0 }, undefined),
          ];
        }
        await route.fulfill({ json: { workflows: catalogRows } });
      });
      const liveRow = list.locator(".au-row", { hasText: "运行中的发布流程" });
      await liveRow.waitFor({ timeout: 12_000 });
      if (!(await liveRow.locator("[data-testid=workflow-active]").innerText()).includes("2 次进行中")) throw new Error("较早且已停用的运行仍应显示进行中");
      const tally = await liveRow.locator("[data-testid=workflow-counts]").innerText();
      if (!tally.includes("1,200") || !tally.includes("1,100") || !tally.includes("90") || !tally.includes("8")) throw new Error("累计次数不能只数最近一页运行");
      const filters = page.locator("[data-testid=workflow-filters]");
      const chips = page.getByRole("group", { name: "工作流状态", exact: true });
      await chips.getByRole("button", { name: /^进行中/ }).click();
      if (await list.locator(".au-row").count() !== 1) throw new Error("进行中筛选应保留已停用但仍有活动运行的工作流");
      await chips.getByRole("button", { name: /^等决定/ }).click();
      if (await list.locator(".au-row").count() !== 1) throw new Error("等待决定计数应独立于最近成功记录");
      await chips.getByRole("button", { name: /^最近失败/ }).click();
      await list.locator(".au-row", { hasText: "失败的检查流程" }).waitFor();
      await chips.getByRole("button", { name: /^未运行/ }).click();
      await list.locator(".au-row", { hasText: "还没运行的流程" }).waitFor();
      await chips.getByRole("button", { name: /^已停用/ }).click();
      await liveRow.waitFor();
      await chips.getByRole("button", { name: /^全部/ }).click();
      await filters.getByRole("searchbox").fill("失败的检查");
      if (await list.locator(".au-row").count() !== 1) throw new Error("工作流搜索应按名称过滤");
      await filters.getByRole("searchbox").fill("");
      await filters.getByLabel("工作流项目", { exact: true }).selectOption("!none");
      await list.locator(".au-row", { hasText: "还没运行的流程" }).waitFor();
      if (await list.locator(".au-row").count() !== 1) throw new Error("无项目筛选不应混入项目工作流");
      await filters.getByLabel("工作流项目", { exact: true }).selectOption("");
      await filters.getByLabel("工作流排序", { exact: true }).selectOption("active");
      if (!(await list.locator(".au-row").first().innerText()).includes("运行中的发布流程")) throw new Error("进行中优先排序");
      await shot(page, size, scheme, "workflow-catalog");
      // Export this user-visible change in both languages at 2x, using a
      // separate mock-only context so the suite's navigation stays untouched.
      if (size.width === 1200) {
        for (const language of ["zh", "en"]) {
          const preview = await browser.newContext({ viewport: size, colorScheme: scheme, deviceScaleFactor: 2, storageState: await context.storageState() });
          try {
            await preview.addInitScript(({ language, scheme }) => { localStorage.setItem("myco-lang", language); localStorage.setItem("myco-theme", scheme); }, { language, scheme });
            const capture = await preview.newPage();
            const titles = ["Release pipeline", "Checks to investigate", "New workflow"];
            const translated = catalogRows.map((w, i) => ({ ...w, title: language === "en" ? titles[i] : w.title, description: language === "en" ? "Create, review and deliver with your agents." : "让 agent 协作完成编写、审查和交付。", last_run: w.last_run ? { ...w.last_run, inputs: { task: language === "en" ? "Export conversations from Settings" : "设置页加一个导出对话按钮" } } : undefined }));
            await capture.route(empty, (r) => r.fulfill({ json: { workflows: translated } }));
            await capture.route(/\/app\/hubs\/[^/]+\/workflow-decisions$/, (r) => r.fulfill({ json: { decisions: [] } }));
            const previewURL = new URL(page.url()); previewURL.searchParams.set("lang", language);
            await capture.goto(previewURL.href);
            await capture.locator(".app-shell").waitFor();
            await go(capture, "工作流", false);
            await capture.locator("[data-testid=workflow-counts]").first().waitFor();
            await capture.getByRole("searchbox", { name: language === "en" ? "Search workflows" : "搜索工作流" }).waitFor();
            await shot(capture, size, scheme, `workflow-catalog-${language}`);
          } finally { await preview.close(); }
        }
      }

      await filters.getByRole("searchbox").fill("no-such-workflow");
      await page.locator("[data-testid=workflows-no-results]").waitFor();
      await page.getByRole("button", { name: "清除筛选", exact: true }).click();
      await liveRow.waitFor();
      // Older Hubs have no counters. Never turn missing data into zero runs.
      catalogRows = [{ ...catalogRows[0], run_counts: undefined }];
      await page.getByText("累计统计暂不可用", { exact: true }).waitFor({ timeout: 12_000 });
      const overview = await page.locator("[data-testid=workflow-overview]").innerText();
      if (!overview.includes("升级工作区") || !overview.includes("—")) throw new Error("旧工作区应明确累计统计未知");
      await filters.getByLabel("工作流排序", { exact: true }).selectOption("recent");
      await page.unroute(empty);
      await liveRow.waitFor({ state: "detached", timeout: 12_000 });
      await list.locator(".au-row", { hasText: "写-审-改" }).waitFor();
      // A ready-made one (新建工作流 offers them): pick who does what, see it drawn, save it.
      if (await page.locator(".wf-row-last").count() < 1) throw new Error("每个工作流应写出最近一次运行");
      if (!(await list.locator(".au-row", { hasText: "写-审-改" }).getByRole("button", { name: "运行", exact: true }).isVisible())) throw new Error("每行应有看得见的「运行」");
      if (await page.locator(".pc > [data-testid=workflow-templates]").count()) throw new Error("有工作流时列表页不该再列一遍模板");
      await clickVisible(page, page.locator(".ph").getByRole("button", { name: "新建工作流" }));
      await page.locator("[data-testid=workflow-new]").waitFor({ timeout: 10_000 });
      await settle(page, 200);
      await shot(page, size, scheme, "workflow-new");
      await clickVisible(page, page.locator("[data-testid=workflow-new] .au-template", { hasText: "改完跑测试" }));
      const mk = page.locator("[data-testid=workflow-make]");
      await mk.waitFor({ timeout: 10_000 });
      await mk.locator("[data-testid=workflow-graph] .wf-node").first().waitFor({ timeout: 5_000 });
      if ((await mk.locator(".wf-node").count()) !== 2) throw new Error("「改完跑测试」应画出两步");
      await settle(page, 200);
      await shot(page, size, scheme, "workflow-make");
      const name = `改完跑测试 ${size.width} ${scheme}`;
      await mk.locator("input.app-input").first().fill(name);
      await clickVisible(page, mk.getByRole("button", { name: "保存工作流" }));
      const det = page.locator("[data-testid=workflow-detail]");
      await det.waitFor({ timeout: 10_000 });
      await det.locator("h1", { hasText: name }).waitFor({ timeout: 10_000 });
      // A new one opens on how it goes; its runs are a tab away.
      await det.locator("[data-testid=workflow-graph] .wf-node", { hasText: "跑测试" }).waitFor({ timeout: 10_000 });
      if (!(await det.locator(".wf-fail-note").count())) throw new Error("走向失败的出口应写在那一步旁边");
      await settle(page, 200);
      await shot(page, size, scheme, "workflow-made");
      await clickVisible(page, det.locator("[data-testid=workflow-tabs]").getByRole("tab", { name: /运行记录/ }));
      await det.locator("[data-testid=workflow-no-runs]").waitFor({ timeout: 10_000 });
      // Run it: the form asks for what it takes; the run opens at once.
      await clickVisible(page, det.locator(".pcd-head").getByRole("button", { name: "运行", exact: true }));
      const form = page.locator("[data-testid=workflow-start]");
      await form.waitFor({ timeout: 10_000 });
      if (!(await form.getByRole("button", { name: "开始运行" }).isDisabled())) throw new Error("没填要改什么时不该能开始");
      await form.locator("textarea").fill("修 Safari 上登录闪退");
      if ((await form.locator("input.app-input").inputValue()) !== "make test") throw new Error("测试命令应带默认值");
      await settle(page, 150);
      await shot(page, size, scheme, "workflow-start");
      await clickVisible(page, form.getByRole("button", { name: "开始运行" }));
      const run = page.locator("[data-testid=workflow-run]");
      await run.waitFor({ timeout: 10_000 });
      await run.locator(".wf-node.is-running").waitFor({ timeout: 10_000 });
      // Back, and remove it again (right-click).
      // Back (the ‹ at the top) to the workflow, and again to the list.
      await navBackClick(page);
      await page.locator("[data-testid=workflow-detail]").waitFor({ timeout: 10_000 });
      await navBackClick(page);
      const row = list.locator(".au-row", { hasText: name });
      await row.waitFor({ timeout: 10_000 });
      await menuPick(page, row, "删除");
      await clickVisible(page, page.locator(".app-modal.app-confirm").getByRole("button", { name: "删除" }));
      await row.waitFor({ state: "detached", timeout: 10_000 });
      // Have an agent write one: it goes to that agent as a task.
      await clickVisible(page, page.locator(".ph").getByRole("button", { name: "新建工作流" }));
      await clickVisible(page, page.locator("[data-testid=workflow-new] .au-template", { hasText: "让 agent 写一个" }));
      const ask = page.locator("[data-testid=workflow-ask]");
      await ask.waitFor({ timeout: 10_000 });
      await ask.locator("textarea").fill("先让 PM 写方案，再审，审过了问我");
      await settle(page, 150);
      await shot(page, size, scheme, "workflow-ask");
      await clickVisible(page, ask.getByRole("button", { name: "取消" }));
      await ask.waitFor({ state: "detached", timeout: 5_000 });
    });

    // A workflow opened: its steps drawn, then its runs; a run: how each
    // step went, a decision to make, each step's chat.
    // Running one that takes many optional inputs (like a release): they
    // fold behind one line saying what they are set to; open, each is a
    // row, a yes/no is a switch, a key without a title reads as a key.
    await step("工作流 · 运行的输入", async () => {
      await go(page, "工作流", narrow);
      const row = page.locator("[data-testid=workflows] .au-row", { hasText: "写-审-改" });
      await row.waitFor({ timeout: 20_000 });
      const detail = /\/app\/hubs\/[^/]+\/workflows\/[^/?]+$/;
      await page.route(detail, async (route) => {
        if (route.request().method() !== "GET") return route.continue();
        const json = await (await route.fetch()).json();
        json.definition = { ...json.definition, inputs: { type: "object", properties: {
          authorization: { type: "string", enum: ["release", "preview"], default: "release", description: "这次是正式发布还是预览" },
          dry_run: { type: "boolean", default: true, description: "只走一遍流程，不真的发" },
          notify_agent: { type: "string" },
          request_task: { type: "string" },
          requested_at: { type: "string" },
          source_sha: { type: "string", description: "要发的提交，不填用 main 最新的" },
          version: { type: "string", title: "版本号" },
        } } };
        await route.fulfill({ json });
      });
      try {
        await clickVisible(page, row.getByRole("button", { name: "运行", exact: true }));
        const form = page.locator("[data-testid=workflow-start]");
        await form.waitFor({ timeout: 10_000 });
        const more = form.locator("[data-testid=workflow-start-optional] .wf-start-more-head");
        await more.waitFor({ timeout: 10_000 });
        if (await form.locator(".wf-start-field").count()) throw new Error("七个可选项应先收起来");
        const sum = await more.innerText();
        if (!sum.includes("release") || !sum.includes("是")) throw new Error(`收起时应写出已填的值，实际「${sum}」`);
        if (await form.getByRole("button", { name: "开始运行" }).isDisabled()) throw new Error("都可选时应能直接开始");
        if (!(await page.locator(".app-modal > p").innerText()).includes("第一步")) throw new Error("说明应写第一步交给谁");
        await settle(page, 150);
        await shot(page, size, scheme, "workflow-start-folded");
        await more.click();
        await form.locator(".wf-start-field").nth(6).waitFor({ timeout: 5_000 });
        const sw = form.getByRole("switch");
        if ((await sw.getAttribute("aria-checked")) !== "true") throw new Error("dry_run 应是开着的开关");
        if (!(await form.locator(".wf-start-name.is-key", { hasText: "source_sha" }).count())) throw new Error("没有标题的输入应按键名显示");
        if (!(await form.getByText("要发的提交，不填用 main 最新的").isVisible())) throw new Error("输入的说明应写在名字下面");
        const box = await page.locator(".app-modal").boundingBox();
        const vh = page.viewportSize().height;
        if (!box || box.y + box.height > vh + 1) throw new Error("运行弹框展开后不该超出窗口");
        await settle(page, 150);
        await shot(page, size, scheme, "workflow-start-open");
        await page.keyboard.press("Escape");
        await form.waitFor({ state: "detached", timeout: 5_000 });
      } finally {
        await page.unroute(detail);
      }
    });

    await step("工作流 · 运行", async () => {
      await go(page, "工作流", narrow);
      const row = page.locator("[data-testid=workflows] .au-row", { hasText: "写-审-改" });
      await row.waitFor({ timeout: 20_000 });
      await clickVisible(page, row.locator(".au-row-main"));
      const det = page.locator("[data-testid=workflow-detail]");
      await det.waitFor({ timeout: 10_000 });
      const tab = (name) => clickVisible(page, det.locator("[data-testid=workflow-tabs]").getByRole("tab", { name }));
      // One that has run opens on its runs: each says what it was about.
      const runs = det.locator("[data-testid=workflow-runs] .wf-run-row");
      await runs.first().waitFor({ timeout: 10_000 });
      if (!(await runs.first().innerText()).includes("导出对话")) throw new Error("运行记录每条应写这次做的是什么");
      await settle(page, 300);
      await shot(page, size, scheme, "workflow-detail");
      await tab("流程");
      await det.locator("[data-testid=workflow-graph] .wf-node", { hasText: "审" }).waitFor({ timeout: 10_000 });
      if (!(await det.locator(".wf-edge.is-back").count())) throw new Error("审没过回到做的那条边应画成回去的虚线");
      if (await det.locator(".wf-edge text", { hasText: "{" }).count()) throw new Error("流程图的边上不该露出数据怎么传的模板");
      if (!(await det.locator(".wf-node", { hasText: "审" }).innerText()).includes("分工：审查")) throw new Error("按分工挑人的一步应写出分工");
      await settle(page, 200);
      await shot(page, size, scheme, "workflow-flow");
      // Inputs and outputs: what a run is given, what each step gets and hands back.
      await tab("输入和输出");
      const io = det.locator("[data-testid=workflow-contracts]");
      await io.scrollIntoViewIfNeeded();
      const ioText = await io.innerText();
      for (const w of ["运行时要填的", "task", "至少 4 个字", "收到", "交回", "approved", "格式 ^feat/", "选一个：就这样 / 不要了"]) {
        if (!ioText.includes(w)) throw new Error(`「输入和输出」里应有「${w}」`);
      }
      await clickVisible(page, io.locator("[data-step=review] .wfc-json").last());
      await io.locator("[data-step=review] .wfc-raw", { hasText: "\"approved\"" }).waitFor({ timeout: 5_000 });
      await settle(page, 200);
      await shot(page, size, scheme, "workflow-contracts");
      await tab(/运行记录/);
      await clickVisible(page, runs.filter({ hasText: "等你决定" }).first());
      const run = page.locator("[data-testid=workflow-run]");
      await run.waitFor({ timeout: 10_000 });
      const steps = run.locator("[data-testid=workflow-step]");
      await steps.nth(4).waitFor({ timeout: 10_000 });
      if (!(await run.locator("h1").innerText()).includes("导出对话")) throw new Error("一次运行的标题应是这次做的事");
      if ((await run.locator("[data-testid=workflow-step] .wf-mark.is-done").count()) < 4) throw new Error("做完的步骤应打勾");
      if (!(await run.locator(".wf-node.is-waiting").count())) throw new Error("等你决定的那一步应标出来");
      if (!(await steps.nth(2).innerText()).includes("第 2 次")) throw new Error("第二轮的「做」应写第 2 次");
      await clickVisible(page, steps.nth(1).getByRole("button", { name: "详情" }));
      await steps.nth(1).locator(".wf-step-detail pre", { hasText: "comments" }).waitFor({ timeout: 5_000 });
      await steps.nth(1).locator(".wf-step-detail", { hasText: "收到的输入" }).locator("pre", { hasText: "feat/export-chat" }).waitFor({ timeout: 5_000 });
      await settle(page, 300);
      await shot(page, size, scheme, "workflow-run");
      // Only one step's times: click it in the drawing.
      await clickVisible(page, run.locator(".wf-node", { hasText: "审" }));
      if ((await steps.count()) !== 2) throw new Error("点「审」只看它的两次");
      await clickVisible(page, run.getByRole("button", { name: "看全部" }));
      // Decide; the run is done.
      const card = run.locator("[data-testid=workflow-decision]");
      await clickVisible(page, card.getByRole("button", { name: "就这样" }));
      await run.locator("[data-testid=workflow-run-state]", { hasText: "完成了" }).waitFor({ timeout: 10_000 });
      if (await card.count()) throw new Error("决定之后卡片应收起");
      await settle(page, 200);
      await shot(page, size, scheme, "workflow-run-done");
      // A step's chat, at its task.
      await clickVisible(page, steps.first().getByRole("button", { name: "看对话" }));
      await page.locator(".conv-detail", { hasText: "导出对话" }).first().waitFor({ timeout: 15_000 });
      await page.locator("[data-testid=via-workflow]").first().waitFor({ timeout: 10_000 });
      if (narrow) await sidebar(page, false);
    });

    // Watching how a workflow goes: its figures, its runs by state; a run's
    // metrics, timeline, files, scores, a step's log, two runs side by side.
    await step("工作流 · 观测", async () => {
      await go(page, "工作流", narrow);
      const row = page.locator("[data-testid=workflows] .au-row", { hasText: "写-审-改" });
      await row.waitFor({ timeout: 20_000 });
      await clickVisible(page, row.locator(".au-row-main"));
      const det = page.locator("[data-testid=workflow-detail]");
      const tab = (name) => clickVisible(page, det.locator("[data-testid=workflow-tabs]").getByRole("tab", { name }));
      await tab("运行情况");
      const stats = det.locator("[data-testid=workflow-stats]");
      await stats.waitFor({ timeout: 10_000 });
      const statsText = await stats.innerText();
      for (const w of ["跑了", "成功率", "用时", "每次花费", "$"]) if (!statsText.includes(w)) throw new Error(`运行情况里应有「${w}」`);
      if ((await det.locator("[data-testid=workflow-recent] .wfo-bar").count()) < 8) throw new Error("最近几次的用时应画成一排柱子");
      const table = det.locator("[data-testid=workflow-step-stats]");
      if (!(await table.innerText()).includes("最近一次失败")) throw new Error("每一步的表里应写出最近一次失败");
      await stats.scrollIntoViewIfNeeded();
      await settle(page, 300);
      await shot(page, size, scheme, "workflow-stats");
      await table.scrollIntoViewIfNeeded();
      await settle(page, 200);
      await shot(page, size, scheme, "workflow-step-stats");
      // Only the failed runs.
      await tab(/运行记录/);
      await clickVisible(page, det.locator("[data-testid=workflow-runs-filter]").getByRole("tab", { name: "失败的" }));
      await page.waitForFunction(() => {
        const rows = [...document.querySelectorAll("[data-testid=workflow-runs] .wf-run-row")];
        return rows.length > 0 && rows.every((r) => r.textContent.includes("失败了"));
      }, null, { timeout: 10_000 });
      await clickVisible(page, det.locator("[data-testid=workflow-runs-filter]").getByRole("tab", { name: "全部" }));
      // The run with the latest score: the export button.
      await tab("运行情况");
      await clickVisible(page, det.locator("[data-testid=workflow-score-stats]").getByRole("button", { name: /最近/ }).first());
      const run = page.locator("[data-testid=workflow-run]");
      const metrics = run.locator("[data-testid=workflow-run-metrics]");
      await metrics.waitFor({ timeout: 10_000 });
      for (const w of ["总用时", "干活", "发了", "$"]) if (!(await metrics.innerText()).includes(w)) throw new Error(`运行的指标里应有「${w}」`);
      const arts = run.locator("[data-testid=workflow-artifacts]");
      await arts.locator("img[alt='设置页截图.png']").first().waitFor({ timeout: 10_000 });
      if (!(await arts.innerText()).includes("改动说明.md")) throw new Error("产物里应有交回的文件");
      await run.locator("[data-testid=workflow-run-scores]", { hasText: "quality" }).waitFor({ timeout: 5_000 });
      await settle(page, 300);
      await shot(page, size, scheme, "workflow-run-metrics");
      await arts.scrollIntoViewIfNeeded();
      await settle(page, 300);
      await shot(page, size, scheme, "workflow-artifacts");
      // The timeline.
      await clickVisible(page, run.locator("[data-testid=workflow-steps-view]").getByRole("tab", { name: "时间线" }));
      const tl = run.locator("[data-testid=workflow-timeline]");
      await tl.waitFor({ timeout: 5_000 });
      if ((await tl.locator(".wfo-tl-row").count()) < 5) throw new Error("时间线上每一步应有一条");
      await tl.scrollIntoViewIfNeeded();
      await settle(page, 300);
      await shot(page, size, scheme, "workflow-timeline");
      // A step's log, from its bar.
      await clickVisible(page, tl.locator(".wfo-tl-row").first());
      const log = page.locator("[data-testid=workflow-step-log]");
      await log.locator(".wfo-log-line", { hasText: "Read web/src/app/Settings.tsx" }).waitFor({ timeout: 10_000 });
      const logText = await log.innerText();
      for (const w of ["交给它", "进展", "回复", "用工具", "用量", "退回"]) if (!logText.includes(w)) throw new Error(`步骤日志里应有「${w}」`);
      await settle(page, 300);
      await shot(page, size, scheme, "workflow-step-log");
      await page.keyboard.press("Escape");
      await log.waitFor({ state: "detached", timeout: 5_000 });
      // A score.
      await clickVisible(page, run.getByRole("button", { name: "打个分" }));
      const form = page.locator("[data-testid=workflow-score]");
      await form.locator("input[inputmode=decimal]").fill("5");
      await form.getByPlaceholder("分").fill("分");
      await clickVisible(page, form.getByRole("button", { name: "记下" }));
      await form.waitFor({ state: "detached", timeout: 5_000 });
      await run.locator("[data-testid=workflow-run-scores] .wfo-score", { hasText: "5分" }).waitFor({ timeout: 10_000 });
      // Side by side with the run before.
      await clickVisible(page, run.getByRole("button", { name: "对比" }));
      const cmp = page.locator("[data-testid=workflow-compare]");
      await cmp.locator(".wfo-tr", { hasText: "总用时" }).waitFor({ timeout: 10_000 });
      if (!(await cmp.innerText()).includes("quality")) throw new Error("对比里应有两次的分数");
      await settle(page, 300);
      await shot(page, size, scheme, "workflow-compare");
      await page.keyboard.press("Escape");
      await cmp.waitFor({ state: "detached", timeout: 5_000 });
      if (narrow) await sidebar(page, false);
    });

    // Editing a workflow: who does each step, timeouts, retries, rounds;
    // saved as a new version.
    await step("工作流 · 编辑", async () => {
      await go(page, "工作流", narrow);
      const row = page.locator("[data-testid=workflows] .au-row", { hasText: "写-审-改" });
      await row.waitFor({ timeout: 20_000 });
      await clickVisible(page, row.locator(".au-row-main"));
      const det = page.locator("[data-testid=workflow-detail]");
      await det.waitFor({ timeout: 10_000 });
      const before = await det.locator(".pcd-sub").innerText();
      await clickVisible(page, det.locator(".pcd-head").getByRole("button", { name: "编辑" }));
      const ed = page.locator("[data-testid=workflow-edit]");
      await ed.locator("[data-testid=workflow-edit-basic]").waitFor({ timeout: 10_000 });
      if (!(await ed.getByRole("button", { name: "保存新版本" }).isDisabled())) throw new Error("没改什么时不该能保存");
      // What a run is given uses a rule the form cannot show: read as words, JSON only when asked.
      const inEd = ed.locator("[data-testid=workflow-edit-inputs]");
      if (!(await inEd.innerText()).includes("至少 4 个字")) throw new Error("表单写不了的规则应写成看得懂的样子");
      if (await inEd.locator("textarea").count()) throw new Error("不该一打开就是 JSON");
      if (!(await inEd.getByRole("button", { name: "用 JSON 改" }).count())) throw new Error("应能「用 JSON 改」");
      await ed.locator(".wf-edit-loop select").selectOption("5");
      // Step 2 (picked in the drawing) goes by role; make it a named agent, then back to a role.
      await clickVisible(page, ed.locator(".wf-node", { hasText: "审" }));
      const st = ed.locator("[data-testid=workflow-edit-step][data-step=review]");
      await st.waitFor({ timeout: 5_000 });
      if ((await st.getByRole("textbox", { name: "第 2 步的分工" }).inputValue()) !== "审查") throw new Error("按分工的一步应带出分工");
      await st.getByRole("combobox", { name: "第 2 步交给谁" }).selectOption({ index: 0 });
      await st.getByRole("textbox", { name: "第 2 步的分工" }).waitFor({ state: "detached", timeout: 5_000 });
      await st.getByRole("combobox", { name: "第 2 步交给谁" }).selectOption("@role");
      if (!(await ed.getByRole("button", { name: "保存新版本" }).isDisabled())) throw new Error("分工空着不该能保存");
      await st.getByRole("textbox", { name: "第 2 步的分工" }).fill("审查");
      // What it hands back: fields.
      const outEd = st.locator("[data-testid=workflow-edit-output]");
      if ((await outEd.locator(".wfc-row").count()) !== 2) throw new Error("「审」交回的应列出 approved 和 comments 两个字段");
      await clickVisible(page, outEd.getByRole("button", { name: "加一个字段" }));
      await outEd.locator(".wfc-row").nth(2).getByRole("textbox", { name: "字段名" }).fill("risk");
      await outEd.locator(".wfc-row").nth(2).getByRole("combobox", { name: "类型" }).selectOption("number");
      await settle(page, 200);
      await shot(page, size, scheme, "workflow-edit");
      // The chips above the drawing pick too.
      await clickVisible(page, ed.locator(".wf-ed-chip", { hasText: "1. 做" }));
      await ed.locator("[data-testid=workflow-edit-step][data-step=write]").waitFor({ timeout: 5_000 });
      await clickVisible(page, ed.getByRole("button", { name: "保存新版本" }));
      await ed.waitFor({ state: "detached", timeout: 10_000 });
      await clickVisible(page, det.locator("[data-testid=workflow-tabs]").getByRole("tab", { name: "流程" }));
      await det.locator(".wf-edge text", { hasText: "最多 5 次" }).waitFor({ timeout: 10_000 });
      if ((await det.locator(".pcd-sub").innerText()) === before) throw new Error("保存后应是新的一版");
    });

    // ⌃Tab: the agents as large faces, last talked to first; letting go of
    // ⌃ opens the one picked (the one before, after a single press).
    await step("切换 agent · ⌃Tab", async () => {
      await openMember(page, narrow, "聊天", "Myco (Grok)");
      await openMember(page, narrow, "聊天", "Review (Codex 云端)");
      if (narrow) await sidebar(page, false);
      await page.keyboard.down("Control");
      await page.keyboard.press("Tab");
      const sw = page.locator("[data-testid=agent-switcher]");
      await sw.waitFor({ timeout: 5_000 });
      // The open chat first; one press picks the next (at work first).
      const picked = (await sw.locator(".asw-name").innerText()).trim();
      if (!picked || picked === "Review (Codex 云端)") throw new Error("按一下 ⌃Tab 应选中另一个 agent");
      if (await sw.locator(".asw-item.is-away").count()) throw new Error("不在线的不该出现在切换框里");
      if (!(await sw.locator(".asw-item").first().getAttribute("title") || "").includes("Review")) throw new Error("正开着的对话应排第一");
      // ← → pick too.
      await page.keyboard.press("ArrowRight");
      const next = (await sw.locator(".asw-name").innerText()).trim();
      if (next === picked) throw new Error("→ 应换到下一个");
      await page.keyboard.press("ArrowLeft");
      if ((await sw.locator(".asw-name").innerText()).trim() !== picked) throw new Error("← 应回到上一个");
      await settle(page, 150);
      await shot(page, size, scheme, "agent-switcher");
      await page.keyboard.up("Control");
      await sw.waitFor({ state: "detached", timeout: 5_000 });
      // (its chat: highlighted in the sidebar; a coordinator's is its project's home)
      await sidebar(page, true);
      await page.locator(".app-sidebar .sp-nav-person.active", { hasText: picked }).first().waitFor({ state: "attached", timeout: 10_000 });
      if (narrow) await sidebar(page, false);
      // Esc puts it away, nothing opened.
      await page.keyboard.down("Control");
      await page.keyboard.press("Backquote");
      await sw.waitFor({ timeout: 5_000 });
      await page.keyboard.press("Escape");
      await page.keyboard.up("Control");
      await sw.waitFor({ state: "detached", timeout: 5_000 });
      await sidebar(page, true);
      if (!(await page.locator(".app-sidebar .sp-nav-person.active", { hasText: picked }).count())) throw new Error("Esc 收起时不该换对话");
      if (narrow) await sidebar(page, false);
    });

    // (待处理, the list of what waits for you, is hidden for now: NOTICES_LIST
    // in AppMode.tsx; its step comes back with it.)

    // A reply with more than words: a diagram (```mermaid) drawn, code in
    // colour, one diagram that does not parse showing why and its source,
    // pictures placed in the text side by side (and not listed again below).
    await step("消息 · 图、代码和插图", async () => {
      await openMember(page, narrow, "聊天", "Review (Codex 云端)");
      if (narrow) await sidebar(page, false);
      await noRound(page);
      const conv = page.locator(".conv-detail:visible").last();
      await conv.locator(".conv-compose-input").fill("画一张架构图");
      await conv.locator(".conv-compose-input").press("Enter");
      const msg = conv.locator(".conv-msg", { has: page.locator(".md-mermaid") }).last();
      await msg.locator(".md-mermaid[data-state=drawn] svg").first().waitFor({ timeout: 30_000 });
      // The reply is in: the run before it is folded to its one line, so
      // read it opened.
      for (const b of await conv.locator(".trace-fold").all()) {
        if ((await b.getAttribute("aria-expanded")) === "false") await b.click();
      }
      // The progress update along the way placed its two sketches in its
      // text: there, side by side, not "not found", not listed again.
      const report = conv.locator(".trace-report", { hasText: "先放两张草图" }).last();
      await report.waitFor({ timeout: 10_000 });
      if (await report.locator(".md-img-missing").count()) throw new Error("进展里引用的附件应能找到");
      if ((await report.locator(".md-gallery img").count()) !== 2) throw new Error("进展里的两张草图应并排显示在正文里");
      if (await report.locator(".trace-report-files").count()) throw new Error("进展正文里已经显示的图不该在下面再列一次");
      const bad = msg.locator(".md-mermaid[data-state=error]");
      await bad.waitFor({ timeout: 15_000 });
      if (!(await bad.locator(".md-mermaid-why").innerText()).includes("没画出来")) throw new Error("画不出来的图应说明原因");
      if (!(await bad.locator(".md-code").isVisible())) throw new Error("画不出来的图应直接显示源码");
      await msg.locator("code.hljs .hljs-keyword").first().waitFor({ timeout: 10_000 });
      // (a long reply starts folded: opened to see it all)
      if (await msg.locator(".md-fold-body.is-collapsed").count()) await msg.locator(".md-fold-btn").click();
      const gallery = msg.locator(".md-gallery:not(.is-captioned) img");
      if ((await gallery.count()) !== 2) throw new Error(`正文里应有两张并排的图，实际 ${await gallery.count()}`);
      // A list whose items start with a picture: rows, picture on the left.
      if ((await msg.locator("li.md-media").count()) !== 2) throw new Error("以图片开头的列表项应排成左图右文");
      const row = await msg.locator("li.md-media").first().evaluate((li) => { const i = li.querySelector("img").getBoundingClientRect(); const t = li.querySelector("strong").getBoundingClientRect(); return { img: i.right, text: t.left, top: Math.abs(i.top - t.top) }; });
      if (row.text < row.img || row.top > 12) throw new Error(`左图右文的排版不对：${JSON.stringify(row)}`);
      // Each picture stays inside its row (not over the line below it).
      const spill = await msg.locator("li.md-media").evaluateAll((lis) => lis.map((li) => Math.round(li.querySelector("img").getBoundingClientRect().bottom - li.getBoundingClientRect().bottom)));
      if (spill.some((d) => d > 0)) throw new Error(`左图右文的图超出了这一行：${spill.join(", ")}px`);
      // Titled pictures side by side: each with its name and line under it.
      const figs = msg.locator(".md-gallery.is-captioned figure");
      if ((await figs.count()) !== 3) throw new Error(`带说明的图片组应有三张，实际 ${await figs.count()}`);
      if ((await figs.nth(1).locator("figcaption").innerText()).replace(/\s+/g, " ").trim() !== "棕色香菇 自然、食物") throw new Error("图片下面应显示名字和说明");
      await page.waitForFunction(() => [...document.querySelectorAll(".md-gallery img")].every((i) => i.complete && i.naturalWidth > 0), null, { timeout: 10_000 });
      await msg.locator(".md-gallery.is-captioned").evaluate((el) => el.scrollIntoView({ block: "center" }));
      await settle(page, 300);
      await shot(page, size, scheme, "message-rich-cards");
      // The two placed in the text are not listed again; the log still is.
      if (await msg.locator(".conv-shots").count()) throw new Error("正文里已经显示的图不该在下面再列一次");
      await msg.locator(".conv-attach-list", { hasText: "build.log" }).waitFor({ timeout: 5_000 });
      await msg.locator(".md-mermaid").first().evaluate((el) => el.scrollIntoView({ block: "start" }));
      await settle(page, 300);
      await shot(page, size, scheme, "message-rich");
      // The diagram opens large; so do the pictures.
      await msg.locator(".md-mermaid[data-state=drawn] .md-mermaid-pic").first().click();
      const lb = page.locator(".lightbox");
      await lb.waitFor({ timeout: 5_000 });
      await settle(page, 200);
      await shot(page, size, scheme, "message-rich-diagram");
      await page.keyboard.press("Escape");
      await lb.waitFor({ state: "detached", timeout: 5_000 });
      await gallery.nth(1).click();
      await lb.waitFor({ timeout: 5_000 });
      await page.keyboard.press("Escape");
      await lb.waitFor({ state: "detached", timeout: 5_000 });
      if (narrow) await sidebar(page, false);
    });

    // A ```myco-ui block (ui/UiBlock.tsx): the catalog's components drawn
    // in place of its JSON; an unknown one is a small note; a reply button
    // puts its words in the box.
    await step("消息 · 界面块", async () => {
      await openMember(page, narrow, "聊天", "Review (Codex 云端)");
      if (narrow) await sidebar(page, false);
      await noRound(page);
      const conv = page.locator(".conv-detail:visible").last();
      await conv.locator(".conv-compose-input").fill("做一下发版检查");
      await conv.locator(".conv-compose-input").press("Enter");
      const msg = conv.locator(".conv-msg", { has: page.locator(".ui-root") }).last();
      await msg.locator(".ui-root .ui-card").first().waitFor({ timeout: 30_000 });
      if (await msg.locator(".md-fold-body.is-collapsed").count()) await msg.locator(".md-fold-btn").click();
      if (await msg.getByText('"type": "Card"').count()) throw new Error("界面块不该显示成 JSON 原文");
      for (const [sel, n] of [[".ui-metric", 3], [".ui-steps li", 4], [".ui-gallery figure", 3], [".ui-media li", 1], [".ui-kv dt", 2], [".ui-table tbody tr", 2], [".ui-btn", 3]]) {
        const c = await msg.locator(sel).count();
        if (c !== n) throw new Error(`${sel} 应有 ${n} 个，实际 ${c}`);
      }
      await msg.locator(".ui-unknown", { hasText: "Sparkles" }).waitFor({ timeout: 5_000 });
      await page.waitForFunction(() => [...document.querySelectorAll(".ui-gallery img")].length === 3 && [...document.querySelectorAll(".ui-gallery img")].every((i) => i.complete && i.naturalWidth > 0), null, { timeout: 10_000 });
      // The pictures it shows are not listed again below.
      if (await msg.locator(".conv-shots").count()) throw new Error("界面块里用过的图不该在下面再列一次");
      await msg.locator(".ui-card").first().evaluate((el) => el.scrollIntoView({ block: "start" }));
      await settle(page, 300);
      await shot(page, size, scheme, "message-ui");
      // (and the whole block on its own, top to bottom)
      await page.setViewportSize({ width: size.width, height: 2600 });
      await settle(page, 300);
      await msg.locator(".ui-root").first().evaluate((el) => el.scrollIntoView({ block: "center" }));
      await settle(page, 200);
      await msg.locator(".ui-root").first().screenshot({ path: path.join(OUT, `${size.width}x${size.height}-${scheme}-message-ui-block.png`) });
      await page.setViewportSize(size);
      await settle(page, 300);
      // Tabs: the changes, then the chart.
      await msg.locator(".ui-tabs").getByRole("tab", { name: "改动" }).click();
      await msg.locator(".ui-file").first().waitFor({ timeout: 5_000 });
      await msg.locator(".ui-tabs").getByRole("tab", { name: "体积" }).click();
      if ((await msg.locator(".ui-chart-xy rect").count()) !== 8) throw new Error("柱状图应有 8 根柱子");
      await msg.locator(".ui-gallery").evaluate((el) => el.scrollIntoView({ block: "center" }));
      await settle(page, 200);
      await shot(page, size, scheme, "message-ui-more");
      // 「发吧」: into the box, not sent.
      await msg.locator(".ui-btn", { hasText: "发吧" }).click();
      await page.waitForFunction(() => (document.querySelector(".conv-detail .conv-compose-input")?.value || "") === "发吧", null, { timeout: 5_000 });
      await conv.locator(".conv-compose-input").fill("");
      if (narrow) await sidebar(page, false);
    });

    // 专注模式: ⋯ › 专注模式 (or ⌘⇧F) leaves one chat alone in the middle;
    // ⌃Tab still switches; Esc puts everything back.
    await step("专注模式", async () => {
      await openMember(page, narrow, "聊天", "Review (Codex 云端)");
      // (narrow: the sidebar slides away first; a click on ⋯ while it
      // still covers the chat does not reach the button)
      if (narrow) {
        await sidebar(page, false);
        await page.locator(".app-sidebar").waitFor({ state: "hidden", timeout: 5_000 });
      }
      const conv = page.locator(".conv-detail:visible").last();
      const item = page.locator(".conv-menu").getByRole("menuitem", { name: /专注模式/ });
      // The menu is open when its item shows; a click that landed while
      // the chat was still settling opens nothing, so it is tried again.
      for (let i = 0; ; i++) {
        await clickVisible(page, conv.getByRole("button", { name: "更多" }).first());
        if (await item.waitFor({ timeout: 3_000 }).then(() => true, () => false)) break;
        if (i === 2) throw new Error("⋯ 菜单点了三次都没打开");
        await page.keyboard.press("Escape");
      }
      if (!/⌘⇧F|Ctrl\+Shift\+F/.test(await item.innerText())) throw new Error("菜单里应写着专注模式的快捷键");
      await item.click();
      await page.locator(".app-shell.is-focus").waitFor({ timeout: 5_000 });
      for (const sel of [".app-sidebar", ".app-crumbbar", ".sp-side", ".sp-strip", ".sp-pane-zoom"]) {
        if (await page.locator(sel).first().isVisible().catch(() => false)) throw new Error(`专注模式下 ${sel} 应藏起来`);
      }
      if ((await page.locator("[data-pane]:visible").count()) !== 1) throw new Error("专注模式下只留一栏");
      const box = await page.locator(".conv-detail:visible").first().boundingBox();
      const vw = page.viewportSize().width;
      if (!box || Math.abs(box.x + box.width / 2 - vw / 2) > 24) throw new Error("对话应在中间");
      const ex = await page.locator(".focus-exit").boundingBox();
      if (!ex || ex.x < box.x + box.width) throw new Error("退出按钮不该压在对话上");
      await page.locator(".focus-exit").waitFor({ timeout: 5_000 });
      // A pinned tab above the chat: its row lines up too.
      // (as whoever this App is on the hub now: read off its own request,
      // asked for again here; the resource timing buffer is emptied first,
      // as a long run fills it and later requests are no longer recorded)
      await page.evaluate(() => {
        performance.clearResourceTimings();
        performance.setResourceTimingBufferSize(1000);
        window.dispatchEvent(new CustomEvent("myco-pins-changed", { detail: { hubId: "hub_studio" } }));
      });
      const pinAs = await page.waitForFunction(() => {
        const hit = performance.getEntriesByType("resource").map((e) => e.name).filter((n) => n.includes("/pins?with=review-cloud")).pop();
        return hit ? new URL(hit).searchParams.get("a") || "" : null;
      }, null, { timeout: 10_000 }).then((h) => h.jsonValue());
      const asQ = pinAs ? `&a=${encodeURIComponent(pinAs)}` : "";
      const pinApi = (method, path, data) => fetch(`http://${HOST}:${mockPort()}/app/hubs/hub_studio/pins${path}`, { method, headers: { "Content-Type": "application/json" }, body: data ? JSON.stringify(data) : undefined });
      for (const p of (await (await pinApi("GET", `?with=review-cloud${asQ}`)).json()).pins) await pinApi("DELETE", `/${p.id}?with=review-cloud${asQ}`);
      await pinApi("POST", "", { ...(pinAs ? { a: pinAs } : {}), with: "review-cloud", kind: "link", target: "http://192.168.1.20:7780/pages/pg_release", title: "审查清单", by: "review-cloud" });
      await page.evaluate(() => window.dispatchEvent(new CustomEvent("myco-pins-changed", { detail: { hubId: "hub_studio" } })));
      await page.locator(".conv-detail:visible .pin-bar").first().waitFor({ timeout: 10_000 });
      // The header's line, the pinned row's and the box you write in end at
      // the same place. Read at rest: the pointer moved off the chat (it
      // was left on the ⋯ menu, over the header, whose buttons fade in on
      // hover), and no transition running (entering focus slides the main
      // area's margin away over 0.18s, which widens the column at 760);
      // all of them in one frame, so none is measured mid-change.
      await page.mouse.move(2, page.viewportSize().height - 2);
      await transitionsDone(page);
      const edges = await page.locator(".conv-detail:visible").first().evaluate((d) => {
        const r = (el) => { if (!el) return null; const b = el.getBoundingClientRect(); return { x: b.x, right: b.right }; };
        return {
          box: r(d.querySelector(".conv-compose-box")),
          // (the top block only when the chat has a plan, a goal or a watch)
          bars: [".conv-head", ".pin-bar", ".conv-tops"].map((sel) => ({ sel, b: r(d.querySelector(`:scope > ${sel}`)) })).filter((x) => x.sel !== ".conv-tops" || x.b),
        };
      });
      for (const { sel, b } of edges.bars) {
        const cbox = edges.box;
        if (!b || !cbox || Math.abs(b.x - cbox.x) > 2 || Math.abs(b.right - cbox.right) > 2) {
          throw new Error(`专注模式的 ${sel} 应和输入框对齐（${b?.x}–${b?.right}，输入框 ${cbox?.x}–${cbox?.right}）`);
        }
      }
      // Quiet chrome: the head is the name alone; its buttons are faint
      // until pointed at; the plan and goal are not a card.
      const quiet = await page.locator(".conv-detail:visible").first().evaluate((d) => {
        const head = d.querySelector(":scope > .conv-head");
        const shown = (el) => !!el && el.getClientRects().length > 0 && getComputedStyle(el).display !== "none";
        const more = head?.querySelector(".conv-head-actions > *");
        const tops = d.querySelector(":scope > .conv-tops");
        return {
          face: shown(head?.querySelector(".conv-head-faces")),
          line: shown(head?.querySelector(".conv-head-titles p")),
          rule: head ? getComputedStyle(head).borderBottomWidth : "",
          button: more ? Number(getComputedStyle(more).opacity) : 1,
          card: tops ? getComputedStyle(tops).borderTopWidth !== "0px" || getComputedStyle(tops).borderRadius !== "0px" : false,
        };
      });
      if (quiet.face || quiet.line) throw new Error("专注模式下标题只留名字：不显示头像和描述");
      if (quiet.rule !== "0px") throw new Error("专注模式下标题下不该有分隔线");
      if (quiet.button > 0.5) throw new Error(`专注模式下标题的按钮应淡（像退出按钮），实际不透明度 ${quiet.button}`);
      if (quiet.card) throw new Error("专注模式下计划和目标不该是一张带框的卡片");
      await settle(page, 250);
      await shot(page, size, scheme, "focus-mode");
      // The background: the quiet button beside the way out opens its panel.
      const colourOf = (sel) => page.locator(sel).first().evaluate((el) => getComputedStyle(el).backgroundColor);
      const themeBg = await colourOf(".app-shell");
      await clickVisible(page, page.locator(".focus-tone"));
      const pop = page.locator(".focus-bg-pop");
      await pop.waitFor({ timeout: 5_000 });
      if ((await pop.locator(".focus-bg-tile").count()) < 12) throw new Error("专注背景应有十几种可选");
      await pop.getByRole("radio", { name: "纸张" }).click();
      await page.locator(".app-shell[data-focus-bg=paper]").waitFor({ timeout: 5_000 });
      if ((await colourOf(".app-main")) === themeBg) throw new Error("整个页面换成纸张，对话也应换色");
      await settle(page, 200);
      await shot(page, size, scheme, "focus-bg-panel");
      // Outside only: the chat keeps the theme's colour, around it changes.
      await pop.getByRole("radio", { name: "只改外面" }).click();
      await page.locator(".app-shell[data-focus-scope=outside]").waitFor({ timeout: 5_000 });
      if ((await colourOf(".sp-main")) !== themeBg) throw new Error("只改外面时，对话应保持主题的底色");
      if ((await colourOf(".app-shell")) === themeBg) throw new Error("只改外面时，对话外面应换色");
      // Esc closes the panel, not 专注模式.
      await page.keyboard.press("Escape");
      await pop.waitFor({ state: "detached", timeout: 5_000 });
      if (!(await page.locator(".app-shell.is-focus").count())) throw new Error("Esc 应只关掉背景面板");
      await settle(page, 200);
      await shot(page, size, scheme, "focus-bg-outside");
      // A pattern, outside only.
      await clickVisible(page, page.locator(".focus-tone"));
      await pop.getByRole("radio", { name: "点阵" }).click();
      await page.locator(".app-shell[data-focus-kind=pattern]").waitFor({ timeout: 5_000 });
      await page.mouse.click(5, 400);
      await pop.waitFor({ state: "detached", timeout: 5_000 });
      await settle(page, 200);
      await shot(page, size, scheme, "focus-bg-dots");
      // A colour of your own (the system's picker): it applies to the theme
      // you are in; one the words cannot be read on says so, with a way out.
      await clickVisible(page, page.locator(".focus-tone"));
      await pop.getByRole("radio", { name: "整个页面" }).click();
      const picker = pop.locator("input[type=color]");
      const good = scheme === "dark" ? "#24323a" : "#fbe9d0";
      await picker.fill(good);
      await page.locator(".app-shell[data-focus-bg=custom]").waitFor({ timeout: 5_000 });
      const want = `rgb(${[1, 3, 5].map((i) => parseInt(good.slice(i, i + 2), 16)).join(", ")})`;
      if ((await colourOf(".app-main")) !== want) throw new Error(`自定义颜色应成为背景：${await colourOf(".app-main")}，应为 ${want}`);
      if (await pop.locator(".focus-bg-hint").count()) throw new Error("能看清的颜色不该提示");
      await picker.fill(scheme === "dark" ? "#f0f0f0" : "#202020");
      await pop.locator(".focus-bg-hint").waitFor({ timeout: 5_000 });
      await settle(page, 200);
      await shot(page, size, scheme, "focus-bg-custom-hint");
      await pop.locator(".focus-bg-hint").getByRole("button", { name: "改成只改外面" }).click();
      await page.locator(".app-shell[data-focus-scope=outside]").waitFor({ timeout: 5_000 });
      await picker.fill(good);
      await page.keyboard.press("Escape");
      await pop.waitFor({ state: "detached", timeout: 5_000 });
      // Back to how it was, for the steps after.
      await clickVisible(page, page.locator(".focus-tone"));
      await pop.getByRole("radio", { name: "整个页面" }).click();
      await pop.getByRole("radio", { name: "跟随主题" }).click();
      await page.locator(".app-shell[data-focus-bg]").waitFor({ state: "detached", timeout: 5_000 });
      await page.keyboard.press("Escape");
      await pop.waitFor({ state: "detached", timeout: 5_000 });
      for (const p of (await (await pinApi("GET", `?with=review-cloud${asQ}`)).json()).pins) await pinApi("DELETE", `/${p.id}?with=review-cloud${asQ}`);
      await page.evaluate(() => window.dispatchEvent(new CustomEvent("myco-pins-changed", { detail: { hubId: "hub_studio" } })));
      // ⌃Tab still switches, and the one opened stays alone.
      // (the chat shown: the start of its pane; the sidebar may be closed)
      const activeChat = async () => ((await page.locator("[data-pane]:visible").first().innerText().catch(() => "")) || "").slice(0, 80);
      const before = await activeChat();
      await page.keyboard.down("Control");
      await page.keyboard.press("Tab");
      await page.locator("[data-testid=agent-switcher]").waitFor({ timeout: 5_000 });
      await page.keyboard.up("Control");
      await page.locator("[data-testid=agent-switcher]").waitFor({ state: "detached", timeout: 5_000 });
      await settle(page, 400);
      if (!(await page.locator(".app-shell.is-focus").count())) throw new Error("⌃Tab 换对话后应还在专注模式");
      if ((await activeChat()) === before) throw new Error("⌃Tab 应换到别的对话");
      if ((await page.locator("[data-pane]:visible").count()) !== 1) throw new Error("换过去的对话也只留一栏");
      // Esc leaves; the key comes back in.
      await page.keyboard.press("Escape");
      await page.locator(".app-shell.is-focus").waitFor({ state: "detached", timeout: 5_000 });
      if (!(await page.locator(".app-crumbbar").isVisible())) throw new Error("退出专注后顶栏应回来");
      await page.keyboard.press("ControlOrMeta+Shift+KeyF");
      await page.locator(".app-shell.is-focus").waitFor({ timeout: 5_000 });
      // ⌘⇧F is focus mode only, not the search in the chat (⌘F) as well.
      await settle(page, 200);
      if (await page.locator(".conv-search").first().isVisible().catch(() => false)) throw new Error("⌘⇧F 不该同时打开对话里的搜索");
      await clickVisible(page, page.locator(".focus-exit"));
      await page.locator(".app-shell.is-focus").waitFor({ state: "detached", timeout: 5_000 });
      if (narrow) await sidebar(page, false);
    });

    // ‹ › at the top: back to where you were and forward again, pages and
    // what they had open; no back buttons on the pages themselves.
    await step("导航 · 后退前进", async () => {
      await go(page, "工作流", narrow);
      const row = page.locator("[data-testid=workflows] .au-row", { hasText: "写-审-改" });
      await clickVisible(page, row.locator(".au-row-main"));
      const det = page.locator("[data-testid=workflow-detail]");
      await det.waitFor({ timeout: 10_000 });
      if (await page.locator(".pcd-back").count()) throw new Error("页面里不该再有返回按钮");
      await clickVisible(page, det.locator("[data-testid=workflow-runs] .wf-run-row").first());
      await page.locator("[data-testid=workflow-run]").waitFor({ timeout: 10_000 });
      await settle(page, 200);
      await shot(page, size, scheme, "nav-arrows");
      await navBackClick(page);
      await det.waitFor({ timeout: 10_000 });
      await navBackClick(page);
      await page.locator("[data-testid=workflows]").waitFor({ timeout: 10_000 });
      await clickVisible(page, page.locator("[data-testid=nav-arrows]").getByRole("button", { name: "前进" }));
      await det.waitFor({ timeout: 10_000 });
      await page.keyboard.press("Control+BracketRight");
      await page.locator("[data-testid=workflow-run]").waitFor({ timeout: 10_000 });
      await page.keyboard.press("Control+BracketLeft");
      await det.waitFor({ timeout: 10_000 });
      if (narrow) await sidebar(page, false);
    });

    // "/" in the box: a menu of commands above it (the ⋯ menu's things),
    // narrowed as you type; Enter runs one and the "/…" goes.
    await step("单聊 · 斜杠命令", async () => {
      await openMember(page, narrow, "聊天", "Myco (Grok)");
      const box = page.locator(".conv-detail .conv-compose-input");
      await box.fill("");
      await box.focus();
      await page.keyboard.type("/");
      const menu = page.locator("[data-testid=slash-menu]");
      await menu.waitFor({ timeout: 5_000 });
      const labels = (await menu.locator(".slash-label").allInnerTexts()).map((t) => t.trim());
      for (const want of ["导出这段对话", "在这段对话里找", "文件和应用"]) if (!labels.includes(want)) throw new Error(`斜杠菜单应有「${want}」，实际 ${labels.join("、")}`);
      // (a goal it already has: no 设定目标 for it, as in the ⋯ menu)
      if (labels.includes("设定目标") === !!(await page.locator(".conv-detail [data-testid=goal-bar], .conv-detail .goal-bar").count())) throw new Error("有目标时斜杠菜单不该再给「设定目标」，没有时应给");
      const fit = await page.evaluate(() => {
        const m = document.querySelector("[data-testid=slash-menu]").getBoundingClientRect();
        const b = document.querySelector(".conv-detail .conv-compose-box").getBoundingClientRect();
        return { left: Math.round(m.left - b.left), right: Math.round(b.right - m.right), above: Math.round(b.top - m.bottom) };
      });
      if (Math.abs(fit.left) > 1 || Math.abs(fit.right) > 1 || fit.above < 2) throw new Error(`斜杠菜单应在输入框正上方、和它一样宽：${JSON.stringify(fit)}`);
      await settle(page, 150);
      await shot(page, size, scheme, "chat-slash-menu");
      // Esc leaves it (the "/" stays); typing on narrows it.
      await page.keyboard.press("Escape");
      await menu.waitFor({ state: "detached", timeout: 3_000 });
      if ((await box.inputValue()) !== "/") throw new Error("Esc 只关菜单，不该清掉输入");
      await page.keyboard.type("dao");
      await menu.waitFor({ timeout: 3_000 });
      const narrowed = (await menu.locator(".slash-label").allInnerTexts()).map((t) => t.trim());
      if (narrowed.length !== 1 || narrowed[0] !== "导出这段对话") throw new Error(`「/dao」应只剩导出，实际 ${narrowed.join("、")}`);
      await page.keyboard.press("Enter");
      const dlg = page.locator("[data-testid=export-chat]");
      await dlg.waitFor({ timeout: 10_000 });
      if ((await box.inputValue()) !== "") throw new Error("执行命令后输入框里的「/…」应清掉");
      // (closed with its own button: an Esc may first close a popover left
      // open under the pointer by an earlier step)
      await clickVisible(page, dlg.getByRole("button", { name: "取消", exact: true }));
      await dlg.waitFor({ state: "detached", timeout: 5_000 });
      // The goal, in a chat with none yet.
      let goalChat = "";
      for (const name of ["MCP Claude", "临时 Codex", "legacy-codex", "Review (Codex 云端)"]) {
        try { await openMember(page, narrow, "聊天", name); } catch { continue; }
        await box.fill("/mubiao");
        if (await menu.count()) { goalChat = name; break; }
        await box.fill("");
      }
      if (!goalChat) throw new Error("应有一个没设目标的会话能用「/mubiao」设定目标");
      await box.fill("");
      await box.focus();
      await page.keyboard.type("/mubiao");
      await menu.waitFor({ timeout: 3_000 });
      await page.keyboard.press("Enter");
      const goal = page.locator(".goal-dialog");
      await goal.waitFor({ timeout: 5_000 });
      await clickVisible(page, goal.getByRole("button", { name: "取消", exact: true }));
      await goal.waitFor({ state: "detached", timeout: 5_000 });
      // Nothing matching: no menu, the text is a message as typed.
      await box.focus();
      await page.keyboard.type("/xyz");
      await page.waitForTimeout(200);
      if (await menu.count()) throw new Error("没有匹配的命令时不该出菜单");
      await box.fill("");
    });

    // A conversation is exported from its header: Markdown for people or
    // JSON Lines for programs, saved to Downloads.
    await step("单聊 · 导出对话", async () => {
      await openMember(page, narrow, "聊天", "Myco (Grok)");
      await clickVisible(page, page.locator("[data-testid=chat-more]").first());
      await clickVisible(page, page.locator(".conv-menu").getByRole("menuitem", { name: "导出这段对话" }));
      const dlg = page.locator("[data-testid=export-chat]");
      await dlg.waitFor({ timeout: 10_000 });
      await clickVisible(page, dlg.getByRole("checkbox"));
      await settle(page, 200);
      await shot(page, size, scheme, "export-chat");
      await clickVisible(page, page.getByRole("button", { name: "导出", exact: true }));
      await dlg.locator("[data-testid=export-saved]").waitFor({ timeout: 20_000 });
      const md = await (await fetch(`http://${HOST}:${mockPort()}/app/mock/last-export`)).json();
      if (!/\.md$/.test(md.name) || !md.name.includes("Myco (Grok)")) throw new Error(`导出的文件名不对：「${md.name}」`);
      for (const want of ["# 和 Myco (Grok) 的对话", "**你** → Myco (Grok)", "把 release 分支的 Go 测试跑一遍"]) {
        if (!md.content.includes(want)) throw new Error(`导出的 Markdown 里应有「${want}」`);
      }
      // JSON Lines: one message per line, each a whole object.
      await clickVisible(page, dlg.getByRole("tab", { name: "JSONL" }));
      await clickVisible(page, page.getByRole("button", { name: "导出", exact: true }));
      await page.waitForFunction(async () => true);
      for (let i = 0; ; i++) {
        const j = await (await fetch(`http://${HOST}:${mockPort()}/app/mock/last-export`)).json();
        if (/\.jsonl$/.test(j.name || "")) {
          const rows = j.content.trim().split("\n").map((l) => JSON.parse(l));
          if (!rows.length || !rows.every((r) => r.id && r.from && r.to && "body" in r)) throw new Error("JSONL 每行应是一条完整的消息");
          break;
        }
        if (i > 50) throw new Error("没导出 JSONL");
        await settle(page, 200);
      }
      await clickVisible(page, dlg.getByRole("button", { name: "好" }));
      await dlg.waitFor({ state: "hidden", timeout: 5_000 });
    });

    // A task the hub gave up on (taken, never started on) says so in words,
    // not the hub's reason, and is sent again with one click.
    await step("单聊 · 没送到可以重新发送", async () => {
      await openMember(page, narrow, "聊天", "Myco (Grok)");
      const failed = page.locator("[data-failed]").last();
      await failed.waitFor({ timeout: 20_000 });
      const said = compactText(await failed.innerText());
      if (!said.includes("没送到") || /delivery attempts|acknowledged/.test(said)) throw new Error(`没送到的说明应该是人话，实际「${said}」`);
      if (/delivery attempts/.test(await page.locator(".conv-detail").first().innerText())) throw new Error("气泡下不该再出现英文原因");
      await settle(page, 200);
      await shot(page, size, scheme, "failed-retry");
      const before = await page.locator(".conv-msg.is-me", { hasText: "README 的截图换成新版的。" }).count();
      await clickVisible(page, failed.getByRole("button", { name: "重新发送" }));
      await page.waitForFunction((n) => [...document.querySelectorAll(".conv-msg.is-me")].filter((x) => (x.textContent || "").includes("README 的截图换成新版的。")).length > n, before, { timeout: 10_000 });
    });

    // A terminal is a view of a computer: no list of them in the sidebar.
    // Its settings are on its computer's page (权限): rename it, go straight
    // to removing it, and 打开终端 shows it on that page's 终端 tab.
    await step("电脑 · 终端的设置", async () => {
      await sidebar(page, true);
      if (await page.locator(".sp-nav-pcs, .sp-nav-pc").count()) throw new Error("侧栏不该再有「终端」");
      if (narrow) await sidebar(page, false);
      await go(page, "电脑", narrow);
      await clickVisible(page, page.locator(".pc-card", { hasText: "Studio Mac" }));
      await pcTab(page, "权限");
      const term = page.locator(".pc-term").filter({ has: page.locator(".pc-row-name", { hasText: /^~$/ }) });
      const set = page.locator("[data-testid=computer-settings]");
      await clickVisible(page, term.getByRole("button", { name: "设置", exact: true }));
      await set.waitFor({ timeout: 10_000 });
      const nameBox = set.getByRole("textbox", { name: "名字" });
      const oldName = (await nameBox.inputValue()).trim();
      const newName = `电脑 ${size.width} ${scheme}`;
      await nameBox.fill(newName);
      await nameBox.press("Enter");
      await set.getByText("已改").waitFor({ timeout: 10_000 });
      await settle(page, 200);
      await shot(page, size, scheme, "computer-rename");
      // Removing asks first (cancelled here).
      await clickVisible(page, set.getByRole("button", { name: "移除这个终端" }));
      const sure = page.locator(".app-modal.app-confirm");
      await sure.waitFor({ timeout: 5_000 });
      await clickVisible(page, sure.getByRole("button", { name: "取消" }));
      await sure.waitFor({ state: "hidden", timeout: 5_000 });
      // Back to its name for the steps after this one.
      if (!(await set.isVisible())) await clickVisible(page, term.getByRole("button", { name: "设置", exact: true }));
      await nameBox.fill(oldName);
      await nameBox.press("Enter");
      await page.waitForFunction(async (want) => {
        const ov = await (await fetch("/app/overview")).json();
        const a = ov.hubs.find((h) => h.id === "hub_studio")?.overview.agents.find((x) => x.agent.name === "demo-shell")?.agent;
        return (a?.display_name || "") === want;
      }, oldName, { timeout: 10_000, polling: 500 });
      // 打开终端: on this computer's page, the 终端 tab.
      await clickVisible(page, set.getByRole("button", { name: "打开终端" }));
      await set.waitFor({ state: "hidden", timeout: 5_000 });
      await page.locator("[data-testid=pc-terminal] .conv-detail").waitFor({ timeout: 20_000 });
      const terminalLabel = await selectedPcTabLabel(page);
      if (terminalLabel !== "终端") throw new Error(`设置里的「打开终端」应切到电脑页的「终端」，实际「${terminalLabel}」`);
    });

    // A command another agent left on a computer: the sidebar dot turns
    // amber (it is "working", but nothing is moving), and the terminal says
    // so above it, with a way to stop it.
    // Computers behind the latest myco: upgraded from the App, all at once
    // or one by one; one that cannot start sessions gets the command.
    await step("电脑 · 一键升级 myco", async () => {
      await go(page, "电脑", narrow);
      const all = page.locator("[data-testid=upgrade-all]");
      await all.waitFor({ timeout: 15_000 });
      // One quiet line; the computers fold out under 详情, and each card says 可升级.
      await page.locator(".pc-card", { hasText: "Office PC" }).locator("[data-testid=pc-upgradable]").waitFor({ timeout: 5_000 });
      if (await page.locator(".pc-card", { hasText: "Studio Mac" }).locator("[data-testid=pc-upgradable]").count()) throw new Error("最新的电脑不该标可升级");
      await clickVisible(page, all.getByRole("button", { name: "详情" }));
      const text = compactText(await all.innerText());
      for (const want of ["Office PC", "Bench Linux", "全部升级（1 台）"]) {
        if (!text.includes(want)) throw new Error(`升级提示应写到「${want}」，实际「${text}」`);
      }
      await settle(page, 300);
      await shot(page, size, scheme, "computers-upgrade");
      await clickVisible(page, all.getByRole("button", { name: /全部升级/ }));
      await all.locator(".mu-state", { hasText: "已升级到" }).waitFor({ timeout: 15_000 });
      // One that cannot be reached is told the command, on its own page.
      await clickVisible(page, page.locator(".pc-card", { hasText: "Bench Linux" }));
      const one = page.locator("[data-testid=machine-upgrade]");
      await one.locator("code", { hasText: "myco upgrade" }).waitFor({ timeout: 10_000 });
      await settle(page, 300);
      await shot(page, size, scheme, "computer-upgrade-command");
      await page.evaluate(async () => { await fetch("/app/mock/machine", { method: "POST" }); });
      // Closed, it stays closed (until a newer release is out).
      await go(page, "电脑", narrow);
      await all.waitFor({ timeout: 15_000 });
      await clickVisible(page, all.locator("[data-testid=upgrade-all-close]"));
      await all.waitFor({ state: "detached", timeout: 5_000 });
      await go(page, "成员", narrow);
      await go(page, "电脑", narrow);
      await settle(page, 400);
      if (await all.count()) throw new Error("关掉的升级提示又出现了");
      await page.evaluate(() => localStorage.removeItem("myco.upgradeAll.dismissed"));
    });

    // A workspace behind the latest myco: upgraded from Settings, which
    // waits for it to come back on the new version.
    // A workspace's backups, for its owner: made daily on the server; a
    // copy kept on this computer; backed up now and saved here.
    await step("设置 · 工作区备份", async () => {
      await go(page, "设置", narrow);
      const dialog = page.locator("[data-testid=settings-dialog]");
      await clickVisible(page, page.locator(".app-settings-tab", { hasText: "工作区" }).first());
      const row = dialog.locator("[data-testid=backup-row]").first();
      await row.waitFor({ timeout: 15_000 });
      if (!(await row.innerText()).includes("最近一次")) throw new Error("备份一行应写最近一次是什么时候");
      await row.scrollIntoViewIfNeeded();
      await clickVisible(page, row.getByRole("button", { name: "管理" }));
      const bd = page.locator("[data-testid=backup-dialog]");
      await bd.waitFor();
      const modal = page.getByRole("dialog", { name: "工作区备份" });
      const hub = await row.getAttribute("data-hub-id");
      const fixture = async input => {
        const response = await page.request.post(`${r.base}/app/mock/backup-job`, {data:{hub,...input}});
        if (!response.ok()) throw Error("Could not configure backup fixture");
      };
      // A retry only cleans up this scenario's previous delayed job, keeping
      // its archives, workspace membership and all unrelated fixtures intact.
      await fixture({release:true});
      await page.waitForFunction(async hub => !["creating","downloading"].includes((await (await fetch(`/app/hubs/${encodeURIComponent(hub)}/backups/job`)).json())?.state),hub,{timeout:15000});
      await fixture({reset_job:true});
      const capture = async slug => {
        await settle(page,300);await page.evaluate(() => document.fonts.ready);
        if(BROWSER!=="chromium"){await shot(page,size,scheme,slug);return;}
        const session=await context.newCDPSession(page);
        try {const {data}=await session.send("Page.captureScreenshot",{format:"png",fromSurface:true,captureBeyondViewport:false,clip:{x:0,y:0,width:size.width,height:size.height,scale:2}});await writeFile(path.join(OUT,`${size.width}x${size.height}-${scheme}-${slug}-2x.png`),Buffer.from(data,"base64"));}
        finally {await session.detach();}
      };
      if (await modal.getByRole("switch").getAttribute("aria-checked")!=="true") await clickVisible(page, modal.getByRole("switch"));
      await modal.locator("[role=switch][aria-checked=true]").waitFor({ timeout: 10_000 });
      await fixture({hold:true});
      await clickVisible(page, modal.getByRole("button", { name: "立即备份并存到这台电脑" }));
      await modal.getByTestId("backup-progress").waitFor();
      if(await modal.getByRole("button",{name:"关闭",exact:true}).isDisabled()) throw Error("Background backup prevented closing its dialog");
      await clickVisible(page,modal.getByRole("button",{name:"关闭",exact:true}));
      await modal.waitFor({state:"hidden"});
      let progress=dialog.getByTestId("backup-progress").first();
      await progress.filter({hasText:"正在后台生成备份"}).waitFor();
      await progress.scrollIntoViewIfNeeded();await capture("settings-backup-background");
      // Closing Settings and returning must recover the backend's job.
      await closeSettings(page);await go(page,"设置",narrow);
      await clickVisible(page,page.locator(".app-settings-tab",{hasText:"工作区"}).first());
      progress=page.getByTestId("settings-dialog").getByTestId("backup-progress").first();
      await progress.filter({hasText:"正在后台生成备份"}).waitFor();
      await fixture({release:true});
      await progress.filter({hasText:"备份已完成并存到这台电脑"}).waitFor({timeout:15000});
      await page.waitForFunction(async hub => (await (await fetch(`/app/mock/backup-job?hub=${encodeURIComponent(hub)}`)).json()).notices.at(-1)?.state==="done",hub);
      await progress.scrollIntoViewIfNeeded();await capture("settings-backup-complete");
      await clickVisible(page,row.getByRole("button",{name:"管理"}));
      await fixture({hold:true,fail:"download"});
      await clickVisible(page,modal.getByRole("button",{name:"立即备份并存到这台电脑"}));
      await modal.getByTestId("backup-progress").filter({hasText:"正在后台生成备份"}).waitFor();
      await clickVisible(page,modal.getByRole("button",{name:"关闭",exact:true}));
      await fixture({release:true});
      await progress.filter({hasText:"备份未完成"}).waitFor({timeout:15000});
      await page.waitForFunction(async hub => (await (await fetch(`/app/mock/backup-job?hub=${encodeURIComponent(hub)}`)).json()).notices.at(-1)?.state==="failed",hub);
      await progress.scrollIntoViewIfNeeded();await capture("settings-backup-failed");
      await clickVisible(page,page.getByRole("button",{name:"重试备份",exact:true}).first());
      await progress.filter({hasText:"备份已完成并存到这台电脑"}).waitFor({timeout:15000});
      await clickVisible(page,row.getByRole("button",{name:"管理"}));
      await modal.locator("[data-testid=backup-saved]", { hasText: "myco-backups" }).waitFor({ timeout: 15_000 });
      await modal.getByRole("button", { name: "在文件夹中显示" }).waitFor({ timeout: 10_000 });
      await settle(page, 300);
      await shot(page, size, scheme, "settings-backups");
      await clickVisible(page, modal.getByRole("button", { name: "关闭" }));
      await closeSettings(page);
      await page.goto(`${r.base}/?lang=en`);await page.locator(".app-shell").waitFor();await settle(page,300);
      await go(page,"Settings",narrow);
      await clickVisible(page,page.locator(".app-settings-tab",{hasText:"Workspaces"}).first());
      const englishProgress=page.getByTestId("settings-dialog").getByTestId("backup-progress").first();
      await englishProgress.filter({hasText:"The backup is complete and saved on this computer."}).waitFor({timeout:15000});
      await englishProgress.scrollIntoViewIfNeeded();await capture("settings-backup-complete-en");
      await closeSettings(page);
      await page.goto(`${r.base}/?lang=zh`);await page.locator(".app-shell").waitFor();await settle(page,300);
    });

    await step("设置 · 升级工作区", async () => {
      const setVersion = (v) => page.evaluate(async (x) => { await fetch("/app/mock/hub-version", { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ version: x }) }); }, v);
      await setVersion("0.16.9");
      try {
        await go(page, "设置", narrow);
        const dialog = page.locator("[data-testid=settings-dialog]");
        await clickVisible(page, page.locator(".app-settings-tab", { hasText: "工作区" }).first());
        // (the workspace on this computer, older too, has its own)
        const up = dialog.locator("[data-testid=hub-upgrade]", { hasText: "v0.16.9" });
        await up.waitFor({ timeout: 15_000 });
        await up.scrollIntoViewIfNeeded();
        await settle(page, 300);
        await shot(page, size, scheme, "settings-hub-upgrade");
        await clickVisible(page, up.getByRole("button", { name: "升级工作区" }));
        await dialog.locator("[data-testid=hub-upgrade] .mu-text", { hasText: "已升级到 v0.17.2" }).waitFor({ timeout: 30_000 });
      } finally {
        await setVersion("0.19.23");
        await closeSettings(page);
      }
    });

    await step("设置 · 升级工作区超时可重试", async () => {
      await page.request.post(`${r.base}/app/mock/hub-version`, { data: { version: "0.16.9" } });
      const preview = await browser.newContext({ viewport: size, colorScheme: scheme, locale: "zh-CN", deviceScaleFactor: Number(process.env.UI_SMOKE_SCALE) || 1 });
      // Accelerate only the poll sleeps in this isolated page. All 100 real
      // version reads still run; the pure regression verifies the 5 min bound.
      await preview.addInitScript(({ scheme }) => {
        localStorage.setItem("myco-lang", "zh"); localStorage.setItem("myco-theme", scheme);
        const original = window.setTimeout.bind(window);
        window.setTimeout = (fn, ms, ...args) => original(fn, ms === 3000 ? 0 : ms, ...args);
      }, { scheme });
      const check = await preview.newPage(); watchPage(check, size, scheme);
      let requests = 0, release;
      const accepted = new Promise(resolve => { release = resolve; });
      await preview.route(/\/app\/hubs\/hub_studio\/upgrade$/, async route => {
        requests++;
        if (requests === 1) { await accepted; await route.fulfill({ status: 202, contentType: "application/json", body: JSON.stringify({ from: "v0.16.9", to: "v0.17.2", via: "service" }) }); }
        else await route.fulfill({ response: await route.fetch() });
      });
      try {
        await check.goto(`${r.base}/?lang=zh`); await check.locator(".app-shell").waitFor();
        await go(check, "设置", narrow);
        await clickVisible(check, check.locator(".app-settings-tab", { hasText: "工作区" }).first());
        const up = check.locator('[data-testid=hub-upgrade][data-hub-id=hub_studio]');
        await clickVisible(check, up.getByRole("button", { name: "升级工作区", exact: true }));
        const busy = up.getByRole("button", { name: "正在升级，等它重启…", exact: true });
        await busy.waitFor(); if (await busy.isEnabled()) throw Error("Upgrade must stay busy while awaiting confirmation");
        release();
        const pending = up.getByTestId("hub-upgrade-pending"); await pending.waitFor({ timeout: 20_000 });
        if ((await up.locator(".mu-text").innerText()).includes("已升级")) throw Error("An unconfirmed upgrade must not report success");
        await pending.getByText(/工作区还没换上 v0.17.2/).waitFor();
        await up.locator("code", { hasText: "sudo myco upgrade" }).waitFor();
        const retry = up.getByRole("button", { name: "重试", exact: true });
        if (!(await retry.isEnabled()) || requests !== 1) throw Error("Timed-out upgrades need an enabled retry button");
        await settle(check, 300); await shot(check, size, scheme, "settings-hub-upgrade-timeout");
        await clickVisible(check, retry);
        await up.locator(".mu-text", { hasText: "已升级到 v0.17.2" }).waitFor({ timeout: 15_000 });
        if (requests !== 2) throw Error("Retry must submit one new upgrade request");
      } finally {
        release(); await preview.close();
        await page.request.post(`${r.base}/app/mock/hub-version`, { data: { version: "0.19.23" } });
      }
    });

    await step("电脑 · 可能卡住的命令", async () => {
      // The sidebar's 电脑 carries its terminals' dot: a quiet ring when only
      // a command is left open (nothing green or amber).
      await sidebar(page, true);
      await page.locator(".sp-nav-computers [data-testid=nav-computers-dot]").waitFor({ timeout: 10_000 });
      if (narrow) await sidebar(page, false);
      await go(page, "电脑", narrow);
      await clickVisible(page, page.locator(".pc-card", { hasText: "Studio Mac" }));
      await pcTab(page, "权限");
      await clickVisible(page, page.locator(".pc-term").filter({ has: page.locator(".pc-row-name", { hasText: /^~$/ }) }).getByRole("button", { name: "打开", exact: true }));
      await page.locator("[data-testid=pc-terminal] .conv-detail").waitFor({ timeout: 20_000 });
      const bar = page.locator(".shell-stuck");
      await bar.waitFor({ timeout: 20_000 });
      const barText = compactText(await bar.innerText());
      for (const want of ["这台电脑上有 1 条命令可能卡住", "PM (Codex)", "全部停止"]) {
        if (!barText.includes(want)) throw new Error(`终端上方的提示条应写到「${want}」，实际是「${barText}」`);
      }
      await clickVisible(page, bar.locator(".shell-stuck-toggle"));
      const row = bar.locator(".shell-stuck-row").first();
      await row.waitFor({ timeout: 10_000 });
      const rowText = compactText(await row.innerText());
      for (const want of ["make app", "小时没有动静", "停止"]) {
        if (!rowText.includes(want)) throw new Error(`展开后的命令应写到「${want}」，实际是「${rowText}」`);
      }
      await settle(page, 300);
      await shot(page, size, scheme, "computer-stuck");
      await clickVisible(page, bar.getByRole("button", { name: "全部停止" }));
      await page.waitForFunction(() => !document.querySelector(".shell-stuck"), null, { timeout: 15_000 });
      // Stopping it leaves it idle: the stuck bar is gone.
      await shot(page, size, scheme, "computer-stuck-stopped");
    });

    // Removing a whole computer: a dry run lists the agent and folder on it,
    // the online one shows the uninstall command, and both are gone after.
    // A computer's check-up over SSH: VPS 东京's runner goes through a proxy
    // that no longer gets through; restarting says so; a computer the App
    // did not connect asks which SSH host it is.
    // 文件: a computer's files, read-only, for its owner: folders open,
    // text shows (Markdown rendered), a non-text file says so, dotfiles
    // wait behind a link; a computer with an old myco says to upgrade it.
    await step("电脑 · 文件", async () => {
      await go(page, "电脑", narrow);
      await clickVisible(page, page.locator(".pc-card", { hasText: "Studio Mac" }));
      await pcTab(page, "文件");
      const files = page.locator("[data-testid=pc-files]");
      const pane = files.locator("[data-testid=pc-files-list]");
      const views = files.locator("[data-testid=pc-files-views]");
      // Icons: a folder opens on a double click; dotfiles wait behind the eye.
      await clickVisible(page, views.getByRole("radio", { name: "图标" }));
      await pane.locator(".pcf-tile", { hasText: "Documents" }).waitFor({ timeout: 10_000 });
      if (await pane.locator(".pcf-tile", { hasText: ".zshrc" }).count()) throw new Error("隐藏文件默认不该列出来");
      await clickVisible(page, files.getByRole("button", { name: "显示隐藏项" }));
      await pane.locator(".pcf-tile", { hasText: ".zshrc" }).waitFor({ timeout: 5_000 });
      await clickVisible(page, files.getByRole("button", { name: "不显示隐藏项" }));
      await pane.locator(".pcf-tile", { hasText: /^code$/ }).dblclick();
      await pane.locator(".pcf-tile", { hasText: "demo-team" }).dblclick();
      await pane.locator(".pcf-tile", { hasText: "README.md" }).waitFor({ timeout: 10_000 });
      const crumbs = compactText(await files.locator("[data-testid=pc-files-crumbs]").innerText());
      if (!crumbs.includes("code") || !crumbs.includes("demo-team")) throw new Error(`位置应是 ~ › code › demo-team，实际是「${crumbs}」`);
      // Typing a name's start selects it; Space is Quick Look.
      await pane.locator(".pcf-tile", { hasText: "api" }).click();
      await page.keyboard.type("rea");
      await pane.locator(".pcf-tile.is-sel", { hasText: "README.md" }).waitFor({ timeout: 5_000 });
      await settle(page, 200);
      await shot(page, size, scheme, "computer-files");
      await page.keyboard.press("Space");
      const look = files.locator(".pcf-look");
      await look.locator(".pcf-md h1", { hasText: "demo-team" }).waitFor({ timeout: 10_000 });
      await settle(page, 250);
      await shot(page, size, scheme, "computer-file");
      await page.keyboard.press("Space");
      await look.waitFor({ state: "hidden", timeout: 5_000 });
      // List: sortable columns; a file that is not text says so.
      await clickVisible(page, views.getByRole("radio", { name: "列表" }));
      await pane.locator(".pcf-thead").waitFor({ timeout: 5_000 });
      await clickVisible(page, pane.getByRole("button", { name: "大小" }));
      const firstFile = compactText(await pane.locator(".pcf-row:not(.is-dir) .pcf-name").first().innerText());
      if (firstFile !== "release-1.2.zip") throw new Error(`按大小排，最大的文件该在前面，实际是「${firstFile}」`);
      await settle(page, 200);
      await shot(page, size, scheme, "computer-files-list");
      await pane.locator(".pcf-row", { hasText: "design.pdf" }).dblclick();
      await look.getByText("这不是文本文件").waitFor({ timeout: 10_000 });
      await page.keyboard.press("Escape");
      // Filter in this folder.
      await files.getByRole("textbox", { name: "在这个文件夹里筛选" }).fill("make");
      if ((await pane.locator(".pcf-row").count()) !== 1) throw new Error("筛选「make」应只剩 Makefile");
      await files.getByRole("textbox", { name: "在这个文件夹里筛选" }).fill("");
      // Columns: the folders above as columns; a file previews on the right.
      await clickVisible(page, views.getByRole("radio", { name: "分栏" }));
      await pane.locator(".pcf-col").nth(2).waitFor({ timeout: 10_000 });
      await clickVisible(page, pane.locator(".pcf-col.is-last .pcf-crow", { hasText: "README.md" }));
      await files.locator(".pcf-col-preview .pcf-md h1", { hasText: "demo-team" }).waitFor({ timeout: 10_000 });
      await settle(page, 250);
      await shot(page, size, scheme, "computer-files-columns");
      // ⌘↑ / ‹: where you were.
      await clickVisible(page, files.getByRole("button", { name: "后退" }));
      await page.waitForFunction(() => !document.querySelector("[data-testid=pc-files-crumbs]")?.textContent?.includes("demo-team"), null, { timeout: 5_000 });
      await clickVisible(page, views.getByRole("radio", { name: "图标" }));
      // Pictures: thumbnails in place of icons; Space shows the picture.
      await pane.locator(".pcf-tile", { hasText: "demo-team" }).dblclick();
      await pane.locator(".pcf-tile", { hasText: "screenshots" }).dblclick();
      await page.waitForFunction(() => document.querySelectorAll("[data-testid=pc-files-list] img.pcf-thumb").length === 5, null, { timeout: 10_000 });
      await clickVisible(page, pane.locator(".pcf-tile", { hasText: "home.png" }).first());
      await settle(page, 250);
      await shot(page, size, scheme, "computer-files-thumbs");
      await page.keyboard.press("Space");
      await look.locator("[data-testid=pc-file-image] img").waitFor({ timeout: 10_000 });
      await look.getByText("2880 × 1920").waitFor({ timeout: 5_000 });
      await settle(page, 250);
      await shot(page, size, scheme, "computer-file-image");
      await page.keyboard.press("Space");
      await look.waitFor({ state: "hidden", timeout: 5_000 });
      // An older myco there: upgrade it first.
      await navBackClick(page);
      await clickVisible(page, page.locator(".pc-card", { hasText: "Bench Linux" }));
      await pcTab(page, "文件");
      // Said as a problem with its way out: upgrade it here, then it asks again.
      const old = page.locator("[data-testid=problem-too-old]");
      await old.getByText("上的 myco 太旧了").waitFor({ timeout: 10_000 });
      await old.getByText("升级以后就能在这里看它的文件").waitFor({ timeout: 5_000 });
      // Too old to be upgraded from here: the one command to run there.
      await old.locator(".app-command code", { hasText: "myco upgrade" }).waitFor({ timeout: 5_000 });
      if (await page.locator(".app-error-text").count()) throw new Error("太旧时不该再显示红字报错");
      await pcTab(page, "AI 和工具");
      await page.locator("[data-testid=pc-ais] [data-testid=problem-too-old]").getByText("一键安装").waitFor({ timeout: 10_000 });
      await navBackClick(page);
      // Old, but upgradable from here: the upgrade is the card's button.
      await clickVisible(page, page.locator(".pc-card", { hasText: "Office PC" }));
      await pcTab(page, "文件");
      const office = page.locator("[data-testid=problem-too-old]");
      await office.locator("[data-testid=allow-folder-upgrade].app-btn-primary", { hasText: "升级这台电脑" }).waitFor({ timeout: 10_000 });
      await settle(page, 200);
      await shot(page, size, scheme, "computer-problem-too-old");
      await navBackClick(page);
      // A computer that has not confirmed its owner says so, and the App
      // confirms it over the SSH route it has, then shows the files.
      await clickVisible(page, page.locator(".pc-card", { hasText: "VPS 东京" }));
      await pcTab(page, "文件");
      const confirm = files.locator("[data-testid=owner-confirm]");
      await confirm.getByText("还没确认你是它的主人").waitFor({ timeout: 10_000 });
      if (await files.getByText("只有这台电脑的主人能看它的文件").count()) throw new Error("没确认主人时不该只说「只有主人能看」");
      await confirm.getByText("通过 SSH「tokyo-vps」运行确认命令").waitFor({ timeout: 5_000 });
      await settle(page, 200);
      await shot(page, size, scheme, "computer-owner-confirm");
      await clickVisible(page, confirm.locator("[data-testid=owner-confirm-run]"));
      await confirm.waitFor({ state: "hidden", timeout: 10_000 });
      await pane.locator(".pcf-tile", { hasText: "README.md" }).waitFor({ timeout: 10_000 });
      await navBackClick(page);
    });

    await step("电脑 · 检查", async () => {
      await go(page, "电脑", narrow);
      await clickVisible(page, page.locator(".pc-card", { hasText: "VPS 东京" }));
      await pcTab(page, "检查和修复");
      const check = page.locator("[data-testid=computer-check]");
      await check.locator(".cc-route", { hasText: "tokyo-vps" }).waitFor({ timeout: 10_000 });
      await clickVisible(page, check.getByRole("button", { name: "检查" }));
      const bad = check.locator(".cc-row.is-bad").first();
      await bad.waitFor({ timeout: 10_000 });
      const badText = compactText(await bad.innerText());
      if (!badText.includes("经代理连不上工作区，直连是通的") || !badText.includes("127.0.0.1:7890")) throw new Error(`检查应先说代理连不上、直连通，实际是「${badText}」`);
      await check.locator(".cc-row.is-ok", { hasText: "myco 后台在运行" }).waitFor({ timeout: 5_000 });
      await check.locator(".cc-row").last().scrollIntoViewIfNeeded();
      await settle(page, 300);
      await shot(page, size, scheme, "computer-check");
      await clickVisible(page, check.getByRole("button", { name: "重启后台" }));
      await check.locator(".cc-fixed", { hasText: "后台重启好了" }).waitFor({ timeout: 10_000 });
      // One the App did not connect: which SSH host is it?
      await navBackClick(page);
      await clickVisible(page, page.locator(".pc-card", { hasText: "临时 Mac" }));
      await pcTab(page, "检查和修复");
      await page.locator("[data-testid=computer-check] select.app-select-field").waitFor({ timeout: 10_000 });
      await page.locator("[data-testid=computer-check]").scrollIntoViewIfNeeded();
      await settle(page, 300);
      await shot(page, size, scheme, "computer-check-pick");
      await navBackClick(page);
      await page.locator(".pc-card", { hasText: "临时 Mac" }).waitFor({ timeout: 10_000 });
    });

    await step("电脑 · 桌面视图", async () => {
      // The long suite sends more than the mock's 20 recent messages before
      // reaching this step. Restore its question/failure samples explicitly;
      // keep the exact badge and activity assertions below.
      const activityFixture = await fetch(`http://${HOST}:${mockPort()}/app/mock/desktop-activity`, { method: "POST" });
      if (!activityFixture.ok) throw new Error(`重置桌面活动失败：HTTP ${activityFixture.status}`);
      await go(page, "电脑", narrow);
      await clickVisible(page, page.locator(".pc-card", { hasText: "Studio Mac" }));
      const detail = page.locator("[data-testid=pc-detail]");
      // The same tabs as apps on a desktop of its own: the choice is kept.
      await clickVisible(page, detail.getByTestId("pc-view-desktop"));
      const desk = detail.getByTestId("pc-desktop");
      await desk.waitFor();
      if (await detail.getByTestId("pc-tabs").count()) throw new Error("The desktop view replaces the tabs");
      // A Mac looks like one: a menu bar, a dock, its buttons on the left.
      await desk.locator(".pcdk-menubar", { hasText: "Studio Mac" }).waitFor();
      await desk.locator(".pcdk-dock").waitFor();
      // It opens on an empty desk: no app opens by itself.
      await settle(page, 250);
      if (await desk.locator(".pcdk-win").count()) throw new Error("The desktop opens with no window");
      await shot(page, size, scheme, "computer-desktop");
      await desk.getByTestId("pc-app-work").dblclick();
      const work = desk.getByTestId("pc-window-work");
      await work.locator("[data-testid=pc-agents] .pcd-agent-card").first().waitFor({ timeout: 10_000 });
      await desk.locator(".pcdk-menubar-name", { hasText: "Agent" }).waitFor();
      // Only what asks to be dealt with has a badge: not the agents' count.
      if (await desk.locator("[data-testid=pc-app-work] .pcdk-badge").count()) throw new Error("A plain count must not be a red badge");
      await desk.locator("[data-testid=pc-app-health] .pcdk-badge").waitFor();
      // 关于本机: an app of the desktop's own.
      await desk.getByTestId("pc-app-about").dblclick();
      const about = desk.getByTestId("pc-window-about");
      await about.getByTestId("pc-about").filter({ hasText: "studio.local" }).filter({ hasText: "8 核" }).filter({ hasText: "16.0 GB" }).waitFor();
      await settle(page, 300);
      await shot(page, size, scheme, "computer-desktop-about");
      await clickVisible(page, about.getByTestId("pc-window-close"));
      // 活动: what came and went for its agents; 需要你 keeps the question
      // and the failure, and its icon has a badge for them.
      await desk.locator("[data-testid=pc-app-activity] .pcdk-badge", { hasText: "2" }).waitFor();
      await desk.getByTestId("pc-app-activity").dblclick();
      const activity = desk.getByTestId("pc-window-activity");
      await activity.getByTestId("pc-activity-note").filter({ hasText: "旧截图" }).waitFor();
      await clickVisible(page, activity.getByTestId("pc-activity-you"));
      const asks = await activity.getByTestId("pc-activity-note").count();
      if (asks !== 2) throw new Error(`需要你 should keep the question and the failure, got ${asks}`);
      await activity.locator(".pcact-note", { hasText: "INSTALL.md" }).locator(".pcact-tag.is-bad").waitFor();
      await settle(page, 300);
      await shot(page, size, scheme, "computer-desktop-activity");
      await clickVisible(page, activity.getByTestId("pc-window-close"));
      // 控制台: the computer's runner log, live; levels filter it, words find in it.
      await desk.getByTestId("pc-app-console").dblclick();
      const con = desk.getByTestId("pc-window-console");
      const lines = con.getByTestId("pc-console-lines");
      await lines.locator(".pccon-line", { hasText: "runner starting" }).waitFor({ timeout: 10_000 });
      const total = await lines.locator(".pccon-line").count();
      await clickVisible(page, con.getByTestId("pc-console-level-warn"));
      const warns = await lines.locator(".pccon-line").count();
      if (!warns || warns >= total) throw new Error(`Warnings should keep some lines, not all: ${warns} of ${total}`);
      if (await lines.locator(".pccon-line.is-info").count()) throw new Error("Warnings keeps no info lines");
      await clickVisible(page, con.getByTestId("pc-console-level-all"));
      await con.getByTestId("pc-console-search").fill("heartbeat");
      await lines.locator(".pccon-line", { hasText: "heartbeat" }).first().waitFor();
      if (await lines.locator(".pccon-line", { hasNotText: "heartbeat" }).count()) throw new Error("Search keeps only the lines with its words");
      await con.getByTestId("pc-console-search").fill("");
      // Secrets never reach it: the computer masks them.
      if (await lines.locator(".pccon-line", { hasText: "myco_live" }).count()) throw new Error("A token showed in the log");
      await con.locator(".pccon-foot", { hasText: "runner.log" }).waitFor();
      await settle(page, 300);
      await shot(page, size, scheme, "computer-desktop-console");
      await clickVisible(page, con.getByTestId("pc-window-close"));
      // An app opens on a double-click, in a window that moves.
      await desk.getByTestId("pc-app-health").dblclick();
      const health = desk.getByTestId("pc-window-health");
      await health.getByTestId("machine-health").waitFor();
      const bar = health.locator(".pcdk-win-bar");
      await settle(page, 300); // (it opens with a short zoom)
      const before = await health.boundingBox();
      const grip = await bar.boundingBox();
      await page.mouse.move(grip.x + grip.width / 2, grip.y + 18);
      await page.mouse.down();
      await page.mouse.move(grip.x + grip.width / 2 + 40, grip.y + 18 + 24, { steps: 4 });
      await page.mouse.up();
      const after = await health.boundingBox();
      // (on screen: the App's text size zooms the page, the pointer is not)
      if (Math.abs(after.x - before.x - 40) > 2 || Math.abs(after.y - before.y - 24) > 2) throw new Error(`A window moves with its title bar: ${JSON.stringify(before)} → ${JSON.stringify(after)}`);
      await settle(page, 200);
      await shot(page, size, scheme, "computer-desktop-windows");
      // Minimized to the dock, back from it, then closed.
      await clickVisible(page, health.getByTestId("pc-window-min"));
      await health.waitFor({ state: "hidden" });
      await clickVisible(page, desk.getByTestId("pc-dock-health"));
      await health.waitFor();
      await clickVisible(page, health.getByTestId("pc-window-close"));
      await health.waitFor({ state: "detached" });
      // The health line in the header opens its window again.
      await clickVisible(page, detail.locator(".pcd-sub [data-testid=machine-health-chip]"));
      await health.waitFor();
      // The dock hides itself and comes back at the bottom edge.
      await page.mouse.move(10, 10);
      await desk.getByTestId("pc-desktop-dock").and(page.locator(":not(.is-shown)")).waitFor({ timeout: 5_000 });
      await desk.evaluate((el) => el.scrollIntoView({ block: "end" }));
      const deskBox = await desk.boundingBox();
      await page.mouse.move(deskBox.x + deskBox.width / 2, deskBox.y + deskBox.height - 2);
      await desk.locator("[data-testid=pc-desktop-dock].is-shown").waitFor({ timeout: 5_000 });
      // Files is an app of its own: edge to edge, its toolbar under the title.
      await clickVisible(page, desk.getByTestId("pc-dock-files"));
      const files = desk.getByTestId("pc-window-files");
      await files.getByTestId("pc-files").waitFor();
      await files.locator(".pcf-tile, .pcf-row").first().waitFor({ timeout: 10_000 });
      const fb = await files.getByTestId("pc-files").boundingBox(), wb = await files.boundingBox();
      if (Math.abs(fb.x - wb.x) > 1 || Math.abs(fb.x + fb.width - wb.x - wb.width) > 1) throw new Error("Files must fill its window edge to edge");
      await page.mouse.move(10, 10);
      await desk.locator("[data-testid=pc-desktop-dock]:not(.is-shown)").waitFor({ timeout: 5_000 });
      await settle(page, 400);
      await shot(page, size, scheme, "computer-desktop-files");
      // So is the terminal: its folder line is the title bar.
      await desk.getByTestId("pc-app-term").dblclick();
      await desk.getByTestId("pc-window-term").getByTestId("pc-terminal").waitFor();
      await settle(page, 500);
      await shot(page, size, scheme, "computer-desktop-term");
      // Full screen: the whole window; Esc leaves it.
      await clickVisible(page, desk.getByTestId("pc-desktop-full"));
      await desk.and(page.locator(".is-full")).waitFor();
      const vp = page.viewportSize(), full = await desk.boundingBox();
      if (full.width < vp.width - 2 || full.height < vp.height - 2) throw new Error(`Full screen must cover the window: ${JSON.stringify(full)}`);
      await settle(page, 250);
      await shot(page, size, scheme, "computer-desktop-full");
      // (Esc stays with a terminal or a field that has the focus)
      await page.evaluate(() => (document.activeElement)?.blur?.());
      await page.keyboard.press("Escape");
      await desk.and(page.locator(":not(.is-full)")).waitFor();
      // A new wallpaper.
      const wp = await desk.getAttribute("class");
      await clickVisible(page, desk.getByTestId("pc-desktop-wallpaper"));
      if ((await desk.getAttribute("class")) === wp) throw new Error("The wallpaper button changes the wallpaper");
      // (round to each system's own again, for the shots below)
      for (let i = 0; i < 4; i++) await clickVisible(page, desk.getByTestId("pc-desktop-wallpaper"));
      await desk.and(page.locator(".wp-system")).waitFor();
      // A Windows computer has a centred taskbar and a Start menu with
      // every app, found by name; it stays on the desktop view.
      await navBackClick(page);
      await clickVisible(page, page.locator(".pc-card", { hasText: "Office PC" }));
      await desk.locator(".pcdk-taskbar").waitFor();
      if (await desk.locator(".pcdk-menubar").count()) throw new Error("Windows has no menu bar");
      // Its taskbar stays, as on Windows: it does not hide itself.
      await page.mouse.move(10, 10);
      await settle(page, 2400);
      if (!(await desk.locator(".pcdk-taskbar.is-shown").count())) throw new Error("A Windows taskbar does not hide itself");
      await desk.evaluate((el) => el.scrollIntoView({ block: "end" }));
      const winBox = await desk.boundingBox();
      await page.mouse.move(winBox.x + winBox.width / 2, winBox.y + winBox.height - 2);
      await clickVisible(page, desk.getByTestId("pc-desktop-start"));
      const start = desk.getByTestId("pc-desktop-launcher");
      await start.locator(".pcdk-launcher-me", { hasText: "Office PC" }).waitFor();
      await settle(page, 250);
      await shot(page, size, scheme, "computer-desktop-win-start");
      await start.locator("input").fill("检查");
      if ((await start.locator(".pcdk-launcher-app").count()) !== 1) throw new Error("Start's search keeps the apps by that name");
      await start.locator("input").press("Enter");
      await start.waitFor({ state: "detached" });
      await desk.getByTestId("pc-window-check").waitFor();
      await settle(page, 250);
      await shot(page, size, scheme, "computer-desktop-win");
      // A Linux computer: GNOME's black top bar, the clock in the middle, an app grid.
      await navBackClick(page);
      await clickVisible(page, page.locator(".pc-card", { hasText: "Bench Linux" }));
      await desk.locator(".pcdk-menubar .pcdk-clock-mid").waitFor();
      await clickVisible(page, desk.getByTestId("pc-desktop-start"));
      await clickVisible(page, desk.getByTestId("pc-launch-about"));
      await desk.getByTestId("pc-window-about").waitFor();
      await settle(page, 300);
      await shot(page, size, scheme, "computer-desktop-linux");
      // Back to tabs (and so for the steps after this one).
      await clickVisible(page, detail.getByTestId("pc-view-list"));
      await detail.getByTestId("pc-tabs").waitFor();
      await navBackClick(page);
    });

    await step("电脑 · 移除", async () => {
      await go(page, "电脑", narrow);
      await clickVisible(page, page.locator(".pc-card", { hasText: "临时 Mac" }));
      const view = page.locator("[data-testid=pc-detail]");
      await view.waitFor({ timeout: 10_000 });
      // Removing it is under ⋯, as a workflow's 删除 is.
      if (await view.locator(".pcd-danger, .pcd-icon").count()) throw new Error("电脑页不该再有红色移除块或图标块");
      await pcMore(page, "移除");
      const dialog = page.locator(".app-modal");
      await dialog.locator(".pc-gone-row").nth(1).waitFor({ timeout: 10_000 });
      // The computer's own node goes too, but is not listed as one of them.
      const gone = await dialog.locator(".pc-gone-row").count();
      if (gone !== 2) throw new Error(`移除电脑弹窗应列出它上面的 2 个，实际 ${gone} 个`);
      const dialogText = compactText(await dialog.innerText());
      for (const want of ["2 个 agent 和终端会一起移除", "聊过的内容都保留", "myco runner service uninstall"]) {
        if (!dialogText.includes(want)) throw new Error(`移除电脑弹窗里应提到「${want}」，实际是「${dialogText}」`);
      }
      await settle(page, 300);
      await shot(page, size, scheme, "dialog-remove-computer");
      await clickVisible(page, dialog.getByRole("button", { name: "移除这台电脑和上面的 2 个" }));
      await page.locator(".app-modal").waitFor({ state: "hidden", timeout: 10_000 });
      await page.waitForFunction(
        () => ![...document.querySelectorAll(".pc-card, .pc-row")].some((r) => /临时/.test(r.textContent || "")),
        null,
        { timeout: 10_000 },
      );
    });

    // Switching workspaces (the switcher, or Ctrl/⌘ + its number) and back
    // finds you where you were: the chat you had open is open again.
    await step("工作区切换", async () => {
      await openMember(page, narrow, "聊天", "Review (Codex 云端)");
      await page.locator(".conv-detail .conv-head h2", { hasText: "Review" }).waitFor({ timeout: 10_000 });
      await sidebar(page, true);
      await clickVisible(page, page.locator(".sp-switch .app-hub-trigger"));
      await page.locator(".app-hub-menu").waitFor();
      const hubs = await page.locator(".app-hub-menu-item[role=menuitemradio]").evaluateAll((els) => els.map((e) => ({
        on: e.getAttribute("aria-checked") === "true", ok: !!e.querySelector(".dot.working"), key: e.querySelector(".app-hub-menu-key")?.textContent || "",
        name: e.querySelector(".app-hub-menu-name")?.textContent || "",
      })));
      const modifier = process.platform === "darwin" ? "⌘" : "Ctrl+";
      if (hubs.some((h, i) => i < 9 && h.key !== `${modifier}${i + 1}`)) throw new Error(`工作区菜单应标出切换快捷键，实际 ${hubs.map((h) => h.key).join(" / ")}`);
      await settle(page, 300);
      await shot(page, size, scheme, "workspace-switch");
      await page.keyboard.press("Escape");
      await page.locator(".app-hub-menu").waitFor({ state: "hidden" }).catch(() => undefined);
      if (await page.locator(".app-hub-menu").isVisible().catch(() => false)) await page.locator(".sp-switch .app-hub-trigger").click();
      const here = hubs.findIndex((h) => h.on);
      const other = hubs.findIndex((h, i) => i !== here && h.ok);
      if (here >= 0 && other >= 0) {
        await page.keyboard.press(`ControlOrMeta+${other + 1}`);
        await page.locator(".sp-switch .app-hub-name", { hasText: hubs[other].name }).waitFor({ timeout: 10_000 });
        await page.keyboard.press(`ControlOrMeta+${here + 1}`);
        await page.locator(".sp-switch .app-hub-name", { hasText: hubs[here].name }).waitFor({ timeout: 10_000 });
        if (narrow) await sidebar(page, false);
        await page.locator(".conv-detail .conv-head h2", { hasText: "Review" }).waitFor({ timeout: 10_000 });
      } else if (narrow) await sidebar(page, false);
    });

    // 成员分组: a project's members in groups (the members column's ⋯):
    // a new group, a member moved in from its menu and one dragged in;
    // folded, its faces and who is at work stay on its heading; the other
    // two ways to show them; renamed, then deleted (all back in one list).
    // The sidebar's conversations by state too: pinned ones on top, a
    // heading per state; back to no groups after.
    await step("会话 · 侧栏按状态分组", async () => {
      await sidebar(page, true);
      const pick = async (name) => {
        await clickVisible(page, page.locator(".sp-nav-chat-sort"));
        await clickVisible(page, page.locator(".conv-menu").getByRole("menuitem", { name }).first());
      };
      try {
        await pick("按状态");
        const list = page.locator(".sp-nav-chat-list");
        await list.locator(".sp-nav-state").first().waitFor({ timeout: 5_000 });
        const heads = (await list.locator(".sp-nav-state-name").allInnerTexts()).map((t) => t.trim());
        if (!heads.includes("在干活")) throw new Error(`侧栏按状态分组应有「在干活」，实际 ${heads.join("、")}`);
        const working = list.locator(".sp-nav-state[data-state=working]");
        const n = await working.locator(".sp-nav-person").count();
        if (!n) throw new Error("「在干活」下应列出会话");
        await settle(page, 200);
        await shot(page, size, scheme, "nav-chats-by-state");
        await working.locator(".sp-nav-state-head").click();
        if (await working.locator(".sp-nav-person").count()) throw new Error("收起后不该再列出会话");
        await working.locator(".sp-nav-state-head").click();
      } finally {
        await pick("不分组").catch(() => {});
        if (narrow) await sidebar(page, false);
      }
    });

    // The project's conversation list, by state (as Claude Code's project
    // list): a heading for each state that has anyone, the coordinator on
    // top; or by name. Kept on this computer; back as it was after.
    if (!narrow) await step("项目 · 会话按状态分组", async () => {
      await go(page, "官网改版", narrow);
      // This scenario inspects the full column. Earlier conversations can
      // leave split panes open, which correctly replace it with a strip.
      await page.locator(".pg-pane[data-pane=main]").waitFor({ timeout: 10_000 });
      for (let i = 0; i < 4; i++) {
        const close = page.locator(".pg-pane.sp-pane-right:not(.is-hidden)").getByRole("button", { name: "关掉这一栏" }).first();
        if (!(await close.count())) break;
        await close.click();
        await page.waitForTimeout(200);
      }
      if (await page.locator(".sp-side.is-folded").count()) await page.locator(".sp-side.is-folded .sp-side-fold").click();
      const side = page.locator(".sp-side").first();
      await side.locator(".sp-member").first().waitFor({ timeout: 10_000 });
      const pick = async (name) => {
        await clickVisible(page, side.locator("[data-testid=member-arrange]"));
        await clickVisible(page, page.locator(".conv-menu").getByRole("menuitemcheckbox", { name }).or(page.locator(".conv-menu").getByRole("menuitem", { name })).first());
      };
      try {
        await pick("按状态");
        const states = side.locator("[data-testid=member-states]");
        await states.waitFor({ timeout: 5_000 });
        const heads = (await states.locator(".mg-head .mg-name").allInnerTexts()).map((t) => t.trim());
        if (!heads.includes("在干活") || !heads.includes("不在线")) throw new Error(`按状态分组应有「在干活」「不在线」，实际 ${heads.join("、")}`);
        if (!compactText(await states.locator(".sp-member").first().innerText()).includes("协调者")) throw new Error("按状态分组时协调者仍在最上面");
        const working = states.locator(".mg-group[data-state=working]");
        if (!compactText(await working.innerText()).includes("Release")) throw new Error("在干活的 Release 应在「在干活」下");
        await settle(page, 200);
        await shot(page, size, scheme, "project-members-by-state");
        // Kept: to another workspace and back, still by state.
        await clickVisible(page, page.locator(".sp-switch .app-hub-trigger"));
        await page.locator(".app-hub-menu").waitFor();
        const hubs = await page.locator(".app-hub-menu-item[role=menuitemradio]").evaluateAll((els) => els.map((e) => ({
          on: e.getAttribute("aria-checked") === "true", ok: !!e.querySelector(".dot.working"), name: e.querySelector(".app-hub-menu-name")?.textContent || "" })));
        await page.keyboard.press("Escape");
        const here = hubs.findIndex((h) => h.on), other = hubs.findIndex((h, i) => i !== here && h.ok);
        if (here >= 0 && other >= 0) {
          await page.keyboard.press(`ControlOrMeta+${other + 1}`);
          await page.locator(".sp-switch .app-hub-name", { hasText: hubs[other].name }).waitFor({ timeout: 10_000 });
          await settle(page, 300);
          await page.keyboard.press(`ControlOrMeta+${here + 1}`);
          await page.locator(".sp-switch .app-hub-name", { hasText: hubs[here].name }).waitFor({ timeout: 10_000 });
          await go(page, "官网改版", narrow);
          await side.locator(".sp-member").first().waitFor({ timeout: 10_000 });
          if (!(await side.locator("[data-testid=member-states]").count())) {
            await settle(page, 1500);
            if (!(await side.locator("[data-testid=member-states]").count())) throw new Error("切到别的工作区再回来，项目会话列表应仍按状态分组");
          }
        }
        // Folded: the heading stays, its rows go.
        await working.locator(".mg-head").click();
        if (await working.locator(".sp-member").count()) throw new Error("收起的状态分组不该再列出会话");
        await working.locator(".mg-head").click();
        // By name, no groups.
        await pick("不分组");
        await pick("按名字");
        const names = (await side.locator(".sp-member .sp-member-name-text").allInnerTexts()).map((t) => t.trim()).slice(1, 3);
        // (compared in the page: the App sorts in the browser's locale, where Chinese names may come first)
        if (names.length === 2 && (await page.evaluate(([a, b]) => a.localeCompare(b), names)) > 0) throw new Error(`按名字排序应按名字排，实际 ${names.join("、")}`);
      } finally {
        await page.evaluate(() => localStorage.removeItem("myco-members-arrange"));
        await page.reload({ waitUntil: "domcontentloaded" });
        await page.locator(".app-shell").waitFor({ timeout: 15_000 });
      }
    });

    if (!narrow) await step("项目 · 成员分组", async () => {
      await go(page, "官网改版", narrow);
      // (from wherever the steps before left it: one pane, the members column open)
      for (let i = 0; i < 4; i++) {
        const close = page.locator(".pg-pane.sp-pane-right:not(.is-hidden)").getByRole("button", { name: "关掉这一栏" }).first();
        if (!(await close.count())) break;
        await close.click();
        await page.waitForTimeout(200);
      }
      if (await page.locator(".sp-side.is-folded").count()) await page.locator(".sp-side.is-folded .sp-side-fold").click();
      const side = page.locator(".sp-side:not(.is-folded)");
      // A hub too old for groups (its projects carry no `groups`): the ⋯
      // says the workspace needs upgrading, instead of nothing at all.
      {
        const strip = async (route) => {
          const r = await route.fetch();
          const j = await r.json();
          const drop = (p) => { if (p && typeof p === "object") delete p.groups; };
          if (Array.isArray(j.projects)) j.projects.forEach(drop); else drop(j);
          await route.fulfill({ response: r, json: j });
        };
        await page.route("**/app/hubs/hub_studio/projects**", strip);
        await page.evaluate(() => window.dispatchEvent(new Event("focus")));
        await page.waitForTimeout(6_000);
        await clickVisible(page, side.locator("[data-testid=member-groups-menu]"));
        await page.locator(".conv-menu").getByText("要先把工作区升级到 v0.21.34 或更新").waitFor({ timeout: 5_000 });
        await page.keyboard.press("Escape");
        await page.unroute("**/app/hubs/hub_studio/projects**", strip);
        await page.waitForTimeout(6_000);
      }
      await side.waitFor({ timeout: 10_000 });
      const groupsMenu = async (item) => {
        await clickVisible(page, side.locator("[data-testid=member-groups-menu]"));
        await page.locator(".conv-menu").getByRole("menuitem", { name: item }).click();
      };
      const named = async (name) => {
        const dlg = page.locator(".app-modal");
        await dlg.locator("input").waitFor({ timeout: 5_000 });
        await dlg.locator("input").fill(name);
        await dlg.getByRole("button", { name: "好" }).click();
        await dlg.waitFor({ state: "detached", timeout: 5_000 });
      };
      await groupsMenu("新建分组");
      await page.locator(".app-modal input").waitFor({ timeout: 5_000 });
      await settle(page, 200);
      await shot(page, size, scheme, "member-groups-new");
      await named("前端");
      const group = (name) => side.locator(`.mg-group[data-group="${name}"]`);
      await group("前端").locator(".mg-empty").waitFor({ timeout: 10_000 });
      await group("其他").waitFor({ timeout: 5_000 });
      // From its menu: docs-claude into 前端 (移到分组 opens the short list of groups).
      await menuPick(page, side.locator(".sp-member", { hasText: "docs-claude" }), /^移到分组/);
      await page.locator(".conv-menu").getByRole("menuitem", { name: "前端", exact: true }).waitFor({ timeout: 5_000 });
      await page.waitForTimeout(400);
      await shot(page, size, scheme, "member-groups-move");
      await page.locator(".conv-menu").getByRole("menuitem", { name: "前端", exact: true }).click();
      await group("前端").locator(".sp-member", { hasText: "docs-claude" }).waitFor({ timeout: 10_000 });
      // Dragged onto the group: Release too.
      {
        const dt = await page.evaluateHandle(() => new DataTransfer());
        await side.locator(".sp-member", { hasText: "Release (Claude 云端)" }).dispatchEvent("dragstart", { dataTransfer: dt });
        await group("前端").dispatchEvent("dragover", { dataTransfer: dt });
        await group("前端").dispatchEvent("drop", { dataTransfer: dt });
      }
      await group("前端").locator(".sp-member", { hasText: "Release (Claude 云端)" }).waitFor({ timeout: 10_000 });
      // Groups in another order: one dragged by its heading above another
      // (a line shows where it would go); in the chips too.
      {
        await groupsMenu("新建分组");
        await named("后端");
        await group("后端").waitFor({ timeout: 10_000 });
        const order = () => side.locator(".mg-group[data-group]").evaluateAll((els) => els.map((e) => e.getAttribute("data-group")).filter((g) => g !== "其他"));
        if ((await order()).join(",") !== "前端,后端") throw new Error(`新建的分组应排在最后：${(await order()).join(",")}`);
        const dt = await page.evaluateHandle(() => new DataTransfer());
        await group("后端").locator(".mg-head").dispatchEvent("dragstart", { dataTransfer: dt });
        const box = await group("前端").boundingBox();
        const at = { dataTransfer: dt, clientX: box.x + box.width / 2, clientY: box.y + 4 };
        await group("前端").dispatchEvent("dragover", at);
        if (!(await group("前端").evaluate((el) => el.classList.contains("is-slot-before")))) throw new Error("拖分组时应显示放下的位置");
        await group("前端").dispatchEvent("drop", at);
        await page.waitForFunction(() => [...document.querySelectorAll(".sp-side .mg-group[data-group]")].map((e) => e.getAttribute("data-group")).join(",").startsWith("后端,前端"), null, { timeout: 5_000 });
        await page.waitForTimeout(6_000);
        if ((await order()).join(",") !== "后端,前端") throw new Error(`拖动后的分组顺序应保存下来：${(await order()).join(",")}`);
        // (the chips: 前端 dragged back before 后端)
        await groupsMenu("顶部筛选");
        const chip = (g) => side.locator(`.mg-chip[data-group="${g}"]`);
        const dt2 = await page.evaluateHandle(() => new DataTransfer());
        await chip("前端").dispatchEvent("dragstart", { dataTransfer: dt2 });
        const cb = await chip("后端").boundingBox();
        await chip("后端").dispatchEvent("dragover", { dataTransfer: dt2, clientX: cb.x + 2, clientY: cb.y + cb.height / 2 });
        await chip("后端").dispatchEvent("drop", { dataTransfer: dt2, clientX: cb.x + 2, clientY: cb.y + cb.height / 2 });
        await page.waitForFunction(() => [...document.querySelectorAll(".sp-side .mg-chip[data-group]")].map((e) => e.getAttribute("data-group")).filter((g) => g !== "其他").join(",") === "前端,后端", null, { timeout: 5_000 }).catch(async (e) => {
          const got = await page.evaluate(() => [...document.querySelectorAll(".sp-side .mg-chip")].map((e) => `${e.getAttribute("data-group")}:${e.getAttribute("draggable")}:${e.className}`).join(" | "));
          throw new Error(`拖动筛选标签后的顺序不对：${got}；${e.message}`);
        });
        await groupsMenu("可折叠的分组");
        await group("后端").locator(".mg-head").hover();
        await group("后端").locator(".mg-more").click();
        await page.locator(".conv-menu").getByRole("menuitem", { name: /删除分组/ }).click();
        await group("后端").waitFor({ state: "detached", timeout: 10_000 });
      }
      // A slow hub (each save takes a few seconds) and two moves in a row:
      // what shows never falls back while the saves and the 5-second
      // refreshes cross (it went back to 0 on a real hub).
      {
        const slow = async (route) => { if (route.request().method() === "PATCH") await new Promise((ok) => setTimeout(ok, 3_000)); await route.continue(); };
        await page.route("**/app/hubs/hub_studio/projects/website", slow);
        await moveTo(page, group("前端").locator(".sp-member", { hasText: "docs-claude" }), "其他");
        await moveTo(page, side.locator(".sp-member", { hasText: "docs-claude" }), "前端");
        await moveTo(page, group("前端").locator(".sp-member", { hasText: "Release (Claude 云端)" }), "其他");
        await moveTo(page, side.locator(".sp-member", { hasText: "Release (Claude 云端)" }), "前端");
        const counts = [];
        for (let i = 0; i < 56; i++) { counts.push(await group("前端").locator(".sp-member").count()); await page.waitForTimeout(250); }
        await page.unroute("**/app/hubs/hub_studio/projects/website", slow);
        if (counts.some((n) => n !== 2)) throw new Error(`保存慢的时候分组里的人数不该跳回去：${[...new Set(counts)].join(" → ")}`);
      }
      // The coordinator stays on top, in no group.
      if (await side.locator(".mg-group .sp-member", { hasText: "PM (Codex)" }).count()) throw new Error("协调者不该进分组");
      await settle(page, 200);
      await shot(page, size, scheme, "member-groups");
      // Folded: the rows go, its faces stay on the heading.
      await group("前端").locator(".mg-head").click();
      await group("前端").locator(".mg-faces").waitFor({ timeout: 5_000 });
      if (await group("前端").locator(".sp-member").count()) throw new Error("折叠后不该显示组里的成员");
      await settle(page, 200);
      await shot(page, size, scheme, "member-groups-folded");
      await group("前端").locator(".mg-head").click();
      // A row of faces each.
      await groupsMenu("每组一行头像");
      await group("前端").locator(".mg-tile-row").click();
      await group("前端").locator(".mg-inside .sp-member", { hasText: "docs-claude" }).waitFor({ timeout: 5_000 });
      await settle(page, 200);
      await shot(page, size, scheme, "member-groups-faces");
      // Filters on top: 前端 shows its two (and the coordinator).
      await groupsMenu("顶部筛选");
      await side.locator(".mg-chip", { hasText: "前端" }).click();
      // (the chips first, under the column's title, then the coordinator)
      await page.waitForFunction(() => document.querySelectorAll(".sp-side .mg .sp-member").length === 3, null, { timeout: 5_000 });
      if (!(await side.locator(".mg > .mg-chips + .sp-member", { hasText: "PM (Codex)" }).count())) throw new Error("筛选标签应在最上面，协调者在它下面");
      await settle(page, 200);
      await shot(page, size, scheme, "member-groups-chips");
      // Back to folding groups: renamed (its members with it), then deleted.
      await groupsMenu("可折叠的分组");
      await group("前端").locator(".mg-head").hover();
      await group("前端").locator(".mg-more").click();
      await page.locator(".conv-menu").getByRole("menuitem", { name: "改名" }).click();
      await named("Web 前端");
      await group("Web 前端").locator(".sp-member", { hasText: "docs-claude" }).waitFor({ timeout: 10_000 });
      await group("Web 前端").locator(".mg-head").hover();
      await group("Web 前端").locator(".mg-more").click();
      await page.locator(".conv-menu").getByRole("menuitem", { name: /删除分组/ }).click();
      await side.locator(".mg").waitFor({ state: "detached", timeout: 10_000 });
      if ((await side.locator(".sp-member", { hasText: "docs-claude" }).count()) !== 1) throw new Error("删掉分组后成员应回到一列里");
      // Folded to faces, the column still offers groups (its own ⋯).
      await side.locator(".sp-side-tools button[aria-label='收起会话栏']").click();
      const foldedSide = page.locator(".sp-side.is-folded");
      await clickVisible(page, foldedSide.locator("[data-testid=member-groups-menu-folded]"));
      await page.locator(".conv-menu").getByRole("menuitem", { name: "新建分组" }).waitFor({ timeout: 5_000 });
      await page.keyboard.press("Escape");
      await foldedSide.locator(".sp-side-fold").first().click();
      await side.waitFor({ timeout: 5_000 });
    });

    // A project with two members open beside the coordinator: switching to
    // another workspace and back puts the panes back as they were, at once
    // (the first one beside did widen and shrink back).
    if (!narrow) await step("项目 · 多栏 · 切换工作区不抖", async () => {
      // (a wide window, where the members column has room beside two panes)
      const vp = page.viewportSize();
      await page.setViewportSize({ width: 1800, height: 900 });
      await go(page, "官网改版", narrow);
      await page.locator(".pg-pane[data-pane=main]").waitFor({ timeout: 10_000 });
      const members = page.locator(".sp-side .sp-member:not(.is-add)");
      await clickVisible(page, members.nth(1));
      await page.locator(".pg-pane.sp-pane-right").first().waitFor({ timeout: 10_000 });
      await menuPick(page, page.locator(".sp-nav-person", { hasText: "docs-claude" }), "在新的一栏打开");
      await page.locator(".pg-pane.sp-pane-right").nth(1).waitFor({ timeout: 10_000 });
      await settle(page, 400);
      const steady = await page.locator(".pg-pane.sp-pane-right").evaluateAll((els) => els.map((e) => Math.round(e.getBoundingClientRect().width)));
      // (every frame: the panes beside, their widths)
      await page.evaluate(() => {
        window.__paneWidths = [];
        const tick = () => {
          window.__paneWidths.push([...document.querySelectorAll(".pg-pane.sp-pane-right:not(.is-hidden)")].map((e) => Math.round(e.getBoundingClientRect().width)).join(","));
          if (window.__paneWidths.length < 600) requestAnimationFrame(tick);
        };
        requestAnimationFrame(tick);
      });
      await clickVisible(page, page.locator(".sp-switch .app-hub-trigger"));
      await page.locator(".app-hub-menu").waitFor();
      const hubs = await page.locator(".app-hub-menu-item[role=menuitemradio]").evaluateAll((els) => els.map((e) => ({ on: e.getAttribute("aria-checked") === "true", ok: !!e.querySelector(".dot.working"), name: e.querySelector(".app-hub-menu-name")?.textContent || "" })));
      await page.keyboard.press("Escape");
      const here = hubs.findIndex((h) => h.on);
      const other = hubs.findIndex((h, i) => i !== here && h.ok);
      await page.keyboard.press(`ControlOrMeta+${other + 1}`);
      await page.locator(".sp-switch .app-hub-name", { hasText: hubs[other].name }).waitFor({ timeout: 10_000 });
      await settle(page, 300);
      await page.evaluate(() => { window.__paneWidths.push("|back|"); });
      await page.keyboard.press(`ControlOrMeta+${here + 1}`);
      await page.locator(".sp-switch .app-hub-name", { hasText: hubs[here].name }).waitFor({ timeout: 10_000 });
      await page.locator(".pg-pane.sp-pane-right").nth(1).waitFor({ timeout: 10_000 });
      await settle(page, 600);
      const seen = await page.evaluate(() => window.__paneWidths);
      const after = seen.slice(seen.indexOf("|back|") + 1).filter((x) => x !== "");
      const want = steady.join(",");
      const odd = [...new Set(after)].filter((x) => x !== want);
      if (odd.length) throw new Error(`切回工作区时旁边的栏宽度不该变来变去：应一直是 ${want}，实际出现过 ${odd.join(" / ")}`);
      // Close them: the coordinator's pane alone again.
      for (let i = 0; i < 2; i++) {
        await page.locator(".pg-pane.sp-pane-right:not(.is-hidden)").getByRole("button", { name: "关掉这一栏" }).first().click();
        await page.waitForTimeout(200);
      }
      await page.locator(".pg-pane.sp-pane-right").first().waitFor({ state: "detached", timeout: 5_000 });
      await page.setViewportSize(vp);
    });

    // Superagent: set up from the bottom-left menu (a new Shroom on a
    // computer of yours), its chat opens; what it asks you shows above the
    // composer, with 同意 / 不同意; the menu counts what waits.
    await step("superagent · 配一个、确认卡片", async () => {
      await sidebar(page, true);
      await clickVisible(page, page.locator(".sp-switch .app-hub-trigger"));
      await page.locator(".app-hub-menu").waitFor();
      const entry = page.locator("[data-testid=menu-superagent]");
      await entry.waitFor({ timeout: 10_000 });
      const label = compactText(await entry.locator(".app-hub-menu-name").innerText());
      if (label.trim() !== "superagent") throw new Error(`菜单里这一项应就叫「superagent」，实际「${label}」`);
      await clickVisible(page, entry);
      const dialog = page.locator("[data-testid=superagent-setup]");
      await dialog.waitFor({ timeout: 10_000 });
      await clickVisible(page, dialog.locator(".ws-computer", { hasText: "Office PC" }));
      await clickVisible(page, dialog.getByRole("tab", { name: "Codex" }));
      await settle(page, 200);
      await shot(page, size, scheme, "superagent-setup");
      await clickVisible(page, dialog.getByRole("button", { name: "开一个 Shroom" }));
      await page.locator(".app-modal").waitFor({ state: "hidden", timeout: 30_000 });
      await page.locator(".conv-detail .conv-head h2", { hasText: "Shroom" }).waitFor({ timeout: 20_000 });
      // It wears a crown, and is not one of the sidebar's chats. Its empty
      // chat says what it is (no things to ask), and there is no way back.
      await page.locator(".conv-detail .pa-crown").first().waitFor({ timeout: 10_000 });
      await page.locator(".conv-detail [data-testid=superagent-intro]").waitFor({ timeout: 10_000 });
      if (await page.locator(".conv-detail [data-testid=chat-starters]").count()) throw new Error("superagent 的空对话不该有「想问的」建议");
      if (await page.locator(".conv-detail .conv-head > button[aria-label]", { has: page.locator("svg.lucide-arrow-left") }).count()) throw new Error("superagent 的对话左上角不该有返回");
      await sidebar(page, true);
      await page.waitForFunction(() => ![...document.querySelectorAll(".sp-nav-chat-list .sp-nav-person")].some((b) => b.textContent?.includes("Shroom")), null, { timeout: 10_000 })
        .catch(() => { throw new Error("superagent 不应出现在侧栏的会话列表里"); });
      if (narrow) await sidebar(page, false);
      if (size.width === 1200 && scheme === "light") await shot(page, size, scheme, "superagent-crown");
      const ask = await fetch(`http://${HOST}:${mockPort()}/app/mock/superagent-ask`, {
        method: "POST", headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ what: "删除项目 old-site", reason: "这个项目三个月没动了，文档已经并进 website。" }),
      });
      if (!ask.ok) throw new Error(`superagent 发起确认失败：HTTP ${ask.status}`);
      const card = page.locator("[data-testid=approvals] .sa-approval");
      await card.waitFor({ timeout: 25_000 });
      const text = compactText(await card.innerText());
      if (!text.includes("删除项目 old-site") || !text.includes("三个月没动")) throw new Error(`确认卡片应写明要做什么和为什么，实际「${text}」`);
      await settle(page, 200);
      await shot(page, size, scheme, "superagent-approval");
      await sidebar(page, true);
      await clickVisible(page, page.locator(".sp-switch .app-hub-trigger"));
      const badge = page.locator("[data-testid=menu-superagent] .app-hub-menu-badge");
      await badge.waitFor({ timeout: 10_000 });
      if ((await badge.innerText()).trim() !== "1") throw new Error(`菜单应标出 1 件等你点头的事，实际「${await badge.innerText()}」`);
      await settle(page, 200);
      await shot(page, size, scheme, "superagent-menu");
      await page.keyboard.press("Escape");
      await page.locator(".app-hub-menu").waitFor({ state: "hidden" }).catch(() => undefined);
      if (narrow) await sidebar(page, false);
      await clickVisible(page, card.getByRole("button", { name: "同意", exact: true }));
      await card.waitFor({ state: "hidden", timeout: 10_000 });
    });

    // A superagent from a sentence: copied to any session (a cloud one too),
    // it joins and is your superagent; its chat opens.
    await step("superagent · 复制一句话接入", async () => {
      await fetch(`http://${HOST}:${mockPort()}/app/mock/superagent-ask`, { method: "DELETE" });
      // (the App keeps what it knew for a while: start it afresh)
      await page.reload({ waitUntil: "domcontentloaded" });
      await page.locator(".sp-home, .sp-group, .sp-first").first().waitFor({ timeout: 20_000 });
      await sidebar(page, true);
      await clickVisible(page, page.locator(".sp-switch .app-hub-trigger"));
      await page.locator(".app-hub-menu").waitFor();
      await clickVisible(page, page.locator("[data-testid=menu-superagent]"));
      const dialog = page.locator("[data-testid=superagent-setup]");
      await dialog.waitFor({ timeout: 10_000 });
      await clickVisible(page, dialog.locator("[data-testid=superagent-link-tab]"));
      const sentence = dialog.locator("[data-testid=superagent-link] .add-sentence-text");
      await sentence.waitFor({ timeout: 10_000 });
      // (the link is made when the tab opens: "正在生成…" until then)
      await page.waitForFunction(() => (document.querySelector("[data-testid=superagent-link] .add-sentence-text")?.textContent || "").includes("/j/"), null, { timeout: 15_000 }).catch(() => undefined);
      const text = compactText(await sentence.innerText());
      if (!text.includes("myco superagent guide") || !text.includes("/j/")) throw new Error(`那句话应带加入命令和 superagent 说明，实际「${text}」`);
      await settle(page, 200);
      await shot(page, size, scheme, "superagent-link");
      await page.locator(".app-modal").waitFor({ state: "hidden", timeout: 30_000 });
      await page.locator(".conv-detail .conv-head h2", { hasText: "Shroom" }).waitFor({ timeout: 20_000 });
    });

    // The ⌘⇧Space panel (the Mac app's own window, /?quick=1): one line to
    // hand Shroom a thing; sent, the app opens the chat (its answer is
    // there). What waits on you shows as one line.
    await step("superagent · 快捷面板", async () => {
      const qp = await page.context().newPage();
      try {
        await qp.setViewportSize({ width: 664, height: 760 });
        await qp.goto(`${r.base}/?quick=1&lang=zh`, { waitUntil: "domcontentloaded" });
        const panel = qp.locator("[data-testid=quick-panel]");
        await panel.waitFor({ timeout: 15_000 });
        await panel.locator(".qp-name", { hasText: "Shroom" }).waitFor({ timeout: 15_000 });
        const ask = await fetch(`http://${HOST}:${mockPort()}/app/mock/superagent-ask`, {
          method: "POST", headers: { "Content-Type": "application/json" },
          body: JSON.stringify({ what: "停掉自动化「每晚跑测试」", reason: "它连着 5 天都失败在同一个地方，先停下来等修好。" }),
        });
        if (!ask.ok) throw new Error(`superagent 发起确认失败：HTTP ${ask.status}`);
        await fetch(`http://${HOST}:${mockPort()}/app/mock/quick`, { method: "DELETE" });
        const waiting = qp.locator("[data-testid=quick-waiting]");
        await waiting.waitFor({ timeout: 25_000 });
        if (!compactText(await waiting.innerText()).includes("1 件事等你点头")) throw new Error(`应写明有几件事等你点头，实际「${await waiting.innerText()}」`);
        if (await qp.locator(".qp-answer, .qp-mine, .sa-approval").count()) throw new Error("面板里不该再显示对话内容或确认卡片：那些在对话页");
        const box = qp.locator("[data-testid=quick-input]");
        await box.fill("帮我看看今天哪些任务卡住了");
        await settle(qp, 300);
        const name = `${size.width}x${size.height}-${scheme}-superagent-quick.png`;
        await panel.screenshot({ path: path.join(OUT, name) });
        log(`    截图 ui-smoke/${name}`);
        // Sent: the message goes, the input empties, and the app is asked to open the chat.
        await box.press("Enter");
        await qp.waitForFunction(() => (document.querySelector("[data-testid=quick-input]")?.value || "") === "", null, { timeout: 10_000 });
        const opened = await (await fetch(`http://${HOST}:${mockPort()}/app/mock/quick`)).json();
        if (!opened.open?.agent || !opened.open?.hub) throw new Error(`发出去后应打开对话，实际 ${JSON.stringify(opened.open)}`);
      } finally {
        await qp.close();
      }
    });

    // An agent offers the next step with its answer: the empty input shows
    // it, Tab fills it in.
    await step("单聊 · Tab 填入 agent 建议的下一步", async () => {
      await openMember(page, narrow, "聊天", "Review (Codex 云端)");
      await noRound(page);
      const box = page.locator(".conv-detail .conv-compose-input");
      await box.fill("改好登录页，然后告诉我下一步");
      await box.press("Enter");
      await page.locator(".conv-detail .conv-msg", { hasText: "登录页改好了" }).waitFor({ timeout: 15_000 });
      await page.waitForFunction(() => (document.querySelector(".conv-detail .conv-compose-input")?.getAttribute("placeholder") || "") === "再跑一遍完整测试", null, { timeout: 15_000 });
      await box.focus();
      await settle(page, 200);
      await shot(page, size, scheme, "compose-suggestion");
      await box.press("Tab");
      if ((await box.inputValue()) !== "再跑一遍完整测试") throw new Error(`Tab 应填入建议，实际「${await box.inputValue()}」`);
      // A long one shows on one line, cut with "…"; Tab still takes all of it.
      await box.fill("还是登录页，下一步给个长建议");
      await box.press("Enter");
      await page.waitForFunction(() => {
        const ph = document.querySelector(".conv-detail .conv-compose-input")?.getAttribute("placeholder") || "";
        return ph.startsWith("把注册页") && ph.endsWith("…");
      }, null, { timeout: 15_000 });
      const ph = await box.getAttribute("placeholder");
      if (ph.length > 60) throw new Error(`长建议应截短到一行，实际 ${ph.length} 字`);
      await box.focus();
      await box.press("Tab");
      if (!(await box.inputValue()).endsWith("再跑一遍完整测试")) throw new Error(`Tab 应填入完整的建议，实际「${await box.inputValue()}」`);
      await box.fill("");
    });

    // Voice chat with one agent, in its chat (as in ChatGPT and Claude): the
    // round button, with nothing typed, starts it full screen, which folds
    // into a bar above the box; what it passes on
    // is in the chat as a task marked 经语音 (the trailer hidden); mute and
    // hang up are on the bar. No voice button at the top any more.
    await step("来电 · 授权、接听和拒接", async () => {
      await go(page,"设置",narrow);
      const api = `${r.base}/app`;
      const clear = async () => page.request.delete(`${api}/mock/agent-call`);
      await clear();
      await page.locator(".app-settings").waitFor();
      await clickVisible(page,page.locator(".app-settings-tab",{hasText:"语音"}).first());
      const settings=page.locator('[data-testid="agent-call-settings"][data-hub="hub_studio"]');
      await settings.getByRole("switch").waitFor();
      if(await settings.getByRole("switch").getAttribute("aria-checked")!=="false") throw Error("Calls must default off");
      await clickVisible(page,settings.getByRole("switch"));
      await page.waitForFunction(async () => (await (await fetch("app/hubs/hub_studio/call-policy")).json()).enabled);
      await settle(page);
      const editors = settings.getByTestId("call-quiet-editors");
      const editor = editors.getByRole("checkbox").first();
      await editor.waitFor();
      if(await editor.isChecked()) throw Error("Quiet-hours editing must default off");
      await clickVisible(page, editor);
      await page.waitForFunction(async () => (await (await fetch("app/hubs/hub_studio/call-policy")).json()).quiet_editors.length === 1);
      await page.waitForFunction(() => document.querySelector('[data-testid="agent-call-settings"][data-hub="hub_studio"] [data-testid="call-quiet-editors"] input')?.checked === true);
      await page.waitForFunction(async () => !(await (await fetch("app/hubs/hub_studio/call-policy")).json()).grants.some(g=>g.urgent));
      await settle(page, 200);
      await transitionsDone(page);
      await shot(page,size,scheme,"agent-call-settings");
      await clickVisible(page, editor);
      await page.waitForFunction(async () => (await (await fetch("app/hubs/hub_studio/call-policy")).json()).quiet_editors.length === 0);
      await page.waitForFunction(() => document.querySelector('[data-testid="agent-call-settings"][data-hub="hub_studio"] [data-testid="call-quiet-editors"] input')?.checked === false);
      // An old Hub's missing editor list may reach the UI as omitted or
      // null through a local backend. Neither advertises this capability.
      const oldPolicyPattern="**/app/hubs/hub_studio/call-policy";
      for(const capability of ["omitted","null"]) {
        const oldPolicy=async route=>{
          if(route.request().method()!=="GET") return route.continue();
          const response=await route.fetch();const value=await response.json();
          if(capability==="omitted") delete value.quiet_editors;
          else value.quiet_editors=null;
          await route.fulfill({response,json:value});
        };
        await closeSettings(page);
        await page.route(oldPolicyPattern,oldPolicy);
        try {
          await go(page,"设置",narrow);
          await clickVisible(page,page.locator(".app-settings-tab",{hasText:"语音"}).first());
          await settings.getByRole("switch").waitFor();
          if(await settings.getByTestId("call-quiet-editors").count()) throw Error(`An old Hub must not offer unsupported quiet-hours delegation (${capability})`);
        } finally {await page.unroute(oldPolicyPattern,oldPolicy);}
      }
      // Leave Settings so an incoming-call dialog never stacks over it.
      await openMember(page,narrow,"聊天","Review (Codex 云端)");
      try {
        await page.request.post(`${api}/mock/agent-call`,{data:{}});
        let dialog=page.locator(".app-modal",{hasText:"Agent 来电"});
        if(await page.getByRole("button",{name:"允许这次来电",exact:true}).count()) throw Error("One-time call consent must not require another approval");
        await dialog.waitFor({timeout:15000});
        await settle(page);
        await shot(page,size,scheme,"agent-call-ringing");
        await clickVisible(page,dialog.getByRole("button",{name:"接听",exact:true}));
        await page.locator(".vc-line.is-them",{hasText:"决定请回到 App 确认"}).waitFor({timeout:10000});
        const startsBefore=(await (await page.request.get(`${api}/mock/agent-call`)).json()).voice_starts;
        await page.reload({waitUntil:"domcontentloaded"});
        await page.locator(".vc-hangup").first().waitFor({timeout:15000});
        const startsAfter=(await (await page.request.get(`${api}/mock/agent-call`)).json()).voice_starts;
        if(startsAfter!==startsBefore) throw Error("Reload restarted the microphone instead of restoring the accepted call");
        await settle(page);
        await shot(page,size,scheme,"agent-call-restored");
        // The docked/full-screen voice has a standard hang-up button.
        const hang=page.getByRole("button",{name:/挂断|结束通话/}).first();
        await hang.waitFor({timeout:5000}); await clickVisible(page,hang);
        await page.request.post(`${api}/mock/agent-call`,{data:{reason:"Another pending decision"}});
        dialog=page.locator(".app-modal",{hasText:"Agent 来电"});await dialog.waitFor({timeout:15000});
        let releasePresence;
        let snapshotReady;
        const held=new Promise(resolve=>{snapshotReady=resolve});
        const release=new Promise(resolve=>{releasePresence=resolve});
        const presencePattern="**/app/hubs/hub_studio/calls/presence";
        const holdPresence=async route=>{const response=await route.fetch();snapshotReady();await release;await route.fulfill({response});};
        await page.route(presencePattern,holdPresence);
        try {
          await Promise.race([held,new Promise((_,reject)=>setTimeout(()=>reject(Error("No call presence poll to hold")),10000))]);
          await clickVisible(page,dialog.getByRole("button",{name:"拒接",exact:true}));
          await dialog.waitFor({state:"detached"});
          releasePresence();
          await settle(page,800);
          if(await dialog.count()) throw Error("A late presence response reopened the declined call");
          await page.waitForFunction(async () => (await (await fetch("app/hubs/hub_studio/calls")).json()).calls.some(c=>c.state==="rejected"));
        } finally {releasePresence();await page.unroute(presencePattern,holdPresence);}
      } finally {
        await clear();
        await page.request.post(`${api}/voice/stop`,{data:{}});
        const policy=await (await page.request.get(`${api}/hubs/hub_studio/call-policy`)).json();
        await page.request.put(`${api}/hubs/hub_studio/call-policy`,{data:{...policy,enabled:false,grants:[]}});
      }
    });

    await step("语音 · 和一个 agent 语音聊天", async () => {
      if (await page.locator(".app-topbar .vc-entry, .vc-overlay").count()) throw new Error("顶栏不该再有全局语音入口");
      await openMember(page, narrow, "聊天", "Review (Codex 云端)");
      await noRound(page);
      await page.locator(".conv-detail .conv-compose-input").fill("");
      // Not set up: no way in; the round button is Send, as usual.
      const voiceConfig = (body) => fetch(`http://${HOST}:${mockPort()}/app/voice/config`, { method: "PUT", headers: { "Content-Type": "application/json" }, body: JSON.stringify(body) });
      await voiceConfig({ clear_tts_key: true });
      await page.evaluate(() => window.dispatchEvent(new Event("myco-voice-changed")));
      await page.locator(".conv-detail .conv-send.is-call").waitFor({ state: "detached", timeout: 5_000 });
      await page.locator(".conv-detail .conv-send").waitFor({ timeout: 5_000 });
      await voiceConfig({ tts_key: "set" });
      await page.evaluate(() => window.dispatchEvent(new Event("myco-voice-changed")));
      const voiceBtn = page.locator(".conv-detail .conv-send.is-call");
      await voiceBtn.waitFor({ timeout: 10_000 });
      await voiceBtn.hover();
      await settle(page, 200);
      await shot(page, size, scheme, "voice-button");
      await clickVisible(page, voiceBtn);
      // It starts full screen over the chat, as in ChatGPT: the big matrix,
      // the whole talk (the hello too), no empty "…" lines.
      const full = page.locator(".conv-detail .vc-full");
      await full.waitFor({ timeout: 10_000 });
      await full.locator(".vc-line.is-them", { hasText: "核对完我告诉你" }).waitFor({ timeout: 10_000 });
      await full.locator(".vc-line.is-them", { hasText: "我在，有什么要我做的" }).waitFor({ timeout: 5_000 });
      const empties = await full.locator(".vc-line").evaluateAll((ls) => ls.filter((l) => !/[^\s.…。]/.test(l.lastElementChild?.textContent || "")).length);
      if (empties) throw new Error(`语音里不该有只写着「…」的空行，有 ${empties} 行`);
      // The line being said now is the big one under the matrix; the ones
      // before it are under it, newest first.
      await full.locator(".vc-full-now .vc-line.is-them", { hasText: "核对完我告诉你" }).waitFor({ timeout: 5_000 });
      const before = await full.locator(".vc-full-lines .vc-full-col > *").evaluateAll((els) => els.map((e) => e.textContent || ""));
      if (!before[0]?.includes("开始做") || !before[before.length - 1]?.includes("我在，有什么要我做的")) throw new Error(`之前的话应在下面、最新的在上，实际：${before.join(" / ")}`);
      const sizes = await full.evaluate((el) => [".vc-full-now .vc-line", ".vc-full-lines .vc-line"].map((q) => parseFloat(getComputedStyle(el.querySelector(q)).fontSize)));
      if (!(sizes[0] > sizes[1] + 4)) throw new Error(`正在说的这句应明显更大，实际 ${sizes.join(" / ")}px`);
      // A line cut off shows all its words, its "…" on the same line.
      const cut = full.locator(".vc-line.is-cut", { hasText: "我在，有什么要我做的" });
      if (((await cut.boundingBox())?.height || 99) > 30) throw new Error("被打断那句的「…」应跟在句末，不该另起一行");
      if (await cut.locator(":scope > :last-child .vc-decode, :scope > :last-child .app-sr-only").count()) throw new Error("说完或被打断的话应整句显示，不该停在乱码");
      await full.locator('canvas.vc-matrix[data-state="listening"]').waitFor({ timeout: 10_000 });
      const fullBox = await full.boundingBox(), detailBox = await page.locator(".conv-detail").first().boundingBox();
      if (!fullBox || !detailBox || Math.abs(fullBox.width - detailBox.width) > 1 || Math.abs(fullBox.height - detailBox.height) > 1) throw new Error("全屏的语音应盖满整个会话");
      if (((await full.locator("canvas.vc-matrix").boundingBox())?.width || 0) < 180) throw new Error("全屏时点阵应是大的");
      await settle(page, 300);
      await shot(page, size, scheme, "voice-full");
      // ⤡ folds it into the bar above the box, where the talk goes on.
      await clickVisible(page, full.getByRole("button", { name: "缩小" }));
      await full.waitFor({ state: "detached", timeout: 5_000 });
      const call = page.locator(".conv-detail .vc-bar");
      await call.waitFor({ timeout: 10_000 });
      await call.locator(".vc-line.is-them", { hasText: "我在，有什么要我做的" }).waitFor({ timeout: 5_000 });
      if (!compactText(await call.innerText()).includes("和 Review")) throw new Error(`语音条应写明和谁聊，实际「${compactText(await call.innerText())}」`);
      await call.locator(".vc-line.is-me", { hasText: "帮我看一下下载页的链接对不对" }).waitFor({ timeout: 10_000 });
      await call.locator(".vc-line.is-them", { hasText: "核对完我告诉你" }).waitFor({ timeout: 10_000 });
      // The voice is the agent itself: its lines carry its face, not a "语音" label.
      if (!(await call.locator(".vc-line.is-them .vc-line-who.is-face .pa").count())) throw new Error("语音里 agent 说的行前面应是它的头像");
      if (compactText(await call.locator(".vc-line.is-them .vc-line-who").first().innerText()) === "语音") throw new Error("不该再标「语音」");
      if (await call.locator(".vc-line.is-hearing").count() > 1) throw new Error("听到一半的字应该只有一行");
      const sent = page.locator(".conv-detail .conv-msg.is-me", { hasText: "核对下载页上的每个下载链接" }).last();
      await sent.waitFor({ timeout: 10_000 });
      await sent.locator(".conv-voice-tag").waitFor({ timeout: 5_000 });
      if (compactText(await sent.innerText()).includes("经语音转述")) throw new Error("经语音转述那行应收成一个小标记");
      // The bar lines up with the box under it; what was said starts in one
      // place whoever said it.
      const edges = await page.evaluate(() => {
        const a = document.querySelector(".conv-detail .vc-bar")?.getBoundingClientRect();
        const b = document.querySelector(".conv-detail .conv-compose-box")?.getBoundingClientRect();
        const texts = [...document.querySelectorAll(".conv-detail .vc-line")].map((l) => {
          const who = l.querySelector(".vc-line-who");
          const r = document.createRange();
          const node = [...l.childNodes].find((n) => n !== who && (n.textContent || "").trim());
          if (!node) return null;
          r.selectNodeContents(node);
          return Math.round(r.getBoundingClientRect().left);
        }).filter((x) => x !== null);
        return { dl: a && b ? Math.round(a.left - b.left) : 99, dr: a && b ? Math.round(a.right - b.right) : 99, texts };
      });
      if (Math.abs(edges.dl) > 1 || Math.abs(edges.dr) > 1) throw new Error(`语音条应和输入框左右对齐，差 ${edges.dl} / ${edges.dr}px`);
      if (new Set(edges.texts).size > 1) throw new Error(`语音条里每行说的话应从同一处开始，实际 ${edges.texts.join(" / ")}`);
      // Folded, no dot matrix (the room goes to the talk); the readout says
      // the state, how long the call has run and the IN/OUT levels.
      await call.locator('.vc-bar-main[data-state="listening"]').waitFor({ timeout: 10_000 });
      if (await call.locator("canvas.vc-matrix").count()) throw new Error("缩小后的语音条不该再有点阵");
      if (!/^\d\d:\d\d$/.test(compactText(await call.locator(".vc-clock").innerText()))) throw new Error("语音条应有通话时长 mm:ss");
      await call.locator(".vc-meters .vc-meter i.on").first().waitFor({ timeout: 5_000 });
      await settle(page, 300);
      await shot(page, size, scheme, "voice-chat");
      // Mute; going elsewhere does not hang up: the call is in the top bar,
      // and its name goes back to its chat.
      await clickVisible(page, call.getByRole("button", { name: "静音" }));
      await call.getByRole("button", { name: "取消静音" }).waitFor({ timeout: 5_000 });
      const voiceOnNow = async () => (await (await fetch(`http://${HOST}:${mockPort()}/app/voice/events?after=-1`)).json()).on;
      // (another page: Settings is a dialog over the chat, which stays)
      await go(page, "自动化", narrow);
      const chip = page.locator(".vc-chip");
      await chip.waitFor({ timeout: 5_000 });
      if (!(await voiceOnNow())) throw new Error("切到别的页面不该挂断语音");
      if (!compactText(await chip.innerText()).includes("Review")) throw new Error(`顶栏的通话应写明和谁，实际「${compactText(await chip.innerText())}」`);
      await chip.getByRole("button", { name: "取消静音" }).waitFor({ timeout: 5_000 });
      await chip.locator('canvas.vc-chip-matrix[data-state="muted"]').waitFor({ timeout: 5_000 });
      await settle(page, 200);
      await shot(page, size, scheme, "voice-chip");
      await clickVisible(page, chip.locator(".vc-chip-main"));
      await page.locator(".conv-detail .vc-bar").waitFor({ timeout: 10_000 });
      await chip.waitFor({ state: "detached", timeout: 5_000 });
      // Then hang up.
      await clickVisible(page, call.getByRole("button", { name: "挂断" }));
      await call.waitFor({ state: "detached", timeout: 5_000 });
      if (await voiceOnNow()) throw new Error("挂断后语音应停下");
      // From the space's box: the chat with whoever it is addressed to opens
      // with the call on.
      await go(page, "聊天", narrow);
      if (narrow) await sidebar(page, false);
      await clickVisible(page, page.locator(".sp-send.is-call"));
      const call2 = page.locator(".conv-detail .vc-full");
      await call2.waitFor({ timeout: 10_000 });
      await clickVisible(page, call2.getByRole("button", { name: "挂断" }));
      await call2.waitFor({ state: "detached", timeout: 5_000 });
      // Its settings.
      await go(page, "设置", narrow);
      await clickVisible(page, page.locator("button", { hasText: /^语音$/ }).first());
      // The speech service is one of those the backend lists, not a fixed
      // one: the heading names none, and the service is a choice.
      await page.locator(".app-setting-group", { hasText: /^语音合成$/ }).waitFor({ timeout: 10_000 });
      if (await page.locator(".app-setting-group", { hasText: "豆包" }).count()) throw new Error("语音合成的标题不该写死豆包");
      const services = page.locator(".vs-services .seg-btn");
      if ((await services.count()) < 1 || !(await services.first().innerText()).includes("豆包语音")) throw new Error("语音合成服务应来自后端的列表");
      if (await page.locator("input[type=password]").evaluateAll((els) => els.some((e) => e.value))) throw new Error("密钥不应显示出来");
      if ((await services.count()) !== 3) throw new Error("Expected all three speech providers");
      const preset = page.getByTestId("voice-model-preset");
      if (await preset.locator("option").count() !== 7) throw new Error("Missing chat presets");
      await preset.selectOption("deepseek");
      const base = page.locator("input[placeholder='https://api.deepseek.com/v1']");
      if (await base.inputValue() !== "https://api.deepseek.com") throw new Error("Preset URL not applied");
      await base.fill("https://example.com/voice-proxy");
      if (await preset.inputValue() !== "custom") throw new Error("Edited URL must remain custom");
      await preset.selectOption("custom");
      if (await base.inputValue() !== "https://example.com/voice-proxy") throw new Error("Custom URL overwritten");
      await clickVisible(page, services.filter({hasText:"MiniMax"}));
      await page.getByTestId("voice-tts-region").selectOption("international");
      await page.getByTestId("voice-tts-model").selectOption("speech-02-hd");
      await page.locator("input[placeholder='粘贴MiniMax的 API Key']").fill("fixture-unsaved-key");
      await clickVisible(page, services.filter({hasText:"OpenAI"}));
      if (await page.locator("input[type=password]").evaluateAll((els) => els.some((e) => e.value))) throw new Error("Unsaved key crossed providers");
      if (await page.getByTestId("voice-speaker").inputValue() !== "alloy") throw new Error("OpenAI default voice missing");
      await page.locator("input[placeholder='粘贴OpenAI的 API Key']").fill("fixture-preview-key");
      await page.getByTestId("voice-tts-model").selectOption("tts-1");
      await clickVisible(page,page.getByTestId("voice-try"));
      await page.getByTestId("voice-try").filter({hasText:"试听"}).waitFor();
      await shot(page,size,scheme,"settings-voice-providers");
      await clickVisible(page,services.filter({hasText:"MiniMax"}));
      if (await page.getByTestId("voice-tts-region").inputValue() !== "international") throw new Error("MiniMax region lost when switching providers");
      await clickVisible(page,services.first());

      // Kept on the workspaces for the person's other devices, and it says
      // where: one hub has them, one is too old to.
      const where = page.locator("[data-testid=voice-sync]");
      await where.waitFor({ timeout: 10_000 });
      const said = await where.innerText();
      if (!said.includes("已存到") || !said.includes("版本太旧")) throw new Error(`应写明设置存到了哪些工作区，实际「${said}」`);
      // The voice is picked from the service's list (by language), and tried
      // before it is saved; one not on the list is typed in under Other.
      const pick = page.locator("[data-testid=voice-speaker]");
      if ((await pick.locator("option").count()) < 100) throw new Error("音色应是豆包的列表");
      await pick.selectOption("zh_female_vv_uranus_bigtts");
      await clickVisible(page, page.locator("[data-testid=voice-try]"));
      for (let i = 0; ; i++) {
        const t = await (await fetch(`http://${HOST}:${mockPort()}/app/voice/tried`)).json();
        if (t.speaker === "zh_female_vv_uranus_bigtts") break;
        if (i > 50) throw new Error(`试听应合成选中的音色，实际「${t.speaker}」`);
        await settle(page, 200);
      }
      await page.locator("[data-testid=voice-try]", { hasText: "试听" }).waitFor({ timeout: 5_000 });
      await pick.selectOption({ label: "其他（填音色 ID）" });
      await page.locator("input[placeholder='S_…']").waitFor({ timeout: 5_000 });
      await pick.selectOption("zh_female_vv_uranus_bigtts");
      const recognition = page.getByTestId("voice-recognition");
      const callRecognition = page.getByTestId("voice-call-recognition");
      if (await callRecognition.inputValue() !== "system") throw new Error("Calls require their own explicit cloud recognition choice");
      if (await recognition.inputValue() !== "system") throw new Error("Dictation should default to system even with a synthesis key");
      if (await recognition.locator('option[value="auto"]').count()) throw new Error("Automatic recognition should not be offered");
      await recognition.selectOption("system");
      // Words to hear right: one per line, saved with the rest.
      const wordsBox = page.locator("[data-setting=voice-words] textarea");
      await wordsBox.fill("Kettu\nClaude = 克劳德, cloud");
      await clickVisible(page, page.locator("[data-setting=voice-words] .app-btn-primary"));
      for (let i = 0; ; i++) {
        const got = (await (await fetch(`http://${HOST}:${mockPort()}/app/voice`)).json()).config?.words || [];
        if (got.join("|") === "Kettu|Claude = 克劳德, cloud") break;
        if (i > 50) throw new Error(`要听准的词应一行一个存下，实际「${got.join("|")}」`);
        await settle(page, 200);
      }
      if ((await (await fetch(`http://${HOST}:${mockPort()}/app/voice`)).json()).config?.input_recognition !== "system") throw new Error("Recognition choice was not saved");
      await page.waitForFunction(() => !document.querySelector('[data-testid="voice-recognition"]').disabled);
      await recognition.selectOption("doubao");
      await clickVisible(page, page.locator("[data-setting=voice-words] .app-btn-primary"));
      for (let i = 0; ; i++) {
        const got = (await (await fetch(`http://${HOST}:${mockPort()}/app/voice`)).json()).config?.input_recognition;
        if (got === "doubao") break;
        if (i > 50) throw new Error("Doubao recognition choice should persist");
        await settle(page, 100);
      }
      if ((await (await fetch(`http://${HOST}:${mockPort()}/app/voice`)).json()).config?.call_recognition !== "system") throw new Error("Doubao dictation silently enabled call upload");
      await page.waitForFunction(() => !document.querySelector('[data-testid="voice-call-recognition"]').disabled);
      await callRecognition.selectOption("doubao");
      await clickVisible(page, page.locator("[data-setting=voice-words] .app-btn-primary"));
      await page.waitForFunction(() => !document.querySelector('[data-testid="voice-call-recognition"]').disabled);
      if ((await (await fetch(`http://${HOST}:${mockPort()}/app/voice`)).json()).config?.call_recognition !== "doubao") throw new Error("Explicit call recognition choice was not saved");
      await callRecognition.selectOption("system");
      await clickVisible(page, page.locator("[data-setting=voice-words] .app-btn-primary"));
      await settle(page, 200);
      // Shareable settings images use mock credentials, both languages,
      // both themes and 2x pixels, without changing the active test page.
      const asrMediaShot = async (state) => {
        if (size.width !== 1200) return;
        for (const language of ["zh", "en"]) {
          const preview = await browser.newContext({ viewport: size, colorScheme: scheme, deviceScaleFactor: 2, storageState: await context.storageState() });
          try {
            await preview.addInitScript(({ language, scheme }) => { localStorage.setItem("myco-lang", language); localStorage.setItem("myco-theme", scheme); }, { language, scheme });
            const capture = await preview.newPage(); watchPage(capture, size, scheme);
            const url = new URL(page.url()); url.searchParams.set("lang", language);
            await capture.goto(url.href); await capture.locator(".app-shell").waitFor();
            await go(capture, language === "zh" ? "设置" : "Settings", false);
            await clickVisible(capture, capture.locator(".app-settings-tab").getByText(language === "zh" ? "语音" : "Voice", { exact: true }));
            await capture.getByTestId(state === "fallback" ? "voice-asr-fallback" : "voice-asr-clear").waitFor();
            await capture.getByTestId("voice-recognition").scrollIntoViewIfNeeded();
            await settle(capture, 200);
            await shot(capture, size, scheme, `settings-voice-asr-${state}-${language}-2x`);
          } finally { await preview.close(); }
        }
      };
      await page.getByTestId("voice-asr-fallback").waitFor();
      await recognition.scrollIntoViewIfNeeded();
      await shot(page, size, scheme, "settings-voice-asr-fallback");
      await asrMediaShot("fallback");
      await page.getByTestId("voice-asr-key").fill("mock-recognition-key");
      await clickVisible(page, page.getByTestId("voice-asr-save"));
      await page.getByTestId("voice-asr-clear").waitFor();
      await page.waitForFunction(() => !document.querySelector('[data-testid="voice-recognition"]').disabled);
      if (await page.getByTestId("voice-asr-key").inputValue() !== "") throw new Error("Saved recognition secret must not remain in the input");
      if (await page.getByTestId("voice-asr-fallback").count()) throw new Error("Separate recognition key must replace the fallback note");
      const asrSaved = await (await fetch(`http://${HOST}:${mockPort()}/app/voice`)).json();
      if (!asrSaved.has_asr_key || !asrSaved.has_asr_fallback_key || !asrSaved.tts_providers.find((p) => p.id === "doubao")?.has_key) throw new Error("Recognition save changed synthesis credentials");
      await recognition.scrollIntoViewIfNeeded();
      await shot(page, size, scheme, "settings-voice-asr-saved");
      await asrMediaShot("saved");
      await clickVisible(page, page.getByTestId("voice-asr-clear"));
      await page.getByTestId("voice-asr-fallback").waitFor();
      // Turned off: nothing says where any more; and back on.
      const share = page.getByRole("tablist", { name: "把这些设置存到工作区" });
      await clickVisible(page, share.getByRole("tab", { name: "关" }));
      await where.waitFor({ state: "detached", timeout: 5_000 });
      await clickVisible(page, share.getByRole("tab", { name: "开" }));
      await where.waitFor({ timeout: 5_000 });
      if (narrow) await sidebar(page, false);
    });

    // On a hub server this App owns, the switcher adds a workspace there
    // (same address, kept apart) and switches to it; its add-computer dialog
    // offers the server's other computers, one click each.
    await step("工作区 · 在服务器上再开一个", async () => {
      await sidebar(page, true);
      await clickVisible(page, page.locator(".sp-switch .app-hub-trigger"));
      await page.locator(".app-hub-menu").waitFor();
      const entry = page.locator(".app-hub-menu-item", { hasText: "上新建工作区" }).filter({ hasNotText: "这台电脑" });
      await entry.waitFor({ timeout: 10_000 });
      await clickVisible(page, entry);
      const dialog = page.locator(".app-modal");
      await dialog.waitFor({ timeout: 10_000 });
      const title = compactText(await dialog.locator("h3").first().innerText());
      if (!title.includes("192.168.1.20")) throw new Error(`应说明建在哪台服务器上，实际「${title}」`);
      await dialog.locator(".app-field .app-input").fill("team-b");
      await settle(page, 200);
      await shot(page, size, scheme, "dialog-new-workspace-server");
      await clickVisible(page, dialog.getByRole("button", { name: "新建并切换" }));
      await page.locator(".app-modal").waitFor({ state: "hidden", timeout: 30_000 });
      await page.locator(".sp-switch .app-hub-name", { hasText: "team-b" }).waitFor({ timeout: 20_000 });
      // Adding a computer to the new workspace, outside any project: the
      // same one command, from the empty Computers page; it is on that page after.
      await go(page, "电脑", narrow);
      await page.locator("[data-testid=pc-empty]", { hasText: "还没有连上的电脑" }).waitFor({ timeout: 10_000 });
      await settle(page, 200);
      await shot(page, size, scheme, "computers-empty");
      await clickVisible(page, page.locator("[data-testid=pc-empty]").getByRole("button", { name: "开放一台电脑" }));
      const pick = page.locator(".app-modal-add");
      await pick.waitFor({ timeout: 10_000 });
      if (!(await pick.locator("h3").first().innerText()).includes("开放一台电脑") || (await pick.locator("h3").first().innerText()).includes("项目")) throw new Error("工作区里开放电脑不该说「给项目」");
      const box = pick.locator("[data-testid=computer-command]");
      await box.locator(".app-command code", { hasText: "curl -fsSL" }).waitFor({ timeout: 10_000 });
      const ran = await fetch(`http://${HOST}:${mockPort()}/app/mock/run-join`, { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ dir: "~/code/team-b" }) });
      if (!ran.ok) throw new Error(`mock run-join: ${ran.status}`);
      await box.locator("[data-testid=computer-arrived]").waitFor({ timeout: 20_000 });
      await clickVisible(page, box.getByRole("button", { name: "完成" }));
      await page.locator(".app-modal").waitFor({ state: "hidden", timeout: 10_000 });
      // It is a computer of the workspace now, on the page.
      await page.locator(".pc-row", { hasText: "team-b" }).waitFor({ timeout: 20_000 });
      if (narrow) await sidebar(page, true);
      await settle(page, 300);
      await shot(page, size, scheme, "workspace-computer-added");
      if (narrow) await sidebar(page, false);
    });

    // A computer can run more than one workspace: the switcher starts
    // another by name, tags the ones on this computer, and Settings lists
    // them under one heading.
    await step("工作区 · 这台电脑上再开一个", async () => {
      await sidebar(page, true);
      await clickVisible(page, page.locator(".sp-switch .app-hub-trigger"));
      await page.locator(".app-hub-menu").waitFor();
      await clickVisible(page, page.locator(".app-hub-menu-item", { hasText: "在这台电脑上新建工作区" }));
      const dialog = page.locator(".app-modal");
      await dialog.waitFor({ timeout: 10_000 });
      const field = dialog.locator(".app-field .app-input");
      await field.fill("Studio");
      // The internal name follows what was typed: latin names become a slug.
      const note = compactText(await dialog.locator(".app-field .app-small-note").innerText());
      if (!/内部名[:：]\s*studio\b(?!-)/.test(note)) throw new Error(`内部名应按工作区名生成，实际「${note}」`);
      await settle(page, 200);
      await shot(page, size, scheme, "dialog-new-workspace");
      await clickVisible(page, dialog.getByRole("button", { name: "新建并切换" }));
      await page.locator(".app-modal").waitFor({ state: "hidden", timeout: 30_000 });
      // It switches over: the switcher at the bottom shows the new name.
      await page.locator(".sp-switch .app-hub-name", { hasText: "Studio" }).waitFor({ timeout: 20_000 });
      // Both workspaces this computer runs carry the tag; the other one does not.
      await clickVisible(page, page.locator(".sp-switch .app-hub-trigger"));
      await page.locator(".app-hub-menu").waitFor();
      await page.waitForFunction(() => {
        const rows = [...document.querySelectorAll(".app-hub-menu-item")];
        return rows.filter((r) => r.querySelector(".app-hub-menu-tag")).length === 2;
      }, null, { timeout: 10_000 });
      const tagged = await page.locator(".app-hub-menu-item", { has: page.locator(".app-hub-menu-tag") }).allInnerTexts();
      for (const row of tagged.map(compactText)) {
        if (!row.includes("这台电脑")) throw new Error(`这台电脑上的工作区应带标签，实际「${row}」`);
      }
      await settle(page, 200);
      await shot(page, size, scheme, "workspace-local-tag");
      await page.keyboard.press("Escape");
      await page.locator(".app-hub-menu").waitFor({ state: "hidden" }).catch(() => undefined);
      // Settings lists every workspace this computer runs, one card each,
      // the stopped "notes" too.
      await go(page, "设置", narrow);
      await page.locator("[data-local-ws]").first().waitFor({ timeout: 20_000 });
      // (they come in as each answers: give the last one a moment)
      await page.waitForFunction(() => document.querySelectorAll("[data-local-ws]").length >= 3, null, { timeout: 5_000 }).catch(() => undefined);
      const localCount = await page.locator("[data-local-ws]").count();
      if (localCount !== 3) throw new Error(`设置页应列出这台电脑上的三个工作区（含停着的 notes），实际 ${localCount} 个`);
      const heading = compactText(await page.locator(".app-setting-group").first().innerText());
      if (!heading.includes("这台电脑上的工作区")) throw new Error(`设置页应有「这台电脑上的工作区」，实际「${heading}」`);
      await settle(page, 300);
      await shot(page, size, scheme, "settings-local-workspaces");
      if (narrow) await sidebar(page, false);
    });

    await step("新建项目弹窗", async () => {
      await sidebar(page, true);
      await clickVisible(page, page.locator(".app-nav-add"));
      await page.locator(".app-modal .np-input").waitFor();
      // A name, a goal (optional) and its files (optional): listed before
      // it is made, one taken away again.
      const form = page.locator("[data-testid=new-project-form]");
      await form.locator(".np-input").fill("官网改版");
      await form.locator(".np-goal").fill("11 月底前上线新版官网：首页、文档站和下载页，中英双语。");
      await form.locator("input[type=file]").setInputFiles([
        { name: "需求.md", mimeType: "text/markdown", buffer: Buffer.from("# 需求\n") },
        { name: "设计稿.png", mimeType: "image/png", buffer: Buffer.alloc(2048) },
      ]);
      await form.locator("[data-testid=new-project-files] .np-file").nth(1).waitFor({ timeout: 5_000 });
      await form.getByRole("button", { name: "建好，并上传 2 个资料" }).waitFor({ timeout: 5_000 });
      await settle(page, 300);
      await shot(page, size, scheme, "dialog-new-project");
      await clickVisible(page, form.getByRole("button", { name: "去掉 设计稿.png" }));
      await form.getByRole("button", { name: "建好，并上传 1 个资料" }).waitFor({ timeout: 5_000 });
      await closeDialog(page);
      if (narrow) await sidebar(page, false);
    });

    // A project just made is in the sidebar at once, even while the
    // workspaces answer slowly (reading them all again used to hold it back
    // for up to a minute), and stays there.
    await step("新建项目 · 立刻出现在边栏", async () => {
      const slow = async (r) => {
        if (r.request().method() !== "GET") return r.continue();
        await new Promise((res) => setTimeout(res, 8000));
        await r.continue().catch(() => undefined);
      };
      await page.route(/\/app\/hubs\/[^/]+\/projects(\?|$)/, slow);
      await page.route("**/app/overview", slow);
      try {
        await sidebar(page, true);
        await clickVisible(page, page.locator(".app-nav-add"));
        const form = page.locator("[data-testid=new-project-form]");
        await form.locator(".np-input").fill("发布清单");
        const t0 = Date.now();
        await clickVisible(page, form.getByRole("button", { name: "建好了" }));
        await page.locator(".app-sidebar .app-nav-item", { hasText: "发布清单" }).first().waitFor({ timeout: 2_500 });
        if (Date.now() - t0 > 2_500) throw new Error("新建的项目应立刻出现在边栏");
        await closeDialog(page).catch(() => undefined);
        await page.waitForTimeout(9_000); // the slow reads come back (from before it was made)
        if (!(await page.locator(".app-sidebar .app-nav-item", { hasText: "发布清单" }).count())) throw new Error("新建的项目不该被慢回来的旧列表冲掉");
      } finally {
        await page.unroute(/\/app\/hubs\/[^/]+\/projects(\?|$)/, slow);
        await page.unroute("**/app/overview", slow);
      }
      if (narrow) await sidebar(page, false);
    });

    // Adding a member already in the workspace: it shows in the members
    // column at once, while the workspaces answer slowly (the column used
    // to wait for every workspace to be read again).
    await step("项目 · 加成员立刻出现", async () => {
      const slow = async (r) => {
        if (r.request().method() !== "GET") return r.continue();
        await new Promise((res) => setTimeout(res, 8000));
        await r.continue().catch(() => undefined);
      };
      await sidebar(page, true);
      // (in the demo workspace, which has agents to add; earlier steps may
      // have left another on show)
      await clickVisible(page, page.locator(".sp-switch .app-hub-trigger"));
      const studio = page.locator(".app-hub-menu [role=menuitemradio]", { hasText: "Alice" }).first();
      if (await studio.getAttribute("aria-checked") === "true") await page.keyboard.press("Escape");
      else await clickVisible(page, studio);
      await page.locator(".app-hub-menu").waitFor({ state: "detached", timeout: 5_000 });
      await clickVisible(page, page.locator(".app-nav-add"));
      const form = page.locator("[data-testid=new-project-form]");
      await form.locator(".np-input").fill("加人测试");
      await clickVisible(page, form.getByRole("button", { name: "建好了" }));
      // (a new project opens with 添加 agent)
      const dlg = page.locator(".app-modal-add");
      await dlg.waitFor({ timeout: 10_000 });
      await page.route(/\/app\/hubs\/[^/]+\/projects(\/[^/?]+)?(\?|$)/, slow);
      await page.route("**/app/overview", slow);
      try {
        const have = dlg.getByRole("tab", { name: "工作区里已有的" });
        if (!(await have.waitFor({ timeout: 5_000 }).then(() => true, () => false))) {
          throw new Error(`添加 agent 里没有「工作区里已有的」：${(await dlg.innerText()).replace(/\s+/g, " ").slice(0, 300)}`);
        }
        await clickVisible(page, have);
        const row = dlg.locator(".add-local-row").first();
        const name = (await row.locator(".add-local-name").innerText()).trim();
        const t0 = Date.now();
        await clickVisible(page, row.getByRole("button", { name: "加进来" }));
        // (done when the other rows' buttons work again)
        await page.waitForFunction(() => [...document.querySelectorAll(".app-modal-add .add-local-row button")].every((b) => !b.disabled), null, { timeout: 3_000 });
        await closeDialog(page);
        if (narrow) await page.locator(".sp-strip, .sp-side").first().waitFor({ timeout: 5_000 });
        await page.locator(".sp-side .sp-member, .sp-strip .sp-strip-face", { hasText: narrow ? undefined : name }).first().waitFor({ timeout: 3_000 });
        if (Date.now() - t0 > 3_000) throw new Error(`加进项目的「${name}」应立刻出现在成员栏`);
        await page.waitForTimeout(9_000);
        if (!narrow && !(await page.locator(".sp-side .sp-member", { hasText: name }).count())) throw new Error(`「${name}」不该被慢回来的旧列表冲掉`);
      } finally {
        await page.unroute(/\/app\/hubs\/[^/]+\/projects(\/[^/?]+)?(\?|$)/, slow);
        await page.unroute("**/app/overview", slow);
      }
      if (narrow) await sidebar(page, false);
    });

    // The Mac's menu bar asks the page for what it offers (a "myco-menu"
    // event): search, then settings.
    await step("菜单栏 · 搜索、设置", async () => {
      await page.evaluate(() => window.dispatchEvent(new CustomEvent("myco-menu", { detail: "search" })));
      await page.locator(".cp").waitFor({ timeout: 5_000 });
      await page.keyboard.press("Escape");
      await page.locator(".cp").waitFor({ state: "detached", timeout: 5_000 });
      await page.evaluate(() => window.dispatchEvent(new CustomEvent("myco-menu", { detail: "settings" })));
      await page.locator(".app-settings-tab").first().waitFor({ timeout: 5_000 });
    });

    await step("用量", async () => {
      await go(page, "用量", narrow);
      const usage = page.locator(".usage-page");
      await usage.locator(".usage-metrics dd").first().waitFor({ timeout: 15000 });
      if (await usage.locator(".usage-metrics dd").count() !== 4) throw new Error("用量页应有四项概览");
      if (await usage.locator(".usage-agents tbody tr").count() < 8) throw new Error("成员用量应有八个成员");
      if (await usage.locator(".usage-projects tbody tr").count() < 3) throw new Error("项目用量应包含三个项目");
      if (await usage.locator(".usage-model-table tbody tr").count() < 3) throw new Error("模型汇总应有内容");
      if (await usage.locator(".usage-day").count() !== 30) throw new Error("默认显示 30 天");
      const width = await page.evaluate(() => document.documentElement.scrollWidth);
      if (width > size.width) throw new Error(`用量页横向溢出：${width} > ${size.width}`);
      await shot(page, size, scheme, "usage");
      await usage.getByRole("button", { name: "7 天", exact: true }).click();
      await page.waitForFunction(() => document.querySelectorAll(".usage-day").length === 7);
      const project = usage.getByRole("combobox", { name: "项目", exact: true });
      // (a project with usage: the first in the projects table; a project
      // made by an earlier step has none)
      const title = (await usage.locator(".usage-projects tbody th").first().innerText()).trim();
      await project.selectOption({ label: title });
      await usage.locator(".usage-agents tbody tr").first().waitFor({ timeout: 10000 });
      if (await usage.locator(".usage-projects").count()) throw new Error("指定项目时不应再显示项目汇总");
      await project.selectOption("-");
      await usage.locator(".usage-agents tbody tr").first().waitFor({ timeout: 10000 });
      await project.selectOption("");
      await usage.getByRole("button", { name: "30 天", exact: true }).click();
      await usage.locator(".usage-projects tbody tr").first().waitFor({ timeout: 10000 });
      await usage.locator(".usage-member").first().click();
      await page.locator(".conv-detail").first().waitFor({ timeout: 15000 });
      await go(page, "用量", narrow);
      await usage.locator(".usage-metrics dd").first().waitFor({ timeout: 10000 });
      if (await usage.locator(".usage-day").count() !== 30) throw new Error("返回用量页应记住时间范围");
    });

    await step("设置 · myco Connect", async () => {
      await go(page, "设置", narrow);
      await page.locator(".app-settings").waitFor();
      await clickVisible(page, page.locator(".app-settings-tab", { hasText: "工作区" }).first());
      await clickVisible(page, page.getByTestId("connect-entry").first());
      const press = async (locator) => {
        await locator.scrollIntoViewIfNeeded();
        const box = await locator.boundingBox();
        if (!box) throw new Error("Connect control is not visible");
        await page.mouse.click(box.x+box.width/2,box.y+box.height/2);
      };
      const panel = page.getByTestId("connect-access");
      const capture = async slug => {
        await settle(page,300);
        await page.evaluate(() => document.fonts.ready);
        if (BROWSER !== "chromium") {await shot(page,size,scheme,slug);return;}
        const session = await context.newCDPSession(page);
        try {
          const {data} = await session.send("Page.captureScreenshot",{format:"png",fromSurface:true,captureBeyondViewport:false,clip:{x:0,y:0,width:size.width,height:size.height,scale:2}});
          await writeFile(path.join(OUT,`${size.width}x${size.height}-${scheme}-${slug}-2x.png`),Buffer.from(data,"base64"));
        } finally {await session.detach();}
      };
      const toggle = panel.getByRole("switch", {name:"myco Connect",exact:true});
      await page.waitForFunction(() => {const b=document.querySelector('[data-testid="connect-access"] [role="switch"]');return b && !b.disabled;});
      // A failed earlier attempt can leave only this fixture's reservation on.
      // Clean it through the same UI without resetting unrelated mock state.
      if (await toggle.getAttribute("aria-checked") === "true") {
        await press(toggle);
        await page.waitForFunction(() => {const b=document.querySelector('[data-testid="connect-access"] [role="switch"]');return b?.getAttribute("aria-checked")==="false" && !b.disabled;},null,{timeout:20000});
      }
      await capture("connect-setup");
      const pattern = /\/app\/local\/connect(?:\?.*)?$/;
      let release, entered, completed;
      const gate = new Promise((resolve) => { release = resolve; });
      const ready = new Promise((resolve) => { entered = resolve; });
      const drained = new Promise((resolve) => { completed = resolve; });
      let failOnce = true;
      const hold = async (route) => {
        if (route.request().method() !== "POST") { await route.continue(); return; }
        if (failOnce) {failOnce=false;await route.fulfill({status:503,json:{error:"unavailable",message:"Temporary account service failure"}});return;}
        entered();
        try { await gate; await route.continue(); } finally { completed(); }
      };
      const bounded = async (promise, label) => {
        let timer;
        try { return await Promise.race([promise, new Promise((_, reject) => { timer = setTimeout(() => reject(new Error(label)), 15000); })]); }
        finally { clearTimeout(timer); }
      };
      const startPattern = /\/app\/local\/hub(?:\?.*)?$/;
      let startFailure = true;
      const start = async route => {
        if (route.request().method() === "POST" && route.request().postDataJSON()?.tunnel === "connect" && startFailure) {
          startFailure=false;
          await route.fulfill({status:503,json:{error:"tunnel_not_ready",reason:"cloudflare_public_unreachable",message:"Temporary public reachability failure"}});return;
        }
        await route.continue();
      };
      let primary;
      try {
        intentionalConnectFailure.add(page);
        intentionalPublicNotReady.add(page);
        await page.route(startPattern,start);
        await page.route(pattern, hold);
        await press(toggle);
        await panel.getByRole("alert").filter({hasText:"Temporary account service failure"}).waitFor();
        if (await toggle.isDisabled()) throw new Error("Failed Connect cannot retry");
        await shot(page,size,scheme,"connect-retry");
        await press(toggle);
        await bounded(ready, "Connect registration did not reach route");
        // One state at a time: the status line has the only spinner; the
        // switch is disabled, with no second one.
        if (!(await toggle.isDisabled()) || await toggle.locator(".app-spinner").count() || await panel.locator(".app-spinner").count() !== 1) throw new Error("Connect enable should show one spinner, in its status, with the switch disabled");
        await panel.getByText("申请地址…",{exact:true}).first().waitFor();
        await shot(page,size,scheme,"connect-opening");
        await page.keyboard.press("Escape");
        await panel.waitFor({state:"hidden"});
        await clickVisible(page, page.getByTestId("connect-entry").first());
        await panel.waitFor();
        if (!(await toggle.isDisabled())) throw new Error("Reopened dialog lost pending Connect operation");
        release();
        await bounded(drained, "Connect registration handler did not drain");
        // A healthy edge count must not swallow a failed public/start request:
        // the address check failed, in words, with a next step.
        const startError = panel.getByText("隧道已连上，但从公网还打不开这个地址。",{exact:true});
        await startError.waitFor();
        await panel.getByText("未连通",{exact:true}).waitFor();
        await panel.getByRole("button",{name:"在浏览器里打开",exact:true}).waitFor();
        if (await panel.getByText("已连通",{exact:true}).count()) throw new Error("A failed address check also shows Connected");
        await capture("connect-public-failed");
        const observed = await bounded(page.waitForResponse(response => pattern.test(response.url()) && response.request().method()==="GET"),"Connectivity poll did not finish");
        await observed.finished();
        await page.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))));
        if (!(await startError.isVisible())) throw new Error("Healthy metrics hid a failed start request");
        await press(panel.getByRole("button",{name:"重试连接",exact:true}));

        await page.waitForFunction(() => {const b=document.querySelector('[data-testid="connect-access"] [role="switch"]');return b?.getAttribute("aria-checked") === "true" && !b.disabled;},null,{timeout:20000});
      } catch (error) { primary = error; throw error; }
      finally {
        release();
        let cleanup;
        try { await bounded(drained, "Connect registration cleanup did not drain"); } catch (error) { cleanup = error; }
        try { await bounded(page.unroute(pattern, hold), "Connect route cleanup timed out"); } catch (error) { cleanup ||= error; }
        try {await page.unroute(startPattern,start);} finally {intentionalPublicNotReady.delete(page);intentionalConnectFailure.delete(page);}
        if (cleanup && !primary) throw cleanup;
      }
      await panel.getByText("已连通",{exact:true}).waitFor();
      await page.keyboard.press("Escape");
      await panel.waitFor({state:"hidden"});
      const summary = page.getByTestId("connect-summary").first();
      await summary.getByText("已连通",{exact:true}).waitFor();
      if ((await page.getByTestId("connect-entry").first().innerText()).includes("开放到公网")) throw new Error("Enabled Connect still offers initial setup");
      await shot(page,size,scheme,"connect-settings-connected");
      await clickVisible(page,page.getByTestId("connect-entry").first());
      await panel.locator(".pub-link code", {hasText:"https://c-demo-mac.example.com"}).waitFor();
      await press(panel.getByRole("button",{name:"显示二维码",exact:true}));
      await panel.locator("img").waitFor();
      if(await panel.locator(".app-error-text").count()) throw new Error("Connect enable failed");
      const width=await page.evaluate(() => document.documentElement.scrollWidth);
      if(width>size.width) throw new Error(`Connect overflow: ${width} > ${size.width}`);
      await capture("connect-public-access");
      let unhealthy = true;
      let diagnostic = "edge_unreachable";
      const health = async route => {
        if (route.request().method() !== "GET") {await route.continue();return;}
        const response = await route.fetch(); const data = await response.json();
        const checked_at = new Date().toISOString();
        const http2 = {protocol:"http2",protocol_fallback:"quic_unavailable"};
        // The shapes monitorCloudflareReadiness writes while QUIC falls back to HTTP/2.
        if (data.enabled && unhealthy) data.readiness = diagnostic === "connecting" ? {state:"connecting",stage:"starting",ready_connections:0,checked_at}
          : diagnostic === "switching" ? {state:"disconnected",stage:"switching_protocol",diagnostic:"unknown",...http2,ready_connections:0,checked_at}
          : diagnostic === "http2_unreachable" ? {state:"disconnected",stage:"edge",diagnostic,...http2,ready_connections:0,checked_at}
          : diagnostic === "connected_http2" ? {state:"connected",stage:"connected",...http2,ready_connections:2,checked_at}
          : {state:"disconnected",...(diagnostic ? {stage:diagnostic==="dns_error"?"dns":"edge",diagnostic} : {}),ready_connections:0,checked_at};
        await route.fulfill({response,json:data});
      };
      const oneState = async (label) => {
        const spinners = await panel.locator(".app-spinner").count();
        const statuses = await panel.locator(".connect-status").count();
        if (statuses !== 1 || spinners > (label === "connecting" ? 1 : 0)) throw new Error(`Connect ${label}: ${statuses} status lines, ${spinners} spinners`);
      };
      await page.route(pattern,health);
      try {
        await panel.getByText("未连通",{exact:true}).waitFor({timeout:10000});
        await panel.getByText("连不上 Cloudflare 的 7844 端口，多半是代理的 TUN（增强）模式或防火墙拦住了。",{exact:true}).waitFor();
        await oneState("edge");
        await panel.getByRole("button",{name:"复制域名",exact:true}).waitFor();
        if (await panel.getByText(/无法连到 Cloudflare（TCP\/UDP 端口 7844）/).first().isVisible()) throw new Error("Technical text should wait under Details");
        await shot(page,size,scheme,"connect-not-connected");
        diagnostic="fake_ip";
        await panel.getByText(/换成了假 IP（fake-IP）/).first().waitFor({timeout:10000});
        await press(panel.locator(".connect-more summary"));
        await panel.getByText(/198\.18\.0\.0\/15/).first().waitFor({timeout:10000});
        await panel.getByText(/connect-cloudflared\.log/).first().waitFor();
        await capture("connect-fake-ip");
        diagnostic="dns_error";
        await panel.getByText(/代理的 DNS 查不到 Cloudflare 的地址/).first().waitFor({timeout:10000});
        await capture("connect-dns-failed");
        diagnostic="";
        await panel.getByText(/还没查出是哪一步出了问题/).first().waitFor({timeout:10000});
        await oneState("unknown");
        await capture("connect-unknown-stage");
        diagnostic="connecting";
        await panel.getByText("正在检查连接…",{exact:true}).waitFor({timeout:10000});
        await oneState("connecting");
        if (await panel.getByRole("button",{name:"重试连接",exact:true}).count()) throw new Error("Connecting should not offer a retry");
        await capture("connect-connecting");
        diagnostic="switching";
        await panel.getByText("UDP 7844 连接失败，正在改用 HTTP/2（TCP）…",{exact:true}).waitFor({timeout:10000});
        await oneState("connecting");
        if (await panel.getByText("未连通",{exact:true}).count()) throw new Error("Switching to HTTP/2 is still connecting");
        if (await panel.getByRole("button",{name:"重试连接",exact:true}).count()) throw new Error("Switching should not offer a retry");
        await capture("connect-switching-protocol");
        diagnostic="http2_unreachable";
        await panel.getByText("通过 HTTP/2（TCP 7844）也无法连接 Cloudflare。",{exact:true}).waitFor({timeout:10000});
        await panel.getByText("未连通",{exact:true}).waitFor();
        await oneState("http2");
        await panel.getByRole("button",{name:"复制域名",exact:true}).waitFor();
        await capture("connect-http2-unreachable");
        diagnostic="connected_http2";
        await panel.getByText("已连通",{exact:true}).waitFor({timeout:10000});
        await oneState("connected-http2");
        if (await panel.locator('[role="alert"], .connect-help-what').count()) throw new Error("HTTP/2 connection is not a warning");
        await press(panel.locator(".connect-more summary"));
        await panel.getByText(/经 HTTP\/2（TCP）连接/).first().waitFor();
        await capture("connect-connected-http2");
        diagnostic="dns_error";
        await page.goto(`${r.base}/?lang=en`);
        await page.locator(".app-shell").waitFor();
        await settle(page,300);
        await go(page,"Settings",narrow);
        await clickVisible(page,page.locator(".app-settings-tab",{hasText:"Workspaces"}).first());
        await clickVisible(page,page.getByTestId("connect-entry").first());
        await panel.getByText("Not connected",{exact:true}).waitFor();
        await panel.getByText(/Your proxy's DNS can't find Cloudflare's address/).first().waitFor();
        await press(panel.locator(".connect-more summary"));
        await panel.getByText(/port 7844 has not been tested/).first().waitFor();
        await capture("connect-dns-failed-en");
        diagnostic="fake_ip";
        await panel.getByText(/swaps Cloudflare's address for a fake IP/).first().waitFor({timeout:10000});
        diagnostic="switching";
        await panel.getByText("UDP port 7844 is unavailable. Switching to HTTP/2 over TCP…",{exact:true}).waitFor({timeout:10000});
        await oneState("connecting");
        await capture("connect-switching-protocol-en");
        diagnostic="http2_unreachable";
        await panel.getByText("Cloudflare can't be reached over HTTP/2 (TCP port 7844) either.",{exact:true}).waitFor({timeout:10000});
        diagnostic="edge_unreachable";
        await panel.getByText(/Can't reach Cloudflare on port 7844/).first().waitFor({timeout:10000});
        await capture("connect-not-connected-en");
        unhealthy = false;
        await panel.getByText("Connected",{exact:true}).waitFor({timeout:10000});
        await page.goto(`${r.base}/?lang=zh`);
        await page.locator(".app-shell").waitFor();
        await settle(page,300);
        await go(page,"设置",narrow);
        await clickVisible(page,page.locator(".app-settings-tab",{hasText:"工作区"}).first());
        await page.getByTestId("connect-summary").first().getByText("已连通",{exact:true}).waitFor();
        await clickVisible(page,page.getByTestId("connect-entry").first());
        await panel.getByText("已连通",{exact:true}).waitFor();
        // Reload discarded the previous QR preview; show it again for late-result coverage below.
        await press(panel.getByRole("button",{name:"显示二维码",exact:true}));
        await panel.locator("img").waitFor();
      } finally {await page.unroute(pattern,health);}
      await page.waitForFunction(() => !document.querySelector('[data-testid="connect-access"] [role="switch"]').disabled);
      await press(panel.getByRole("button",{name:"显示二维码",exact:true}));
      await panel.locator("img").waitFor({state:"hidden"});
      const qrPattern = /\/app\/local\/connect\/qr(?:\?.*)?$/;
      let releaseQR, capturedQR, drainedQR;
      const qrGate = new Promise((resolve) => { releaseQR = resolve; });
      const qrReady = new Promise((resolve) => { capturedQR = resolve; });
      const qrDone = new Promise((resolve) => { drainedQR = resolve; });
      let qrHandlerError;
      const oldQR = async (route) => {
        try {
          const response = await route.fetch({timeout:10000});
          if (!response.ok()) throw new Error("QR snapshot HTTP failure");
          capturedQR(); await qrGate; await route.fulfill({response});
        } catch (error) { qrHandlerError=error; capturedQR(); await route.abort().catch(() => {}); }
        finally { drainedQR(); }
      };
      let qrFailure;
      try {
        await page.route(qrPattern,oldQR);
        await press(panel.getByRole("button",{name:"显示二维码",exact:true}));
        await bounded(qrReady,"QR snapshot was not captured");
        if (qrHandlerError) throw qrHandlerError;
        let releaseClose, enteredClose;
        const closingGate = new Promise(resolve => {releaseClose=resolve;});
        const closingReady = new Promise(resolve => {enteredClose=resolve;});
        let closeFailure = true;
        const closing = async route => {
          if (route.request().method() !== "DELETE") {await route.continue();return;}
          enteredClose();await closingGate;
          if (closeFailure) {closeFailure=false;await route.fulfill({status:503,json:{error:"unavailable",message:"Temporary cleanup failure"}});return;}
          await route.continue();
        };
        intentionalConnectFailure.add(page);
        await page.route(pattern,closing);
        try {
          await press(toggle);
          await bounded(closingReady,"Connect cleanup did not start");
          if (!(await toggle.isDisabled()) || await toggle.locator(".app-spinner").count() || await panel.locator(".app-spinner").count() !== 1) throw new Error("Connect close should show one spinner, in its status, with the switch disabled");
          await panel.getByText("正在关闭公网访问…",{exact:true}).first().waitFor();
          await shot(page,size,scheme,"connect-closing");
          releaseClose();
          await panel.getByRole("alert").filter({hasText:"Temporary cleanup failure"}).waitFor();
          if (await panel.getByRole("button",{name:"重试连接",exact:true}).count()) throw new Error("Failed close incorrectly offers reconnect");
          await press(panel.getByRole("button",{name:"重试关闭",exact:true}));
          await page.waitForFunction(() => {const b=document.querySelector('[data-testid="connect-access"] [role="switch"]');return b?.getAttribute("aria-checked")==="false" && !b.disabled;},null,{timeout:20000});
          await panel.getByText("公网访问已关闭，本机工作区仍可用。",{exact:true}).waitFor();
        } finally {releaseClose();await page.unroute(pattern,closing);intentionalConnectFailure.delete(page);}
        const delivered = page.waitForResponse((response) => qrPattern.test(response.url()));
        releaseQR();
        const lateResponse = await bounded(delivered,"Old QR response did not reach the page");
        await bounded(lateResponse.finished(),"Old QR response body did not finish");
        await bounded(qrDone,"Old QR response was not released");
        if (qrHandlerError) throw qrHandlerError;
        await page.evaluate(() => new Promise((resolve) => requestAnimationFrame(() => requestAnimationFrame(resolve))));
        if(await panel.locator(".pub-link, img").count()) throw new Error("Late QR restored a disabled Connect address");
      } catch (error) { qrFailure=error;throw error; }
      finally {
        releaseQR();let cleanup;
        try {await bounded(qrDone,"QR cleanup did not drain");}catch(error){cleanup=error;}
        try {await bounded(page.unroute(qrPattern,oldQR),"QR route cleanup timed out");}catch(error){cleanup ||= error;}
        if(cleanup&&!qrFailure)throw cleanup;
      }
      await page.keyboard.press("Escape");
      await panel.waitFor({state:"hidden"});
      await page.getByRole("status").filter({hasText:"公网访问已关闭，本机工作区仍可用。"}).first().waitFor();
    });

    await step("设置", async () => {
      await go(page, "设置", narrow);
      await page.locator(".app-settings").waitFor({ timeout: 20_000 });
      await settle(page);
      await shot(page, size, scheme, "settings");
      // No hub of your own yet: a server's command, or a sentence for your agent.
      await clickVisible(page, page.locator(".app-settings-tab", { hasText: "工作区" }).first());
      const add = page.getByRole("button", { name: "添加工作区" });
      await add.first().waitFor({ timeout: 10_000 });
      {
        await clickVisible(page, add.first());
        const dlg = page.locator(".app-modal");
        await clickVisible(page, dlg.getByRole("button", { name: "还没有链接？" }));
        // Over SSH first: the SSH hosts, one server picked at a time.
        const hubSSH = dlg.locator("[data-testid=connect-ssh]");
        await hubSSH.locator(".cx-row", { hasText: "hk-vps" }).waitFor({ timeout: 10_000 });
        await settle(page, 200);
        await shot(page, size, scheme, "connect-hub-ssh");
        await clickVisible(page, dlg.getByRole("tab", { name: "复制命令" }));
        const way = dlg.locator("[data-testid=connect-agent-way] .add-sentence-text");
        await way.waitFor({ timeout: 5_000 });
        if (!(await way.innerText()).includes("agent-setup.md")) throw new Error("添加工作区里应有让 agent 帮你装的那句话");
        await settle(page, 200);
        await shot(page, size, scheme, "connect-agent");
        // A server where sudo wants a password: what to run instead.
        await clickVisible(page, dlg.getByRole("tab", { name: "用 SSH 装到服务器上" }));
        await clickVisible(page, hubSSH.locator(".cx-row", { hasText: "old-pi" }));
        await clickVisible(page, hubSSH.getByRole("button", { name: "装好并加进来" }));
        await hubSSH.locator(".cx-error", { hasText: "sudo" }).waitFor({ timeout: 10_000 });
        await hubSSH.locator(".cx-error .app-command code", { hasText: "install-hub.sh" }).waitFor({ timeout: 5_000 });
        await settle(page, 200);
        await shot(page, size, scheme, "connect-hub-ssh-error");
        // One that works: installed, added, and the dialog closes.
        await clickVisible(page, hubSSH.getByRole("button", { name: "再连别的" }));
        await clickVisible(page, hubSSH.locator(".cx-row", { hasText: "hk-vps" }));
        await clickVisible(page, hubSSH.getByRole("button", { name: "装好并加进来" }));
        await hubSSH.locator(".cx-step.is-running").first().waitFor({ timeout: 10_000 });
        await dlg.waitFor({ state: "hidden", timeout: 20_000 });
      }
      // Opening a workspace of this computer to the internet can be
      // cancelled while it opens (it used to hang there with no way out).
      await clickVisible(page, page.getByRole("button", { name: "开放到公网" }));
      const pub = page.locator(".app-modal", { hasText: "让不在同一局域网的电脑" });
      // One click is the default, even before cloudflared is installed.
      await pub.locator(".app-choice:not(.disabled)", { hasText: "一键开放" }).locator("input:checked").waitFor({ state: "attached", timeout: 5_000 });
      await settle(page, 200);
      await shot(page, size, scheme, "open-to-internet");
      // A missing Tailscale must lead to install/login guidance, not a dead row.
      await clickVisible(page,pub.locator(".connect-alternatives > summary"));
      await clickVisible(page, pub.locator(".pub-option", { hasText: "Tailscale Funnel" }));
      const setup = pub.getByTestId("tailscale-setup");
      await setup.waitFor();
      if (!(await pub.getByRole("button", { name: "开放", exact: true }).isDisabled())) throw new Error("未安装 Tailscale 时应先引导安装");
      for (const [platform, command] of [["Windows", "winget install --exact --id Tailscale.Tailscale"], ["macOS", "brew install --cask tailscale-app"], ["Linux", "https://tailscale.com/install.sh"]]) {
        await clickVisible(page, setup.getByRole("button", { name: platform, exact: true }));
        await setup.locator(".app-command code").first().filter({ hasText: command }).waitFor();
      }
      await clickVisible(page, setup.getByRole("button", { name: "Windows", exact: true }));
      let downloadURL = "";
      const downloadRoute = /\/app\/open-url$/;
      const downloadHandler = async route => { downloadURL = route.request().postDataJSON().url; await route.fulfill({ status: 200, contentType: "application/json", body: '{"ok":true}' }); };
      await page.route(downloadRoute, downloadHandler);
      try {
        await clickVisible(page, setup.getByRole("button", { name: "打开官方下载" }));
        await page.waitForTimeout(100);
        if (downloadURL !== "https://tailscale.com/download/windows") throw new Error("应打开 Tailscale 官方 Windows 下载页");
      } finally { await page.unroute(downloadRoute, downloadHandler); }
      await clickVisible(page, setup.locator("summary"));
      await setup.locator("details code", { hasText: "myco hub up --tunnel tailscale" }).waitFor();
      await clickVisible(page, setup.locator("summary"));
      await shot(page, size, scheme, "open-to-internet-tailscale-setup");
      await fetch(`http://${HOST}:${mockPort()}/app/mock/local`, { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ tailscale_installed: true }) });
      try {
        await clickVisible(page, setup.getByRole("button", { name: "我已安装，重新检测" }));
        await setup.waitFor({ state: "hidden" });
        if (!(await pub.getByRole("button", { name: "开放", exact: true }).isEnabled())) throw new Error("安装后检测应解锁下一步");
      } finally {
        await fetch(`http://${HOST}:${mockPort()}/app/mock/local`, { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ tailscale_installed: false }) });
      }
      await clickVisible(page, pub.locator(".pub-option", { hasText: "一键开放" }));
      await clickVisible(page, pub.getByRole("button", { name: "开放", exact: true }));
      await pub.getByRole("button", { name: "正在开放…" }).waitFor({ timeout: 5_000 });
      await pub.locator("[data-testid=opening] .pub-steps li").first().waitFor({ timeout: 5_000 });
      await settle(page, 200);
      await shot(page, size, scheme, "open-to-internet-opening");
      await clickVisible(page, pub.getByRole("button", { name: "取消" }));
      await pub.locator("button.app-btn-primary:enabled", { hasText: "开放" }).waitFor({ timeout: 3_000 });
      // An older Windows backend could return HTTP 200 with no public URL.
      // Neither that response nor a not-ready error may show the success panel.
      let publicResponse = "empty";
      const localHubRoute = /\/app\/local\/hub$/;
      const publicHandler = async (route) => {
        const notReady = publicResponse === "pending" || publicResponse === "edge";
        const body = notReady
          ? { error: "tunnel_not_ready", reason: publicResponse === "pending" ? "cloudflare_dns_error" : "cloudflare_edge_unreachable", message: "tunnel not ready", retryable: true }
          : { hub: {}, public_url: publicResponse === "ready" ? "https://ready.example.test" : "", warnings: [] };
        if (notReady) intentionalPublicNotReady.add(page);
        await route.fulfill({ status: notReady ? 503 : 200, contentType: "application/json", body: JSON.stringify(body) });
      };
      await page.route(localHubRoute, publicHandler);
      try {
        await clickVisible(page, pub.getByRole("button", { name: "开放", exact: true }));
        await pub.getByText("尚未拿到有效的公网地址", { exact: false }).waitFor({ timeout: 5_000 });
        if (await pub.locator("[data-testid=opened]").count()) throw new Error("空地址不能显示已开放");
        publicResponse = "pending";
        await clickVisible(page, pub.getByRole("button", { name: "开放", exact: true }));
        await pub.getByText("失败阶段：DNS 解析", { exact: false }).waitFor({ timeout: 5_000 });
        await pub.getByText("尚未测试 7844 端口", { exact: false }).waitFor();
        if (await pub.locator("[data-testid=opened]").count()) throw new Error("公网未就绪不能显示已开放");
        await shot(page, size, scheme, "open-to-internet-not-ready");
        publicResponse="edge";
        await clickVisible(page,pub.getByRole("button",{name:"开放",exact:true}));
        await pub.getByText(/无法连到 Cloudflare（TCP\/UDP 端口 7844）/).waitFor({timeout:5000});
        publicResponse = "ready";
        await clickVisible(page, pub.getByRole("button", { name: "开放", exact: true }));
        await pub.locator("[data-testid=opened]").waitFor({ timeout: 5_000 });
        await pub.locator(".pub-link code", { hasText: "https://ready.example.test" }).waitFor();
        await clickVisible(page, pub.getByRole("button", { name: "完成", exact: true }));
      } finally { intentionalPublicNotReady.delete(page); await page.unroute(localHubRoute, publicHandler); }
      await pub.waitFor({ state: "hidden", timeout: 5_000 });
    });

    // Removing a workspace (last: it changes what the later steps would
    // see) only touches this App, so it is done at once even when the
    // workspaces answer slowly; the one removed leaves every page and
    // nothing asks it again.
    await step("设置 · 本机名字头像跨升级保留", async () => {
      // Each scenario owns a fake local profile. Browser storage is deliberately
      // cleared between launches; the profile survives, just as the Go file does.
      const durable = { "myco-lang": "zh", "myco-theme": scheme };
      let failSave = true, savedHub = "";
      const imageURL = "/app/preferences/images/" + "a".repeat(64) + ".png";
      const preview = await browser.newContext({ viewport: size, colorScheme: scheme, deviceScaleFactor: Number(process.env.UI_SMOKE_SCALE) || 1 });
      const check = await preview.newPage();
      const errors = [];
      check.on("pageerror", error => errors.push(error.stack || String(error)));
      check.on("crash", () => errors.push("Language page crashed"));
      await preview.addInitScript(() => {
        // A full WebView cache must never discard an avatar that the App saved.
        const set = Storage.prototype.setItem;
        Storage.prototype.setItem = function(key,value) {
          if (key === "myco-app-hub-looks") throw new DOMException("full", "QuotaExceededError");
          return set.call(this,key,value);
        };
      });
      await preview.route(/\/app\/preferences(?:\/.*)?$/, async route => {
        const request = route.request(); const url = new URL(request.url());
        if (url.pathname.startsWith("/app/preferences/images/")) {
          await route.fulfill({status:200,contentType:"image/png",body:Buffer.from(TINY_PNG,"base64")}); return;
        }
        if (request.method() === "PATCH" && url.pathname.includes("/hubs/")) {
          if (failSave) { await route.fulfill({status:503,contentType:"application/json",body:'{"error":"local_preferences"}'}); return; }
          const {name,look} = request.postDataJSON(); savedHub = decodeURIComponent(url.pathname.split("/").at(-1));
          if (!look.pic?.startsWith("data:image/")) throw new Error("the selected picture must reach the local backend");
          durable["myco-app-hub-names"] = JSON.stringify({[savedHub]:name});
          durable["myco-app-hub-looks"] = JSON.stringify({[savedHub]:{...look,pic:imageURL}});
        } else if (request.method() === "PATCH") Object.assign(durable,request.postDataJSON().values);
        await route.fulfill({status:200,contentType:"application/json",body:JSON.stringify({version:1,values:durable})});
      });
      try {
        await check.goto(`${r.base}/?lang=zh`); await check.locator(".app-shell").waitFor();
        await go(check,"设置",narrow);
        await clickVisible(check,check.locator(".app-settings-tab",{hasText:"工作区"}).first());
        await clickVisible(check,check.getByRole("button",{name:"改名字和头像",exact:true}).first());
        const dialog = check.locator(".app-modal",{hasText:"工作区的名字和头像"});
        await dialog.locator("input.app-input").fill("Demo workspace");
        await dialog.locator('input[type="file"]').setInputFiles({name:"demo.png",mimeType:"image/png",buffer:Buffer.from(TINY_PNG,"base64")});
        await dialog.locator(".av-top img").waitFor();
        await clickVisible(check,dialog.getByRole("button",{name:"保存",exact:true}));
        await dialog.getByText("未能保存名字和头像",{exact:false}).waitFor();
        if (durable["myco-app-hub-looks"]) throw new Error("a failed save must not change the profile");
        failSave = false;
        await clickVisible(check,dialog.getByRole("button",{name:"保存",exact:true}));
        await dialog.waitFor({state:"hidden"});
        if (!savedHub) throw new Error("the workspace edit did not reach the backend");
        await check.evaluate(()=>localStorage.clear());
        await check.reload(); await check.locator(".app-shell").waitFor();
        await go(check,"设置",narrow);
        await clickVisible(check,check.locator(".app-settings-tab",{hasText:"工作区"}).first());
        const card = check.locator(".app-setting-card").filter({has:check.getByRole("heading",{name:"Demo workspace",exact:true})});
        await card.locator(`img[src="${imageURL}"]`).waitFor();
        await clickVisible(check,card.getByRole("button",{name:"改名字和头像",exact:true}));
        await dialog.locator(`img[src="${imageURL}"]`).waitFor();
        if (await dialog.locator("input.app-input").inputValue() !== "Demo workspace") throw new Error("the saved alias was lost on relaunch");
        await shot(check,size,scheme,"local-workspace-preferences");
        if (errors.length) throw new Error(errors.join("\n"));
      } finally { await preview.close(); }
    });

    await step("设置 · 项目文件额度", async () => {
      await go(page,"设置",narrow);
      // Its own entry in Settings, not under 工作区.
      await clickVisible(page,page.locator(".app-settings-tab",{hasText:"工作区"}));
      await page.locator(".app-settings-head h2",{hasText:"工作区"}).waitFor();
      if(await page.locator('[data-setting="project-storage"]').count())throw Error("项目文件额度不该再放在「工作区」里");
      await clickVisible(page,page.locator(".app-settings-tab",{hasText:"项目文件"}));
      const card=page.locator('[data-setting="project-storage"][data-hub="hub_studio"]');
      await card.locator("select").selectOption("website");
      const files=card.getByRole("spinbutton",{name:"文件数上限",exact:true});
      const capacity=card.getByRole("spinbutton",{name:"项目总大小上限（GiB）",exact:true});
      await files.waitFor();
      await files.fill("10001");
      if(!await card.getByRole("button",{name:"保存",exact:true}).isDisabled())throw Error("file limit must enforce hard cap");
      await files.fill("2000");await capacity.fill("4");
      await card.getByRole("button",{name:"保存",exact:true}).click();
      await card.getByRole("status").filter({hasText:"已保存"}).waitFor();
      const quota=await page.evaluate(async()=>await(await fetch("/app/hubs/hub_studio/projects/website/storage")).json());
      if(quota.files_max!==2000||quota.bytes_max!==4*1024**3)throw Error("saved project quota did not round-trip");
      await shot(page,size,scheme,"project-storage");
      await card.getByRole("button",{name:"使用工作区默认值",exact:true}).click();
      await page.waitForFunction(()=>document.querySelector('[data-setting="project-storage"][data-hub="hub_studio"] input[type=number]')?.value==="1000");
      await closeSettings(page);
    });

    await step("设置 · 移除工作区", async () => {
      await closeSettings(page);
      await sidebar(page, true);
      await clickVisible(page, page.locator(".sp-switch .app-hub-trigger"));
      const studio = page.locator(".app-hub-menu [role=menuitemradio]", { hasText: "Alice" }).first();
      if (await studio.getAttribute("aria-checked") === "true") await page.keyboard.press("Escape");
      else await clickVisible(page, studio);
      await go(page, "用量", narrow);
      await page.locator(".usage-metrics dd").first().waitFor({ timeout: 10_000 });
      const shownBefore = (await page.locator(".sp-switch .app-hub-name, .app-hub-pill-name").first().innerText().catch(() => "")).trim();
      await go(page, "设置", narrow);
      // Hold a refresh that read the workspace list before the removal.
      // Its late overview must not restore that list and remount UsagePage.
      // Keep the fixture local to this case. The two signals deliberately mean
      // different things: reaching the route is not yet an old response snapshot.
      const attempts = [];
      const withOldOverview = async (label, body) => {
        const began = Date.now();
        const state = { label, requests: 0, entered: 0, captured: 0, fetchFailed: 0, responseFailed: 0, fetchStatus: null, pending: 0, released: false, unrouted: false, cleanup: false, events: [] };
        attempts.push(state);
        const mark = (phase) => { state.events.push({ phase, ms: Date.now() - began }); state.events = state.events.slice(-16); };
        const summary = () => JSON.stringify(state); // Counts/phases only; no URLs, headers or response data.
        const bounded = async (promise, ms, phase) => {
          let timer;
          try { return await Promise.race([promise, new Promise((_, reject) => { timer = setTimeout(() => reject(new Error(`${phase}: ${summary()}`)), ms); })]); }
          finally { clearTimeout(timer); }
        };
        let releaseOverview, captured, fetchFailed;
        const held = new Promise(resolve => { releaseOverview = () => { state.released = true; resolve(); }; });
        const ready = new Promise(resolve => { captured = resolve; });
        const failedFetch = new Promise(resolve => { fetchFailed = resolve; });
        let closed = false, primaryFailure = false;
        const work = new Set();
        const isOverview = request => new URL(request.url()).pathname === "/app/overview";
        const onRequest = request => { if (isOverview(request)) { state.requests++; mark("request"); } };
        const onFailed = request => { if (isOverview(request)) { state.responseFailed++; mark("request-failed"); } };
        const slowOverview = route => {
          const task = Promise.resolve().then(async () => {
            state.entered++; state.pending++; mark("route-entered");
            try {
              if (closed) { await route.continue().catch(() => undefined); return; }
              const response = await route.fetch({ timeout: 10_000 });
              state.fetchStatus = response.status();
              if (!response.ok()) throw new Error("Overview snapshot HTTP failure");
              state.captured++; mark("old-response-captured"); captured();
              await held;
              await route.fulfill({ response }).catch(() => { state.responseFailed++; mark("fulfill-failed"); });
            } catch {
              state.fetchFailed++; mark("fetch-failed"); fetchFailed();
            } finally { state.pending--; }
          });
          work.add(task);
          void task.then(() => work.delete(task), () => work.delete(task));
          return task;
        };
        try {
          page.on("request", onRequest); page.on("requestfailed", onFailed);
          await page.route("**/app/overview", slowOverview);
          await page.evaluate(() => window.dispatchEvent(new KeyboardEvent("keydown", { key: "r", ctrlKey: true, metaKey: true, bubbles: true })));
          await bounded(Promise.race([ready, failedFetch.then(() => { throw new Error(`Old overview fetch failed: ${summary()}`); })]), 10_000, "Old overview capture not ready");
          await body(releaseOverview);
        } catch (error) { primaryFailure = true; throw error; }
        finally {
          closed = true; releaseOverview(); mark("release");
          page.off("request", onRequest); page.off("requestfailed", onFailed);
          let cleanupError;
          // Drain released handlers before disabling interception; doing both
          // concurrently can invalidate a still-pending route.fulfill(). Even
          // when draining fails, always try to remove this fixture's route.
          try { await bounded(Promise.allSettled([...work]), 1_500, "Overview handlers did not settle"); }
          catch (error) { cleanupError = error; }
          try {
            await bounded(page.unroute("**/app/overview", slowOverview), 500, "Overview route removal timed out");
            state.unrouted = true;
          } catch (error) { cleanupError ??= error; }
          state.cleanup = state.unrouted && !page.listeners("request").includes(onRequest) && !page.listeners("requestfailed").includes(onFailed) && state.pending === 0;
          if (!state.cleanup) cleanupError ??= new Error(`Overview fixture cleanup incomplete: ${summary()}`);
          if (cleanupError) mark("cleanup-failed");
          log(`    overview-fixture ${summary()}`);
          // Preserve the original preparation/assertion stack, even on timeout.
          if (cleanupError && !primaryFailure) throw cleanupError;
        }
      };
      // Fail preparation with an actual captured response still held, then prove
      // this Page has no old route/listener/work left before its normal attempt.
      const injected = new Error("controlled overview preparation failure");
      const injectedStack = injected.stack;
      let injectionSeen = false;
      try { await withOldOverview("cleanup-check", async () => { throw injected; }); }
      catch (error) { if (error !== injected || error.stack !== injectedStack) throw error; injectionSeen = true; }
      if (!injectionSeen) throw new Error("Preparation failure was swallowed");
      const previous = attempts.at(-1);
      if (!previous.cleanup || previous.pending !== 0 || !previous.released || previous.responseFailed !== 0) throw new Error("Preparation failure left an overview fixture behind");
      const enteredBefore = previous.entered;
      const freshRead = await page.evaluate(async () => {
        const ctl = new AbortController(); const timer = setTimeout(() => ctl.abort(), 2_000);
        try { return (await fetch("/app/overview", { signal: ctl.signal })).status; }
        finally { clearTimeout(timer); }
      });
      if (freshRead !== 200 || previous.entered !== enteredBefore) throw new Error("Preparation failure polluted the next read on the same Page");
      log("    overview-fixture cleanup-check: fresh same-Page read=200, old route not re-entered");
      let removed = "";
      await withOldOverview("removal", async (releaseOverview) => {
        const asked = [];
        const onResponse = (r) => { if (r.status() === 404 && /\/app\/hubs\//.test(r.url())) asked.push(r.url()); };
        try {
          page.on("response", onResponse);
          const rm = page.locator("[data-testid=settings-dialog]").getByRole("button", { name: /^移除/ }).first();
          await clickVisible(page, rm);
          const dlg = page.locator(".app-modal", { hasText: "只会从这个 App 里移除" });
          await dlg.waitFor({ timeout: 5_000 });
          removed = ((await dlg.innerText()).match(/移除 (.+?)？/) || [])[1] || "";
          if (!removed) throw new Error("移除的确认框应写着要移除哪个工作区");
          const t0 = Date.now();
          await clickVisible(page, dlg.getByRole("button", { name: "移除工作区" }));
          await dlg.waitFor({ state: "detached", timeout: 3_000 });
          if (Date.now() - t0 > 2_000) throw new Error(`移除工作区不该等工作区回话：用了 ${Date.now() - t0}ms`);
          releaseOverview();
          await page.waitForTimeout(1_500);
          if (asked.length) throw new Error(`移除后不该再问那个工作区：${asked[0]}`);
        } finally {
          releaseOverview();
          page.off("response", onResponse);
        }
      });
      await closeSettings(page);
      await sidebar(page, true);
      const shownAfter = (await page.locator(".sp-switch .app-hub-name").first().innerText()).trim();
      if (removed === shownBefore && shownAfter === removed) throw new Error(`移除了正在看的工作区，应换到别的：还是「${shownAfter}」`);
      await clickVisible(page, page.locator(".sp-switch .app-hub-trigger"));
      const names = await page.locator(".app-hub-menu [role=menuitemradio] .app-hub-menu-name").allInnerTexts();
      await page.keyboard.press("Escape");
      if (names.map((n) => n.trim()).includes(removed)) throw new Error(`移除的「${removed}」不该还在工作区菜单里`);
    });
  } finally {
    await context.close().catch(() => undefined);
  }
}

/** Builds the App into a folder of its own (not internal/web/dist). */
async function buildApp(viteBin) {
  const dir = path.join(OUT, ".app");
  const build = start("vite build", [viteBin, "build", "--outDir", dir, "--emptyOutDir", "--logLevel", "warn"], {});
  const code = await new Promise((resolve) => build.on("exit", resolve));
  if (code !== 0) throw new Error(`Building the App failed (exit ${code}).\n${build.output()}`);
  return dir;
}

const TYPES = { ".html": "text/html; charset=utf-8", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml",
  ".png": "image/png", ".woff2": "font/woff2", ".json": "application/json", ".ico": "image/x-icon" };

/** Serves the built App on port, and /app and /api from that run's mock. */
function serveApp(dir, port, mock) {
  const server = http.createServer(async (req, res) => {
    const url = new URL(req.url || "/", `http://${HOST}`);
    if (url.pathname.startsWith("/app/") || url.pathname.startsWith("/api/")) {
      const up = http.request({ host: HOST, port: mock, path: req.url, method: req.method, headers: req.headers }, (r) => {
        res.writeHead(r.statusCode || 502, r.headers);
        r.pipe(res);
      });
      up.on("error", () => { if (!res.headersSent) res.writeHead(502); res.end(); });
      req.pipe(up);
      return;
    }
    const file = path.join(dir, path.normalize(url.pathname === "/" ? "/index.html" : url.pathname));
    if (!file.startsWith(dir)) { res.writeHead(403); res.end(); return; }
    try {
      const data = await readFile(file);
      res.writeHead(200, { "Content-Type": TYPES[path.extname(file)] || "application/octet-stream" });
      res.end(data);
    } catch {
      // Like Vite's dev server: any other path is the App (a missing
      // built file is still a 404).
      if (url.pathname.startsWith("/assets/")) { res.writeHead(404); res.end(); return; }
      res.writeHead(200, { "Content-Type": TYPES[".html"] });
      res.end(await readFile(path.join(dir, "index.html")));
    }
  });
  return new Promise((resolve, reject) => {
    server.once("error", reject);
    server.listen(port, HOST, () => resolve(server));
  });
}

function seconds(ms) {
  return ms >= 60_000 ? `${Math.floor(ms / 60_000)}m${Math.round((ms % 60_000) / 1000)}s` : `${(ms / 1000).toFixed(1)}s`;
}

async function main() {
  const t0 = Date.now();
  const combos = VIEWPORTS.flatMap((size) => SCHEMES.map((scheme) => ({ size, scheme, key: `${size.width}-${scheme}` })))
    .filter((c) => !COMBOS.length || COMBOS.some((x) => c.key === x || `${c.size.width}x${c.size.height}-${c.scheme}` === x));
  if (!combos.length) throw new Error(`--combo matches none of: ${VIEWPORTS.flatMap((v) => SCHEMES.map((s) => `${v.width}-${s}`)).join(", ")}`);
  log("myco App · 界面冒烟测试");
  log(`  ${combos.length} 个窗口组合${SERIAL || combos.length === 1 ? "，一个接一个" : "，同时跑"}；mock 后端从 ${MOCK_PORT}、App 从 ${APP_PORT} 起各用一个端口`);
  if (ONLY.length) log(`  只跑名字里有「${ONLY.join("」或「")}」的步骤`);
  if (SHARD) log(`  第 ${SHARD.i}/${SHARD.n} 片：每个窗口只跑第 ${shardRange().from + 1}–${shardRange().to} 个步骤（共 ${STEPS} 个）`);

  for (let i = 0; i < combos.length; i++) {
    await requirePort(MOCK_PORT + i, "a mock backend");
    await requirePort(APP_PORT + i, "the App");
  }

  const viteBin = path.join(WEB, "node_modules", "vite", "bin", "vite.js");
  try {
    await access(viteBin);
  } catch {
    throw new Error(`Vite is not installed (${viteBin} is missing). Run: cd web && npm install`);
  }
  const mockEntry = path.join(WEB, "mock", "app-server.mjs");
  await access(mockEntry);

  const { label, browserType } = await loadPlaywright();
  log(`  Playwright ${BROWSER}: ${label}${NO_RETRY ? "; retry disabled" : ""}`);

  let browser;
  try {
    browser = await browserType.launch({
      headless: true,
      ...(process.env.UI_SMOKE_EXECUTABLE ? { executablePath: process.env.UI_SMOKE_EXECUTABLE } : {}),
    });
  } catch (err) {
    throw new Error(
      `Playwright is installed (${label}) but could not start a browser.\n${err.message}\n` +
      "This script does not download browsers. Install the browser first, or set " +
      "UI_SMOKE_EXECUTABLE to a Chromium/Chrome binary.",
    );
  }

  await mkdir(OUT, { recursive: true });
  const servers = [];
  const runs = [];
  try {
    const tb = Date.now();
    const dir = await buildApp(viteBin);
    log(`  构建 App ${seconds(Date.now() - tb)}`);
    for (let i = 0; i < combos.length; i++) {
      const mock = start(`mock 后端 ${combos[i].key}`, [mockEntry], { APP_MOCK_PORT: String(MOCK_PORT + i) });
      await waitForHttp(`http://${HOST}:${MOCK_PORT + i}/app/hubs`, mock);
      servers.push(await serveApp(dir, APP_PORT + i, MOCK_PORT + i));
    }

    const go = (c, i) => {
      const r = {
        matrix: `${c.size.width}×${c.size.height} ${c.scheme}`, step: "启动", lines: [], timings: [], languageTimings: [], flakes: [], reloadCancellations: [],
        mockPort: MOCK_PORT + i, base: `http://${HOST}:${APP_PORT + i}`, ok: false, error: null, ms: 0,
      };
      runs.push(r);
      const t = Date.now();
      return runCtx.run(r, () => runMatrix(browser, c.size, c.scheme))
        .then(() => { r.ok = true; }, (err) => { r.error = err; })
        .finally(() => {
          r.ms = Date.now() - t;
          // Its lines, together, as soon as it ends.
          console.log(r.lines.join("\n"));
          console.log(r.ok ? `  ✓ ${r.matrix} ${seconds(r.ms)}` : `  ✖ ${r.matrix} 失败于「${r.step}」`);
        });
    };
    if (SERIAL) {
      for (let i = 0; i < combos.length; i++) await go(combos[i], i);
    } else {
      await Promise.all(combos.map(go));
    }
  } finally {
    await browser.close().catch(() => undefined);
    for (const s of servers) s.close();
    stopAll();
  }

  const failed = runs.filter((r) => !r.ok);
  if (LANGUAGE_GATE) {
    const complete = runs.length === 4 && runs.every(r => r.ok && r.flakes.length === 0 && LANGUAGE_STEPS.every(label => r.timings.some(t => t.label === label)));
    const report = { version:1, platform:process.platform, browser:BROWSER, retry:false,
      source_sha:execFileSync("git",["rev-parse","HEAD"],{cwd:WEB,encoding:"utf8"}).trim(),
      ok:complete && problems.length === 0, languages:["zh","zh-Hant","en","ja","ko","es","pt-BR"],
      expected_reload_cancellations:runs.reduce((n,r)=>n+r.reloadCancellations.length,0),
      matrices:runs.map(r=>({matrix:r.matrix,ok:r.ok,steps:r.timings.map(t=>t.label),reload_cancellations:r.reloadCancellations,phase_timings:r.languageTimings})) };
    const { writeFile } = await import("node:fs/promises");
    await writeFile(path.join(OUT,"language-gate.json"),JSON.stringify(report,null,2)+"\n");
    if(!complete) { process.exitCode=1; log("Language gate failed or did not cover every required matrix/step"); }
  }
  // The slowest steps, to know where the time goes.
  const slow = runs.flatMap((r) => r.timings.map((t) => ({ ...t, matrix: r.matrix }))).sort((a, b) => b.ms - a.ms).slice(0, 6);
  if (slow.length) {
    log("\n最慢的步骤：");
    for (const t of slow) log(`  ${seconds(t.ms).padStart(6)}  ${t.label}（${t.matrix}）`);
  }
  log(`\n${runs.length} 个窗口组合用了 ${seconds(Date.now() - t0)}。`);
  await reportFlakes(runs.flatMap((r) => r.flakes));
  // Each step's time (for the shard weights), and with --write-weights the
  // weights file itself: per step, its slowest time across the windows.
  {
    const { writeFile } = await import("node:fs/promises");
    const timings = runs.flatMap((r) => r.timings.map((t) => ({ matrix: r.matrix, label: t.label, ms: t.ms })));
    await writeFile(path.join(OUT, "timings.json"), JSON.stringify(timings, null, 2) + "\n").catch(() => undefined);
    if (process.argv.includes("--write-weights") && !failed.length) {
      const file = path.join(path.dirname(fileURLToPath(import.meta.url)), "ui-smoke-weights.json");
      const fresh = {};
      for (const t of timings) fresh[t.label] = Math.max(fresh[t.label] || 0, Math.round(t.ms / 100) / 10);
      const w = { ...WEIGHTS, ...fresh };
      const ordered = Object.fromEntries(STEP_LABELS.filter((l) => l in w).map((l) => [l, w[l]]));
      await writeFile(file, JSON.stringify(ordered, null, 2) + "\n");
      log(`写好了 ${path.relative(WEB, file)}（${Object.keys(ordered).length} 个步骤）`);
    }
  }
  if (failed.length) {
    for (const r of failed) console.error(`\n✖ 冒烟测试失败于「${r.matrix} · ${r.step}」：\n${r.error?.stack || r.error?.message || r.error}`);
    if (problems.length > 0) reportProblems();
    process.exitCode = 1;
    return;
  }
  if(LANGUAGE_GATE && process.exitCode === 1) return;
  log("全部页面截图完成。");
  reportProblems();
}

main().catch((err) => {
  console.error(`\n✖ 冒烟测试没能开始：\n${err.stack || err.message}`);
  if (problems.length > 0) reportProblems();
  stopAll();
  process.exitCode = 1;
});
