import assert from 'node:assert/strict';
import {build} from 'esbuild';
const built=await build({entryPoints:[new URL('../src/lib/project-skills.ts',import.meta.url).pathname],bundle:true,write:false,format:'esm'});
const {skillDelivery,isProjectSkillConversation}=await import(`data:text/javascript;base64,${Buffer.from(built.outputFiles[0].text).toString('base64')}`);
const a={name:'agent',owner_id:'owner',machine_id:'machine',runtime:{features:['project_skills_v1']}};
const machines=[{id:'machine',owner_id:'owner'}];
const sk={state:'published',sha256:'digest'};
const grant={machine:'machine',owner:'owner',sha256:'digest',nonce:'first'};
const receipt={agent:'agent',machine:'machine',sha256:'digest',nonce:'first'};
const data={skills:[sk],grants:[grant],receipts:[receipt]};
assert.equal(skillDelivery(a,data,machines).state,'provided');
assert.equal(skillDelivery({...a,runtime:{}},data,machines).state,'upgrade');
assert.equal(skillDelivery(a,{...data,grants:[]},machines).state,'approval');
assert.equal(skillDelivery(a,{...data,receipts:[]},machines).state,'waiting');
assert.equal(skillDelivery(a,{...data,skills:[{...sk,sha256:'new-digest'}]},machines).state,'approval');
assert.equal(skillDelivery(a,{...data,grants:[{...grant,nonce:'new-consent'}]},machines).state,'waiting');
assert.equal(skillDelivery(a,data,[{...machines[0],owner_unconfirmed:true}]).state,'approval');
assert.equal(skillDelivery({...a,owner_id:'another-project-member'},data,machines).state,'provided','computer approval applies to every project conversation');
assert.equal(skillDelivery(a,data,[{...machines[0],owner_id:'new-owner'}]).state,'approval','computer ownership transfer invalidates consent');
assert.equal(skillDelivery({...a,name:'new-member'},data,machines).state,'waiting');
assert.equal(skillDelivery(a,{...data,skills:[{...sk,state:'disabled'}]},machines).state,'none');

assert.equal(isProjectSkillConversation(a),true);
assert.equal(isProjectSkillConversation(undefined),true,"do not discard privacy-filtered conversations");
for (const kind of ["shell","machine","human"]) assert.equal(isProjectSkillConversation({...a,kind}),false);
assert.equal(isProjectSkillConversation({...a,kind:"agent",binding:{harness:"exec"}}),false);

console.log('project skills: digest, receipt, owner, grant nonce, new member, old runner and terminal, and disabled version checks passed');
