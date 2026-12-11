import { useCallback, useEffect, useRef, useState } from "react";
import { ArrowLeft, Plus } from "lucide-react";
import type { Machine, Member, Project, ProjectMember, ProjectSkill, ProjectSkillContent, ProjectSkillList } from "@/api";
import { appApi, errorMessage, type HubOverview } from "@/appapi";
import { ConfirmDialog, ErrorText, Modal } from "@/app/dialogs";
import { CopyButton } from "@/app/copy";
import { L, E } from "@/lib/i18n";
import { skillDelivery, isProjectSkillConversation, projectSkillComputers, canChangeProjectSkillApproval } from "@/lib/project-skills";
import { timeAgo } from "@/lib/utils";

export const skillDeliveryLabel = (state: ReturnType<typeof skillDelivery>["state"]) => ({
 computer: L("需要连接电脑才能同步", "Connect a computer to receive skills"),
 none: L("暂无已发布技能", "No published skills"), upgrade: L("需要升级这台电脑", "Computer upgrade needed"),
 approval: L("等待电脑主人允许", "Awaiting computer owner"), waiting: L("下次任务时提供", "Provided on the next task"), provided: L("已提供", "Provided"),
})[state];
const stateLabel = (state: ProjectSkill["state"]) => ({draft:L("草稿","Draft"),pending:L("待审","In review"),published:L("已发布","Published"),disabled:L("停用","Disabled"),deleted:L("已删除","Deleted")})[state];

export function ProjectSkills({ hubId, project, hub, onBack, onChange }: {hubId:string; project:Project; hub?:HubOverview; onBack:()=>void; onChange?:(d:ProjectSkillList)=>void}) {
 const [data,setData]=useState<ProjectSkillList|null>(null);
 const [error,setError]=useState<unknown>(null);
 const [detail,setDetail]=useState<ProjectSkill|null>(null);
 const [editing,setEditing]=useState<ProjectSkillContent|false>(false);
 const [busy,setBusy]=useState(false);
 const [confirm,setConfirm]=useState<{title:string; description:string; label:string; run:()=>Promise<unknown>}|null>(null);
 const [maintainers,setMaintainers]=useState<string[]|null>(null);
 const [members,setMembers]=useState<Member[]>([]);
 const [pendingCleanup,setPendingCleanup]=useState<Record<string,{scope:string;digest:string;machine:Machine}>>({});
 const selected=useRef("");
 const alive=useRef(true);
 useEffect(()=>{alive.current=true;return()=>{alive.current=false}},[]);
 const projectKey=useRef(`${hubId}/${project.name}`);projectKey.current=`${hubId}/${project.name}`;
 const refresh=useCallback(async()=>{
  const key=`${hubId}/${project.name}`;
  const d=await appApi.projectSkills(hubId,project.name);
  if(!alive.current||projectKey.current!==key)return;
  setData(d);onChange?.(d);
 },[hubId,project.name,onChange]);
 useEffect(()=>{let off=false;refresh().catch(e=>{if(!off)setError(e)});return()=>{off=true;selected.current=""}},[refresh]);
 useEffect(()=>{const t=setInterval(()=>{void refresh().catch(()=>{})},8000);return()=>clearInterval(t)},[refresh]);
 const machines=hub?.overview?.machines||[];
 const memberAgent=(m:ProjectMember)=>hub?.overview?.agents?.find(x=>x.agent.name===m.name)?.agent||m.agent;
 useEffect(()=>{let off=false;appApi.members(hubId).then(x=>{if(!off)setMembers(x.members)}).catch(()=>{});return()=>{off=true}},[hubId]);
 const actorName=(actor:string)=>actor.startsWith("agent:")?project.members.find(m=>m.name===actor.slice(6))?.agent?.display_name||actor.slice(6):members.find(m=>`member:${m.id}`===actor)?.name||(hub?.me?.member&&actor===`member:${hub.me.member.id}`?hub.me.member.name:L("成员","Member"));
 const actionName=(action:string)=>{
  if(action.startsWith("computer.")){const [kind,id,sha]=action.split(":");return `${kind==="computer.approve"?L("允许这个版本","Allow this version"):L("撤销允许","Revoke approval")} · ${machines.find(m=>m.id===id)?.name||id} · ${sha?.slice(0,12)||""}`}
  return ({draft:L("草稿","Draft"),submit:L("提交审核","Submit for review"),publish:L("已发布","Published"),disable:L("停用","Disabled"),superseded:L("停用","Disabled"),delete:L("已删除","Deleted"),maintainers:L("发布权限","Publishing permissions")} as Record<string,string>)[action]||action;
 };
 const recipients=project.members.filter(m=>isProjectSkillConversation(memberAgent(m)));
 const me=hub?.me?.member?.id;
 const open=async(id:string)=>{
  selected.current=id;setError(null);
  try{const d=await appApi.projectSkill(hubId,project.name,id);if(alive.current&&selected.current===id)setDetail(d)}catch(e){setError(e)}
 };
 const consent=async(machine:Machine,skill:ProjectSkill,allow:boolean)=>{
  const scope=projectKey.current;
  const result=await appApi.consentProjectSkill(hubId,project.name,machine.id,skill.sha256,allow);
  if(alive.current&&projectKey.current===scope)setPendingCleanup(old=>{
   const next={...old};const key=`${scope}/${skill.sha256}/${machine.id}`;
   if(!allow&&result.local_cleanup_pending)next[key]={scope,digest:skill.sha256,machine};else delete next[key];
   return next;
  });
 };
 const cleanupMachines=Object.values(pendingCleanup).filter(p=>p.scope===projectKey.current&&p.digest===detail?.sha256).map(p=>p.machine);
 const act=(s:ProjectSkill,action:string,label:string)=>setConfirm({title:label,description:L("本次操作只针对已查看的这个版本和摘要。发布新版本后，每台电脑需要重新允许。","This applies to the version and digest you reviewed. Each computer must approve a new version again."),label,run:()=>appApi.actProjectSkill(hubId,project.name,s.id,s.sha256,action)});
 const runConfirmed=async()=>{
  if(!confirm)return;setBusy(true);setError(null);
  try{await confirm.run();setConfirm(null);await refresh();if(selected.current)await open(selected.current)}catch(e){setError(e)}finally{setBusy(false)}
 };
 return <section className="project-skills" data-testid="project-skills">
  <header className="sp-head"><button type="button" className="app-btn app-btn-plain" aria-label={L("返回","Back")} onClick={onBack}><ArrowLeft/></button><div className="sp-head-titles"><h2>{project.title||project.name}</h2></div>
   <div className="project-skill-tabs"><button className="app-btn app-btn-quiet" onClick={onBack}>{L("对话","Conversation")}</button><button className="app-btn" aria-current="page">{L("技能","Skills")}</button></div>
  </header>
  <div className="project-skills-scroll">
   <div className="project-skill-intro"><p>{L("把大家都要遵循的方法放在这里。人审核发布后，还需要电脑主人允许，才会在下一次项目任务里提供。","Share methods everyone should follow. A person reviews and publishes them, then each computer owner approves them for the next project task.")}</p>
    <button type="button" className="app-btn" onClick={()=>{setError(null);setEditing({name:"",summary:"",source:"",files:{"SKILL.md":""}})}} disabled={project.archived}><Plus/>{L("添加技能","Add skill")}</button>
   </div>
   {!!error&&!confirm&&<ErrorText error={error}/>}
   {!data?<p className="app-muted">{L("正在读取…","Loading…")}</p>:<>
    {!data.skills.filter(s=>s.state!=="deleted").length&&<p className="app-muted">{L("还没有项目技能。先添加一份说明，再请人审核。","No project skills yet. Add instructions and ask a person to review them.")}</p>}
    <div className="project-skill-list">{data.skills.filter(s=>s.state!=="deleted").slice().reverse().map(s=>{
     const delivered=recipients.filter(m=>{const a=memberAgent(m);const state=skillDelivery(a,{...data,skills:[s]},machines);return state.state==="provided"}).length;
     return <button type="button" key={s.id} className="project-skill-row" onClick={()=>void open(s.id)} data-testid={`project-skill-${s.content.name}`}>
      <span><strong>{s.content.name}</strong><span className="app-muted"> v{s.version} · {stateLabel(s.state)}</span><p>{s.content.summary}</p><small className="app-muted">{s.content.source}</small></span>
      <span className="app-muted">{s.state==="published"?L(E`${delivered} 个会话已提供`,E`Provided to ${delivered} conversations`):""}</span>
     </button>
    })}</div>
    <h3>{L("会话同步状态","Conversation delivery")}</h3><p className="app-muted">{L("已提供表示说明目录已随一次成功任务交给会话，不代表它已经阅读或执行。新加入的会话也会在下一次项目任务时同步。","Provided means the catalog accompanied a successful task, not that it was read or followed. New conversations receive it on their next project task too.")}</p>
    <table className="project-skill-table"><tbody>{recipients.map(m=>{const status=skillDelivery(memberAgent(m),data,machines);const last=data.receipts?.filter(r=>r.agent===m.name).slice().sort((a,b)=>b.at.localeCompare(a.at))[0];return <tr key={m.name} data-testid={`project-skill-delivery-${m.name}`}><th>{m.agent?.display_name||m.name}</th><td>{skillDeliveryLabel(status.state)}{status.total>0&&` · ${status.provided}/${status.total}`}</td><td className="app-muted">{last?`${last.cli_version} · ${timeAgo(last.at,Date.now())}`:"—"}</td></tr>})}</tbody></table>
    <div className="project-skill-policy"><h3>{L("发布权限","Publishing permissions")}</h3><p>{L("只有项目主人和指定的人类维护者能发布、停用或删除。协调会话可以提草稿，不能批准自己的技能。","Only the project owner and designated human maintainers can publish, disable or delete. Coordinators can propose drafts, but cannot approve their own skills.")}</p>
    {data.can_maintain&&<button className="app-btn" onClick={()=>{setMaintainers(data.maintainers||[]);void appApi.members(hubId).then(x=>setMembers(x.members)).catch(setError)}}>{L("选择维护者","Choose maintainers")}</button>}
    <details><summary>{L("权限与电脑审批记录","Permission and computer approvals")}</summary>{data.policy_events?.map((e,i)=><p key={i} className="project-skill-audit">{actionName(e.action)} · {actorName(e.actor)} · {new Date(e.at).toLocaleString()}</p>)}</details></div>
   </>}
  </div>
  <Modal open={!!detail} onOpenChange={v=>{if(!v){selected.current="";setDetail(null)}}} title={detail?`${detail.content.name} · v${detail.version}`:L("技能","Skills")} wide>
   {detail&&<div className="project-skill-detail">
    <p>{detail.content.summary} · {stateLabel(detail.state)}</p><p className="app-muted">{detail.content.source}</p>
    <div className="project-skill-digest"><code>{detail.sha256}</code><CopyButton value={detail.sha256}/></div>
    {Object.entries(detail.content.files||{}).map(([path,body])=><details key={path} open={path==="SKILL.md"}><summary>{path}</summary><pre>{body}</pre></details>)}
    <div className="project-skill-actions">
     {detail.state==="draft"&&<button className="app-btn" onClick={()=>act(detail,"submit",L("提交审核","Submit for review"))}>{L("提交审核","Submit for review")}</button>}
     {data?.can_publish&&detail.state==="pending"&&<button className="app-btn" onClick={()=>act(detail,"publish",L("发布这个版本","Publish this version"))}>{L("发布这个版本","Publish this version")}</button>}
     <button className="app-btn" disabled={project.archived} onClick={()=>{setEditing({...detail.content,files:{...detail.content.files}});setDetail(null)}}>{L("起草新版本","Draft a new version")}</button>
     {data?.can_publish&&detail.state!=="disabled"&&detail.state!=="deleted"&&<button className="app-btn app-btn-quiet" onClick={()=>act(detail,"disable",L("停用","Disable"))}>{L("停用","Disable")}</button>}
     {data?.can_publish&&detail.state!=="deleted"&&<button className="app-btn app-btn-quiet" onClick={()=>act(detail,"delete",L("删除","Delete"))}>{L("删除","Delete")}</button>}
    </div>
    {detail.state==="published"&&<><h4>{L("允许在电脑上使用","Allow on a computer")}</h4><p className="app-muted">{L("允许的是这份摘要。内容更新后要重新允许；不会增加会话的工具或文件权限。","Approval covers this digest. Updates need approval again; tool and file permissions stay as they are.")}</p>
     {projectSkillComputers(machines,project.members.map(a=>memberAgent(a)?.machine_id||""),data,detail.sha256,cleanupMachines).map(m=>{
      const hasGrant=!!data?.grants?.some(g=>g.machine===m.id&&g.sha256===detail.sha256);
      const allowed=data?.grants?.some(g=>g.machine===m.id&&g.sha256===detail.sha256&&g.owner===m.owner_id&&!m.owner_unconfirmed);
      const cleanupPending=!hasGrant&&cleanupMachines.some(c=>c.id===m.id);
      const owns=!!me&&m.owner_id===me&&!m.owner_unconfirmed;
      const capable=!!m.project_skills;
      return <div key={m.id} className="project-skill-computer" data-testid={`project-skill-computer-${m.id}`}><span>{m.name}<small className="app-muted">{cleanupPending?L("已撤销分发，本机清理等电脑上线","Distribution revoked; local cleanup waits for the computer to reconnect"):!owns?L("只有这台电脑的主人能允许","Only this computer's owner can approve"):!m.online?L("不在线","Away"):!capable?L("需要升级这台电脑","Computer upgrade needed"):allowed?L("已允许这个版本","This version is allowed"):L("尚未允许","Not allowed yet")}</small></span>
       <button className="app-btn" disabled={!canChangeProjectSkillApproval(m,me,hasGrant)} onClick={()=>setConfirm({title:hasGrant?L("撤销这台电脑的允许？","Revoke this computer's approval?"):L("允许这个技能？","Allow this skill?"),description:hasGrant?L("先停止分发。本机清理需要电脑在线。","Distribution stops first. Local cleanup needs the computer online."):L(E`在「${m.name}」上提供 ${detail.content.name} v${detail.version}。请先确认上面的正文和文件；允许只针对显示的摘要。`,E`Provide ${detail.content.name} v${detail.version} on ${m.name}. Review the text and files above; approval covers only the displayed digest.`),label:hasGrant?L("撤销允许","Revoke approval"):L("允许这个版本","Allow this version"),run:()=>consent(m,detail,!hasGrant)})}>{hasGrant?L("撤销允许","Revoke approval"):L("允许这个版本","Allow this version")}</button>
      </div>
     })}
    </>}
    <h4>{L("审核记录","Review history")}</h4>{detail.events?.map((e,i)=><p className="project-skill-audit" key={i}>{actionName(e.action)} · {actorName(e.actor)} · {new Date(e.at).toLocaleString()}</p>)}
   </div>}
  </Modal>
  <SkillEditor open={editing!==false} content={editing||undefined} busy={busy} error={editing?error:null} onClose={()=>setEditing(false)} onSave={async(content)=>{
   setBusy(true);setError(null);try{const s=await appApi.proposeProjectSkill(hubId,project.name,content);setEditing(false);await refresh();await open(s.id)}catch(e){setError(e)}finally{setBusy(false)}
  }}/>
  <ConfirmDialog open={!!confirm} onOpenChange={v=>{if(!v&&!busy){setConfirm(null);setError(null)}}} title={confirm?.title||""} description={confirm?.description} confirmLabel={confirm?.label||""} onConfirm={()=>void runConfirmed()} busy={busy} error={error?errorMessage(error):undefined}/>
  <Modal open={maintainers!==null} onOpenChange={v=>{if(!v&&!busy)setMaintainers(null)}} title={L("选择维护者","Choose maintainers")}>
   <p>{L("维护者可以发布和删除本项目的技能。只选择你信任的人。","Maintainers can publish and delete this project's skills. Choose people you trust.")}</p>
   {members.filter(m=>!m.removed&&(m.id===project.owner_id||project.members.some(p=>p.agent?.owner_id===m.id))).map(m=><label className="project-skill-member" key={m.id}><input type="checkbox" checked={maintainers?.includes(m.id)||false} onChange={e=>setMaintainers(current=>e.target.checked?[...(current||[]),m.id]:(current||[]).filter(id=>id!==m.id))}/>{m.name}</label>)}
   {!!error&&<ErrorText error={error}/>}<div className="app-modal-actions"><button className="app-btn" disabled={busy} onClick={async()=>{setBusy(true);setError(null);try{await appApi.setProjectSkillMaintainers(hubId,project.name,maintainers||[]);setMaintainers(null);await refresh()}catch(e){setError(e)}finally{setBusy(false)}}}>{L("保存","Save")}</button></div>
  </Modal>
 </section>;
}

function SkillEditor({open,content,onClose,onSave,busy,error}:{open:boolean;content?:ProjectSkillContent;onClose:()=>void;onSave:(c:ProjectSkillContent)=>Promise<void>;busy:boolean;error:unknown}){
 const [name,setName]=useState("");const[summary,setSummary]=useState("");const[source,setSource]=useState("");const[body,setBody]=useState("");const[refs,setRefs]=useState<{path:string;body:string}[]>([]);const[localError,setLocalError]=useState("");
 useEffect(()=>{if(!content)return;setName(content.name);setSummary(content.summary);setSource(content.source);setBody((content.files?.["SKILL.md"]||"").replace(/^---\r?\n[\s\S]*?\r?\n---\r?\n/,""));setRefs(Object.entries(content.files||{}).filter(([p])=>p!=="SKILL.md").map(([path,body])=>({path,body})));setLocalError("")},[content]);
 return <Modal open={open} onOpenChange={v=>{if(!v&&!busy)onClose()}} title={L("添加技能草稿","Add a skill draft")} wide>
  <form className="project-skill-editor" onSubmit={e=>{e.preventDefault();const files:Record<string,string>={};for(const r of refs){if(!r.path||r.path==="SKILL.md"||files[r.path]!==undefined){setLocalError(L("引用文件的路径不能重复或留空。","Reference paths must be unique and nonempty."));return}files[r.path]=r.body}files["SKILL.md"]=`---\nname: ${JSON.stringify(name)}\ndescription: ${JSON.stringify(summary)}\n---\n${body}`;void onSave({name,summary,source,files})}}>
   <p className="app-muted">{L("这里只接受说明和文本引用，不接受脚本、安装命令或密钥。草稿不会直接交给会话。","Use instructions and text references, without scripts, installers or keys. Drafts are not delivered to conversations.")}</p>
   <label>{L("名称（小写英文和连字符）","Name (lowercase letters and hyphens)")}<input className="app-input" value={name} onChange={e=>setName(e.target.value)} required maxLength={48} pattern="[a-z][a-z0-9-]*"/></label>
   <label>{L("简介","Summary")}<input className="app-input" value={summary} onChange={e=>setSummary(e.target.value)} required maxLength={200}/></label>
   <label>{L("来源","Source")}<input className="app-input" value={source} onChange={e=>setSource(e.target.value)} required maxLength={300}/></label>
   <label>{L("说明正文","Instructions")}<textarea className="app-input" rows={9} value={body} onChange={e=>setBody(e.target.value)} required maxLength={60000}/></label>
   <label>{L("引用文件（.md、.txt）","Reference files (.md, .txt)")}<input type="file" accept=".md,.txt" multiple disabled={busy} onChange={async e=>{const files=Array.from(e.currentTarget.files||[]);e.currentTarget.value="";if(files.length+refs.length>31||files.some(f=>f.size>65536)){setLocalError(L("最多 31 个引用文件，每个不超过 64 KB。","Up to 31 reference files, at most 64 KB each."));return}const read=await Promise.all(files.map(async f=>({path:f.name,body:await f.text()})));setRefs(old=>[...old,...read])}}/></label>
   {refs.map((r,i)=><div className="project-skill-ref" key={i}><input className="app-input" aria-label={L("引用路径","Reference path")} value={r.path} onChange={e=>setRefs(old=>old.map((v,j)=>j===i?{...v,path:e.target.value}:v))}/><button className="app-btn app-btn-quiet" type="button" onClick={()=>setRefs(old=>old.filter((_,j)=>i!==j))}>{L("移除","Remove")}</button></div>)}
   {localError&&<p className="app-error-text">{localError}</p>}{!!error&&<ErrorText error={error}/>}<div className="app-modal-actions"><button className="app-btn" type="button" onClick={onClose} disabled={busy}>{L("取消","Cancel")}</button><button className="app-btn" type="submit" disabled={busy}>{busy?L("正在保存…","Saving…"):L("保存草稿","Save draft")}</button></div>
  </form>
 </Modal>
}
