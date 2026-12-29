import assert from 'node:assert/strict';
import { build } from 'esbuild';
const built = await build({ entryPoints: [new URL('../src/app/chatPages.ts', import.meta.url).pathname], bundle: true, write: false, format: 'esm', alias: { '@': new URL('../src', import.meta.url).pathname } });
const { ChatPages } = await import('data:text/javascript;base64,' + Buffer.from(built.outputFiles[0].text).toString('base64'));

const MIN = 60_000, T0 = Date.parse('2026-01-01T00:00:00Z'), ME = 'me', AGENT = 'agent';
// One said by peer (or to it) every `every` minutes, n of them, up to `until`.
const talk = (peer, n, every, until = 0) => Array.from({ length: n }, (_, i) => {
  const at = new Date(T0 - (until + (n - 1 - i) * every) * MIN).toISOString();
  return { id: `${peer}-${String(i).padStart(4, '0')}`, from: i % 2 ? AGENT : peer, to: i % 2 ? peer : AGENT, created_at: at, updated_at: at };
});
const at = (m) => Date.parse(m.created_at);
class Hub {
  constructor(all) { this.all = all; this.asked = []; this.fail = () => false; }
  read = async (peer, before, limit = 50) => {
    this.asked.push({ peer, before, limit });
    if (this.fail(peer, before)) throw Object.assign(new Error('down'), { status: 502 });
    const rows = this.all[peer].filter((m) => before === undefined || at(m) < before).sort((a, b) => at(b) - at(a) || (a.id < b.id ? 1 : -1));
    return { messages: rows.slice(0, limit), more: rows.length > limit };
  };
}
// The chat as ConversationDetail keeps it.
class Chat {
  constructor(hub) { this.hub = hub; this.pages = new ChatPages(hub.read, ME, Object.keys(hub.all)); this.shown = new Map(); }
  put(ms) { for (const m of this.pages.settle(ms, (id) => this.shown.has(id))) this.shown.set(m.id, m); }
  async open() {
    const mine = await this.hub.read(ME);
    this.pages.newest(ME, mine); this.put(mine.messages);
    for (const p of this.pages.others) {
      const r = await this.hub.read(p).catch(() => null);
      if (r) { this.pages.newest(p, r); this.put(r.messages); } else this.pages.missed(p);
    }
    this.put(await this.pages.catchUp());
    return this;
  }
  async older(limit = 50) { const r = await this.pages.older(limit); this.put(r.messages); return r; }
  // Of every party, all there is since the oldest of mine that shows.
  whole(why) {
    const mine = [...this.shown.values()].filter((m) => !this.pages.isOther(m));
    const since = this.pages.more ? Math.min(...mine.map(at)) : -Infinity;
    for (const [p, ms] of Object.entries(this.hub.all)) {
      const missing = ms.filter((m) => at(m) > since && !this.shown.has(m.id));
      assert.equal(missing.length, 0, `${why}: ${missing.length} with ${p} missing, ${missing[0]?.id}`);
    }
  }
}
const everything = (hub) => Object.values(hub.all).flat().map((m) => m.id).sort();
const toTheEnd = async (chat, why, limit) => {
  let steps = 0;
  while (chat.pages.more) { assert.ok(++steps < 100, `${why}: never ends`); await chat.older(limit); chat.whole(`${why}, step ${steps}`); }
  assert.deepEqual([...chat.shown.keys()].sort(), everything(chat.hub), `${why}: all of it in the end`);
  return steps;
};

// Yours is slow, one of the others busy, one quiet long ago: what was lost
// when all three were paged from one place.
{
  const hub = new Hub({ [ME]: talk(ME, 230, 60), busy: talk('busy', 900, 7), quiet: talk('quiet', 60, 600, 100), none: [] });
  const chat = await new Chat(hub).open();
  chat.whole('opened');
  assert.ok(await toTheEnd(chat, 'busy and quiet') >= 4);
}
// The other way round: yours is the busy one.
await toTheEnd(await new Chat(new Hub({ [ME]: talk(ME, 700, 1), a: talk('a', 120, 30), b: talk('b', 51, 3000) })).open(), 'yours busy');
// Yours is short, or there is none: the others still go back to the start.
await toTheEnd(await new Chat(new Hub({ [ME]: talk(ME, 3, 10), a: talk('a', 400, 9), b: talk('b', 300, 2) })).open(), 'yours short');
await toTheEnd(await new Chat(new Hub({ [ME]: [], a: talk('a', 400, 9), b: talk('b', 300, 2) })).open(), 'none of yours');
// Alone (not a member's chat), and the bigger pages a search asks for.
assert.equal(await toTheEnd(await new Chat(new Hub({ [ME]: talk(ME, 120, 1) })).open(), 'alone'), 2);
await toTheEnd(await new Chat(new Hub({ [ME]: talk(ME, 900, 5), a: talk('a', 900, 4) })).open(), 'big pages', 199);
// Several in the same millisecond, over the edge of a page.
const lumps = (peer, n, size) => talk(peer, n, 1).map((m, i) => { const t = new Date(T0 - (n - Math.floor(i / size)) * MIN).toISOString(); return { ...m, created_at: t, updated_at: t }; });
await toTheEnd(await new Chat(new Hub({ [ME]: lumps(ME, 260, 30), a: lumps('a', 330, 45) })).open(), 'same moment');

// One that cannot be read holds nobody up, says so, and is not forgotten.
{
  const hub = new Hub({ [ME]: talk(ME, 200, 60), a: talk('a', 600, 15) });
  const chat = await new Chat(hub).open();
  hub.fail = (p) => p === 'a';
  const was = chat.shown.size, r = await chat.older();
  assert.ok(r.error && chat.shown.size > was && chat.pages.more, 'yours goes on, with the error');
  while ((await chat.older()) && [...chat.shown.keys()].filter((id) => id.startsWith('me')).length < 200);
  assert.ok(chat.pages.more, 'still something to read');
  hub.fail = () => false;
  await toTheEnd(chat, 'back again');
}
// Not there from the start, and yours failing: asked for again.
{
  const hub = new Hub({ [ME]: talk(ME, 80, 60), a: talk('a', 90, 15) });
  hub.fail = (p) => p === 'a';
  const chat = await new Chat(hub).open();
  assert.ok(chat.pages.more);
  hub.fail = (p) => p === ME;
  assert.ok((await chat.older()).error && chat.pages.more, 'a failed page is not the end');
  hub.fail = () => false;
  await toTheEnd(chat, 'first not there');
}
// One it may not read (any more) is not waited for.
{
  const hub = new Hub({ [ME]: talk(ME, 80, 60), a: talk('a', 90, 15) });
  const read = hub.read;
  hub.read = async (p, ...x) => { if (p === 'a') throw Object.assign(new Error('gone'), { status: 404 }); return read(p, ...x); };
  const chat = await new Chat(hub).open();
  for (let i = 0; i < 3; i++) assert.equal((await chat.older()).error, undefined);
  assert.equal(chat.pages.more, false);
}
// The newest page again: it joins what is there, or (much came since)
// starts over, and says so.
{
  const all = talk(ME, 400, 1), hub = new Hub({ [ME]: all.slice(0, 300) });
  const chat = await new Chat(hub).open();
  await chat.older();
  hub.all[ME] = all.slice(0, 330);
  chat.pages.changed(ME, { messages: all.slice(300, 330), more: false });
  assert.equal(chat.pages.newest(ME, await hub.read(ME)), true);
  hub.asked = []; await chat.older();
  assert.ok(hub.asked[0].before < at(all[202]), 'goes on from where it was');
  hub.all[ME] = all;
  assert.equal(chat.pages.newest(ME, await hub.read(ME)), false);
  hub.asked = []; await chat.older();
  assert.equal(hub.asked[0].before, at(all[350]) + 1, 'starts over from the page');
}
console.log('Chat pages: every party read as far back, none missing, failures asked for again');
