import assert from 'node:assert/strict';
import { build } from 'esbuild';
const built = await build({ entryPoints: [new URL('../src/app/refresh-lane.ts', import.meta.url).pathname], bundle: true, write: false, format: 'esm' });
const { refreshLane } = await import('data:text/javascript;base64,' + Buffer.from(built.outputFiles[0].text).toString('base64'));
for (const name of ['local', 'pending-link', 'projects']) {
  const slow = refreshLane(30), overview = refreshLane(30);
  let release, calls = 0, signal;
  const load = (s) => { calls++; signal = s; return new Promise(r => release = r); };
  const a = slow(load), b = slow(load);
  const failures = Promise.allSettled([a, b]);
  assert.equal(await overview(async () => 'working'), 'working', name + ' cannot block ack');
  assert.equal(await overview(async () => 'idle'), 'idle', name + ' cannot block completion');
  assert.equal(calls, 1, name + ' coalesces reads');
  assert.ok((await failures).every(x => x.status === 'rejected'));
  assert.ok(signal.aborted, name + ' aborts timed-out read');
  assert.equal(await slow(async () => 'fresh'), 'fresh', name + ' recovers after timeout');
  release('old');
  assert.equal(await slow(async () => 'newer'), 'newer', name + ' late result does not poison next read');
}
console.log('Independent refresh lanes: ack, completion, coalescing, timeout and recovery pass');

const scoped = refreshLane();
let oldSignal;
const old = scoped(async signal => { oldSignal = signal; return new Promise(() => {}); }, 0);
const rejected = assert.rejects(old);
await Promise.resolve();
assert.equal(await scoped(async () => 'new workspace', 1), 'new workspace');
await rejected;
assert.ok(oldSignal.aborted, 'workspace removal cancels the previous scope');
