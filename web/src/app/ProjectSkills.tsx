import { useCallback, useEffect, useRef, useState } from "react";
import { BookOpen, FileText, Pencil, Plus, Trash2, Upload, X } from "lucide-react";
import type { Machine, Member, Project, ProjectMember, ProjectSkill, ProjectSkillContent, ProjectSkillList } from "@/api";
import { appApi, errorMessage, type HubOverview } from "@/appapi";
import { ConfirmDialog, ErrorText, Modal } from "@/app/dialogs";
import { CopyButton } from "@/app/copy";
import { Markdown } from "@/app/Markdown";
import { MarkdownField } from "@/app/MarkdownField";
import { L, E } from "@/lib/i18n";
import { cn, timeAgo } from "@/lib/utils";
import { skillDelivery, isProjectSkillConversation, projectSkillComputers, canChangeProjectSkillApproval } from "@/lib/project-skills";

export const skillDeliveryLabel = (state: ReturnType<typeof skillDelivery>["state"]) => ({
  computer: L("需要连接电脑才能同步", "Connect a computer to receive skills"),
  none: L("暂无已发布技能", "No published skills"), upgrade: L("需要升级这台电脑", "Computer upgrade needed"),
  approval: L("等待电脑主人允许", "Awaiting computer owner"), waiting: L("下次任务时提供", "Provided on the next task"), provided: L("已提供", "Provided"),
})[state];
const stateLabel = (state: ProjectSkill["state"]) => ({ draft: L("草稿", "Draft"), pending: L("待审", "In review"), published: L("已发布", "Published"), disabled: L("停用", "Disabled"), deleted: L("已删除", "Deleted") })[state];
const stateTone = (state: ProjectSkill["state"]) => state === "published" ? "is-on" : state === "pending" ? "is-warn" : state === "draft" ? "is-draft" : "is-off";

/** SKILL.md without its front matter: what a person reads and writes. */
const bodyOf = (md: string) => md.replace(/^---\r?\n[\s\S]*?\r?\n---\r?\n/, "");
/** The newest event's time, for ordering. */
const lastAt = (s: ProjectSkill) => s.events?.reduce((t, e) => (e.at > t ? e.at : t), "") || "";

/** One skill: its versions under one name (newest first), the one in use,
 *  and a newer one on its way (a draft or one in review). */
type SkillGroup = { name: string; versions: ProjectSkill[]; published?: ProjectSkill; next?: ProjectSkill; current: ProjectSkill; at: string };
function groupsOf(skills: ProjectSkill[]): SkillGroup[] {
  const by = new Map<string, ProjectSkill[]>();
  for (const s of skills) if (s.state !== "deleted") by.set(s.content.name, [...(by.get(s.content.name) || []), s]);
  return [...by.entries()].map(([name, list]) => {
    const versions = list.slice().sort((a, b) => b.version - a.version);
    const published = versions.find((v) => v.state === "published");
    const next = versions.find((v) => (v.state === "draft" || v.state === "pending") && (!published || v.version > published.version));
    return { name, versions, published, next, current: published || next || versions[0], at: versions.map(lastAt).sort().pop() || "" };
  }).sort((a, b) => b.at.localeCompare(a.at) || a.name.localeCompare(b.name));
}

type Confirm = { title: string; description: string; label: string; run: () => Promise<unknown> };

/** The project's skills (the project page's 技能 tab): methods everyone in
 *  the project should follow. One row per skill; a click opens it: what it
 *  says, the next step for it (submit, publish), the computers it may be
 *  used on, editing (a new version) and removing. Then which conversations
 *  have it, and who may publish. */
export function ProjectSkills({ hubId, project, hub }: { hubId: string; project: Project; hub?: HubOverview }) {
  const [data, setData] = useState<ProjectSkillList | null>(null);
  const [error, setError] = useState<unknown>(null);
  const [detail, setDetail] = useState<ProjectSkill | null>(null);
  const [editing, setEditing] = useState<{ content: ProjectSkillContent; from?: ProjectSkill } | null>(null);
  const [busy, setBusy] = useState(false);
  const [confirm, setConfirm] = useState<Confirm | null>(null);
  const [maintainers, setMaintainers] = useState<string[] | null>(null);
  const [members, setMembers] = useState<Member[]>([]);
  const [pendingCleanup, setPendingCleanup] = useState<Record<string, { scope: string; digest: string; machine: Machine }>>({});
  const selected = useRef("");
  const alive = useRef(true);
  useEffect(() => { alive.current = true; return () => { alive.current = false; }; }, []);
  const projectKey = useRef(`${hubId}/${project.name}`); projectKey.current = `${hubId}/${project.name}`;
  const refresh = useCallback(async () => {
    const key = `${hubId}/${project.name}`;
    const d = await appApi.projectSkills(hubId, project.name);
    if (!alive.current || projectKey.current !== key) return;
    setData(d);
  }, [hubId, project.name]);
  useEffect(() => { let off = false; refresh().catch((e) => { if (!off) setError(e); }); return () => { off = true; selected.current = ""; }; }, [refresh]);
  useEffect(() => { const t = setInterval(() => { void refresh().catch(() => {}); }, 8000); return () => clearInterval(t); }, [refresh]);
  useEffect(() => { let off = false; appApi.members(hubId).then((x) => { if (!off) setMembers(x.members); }).catch(() => {}); return () => { off = true; }; }, [hubId]);
  const machines = hub?.overview?.machines || [];
  const memberAgent = (m: ProjectMember) => hub?.overview?.agents?.find((x) => x.agent.name === m.name)?.agent || m.agent;
  const me = hub?.me?.member;
  const actorName = (actor: string) => actor.startsWith("agent:") ? project.members.find((m) => m.name === actor.slice(6))?.agent?.display_name || actor.slice(6)
    : members.find((m) => `member:${m.id}` === actor)?.name || (me && actor === `member:${me.id}` ? me.name : L("成员", "Member"));
  const actionName = (action: string) => {
    if (action.startsWith("computer.")) { const [kind, id, sha] = action.split(":"); return `${kind === "computer.approve" ? L("允许这个版本", "Allow this version") : L("撤销允许", "Revoke approval")} · ${machines.find((m) => m.id === id)?.name || id} · ${sha?.slice(0, 12) || ""}`; }
    return ({ draft: L("写了草稿", "Drafted"), submit: L("提交审核", "Submitted for review"), publish: L("发布", "Published"), disable: L("停用", "Disabled"), superseded: L("被新版本替换", "Replaced by a newer version"), delete: L("删除", "Deleted"), maintainers: L("改了维护者", "Changed maintainers") } as Record<string, string>)[action] || action;
  };
  const recipients = project.members.filter((m) => isProjectSkillConversation(memberAgent(m)));
  const groups = data ? groupsOf(data.skills) : [];
  const canPublish = !!data?.can_publish;

  const open = async (id: string) => {
    selected.current = id; setError(null);
    try { const d = await appApi.projectSkill(hubId, project.name, id); if (alive.current && selected.current === id) setDetail(d); } catch (e) { setError(e); }
  };
  const consent = async (machine: Machine, skill: ProjectSkill, allow: boolean) => {
    const scope = projectKey.current;
    const result = await appApi.consentProjectSkill(hubId, project.name, machine.id, skill.sha256, allow);
    if (alive.current && projectKey.current === scope) setPendingCleanup((old) => {
      const next = { ...old }; const key = `${scope}/${skill.sha256}/${machine.id}`;
      if (!allow && result.local_cleanup_pending) next[key] = { scope, digest: skill.sha256, machine }; else delete next[key];
      return next;
    });
  };
  const cleanupMachines = Object.values(pendingCleanup).filter((p) => p.scope === projectKey.current && p.digest === detail?.sha256).map((p) => p.machine);
  // A step on the version shown, by its digest: the hub refuses it if the
  // content changed since it was read.
  const step = (s: ProjectSkill, action: string) => appApi.actProjectSkill(hubId, project.name, s.id, s.sha256, action);
  const runConfirmed = async () => {
    if (!confirm) return; setBusy(true); setError(null);
    try { await confirm.run(); setConfirm(null); await refresh(); if (selected.current) await open(selected.current); } catch (e) { setError(e); } finally { setBusy(false); }
  };
  const publish = (s: ProjectSkill) => setConfirm({
    title: L("发布这个版本", "Publish this version"),
    description: L(E`发布 ${s.content.name} v${s.version}，替换正在用的版本。发布后，在下面允许它用在哪些电脑上；每台电脑要重新允许新版本。`, E`Publish ${s.content.name} v${s.version}, replacing the version in use. Then allow it on computers below; each computer must allow a new version again.`),
    label: L("发布这个版本", "Publish this version"),
    run: async () => { if (s.state === "draft") await step(s, "submit"); await step(s, "publish"); },
  });
  const removeAll = (g: SkillGroup) => setConfirm({
    title: L(E`删除技能 ${g.name}？`, E`Delete the skill ${g.name}?`),
    description: L("它的所有版本都会删除，并从所有电脑上撤下；项目里的会话下次接活时就不再拿到它。", "All its versions are deleted and withdrawn from every computer; conversations in the project stop getting it on their next task."),
    label: L("删除", "Delete"),
    run: async () => { for (const v of g.versions) await step(v, "delete"); selected.current = ""; setDetail(null); },
  });
  const save = async (content: ProjectSkillContent, andPublish: boolean) => {
    setBusy(true); setError(null);
    try {
      let s = await appApi.proposeProjectSkill(hubId, project.name, content);
      if (andPublish) { s = await step(s, "submit"); s = await step(s, "publish"); }
      setEditing(null); await refresh(); await open(s.id);
    } catch (e) { setError(e); } finally { setBusy(false); }
  };
  const newSkill = () => { setError(null); setEditing({ content: { name: "", summary: "", source: "", files: { "SKILL.md": "" } } }); };

  const detailGroup = detail ? groups.find((g) => g.name === detail.content.name) : undefined;
  return <div className="project-skills" data-testid="project-skills">
    <section className="app-group">
      <div className="app-group-title">
        <span className="name">{L("技能", "Skills")}{groups.length > 0 && <span className="app-group-note"> · {groups.length}</span>}</span>
        {!project.archived && <button type="button" className="app-group-action" onClick={newSkill} data-testid="project-skill-add"><Plus />{L("添加技能", "Add skill")}</button>}
      </div>
      <p className="app-small-note project-skill-intro">{L("项目里大家都要遵循的做法，比如怎么审代码、怎么发版。发布后，在每台电脑上允许一次，项目里的会话下次接活时就会拿到。", "Ways of working everyone in the project should follow, such as how to review code or ship a release. Once published and allowed on a computer, the project's conversations get it with their next task.")}</p>
      {!!error && !confirm && !editing && <ErrorText error={error} />}
      <div className="app-list">
        {!data ? <div className="app-empty-note">{L("正在读取…", "Loading…")}</div>
          : !groups.length ? <div className="app-empty-note">{L("还没有技能。点「添加技能」写下第一份做法。", "No skills yet. Click Add skill to write down the first one.")}</div>
            : groups.map((g) => {
              const s = g.current;
              const delivered = g.published ? recipients.filter((m) => skillDelivery(memberAgent(m), { ...data, skills: [g.published!] }, machines).state === "provided").length : 0;
              return <button type="button" key={g.name} className={cn("app-row project-skill-row", !g.published && !g.next && "is-off")} onClick={() => void open((g.next && !g.published ? g.next : s).id)} data-testid={`project-skill-${g.name}`}>
                <span className="app-row-icon"><BookOpen strokeWidth={1.75} /></span>
                <span className="app-row-main">
                  <span className="app-row-title">{g.name}</span>
                  <span className="app-row-sub">{s.content.summary}</span>
                </span>
                <span className="project-skill-tags">
                  {g.published && <span className="project-skill-state is-on">{L(E`已发布 v${g.published.version}`, E`Published v${g.published.version}`)}</span>}
                  {g.next && <span className={cn("project-skill-state", stateTone(g.next.state))}>{`v${g.next.version} ${stateLabel(g.next.state)}`}</span>}
                  {!g.published && !g.next && <span className="project-skill-state is-off">{stateLabel(s.state)}</span>}
                  {g.published && <span className="project-skill-count">{L(E`${delivered}/${recipients.length} 个会话已拿到`, E`${delivered} of ${recipients.length} conversations have it`)}</span>}
                </span>
                <span className="app-chev">›</span>
              </button>;
            })}
      </div>
    </section>

    {data && recipients.length > 0 && groups.some((g) => g.published) && <section className="app-group">
      <div className="app-group-title"><span className="name">{L("会话收到情况", "Conversations")}</span></div>
      <div className="app-list project-skill-table">
        {recipients.map((m) => {
          const status = skillDelivery(memberAgent(m), data, machines);
          const last = data.receipts?.filter((r) => r.agent === m.name).slice().sort((a, b) => b.at.localeCompare(a.at))[0];
          return <div key={m.name} className="app-row" data-testid={`project-skill-delivery-${m.name}`}>
            <span className="app-row-main">
              <span className="app-row-title">{m.agent?.display_name || m.name}</span>
              <span className="app-row-sub">{last ? L(E`上次 ${timeAgo(last.at, Date.now())} · ${last.cli_version}`, E`Last ${timeAgo(last.at, Date.now())} · ${last.cli_version}`) : L("还没拿到过", "Not received yet")}</span>
            </span>
            <span className={cn("project-skill-state", status.state === "provided" ? "is-on" : status.state === "waiting" ? "is-draft" : "is-warn")}>{skillDeliveryLabel(status.state)}{status.total > 0 && ` · ${status.provided}/${status.total}`}</span>
          </div>;
        })}
      </div>
      <p className="app-small-note">{L("「已提供」是说技能已随一次任务交给它，不代表它已经读过或照做。", "Provided means the skill went with one of its tasks, not that it read or followed it.")}</p>
    </section>}

    {data && <section className="app-group project-skill-policy">
      <div className="app-group-title">
        <span className="name">{L("谁能发布", "Who can publish")}</span>
        {data.can_maintain && <button type="button" className="app-group-action" onClick={() => { setError(null); setMaintainers(data.maintainers || []); void appApi.members(hubId).then((x) => setMembers(x.members)).catch(setError); }}><Pencil />{L("选择维护者", "Choose maintainers")}</button>}
      </div>
      <div className="app-list">
        <div className="app-row">
          <span className="app-row-main">
            <span className="app-row-title">{[L("项目主人", "The project owner"), ...(data.maintainers || []).map((id) => members.find((m) => m.id === id)?.name || id)].join(L("、", ", "))}</span>
            <span className="app-row-sub">{L("能发布、停用和删除技能。协调者和其他会话只能写草稿、提交审核，不能发布自己的技能。", "Can publish, disable and delete skills. Coordinators and other conversations can only draft and submit; they cannot publish their own.")}</span>
          </span>
        </div>
      </div>
      {!!data.policy_events?.length && <details className="project-skill-more"><summary>{L("权限和电脑允许的记录", "Permission and computer approvals")}</summary>
        {data.policy_events.map((e, i) => <p key={i} className="project-skill-audit">{actionName(e.action)} · {actorName(e.actor)} · {new Date(e.at).toLocaleString()}</p>)}
      </details>}
    </section>}

    <Modal open={!!detail} onOpenChange={(v) => { if (!v) { selected.current = ""; setDetail(null); } }} title={detail ? detail.content.name : L("技能", "Skills")} wide className="project-skill-dialog">
      {detail && <div className="project-skill-detail">
        {detailGroup && detailGroup.versions.length > 1 && <div className="seg project-skill-versions" role="tablist" aria-label={L("版本", "Versions")}>
          {detailGroup.versions.map((v) => <button key={v.id} type="button" role="tab" aria-selected={v.id === detail.id} className={cn("seg-btn", v.id === detail.id && "active")} onClick={() => void open(v.id)}>v{v.version} · {stateLabel(v.state)}</button>)}
        </div>}
        <div className="project-skill-head">
          {!(detailGroup && detailGroup.versions.length > 1) && <span className={cn("project-skill-state", stateTone(detail.state))}>{`v${detail.version} · ${stateLabel(detail.state)}`}</span>}
          <p className="project-skill-summary">{detail.content.summary}</p>
          <p className="app-small-note">{L("来源", "Source")}：{detail.content.source}</p>
        </div>
        <div className="project-skill-actions">
          {detail.state === "draft" && (canPublish
            ? <button type="button" className="app-btn app-btn-primary" onClick={() => publish(detail)}>{L("发布这个版本", "Publish this version")}</button>
            : <button type="button" className="app-btn app-btn-primary" onClick={() => setConfirm({ title: L("提交审核", "Submit for review"), description: L("提交后，项目主人或维护者看过再发布。", "The project owner or a maintainer reviews it, then publishes it."), label: L("提交审核", "Submit for review"), run: () => step(detail, "submit") })}>{L("提交审核", "Submit for review")}</button>)}
          {detail.state === "pending" && (canPublish
            ? <button type="button" className="app-btn app-btn-primary" onClick={() => publish(detail)}>{L("发布这个版本", "Publish this version")}</button>
            : <span className="app-small-note">{L("等项目主人或维护者审核发布。", "Waiting for the project owner or a maintainer to publish it.")}</span>)}
          {!project.archived && <button type="button" className="app-btn" onClick={() => { setError(null); setEditing({ content: { ...detail.content, files: { ...detail.content.files } }, from: detail }); setDetail(null); }}><Pencil />{L("修改", "Edit")}</button>}
          {canPublish && detail.state === "published" && <button type="button" className="app-btn app-btn-quiet" onClick={() => setConfirm({ title: L("停用这个技能？", "Disable this skill?"), description: L("所有电脑上都会撤下，会话下次接活时不再拿到。以后可以修改后再发布。", "It is withdrawn from every computer and conversations stop getting it on their next task. You can edit and publish it again later."), label: L("停用", "Disable"), run: () => step(detail, "disable") })}>{L("停用", "Disable")}</button>}
          {canPublish && detailGroup && <button type="button" className="app-btn app-btn-quiet app-btn-danger-quiet" onClick={() => removeAll(detailGroup)}><Trash2 />{L("删除技能", "Delete skill")}</button>}
        </div>

        <div className="project-skill-section-title">{L("怎么做", "Instructions")}</div>
        <div className="project-skill-doc">{bodyOf(detail.content.files?.["SKILL.md"] || "").trim() ? <Markdown text={bodyOf(detail.content.files?.["SKILL.md"] || "")} /> : <span className="app-small-note">{L("（没有正文）", "(empty)")}</span>}</div>
        {Object.entries(detail.content.files || {}).filter(([path]) => path !== "SKILL.md").map(([path, body]) => <details key={path} className="project-skill-ref-view"><summary><FileText />{path}</summary><pre>{body}</pre></details>)}

        {detail.state === "published" && <>
          <div className="project-skill-section-title">{L("用在哪些电脑上", "Computers it is used on")}</div>
          <p className="app-small-note">{L("电脑主人允许后，这台电脑上的项目会话才会拿到它。允许的是这个版本；发布新版本后要再允许一次。不会多给会话任何工具或文件权限。", "Project conversations on a computer get it once the computer's owner allows it. Approval is for this version: a new version needs it again. It gives conversations no extra tools or file access.")}</p>
          <div className="app-list">
            {projectSkillComputers(machines, project.members.map((a) => memberAgent(a)?.machine_id || ""), data, detail.sha256, cleanupMachines).map((m) => {
              const hasGrant = !!data?.grants?.some((g) => g.machine === m.id && g.sha256 === detail.sha256);
              const allowed = data?.grants?.some((g) => g.machine === m.id && g.sha256 === detail.sha256 && g.owner === m.owner_id && !m.owner_unconfirmed);
              const cleanupPending = !hasGrant && cleanupMachines.some((c) => c.id === m.id);
              const owns = !!me && m.owner_id === me.id && !m.owner_unconfirmed;
              const capable = !!m.project_skills;
              return <div key={m.id} className="app-row project-skill-computer" data-testid={`project-skill-computer-${m.id}`}>
                <span className="app-row-main">
                  <span className="app-row-title">{m.name}</span>
                  <span className="app-row-sub">{cleanupPending ? L("已撤销分发，本机清理等电脑上线", "Distribution revoked; local cleanup waits for the computer to reconnect") : !owns ? L("只有这台电脑的主人能允许", "Only this computer's owner can approve") : !m.online ? L("不在线", "Away") : !capable ? L("需要升级这台电脑", "Computer upgrade needed") : allowed ? L("已允许这个版本", "This version is allowed") : L("尚未允许", "Not allowed yet")}</span>
                </span>
                <button type="button" className={cn("app-btn app-btn-small", !hasGrant && "app-btn-primary")} disabled={!canChangeProjectSkillApproval(m, me?.id, hasGrant)} onClick={() => setConfirm({
                  title: hasGrant ? L("撤销这台电脑的允许？", "Revoke this computer's approval?") : L("允许这个技能？", "Allow this skill?"),
                  description: hasGrant ? L("先停止分发。本机清理需要电脑在线。", "Distribution stops first. Local cleanup needs the computer online.") : L(E`在「${m.name}」上提供 ${detail.content.name} v${detail.version}。请先确认上面的正文和文件；允许只针对这个版本。`, E`Provide ${detail.content.name} v${detail.version} on ${m.name}. Review the text and files above; approval covers only this version.`),
                  label: hasGrant ? L("撤销允许", "Revoke approval") : L("允许这个版本", "Allow this version"),
                  run: () => consent(m, detail, !hasGrant),
                })}>{hasGrant ? L("撤销允许", "Revoke approval") : L("允许这个版本", "Allow this version")}</button>
              </div>;
            })}
          </div>
        </>}

        <details className="project-skill-more"><summary>{L("版本信息和记录", "Version details and history")}</summary>
          <div className="project-skill-digest"><span className="app-small-note">{L("内容摘要", "Content digest")}</span><code>{detail.sha256}</code><CopyButton value={detail.sha256} /></div>
          {detail.events?.map((e, i) => <p className="project-skill-audit" key={i}>{actionName(e.action)} · {actorName(e.actor)} · {new Date(e.at).toLocaleString()}</p>)}
        </details>
      </div>}
    </Modal>

    <SkillEditor open={!!editing} content={editing?.content} from={editing?.from} canPublish={canPublish} author={me?.name || ""} busy={busy} error={editing ? error : null}
      onClose={() => { setEditing(null); setError(null); }} onSave={save} />
    <ConfirmDialog open={!!confirm} onOpenChange={(v) => { if (!v && !busy) { setConfirm(null); setError(null); } }} title={confirm?.title || ""} description={confirm?.description} confirmLabel={confirm?.label || ""}
      onConfirm={() => void runConfirmed()} busy={busy} error={error ? errorMessage(error) : undefined} />
    <Modal open={maintainers !== null} onOpenChange={(v) => { if (!v && !busy) setMaintainers(null); }} title={L("选择维护者", "Choose maintainers")}>
      <p className="app-small-note">{L("维护者和项目主人一样，能发布、停用和删除本项目的技能。只选你信任的人。", "Maintainers can publish, disable and delete this project's skills, as the owner can. Choose people you trust.")}</p>
      <div className="project-skill-members">
        {members.filter((m) => !m.removed && (m.id === project.owner_id || project.members.some((p) => p.agent?.owner_id === m.id))).map((m) => <label className="app-check-line project-skill-member" key={m.id}>
          <input type="checkbox" checked={maintainers?.includes(m.id) || false} onChange={(e) => setMaintainers((current) => e.target.checked ? [...(current || []), m.id] : (current || []).filter((id) => id !== m.id))} />{m.name}
        </label>)}
      </div>
      {!!error && <ErrorText error={error} />}
      <div className="app-modal-actions">
        <button type="button" className="app-btn" disabled={busy} onClick={() => setMaintainers(null)}>{L("取消", "Cancel")}</button>
        <button type="button" className="app-btn app-btn-primary" disabled={busy} onClick={async () => { setBusy(true); setError(null); try { await appApi.setProjectSkillMaintainers(hubId, project.name, maintainers || []); setMaintainers(null); await refresh(); } catch (e) { setError(e); } finally { setBusy(false); } }}>{L("保存", "Save")}</button>
      </div>
    </Modal>
  </div>;
}

const NAME = /^[a-z][a-z0-9-]*$/;
const MAX_REFS = 31, MAX_REF = 65536;

/** Writing a skill, or a new version of one (its name stays): what it is
 *  for, how to do it (Markdown), reference files, where it came from. It is
 *  saved as a draft; one who may publish can save and publish at once. */
function SkillEditor({ open, content, from, canPublish, author, onClose, onSave, busy, error }: {
  open: boolean; content?: ProjectSkillContent; from?: ProjectSkill; canPublish: boolean; author: string;
  onClose: () => void; onSave: (c: ProjectSkillContent, andPublish: boolean) => Promise<void>; busy: boolean; error: unknown;
}) {
  const [name, setName] = useState(""); const [summary, setSummary] = useState(""); const [source, setSource] = useState(""); const [body, setBody] = useState("");
  const [refs, setRefs] = useState<{ path: string; body: string }[]>([]); const [localError, setLocalError] = useState("");
  const fileInput = useRef<HTMLInputElement>(null);
  useEffect(() => {
    if (!open || !content) return;
    setName(content.name); setSummary(content.summary); setSource(content.source); setBody(bodyOf(content.files?.["SKILL.md"] || ""));
    setRefs(Object.entries(content.files || {}).filter(([p]) => p !== "SKILL.md").map(([path, body]) => ({ path, body }))); setLocalError("");
  }, [open, content]);
  const nameProblem = !name ? "" : !NAME.test(name) ? L("只能用小写英文、数字和连字符，以字母开头。", "Use lowercase letters, digits and hyphens, starting with a letter.") : name === "myco" ? L("myco 是保留的名字。", "myco is a reserved name.") : "";
  const submit = (andPublish: boolean) => {
    const files: Record<string, string> = {};
    for (const r of refs) {
      const p = r.path.trim();
      if (!p || p === "SKILL.md" || files[p] !== undefined || !/\.(md|txt)$/i.test(p)) { setLocalError(L("参考文件要有不重复的名字，以 .md 或 .txt 结尾。", "Reference files need distinct names ending in .md or .txt.")); return; }
      files[p] = r.body;
    }
    if (!name || nameProblem) { setLocalError(nameProblem || L("请填写名称。", "Enter a name.")); return; }
    if (!summary.trim() || !body.trim()) { setLocalError(L("请写一句话说明和怎么做。", "Write what it is for and how to do it.")); return; }
    setLocalError("");
    files["SKILL.md"] = `---\nname: ${JSON.stringify(name)}\ndescription: ${JSON.stringify(summary.trim())}\n---\n${body}`;
    const src = source.trim() || (author ? L(E`${author} 在 myco App 里写的`, E`Written by ${author} in the myco App`) : L("在 myco App 里写的", "Written in the myco App"));
    void onSave({ name, summary: summary.trim(), source: src, files }, andPublish);
  };
  const title = from ? L(E`修改 ${from.content.name}`, E`Edit ${from.content.name}`) : L("新技能", "New skill");
  return <Modal open={open} onOpenChange={(v) => { if (!v && !busy) onClose(); }} title={title} wide className="project-skill-editor-dialog"
    description={from ? L(E`保存后是新的一版（v${from.version + 1}）。发布前，原来的版本照常在用。`, E`It is saved as a new version (v${from.version + 1}). Until that is published, the current one stays in use.`) : L("写下这件事该怎么做。只能是说明和文本文件，不能放脚本、安装命令或密钥。", "Write down how this is done. Instructions and text files only: no scripts, installers or keys.")}>
    <form className="project-skill-editor" onSubmit={(e) => { e.preventDefault(); submit(false); }}>
      <label className="app-field">
        <span className="app-field-label">{L("名称", "Name")}</span>
        <input className="app-input mono" aria-label={L("名称", "Name")} value={name} onChange={(e) => { setName(e.target.value.toLowerCase().replace(/\s+/g, "-")); setLocalError(""); }} maxLength={48} placeholder="code-review" disabled={!!from} autoFocus={!from} />
        <span className={cn("app-field-hint", nameProblem && "is-bad")}>{nameProblem || L("小写英文、数字和连字符，会话按这个名字认出它。", "Lowercase letters, digits and hyphens; conversations know it by this name.")}</span>
      </label>
      <label className="app-field">
        <span className="app-field-label">{L("一句话说明", "What it is for")}</span>
        <input className="app-input" aria-label={L("一句话说明", "What it is for")} value={summary} onChange={(e) => { setSummary(e.target.value); setLocalError(""); }} maxLength={200} placeholder={L("比如：提交前检查改动和测试结果", "For example: check changes and test results before committing")} autoFocus={!!from} />
        <span className="app-field-hint">{L("会话靠这句话判断什么时候用它。", "Conversations decide when to use it from this line.")}</span>
      </label>
      <MarkdownField label={L("怎么做", "Instructions")} value={body} onChange={(v) => { setBody(v); setLocalError(""); }} rows={10} maxLength={60000} disabled={busy} testId="project-skill-body"
        placeholder={L("一步一步写清楚，像教新同事一样。\n\n例如：\n1. 先读 checklist.md\n2. 逐项核对改动\n3. 有问题列出来，不要直接改", "Spell it out step by step, as for a new colleague.\n\nFor example:\n1. Read checklist.md first\n2. Check each change against it\n3. List problems rather than fixing them")} />
      <div className="app-field">
        <span className="app-field-label">{L("参考文件", "Reference files")}<span className="app-field-optional">{L("（可选）", " (optional)")}</span></span>
        <div className="project-skill-refs">
          {refs.map((r, i) => <div className="project-skill-ref" key={i}>
            <FileText />
            <input className="app-input mono" aria-label={L("文件名", "File name")} value={r.path} onChange={(e) => setRefs((old) => old.map((v, j) => (j === i ? { ...v, path: e.target.value } : v)))} />
            <span className="app-small-note">{`${Math.max(1, Math.round(new Blob([r.body]).size / 1024))} KB`}</span>
            <button className="app-btn app-btn-plain" type="button" aria-label={L("移除", "Remove")} title={L("移除", "Remove")} onClick={() => setRefs((old) => old.filter((_, j) => i !== j))}><X /></button>
          </div>)}
          <button type="button" className="app-btn app-btn-small" disabled={busy || refs.length >= MAX_REFS} onClick={() => fileInput.current?.click()}><Upload />{L("添加 .md / .txt 文件", "Add .md / .txt files")}</button>
          <input ref={fileInput} type="file" accept=".md,.txt" multiple hidden onChange={async (e) => {
            const files = Array.from(e.currentTarget.files || []); e.currentTarget.value = "";
            if (files.length + refs.length > MAX_REFS || files.some((f) => f.size > MAX_REF)) { setLocalError(L("最多 31 个参考文件，每个不超过 64 KB。", "Up to 31 reference files, at most 64 KB each.")); return; }
            const read = await Promise.all(files.map(async (f) => ({ path: f.name, body: await f.text() })));
            setRefs((old) => [...old, ...read]);
          }} />
        </div>
      </div>
      <label className="app-field">
        <span className="app-field-label">{L("来源", "Source")}<span className="app-field-optional">{L("（可选）", " (optional)")}</span></span>
        <input className="app-input" aria-label={L("来源", "Source")} value={source} onChange={(e) => setSource(e.target.value)} maxLength={300} placeholder={L("这份做法从哪来：团队规范的链接、谁总结的……", "Where it comes from: a link to team guidelines, who wrote it…")} />
      </label>
      {localError && <p className="app-error-text">{localError}</p>}
      {!!error && <ErrorText error={error} />}
      <div className="app-modal-actions">
        <button className="app-btn" type="button" onClick={onClose} disabled={busy}>{L("取消", "Cancel")}</button>
        <button className={cn("app-btn", !canPublish && "app-btn-primary")} type="submit" disabled={busy} data-testid="project-skill-save">{busy ? L("正在保存…", "Saving…") : L("保存草稿", "Save draft")}</button>
        {canPublish && <button className="app-btn app-btn-primary" type="button" disabled={busy} onClick={() => submit(true)} data-testid="project-skill-publish">{L("保存并发布", "Save and publish")}</button>}
      </div>
    </form>
  </Modal>;
}
