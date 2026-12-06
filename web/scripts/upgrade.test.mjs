import assert from 'node:assert/strict';
import { build } from 'esbuild';
import { fileURLToPath } from 'node:url';

const built = await build({ entryPoints: [fileURLToPath(new URL('../src/app/hubVersion.ts', import.meta.url))], bundle: true, write: false, format: 'esm', platform: 'node' });
const { waitForHubVersion } = await import(`data:text/javascript;base64,${Buffer.from(built.outputFiles[0].text).toString('base64')}`);

for (const read of [async () => 'v0.24.4', async () => undefined, async () => { throw new Error('restarting'); }]) {
  let reads = 0;
  const waits = [];
  assert.equal(await waitForHubVersion('v0.24.8', async () => { reads++; return read(); }, async ms => { waits.push(ms); }), false);
  assert.equal(reads, 100, 'an old, unknown or unreachable hub never confirms an upgrade');
  assert.equal(waits.reduce((a, b) => a + b, 0), 300_000);
  assert.ok(waits.every(ms => ms === 3000));
}
let reads = 0;
const versions = ['v0.24.4', undefined, new Error('restarting'), 'v0.24.8'];
assert.equal(await waitForHubVersion('v0.24.8', async () => { const v = versions[reads++]; if (v instanceof Error) throw v; return v; }, async () => {}), true);
assert.equal(reads, 4, 'success requires observing the target after restart');
assert.equal(await waitForHubVersion('v0.24.8', async () => 'v0.24.9', async () => {}), true, 'a newer reported version also confirms the upgrade');
assert.equal(await waitForHubVersion('', async () => { throw new Error('must not read without a target'); }, async () => { throw new Error('must not wait without a target'); }), false);
const cancelled = new AbortController(); cancelled.abort();
assert.equal(await waitForHubVersion('v0.24.8', async () => { throw new Error('must not read after leaving'); }, async () => { throw new Error('must not wait after leaving'); }, cancelled.signal), false);
const leaving = new AbortController();
assert.equal(await waitForHubVersion('v0.24.8', async () => { throw new Error('must not read after leaving during restart'); }, async () => leaving.abort(), leaving.signal), false);
console.log('Hub upgrade confirmation: old/unknown/offline timeout, bounded wait, delayed target and newer version passed');
