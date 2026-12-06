import assert from 'node:assert/strict';
import { build } from 'esbuild';
const built=await build({entryPoints:[new URL('../src/lib/conversation-timing.ts',import.meta.url).pathname],bundle:true,write:false,format:'esm',platform:'node'});
const marks=[];let now=0;const saved=new Map();
globalThis.performance={now:()=>now,mark:(name,{detail})=>marks.push({name,detail}),clearMarks:(name)=>{for(let i=marks.length-1;i>=0;i--)if(marks[i].name===name)marks.splice(i,1)}};
globalThis.localStorage={setItem:(key,value)=>saved.set(key,value)};globalThis.window={setTimeout:fn=>fn()};
const {beginConversationSwitch,conversationStage,conversationRequest}=await import(`data:text/javascript;base64,${Buffer.from(built.outputFiles[0].text).toString('base64')}`);
const first=beginConversationSwitch('private-workspace','private-agent','loose');now=20;conversationStage('private-workspace','private-agent','view_ready',undefined,first);now=40;conversationStage('private-workspace','private-agent','history_received',{cache:false,messages:50});conversationStage('private-workspace','private-agent','paint_opportunity');
let records=JSON.parse(saved.get('myco.conversation-timings'));assert.equal(records[0].view_ready,20);assert.equal(records[0].history_received,40);assert.equal(records[0].messages,50);
const second=beginConversationSwitch('private-workspace','private-agent','loose');now=60;conversationStage('private-workspace','private-agent','peer_ready',undefined,first);assert.ok(!marks.some(x=>x.detail.n===second&&x.detail.stage==='peer_ready'));
conversationRequest('app/hubs/private-workspace/exchanges?a=secret-name&b=secret-peer','request-id',0,10,30,40,200);
const req=marks.at(-1).detail;assert.deepEqual(req,{kind:'exchanges',request_id:'request-id',status:200,fetch_ms:10,body_ms:20,parse_ms:10,total_ms:40});
for(let i=0;i<100;i++){beginConversationSwitch('h','a'+i,'project');conversationStage('h','a'+i,'paint_opportunity')}
assert.equal(JSON.parse(saved.get('myco.conversation-timings')).length,32);assert.ok(marks.length<=256);
assert.ok(!JSON.stringify([...marks,...saved.values()]).includes('private-agent'));assert.ok(!JSON.stringify(marks).includes('secret-name'));
console.log('conversation timing: phases, stale replies, request split, bounded storage and privacy passed');
