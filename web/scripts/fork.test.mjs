import assert from 'node:assert/strict';
import { build } from 'esbuild';

// Keep the real ownership/machine lookup helpers. Only localization is stubbed
// so this pure policy can run in Node without a browser catalog fetch.
const built = await build({entryPoints:[new URL('../src/app/fork-policy.ts',import.meta.url).pathname],bundle:true,write:false,format:'esm',platform:'node',plugins:[{name:'locale',setup(b){b.onResolve({filter:/^@\/lib\/i18n$/},()=>({path:'locale',namespace:'test'}));b.onLoad({filter:/.*/,namespace:'test'},()=>({contents:'export const L=(zh,en)=>en; export function E(s,...v){return s.reduce((a,x,i)=>a+x+(v[i]??""),"")}'}));}}]});
const {forkEntry}=await import(`data:text/javascript;base64,${Buffer.from(built.outputFiles[0].text).toString('base64')}`);
function row(cli, features){return {st:{agent:{binding:{harness:cli,session_id:'session',workdir:'/demo'},machine_id:'m1',runtime:{features}}},hub:{me:{member:{id:'owner'},can_manage:false},overview:{machines:[{id:'m1',name:'demo-mac',owner_id:'owner',online:true,can_spawn:true}]}}};}
assert.deepEqual(forkEntry(undefined),{show:false});
for(const cli of ['claude','codex']) assert.deepEqual(forkEntry(row(cli)),{show:true},`${cli} works with old runners`);
const acp=['kiro','cursor','gemini','opencode','qoder','qwen','kimi','goose','copilot','auggie','codebuddy','kilo','cline','grok','antigravity','atomcode'];
for(const cli of [...acp,'pi']) {
 assert.deepEqual(forkEntry(row(cli,['fork'])),{show:true},cli);
 assert.match(forkEntry(row(cli)).why,/Update myco/,cli);
 assert.match(forkEntry(row(cli,['fork_pending'])).why,/Run this session once/,cli);
 assert.match(forkEntry(row(cli,['fork_unsupported'])).why,/cannot copy sessions/,cli);
}
for(const cli of ['claude-cloud','codex-cloud','inbox']){const e=forkEntry(row(cli));assert.equal(e.show,true);assert.match(e.why,/Cloud and inbox-only/);}
for(const cli of ['exec','shell','machine']){const e=forkEntry(row(cli));assert.equal(e.show,true);assert.match(e.why,/no conversation/);}
for(const cli of ['acp','template','unknown',''])assert.match(forkEntry(row(cli,['fork'])).why,/no launch configuration/);
for(const cli of ['claude','codex',...acp,'pi']){
 let r=row(cli,['fork']);r.hub.overview.machines[0].online=false;assert.match(forkEntry(r).why,/away/,cli);
 r=row(cli,['fork']);r.hub.overview.machines[0].owner_id='other';assert.match(forkEntry(r).why,/owner/,cli);
 r.hub.me.can_manage=true;assert.deepEqual(forkEntry(r),{show:true});
 r=row(cli,['fork']);r.hub.overview.machines[0].can_spawn=false;assert.match(forkEntry(r).why,/cannot start sessions/);
 r=row(cli,['fork']);r.hub.overview.machines=[];assert.match(forkEntry(r).why,/not known/);
 r=row(cli,['fork']);r.st.agent.binding.workdir='';assert.match(forkEntry(r).why,/folder is missing/);
 for(const sid of ['', 'new:pending']){r=row(cli,['fork']);r.st.agent.binding.session_id=sid;assert.match(forkEntry(r).why,/first message/);}
}
console.log('fork policy: all built-in harnesses, capabilities, legacy runners, ownership, offline computers and pending sessions passed');
