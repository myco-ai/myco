import { useEffect, useMemo, useState } from "react";
import { MoreHorizontal } from "lucide-react";
import { appApi, ApiError, type HubOverview } from "@/appapi";
import { AddMcpDialog, McpConnectionDialog, ownsMcpMachine, statusLabel, statusOf, useManagedMcp } from "@/app/ManagedMcp";
import { ConfirmDialog, ErrorText, Modal } from "@/app/dialogs";
import { PageHero, SectionHead } from "@/app/PageHero";
import { useNavSub } from "@/app/nav";
import { useContextMenu } from "@/app/ContextMenu";
import { E, L } from "@/lib/i18n";
import { mcpPresets, type ManagedMcpServer, type ProjectMcpSettings } from "@/lib/managedMcp";
import { parseConnectorPaste } from "@/lib/connectorPaste";
import { summarizeConnector, type ConnectorComputer } from "@/lib/connectorStatus";
import "@/app/connectors.css";

const titleOf = (s: ManagedMcpServer) => s.title || s.name;
const initialOf = (s: ManagedMcpServer) => Array.from(titleOf(s).trim())[0]?.toUpperCase() || "?";
function purpose(name: string) {
  switch (name) {
    case "linear": return L("查看和更新任务", "Find and update issues");
    case "github": return L("查看代码和拉取请求", "Explore code and pull requests");
    case "notion": return L("查找和整理文档", "Find and organize documents");
    case "slack": return L("搜索和发送消息", "Search and send messages");
    case "figma-desktop": return L("查看设计文件", "Explore design files");
    case "sentry": return L("查看错误报告", "Investigate errors");
    case "atlassian": return L("使用 Jira 和 Confluence", "Work with Jira and Confluence");
    default: return "";
  }
}

export function ConnectorsPage({ hub, localNodes = [], projects = [] }: {
  hub: HubOverview; localNodes?: string[]; projects?: { name: string; title?: string }[];
}) {
  const mcp = useManagedMcp(hub, undefined, localNodes);
  const [search, setSearch] = useState("");
  const [selected, setSelected] = useState<string>();
  useNavSub("connectors", { open: selected }, { open: undefined }, (value) => setSelected(value.open));
  const [pasting, setPasting] = useState(false);
  const [configure, setConfigure] = useState<ManagedMcpServer>();
  const [remove, setRemove] = useState<ManagedMcpServer>();
  const [error, setError] = useState<unknown>(null);
  const [busy, setBusy] = useState(false);
  const [coverage, setCoverage] = useState<Record<string, ProjectMcpSettings | null>>();
  const menu = useContextMenu();
  const projectKey = projects.map((p) => p.name).sort().join("\n");
  const servers = mcp.data?.servers ?? [];
  const current = servers.find((s) => s.name === selected);
  const visible = (s: ManagedMcpServer) => `${titleOf(s)} ${s.name}`.toLocaleLowerCase().includes(search.trim().toLocaleLowerCase());
  const connected = servers.filter(visible);
  const catalog = mcpPresets.filter((s) => !servers.some((added) => added.name === s.name) && visible(s));
  const computers = (server: ManagedMcpServer): ConnectorComputer[] => mcp.machines.map((machine) => ({
    machine, local: mcp.local(machine), canOperate: ownsMcpMachine(hub.me, machine) && !!machine.node,
    status: statusOf(machine, server, mcp.statuses[machine.id] ?? []),
  })).sort((a, b) => Number(b.machine.online) - Number(a.machine.online) || Number(b.local) - Number(a.local) || a.machine.name.localeCompare(b.machine.name));
  const localName = (c: ConnectorComputer) => c.local ? L("这台电脑", "This computer") : c.machine.name;
  const summaryLabel = (status: ReturnType<typeof summarizeConnector>["status"]) => status === "disabled" ? L("已停用", "Disabled")
    : status === "offline" ? L("电脑离线", "Computers offline") : status === "unavailable" ? L("没有可操作的电脑", "No computers you can manage") : statusLabel(status);
  const canAct = (server: ManagedMcpServer, c: ConnectorComputer) => server.enabled !== false && c.machine.online && c.canOperate;
  const actionable = (status: string) => ["expired", "needs_sign_in", "needs_key"].includes(status);
  const primary = connected.find((server) => { const s = summarizeConnector(server, computers(server)); return s.computer && actionable(s.status); })?.name;
  const dialogOpen = !!(pasting || configure || remove || mcp.action);

  useEffect(() => {
    if (!selected) return;
    const controller = new AbortController();
    setCoverage(undefined);
    void Promise.all(projectKey.split("\n").filter(Boolean).map(async (name) => {
      try { return [name, await appApi.projectMcp(hub.id, name, controller.signal)] as const; }
      catch { return [name, null] as const; }
    })).then((rows) => { if (!controller.signal.aborted) setCoverage(Object.fromEntries(rows)); });
    return () => controller.abort();
  }, [hub.id, selected, projectKey]);

  function act(server: ManagedMcpServer, computer: ConnectorComputer) {
    if (!canAct(server, computer)) return;
    mcp.setAction({ kind: computer.status === "needs_key" || server.auth === "env" || server.auth === "header" ? "key" : "login", machine: computer.machine, server });
  }
  const actionLabel = (c: ConnectorComputer) => c.status === "needs_key" ? L("填写密钥", "Enter key") : c.status === "expired" ? L("重新登录", "Sign in again")
    : c.local ? L("在这台电脑登录", "Sign in on this computer") : L(E`在 ${c.machine.name} 登录`, E`Sign in on ${c.machine.name}`);
  async function saveAndConnect(server: ManagedMcpServer) {
    // Existing names are not a paste/import target: PUT would overwrite them.
    if (servers.some((s) => s.name === server.name)) throw new Error(L("这个连接器已添加，请在列表里管理。", "This connector already exists. Manage it in the list."));
    await mcp.save(server);
    setConfigure(undefined);
    setPasting(false);
    const local = computers(server).find((c) => c.local && canAct(server, c));
    if (local && server.auth !== "none") act(server, { ...local, status: server.auth === "header" || server.auth === "env" || server.client_secret_required ? "needs_key" : "needs_sign_in" });
  }
  async function addPreset(server: ManagedMcpServer) {
    if (!mcp.manageWorkspace || busy) return;
    if (server.client_id_required || server.client_secret_required) { setConfigure(server); return; }
    setBusy(true); setError(null);
    try { await saveAndConnect(server); } catch (e) { setError(e); } finally { setBusy(false); }
  }
  async function logout(server: ManagedMcpServer) {
    const local = computers(server).find((c) => c.local && c.machine.online && c.canOperate);
    if (!local) return;
    setBusy(true); setError(null);
    try { await appApi.machineMcpAction(hub.id, local.machine.id, { name: server.name, action: "logout" }); mcp.refresh((n) => n + 1); }
    catch (e) { setError(e instanceof ApiError && e.status === 404 ? new Error(L("这个工作区需要升级才能使用连接器。", "This hub needs an upgrade to use Connectors.")) : e); } finally { setBusy(false); }
  }
  async function deleteDefinition() {
    if (!remove) return;
    setBusy(true); setError(null);
    try { await appApi.removeMcpServer(hub.id, remove.name); setSelected(undefined); setRemove(undefined); mcp.refresh((n) => n + 1); }
    catch (e) { setError(e instanceof ApiError && e.status === 404 ? new Error(L("这个工作区需要升级才能使用连接器。", "This hub needs an upgrade to use Connectors.")) : e); } finally { setBusy(false); }
  }
  const rowMenu = (server: ManagedMcpServer) => [
    { label: L("管理", "Manage"), onSelect: () => setSelected(server.name) },
    ...(mcp.manageWorkspace ? ["sep" as const, { label: L("从工作区移除", "Remove from workspace"), onSelect: () => setRemove(server) }] : []),
  ];

  return <div className="connectors-page" data-testid="connectors-page">
    {current ? <>
      <PageHero title={titleOf(current)} subtitle={current.url ? new URL(current.url).host : current.command || ""}>
        <button type="button" className="app-btn" disabled={busy || !computers(current).some((c) => c.local && c.machine.online && c.canOperate)} onClick={() => void logout(current)}>{L("断开这台电脑", "Disconnect this computer")}</button>
        {mcp.manageWorkspace && <button type="button" className="app-btn" disabled={busy} onClick={() => setRemove(current)}>{L("从工作区移除", "Remove from workspace")}</button>}
        <button type="button" className="app-btn app-btn-plain" title={L("更多", "More")} aria-label={L("更多", "More")} onClick={(e) => menu.openUnder(e.currentTarget, [{ label: L("连接器列表", "Connector list"), onSelect: () => setSelected(undefined) }])}><MoreHorizontal /></button>
      </PageHero>
      <SectionHead title={L("电脑", "Computers")} />
      <div className="connector-list" data-testid="connector-computers">
        {computers(current).length === 0 && <p className="app-empty-note">{L("还没有电脑连接到这个工作区。", "No computers are connected to this workspace yet.")}</p>}
        {computers(current).map((c) => <div key={c.machine.id} className="connector-row" onContextMenu={(e) => { if (canAct(current, c)) menu.open(e, [{ label: L("测试", "Test"), disabled: mcp.pending, onSelect: () => void mcp.test(current, c.machine) }]); }}>
          <div className="connector-copy"><b>{c.machine.name}{c.local && <span className="app-setting-tag">{L("这台电脑", "This computer")}</span>}</b>
            <span>{!c.machine.online ? L("离线 · 上线后再登录", "Offline · sign in when back online") : summaryLabel(c.status)}
              {mcp.tests[`${c.machine.id}/${current.name}`]?.tools_count !== undefined && <> · {L(E`${mcp.tests[`${c.machine.id}/${current.name}`].tools_count} 个工具`, E`${mcp.tests[`${c.machine.id}/${current.name}`].tools_count} tools`)}</>}
            </span></div>
          {canAct(current, c) && <div className="connector-actions">
            {actionable(c.status) && <button type="button" className="app-btn" disabled={busy || mcp.pending} onClick={() => act(current, c)}>{actionLabel(c)}</button>}
            <button type="button" className="app-btn app-btn-plain" title={L("更多", "More")} aria-label={L("更多", "More")} onClick={(e) => menu.openUnder(e.currentTarget, [{ label: L("测试", "Test"), disabled: mcp.pending, onSelect: () => void mcp.test(current, c.machine) }])}><MoreHorizontal /></button>
          </div>}
        </div>)}
      </div>
      <SectionHead title={L("在哪些项目里", "Projects")} />
      {!coverage ? <p className="app-small-note" role="status">{L("正在读取项目设置…", "Loading project settings…")}</p> : <div className="connector-projects">
        <p className="app-small-note">{L("默认在项目中可用。以下项目关闭了这个连接器。", "Available in projects by default. These projects have disabled this connector.")}</p>
        {projects.filter((p) => coverage[p.name]?.[current.name]?.enabled === false).map((p) => <div key={p.name} className="connector-row"><span>{p.title || p.name}</span><span className="app-setting-tag">{L("已停用", "Disabled")}</span></div>)}
        {!projects.some((p) => coverage[p.name]?.[current.name]?.enabled === false) && !Object.values(coverage).some((v) => v === null) && <p>{L("没有项目单独关闭它。", "No project has disabled it.")}</p>}
        {Object.values(coverage).some((v) => v === null) && <p className="app-small-note">{L("部分项目的设置暂时无法读取。", "Some project settings could not be loaded.")}</p>}
      </div>}
    </> : <>
      <PageHero title={L("连接器", "Connectors")} subtitle={L("让会话用上 Linear、GitHub、Notion 等外部服务（MCP）。连接一次，工作区里的会话都能用；密钥只存在各自的电脑上。", "Let conversations use outside services such as Linear, GitHub and Notion (MCP). Connect once for the whole workspace; keys stay on each computer.")}>
        <input className="app-input" type="search" aria-label={L("搜索连接器", "Search connectors")} placeholder={L("搜索连接器", "Search connectors")} value={search} onChange={(e) => setSearch(e.target.value)} />
        <button type="button" className="app-btn" disabled={!mcp.manageWorkspace || !mcp.data || !!mcp.problem || busy} onClick={() => setPasting(true)}>{L("粘贴添加", "Paste to add")}</button>
      </PageHero>
      <SectionHead title={L("已连接", "Connected")} count={connected.length} />
      {mcp.problem ? <p role="alert" className="app-empty-note">{mcp.problem === "old" ? L("升级工作区后才能使用连接器。", "Upgrade the workspace to use connectors.") : L("无法读取连接器，请稍后重试。", "Could not load connectors. Try again shortly.")}<button type="button" className="app-btn" onClick={() => mcp.refresh((n) => n + 1)}>{L("重试", "Retry")}</button></p>
        : !mcp.data ? <p role="status" className="app-empty-note">{L("正在读取连接器…", "Loading connectors…")}</p> : <div className="connector-list">
          {!connected.length && <p className="app-empty-note">{search ? L("没有匹配的连接器。", "No connectors match your search.") : L("还没有连接器，从目录连接一个，或粘贴地址、命令来添加。", "No connectors yet. Connect one from the catalog, or paste a URL or command.")}</p>}
          {connected.map((server) => {
            const summary = summarizeConnector(server, computers(server));
            const c = summary.computer;
            const needsAction = c && actionable(summary.status);
            const description = c && summary.status !== "ok" ? `${localName(c)} · ${summaryLabel(summary.status)}` : summary.connected.length ? server.auth === "none" ? `${summary.connected.map(localName).join(" · ")} · ${statusLabel("ok")}` : L(E`${summary.connected.map(localName).join("、")} 已登录`, E`Signed in on ${summary.connected.map(localName).join(", ")}`) : summaryLabel(summary.status);
            return <div className="connector-row" key={server.name} data-testid={`connector-${server.name}`} onContextMenu={(e) => menu.open(e, rowMenu(server))}>
              <span className="connector-avatar" aria-hidden>{initialOf(server)}</span>
              <button type="button" className="connector-copy connector-open" onClick={() => setSelected(server.name)}><b>{titleOf(server)} <span className="app-setting-tag" data-status={summary.status}>{summaryLabel(summary.status)}</span></b><span>{description}</span></button>
              <button type="button" className={`app-btn${needsAction && primary === server.name && !dialogOpen ? " app-btn-primary" : ""}`} disabled={busy} onClick={() => needsAction ? act(server, c) : setSelected(server.name)}>{needsAction ? actionLabel(c) : L("管理", "Manage")}</button>
            </div>;
          })}
        </div>}
      <SectionHead title={L("目录", "Catalog")} />
      <div className="connector-catalog">
        {catalog.map((server) => <div className="connector-preset" key={server.name}>
          <span className="connector-avatar" aria-hidden>{initialOf(server)}</span><div className="connector-copy"><b>{titleOf(server)}</b><span>{purpose(server.name)}</span></div>
          <button type="button" className="app-btn" disabled={!mcp.manageWorkspace || !mcp.data || !!mcp.problem || busy} onClick={() => void addPreset(server)}>{mcp.manageWorkspace ? L("连接", "Connect") : L("请管理员添加", "Ask an admin to add")}</button>
        </div>)}
        {!catalog.length && search && <p className="app-empty-note">{L("目录中也没有匹配项。", "No catalog entries match either.")}</p>}
      </div>
    </>}
    <ErrorText error={error} />
    {mcp.notice && <p className="app-small-note" role="status">{mcp.notice}</p>}
    {pasting && <ConnectorPasteDialog names={servers.map((s) => s.name)} onClose={() => setPasting(false)} onSave={saveAndConnect} allowStdio={mcp.manageWorkspace} />}
    {configure && <AddMcpDialog initial={configure} names={servers.map((s) => s.name)} allowStdio={mcp.manageWorkspace} onSave={saveAndConnect} onClose={() => setConfigure(undefined)} />}
    {mcp.action && <McpConnectionDialog hub={hub.id} action={mcp.action} local={mcp.local(mcp.action.machine)} onClose={() => { mcp.setAction(undefined); mcp.refresh((n) => n + 1); }} />}
    <ConfirmDialog open={!!remove} onOpenChange={(open) => !open && !busy && setRemove(undefined)} title={L("从工作区移除连接器？", "Remove connector from workspace?")} subject={remove && titleOf(remove)}
      description={L("工作区里的会话将不能再通过这个定义使用它。各台电脑上的登录不会因此退出。", "Conversations in this workspace will no longer use this definition. Computers are not signed out.")}
      confirmLabel={L("移除", "Remove")} busy={busy} onConfirm={() => void deleteDefinition()} error={error ? <ErrorText error={error} /> : undefined} />
    {menu.element}
  </div>;
}

function ConnectorPasteDialog({ names, onSave, onClose, allowStdio }: {
  names: string[]; onSave: (server: ManagedMcpServer) => Promise<void>; onClose: () => void; allowStdio: boolean;
}) {
  const [text, setText] = useState("");
  const [index, setIndex] = useState(0);
  const [advancedOpen, setAdvancedOpen] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>(null);
  const candidates = useMemo(() => parseConnectorPaste(text), [text]);
  const candidate = candidates[index];
  const duplicate = candidate && names.includes(candidate.server.name);
  const advanced = candidate?.needsAdvanced || !candidate;
  const blank: ManagedMcpServer = { name: "", title: "", transport: "http", auth: "none", enabled: true };
  async function save() {
    if (!candidate || duplicate) return;
    if (advanced || candidate.server.client_id_required || candidate.server.client_secret_required) { setAdvancedOpen(true); return; }
    setBusy(true); setError(null);
    try { await onSave(candidate.server); setText(""); } catch (e) { setError(e); } finally { setBusy(false); }
  }
  return <Modal open onOpenChange={(open) => !open && !busy && onClose()} title={L("粘贴添加", "Paste to add")}>
    <div className="app-mcp-form" data-testid="connector-paste">
      <label className="app-field"><span className="app-field-label">{L("地址、命令或 JSON", "URL, command or JSON")}</span><textarea className="app-input mono" rows={5} value={text} autoComplete="off" spellCheck={false} onChange={(e) => { setText(e.target.value); setIndex(0); setError(null); }} placeholder="https://mcp.linear.app/mcp" disabled={busy} /></label>
      {candidates.length > 1 && <label className="app-field"><span className="app-field-label">{L("选择要连接的服务", "Choose a service to connect")}</span><select className="app-input" value={index} onChange={(e) => setIndex(Number(e.target.value))}>{candidates.map((c, i) => <option key={i} value={i}>{titleOf(c.server)}</option>)}</select></label>}
      {candidate ? <p role="status">{L(E`识别为 ${titleOf(candidate.server)}（${candidate.server.transport === "http" ? "HTTP" : "stdio"} · ${candidate.server.auth === "oauth" ? "需要登录" : candidate.keyNames.length || candidate.server.auth === "header" ? "需要密钥" : "无需登录"}）`, E`Recognized ${titleOf(candidate.server)} (${candidate.server.transport === "http" ? "HTTP" : "stdio"} · ${candidate.server.auth === "oauth" ? "sign-in required" : candidate.keyNames.length || candidate.server.auth === "header" ? "key required" : "no sign-in"})`)}</p>
        : text && <p className="app-small-note">{L("未能识别，请展开高级设置手动添加。", "Not recognized. Open advanced settings to add it manually.")}</p>}
      {!!candidate?.keyNames.length && <p className="app-small-note">{L("只保留密钥名称，添加后在每台电脑上填写密钥。", "Only key names are kept. Enter the keys on each computer after adding.")}</p>}
      {candidate?.issue && <p className="app-small-note">{L("这个配置包含多种密钥。请在高级设置里选择一种认证方式和对应的密钥名称。", "This configuration has multiple key types. Choose one authentication method and its key names in advanced settings.")}</p>}
      {duplicate && <p role="alert" className="app-error-text">{L("这个连接器已添加，请在列表里管理。", "This connector already exists. Manage it in the list.")}</p>}
      <details open={advancedOpen} onToggle={(e) => setAdvancedOpen(e.currentTarget.open)}><summary>{L("高级", "Advanced")}</summary>
        <p className="app-small-note">{L("手动设置名称、传输、认证和 OAuth。", "Set the name, transport, authentication and OAuth manually.")}</p>
        {advancedOpen && <AddMcpDialog key={JSON.stringify(candidate?.server)} inline initial={candidate?.server ?? blank} names={names} allowStdio={allowStdio} onSave={onSave} onClose={onClose} />}
      </details>
      <ErrorText error={error} />
      <div className="app-modal-actions"><button type="button" className="app-btn" disabled={busy} onClick={onClose}>{L("取消", "Cancel")}</button>{!advancedOpen && <button type="button" className="app-btn app-btn-primary" disabled={!candidate || duplicate || busy} onClick={() => void save()}>{busy ? L("正在连接…", "Connecting…") : L("连接", "Connect")}</button>}</div>
    </div>
  </Modal>;
}
