import { useCallback, useEffect, useRef, useState } from "react";
import { Copy, KeyRound, Pencil, Plus, RefreshCw, Trash2 } from "lucide-react";
import type { Project, ProjectSecret, ProjectSecretAgent, ProjectSecretsView } from "@/api";
import { appApi, errorMessage, type HubOverview } from "@/appapi";
import { useContextMenu } from "@/app/ContextMenu";
import { copyText } from "@/app/copy";
import { ConfirmDialog, ErrorText, Modal } from "@/app/dialogs";
import { nodeName } from "@/app/nodes";
import { Avatar } from "@/app/persona";
import { L, E } from "@/lib/i18n";
import { cn, timeAgo } from "@/lib/utils";

const NAME = /^[A-Za-z_][A-Za-z0-9_.-]{0,63}$/;
const stateLabel = (s: ProjectSecret) => s.needs_value ? L("要重新填", "Enter it again") : ({
  pending: L("等你填", "Waiting for its value"), active: L("能用", "Usable"), denied: L("已拒绝", "Denied"), revoked: L("已撤销", "Revoked"), expired: L("已过期", "Expired"),
})[s.state];
const stateTone = (s: ProjectSecret) => s.needs_value || s.state === "pending" ? "is-warn" : s.state === "active" ? "is-on" : "is-off";
const copyLabel = (a: ProjectSecretAgent) => ({
  received: L("已拿到", "Has it"), waiting: L("等它的电脑来取", "Waiting for its computer"), to_send: L("马上发给它", "Being sent"),
  no_key: L("它的电脑还没准备好", "Its computer is not ready yet"), confirm: L("等你允许", "Needs your approval"),
})[a.state];
const commandsOf = (text: string) => [...new Set(text.split(/[\s,，、]+/).map((c) => c.trim().toLowerCase()).filter(Boolean))];

type Entry = { kind: "new" } | { kind: "value"; secret: ProjectSecret } | { kind: "edit"; secret: ProjectSecret };

/** The project's secrets (the project page's 密钥 tab): each is entered once
 *  by the project's owner and used by its conversations, which never see the
 *  value. One row per secret; a click opens it: what it may be used for,
 *  which conversations have it, a new value, revoking. Values are typed here
 *  and sealed by this computer; none is ever read back. */
export function ProjectSecrets({ hubId, project, hub }: { hubId: string; project: Project; hub?: HubOverview }) {
  const [data, setData] = useState<ProjectSecretsView | null>(null);
  const [error, setError] = useState<unknown>(null);
  const [openName, setOpenName] = useState("");
  const [entry, setEntry] = useState<Entry | null>(null);
  const [revoking, setRevoking] = useState<ProjectSecret | null>(null);
  const [busy, setBusy] = useState("");
  const [actionError, setActionError] = useState<unknown>(null);
  const menu = useContextMenu();
  const ticket = useRef(0);
  const refresh = useCallback(async (signal?: AbortSignal) => {
    const mine = ++ticket.current;
    try {
      const d = await appApi.projectSecrets(hubId, project.name, signal);
      if (mine === ticket.current) { setData(d); setError(null); }
    } catch (e) { if (!signal?.aborted && mine === ticket.current) setError(e); }
  }, [hubId, project.name]);
  useEffect(() => {
    const controller = new AbortController();
    void refresh(controller.signal);
    const t = window.setInterval(() => void refresh(controller.signal), 8000);
    return () => { controller.abort(); window.clearInterval(t); };
  }, [refresh]);
  // Every change answers with the list as it is now; an older poll must not
  // put the previous one back.
  const change = async (what: string, run: () => Promise<ProjectSecretsView>) => {
    setBusy(what); setActionError(null);
    try { const d = await run(); ++ticket.current; setData(d); return true; } catch (e) { setActionError(e); return false; } finally { setBusy(""); }
  };

  const agentOf = (name: string) => hub?.overview?.agents?.find((x) => x.agent.name === name)?.agent || project.members.find((m) => m.name === name)?.agent;
  const label = (name: string) => { const a = agentOf(name); return a ? nodeName(a, hub) : name; };
  const ownerOf = (name: string) => data?.members.find((m) => m.agent === name);
  const manage = !!data?.can_manage && !project.archived;
  const secrets = data?.secrets || [];
  const detail = secrets.find((s) => s.name === openName);
  const start = (e: Entry) => { setActionError(null); setOpenName(""); setEntry(e); };
  const revoke = (s: ProjectSecret) => { setActionError(null); setOpenName(""); setRevoking(s); };
  const live = (s: ProjectSecret) => s.state === "active";

  return <div className="project-skills" data-testid="project-secrets">
    <section className="app-group">
      <div className="app-group-title">
        <span className="name">{L("密钥", "Secrets")}{secrets.length > 0 && <span className="app-group-note"> · {secrets.length}</span>}</span>
        {manage && <button type="button" className="app-group-action" onClick={() => start({ kind: "new" })} data-testid="project-secret-add"><Plus />{L("添加密钥", "Add secret")}</button>}
      </div>
      <p className="app-small-note project-skill-intro">{L("填一次，这个项目里的会话都能用它跑命令，但看不到它的值。值在这台电脑上加密后，只发往各个会话所在的电脑，工作区看不到。", "Enter it once and this project's conversations can run commands with it, without seeing its value. The value is encrypted on this computer for each conversation's computer only; the workspace cannot see it.")}</p>
      {!!error && <ErrorText error={error} onRetry={() => void refresh()} />}
      {data && !data.supported ? <div className="app-list"><div className="app-empty-note" data-testid="project-secrets-old">{L("你的工作区版本有点旧，还不支持项目密钥。到「设置 › 工作区」升级后再来。", "This workspace runs an older version without project secrets. Upgrade it in Settings › Workspaces, then come back.")}</div></div> : <div className="app-list">
        {!data ? !error && <div className="app-empty-note">{L("正在读取…", "Loading…")}</div>
          : !secrets.length ? <div className="app-empty-note">{manage ? L("还没有密钥。点「添加密钥」先填好，或者等会话需要时来问你。", "No secrets yet. Click Add secret to enter one now, or wait until a conversation asks you for one.") : L("还没有密钥。", "No secrets yet.")}</div>
            : secrets.map((s) => {
              const got = s.agents.filter((a) => a.state === "received").length, ask = s.agents.filter((a) => a.state === "confirm").length;
              return <button type="button" key={s.name} className={cn("app-row project-skill-row", !live(s) && s.state !== "pending" && "is-off")} data-testid={`project-secret-${s.name}`}
                onClick={() => { setActionError(null); setOpenName(s.name); }}
                onContextMenu={(e) => menu.open(e, [
                  { label: L("查看", "View details"), icon: KeyRound, onSelect: () => { setActionError(null); setOpenName(s.name); } },
                  { label: L("换新值", "Enter a new value"), icon: RefreshCw, disabled: !manage || s.state === "pending", onSelect: () => start({ kind: "value", secret: s }) },
                  "sep",
                  { label: L("复制名字", "Copy name"), icon: Copy, onSelect: () => void copyText(s.name) },
                  { label: L("撤销", "Revoke"), icon: Trash2, danger: true, disabled: !live(s) && s.state !== "pending", onSelect: () => revoke(s) },
                ])}>
                <span className="app-row-icon"><KeyRound strokeWidth={1.75} /></span>
                <span className="app-row-main">
                  <span className="app-row-title mono">{s.name}</span>
                  <span className="app-row-sub">{[s.reason, L(E`只能用于 ${s.commands.join("、")}`, E`Only for ${s.commands.join(", ")}`)].filter(Boolean).join(" · ")}</span>
                </span>
                <span className="project-skill-tags">
                  {live(s) && ask > 0 && !s.needs_value ? <span className="project-skill-state is-warn">{L(E`${ask} 个会话等你允许`, E`${ask} need your approval`)}</span>
                    : <span className={cn("project-skill-state", stateTone(s))}>{stateLabel(s)}</span>}
                  {live(s) && !s.needs_value && <span className="project-skill-count">{L(E`${got}/${s.agents.length} 个会话已拿到`, E`${got} of ${s.agents.length} conversations have it`)}</span>}
                </span>
                <span className="app-chev">›</span>
              </button>;
            })}
      </div>}
      {data?.supported && !data.can_manage && <p className="app-small-note">{L(E`只有 ${data.owner || L("项目主人", "the project owner")} 能填写和修改；你可以撤销。`, E`Only ${data.owner || L("项目主人", "the project owner")} can enter and change them; you can revoke them.`)}</p>}
    </section>
    {menu.element}

    <Modal open={!!detail} onOpenChange={(v) => { if (!v) setOpenName(""); }} title={detail?.name || L("密钥", "Secrets")} wide className="project-secret-dialog">
      {detail && <div className="project-skill-detail" data-testid="project-secret-detail">
        <div className="project-skill-head">
          <span className={cn("project-skill-state", stateTone(detail))}>{stateLabel(detail)}</span>
          {detail.reason && <p className="project-skill-summary">{detail.reason}</p>}
          <p className="app-small-note">{L("只能用于这些命令", "Only for these commands")} · <span className="mono">{detail.commands.join(L("、", ", "))}</span></p>
          {detail.expires_at && <p className="app-small-note">{L("有效到", "Valid until")} {new Date(detail.expires_at).toLocaleString()}</p>}
        </div>
        {(manage || live(detail) || detail.state === "pending") && <div className="project-skill-actions">
          {manage && detail.state !== "pending" && <button type="button" className={cn("app-btn", (detail.needs_value || !live(detail)) && "app-btn-primary")} onClick={() => start({ kind: "value", secret: detail })} data-testid="project-secret-value"><RefreshCw />{L("换新值", "Enter a new value")}</button>}
          {manage && live(detail) && <button type="button" className="app-btn" onClick={() => start({ kind: "edit", secret: detail })} data-testid="project-secret-edit"><Pencil />{L("修改用途", "Edit its use")}</button>}
          {(live(detail) || detail.state === "pending") && <button type="button" className="app-btn app-btn-quiet app-btn-danger-quiet" onClick={() => revoke(detail)} data-testid="project-secret-revoke"><Trash2 />{L("撤销", "Revoke")}</button>}
        </div>}
        {detail.state === "pending" && <p className="app-small-note">{L(E`${label(detail.requested_by || "")} 在等你填它的值：在和它的聊天里，或项目的「待你处理」里填。`, E`${label(detail.requested_by || "")} is waiting for its value: enter it in your chat with it, or under what needs you in the project.`)}</p>}
        {detail.needs_value && <p className="app-small-note">{L("项目换了主人，原来的值打不开了，请重新填一次。", "The project has another owner now and the old value cannot be opened. Enter it again.")}</p>}
        {live(detail) && !detail.needs_value && manage && !detail.readable && <p className="app-small-note">{L("这台电脑还打不开这个值，所以不能从这里发给新的会话。打开一次填过它的那台电脑上的 myco，或者在这里换个新值。", "This computer cannot open the value yet, so it cannot send it to new conversations. Open myco once on the computer it was entered on, or enter a new value here.")}</p>}
        {live(detail) && detail.agents.length > 0 && <>
          <div className="project-skill-section-title">{L("谁能用", "Who can use it")}</div>
          <div className="app-list">
            {detail.agents.map((a) => {
              const agent = agentOf(a.agent), member = ownerOf(a.agent);
              return <div key={a.agent} className="app-row project-skill-computer" data-testid={`project-secret-agent-${a.agent}`}>
                {agent ? <Avatar agent={agent} size={24} /> : <span className="app-row-icon"><KeyRound strokeWidth={1.75} /></span>}
                <span className="app-row-main">
                  <span className="app-row-title">{label(a.agent)}</span>
                  <span className="app-row-sub">{a.state === "confirm" ? a.key_changed ? L("它的接收密钥变了：确认是重装过，再允许", "Its receiving key changed: allow it only if it was set up again") : L(E`${member?.owner || L("别人", "Someone else")} 的会话，要你允许才给`, E`${member?.owner || L("别人", "Someone else")}'s conversation: it gets this only if you allow it`)
                    : a.last_used_at ? L(E`上次用于 ${a.last_used || ""} · ${timeAgo(a.last_used_at, Date.now())}`, E`Last used for ${a.last_used || ""} · ${timeAgo(a.last_used_at, Date.now())}`) : L("还没用过", "Not used yet")}</span>
                </span>
                {a.state === "confirm" && manage
                  ? <button type="button" className="app-btn app-btn-small" disabled={!!busy || !detail.readable} onClick={() => void change(a.agent, () => appApi.sendProjectSecret(hubId, project.name, detail.name, [a.agent]))} data-testid="project-secret-allow">{busy === a.agent ? <span className="app-spinner" /> : null}{L("允许", "Allow")}</button>
                  : <span className={cn("project-skill-state", a.state === "received" ? "is-on" : a.state === "confirm" ? "is-warn" : "is-draft")}>{copyLabel(a)}</span>}
              </div>;
            })}
          </div>
          <p className="app-small-note">{L("你自己的会话加入项目后会自动拿到（这台电脑上的 myco 开着时，大约一分钟）。离开项目就不能再用。", "Your own conversations get it on joining the project (within about a minute while myco is open here), and cannot use it after leaving.")}</p>
        </>}
        {!!actionError && !entry && !revoking && <ErrorText error={actionError} />}
      </div>}
    </Modal>

    <SecretEntry entry={entry} data={data} label={label} busy={busy === "save"} error={entry ? actionError : null} onClose={() => { setEntry(null); setActionError(null); }}
      onSave={async (name, input) => {
        const ok = await change("save", () => entry?.kind === "edit" ? appApi.editProjectSecret(hubId, project.name, name, { commands: input.commands, reason: input.reason })
          : appApi.enterProjectSecret(hubId, project.name, { name, ...input }));
        if (ok) { setEntry(null); setOpenName(name); }
      }} />
    <ConfirmDialog open={!!revoking} onOpenChange={(v) => { if (!v && !busy) { setRevoking(null); setActionError(null); } }} title={L(E`撤销 ${revoking?.name || ""}？`, E`Revoke ${revoking?.name || ""}?`)}
      description={L("项目里的会话马上不能再用它，它们的电脑会删掉存着的值。", "The project's conversations can no longer use it, and their computers delete the value they keep.")}
      consequences={L("要让这个值彻底失效，还要到发放它的网站上作废。", "To make the value itself useless, also cancel it where it was issued.")}
      confirmLabel={L("撤销", "Revoke")} busy={busy === "revoke"} error={revoking && actionError ? errorMessage(actionError) : undefined}
      onConfirm={() => { const s = revoking; if (s) void change("revoke", () => appApi.revokeProjectSecret(hubId, project.name, s.name)).then((ok) => { if (ok) setRevoking(null); }); }} />
  </div>;
}

type EntryInput = { value: string; commands?: string[]; reason?: string; ttl_seconds?: number; agents?: string[] };

/** Typing a secret: a new one, a new value for one, or what one may be used
 *  for. The typed value is dropped as soon as it is sent, saved or not. */
function SecretEntry({ entry, data, label, busy, error, onClose, onSave }: {
  entry: Entry | null; data: ProjectSecretsView | null; label: (agent: string) => string; busy: boolean; error: unknown;
  onClose: () => void; onSave: (name: string, input: EntryInput) => Promise<void>;
}) {
  const [name, setName] = useState(""); const [value, setValue] = useState(""); const [commands, setCommands] = useState(""); const [reason, setReason] = useState("");
  const [ttl, setTTL] = useState(0); const [others, setOthers] = useState<string[]>([]); const [problem, setProblem] = useState("");
  const secret = entry && entry.kind !== "new" ? entry.secret : undefined;
  useEffect(() => {
    setName(secret?.name || ""); setValue(""); setCommands(secret?.commands.join(" ") || ""); setReason(secret?.reason || ""); setTTL(0); setOthers([]); setProblem("");
  }, [entry]); // eslint-disable-line react-hooks/exhaustive-deps
  const kind = entry?.kind || "new";
  const guests = kind === "new" ? (data?.members || []).filter((m) => !m.mine && m.recipient) : [];
  const save = () => {
    const list = commandsOf(commands);
    if (kind === "new" && !NAME.test(name)) return setProblem(L("名称只能用字母、数字和 _ . -，以字母或 _ 开头，比如 GITHUB_TOKEN。", "Use letters, digits and _ . -, starting with a letter or _, such as GITHUB_TOKEN."));
    if (kind === "new" && data?.secrets.some((s) => s.name === name && s.state === "active")) return setProblem(L("这个项目已经有同名的密钥。要换值，点开它再换。", "This project already has a secret with this name. Open it to enter a new value."));
    if (kind !== "edit" && !value) return setProblem(L("请填写密钥的值。", "Enter the value."));
    if (kind !== "value" && !list.length) return setProblem(L("请写明它能用于哪些命令，比如 gh。", "Name the commands it may be used for, such as gh."));
    setProblem("");
    const typed = value;
    setValue("");
    void onSave(name, { value: typed, ...(kind !== "value" && { commands: list, reason: reason.trim() }), ...(kind !== "edit" && ttl > 0 && { ttl_seconds: ttl }), ...(others.length > 0 && { agents: others }) });
  };
  const title = kind === "new" ? L("添加密钥", "Add a secret") : kind === "value" ? L(E`给 ${name} 换新值`, E`New value for ${name}`) : L(E`修改 ${name} 的用途`, E`Edit what ${name} is for`);
  return <Modal open={!!entry} onOpenChange={(v) => { if (!v && !busy) onClose(); }} title={title} className="project-secret-entry-dialog">
    <form className="project-skill-editor" data-testid="project-secret-form" onSubmit={(e) => { e.preventDefault(); save(); }}>
      {kind === "new" && <label className="app-field">
        <span className="app-field-label">{L("名称", "Name")}</span>
        <input className="app-input mono" aria-label={L("名称", "Name")} value={name} maxLength={64} placeholder="GITHUB_TOKEN" autoFocus spellCheck={false} autoCapitalize="off" onChange={(e) => { setName(e.target.value.trim()); setProblem(""); }} />
        <span className="app-field-hint">{L("会话按这个名字用它，也是命令里的环境变量名。", "Conversations use it by this name, which is also its environment variable.")}</span>
      </label>}
      {kind !== "edit" && <label className="app-field">
        <span className="app-field-label">{L("密钥的值", "Value")}</span>
        <input className="app-input" type="password" autoComplete="off" autoCorrect="off" autoCapitalize="off" spellCheck={false} data-1p-ignore data-lpignore="true" aria-label={L("密钥的值", "Value")} value={value} disabled={busy}
          autoFocus={kind === "value"} placeholder={L("粘贴或输入密钥的值", "Paste or type the value")} onChange={(e) => { setValue(e.target.value); setProblem(""); }} data-testid="project-secret-input" />
        <span className="app-field-hint">{kind === "value" ? L("已经能用它的会话会自动换成新值。", "Conversations that may use it get the new value by themselves.") : L("保存后谁都看不到它，包括你。", "Once saved nobody can read it back, including you.")}</span>
      </label>}
      {kind !== "value" && <>
        <label className="app-field">
          <span className="app-field-label">{L("只能用于这些命令", "Only for these commands")}</span>
          <input className="app-input mono" aria-label={L("只能用于这些命令", "Only for these commands")} value={commands} placeholder="gh curl" autoFocus={kind === "edit"} spellCheck={false} autoCapitalize="off" onChange={(e) => { setCommands(e.target.value); setProblem(""); }} />
          <span className="app-field-hint">{L("用空格隔开。会话想用在别的命令上时，会先来问你。", "Separated by spaces. A conversation asks you before using it with any other command.")}</span>
        </label>
        <label className="app-field">
          <span className="app-field-label">{L("用来做什么", "What it is for")}<span className="app-field-optional">{L("（可选）", " (optional)")}</span></span>
          <input className="app-input" aria-label={L("用来做什么", "What it is for")} value={reason} maxLength={200} placeholder={L("比如：发布到 GitHub", "For example: publish to GitHub")} onChange={(e) => setReason(e.target.value)} />
        </label>
      </>}
      {kind !== "edit" && <label className="app-field">
        <span className="app-field-label">{L("有效期", "Valid for")}</span>
        <select className="app-select-field" value={ttl} onChange={(e) => setTTL(Number(e.target.value))} aria-label={L("有效期", "Valid for")}>
          <option value={0}>{kind === "value" && secret?.state === "active" && secret.expires_at ? L("到期时间不变", "Keep the current end date") : L("一直有效", "No end")}</option><option value={86400}>{L("1 天", "1 day")}</option><option value={604800}>{L("7 天", "7 days")}</option><option value={2592000}>{L("30 天", "30 days")}</option>
        </select>
      </label>}
      {guests.length > 0 && <div className="app-field">
        <span className="app-field-label">{L("别人的会话也给吗", "Other people's conversations")}</span>
        <div className="project-skill-members">{guests.map((m) => <label className="app-check-line" key={m.agent}>
          <input type="checkbox" checked={others.includes(m.agent)} onChange={(e) => { const on = e.target.checked; setOthers((old) => on ? [...old, m.agent] : old.filter((x) => x !== m.agent)); }} />{L(E`${label(m.agent)}（${m.owner || ""} 的）`, E`${label(m.agent)} (${m.owner || ""}'s)`)}</label>)}</div>
        <span className="app-field-hint">{L("不勾就不给，以后也能再允许。你自己的会话都会拿到。", "Left out, they do not get it; you can allow them later. All your own conversations get it.")}</span>
      </div>}
      {problem && <p className="app-error-text">{problem}</p>}
      {!!error && <><ErrorText error={error} />{kind !== "edit" && <p className="app-small-note">{L("没有保存成功的话，值要重新填一次。", "If it was not saved, enter the value again.")}</p>}</>}
      <div className="app-modal-actions">
        <button className="app-btn" type="button" onClick={onClose} disabled={busy}>{L("取消", "Cancel")}</button>
        <button className="app-btn app-btn-primary" type="submit" disabled={busy} data-testid="project-secret-save">{busy ? L("正在加密保存…", "Encrypting and saving…") : kind === "new" ? L("添加密钥", "Add secret") : L("保存", "Save")}</button>
      </div>
    </form>
  </Modal>;
}
