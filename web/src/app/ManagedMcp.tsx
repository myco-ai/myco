import { useEffect, useRef, useState, type FormEvent } from "react";
import { Plus } from "lucide-react";
import { appApi, ApiError, type HubOverview } from "@/appapi";
import type { Machine } from "@/api";
import { Modal } from "@/app/dialogs";
import { machinesOfHub } from "@/app/nodes";
import { E, L } from "@/lib/i18n";
import { isLoopbackHostname, mcpPresets, mcpServiceURL, mcpOAuthCallbackURL, type ManagedMcpServer, type McpAuth, type McpActionResult, type McpConnection, type McpServers, type McpStatus, type McpTransport, type ProjectMcpSettings } from "@/lib/managedMcp";

export type McpConnectionAction = { kind: "login" | "key"; machine: Machine; server: ManagedMcpServer };
const blank = (): ManagedMcpServer => ({ name: "", title: "", transport: "http", auth: "none", enabled: true });
const isDefinition = (entry: ProjectMcpSettings[string]): entry is ManagedMcpServer => "transport" in entry;

export function ownsMcpMachine(viewer: HubOverview["me"], machine: Machine): boolean {
  const member = viewer?.member;
  return member
    ? machine.owner_id === member.id || (!machine.owner_id && member.role === "owner")
    : Boolean(viewer?.admin);
}

export function statusOf(machine: Machine, server: ManagedMcpServer, statuses: McpConnection[]): McpStatus {
  if (!machine.online) return "unreachable";
  return statuses.find((entry) => entry.name === server.name)?.status ?? "unreachable";
}

export function statusLabel(status: McpStatus): string {
  switch (status) {
    case "ok": return L("已连接", "Connected");
    case "needs_sign_in": return L("需要登录", "Needs sign-in");
    case "needs_key": return L("需要密钥", "Needs a key");
    case "expired": return L("授权已过期", "Sign-in expired");
    case "unreachable": return L("无法连接", "Unreachable");
  }
}

export function useManagedMcp(hub: HubOverview, project?: string, localNodes: string[] = []) {
  const [data, setData] = useState<McpServers>();
  const [settings, setSettings] = useState<ProjectMcpSettings>({});
  const [statuses, setStatuses] = useState<Record<string, McpConnection[]>>({});
  const [tests, setTests] = useState<Record<string, McpActionResult>>({});
  const [generation, refresh] = useState(0);
  const [problem, setProblem] = useState<"old" | "load">();
  const [notice, setNotice] = useState("");
  const [pending, setPending] = useState(false);
  const [action, setAction] = useState<McpConnectionAction>();
  const manageWorkspace = Boolean(hub.me?.can_manage || hub.me?.admin);
  const machines = machinesOfHub(hub).filter((machine) =>
    !machine.legacy && machine.os !== "cloud" && (manageWorkspace || ownsMcpMachine(hub.me, machine)));
  const hasDefinitions = data !== undefined && problem === undefined;
  const onlineMachines = machines.filter((machine) => machine.online && machine.node).map(({ id }) => id).sort().join(" ");
  const local = (machine: Machine) => Boolean(machine.node && localNodes.includes(machine.node));

  useEffect(() => {
    const controller = new AbortController();
    const load = async () => {
      try {
        const servers = await appApi.mcpServers(hub.id, controller.signal);
        const projectSettings = project ? await appApi.projectMcp(hub.id, project, controller.signal) : {};
        if (!controller.signal.aborted) {
          setData(servers);
          setSettings(projectSettings);
          setProblem(undefined);
        }
      } catch (error) {
        if (!controller.signal.aborted) setProblem(error instanceof ApiError && error.status === 404 ? "old" : "load");
      }
    };
    void load();
    return () => controller.abort();
  }, [hub.id, project, generation]);

  useEffect(() => {
    if (!hasDefinitions) return;
    const controller = new AbortController();
    const ids = onlineMachines ? onlineMachines.split(" ") : [];
    let revision = 0;
    const load = async () => {
      const request = ++revision;
      const rows = await Promise.all(ids.map(async (id) => {
        try {
          const response = await appApi.machineMcp(hub.id, id, controller.signal);
          return [id, response.servers ?? []] as const;
        } catch {
          return [id, []] as const;
        }
      }));
      if (!controller.signal.aborted && request === revision) setStatuses(Object.fromEntries(rows));
    };
    void load();
    const reload = () => void load();
    window.addEventListener("focus", reload);
    const poll = window.setInterval(reload, 30_000);
    return () => {
      window.clearInterval(poll);
      controller.abort();
      window.removeEventListener("focus", reload);
    };
  }, [hub.id, project, onlineMachines, hasDefinitions, generation]);

  async function setProjectEntry(name: string, entry: ProjectMcpSettings[string]) {
    if (!project) return;
    const current = await appApi.projectMcp(hub.id, project);
    const updated = await appApi.putProjectMcp(hub.id, project, { ...current, [name]: entry });
    setSettings(updated);
  }

  async function save(server: ManagedMcpServer) {
    if (project) await setProjectEntry(server.name, server);
    else await appApi.putMcpServer(hub.id, server);
    refresh((previous) => previous + 1);
  }

  async function toggle(server: ManagedMcpServer) {
    setPending(true);
    setNotice("");
    try {
      const enabled = !(settings[server.name]?.enabled ?? server.enabled ?? true);
      const definition = settings[server.name];
      const entry = definition && isDefinition(definition) ? { ...definition, enabled } : { enabled };
      await setProjectEntry(server.name, entry);
    } catch {
      setNotice(L("保存连接器设置失败。", "Could not save connector settings."));
    } finally {
      setPending(false);
    }
  }

  async function test(server: ManagedMcpServer, machine: Machine) {
    setPending(true);
    setNotice("");
    try {
      const result = await appApi.machineMcpAction(hub.id, machine.id, { name: server.name, project, action: "test" });
      if (result.status !== "ok") throw new Error("MCP test failed");
      setTests((previous) => ({ ...previous, [`${machine.id}/${server.name}`]: result }));
      const toolCount = result.tools_count ?? 0;
      const label = server.title || server.name;
      setNotice(L(E`${label} 已连接，可用工具 ${toolCount} 个。`, E`${label} connected. Tools available: ${toolCount}.`));
    } catch {
      setNotice(L("测试失败，请检查服务和这台电脑的连接。", "Test failed. Check the server and this computer’s connection."));
    } finally {
      setPending(false);
      refresh((previous) => previous + 1);
    }
  }

  const projectServers = Object.values(settings).filter(isDefinition);
  const servers = [...(data?.servers ?? []).filter((server) => !projectServers.some((entry) => entry.name === server.name)), ...projectServers];
  return { data, settings, statuses, tests, generation, refresh, problem, notice, pending, action, setAction, manageWorkspace, machines, local, servers, projectServers, save, toggle, test };
}

export function ManagedMcp({ hub, project, localNodes = [], readOnly = false, onManage }: {
  hub: HubOverview; project?: string; localNodes?: string[]; readOnly?: boolean; onManage?: () => void;
}) {
  const { data, statuses, problem, notice, pending, action, setAction, refresh, manageWorkspace, machines, local, servers, projectServers, settings, save, toggle, test } = useManagedMcp(hub, project, localNodes);
  const [adding, setAdding] = useState(false);
  if (problem === "old") return <div className="app-empty-note">{L("这个工作区需要升级才能使用连接器。", "This hub needs an upgrade to use Connectors.")}</div>;
  if (problem === "load") return <div className="app-setting-line">
    <span role="alert">{L("无法读取连接器设置。", "Could not load connector settings.")}</span>
    <button type="button" className="app-btn" onClick={() => refresh((previous) => previous + 1)}>{L("重试", "Retry")}</button>
  </div>;
  if (!data) return <div role="status" className="app-empty-note">{L("正在读取连接器设置…", "Loading connectors…")}</div>;

  return <section className="app-mcp" data-testid="managed-mcp">
    <div className="app-setting-line">
      <div className="titles">
        <h3>{project ? L("连接器", "Connectors") : hub.name}</h3>
        {project && <p>{L("选择此项目使用的工作区连接器，或添加项目专用连接器。", "Choose which workspace connectors this project uses or add a project-only connector.")}</p>}
      </div>
      {project && onManage && <button type="button" className="app-kv-link" onClick={onManage}>{L("管理连接器", "Manage connectors")}</button>}
      {!readOnly && (project || manageWorkspace) && <button type="button" className="app-btn" disabled={pending} onClick={() => setAdding(true)}><Plus />{L("添加连接器", "Add connector")}</button>}
    </div>
    {servers.length === 0 && <div className="app-empty-note">{L("还没有连接器。", "No connectors yet.")}</div>}
    {notice && <div role="status" className="app-small-note">{notice}</div>}
    {servers.map((server) => {
      const projectOnly = projectServers.includes(server);
      const enabled = settings[server.name]?.enabled ?? server.enabled ?? true;
      return <section className="app-setting-card app-mcp-server" key={server.name} data-testid={`mcp-server-${server.name}`}>
        <div className="app-setting-head">
          <div className="titles">
            <h3>{server.title || server.name}</h3>
            <p>{server.transport === "http" ? "HTTP" : "stdio"}{projectOnly && <> · {L("仅此项目", "Project only")}</>}</p>
          </div>
          {project && <button type="button" role="switch" aria-checked={enabled} aria-label={server.title || server.name}
            className={`app-switch${enabled ? " is-on" : ""}`} disabled={readOnly || pending}
            onClick={() => void toggle(server)}><span className="app-switch-knob" /></button>}
          {!project && !enabled && <span className="app-setting-tag">{L("已停用", "Disabled")}</span>}
        </div>
        {(!project || projectOnly) && <>
          {machines.length === 0 && <div className="app-small-note">{L("工作区里还没有可用的电脑。", "No computers are available in this workspace.")}</div>}
          {machines.map((machine) => {
            const status = statusOf(machine, server, statuses[machine.id] ?? []);
            const canConnect = machine.online && Boolean(machine.node) && ownsMcpMachine(hub.me, machine);
            return <div className="app-setting-line app-mcp-machine" key={machine.id} data-testid={`mcp-machine-${machine.id}`}>
              <div className="titles app-mcp-machine-summary">
                <b>{machine.name}</b>
                <span className="app-setting-tag" data-status={status}>{statusLabel(status)}</span>
              </div>
              <div className="app-mcp-actions">
                {server.auth === "oauth" && <button className="app-btn" type="button" disabled={pending || !canConnect}
                  onClick={() => setAction({ kind: "login", machine, server })}>{L("登录", "Sign in")}</button>}
                {(server.auth === "header" || server.auth === "env" || (server.auth === "oauth" && server.client_secret_required)) && <button className="app-btn" type="button" disabled={pending || !canConnect}
                  onClick={() => setAction({ kind: "key", machine, server })}>{L("填写密钥", "Enter key")}</button>}
                <button className="app-btn" type="button" disabled={pending || !canConnect} onClick={() => void test(server, machine)}>{L("测试", "Test")}</button>
              </div>
            </div>;
          })}
        </>}
      </section>;
    })}
    {adding && <AddMcpDialog names={servers.map(({ name }) => name)} allowStdio={manageWorkspace} onSave={save} onClose={() => setAdding(false)} />}
    {action && <McpConnectionDialog hub={hub.id} project={project} action={action} local={local(action.machine)}
      onClose={() => { setAction(undefined); refresh((previous) => previous + 1); }} />}
  </section>;
}

export function AddMcpDialog({ names, allowStdio, initial, inline = false, onSave, onClose }: {
  names: string[]; allowStdio: boolean; initial?: ManagedMcpServer; inline?: boolean; onSave: (server: ManagedMcpServer) => Promise<void>; onClose: () => void;
}) {
  const [choice, setChoice] = useState(initial?.preset ?? "");
  const [draft, setDraft] = useState(initial ?? blank());
  const [args, setArgs] = useState(initial?.args?.join("\n") ?? "");
  const [env, setEnv] = useState(initial?.env?.join("\n") ?? "");
  const [scopes, setScopes] = useState(initial?.oauth_scopes?.join(" ") ?? "");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const update = (fields: Partial<ManagedMcpServer>) => setDraft((previous) => ({ ...previous, ...fields }));
  const choose = (name: string) => {
    setChoice(name);
    const preset = mcpPresets.find((entry) => entry.name === name);
    setDraft(preset ?? blank());
    setScopes(preset?.oauth_scopes?.join(" ") ?? "");
    setArgs("");
    setEnv("");
    setError("");
  };
  async function submit(event: FormEvent) {
    event.preventDefault();
    const name = draft.name.trim();
    if (!/^[a-z][a-z0-9_-]{0,47}$/.test(name) || name === "myco" || names.includes(name)) {
      setError(L("请填写一个未被占用的名称。", "Enter a unique server name."));
      return;
    }
    const server = { ...draft, name, title: draft.title?.trim() || name };
    if (server.transport === "http") {
      server.url = server.url?.trim();
      if (!server.url || !mcpServiceURL(server.url)) {
        setError(L("请使用 HTTPS 地址，或本机的 HTTP 地址。", "Use an HTTPS URL or a local HTTP URL."));
        return;
      }
      if (server.auth === "header") server.header = server.header?.trim() || "Authorization";
    } else {
      if (!allowStdio || !server.command?.trim()) return;
      server.command = server.command.trim();
      server.args = args ? args.split(/\r?\n/) : [];
      if (server.auth === "env") {
        server.env = [...new Set(env.split(/\s+/).filter(Boolean))];
        if (!server.env.length || server.env.some((key) => !/^[A-Za-z_][A-Za-z0-9_]*$/.test(key))) {
          setError(L("请逐行填写有效的环境变量名。", "Enter valid environment variable names, one per line."));
          return;
        }
      }
    }
    if (server.auth === "oauth") {
      server.client_id = server.client_id?.trim() || undefined;
      server.oauth_redirect_uri = server.oauth_redirect_uri?.trim() || undefined;
      const requestedScopes = [...new Set(scopes.split(/\s+/).filter(Boolean))];
      server.oauth_scopes = requestedScopes.length ? requestedScopes : undefined;
      if ((server.client_id_required || server.client_secret_required) && !server.client_id) {
        setError(L("请填写 OAuth 客户端 ID。", "Enter the OAuth client ID."));
        return;
      }
      if ((server.oauth_redirect_uri || choice === "slack") && !mcpOAuthCallbackURL(server.oauth_redirect_uri ?? "")) {
        setError(L("请填写含端口和路径的本机 HTTP 回调地址。", "Enter a local HTTP callback URL with a port and path."));
        return;
      }
    }
    setBusy(true);
    setError("");
    try {
      await onSave(server);
      onClose();
    } catch {
      setError(L("无法添加连接器，请检查设置后重试。", "Could not add the connector. Check the settings and try again."));
      setBusy(false);
    }
  }
  const form = <form className="app-mcp-form" onSubmit={(event) => void submit(event)}>
      <label className="app-field"><span className="app-field-label">{L("预设", "Preset")}</span>
        <select className="app-input" value={choice} disabled={busy} onChange={(event) => choose(event.target.value)}>
          <option value="">{L("自定义", "Custom")}</option>
          {mcpPresets.map((preset) => <option key={preset.name} value={preset.name} disabled={names.includes(preset.name)}>{preset.name === "figma-desktop" ? L("Figma（桌面应用）", "Figma (desktop app)") : preset.title}</option>)}
        </select>
      </label>
      {choice ? <>
        <div className="app-small-note app-mcp-url">{draft.url}</div>
        {choice === "figma-desktop" && <p className="app-small-note">
          {L("在运行会话的电脑上打开 Figma 桌面应用和一个设计文件。切换到 Dev Mode，在右侧栏启用桌面 MCP 服务器。",
            "On the computer running the conversation, open a design file in the Figma desktop app. Switch to Dev Mode and enable the desktop MCP server in the right sidebar.")}
        </p>}
      </> : <>
        <label className="app-field"><span className="app-field-label">{L("服务名称", "Server name")}</span>
          <input className="app-input" required maxLength={48} placeholder="example-tool" value={draft.name} disabled={busy} onChange={(event) => update({ name: event.target.value })} />
        </label>
        <label className="app-field"><span className="app-field-label">{L("显示名称", "Display name")}</span>
          <input className="app-input" value={draft.title} disabled={busy} onChange={(event) => update({ title: event.target.value })} />
        </label>
        {allowStdio && <label className="app-field"><span className="app-field-label">{L("传输方式", "Transport")}</span>
          <select className="app-input" value={draft.transport} disabled={busy} onChange={(event) => setDraft({ ...blank(), name: draft.name, title: draft.title, transport: event.target.value as McpTransport })}>
            <option value="http">HTTP</option><option value="stdio">stdio</option>
          </select>
        </label>}
        {draft.transport === "http" ? <label className="app-field"><span className="app-field-label">{L("服务地址", "Server URL")}</span>
          <input className="app-input" required type="url" value={draft.url ?? ""} disabled={busy} onChange={(event) => update({ url: event.target.value })} />
        </label> : <>
          <p className="app-small-note">{L("此命令会以会话的权限在运行它的电脑上执行。", "This command runs with the conversation’s permissions on its computer.")}</p>
          <label className="app-field"><span className="app-field-label">{L("命令", "Command")}</span>
            <input className="app-input" required disabled={busy} value={draft.command ?? ""} onChange={(event) => update({ command: event.target.value })} />
          </label>
          <label className="app-field"><span className="app-field-label">{L("参数（每行一个）", "Arguments (one per line)")}</span>
            <textarea className="app-input" rows={2} disabled={busy} value={args} onChange={(event) => setArgs(event.target.value)} />
          </label>
        </>}
        <label className="app-field"><span className="app-field-label">{L("认证方式", "Authentication")}</span>
          <select className="app-input" value={draft.auth} disabled={busy} onChange={(event) => update({ auth: event.target.value as McpAuth, header: undefined, client_id: undefined, client_secret_required: undefined, oauth_redirect_uri: undefined })}>
            <option value="none">{L("无需认证", "None")}</option>
            {draft.transport === "http" ? <><option value="oauth">OAuth</option><option value="header">{L("请求头密钥", "Header key")}</option></> :
              <option value="env">{L("环境变量密钥", "Environment keys")}</option>}
          </select>
        </label>
        {draft.auth === "header" && <label className="app-field"><span className="app-field-label">{L("请求头名称", "Header name")}</span>
          <input className="app-input" placeholder="Authorization" disabled={busy} value={draft.header ?? ""} onChange={(event) => update({ header: event.target.value })} />
        </label>}
        {draft.auth === "env" && <label className="app-field"><span className="app-field-label">{L("变量名（每行一个）", "Variable names (one per line)")}</span>
          <textarea className="app-input" rows={2} disabled={busy} value={env} onChange={(event) => setEnv(event.target.value)} />
        </label>}
      </>}
      {draft.auth === "oauth" && (!choice || choice === "slack") && <>
        {choice === "slack" && <p className="app-small-note">
          {L("使用 Slack 内部应用或 Marketplace 应用。请填写该应用中已注册的本机回调地址。添加后，在运行会话的各台电脑上填写客户端密钥，再登录。",
            "Use an internal Slack app or a Marketplace app. Enter its registered local callback URL. After adding the connector, enter the client secret on each computer running a conversation, then sign in.")}
        </p>}
        <label className="app-field"><span className="app-field-label">{L("OAuth 客户端 ID", "OAuth client ID")}</span>
          <input className="app-input" required={draft.client_id_required || draft.client_secret_required} disabled={busy}
            value={draft.client_id ?? ""} onChange={(event) => update({ client_id: event.target.value })} />
        </label>
        <label className="app-field"><span className="app-field-label">{L("OAuth 回调地址", "OAuth callback URL")}</span>
          <input className="app-input" required={choice === "slack"} type="url" disabled={busy}
            value={draft.oauth_redirect_uri ?? ""} onChange={(event) => update({ oauth_redirect_uri: event.target.value })} />
        </label>
        <label className="app-field"><span className="app-field-label">{L("OAuth 权限范围（以空格分隔）", "OAuth scopes (space-separated)")}</span>
          <input className="app-input" disabled={busy} value={scopes} onChange={(event) => setScopes(event.target.value)} />
        </label>
        {!choice && <label className="app-setting-line">
          <span>{L("需要 OAuth 客户端密钥", "Requires an OAuth client secret")}</span>
          <input type="checkbox" checked={Boolean(draft.client_secret_required)} disabled={busy}
            onChange={(event) => update({ client_secret_required: event.target.checked || undefined })} />
        </label>}
      </>}
      {error && <div role="alert" className="app-error-text">{error}</div>}
      <div className="app-modal-actions">
        <button type="button" className="app-btn" disabled={busy} onClick={onClose}>{L("取消", "Cancel")}</button>
        <button type="submit" className="app-btn app-btn-primary" disabled={busy}>{busy ? L("正在保存…", "Saving…") : L("连接", "Connect")}</button>
      </div>
    </form>;
  return inline ? form : <Modal open onOpenChange={(open) => !open && !busy && onClose()} title={L("添加连接器", "Add connector")}>{form}</Modal>;
}

export function McpConnectionDialog({ hub, project, action, local, onClose }: {
  hub: string; project?: string; action: McpConnectionAction; local: boolean; onClose: () => void;
}) {
  const { server, machine, kind } = action;
  const [login, setLogin] = useState<McpActionResult>();
  const [callback, setCallback] = useState("");
  const [values, setValues] = useState<Record<string, string>>({});
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const alive = useRef(true);
  useEffect(() => { alive.current = true; return () => { alive.current = false; }; }, []);
  const oauth = server.auth === "oauth";
  const names = oauth ? ["client_secret"] : server.auth === "env" ? [...new Set(server.env)] : [server.header || "Authorization"];
  const keyCommand = `myco mcp login ${server.name}${project ? ` --project ${project}` : ""} --file -`;

  function pastedCallback() {
    try {
      const url = new URL(callback.trim());
      if (url.protocol !== "http:" || !isLoopbackHostname(url.hostname) ||
          url.username || url.password || url.hash || !url.searchParams.has("state")) return;
      if (login?.redirect_uri) {
        const expected = new URL(login.redirect_uri);
        if (url.origin !== expected.origin || url.pathname !== expected.pathname) return;
      }
      return callback.trim();
    } catch { /* An incomplete address is corrected in the form. */ }
  }

  async function openBrowser(attempt: McpActionResult) {
    const url = new URL(attempt.authorization_url ?? "");
    if (url.username || url.password ||
        (url.protocol !== "https:" && !(url.protocol === "http:" && isLoopbackHostname(url.hostname)))) {
      throw new Error("Invalid authorization URL");
    }
    await appApi.openUrl(url.href);
  }

  async function submit(event: FormEvent) {
    event.preventDefault();
    if (kind === "key" && !local) return;
    setBusy(true);
    setError("");
    try {
      if (kind === "key") {
        await appApi.setLocalMcpKey(hub, machine.id, {
          name: server.name, project,
          ...(oauth ? { client_secret: values.client_secret } :
            server.auth === "header" ? { header_value: values[names[0]] } : { env_values: values }),
        });
        await appApi.machineMcpAction(hub, machine.id, { name: server.name, project, action: "status" }).catch(() => undefined);
        if (alive.current) onClose();
      } else if (!login) {
        const attempt = await appApi.machineMcpAction(hub, machine.id, { name: server.name, project, action: "login" });
        if (!attempt.flow_id || !attempt.authorization_url) throw new Error("MCP login did not return an authorization flow");
        if (!alive.current) return;
        setLogin(attempt);
        await openBrowser(attempt);
      } else if (!local) {
        const address = pastedCallback();
        if (!address) {
          setError(L("请粘贴浏览器地址栏中的完整回调地址。", "Paste the full callback address from the browser’s address bar."));
          return;
        }
        const result = await appApi.machineMcpAction(hub, machine.id, { name: server.name, project, action: "complete", flow_id: login.flow_id, redirect: address });
        if (result.status !== "ok") throw new Error("MCP sign-in failed");
        if (alive.current) onClose();
      } else {
        onClose();
      }
    } catch {
      if (alive.current) setError(kind === "key" ? L("未能保存密钥，请重试。", "Could not save the key. Try again.") :
        L("登录未完成，请重试。", "Sign-in did not finish. Try again."));
    } finally {
      if (alive.current) setBusy(false);
    }
  }

  return <Modal open onOpenChange={(open) => !open && !busy && onClose()}
    title={kind === "key" ? L("填写密钥", "Enter key") : L("登录连接器", "Sign in to connector")}
    description={<>{server.title || server.name} · {machine.name}</>}>
    <form className="app-mcp-form" onSubmit={(event) => void submit(event)}>
      {kind === "key" && !local ? (
        <p>{L(E`请在 ${machine.name} 上的 App 中填写密钥，或在那台电脑上运行 ${keyCommand}。`, E`Enter the key in the App on ${machine.name}, or run ${keyCommand} on that computer.`)}</p>
      ) : kind === "key" ? <>
        <p className="app-small-note">{L("密钥保存在运行会话的这台电脑上。", "Keys are stored on the computer running the conversation.")}</p>
        {names.map((name) => <label className="app-field" key={name}><span className="app-field-label">{oauth ? L("OAuth 客户端密钥", "OAuth client secret") : name}</span>
          <input type="password" required className="app-input" disabled={busy} autoComplete="off" value={values[name] ?? ""}
            placeholder={server.preset === "github" ? "Bearer …" : undefined}
            onChange={(event) => setValues((previous) => ({ ...previous, [name]: event.target.value }))} />
        </label>)}
      </> : !login ? <p>{L("在浏览器中打开授权页面并登录。", "Open the authorization page in your browser and sign in.")}</p> : local ?
        <p>{L("请在浏览器中完成授权，然后返回这里。", "Complete authorization in your browser, then return here.")}</p> : <>
          <p>{L("在浏览器中授权后，最后的页面可能打不开。请复制浏览器地址栏中的完整地址并粘贴到这里。", "After authorizing in your browser, the final page may not load. Copy the full address from the browser’s address bar and paste it here.")}</p>
          <label className="app-field"><span className="app-field-label">{L("完整回调地址", "Full callback address")}</span>
            <input type="url" className="app-input" required disabled={busy} autoComplete="off" spellCheck={false}
              placeholder="http://127.0.0.1:…/oauth/callback" value={callback} onChange={(event) => setCallback(event.target.value)} />
          </label>
        </>}
      {error && <div role="alert" className="app-error-text">{error}</div>}
      <div className="app-modal-actions">
        {login && <button type="button" className="app-btn" disabled={busy} onClick={() => void openBrowser(login).catch(() => setError(L("无法打开浏览器。", "Could not open the browser.")))}>{L("再次打开浏览器", "Open browser again")}</button>}
        <button type="button" className="app-btn" disabled={busy} onClick={onClose}>{L("取消", "Cancel")}</button>
        {(kind !== "key" || local) && <button type="submit" className="app-btn app-btn-primary" disabled={busy}>{kind === "key" ? L("保存", "Save") :
          !login ? L("打开浏览器", "Open browser") : local ? L("完成", "Done") : L("完成登录", "Finish sign-in")}</button>}
      </div>
    </form>
  </Modal>;
}
