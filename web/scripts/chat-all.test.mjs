import assert from 'node:assert/strict';
import { build } from 'esbuild';
const built = await build({ entryPoints: [new URL('../src/app/chatAll.ts', import.meta.url).pathname], bundle: true, write: false, format: 'esm' });
const { readAll, eachOf, Stopped, BIG_PAGE } = await import('data:text/javascript;base64,' + Buffer.from(built.outputFiles[0].text).toString('base64'));

const T0 = Date.parse('2026-01-01T00:00:00Z');
const message = (i, ms = T0 + i * 1000) => ({ id: `msg_${String(i).padStart(5, '0')}`, created_at: new Date(ms).toISOString() });
// As the hub answers: newest first, older than before. One before v0.25.28
// answers 200 with 50 and says nothing is left.
const hub = (all, asked = []) => async (peer, before, limit) => {
  asked.push({ peer, before, limit });
  const old = limit >= 200, n = old ? 50 : limit;
  const rows = (all[peer] || []).filter((m) => before === undefined || Date.parse(m.created_at) < before)
    .sort((a, b) => Date.parse(b.created_at) - Date.parse(a.created_at) || (a.id < b.id ? 1 : -1));
  return { messages: rows.slice(0, n), more: !old && rows.length > n };
};
const wait = async () => {};
const ids = (ms) => ms.map((m) => m.id);

const long = Array.from({ length: 1234 }, (_, i) => message(i));
const counts = [], asked = [];
assert.deepEqual(ids(await readAll(hub({ me: long }, asked), ['me'], { onCount: (n) => counts.push(n) })), ids(long), 'all of a long chat, oldest first');
assert.equal(counts.at(-1), 1234);
assert.ok(BIG_PAGE < 200 && asked.every((a) => a.limit === BIG_PAGE) && asked.length === 7, 'big pages, none twice');

// Many in the same millisecond, over the edge of a page.
const same = Array.from({ length: 500 }, (_, i) => message(i, T0 + Math.floor(i / 60) * 1000));
assert.deepEqual(ids(await readAll(hub({ me: same }), ['me'])), ids(same), 'none lost at the edge of a page');
// A whole page of one millisecond still moves on.
const wall = [message(0), ...Array.from({ length: BIG_PAGE + 1 }, (_, i) => message(i + 1, T0 + 5000))];
assert.ok(ids(await readAll(hub({ me: wall }), ['me'])).includes('msg_00000'), 'gets past it');

// Several parties, each paged on its own, a shared message once.
const both = await readAll(hub({ me: long.slice(0, 300), bo: [...long.slice(290, 295), message(5000)] }), ['me', 'bo', 'me']);
assert.equal(both.length, 301);

// A page that fails is asked for again, smaller; one that never comes fails it all.
let bad = 2; const sizes = [];
const shaky = hub({ me: long });
assert.equal((await readAll(async (p, b, l) => { sizes.push(l); if (b && bad-- > 0) throw new Error('slow'); return shaky(p, b, l); }, ['me'], { wait })).length, 1234);
assert.deepEqual(sizes.slice(0, 5), [BIG_PAGE, BIG_PAGE, 50, 50, 50]);
await assert.rejects(readAll(async (p, b, l) => { if (b) throw new Error('gone'); return shaky(p, b, l); }, ['me'], { wait }), /gone/, 'no file with a stretch missing');

let read = 0;
await assert.rejects(readAll(shaky, ['me'], { onCount: (n) => { read = n; }, stopped: () => read > 0 }), (e) => e instanceof Stopped);
assert.equal(read, BIG_PAGE, 'called off after the page under way');

let running = 0, most = 0; const seen = [];
await eachOf([1, 2, 3, 4, 5, 6, 7], 3, async (n) => { most = Math.max(most, ++running); await new Promise((r) => setTimeout(r, 2)); running--; seen.push(n); });
assert.deepEqual([most, seen.sort()], [3, [1, 2, 3, 4, 5, 6, 7]]);
console.log('Whole conversations: every page, same-moment messages, several parties, retries and calling off pass');
