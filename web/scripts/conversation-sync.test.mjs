import assert from 'node:assert/strict';
import { build } from 'esbuild';
const built = await build({ entryPoints: [new URL('../src/app/conversation-sync.ts', import.meta.url).pathname], bundle: true, write: false, format: 'esm' });
const { readConversationChanges, mergeConversationMessages, ConversationSyncUpgrade, reconcileMissingTasks } = await import('data:text/javascript;base64,' + Buffer.from(built.outputFiles[0].text).toString('base64'));
const message = (id, n = 0, updated = 0) => ({ id, created_at: new Date(10000 + n).toISOString(), updated_at: new Date(20000 + updated).toISOString(), status: 'done', body: id });
const ctl = new AbortController();
const rows = Array.from({ length: 650 }, (_, i) => message(String(i).padStart(4, '0')));
let requests = [], batches = 0;
const got = await readConversationChanges(async cursor => {
  requests.push(cursor);
  return cursor ? { messages: [...rows.slice(500).reverse(), rows[0]], since: 1, more: false, cursor_version: 1 }
    : { messages: rows.slice(0, 500).reverse(), since: 1, more: true, next_cursor: 'same-ms:id499', cursor_version: 1 };
}, ctl.signal, () => batches++);
assert.deepEqual(requests, [undefined, 'same-ms:id499']);
assert.equal(got.messages.length, 650, 'same-time rows beyond the first page are not lost or duplicated');
assert.deepEqual(got.messages.map(m => m.id), rows.map(m => m.id), 'all pages are sorted by creation time and id');
assert.equal(batches, 1);
const fresh = {...message('a', 1, 30), status:'done'};
assert.equal(mergeConversationMessages([fresh], [message('a', 1, 1)])[0], fresh, 'late old snapshot cannot undo an acknowledged status');
const active = {...message('active'), active_at:new Date(50000).toISOString()};
assert.equal(mergeConversationMessages([active], [{...active,active_at:new Date(30000).toISOString()}])[0], active);
let committed = [message('old')];
await assert.rejects(async () => {
  const page = await readConversationChanges(async cursor => {
    if (cursor) throw new Error('connection dropped');
    return {messages:rows.slice(0, 500),since:1,more:true,next_cursor:'next',cursor_version:1};
  }, ctl.signal, () => {});
  committed = page.messages;
});
assert.equal(committed[0].id, 'old', 'a partial batch never commits a newer checkpoint');
await assert.rejects(readConversationChanges(async () => ({ messages:[],since:1,more:true }), ctl.signal, () => {}), ConversationSyncUpgrade);
await assert.rejects(readConversationChanges(async () => ({ messages:[],since:1,more:true,next_cursor:'same',cursor_version:1 }), ctl.signal, () => {}), /did not advance/);
await assert.rejects(readConversationChanges(async () => ({ messages:[],since:1,more:true,next_cursor:'unsupported' }), ctl.signal, () => {}), ConversationSyncUpgrade, 'a cursor parameter alone is not positive support');
await assert.rejects(readConversationChanges(async cursor => cursor
  ? {messages:rows.slice(500),since:2,more:false,cursor_version:1}
  : {messages:rows.slice(0,500),since:1,more:true,next_cursor:'next',cursor_version:1},ctl.signal,()=>{}),ConversationSyncUpgrade,'a continuation cannot change its original checkpoint');
await assert.rejects(readConversationChanges(async cursor => cursor
  ? {messages:rows.slice(500),since:1,more:false}
  : {messages:rows.slice(0,500),since:1,more:true,next_cursor:'next',cursor_version:1},ctl.signal,()=>{}),ConversationSyncUpgrade,'a continuation must still confirm protocol support');
const abort = new AbortController();
await assert.rejects(readConversationChanges(async () => {abort.abort();return {messages:rows,more:false};}, abort.signal, () => {}), /abort/i);
assert.equal((await readConversationChanges(async () => ({messages:rows.slice(0,50),more:true}),ctl.signal,()=>{})).messages.length,50,'legacy more is history, not a change cursor');
const queued={...message('moved'),type:'task',status:'queued',from:'owner',to:'A',thread_id:'thread'};
const working={...queued,id:'working'};
const history={...queued,id:'history',type:'note',status:'done'};
const recent=message('recent',99);
const belongs=m=>(m.from==='owner'&&m.to==='A')||(m.from==='A'&&m.to==='owner');
let threadReads=0;
const checked=await reconcileMissingTasks([queued,working,history],[recent],belongs,async id=>{
  threadReads++;assert.equal(id,'thread');
  return [{...queued,to:'B'},{...working,status:'done'}];
},ctl.signal);
assert.equal(threadReads,1,'missing tasks in one thread share its confirmation read');
assert.deepEqual([...checked.removed],['moved'],'a reassigned task leaves its original exchange even outside the recent page');
assert.equal(checked.messages[0].status,'done','a terminal update remains in history');
assert(!checked.removed.has(history.id),'a clipped recent page never erases ordinary older history');
await reconcileMissingTasks([{...queued,status:'acked'},history],[],belongs,async()=>{throw Error('only queued tasks can be reassigned');},ctl.signal);
assert.deepEqual([...((await reconcileMissingTasks([queued],[queued],belongs,async()=>{throw Error('must not fetch a present task');},ctl.signal)).removed)],[]);
assert.deepEqual([...((await reconcileMissingTasks([queued],[],belongs,async()=>null,ctl.signal)).removed)],['moved'],'a no-longer-readable original task is removed');
await assert.rejects(reconcileMissingTasks([queued],[],belongs,async()=>{throw Error('offline');},ctl.signal),/offline/,'failed confirmation cannot commit a removal or checkpoint');
const cancelled=new AbortController();
await assert.rejects(reconcileMissingTasks([queued],[],belongs,async()=>{cancelled.abort();return[];},cancelled.signal),/abort/i);
console.log('Conversation catch-up: same-time pagination, order, deduplication, stale copies, failure checkpoint and cancellation pass');
