import { useEffect, useRef, useState, useSyncExternalStore, type Dispatch, type SetStateAction } from "react";
import { FileDown, KeyRound, Monitor, ShieldQuestion } from "lucide-react";
import type { ActionGrant, BrowserActionPermission, Agent, Approval, Project, SuperagentState } from "@/api";
import { appApi, type JoinLink } from "@/appapi";
import { CopyButton } from "@/app/copy";
import { joinSentence } from "@/app/AddToProject";
import type { AgentRow } from "@/app/types";
import { ErrorText, Modal } from "@/app/dialogs";
import { projectsOf } from "@/app/Members";
import { agentKind, machinesOfHub, nodeName } from "@/app/nodes";
import { L, E } from "@/lib/i18n";
import { cn } from "@/lib/utils";
import { markSuperagent, SHROOM } from "@/app/superagentMark";

export { SHROOM };

// One shared copy per workspace: the bottom-left menu, the chat and the
// approval cards read the same state, and only one poll runs per workspace.
type Entry = { state?: SuperagentState; approvals: Approval[]; grants?: ActionGrant[]; at: number; off?: boolean };
const store = new Map<string, Entry>();
const subs = new Set<() => void>();
const users = new Map<string, number>();
const timers = new Map<string, ReturnType<typeof setInterval>>();
let version = 0;
const emit = () => { version += 1; subs.forEach((f) => f()); };

/** Fetches a workspace's superagent and what it waits on you for. A hub
 *  without superagents (before v0.21.1) answers 404: none, quietly. */
export async function refreshSuperagent(hubId: string): Promise<void> {
  try {
    const state = await appApi.superagent(hubId);
    // What waits on you: your superagent's requests, and a project
    // coordinator's (a computer for its project).
    const approvals = (await appApi.approvals(hubId).catch(() => ({ approvals: [] as Approval[] }))).approvals;
    // Include pending grants so approval cards use the exact target and requested
    // permissions, rather than inferring them from a human-readable title.
    const grants = (await appApi.actionGrants(hubId, "").catch(() => ({ grants: [] as ActionGrant[] }))).grants;
    store.set(hubId, { state, approvals, grants, at: Date.now() });
    markSuperagent(hubId, state.agent);
  } catch {
    store.set(hubId, { approvals: [], at: Date.now(), off: true });
  }
  emit();
}

function watch(hubId: string): () => void {
  users.set(hubId, (users.get(hubId) || 0) + 1);
  if (!timers.has(hubId)) {
    void refreshSuperagent(hubId);
    timers.set(hubId, setInterval(() => void refreshSuperagent(hubId), 15_000));
  }
  return () => {
    const n = (users.get(hubId) || 1) - 1;
    users.set(hubId, n);
    if (n <= 0) { clearInterval(timers.get(hubId)); timers.delete(hubId); }
  };
}

/** A workspace's superagent (yours) and its pending approvals. */
export function useSuperagent(hubId?: string): Entry | undefined {
  useSyncExternalStore((f) => { subs.add(f); return () => { subs.delete(f); }; }, () => version);
  useEffect(() => (hubId ? watch(hubId) : undefined), [hubId]);
  return hubId ? store.get(hubId) : undefined;
}

/** Names the superagent: a new Shroom on one of your computers, or one of
 *  your agents. Also changes or removes it. */
export function SuperagentSetup({ open, onOpenChange, hubId, rows, projects = [], current, onReady }: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  hubId: string;
  /** the workspace's rows (its agents) */
  rows: AgentRow[];
  /** the workspace's projects: an agent in one cannot be the superagent */
  projects?: { hubId: string; p: Project }[];
  /** the superagent now, if any */
  current?: Agent;
  /** it is set: open its chat */
  onReady: (agent: string) => void;
}) {
  const hub = rows.find((r) => r.hub.id === hubId)?.hub;
  const meId = hub?.me?.member?.id;
  const machines = hub ? machinesOfHub(hub).filter((m) => m.online && m.can_spawn && (!meId || !m.owner_id || m.owner_id === meId)) : [];
  const mine = rows.filter((r) => r.hub.id === hubId && agentKind(r.st.agent) === "agent" && (!meId || r.st.agent.owner_id === meId));
  const [how, setHow] = useState<"new" | "pick" | "link">("new");
  // 复制一句话: a one-use link whose agent becomes your superagent (the
  // hub does it from v0.21.5; for older ones this dialog does, as it sees
  // a new agent of yours appear while it waits).
  const [link, setLink] = useState<JoinLink | null>(null);
  const [linkError, setLinkError] = useState<unknown>(null);
  const before = useRef<Set<string> | null>(null);
  // who it was when this opened (current follows the same store, so it
  // changes the moment the new one is named)
  const was = useRef<string | undefined>(undefined);
  const [machine, setMachine] = useState("");
  const [cli, setCli] = useState<"claude" | "codex">("claude");
  const [pick, setPick] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>(null);

  useEffect(() => {
    if (!open) return;
    setError(null);
    setBusy(false);
    setHow(machines.length || !mine.length ? "new" : "pick");
    setMachine(machines[0]?.id || "");
    setPick(current?.name || "");
    setLink(null);
    setLinkError(null);
    before.current = null;
    was.current = current?.name;
    // Only when it opens: the lists refresh while it is open.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open]);

  useEffect(() => {
    if (!open || how !== "link" || link) return;
    before.current = new Set(mine.map((r) => r.st.agent.name));
    appApi.createJoinLink(hubId, { uses: 1, expires_hours: 24, superagent: true }).then(setLink).catch(setLinkError);
    // (once per opening of this tab)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open, how, link, hubId]);
  // Waiting for it to join: poll, and when a new agent of yours shows up,
  // it is the one (named superagent here if the hub has not already).
  const s = useSuperagent(open && how === "link" ? hubId : undefined);
  const joinedName = how === "link" && before.current ? mine.find((r) => !before.current?.has(r.st.agent.name))?.st.agent.name : undefined;
  useEffect(() => {
    if (!open || how !== "link" || !link) return;
    const t = setInterval(() => void refreshSuperagent(hubId), 3000);
    return () => clearInterval(t);
  }, [open, how, link, hubId]);
  useEffect(() => {
    if (!open || how !== "link" || !link) return;
    const named = s?.state?.agent?.name;
    if (named && named !== was.current) { onOpenChange(false); onReady(named); return; }
    if (joinedName && named !== joinedName) {
      appApi.setSuperagent(hubId, joinedName).then(() => refreshSuperagent(hubId)).catch(setLinkError);
    }
  }, [open, how, link, s?.state?.agent?.name, joinedName, hubId, onOpenChange, onReady]);
  const sentence = link ? `${joinSentence(link)}${L(" 加入后运行 myco superagent guide，照它说的做：你是我在这个工作区的 superagent。", " Once joined, run myco superagent guide and do as it says: you are my superagent in this workspace.")}` : "";

  const close = () => { if (!busy) onOpenChange(false); };
  const ready = how === "new" ? !!machine : !!pick && pick !== current?.name;
  const submit = async () => {
    setBusy(true);
    setError(null);
    try {
      let name = pick;
      if (how === "new") {
        const r = await appApi.spawn(hubId, machine, { cli, dir: "~/myco/shroom", access: "workspace", display_name: SHROOM });
        name = r.agent;
      }
      await appApi.setSuperagent(hubId, name);
      await refreshSuperagent(hubId);
      onOpenChange(false);
      onReady(name);
    } catch (e) {
      setError(e);
    } finally {
      setBusy(false);
    }
  };
  const remove = async () => {
    setBusy(true);
    setError(null);
    try {
      await appApi.clearSuperagent(hubId);
      await refreshSuperagent(hubId);
      onOpenChange(false);
    } catch (e) {
      setError(e);
    } finally {
      setBusy(false);
    }
  };

  return (
    <Modal open={open} onOpenChange={(o) => { if (!o) close(); }} wide
      title={current ? L("换一个 superagent", "Change your superagent") : "superagent"}
      description={L(
        E`superagent 是你在这个工作区的总管，名字叫 ${SHROOM}：它能看全工作区，帮你开 agent、建项目、派活、盯进度。删东西、停东西、改别人的权限这类事，它会先来问你。它不能以你的名义说话。`,
        E`Your superagent, ${SHROOM}, runs this workspace for you: it sees everything, starts agents, makes projects, hands out work and keeps track. Deleting, stopping or changing someone's access, it asks you first. It never speaks as you.`)}>
      <form onSubmit={(e) => { e.preventDefault(); if (ready) void submit(); }} data-testid="superagent-setup">
        <div className="seg seg-fill add-tabs" role="tablist" aria-label={L("怎么配", "How")}>
          <button type="button" role="tab" aria-selected={how === "new"} className={cn("seg-btn", how === "new" && "active")} onClick={() => setHow("new")} disabled={busy}>{L(E`新开 ${SHROOM}`, E`New ${SHROOM}`)}</button>
          <button type="button" role="tab" aria-selected={how === "pick"} className={cn("seg-btn", how === "pick" && "active")} onClick={() => setHow("pick")} disabled={busy}>{L("用已有的", "Use one")}</button>
          <button type="button" role="tab" aria-selected={how === "link"} className={cn("seg-btn", how === "link" && "active")} onClick={() => setHow("link")} disabled={busy} data-testid="superagent-link-tab">{L("一句话接入", "By a sentence")}</button>
        </div>
        {how === "link" ? (
          <div className="add-pane sa-link" data-testid="superagent-link">
            <div className="app-field-label">{L("把这句话发给一个 Claude Code 或 Codex 会话", "Send this to a Claude Code or Codex session")}</div>
            {link ? (
              <div className="add-sentence">
                <p className="add-sentence-text">{sentence}</p>
                <div className="add-sentence-actions"><CopyButton value={sentence} /></div>
              </div>
            ) : linkError ? <ErrorText error={linkError} /> : (
              <div className="add-sentence"><p className="add-sentence-text is-loading">{L("正在生成…", "Making it…")}</p></div>
            )}
            <p className="app-small-note sa-link-note">{L("本机、别的电脑或 claude.ai 云端的会话都行，它加入后就是你的 superagent。这句话 24 小时内有效、只能用一次；它等同凭据，只发给你自己的会话。", "Here, on another computer or in the cloud; once it joins, it is your superagent. It works once, for 24 hours; it is a credential, so send it only to your own session.")}</p>
          </div>
        ) : how === "new" ? (
          machines.length === 0 ? (
            <div className="app-empty-note">{L("你还没有在线、能开 agent 的电脑。先在「电脑」里连一台，或者用已有的 agent。", "None of your computers is online and able to start agents. Connect one under Computers, or use one of your agents.")}</div>
          ) : (<>
            <div className="app-field">
              <span className="app-field-label">{L("开在哪台电脑", "On which computer")}</span>
              <div className="ws-computers">
                {machines.map((m) => (
                  <button key={m.id} type="button" className={cn("ws-computer", machine === m.id && "active")} onClick={() => setMachine(m.id)} disabled={busy}>
                    <span className="ws-computer-name">{m.name}</span>
                  </button>
                ))}
              </div>
            </div>
            <div className="app-field">
              <span className="app-field-label">{L("用哪个 AI", "Which AI")}</span>
              <div className="seg seg-fill" role="tablist" aria-label={L("用哪个 AI", "Which AI")}>
                {(["claude", "codex"] as const).map((c) => (
                  <button key={c} type="button" role="tab" aria-selected={cli === c} className={cn("seg-btn", cli === c && "active")} onClick={() => setCli(c)} disabled={busy}>{c === "claude" ? "Claude Code" : "Codex"}</button>
                ))}
              </div>
              <span className="app-small-note">{L("它在那台电脑的 ~/myco/shroom 里干活。", "It works in ~/myco/shroom on that computer.")}</span>
            </div>
          </>)
        ) : (
          mine.length === 0 ? (
            <div className="app-empty-note">{L("你还没有自己的 agent。", "You have no agents of your own yet.")}</div>
          ) : (
            <div className="app-field">
              <span className="app-field-label">{L("让哪个 agent 当 superagent", "Which agent")}</span>
              <div className="ws-computers">
                {mine.map((r) => {
                  // A superagent joins no project: one still in a project
                  // cannot be picked (the hub refuses it too).
                  const inProjects = r.st.agent.name === current?.name ? [] : projectsOf(r, projects).map((p) => p.title || p.name);
                  return (
                    <button key={r.st.agent.name} type="button" className={cn("ws-computer", pick === r.st.agent.name && "active", inProjects.length > 0 && "is-away")} onClick={() => setPick(r.st.agent.name)} disabled={busy || inProjects.length > 0}
                      title={inProjects.length ? L(E`所在项目：${inProjects.join("、")}`, E`Projects: ${inProjects.join(", ")}`) : undefined}>
                      <span className="ws-computer-name">{nodeName(r.st.agent, r.hub)}</span>
                      {r.st.agent.name === current?.name && <span className="ws-computer-sub">{L("现在是它", "Current")}</span>}
                      {inProjects.length > 0 && <span className="ws-computer-sub">{L(E`在 ${inProjects.length} 个项目里`, E`in projects: ${inProjects.length}`)}</span>}
                    </button>
                  );
                })}
              </div>
              {mine.some((r) => r.st.agent.name !== current?.name && projectsOf(r, projects).length > 0) && (
                <span className="app-small-note">{L("superagent 不加入任何项目。已在项目里的 agent，先把它移出项目，或者换一个。", "A superagent joins no project. For an agent that is in a project, remove it from the project first, or pick another.")}</span>
              )}
            </div>
          )
        )}
        <ErrorText error={error} />
        <div className="app-modal-actions">
          {current && <button type="button" className="app-btn app-btn-plain app-btn-danger-quiet" onClick={() => void remove()} disabled={busy} data-testid="superagent-remove">{L("不要 superagent 了", "Remove superagent")}</button>}
          {how === "link" && link ? (
            <span className="app-modal-hint sa-wait" data-testid="superagent-wait"><span className="app-spinner" />{L("等它加入，加入后会自动打开和它的对话", "Waiting for it to join; its chat opens then")}</span>
          ) : <span style={{ flex: 1 }} />}
          <button type="button" className="app-btn" onClick={close} disabled={busy}>{L("取消", "Cancel")}</button>
          {how !== "link" && <button type="submit" className="app-btn app-btn-primary" disabled={busy || !ready}>
            {busy ? <><span className="app-spinner" />{L("正在配…", "Setting up…")}</> : how === "new" ? L(E`开一个 ${SHROOM}`, E`Start ${SHROOM}`) : L("就用它", "Use it")}
          </button>}
        </div>
      </form>
    </Modal>
  );
}

/** How long until an approval lapses, said briefly. */
function leftOf(expires: string, now: number): string {
  const ms = new Date(expires).getTime() - now;
  if (ms <= 0) return L("已过期", "expired");
  const h = Math.floor(ms / 3_600_000);
  if (h >= 1) return L(E`${h} 小时内有效`, E`${h}h left`);
  return L(E`${Math.max(1, Math.round(ms / 60_000))} 分钟内有效`, E`${Math.max(1, Math.round(ms / 60_000))}m left`);
}

/** Whether an action_grant approval asks for keyboard and mouse (its
 *  title says so; the grant, when listed, says exactly). */
function wantsControl(a: Approval, grants?: ActionGrant[]): boolean {
  const g = grants?.find((x) => x.approval_id === a.id);
  if (g) return (g.requested || []).includes("remote.desktop.control");
  return !/profile|browser/i.test(a.what) && /操作|keyboard|control/i.test(a.what);
}

/** What an agent may do right now, above its chat's composer: on which
 *  computer (or which page it may export), until when, and 收回. */
export function GrantStrip({ hubId, agent, name }: { hubId: string; agent: string; name?: string }) {
  const s = useSuperagent(hubId);
  const [busy, setBusy] = useState<string | null>(null);
  const [error, setError] = useState<unknown>(null);
  const items = (s?.grants || []).filter((g) => g.agent === agent && g.state === "active");
  if (!items.length) return null;
  const now = Date.now();
  const revoke = async (g: ActionGrant) => {
    setBusy(g.id);
    setError(null);
    try {
      await appApi.revokeActionGrant(hubId, g.id);
      await refreshSuperagent(hubId);
    } catch (e) {
      setError(e);
    } finally {
      setBusy(null);
    }
  };
  return (
    <div className="sa-approvals" data-testid="action-grants">
      {items.map((g) => {
        const control = g.permissions.includes("remote.desktop.control");
        const page = g.target.kind === "page";
        const ssh = g.target.resource?.provider === "server.ssh";
        const browser = g.target.resource?.provider === "browser";
        const browserControl = g.permissions.includes("browser.control" satisfies BrowserActionPermission);
        const browserRun = g.permissions.includes("browser.run");
        const manage = g.permissions.includes("server.ssh.manage");
        const what = g.target_name || g.target.id;
        const left = g.expires_at ? Math.max(0, Math.round((new Date(g.expires_at).getTime() - now) / 60_000)) : 0;
        return (
          <div className="sa-approval sa-grant" key={g.id}>
            {page ? <FileDown className="sa-approval-icon sa-grant-icon" /> : <Monitor className="sa-approval-icon sa-grant-icon" />}
            <div className="sa-approval-text">
              <div className="sa-approval-what">
                {page
                  ? L(E`${name || agent} 可以导出「${what}」`, E`${name || agent} may export "${what}"`)
                  : browser
                  ? browserControl
                    ? L(E`${name || agent} 可以操作浏览器 profile ${what}。操作会显示在你的屏幕上，你随时可以收回授权`, E`${name || agent} may control browser profile ${what}. Actions appear on your screen, and you can revoke access at any time`)
                    : browserRun
                      ? g.permissions.includes("browser.view")
                        ? L(E`${name || agent} 可以在 ${what} 上查看状态与运行结果，并运行主人批准的脚本`, E`${name || agent} may view status and run results, and run owner-approved scripts on ${what}`)
                        : L(E`${name || agent} 可以在 ${what} 上运行主人批准的脚本`, E`${name || agent} may run owner-approved scripts on ${what}`)
                      : L(E`${name || agent} 可以查看 ${what} 的状态与运行结果`, E`${name || agent} may view status and run results in ${what}`)
                  : ssh
                  ? manage
                    ? L(E`${name || agent} 可以读取并管理 ${what} 的服务与容器`, E`${name || agent} may inspect and manage services and containers on ${what}`)
                    : L(E`${name || agent} 可以读取 ${what} 的状态与日志`, E`${name || agent} may read status and logs on ${what}`)
                  : control
                  ? L(E`${name || agent} 可以看并操作 ${what} 的屏幕`, E`${name || agent} may see and use ${what}'s screen`)
                  : L(E`${name || agent} 可以看 ${what} 的屏幕`, E`${name || agent} may see ${what}'s screen`)}
              </div>
              <div className="sa-approval-meta">{left > 0 ? L(E`还剩 ${left} 分钟`, E`${left} min left`) : L("快到期了", "Ending soon")}</div>
            </div>
            <div className="sa-approval-actions">
              <button type="button" className="app-btn app-btn-small" disabled={!!busy} onClick={() => void revoke(g)}>
                {busy === g.id ? <span className="app-spinner" /> : null}{L("收回", "Revoke")}
              </button>
            </div>
          </div>
        );
      })}
      <ErrorText error={error} />
    </div>
  );
}

/** What an agent waits on you for, above its chat's composer (your
 *  superagent's requests, a coordinator asking for a computer): what, why,
 *  and 同意 / 不同意. */
function automationRequestSummary(input: Record<string, unknown>): string {
  return [input.to ? L(E`发给 ${input.to}`, E`To ${input.to}`) : input.workflow ? L(E`工作流 ${input.workflow}`, E`Workflow ${input.workflow}`) : "",
    input.cron ? `${input.cron} (${input.tz || "UTC"})` : "",
    input.starts_at !== undefined ? (input.starts_at ? L(E`开始 ${input.starts_at}`, E`Starts ${input.starts_at}`) : L("清除开始限制", "No start bound")) : "",
    input.ends_at !== undefined ? (input.ends_at ? L(E`结束 ${input.ends_at}`, E`Ends ${input.ends_at}`) : L("清除结束限制", "No end bound")) : "",
    input.once === true ? L("只跑一次", "Run once") : input.once === false ? L("按计划重复执行", "Repeat on schedule") : "",
    input.enabled === false ? L("暂停", "Pause") : input.enabled === true ? L("启用", "Enable") : "",
    input.skip_if_busy === true ? L("忙碌时跳过", "Skip while busy") : input.skip_if_busy === false ? L("忙碌时也发送", "Send while busy") : "",
    input.webhook === false ? L("关闭 Webhook", "Disable webhook") : ""].filter(Boolean).join(" · ");
}
function automationRequestContent(a: Approval): string {
  const input = a.payload?.input as Record<string, unknown> | undefined;
  if (a.kind === "wake" && typeof input?.note === "string") return input.note;
  return typeof input?.body === "string" ? input.body : input?.inputs ? JSON.stringify(input.inputs, null, 2) : "";
}

function invitationWhat(a: Approval, grants?: ActionGrant[]): string {
  const grant = grants?.find(g => g.approval_id === a.id);
  if (a.kind === "action_grant" && grant?.target.resource?.provider === "browser") {
    const profile = grant.target.resource.name || grant.target.resource.id;
    const permissions = grant.requested || [];
    const minutes = /，(\d+) 分钟$/.exec(a.what)?.[1];
    const ttl = minutes ? L(E`，${minutes} 分钟`, E`, for ${minutes} minutes`) : "";
    if (permissions.includes("browser.control")) return L(E`操作浏览器配置「${profile}」`, E`Control browser profile “${profile}”`) + (grant.hosts?.length ? L(E`，限定网站：${grant.hosts.join("、")}`, E`, limited to: ${grant.hosts.join(", ")}`) : "") + ttl;
    if (permissions.includes("browser.run")) return (permissions.includes("browser.view")
      ? L(E`在「${profile}」上查看状态与运行结果，并运行主人批准的脚本`, E`View status and run results, and run owner-approved scripts in “${profile}”`)
      : L(E`运行「${profile}」中主人批准的脚本`, E`Run owner-approved scripts in “${profile}”`)) + ttl;
    return L(E`查看「${profile}」的状态与运行结果`, E`View status and run results in “${profile}”`) + ttl;
  }
  if (a.kind === "project_automation") {
    const action = String(a.payload?.action || "update");
    const input = a.payload?.input as Record<string, unknown> | undefined;
    const name = String(input?.name || a.payload?.task_name || a.payload?.id || L("定时任务", "scheduled task"));
    const project = String(a.payload?.project || "");
    const verb = action === "create" ? L("创建", "Create") : action === "delete" ? L("删除", "Delete") : L("修改", "Update");
    return L(E`${verb}项目「${project}」的定时任务「${name}」`, E`${verb} “${name}” in project “${project}”`);
  }
  if (a.kind === "secret_request") {
    const name = String(a.payload?.name || "");
    return L(E`使用密钥「${name}」，请你填入它的值`, E`use secret “${name}”: enter its value`);
  }
  if (a.kind === "secret_command") {
    const names = Array.isArray(a.payload?.names) ? (a.payload.names as string[]) : [];
    const command = String(a.payload?.command || "");
    return L(E`用密钥「${names.join("、")}」运行 ${command}`, E`run ${command} with secret “${names.join(", ")}”`);
  }
  if (a.kind !== "project_invite") return a.what;
  const project = String(a.payload?.project_title || a.payload?.project || "");
  const name = String(a.payload?.display_name || L("新 agent", "a new agent"));
  return L(E`邀请「${name}」加入项目「${project}」`, E`Invite ${name} to project “${project}”`);
}

/** An agent asks you to type a secret: the value goes to this App's own
 *  backend, which encrypts it for the agent's computer; the workspace and
 *  the agent never see it in the clear. You may narrow the commands it is
 *  for. The field is emptied as soon as it is sent. */
function SecretRequestCard({ hubId, a, who, now, denying, denyError, onDeny, onDone }: {
  hubId: string; a: Approval; who: string; now: number; denying: boolean; denyError?: unknown; onDeny: () => void; onDone: () => void;
}) {
  const [value, setValue] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>(null);
  const [off, setOff] = useState<string[]>([]);
  const asked = Array.isArray(a.payload?.commands) ? (a.payload.commands as string[]) : [];
  const commands = asked.filter((c) => !off.includes(c));
  const fingerprint = typeof a.payload?.fingerprint === "string" ? a.payload.fingerprint : "";
  const ready = !!value && commands.length > 0 && !busy && !denying;
  const save = async () => {
    if (!ready) return;
    setBusy(true);
    setError(null);
    try {
      await appApi.enterSecret(hubId, { approval_id: a.id, value, commands: off.length ? commands : undefined });
      setValue("");
      onDone();
    } catch (e) {
      setError(e);
    } finally {
      setBusy(false);
    }
  };
  return <div className="sa-approval" data-testid="secret-request">
    <KeyRound className="sa-approval-icon" />
    <div className="sa-approval-text">
      <div className="sa-approval-what">{L(E`${who} 想：`, E`${who} wants to: `)}{invitationWhat(a)}</div>
      {a.reason && <div className="sa-approval-why">{a.reason}</div>}
      {asked.length > 1 ? <fieldset className="sa-approval-hosts">
        <legend>{L("只能用于这些命令", "Only for these commands")}</legend>
        {asked.map((c) => <label key={c}>
          <input type="checkbox" checked={!off.includes(c)} disabled={busy}
            onChange={(e) => { const on = e.currentTarget.checked; setOff((x) => (on ? x.filter((v) => v !== c) : [...x, c])); }} />
          <span>{c}</span>
        </label>)}
      </fieldset> : <div className="sa-approval-why">{L(E`只能用于：${asked.join("、")}`, E`Only for: ${asked.join(", ")}`)}</div>}
      <form className="sa-secret-form" onSubmit={(e) => { e.preventDefault(); void save(); }}>
        <input className="app-input" type="password" autoComplete="off" spellCheck={false} value={value} disabled={busy}
          onChange={(e) => setValue(e.currentTarget.value)} data-testid="secret-value"
          aria-label={L("密钥的值", "The secret’s value")} placeholder={L("粘贴或输入密钥的值", "Paste or type the value")} />
      </form>
      <div className="sa-approval-meta">{L(E`在这台电脑上加密后，只发往 ${who} 所在的电脑：工作区看不到它，${who} 也读不到原文。`, E`Encrypted on this computer for ${who}’s computer only: the workspace cannot see it, and ${who} cannot read it.`)}</div>
      <div className="sa-approval-meta" title={fingerprint ? L(E`接收密钥指纹 ${fingerprint}`, E`Receiving key fingerprint ${fingerprint}`) : undefined}>{leftOf(a.expires_at, now)}</div>
      {!!(error || denyError) && <ErrorText error={error || denyError} />}
    </div>
    <div className="sa-approval-actions">
      <button type="button" className="app-btn app-btn-small" disabled={busy || denying} onClick={onDeny}>{L("不同意", "Deny")}</button>
      <button type="button" className="app-btn app-btn-small app-btn-primary" disabled={!ready} onClick={() => void save()} data-testid="secret-save">
        {busy ? <span className="app-spinner" /> : null}{L("加密保存", "Encrypt and save")}
      </button>
    </div>
  </div>;
}

export function ApprovalStrip({ hubId, agent, name }: { hubId: string; agent: string; name?: string }) {
  const s = useSuperagent(hubId);
  // Each request on its own: deciding one leaves the others to click
  // (a slow workspace used to grey them all out until it answered). One
  // decided goes at once; the list is read again behind.
  const [busy, setBusy] = useState<Set<string>>(() => new Set());
  const [done, setDone] = useState<Set<string>>(() => new Set());
  const [errors, setErrors] = useState<Record<string, unknown>>({});
  const [excludedHosts, setExcludedHosts] = useState<Record<string, string[]>>({});
  const items = (s?.approvals || []).filter((a) => a.agent === agent && a.status === "pending" && !done.has(a.id));
  const who = name || (s?.state?.agent?.name === agent ? SHROOM : agent);
  if (!items.length) return null;
  const now = Date.now();
  const mark = (set: Dispatch<SetStateAction<Set<string>>>, id: string, on: boolean) =>
    set((x) => { const n = new Set(x); if (on) n.add(id); else n.delete(id); return n; });
  const decide = async (a: Approval, ok: boolean, narrow?: { permissions?: string[]; hosts?: string[]; remember?: boolean }) => {
    mark(setBusy, a.id, true);
    setErrors(({ [a.id]: _, ...rest }) => rest);
    try {
      await appApi.decideApproval(hubId, a.id, ok, narrow);
      mark(setDone, a.id, true);
      void refreshSuperagent(hubId).catch(() => undefined);
    } catch (e) {
      setErrors((x) => ({ ...x, [a.id]: e }));
    } finally {
      mark(setBusy, a.id, false);
    }
  };
  return (
    <div className="sa-approvals" data-testid="approvals">
      {items.map((a) => {
        if (a.kind === "secret_request") {
          return <SecretRequestCard key={a.id} hubId={hubId} a={a} who={who} now={now} denying={busy.has(a.id)} denyError={errors[a.id]}
            onDeny={() => void decide(a, false)}
            onDone={() => { mark(setDone, a.id, true); void refreshSuperagent(hubId).catch(() => undefined); }} />;
        }
        const grant = s?.grants?.find(g => g.approval_id === a.id);
        const control = a.kind === "action_grant" && (a.payload?.browser_control === true
          || grant?.requested?.includes("browser.control") || /这个 profile 登录的所有网站/.test(a.what));
        const scoped = grant?.hosts ?? [];
        const excluded = excludedHosts[a.id] ?? [];
        const hosts = scoped.filter(host => !excluded.includes(host));
        const canApprove = !busy.has(a.id) && (!control || (!!grant && (!scoped.length || !!hosts.length)));
        return <div className="sa-approval" key={a.id}>
          <ShieldQuestion className="sa-approval-icon" />
          <div className="sa-approval-text">
            <div className="sa-approval-what">{L(E`${who} 想：`, E`${who} wants to: `)}{invitationWhat(a, s?.grants)}</div>
            {a.kind === "wake" && <div className="sa-approval-why">{L("仅批准这条便条和时间安排。它作为成员自己的唤醒送达，页脚会注明设置者。", "Approve this note and schedule only. It is delivered as the member's own wakeup; the footer identifies who set it up.")}</div>}
            {a.kind === "project_automation" && <div className="sa-approval-why">{L("仅批准这一次变更，不会打开项目的长期权限。任务归项目主人所有。", "Approve this change only; ongoing coordinator access stays unchanged. The task belongs to the project owner.")}</div>}
            {a.kind === "project_automation" && !!a.payload?.input && <div className="sa-approval-why">{automationRequestSummary(a.payload.input as Record<string, unknown>)}</div>}
            {(a.kind === "project_automation" || a.kind === "wake") && automationRequestContent(a) && <details className="sa-approval-why"><summary>{L("查看任务内容", "Review task content")}</summary><pre className="sa-approval-content">{automationRequestContent(a)}</pre></details>}
            {a.kind === "secret_command" && <div className="sa-approval-why">{L("这条命令不在这个密钥允许的命令里。同意前想一想：它能把密钥发到哪里。", "This command is not one the secret is allowed for. Before you allow it, think about where it could send the secret.")}</div>}
            {a.kind === "project_invite" && <div className="sa-approval-why">{L("仅这一次邀请：链接 24 小时有效，只能用一次。新 agent 归项目主人所有，只作为普通会话加入。", "This invitation only: the link lasts 24 hours and works once. The new agent belongs to the project owner and joins as an ordinary conversation.")}</div>}
            {control && <div className="sa-approval-why">
              {grant && grant.target.resource?.kind !== "agent" && (
                <div><strong>{scoped.length ? L(E`agent 只能在所选网站（${hosts.join("、")}）中看到并使用这个配置的登录状态。`, E`The agent can use this profile’s sign-ins only on the selected sites (${hosts.join(", ")}).`) : L("这个配置里可能有你的登录状态，agent 能看到并操作这些网站。", "This profile may have sites you’re signed in to. The agent can see and interact with those sites.")}</strong></div>
              )}
              <div>{L("操作会显示在你的屏幕上，你随时可以停止。", "Actions appear on your screen. You can stop control at any time.")}</div>
              {grant && (scoped.length ? <fieldset className="sa-approval-hosts">
                <legend>{L("允许访问的域名", "Allowed domains")}</legend>
                {scoped.map(host => <label key={host}>
                  <input type="checkbox" checked={hosts.includes(host)} disabled={busy.has(a.id)}
                    onChange={e => {
                      const next = e.currentTarget.checked ? excluded.filter(value => value !== host) : [...excluded, host];
                      setExcludedHosts(old => ({ ...old, [a.id]: next }));
                    }} />
                  <span>{host}</span>
                </label>)}
              </fieldset> : <div>{L("不限域名", "No domain restriction")}</div>)}
            </div>}
            {a.reason && <div className="sa-approval-why">{a.reason}</div>}
            <div className="sa-approval-meta">{leftOf(a.expires_at, now)}</div>
            {!!errors[a.id] && <ErrorText error={errors[a.id]} />}
          </div>
          <div className="sa-approval-actions">
            <button type="button" className="app-btn app-btn-small" disabled={busy.has(a.id)} onClick={() => void decide(a, false)}>{L("不同意", "Deny")}</button>
            {a.kind === "action_grant" && wantsControl(a, s?.grants) && (
              <button type="button" className="app-btn app-btn-small" disabled={busy.has(a.id)} onClick={() => void decide(a, true, { permissions: ["remote.desktop.view"] })}
                title={L("只让它看屏幕，不能用键盘和鼠标", "Let it see the screen only, without keyboard or mouse")}>{L("只让它看", "View only")}</button>
            )}
            {a.kind === "secret_command" ? <>
              <button type="button" className="app-btn app-btn-small" disabled={busy.has(a.id)} onClick={() => void decide(a, true)}
                data-testid="secret-command-once">{L("仅这一次", "Just this once")}</button>
              <button type="button" className="app-btn app-btn-small app-btn-primary" disabled={busy.has(a.id)} onClick={() => void decide(a, true, { remember: true })}
                data-testid="secret-command-always">{busy.has(a.id) ? <span className="app-spinner" /> : null}{L("一直允许", "Always allow")}</button>
            </> : <button type="button" className="app-btn app-btn-small app-btn-primary" disabled={!canApprove} onClick={() => void decide(a, true, excluded.length ? { hosts } : undefined)}>
              {busy.has(a.id) ? <span className="app-spinner" /> : null}{L("同意", "Approve")}
            </button>}
          </div>
        </div>;
      })}
    </div>
  );
}
