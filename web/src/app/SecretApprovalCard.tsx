import { useEffect, useRef, useState } from "react";
import { Check, CircleHelp, KeyRound, X } from "lucide-react";
import type { Approval, Secret } from "@/api";
import { appApi, ApiError } from "@/appapi";
import { refreshSuperagent } from "@/app/Superagent";
import { E, L, locale } from "@/lib/i18n";
import { cn } from "@/lib/utils";

export const isSecretApproval = (a: Approval) => a.kind === "secret_request" || a.kind === "project_secret_request" || a.kind === "secret_command";
const strings = (value: unknown): string[] => Array.isArray(value) ? value.filter((v): v is string => typeof v === "string") : [];
const time = (value: string) => new Date(value).toLocaleTimeString(locale(), { hour: "2-digit", minute: "2-digit", hour12: false });

/** Only approval/secret metadata is read here. Completed requests stay in the
 * timeline, including after reopening; no value is kept in history or storage. */
export function useSecretApprovals(hub: string, agent: string, enabled: boolean) {
  const key = `${hub}/${agent}`;
  const [state, setState] = useState<{ key: string; items: Approval[]; secrets: Secret[]; loading: boolean; error: boolean }>({ key, items: [], secrets: [], loading: true, error: false });
  const revision = useRef(0);
  const reload = useRef<() => Promise<Approval[] | undefined>>(async () => undefined);
  useEffect(() => {
    if (!enabled) return;
    let live = true;
    let active: AbortController | undefined;
    const load = async (force = false) => {
      if (active && !force) return;
      active?.abort();
      const controller = new AbortController();
      active = controller;
      const ticket = ++revision.current;
      try {
        // Empty status means all on the real Hub, not the string "all".
        const metadata = appApi.secrets(hub, controller.signal).catch(() => undefined);
        const response = await appApi.approvals(hub, "", controller.signal);
        if (live && !controller.signal.aborted && ticket === revision.current) setState((old) => ({ key,
          items: response.approvals.filter((a) => a.agent === agent && isSecretApproval(a)),
          secrets: old.key === key ? old.secrets : [], loading: false, error: false }));
        const secrets = await metadata;
        if (secrets && live && !controller.signal.aborted && ticket === revision.current) setState((old) => ({ ...old, secrets: secrets.secrets }));
        if (live && !controller.signal.aborted && ticket === revision.current) return response.approvals;
      } catch (e) {
        if (live && !controller.signal.aborted && ticket === revision.current) setState((old) => ({ ...old, key,
          items: old.key === key ? old.items : [], secrets: old.key === key ? old.secrets : [], loading: false,
          error: !(e instanceof ApiError && e.status === 404) }));
      } finally { if (active === controller) active = undefined; }
    };
    setState({ key, items: [], secrets: [], loading: true, error: false });
    reload.current = () => { setState((old) => ({ ...old, loading: true, error: false })); return load(true); };
    void load();
    const timer = window.setInterval(() => void load(), 5000);
    const focus = () => void load();
    window.addEventListener("focus", focus);
    return () => { live = false; active?.abort(); window.clearInterval(timer); window.removeEventListener("focus", focus); };
  }, [hub, agent, enabled, key]);
  const handled = (approval: Approval, commands?: string[]) => {
    ++revision.current; // An older poll cannot put a completed request back.
    setState((old) => old.key !== key ? old : { ...old, items: old.items.map((a) => a.id === approval.id ? approval : a),
      secrets: commands ? [...old.secrets.filter((s) => s.approval_id !== approval.id), { id: String(approval.payload?.secret_id), approval_id: approval.id, commands } as Secret] : old.secrets });
    reload.current();
    void refreshSuperagent(hub);
  };
  const current = state.key === key && enabled ? state : { items: [], secrets: [], loading: enabled, error: false };
  return { ...current, handled, retry: () => reload.current() };
}

export function SecretApprovalCard({ hubId, approval: a, secret, who, now, onHandled, onCheck }: {
  hubId: string; approval: Approval; secret?: Secret; who: string; now: number;
  onHandled: (a: Approval, commands?: string[]) => void; onCheck: () => Promise<Approval | undefined>;
}) {
  const [value, setValue] = useState("");
  const [off, setOff] = useState<string[]>([]);
  const [busy, setBusy] = useState<"save" | "deny" | "once" | "always" | "check">();
  const [error, setError] = useState(false);
  const [uncertain, setUncertain] = useState(false);
  const locked = useRef(false);
  const alive = useRef(true);
  useEffect(() => { alive.current = true; return () => { alive.current = false; }; }, []);
  // An agent asks for itself or for its project; its own request can be
  // answered for a project it is in, so nobody there asks again.
  const forProject = a.kind === "project_secret_request";
  const request = a.kind === "secret_request" || forProject;
  const [projects, setProjects] = useState<{ name: string; title: string }[]>([]);
  const [share, setShare] = useState("");
  const asked = strings(a.payload?.commands);
  const commands = asked.filter((c) => !off.includes(c));
  const command = String(a.payload?.command || "");
  const names = request ? [String(a.payload?.name || "")] : strings(a.payload?.names);
  const expired = a.status === "expired" || a.status === "pending" && Date.parse(a.expires_at) <= now;
  const pending = a.status === "pending" && !expired;
  const sharable = a.kind === "secret_request" && pending;
  const name = names[0];
  useEffect(() => {
    if (!sharable) return;
    const controller = new AbortController();
    appApi.secretShareOptions(hubId, a.agent, name, controller.signal).then((x) => { if (!controller.signal.aborted) setProjects(x.projects); }).catch(() => { /* an older app or workspace: only for itself */ });
    return () => controller.abort();
  }, [hubId, a.agent, name, sharable]);
  const titled = (p: { name: string; title: string }) => p.title || p.name;
  const payloadProject = String(a.payload?.project_title || a.payload?.project_name || a.payload?.project || "");
  const picked = projects.find((p) => p.name === share);
  const project = forProject ? payloadProject : picked ? titled(picked) : "";
  const done = a.status === "done";
  const working = !!busy || a.status === "executing";
  const ready = pending && !working && !uncertain;
  const fingerprint = typeof a.payload?.fingerprint === "string" ? a.payload.fingerprint : "";

  async function submit(action: "save" | "deny" | "once" | "always") {
    if (!ready || locked.current || action === "save" && (!value || !commands.length)) return;
    locked.current = true;
    setBusy(action); setError(false);
    // Clear before awaiting. A failed request never restores the typed value.
    const entered = value;
    setValue("");
    try {
      const result = action === "save"
        ? await appApi.enterSecret(hubId, { approval_id: a.id, value: entered, commands: off.length ? commands : undefined, project: picked?.name })
        : await appApi.decideApproval(hubId, a.id, action !== "deny", action === "always" ? { remember: true } : undefined, undefined, 30_000);
      if (alive.current) onHandled(result, action === "save" ? commands : undefined);
    } catch (e) {
      if (alive.current) {
        setError(true);
        setUncertain(!(e instanceof ApiError) || e.status === 0 || e.status >= 500);
        void onCheck(); // Verify the outcome, never automatically repeat a write.
      }
    } finally {
      locked.current = false;
      if (alive.current) setBusy(undefined);
    }
  }
  const outcome = done ? request
    ? <>{L("已保存", "Saved")}{project && <> · {L(E`项目「${project}」的会话都能用`, E`usable by all of project “${project}”`)}</>}{secret && <> · {L(E`只能用于：${secret.commands.join("、")}`, E`Only for: ${secret.commands.join(", ")}`)}</>}</>
    : <>{L("已允许", "Allowed")} <code>{command}</code></>
    : expired ? L("已过期", "Expired") : a.status === "withdrew" ? L("已撤回", "Withdrawn") : L("已拒绝", "Denied");
  return <div className="conv-ask secret-message" data-secret-approval={a.id}>
    <section className={cn("ask secret-ask", pending && "is-live", !pending && a.status !== "executing" && "is-answered")} data-testid={request ? "secret-request" : "secret-command"} aria-busy={working}>
      <div className="ask-head"><CircleHelp className="ask-icon" /><span className="ask-title">{done || !pending && a.status !== "executing" ? L("问过你", "Asked you") : L("需要你决定", "Needs your decision")}</span>
        <time className="ask-time" dateTime={a.created_at}>{time(a.created_at)}</time></div>
      <div className="ask-question">{request
        ? <>{L(E`${who} 想：`, E`${who} wants to: `)}{forProject ? L(E`给项目「${project}」用密钥「${name}」，请你填入它的值`, E`use secret “${name}” for project “${project}”: enter its value`) : L(E`使用密钥「${name}」，请你填入它的值`, E`use secret “${name}”: enter its value`)}</>
        : <>{L(E`${who} 想：`, E`${who} wants to: `)}{L(E`用密钥「${names.join("、")}」运行 ${command}`, E`run ${command} with secret “${names.join(", ")}”`)}</>}
      </div>
      {a.reason && <p className="secret-note">{a.reason}</p>}
      {request && pending && <fieldset className="secret-commands" disabled={!ready}><legend>{L("只能用于这些命令", "Only for these commands")}</legend>
        {asked.map((c) => <label key={c} className="secret-command-option"><input type="checkbox" checked={!off.includes(c)} onChange={(e) => { const checked = e.currentTarget.checked; setOff((old) => checked ? old.filter((x) => x !== c) : [...old, c]); }} /><span>{c}</span></label>)}
      </fieldset>}
      {!request && pending && <p className="secret-note">{L("这条命令不在这个密钥允许的命令里。同意前想一想：它能把密钥发到哪里。", "This command is not one the secret is allowed for. Before you allow it, think about where it could send the secret.")}{payloadProject && <> {L(E`「总是允许」对项目「${payloadProject}」里能用这个密钥的会话都生效。`, E`“Always allow” covers every conversation in project “${payloadProject}” that may use the secret.`)}</>}</p>}
      {pending && <form className="secret-entry" onSubmit={(e) => { e.preventDefault(); void submit(request ? "save" : "once"); }}>
        {projects.length > 0 && <label className="secret-share"><span>{L("谁能用", "Who can use it")}</span>
          <select className="app-select-field" value={share} disabled={!ready} onChange={(e) => setShare(e.target.value)} data-testid="secret-share">
            <option value="">{L(E`只有 ${who}`, E`Only ${who}`)}</option>
            {projects.map((p) => <option key={p.name} value={p.name}>{L(E`项目「${titled(p)}」的会话都能用`, E`All of project “${titled(p)}”`)}</option>)}
          </select></label>}
        {request && <><input className="app-input" type="password" autoComplete="off" autoCorrect="off" autoCapitalize="off" spellCheck={false} data-1p-ignore data-lpignore="true" value={value} disabled={!ready}
          onChange={(e) => setValue(e.currentTarget.value)} data-testid="secret-value" aria-label={L("密钥的值", "The secret’s value")} placeholder={L("粘贴或输入密钥的值", "Paste or type the value")} />
          <p className="secret-note" title={fingerprint ? L(E`接收密钥指纹 ${fingerprint}`, E`Receiving key fingerprint ${fingerprint}`) : undefined}><KeyRound aria-hidden />{project ? L("填一次，你在这个项目里的会话都能用；别人的会话要你在项目的「密钥」页允许。在这台电脑上加密后才发给它们的电脑：工作区看不到它，会话也读不到原文。", "Enter it once for all your conversations in this project; other people's need your approval on the project's Secrets page. Encrypted on this computer for their computers only: the workspace cannot see it, and conversations cannot read it.") : L(E`在这台电脑上加密后，只发往 ${who} 所在的电脑：工作区看不到它，${who} 也读不到原文。`, E`Encrypted on this computer for ${who}’s computer only: the workspace cannot see it, and ${who} cannot read it.`)}</p></>}
        <div className="secret-actions"><span className="secret-status" role="status">{working ? <><span className="app-spinner" />{busy === "save" ? L("正在加密保存…", "Encrypting and saving…") : busy === "check" ? L("正在确认…", "Checking…") : L("正在处理…", "Processing…")}</> : uncertain ? L("结果尚未确认，请先检查状态。", "The outcome is not confirmed. Check its status first.") : !commands.length && request ? L("至少选择一个命令", "Choose at least one command") : null}</span>
          <button type="button" className="app-btn app-btn-small" disabled={!ready} onClick={() => void submit("deny")}>{L("拒绝", "Deny")}</button>
          {request ? <button type="submit" className="app-btn app-btn-small" disabled={!ready || !value || !commands.length} data-testid="secret-save">{L("保存", "Save")}</button> : <>
            <button type="submit" className="app-btn app-btn-small" disabled={!ready} data-testid="secret-command-once">{L("仅这一次", "Just this once")}</button>
            <button type="button" className="app-btn app-btn-small" disabled={!ready} onClick={() => void submit("always")} data-testid="secret-command-always">{L("总是允许", "Always allow")}</button></>}
        </div>
      </form>}
      {a.status === "executing" && <div className="secret-status" role="status"><span className="app-spinner" />{L("正在处理…", "Processing…")}</div>}
      {!pending && a.status !== "executing" && <div className="ask-answer" role="status">{done ? <Check /> : <X />}<span className="ask-answer-text">{outcome}</span>{a.decided_at && <time className="ask-time" dateTime={a.decided_at}>{time(a.decided_at)}</time>}</div>}
      {error && pending && <div className="ask-error" role="alert">{request ? L("未能确认操作结果。请检查状态后再试，密钥需要重新输入。", "Could not confirm the outcome. Check the status before trying again; enter the secret again if needed.") : L("结果尚未确认，请先检查状态。", "The outcome is not confirmed. Check its status first.")} <button type="button" className="app-kv-link" disabled={working} onClick={() => { setBusy("check"); void onCheck().then((result) => { if (alive.current && result?.status === "pending") setUncertain(false); }).finally(() => { if (alive.current) setBusy(undefined); }); }}>{L("检查状态", "Check status")}</button></div>}
    </section>
  </div>;
}
