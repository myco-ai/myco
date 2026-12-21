import assert from 'node:assert/strict';
import { build } from 'esbuild';
import path from 'node:path';
const cwd = path.dirname(new URL('../src/app/drafts.ts', import.meta.url).pathname);
const { outputFiles } = await build({ stdin: { contents:`export * from './drafts'; export {initializePreferences,flushPreferences} from '../lib/localPreferences';`, resolveDir:cwd }, bundle:true, write:false, format:'esm', alias:{'@':path.resolve(cwd,'..')} });
const storage = new Map();
globalThis.localStorage = {getItem:k=>storage.get(k)??null,setItem:(k,v)=>storage.set(k,v),removeItem:k=>storage.delete(k), get length(){return storage.size},key:i=>[...storage.keys()][i]};
let disk={}, fail=false, release;
globalThis.fetch = async (url, opts={}) => {
  if (opts.method==='PATCH') {
    if(fail) return new Response('{}',{status:503});
    if(release) await new Promise(r=>release=r);
    Object.assign(disk, JSON.parse(opts.body).values);
  }
  return Response.json({version:1,values:{...disk}});
};
let n=0;
async function client() {
  globalThis.window = new EventTarget();
  const c=await import('data:text/javascript;base64,'+Buffer.from(outputFiles[0].text+`\n//instance ${n++}`).toString('base64'));
  await c.initializePreferences(); return c;
}
let c=await client();
const a=c.chatDraftKey('hub1','agent'),b=c.chatDraftKey('hub1','other'),other=c.chatDraftKey('hub2','agent');
fail=true;
c.keepDraft(a,'  line one\n第二行 😀  ');
assert.ok(storage.get('myco-drafts-pending')?.includes('第二行'),'recovery copy is synchronous, not a 300ms timer');
c=await client();
assert.equal(c.draftOf(a),'  line one\n第二行 😀  ','an immediate reload retains the exact text despite stale backend preferences');
assert.equal(c.draftOf(b),'');assert.equal(c.draftOf(other),'','different workspace is isolated');
c.keepDraft(b,'other conversation');c.keepDraft(a,'');
c=await client();
assert.equal(c.draftOf(a),'','cleared draft is a durable tombstone, not old remote text');
assert.equal(c.draftOf(b),'other conversation');
fail=false;await c.flushPreferences();
await new Promise(r=>setTimeout(r,350));
assert.equal(storage.has('myco-drafts-pending'),false,'journal is cleared only after a committed preference write');
c=await client();assert.equal(c.draftOf(a),'');assert.equal(c.draftOf(b),'other conversation');
c.keepDraft(a,'new typing'); c.keepDraft(b,'other conversation');
assert.equal(c.restoreDraft(a,'  original\nmessage  '),'  original\nmessage  \nnew typing');
assert.equal(c.draftOf(b),'other conversation','a failed old send never restores text into the newly selected conversation');
console.log('Drafts: immediate reload, exact text, stale local backend, per-conversation/workspace isolation and durable clear pass');
