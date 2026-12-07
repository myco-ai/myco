import { mock } from 'node:test';
import assert from 'node:assert/strict';
import { build } from 'esbuild';
const built = await build({ entryPoints: [new URL('../src/app/refresh-lane.ts', import.meta.url).pathname], bundle: true, write: false, format: 'esm' });
const { refreshLane } = await import('data:text/javascript;base64,' + Buffer.from(built.outputFiles[0].text).toString('base64'));
for (const name of ['local', 'projects']) {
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

for (const name of ['overview', 'hubs']) {
  const lane = refreshLane(undefined, true);
  let release, saved = false, calls = 0;
  const load = async () => {
    calls++;
    if (calls === 1) return new Promise(resolve => release = () => resolve('before save'));
    return saved ? 'after save' : 'before save';
  };
  const first = lane(load);
  await Promise.resolve();
  saved = true;
  const afterSave = lane(load);
  const repeated = lane(load);
  release();
  assert.deepEqual(await Promise.all([first, afterSave, repeated]), ['before save', 'after save', 'after save']);
  assert.equal(calls, 2, name + ' coalesces busy refreshes into exactly one catch-up read');
}
mock.timers.enable({ apis: ['setTimeout'] });
try {
  const local = refreshLane();
  let signal;
  const slowLocal = local(s => { signal = s; return new Promise(resolve => setTimeout(() => resolve('local discovered'), 20_000)); });
  await Promise.resolve();
  mock.timers.tick(15_001);
  assert.equal(signal.aborted, false, 'local discovery is not cancelled at 15 seconds');
  mock.timers.tick(4_999);
  assert.equal(await slowLocal, 'local discovered', '20-second local discovery can update its value');
} finally { mock.timers.reset(); }
console.log('Save catch-up reads and slow local discovery pass');

const recovering = refreshLane(undefined, true);
let rejectFirst;
const failed = recovering(() => new Promise((_, reject) => rejectFirst = reject));
const initialFailure = assert.rejects(failed);
await Promise.resolve();
const retry = recovering(async () => 'saved despite initial error');
rejectFirst(new Error('initial read failed'));
await initialFailure;
assert.equal(await retry, 'saved despite initial error');

const changingWorkspace = refreshLane(undefined, true);
const removed = changingWorkspace(() => new Promise(() => {}), 'old');
const removedAgain = changingWorkspace(async () => 'removed workspace', 'old');
const discarded = Promise.allSettled([removed, removedAgain]);
assert.equal(await changingWorkspace(async () => 'current workspace', 'new'), 'current workspace');
assert.ok((await discarded).every(result => result.status === 'rejected'), 'queued reads cannot revive a removed workspace');
