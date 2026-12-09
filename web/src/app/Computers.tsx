import { MachineHealthChip, MachineHealthPanel, healthState } from "@/app/MachineHealth";
import { runnerUpdating, machineUpdating } from "@/lib/runner-state";
import { currentSlots } from "@/app/RunnerQueue";
import { useEffect, useLayoutEffect, useRef, useState } from "react";
import { useContextMenu } from "@/app/ContextMenu";
import { useNavSub } from "@/app/nav";
import { IntroCard, introOf } from "@/app/Onboard";
import { Activity, AlertTriangle, Bell, Bot, ChevronRight, Download, Folder, Info, LayoutList, Monitor, ScrollText, MoreHorizontal, Pencil, Plus, Settings2, ShieldCheck, Sparkles, SquareTerminal, Stethoscope, Trash2, X } from "lucide-react";
import { ComputerDesktop, type DesktopApp } from "@/app/ComputerDesktop";
import { ComputerAbout } from "@/app/ComputerAbout";
import { ComputerConsole } from "@/app/ComputerConsole";
import { ComputerActivity } from "@/app/ComputerActivity";
import { ApiError, appApi, type LocalState, type MachineAI, type MachineInfo } from "@/appapi";
import type { Machine, Project } from "@/api";
import type { AgentRow } from "@/app/types";
import { agentKind, cliIconOf, machineShell, machinesOfHub, nodeName, thisComputerId, ver } from "@/app/nodes";
import { isNobody, shortDir } from "@/app/AddToProject";
import { ConversationDetail } from "@/app/ConversationDetail";
import { machineTellsInfo } from "@/app/hubVersion";
import { cachedMachineInfo, fetchMachineInfo, forgetMachineInfo, machineSystem, useMachineInfoVersion } from "@/app/machineInfoCache";
import { clearAIInstall, startAIInstall, useAIInstall } from "@/app/aiInstall";
import { OsMark, osLabel } from "@/app/OsMark";
import { AI_LOGOS } from "@/app/aiLogos";
import { hasTools, ToolInventory } from "@/app/ToolInventory";
import { LocalShellAccess } from "@/app/LocalShellAccess";
import { ConcurrencyLimit, ownsMachine } from "@/app/Concurrency";
import { MachineDirs } from "@/app/MachineDirs";
import { ComputerProblem } from "@/app/Problem";
import { ProblemCard } from "@/app/ProblemCard";
import { awaitsOwnerConfirmation } from "@/lib/machine-dirs";
import { ComputerCheck } from "@/app/ComputerCheck";
import { ComputerFiles } from "@/app/ComputerFiles";
import { MachineUpgrade, UpgradeAll, behind, useLatestRelease } from "@/app/MycoUpgrade";
import { agentQuotaHint, quotaLiveWindows } from "@/app/quota";
import { Avatar, AvatarStack, isWorkspace, stateWords } from "@/app/persona";
import { PageHero, SectionHead } from "@/app/PageHero";
import { projectsOf } from "@/app/Members";
import { ErrorText, Modal } from "@/app/dialogs";
import { CopyButton, useCopy } from "@/app/copy";
import { L, E } from "@/lib/i18n";
import { cn } from "@/lib/utils";

type Projects = { hubId: string; p: Project }[];
type PcTab = "work" | "term" | "files" | "health" | "access" | "ais" | "check" | "about" | "console" | "activity";

/** The tightest quota among the agents on a computer: out of quota first,
 *  then the most used; named in its title. */
function computerQuotaHint(machineId: string, hubId: string, rows: AgentRow[]) {
  let best: (NonNullable<ReturnType<typeof agentQuotaHint>> & { who: string }) | undefined;
  let bestRank = -1;
  for (const x of rows) {
    if (x.hub.id !== hubId || x.st.agent.machine_id !== machineId) continue;
    const h = agentQuotaHint(x.st.agent);
    if (!h) continue;
    const quota = x.st.agent.runtime?.quota;
    const used = Math.max(...(quota ? quotaLiveWindows(quota).map((w) => w.used) : []), 0);
    const rank = (h.level === "spent" ? 2 : 0) + Math.min(used, 1.99) / 2;
    if (rank > bestRank) { best = { ...h, who: nodeName(x.st.agent, x.hub) }; bestRank = rank; }
  }
  return best && { ...best, title: L(E`${best.who}：${best.title}`, E`${best.who}: ${best.title}`) };
}

/*
 * 电脑: the real machines agents run on (a laptop, a VPS, WSL), as the
 * other top pages are: a header with its main action, a few numbers, then
 * a card each (what it is, whether it is on, what runs there). A card
 * opens the computer: its agents, its terminals, what it allows (asked of
 * it), and removing it, each a section of its own. Terminals whose
 * computer is not known (older runners) are listed under the cards.
 */
export function ComputersPage({ rows, projects, now, meOn, onProfile, onConnect, onAddAgentOn, onAddTerminal, onChanged, onSettings, openTerm, onTermShown }: {
  rows: AgentRow[];
  projects: Projects;
  now: number;
  /** who you are on a workspace (your own name in a chat with a node) */
  meOn: (hubId: string) => string | undefined;
  onProfile: (r: AgentRow) => void;
  /** connects another computer (a VPS, WSL, a second laptop) */
  onConnect: () => void;
  /** adds an agent on this computer: a session there, or a new one */
  onAddAgentOn: (m: Machine) => void;
  /** opens a terminal in a folder of it (none: on a computer to connect) */
  onAddTerminal: (m?: Machine) => void;
  onChanged: () => void;
  /** who may use a terminal, its projects, removing it (ComputerSettings) */
  onSettings: (r: AgentRow) => void;
  /** a terminal to show: its computer opens on the 终端 tab (n: each ask) */
  openTerm?: { hubId: string; name: string; n: number } | null;
  /** the terminal asked for is shown: not to be shown again (a later visit
   *  to the page starts at the list) */
  onTermShown?: () => void;
}) {
  const [local, setLocal] = useState<LocalState | null>(null);
  const [dropping, setDropping] = useState<Machine | null>(null);
  // The computer opened (coming to the page again shows them all).
  const [openKey, setOpenKey] = useState<string | null>(null);
  const openComputer = (k: string | null) => setOpenKey(k);
  // ← → at the top (nav.ts): the computer open is part of where you are.
  useNavSub("computers", { open: openKey }, { open: null }, (v) => { setRenaming(false); setOpenKey(v.open); });
  const [renaming, setRenaming] = useState(false);
  // Which tab of the computer open: what runs on it, first, each time one opens.
  const [tab, setTab] = useState<PcTab>("work");
  // Asked for again (the desktop reopens a window closed since).
  const [tabAsk, setTabAsk] = useState(0);
  const goTab = (t: PcTab) => { setTab(t); setTabAsk((n) => n + 1); };
  // Tabs, or a small desktop of the computer's own with its tabs as apps
  // (each viewer's choice, kept in this browser).
  const [view, setViewState] = useState<"list" | "desktop">(() => { try { return localStorage.getItem("myco.pc.view") === "desktop" ? "desktop" : "list"; } catch { return "list"; } });
  const setView = (v: "list" | "desktop") => { setViewState(v); try { localStorage.setItem("myco.pc.view", v); } catch { /* private window */ } };
  // Which of its terminals the 终端 tab shows (one per starting folder).
  const [termPick, setTermPick] = useState("");
  // A terminal asked for from elsewhere (its settings): shown once its
  // computer is open.
  const wantTerm = useRef("");
  useEffect(() => {
    const t = wantTerm.current;
    wantTerm.current = "";
    setTab(t ? "term" : "work"); setTermPick(t); setRenaming(false);
    // (the desktop opens a window only when asked: a terminal asked for is)
    if (t) setTabAsk((n) => n + 1);
  }, [openKey]);
  const more = useContextMenu();
  useEffect(() => { appApi.local().then(setLocal).catch(() => setLocal(null)); }, []);
  const latest = useLatestRelease();
  useMachineInfoVersion();
  const hubs = [...new Map(rows.map((r) => [r.hub.id, r.hub])).values()];
  const hereIds = new Set(hubs.map((h) => thisComputerId(h, local)).filter(Boolean));
  const isHere = (m: Machine) => hereIds.has(m.id);
  const machines = hubs.flatMap((h) => machinesOfHub(h).map((m) => ({ m, hub: h, key: `${h.id}/${m.id}` })))
    .sort((a, b) => Number(isHere(b.m)) - Number(isHere(a.m)) || Number(b.m.online) - Number(a.m.online) || a.m.name.localeCompare(b.m.name));
  const onIt = (hubId: string, m: Machine) => rows.filter((r) => r.hub.id === hubId && r.st.agent.machine_id === m.id);
  const updating = (m: Machine) => machineUpdating(m, rows.map((r) => r.st.agent));
  const byState = (a: AgentRow, b: AgentRow) => Number(a.st.state === "offline") - Number(b.st.state === "offline") || nodeName(a.st.agent, a.hub).localeCompare(nodeName(b.st.agent, b.hub));
  const split = (hubId: string, m: Machine) => {
    const all = onIt(hubId, m);
    return {
      agents: all.filter((r) => agentKind(r.st.agent) === "agent").sort(byState),
      terminals: all.filter((r) => isWorkspace(r.st.agent)).sort(byState),
    };
  };
  // Terminals whose computer is not known (older runners).
  const known = new Set(machines.map((x) => x.m.id));
  const loose = rows.filter((r) => isWorkspace(r.st.agent) && !known.has(r.st.agent.machine_id || "")).sort(byState);
  const opened = machines.find((x) => x.key === openKey) || null;
  useEffect(() => {
    if (!openTerm) return;
    onTermShown?.();
    const r = rows.find((x) => x.hub.id === openTerm.hubId && x.st.agent.name === openTerm.name);
    const k = r ? `${r.hub.id}/${r.st.agent.machine_id || ""}` : "";
    if (!r || !machines.some((x) => x.key === k)) return;
    if (k === openKey) { goTab("term"); setTermPick(r.st.agent.name); return; }
    wantTerm.current = r.st.agent.name;
    setOpenKey(k);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [openTerm?.n]);
  useEffect(() => { if (openKey && !opened && machines.length) openComputer(null); }, [openKey, opened, machines.length]);

  const terminalRow = (r: AgentRow) => {
    const a = r.st.agent;
    return (
      <div key={`${r.hub.id}/${a.name}`} className={cn("pc-row pc-term", r.st.state === "offline" && !runnerUpdating(a) && "is-away")}>
        <Avatar agent={a} size={28} state={r.st.state} />
        <button type="button" className="pc-row-main" onClick={() => onProfile(r)}>
          <span className="pc-row-name mono">{a.binding.workdir ? shortDir(a.binding.workdir) : nodeName(a, r.hub)}</span>
          <span className="pc-row-sub">
            <span>{whoCanUse(r, projects)}</span>
            {runnerUpdating(a) ? <span>{L("正在更新", "Updating")}</span> : r.st.state === "offline" && <span>{L("不在线", "Away")}</span>}
          </span>
        </button>
        <button type="button" className="app-btn app-btn-small" onClick={() => { setTermPick(a.name); goTab("term"); }}>{L("打开", "Open")}</button>
        <button type="button" className="app-btn app-btn-small pc-settings" onClick={() => onSettings(r)} title={L("谁能用、项目、移除", "Who can use it, projects, remove")}><Settings2 />{L("设置", "Settings")}</button>
      </div>
    );
  };
  // An agent on the computer, as a card in a grid: who it is and how it
  // is doing, then its folder and projects; opens its profile.
  const agentCard = (r: AgentRow) => {
    const a = r.st.agent;
    const ps = projectsOf(r, projects);
    const quota = agentQuotaHint(a);
    return (
      <button key={`${r.hub.id}/${a.name}`} type="button" className={cn("pcd-agent-card pcd-agent", r.st.state === "offline" && !runnerUpdating(a) && "is-away")} onClick={() => onProfile(r)}
        title={a.binding.workdir || undefined}>
        <span className="pcd-agent-top">
          <Avatar agent={a} size={34} state={r.st.state} />
          <span className="pcd-agent-who">
            <span className="pc-row-name">{nodeName(a, r.hub)}</span>
            <span className="pcd-agent-state">{stateWords(r.st.state, a.status_text, runnerUpdating(a))}</span>
          </span>
          <ChevronRight className="pcd-go" />
        </span>
        <span className="pcd-agent-meta">
          {a.binding.workdir && <span className="mono pcd-agent-dir">{shortDir(a.binding.workdir)}</span>}
          {ps.length > 0 && <span className="pcd-agent-proj">{ps.map((p) => p.title || p.name).join(" · ")}</span>}
          {quota && <span className={cn("pc-quota", quota.level === "spent" && "is-spent")} title={quota.title}>{quota.text}</span>}
        </span>
      </button>
    );
  };

  // ── One computer, opened ──
  // As every detail page (app-ui.md 6.15): its name and a line about it,
  // the two things done most (开终端, 加 agent) and the rest under ⋯
  // (改名, 移除); then tabs, what runs on it first.
  if (opened) {
    const { m, hub } = opened;
    const { agents, terminals } = split(hub.id, m);
    const slots = onIt(hub.id,m).map((r) => currentSlots(r.st.agent)).filter((s) => !!s).sort((a,b) => Date.parse(b.at)-Date.parse(a.at))[0];
    const suspects = m.machine_health && healthState(m) === "alert" ? (m.machine_health.processes || []).filter((p) => p.suspicious).length : undefined;
    // (icon and tint: how each looks as an app on the desktop view)
    const tabs: DesktopApp<PcTab>[] = [
      { key: "work", label: "Agent", n: agents.length, icon: Bot, tint: "#3a9a78" },
      { key: "term", label: L("终端", "Terminal"), n: terminals.length > 1 ? terminals.length : undefined, icon: SquareTerminal, tint: "#3b3b45", bare: true },
      // Its files: only its owner may look (the hub and the computer check too).
      ...(ownsMachine(hub, m, isHere(m)) ? [{ key: "files" as const, label: L("文件", "Files"), icon: Folder, tint: "#3c7fd8", bare: true }] : []),
      ...(m.machine_health ? [{ key: "health" as const, label: L("机器健康", "Health"), n: suspects, badge: suspects, icon: Activity, tint: "#d64e6a" }] : []),
      { key: "access", label: L("权限", "Access"), icon: ShieldCheck, tint: "#6a5ad0" },
      { key: "ais", label: L("AI 和工具", "AIs and tools"), icon: Sparkles, tint: "#d48a1f" },
      { key: "check", label: L("检查和修复", "Check and fix"), icon: Stethoscope, tint: "#2b97a8" },
    ];
    // The desktop has a few apps of its own, beyond the tabs.
    // (Console: the runner log, only its owner reads; Activity: what came
    // and went for its agents.)
    const wanting = onIt(hub.id, m).length ? (hub.overview?.recent || []).filter((x) => (x.ask || x.asking || x.status === "failed")
      && onIt(hub.id, m).some((r) => r.st.agent.name === x.to || r.st.agent.name === x.from)).length : 0;
    const apps: DesktopApp<PcTab>[] = [
      ...tabs,
      { key: "activity", label: L("活动", "Activity"), icon: Bell, tint: "#e0643a", desktopOnly: true, badge: wanting || undefined },
      ...(ownsMachine(hub, m, isHere(m)) ? [{ key: "console" as const, label: L("控制台", "Console"), icon: ScrollText, tint: "#4a4f5c", desktopOnly: true, bare: true }] : []),
      { key: "about", label: L("关于本机", "About"), icon: Info, tint: "#7b8794", desktopOnly: true },
    ];
    // (a desktop-only app chosen there shows the first tab in the list view)
    const shown: PcTab = tabs.some((t) => t.key === tab) ? tab : "work";
    // What each tab (or the desktop's window of it) shows.
    const body = (k: PcTab) => (<>
        {k === "work" && (<>
          {!m.online && !updating(m) && <RunnerHint machine={m} />}
          {m.online && (
            <section className="app-setting-card pcd-cc" data-testid="computer-runner-slots">
              <ConcurrencyLimit hubId={hub.id} machine={m} here={isHere(m)} owns={ownsMachine(hub, m, isHere(m))} awaitsConfirmation={!isHere(m) && awaitsOwnerConfirmation(hub.me, m)} slots={slots} onChanged={onChanged} />
            </section>
          )}
          <SectionHead title="Agent" count={agents.length} />
          {agents.length ? <div className="pcd-agent-grid" data-testid="pc-agents">{agents.map(agentCard)}</div> : (
            <div className="pcd-empty">
              <span>{L("这台电脑上还没有 agent。可以把它上面已有的会话加进来，或者新开一个。", "No agents on it yet: add a session it already has, or start a new one.")}</span>
              <button type="button" className="app-btn app-btn-small" onClick={() => onAddAgentOn(m)}><Plus />{L("加 agent", "Add an agent")}</button>
            </div>
          )}
        </>)}
        {k === "term" && (
          <ComputerTerminal hub={hub} terminals={terminals} pick={termPick} onPick={setTermPick} rows={rows} projects={projects} now={now} me={meOn(hub.id)}
            canOpen={!!m.can_spawn} onAdd={() => onAddTerminal(m)} onSettings={onSettings} onRefresh={onChanged} onAccess={() => goTab("access")} />
        )}
        {k === "files" && <ComputerFiles hubId={hub.id} machine={m} here={isHere(m)} owns={ownsMachine(hub, m, isHere(m))} managesHub={!!hub.me?.can_manage} />}
        {k === "health" && <MachineHealthPanel hubId={hub.id} machine={m} onChanged={onChanged} />}
        {k === "access" && (<>
          <section className="app-setting-card app-setting-lines pcd-who" data-testid="pc-who">
            <Line title={L("谁能在这台电脑上跑命令", "Who can run commands on it")}
              note={L("开放给 agent 的终端都在这里。用的人能以你的账号身份做你在这台电脑上能做的一切，不只在起始文件夹里。", "Its terminals open to agents are here. Whoever uses one can do anything your account can on this computer, not only in its starting folder.")}
              below={terminals.length ? <div className="pc-list pcd-who-list">{terminals.map(terminalRow)}</div>
                : <p className="app-small-note pcd-line-note">{L("还没开终端：没有 agent 能在这里跑命令。", "No terminal yet: no agent can run commands here.")}</p>} />
          </section>
          <ComputerAccess hubId={hub.id} hub={hub} machine={m} here={isHere(m)} onChanged={onChanged} />
        </>)}
        {k === "ais" && <ComputerAIs hubId={hub.id} machine={m} owns={ownsMachine(hub, m, isHere(m))} here={isHere(m)} managesHub={!!hub.me?.can_manage} />}
        {k === "check" && <ComputerCheck hubId={hub.id} machine={m} />}
        {k === "console" && <ComputerConsole hubId={hub.id} machine={m} here={isHere(m)} owns={ownsMachine(hub, m, isHere(m))} now={now} />}
        {k === "activity" && <ComputerActivity rows={onIt(hub.id, m)} now={now} onOpen={onProfile} />}
        {k === "about" && <ComputerAbout machine={m} system={machineSystem(hub.id, m.id)} here={isHere(m)} mine={ownsMachine(hub, m, isHere(m))} agents={agents.length} terminals={terminals.length} now={now} />}
    </>);
    return (
      <div className={cn("pc pcd aud", view === "desktop" && "is-desktop")} data-testid="pc-detail">
        <header className={cn("pcd-head", !m.online && !updating(m) && "is-away")}>
          <div className="pcd-titles">
            {renaming ? (
              <RenameComputer hubId={hub.id} machine={m} taken={machines.filter((x) => x.hub.id === hub.id && x.m.id !== m.id).map((x) => x.m.name)}
                onDone={() => { setRenaming(false); onChanged(); }} />
            ) : (
              <h1>
                <span>{m.name}</span>
                {isHere(m) && <span className="pc-machine-tag">{L("这台电脑", "This computer")}</span>}
              </h1>
            )}
            <p className="pcd-sub">
              <span className={cn("pc-online", m.online && "is-on")}>{updating(m) ? L("正在更新", "Updating") : m.online ? L("在线", "Online") : L("不在线", "Away")}</span>
              <span>{osLabel(m, machineSystem(hub.id, m.id))}{m.arch ? ` · ${m.arch}` : ""}</span>
              {m.hostname && <span className="mono">{m.hostname}</span>}
              {m.myco_version && <span>myco {ver(m.myco_version)}</span>}
              <MachineHealthChip machine={m} onOpen={() => goTab("health")} />
            </p>
          </div>
          <div className="ph-actions wf-actions">
            <div className="pcd-view" role="radiogroup" aria-label={L("怎么看", "View as")}>
              <button type="button" role="radio" aria-checked={view === "list"} className={cn(view === "list" && "is-on")} onClick={() => setView("list")} title={L("列表视图", "List view")} aria-label={L("列表视图", "List view")} data-testid="pc-view-list"><LayoutList /></button>
              <button type="button" role="radio" aria-checked={view === "desktop"} className={cn(view === "desktop" && "is-on")} onClick={() => setView("desktop")} title={L("桌面视图", "Desktop view")} aria-label={L("桌面视图", "Desktop view")} data-testid="pc-view-desktop"><Monitor /></button>
            </div>
            <button type="button" className="app-btn app-btn-primary" onClick={() => onAddAgentOn(m)}><Plus />{L("加 agent", "Add an agent")}</button>
            <button type="button" className="app-btn wf-more" aria-label={L("更多", "More")} title={L("更多", "More")} data-testid="computer-more"
              onClick={(e) => more.openUnder(e.currentTarget, [
                { label: L("改名", "Rename"), icon: Pencil, onSelect: () => setRenaming(true) },
                "sep",
                { label: L("移除", "Remove"), icon: Trash2, danger: true, onSelect: () => setDropping(m) },
              ])}><MoreHorizontal /></button>
          </div>
        </header>

        <MachineUpgrade hubId={hub.id} machine={m} here={isHere(m)} latest={latest} onDone={onChanged} />

        {view === "desktop" ? (
          <ComputerDesktop key={opened.key} apps={apps} render={body} focus={tab} ask={tabAsk} onFocus={setTab} name={m.name} clockNow={now}
            look={m.os === "darwin" ? "mac" : m.os === "windows" ? "windows" : "linux"}
            status={<>
              <span className={cn("pc-online", m.online && "is-on")}>{updating(m) ? L("正在更新", "Updating") : m.online ? L("在线", "Online") : L("不在线", "Away")}</span>
              {m.machine_health && healthState(m) !== "unknown" && <span>CPU {Math.round(m.machine_health.load_ratio * 100)}%</span>}
            </>} />
        ) : (<>
          <div className="wf-tabs" role="tablist" aria-label={L("看什么", "View")} data-testid="pc-tabs">
            {tabs.map((t) => (
              <button key={t.key} type="button" role="tab" aria-selected={shown === t.key} className={cn("wf-tab", shown === t.key && "is-on")} onClick={() => setTab(t.key)}>
                {t.label}{t.n !== undefined && t.n > 0 && <small>{t.n}</small>}
              </button>
            ))}
          </div>

          {body(shown)}
        </>)}

        {more.element}
        <RemoveComputer machine={dropping} rows={rows} onClose={() => setDropping(null)} onRemoved={() => { setDropping(null); openComputer(null); onChanged(); }} />
      </div>
    );
  }

  // ── All of them ──
  const online = machines.filter((x) => x.m.online).length;
  const agentCount = machines.reduce((n, x) => n + split(x.hub.id, x.m).agents.length, 0);
  const terminalCount = machines.reduce((n, x) => n + split(x.hub.id, x.m).terminals.length, 0) + loose.length;
  return (
    <div className="pc pcx">
      <PageHero title={L("电脑", "Computers")}
        subtitle={L("agent 跑在这些电脑上：笔记本、云服务器、WSL 各算一台。点开一台看它上面的 agent 和终端。", "Your agents run on these: a laptop, a cloud server or WSL each counts as one. Open one for its agents and terminals.")}>
        <button type="button" className="app-btn app-btn-primary" onClick={onConnect}><Plus />{L("连一台电脑", "Connect a computer")}</button>
      </PageHero>
      {machines.length > 0 && <IntroCard id="computers" {...introOf("computers")} action={{ label: L("连一台电脑", "Connect a computer"), onClick: onConnect }} />}
      {machines.length > 0 && (
        <div className="au-stats pcx-stats">
          <div className="au-stat"><span>{L("在线", "Online")}</span><b>{online}<small className="pcx-of">/ {machines.length}</small></b></div>
          <div className="au-stat"><span>Agent</span><b className={cn(!agentCount && "is-quiet")}>{agentCount}</b></div>
          <div className="au-stat"><span>{L("终端", "Terminals")}</span><b className={cn(!terminalCount && "is-quiet")}>{terminalCount}</b></div>
        </div>
      )}
      <SectionHead title={L("我的电脑", "Computers")} count={machines.length || undefined} />
      <UpgradeAll items={machines.map((x) => ({ hubId: x.hub.id, m: x.m, here: isHere(x.m) }))} latest={latest} onDone={onChanged} />
      {machines.length === 0 ? (
        <div className="au-none pcx-none" data-testid="pc-empty">
          <span className="tp-icon"><Monitor /></span>
          <div>
            <b>{L("还没有连上的电脑", "No computers yet")}</b>
            <p>{L("连上以后，它上面的 Claude Code、Codex 会话点一下就能加进来，也能在上面新开会话、开终端。", "Once connected, its Claude Code and Codex sessions join with a click, and you can start new ones or open terminals on it.")}</p>
            {/* Only to run commands on it: one command there does both. */}
            <button type="button" className="app-btn app-btn-small pcx-none-more" onClick={() => onAddTerminal()}>{L("开放一台电脑", "Open a computer to agents")}</button>
          </div>
        </div>
      ) : (
        <div className="pcx-grid">
          {machines.map(({ m, hub, key }) => {
            const { agents, terminals } = split(hub.id, m);
            const sys = machineSystem(hub.id, m.id);
            const quota = computerQuotaHint(m.id, hub.id, rows);
            return (
              <button key={key} type="button" className={cn("pc-card", healthState(m)==="alert" && "machine-health-alert", !m.online && !updating(m) && "is-away")} data-testid="pc-card" onClick={() => openComputer(key)}>
                <span className="pc-card-top">
                  <OsMark machine={m} system={sys} />
                  <span className="pc-card-text">
                    <span className="pc-card-name"><span>{m.name}</span>{isHere(m) && <span className="pc-machine-tag">{L("这台电脑", "This computer")}</span>}</span>
                    <span className="pc-card-sub">
                      <span className={cn("pc-online", m.online && "is-on")}>{updating(m) ? L("正在更新", "Updating") : m.online ? L("在线", "Online") : L("不在线", "Away")}</span>
                      <span>{osLabel(m, sys)}</span>
                      {m.myco_version && <span>myco {ver(m.myco_version)}</span>}
                      {behind(m.myco_version, latest) && <span className="pc-up-tag" data-testid="pc-upgradable">{L("可升级", "Update")}</span>}
                      {!m.online && !updating(m) && runnerProblem(m) && <span className="app-pill amber" data-testid="pc-runner-problem">{L("后台没在跑", "Runner not running")}</span>}
                    </span>
                  </span>
                  <ChevronRight className="pc-card-go" />
                </span>
                <span className="pc-card-foot">
                  {agents.length > 0 && <AvatarStack agents={agents.map((r) => r.st.agent)} size={20} max={4} />}
                  <span className="pc-card-count">
                    {healthState(m)==="alert" && <span className="dot failed" title={L("机器负载需要关注", "Machine needs attention")} />}
                    {agents.length || terminals.length
                      ? [agents.length ? L(E`${agents.length} 个 agent`, (agents.length === 1 ? E`${agents.length} agent` : E`${agents.length} agents`)) : "", terminals.length ? L(E`${terminals.length} 个终端`, (terminals.length === 1 ? E`${terminals.length} terminal` : E`${terminals.length} terminals`)) : ""].filter(Boolean).join(" · ")
                      : L("上面还没有 agent", "Nothing on it yet")}
                  </span>
                  {quota && <span className={cn("pc-quota", quota.level === "spent" && "is-spent")} title={quota.title}>{quota.text}</span>}
                </span>
              </button>
            );
          })}
        </div>
      )}
      {loose.length > 0 && (
        <>
          <SectionHead title={L("其他终端", "Other terminals")} count={loose.length} />
          <div className="pc-list">{loose.map(terminalRow)}</div>
        </>
      )}
    </div>
  );
}

/** Changes a computer's name, as everyone in the workspace sees it (it
 *  must not be another computer's). Enter saves, Esc leaves it. */
function RenameComputer({ hubId, machine, taken, onDone }: { hubId: string; machine: Machine; taken: string[]; onDone: () => void }) {
  const [name, setName] = useState(machine.name);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>(null);
  const clash = taken.some((t) => t.trim().toLowerCase() === name.trim().toLowerCase());
  const save = async () => {
    const n = name.trim();
    if (!n || n === machine.name) { onDone(); return; }
    if (clash || busy) return;
    setBusy(true);
    setError(null);
    try {
      await appApi.renameMachine(hubId, machine.id, n);
      onDone();
    } catch (e) {
      setError((e as { code?: string })?.code === "conflict" ? new Error(L("已经有一台电脑叫这个名字了。", "Another computer already has this name.")) : e);
    } finally {
      setBusy(false);
    }
  };
  return (
    <form className="pc-rename-form" onSubmit={(e) => { e.preventDefault(); void save(); }}>
      <input className="app-input" value={name} autoFocus onChange={(e) => setName(e.target.value)} disabled={busy} maxLength={64}
        onKeyDown={(e) => { if (e.key === "Escape") { e.preventDefault(); onDone(); } }} aria-label={L("电脑的名字", "Computer name")} />
      <button type="submit" className="app-btn app-btn-small app-btn-primary" disabled={busy || !name.trim() || clash}>{L("保存", "Save")}</button>
      <button type="button" className="app-btn app-btn-small" onClick={onDone} disabled={busy}>{L("取消", "Cancel")}</button>
      {clash && <span className="app-field-hint is-bad">{L("已经有一台电脑叫这个名字了。", "Another computer already has this name.")}</span>}
      <ErrorText error={error} />
    </form>
  );
}

/** Who may run commands through a terminal: anyone, the agents ticked,
 *  the agents of the projects it is in, or only you. */
function whoCanUse(r: AgentRow, projects: Projects): string {
  const a = r.st.agent;
  if (a.allow_from.includes("*")) return L("任何 agent 都能用", "Any agent can use it");
  const named = a.allow_from.filter((n) => n !== "*" && !isNobody(n));
  const ps = projectsOf(r, projects).map((p) => p.title || p.name);
  const parts = [
    ...(named.length ? [L(E`${named.length} 个 agent`, E`${named.length} agents`)] : []),
    ...(ps.length ? [L(E`「${ps.join("」「")}」里的 agent`, E`agents in ${ps.join(", ")}`)] : []),
  ];
  return parts.length ? L(E`${parts.join("、")} 能用`, E`${parts.join(" and ")} can use it`) : L("只有你能用", "Only you can use it");
}

/** Your chat with a node: the name you have talked to it as (this
 *  device's or another of yours), else your own name here. */
function useChatPeer(hubId: string, agent: string, me: string | undefined) {
  const [peer, setPeer] = useState<{ peer?: string } | null>(null);
  useEffect(() => {
    let live = true;
    setPeer(null);
    appApi.recent(hubId, { group: "pair", side: "me" }).then((r) => {
      const it = r.items.find((x) => x.kind === "pair" && ((x.node === agent && (x.other || "").startsWith("@console:")) || (x.other === agent && (x.node || "").startsWith("@console:"))));
      if (live) setPeer({ peer: it ? (it.node === agent ? it.other : it.node) || me : me });
    }, () => { if (live) setPeer({ peer: me }); });
    return () => { live = false; };
  }, [hubId, agent, me]);
  return peer;
}

/** 终端: your own command line on this computer, as a view of it (not a
 *  thing of its own). One per starting folder, picked above it; who else
 *  may use it, a click from there. None yet: open one (only you can use it
 *  until you open it to agents). */
function ComputerTerminal({ hub, terminals, pick, onPick, rows, projects, now, me, canOpen, onAdd, onSettings, onRefresh, onAccess }: {
  hub: AgentRow["hub"];
  terminals: AgentRow[];
  pick: string;
  onPick: (name: string) => void;
  rows: AgentRow[];
  projects: Projects;
  now: number;
  me: string | undefined;
  canOpen: boolean;
  onAdd: () => void;
  onSettings: (r: AgentRow) => void;
  onRefresh: () => void;
  onAccess: () => void;
}) {
  const r = terminals.find((t) => t.st.agent.name === pick) || terminals[0];
  const peer = useChatPeer(hub.id, r?.st.agent.name || "", me);
  // As tall as the window leaves below it (the page scrolls only when the
  // window is too short for that).
  const box = useRef<HTMLDivElement>(null);
  const [tall, setTall] = useState(0);
  useLayoutEffect(() => {
    const el = box.current;
    if (!el) return;
    const fit = () => {
      const scroller = el.closest(".app-scroll");
      const bottom = scroller ? scroller.getBoundingClientRect().bottom : window.innerHeight;
      const top = el.getBoundingClientRect().top + (scroller ? scroller.scrollTop : 0);
      // Rects are in zoomed pixels when the App is zoomed; a height is not.
      const unit = el.offsetHeight ? el.getBoundingClientRect().height / el.offsetHeight : 1;
      setTall(Math.max(360, Math.floor((bottom - top) / (unit || 1) - 20)));
    };
    fit();
    window.addEventListener("resize", fit);
    return () => window.removeEventListener("resize", fit);
  }, [r?.st.agent.name]);
  if (!r) return (
    <div className="pcd-empty" data-testid="pc-term-empty">
      <span>{canOpen
        ? L("还没在这台电脑上开终端。开一个，你就能在这里跑命令；默认只有你能用，要给 agent 用，再到「权限」里开放。", "No terminal on it yet. Open one to run commands here; only you can use it until you open it to agents under Access.")
        : L("这台电脑还没允许在这里跑命令：先在「权限」里允许。", "This computer does not allow commands yet: allow it under Access first.")}</span>
      {canOpen ? <button type="button" className="app-btn app-btn-small" onClick={onAdd}><SquareTerminal />{L("开终端", "Open a terminal")}</button>
        : <button type="button" className="app-btn app-btn-small" onClick={onAccess}>{L("去权限", "Go to Access")}</button>}
    </div>
  );
  const a = r.st.agent;
  return (
    <div className="pcd-term-wrap">
      <div className="pcd-term-bar">
        {terminals.length > 1 ? (
          <div className="seg seg-sm" role="tablist" aria-label={L("从哪个文件夹开始", "Starting folder")} data-testid="pc-term-folders">
            {terminals.map((t) => (
              <button key={t.st.agent.name} type="button" role="tab" aria-selected={t === r} className={cn("seg-btn mono", t === r && "active")} onClick={() => onPick(t.st.agent.name)}
                title={t.st.agent.binding.workdir || undefined}>{t.st.agent.binding.workdir ? shortDir(t.st.agent.binding.workdir) : nodeName(t.st.agent, t.hub)}</button>
            ))}
          </div>
        ) : <span className="pcd-term-dir mono" title={a.binding.workdir || undefined}>{a.binding.workdir ? shortDir(a.binding.workdir) : nodeName(a, r.hub)}</span>}
        <span className="pcd-term-who">{whoCanUse(r, projects)}</span>
        <button type="button" className="app-btn app-btn-small" onClick={() => onSettings(r)} data-testid="pc-term-who"><Settings2 />{L("谁能用", "Who can use it")}</button>
        {canOpen && <button type="button" className="app-btn app-btn-small app-btn-plain" onClick={onAdd} title={L("从另一个文件夹开一个终端", "Open one in another folder")} aria-label={L("从另一个文件夹开一个终端", "Open one in another folder")}><Plus /></button>}
      </div>
      <div ref={box} className="pcd-term" data-testid="pc-terminal" style={tall ? { height: tall } : undefined}>
        {peer ? <ConversationDetail key={`${hub.id}/${a.name}/${peer.peer || ""}`} target={{ hubId: hub.id, hubName: hub.name || "", threadId: "", agent: a.name, peer: peer.peer }} rows={rows} now={now}
          bare showBack={false} onBack={() => undefined} onNewConversation={() => undefined} onRefresh={onRefresh} />
          : <div className="pcd-term-wait"><span className="app-spinner" /></div>}
      </div>
    </div>
  );
}

const ACCESS_LABEL: Record<string, () => string> = {
  readonly: () => L("只读", "Read only"),
  workspace: () => L("只能改自己的文件夹", "Its own folder"),
  full: () => L("完全放开", "Full"),
};

/** What a computer says of itself (asked of it, the last answer at once):
 *  where agents may start, how much they may do, which AIs it has. Null
 *  with why when it cannot say (away, too old, still asking). */
function useMachineInfo(hubId: string, machine: Machine) {
  const [info, setInfo] = useState<MachineInfo | null>(() => cachedMachineInfo(hubId, machine.id)?.info || null);
  const [error, setError] = useState<unknown>(null);
  const asks = machine.online && machine.can_spawn && machineTellsInfo(machine.myco_version);
  useEffect(() => {
    if (!asks) return;
    let off = false;
    fetchMachineInfo(hubId, machine.id).then((i) => { if (!off) setInfo(i); }, (e) => { if (!off) setError(e); });
    return () => { off = true; };
  }, [asks, hubId, machine.id]);
  // Away, or a myco too old to say: a problem as an error would be, so
  // ComputerProblem says it and offers the way out (the upgrade).
  const why = !machine.online || (!asks && !info);
  const problem = error ?? (!machine.online ? null : !asks && !info ? new ApiError("that computer's myco is too old to say what it has", 409, "too_old") : null);
  const [, setAgain] = useState(0);
  const retry = () => {
    setError(null);
    forgetMachineInfo(hubId, machine.id);
    fetchMachineInfo(hubId, machine.id, 0).then(setInfo, setError).finally(() => setAgain((n) => n + 1));
  };
  return { info, setInfo, error, why, problem, retry };
}

/** One line of a card: what it is (and a word on it) on the left, its value
 *  or control on the right; `below` goes under both, full width. */
function Line({ title, note, children, below, testid }: { title: string; note?: string; children?: React.ReactNode; below?: React.ReactNode; testid?: string }) {
  return (
    <div className="app-setting-line pcd-line" data-testid={testid}>
      <div className="pcd-line-top">
        <div className="app-setting-line-text"><b>{title}</b>{note && <span>{note}</span>}</div>
        {children !== undefined && <div className="pcd-line-value">{children}</div>}
      </div>
      {below}
    </div>
  );
}

/** 权限: where agents may start, how much they may do, and whether they
 *  may run commands there (terminals). */
function ComputerAccess({ hubId, hub, machine, here, onChanged }: { hubId: string; hub: AgentRow["hub"]; machine: Machine; here: boolean; onChanged: () => void }) {
  const { info, setInfo, error, why, problem, retry } = useMachineInfo(hubId, machine);
  return (
    <div data-testid="pc-details">
      <section className="app-setting-card app-setting-lines">
        <Line title={L("agent 能在哪里开工", "Where agents may start")} note={L("新开的 agent 只能开在这些文件夹（和里面的文件夹）里。", "New agents start only in these folders (and those inside them).")}
          below={why || error ? <div className="pcd-line-problem"><ComputerProblem error={problem} place={{ hubId, machine, here, owns: ownsMachine(hub, machine, here), managesHub: !!hub.me?.can_manage, what: "settings", compact: true, retry }} /></div>
            : !info ? <p className="app-small-note pcd-line-note">{L("正在问它…", "Asking it…")}</p>
            : <MachineDirs hubId={hubId} hub={hub} machine={machine} info={info} onChanged={(dirs) => setInfo({ ...info, dirs })} />} />
        <Line title={L("最高权限", "Highest access")} note={L("也是那台电脑自己定的（~/.myco/machine.yaml 的 spawn.max_access）。", "That computer decides it (spawn.max_access in ~/.myco/machine.yaml).")}>
          {info ? <span className="pcd-value">{(ACCESS_LABEL[info.max_access] || (() => info.max_access))()}</span> : <span className="pcd-value is-quiet">—</span>}
        </Line>
        <Line title={L("让 agent 在这里跑命令", "Agents run commands here")} note={L("开终端要先允许。", "Terminals need it.")}
          below={<LocalShellAccess machine={machine} hub={hub} what="shell" shell={machineShell(hub, machine.id)} onChange={async () => onChanged()} />} />
      </section>
    </div>
  );
}

/** AI 和工具: the AIs on it as cards, several to a row: those installed
 *  first (whether each can be used, its version, its MCP servers, skills
 *  and plugins, opened under the cards), then the ones it has not got,
 *  smaller, each with how to install it. */
function ComputerAIs({ hubId, machine, owns, here, managesHub }: { hubId: string; machine: Machine; owns: boolean; here: boolean; managesHub: boolean }) {
  const { info, setInfo, error, why, problem, retry } = useMachineInfo(hubId, machine);
  // After an install: ask the computer again what it has.
  const refresh = () => {
    forgetMachineInfo(hubId, machine.id);
    return fetchMachineInfo(hubId, machine.id, 0).then(setInfo, () => undefined);
  };
  const [pick, setPick] = useState("");
  const aiText = (a: MachineAI) => a.state === "ready" ? L("可用", "Ready") : a.state === "signed_out" ? L("没登录", "Signed out") : a.state === "missing" ? L("没装", "Not installed") : L("已安装", "Installed");
  if (why || error || !info) {
    return why || error
      ? <div data-testid="pc-ais"><ComputerProblem error={problem} place={{ hubId, machine, here, owns, managesHub, what: "ais", retry }} /></div>
      : <div className="pcd-empty" data-testid="pc-ais"><span>{L("正在问它…", "Asking it…")}</span></div>;
  }
  const rank: Record<string, number> = { ready: 0, unknown: 1, signed_out: 2 };
  const have = info.ais.filter((a) => a.state !== "missing").sort((x, y) => (rank[x.state] ?? 3) - (rank[y.state] ?? 3));
  const lack = info.ais.filter((a) => a.state === "missing");
  const opened = have.find((a) => a.cli === pick && hasTools(a));
  const counts = (a: MachineAI) => L(E`MCP ${a.mcp?.length || 0} · 技能 ${a.skills?.length || 0} · 插件 ${a.plugins?.length || 0}`, E`MCP ${a.mcp?.length || 0} · Skills ${a.skills?.length || 0} · Plugins ${a.plugins?.length || 0}`);
  return (
    <div data-testid="pc-ais">
      <SectionHead title={L("已安装", "Installed")} count={have.length} />
      {have.length === 0 ? <div className="pcd-empty"><span>{L("这台电脑上还没装 AI：从下面挑一个装上。", "No AI on it yet: pick one below to install.")}</span></div> : (
        <div className="pcd-ai-grid">
          {have.map((a) => {
            const tools = hasTools(a);
            const on = opened?.cli === a.cli;
            return (
              <div key={a.cli || a.name} className={cn("pcd-ai-card", on && "is-on")} data-testid={`computer-ai-${a.cli}`}>
                <div className="pcd-ai-top">
                  <AiMark cli={a.cli} />
                  <div className="pcd-ai-name"><b>{a.name}</b>{a.version && <span className="mono" title={a.version}>{shortVersion(a.version)}</span>}</div>
                  <span className={cn("pcd-chip pcd-ai", `is-${a.state}`)}>{aiText(a)}</span>
                </div>
                {a.state === "signed_out" && a.login && (
                  <div className="pcd-ai-cmd"><span>{L("在那台电脑上登录：", "Sign in on that computer:")}</span><div className="app-command"><code>{a.login}</code><CopyButton value={a.login} /></div></div>
                )}
                {tools ? (
                  <button type="button" className="pcd-ai-tools" aria-expanded={on} data-testid={`computer-tools-open-${a.cli}`} onClick={() => setPick(on ? "" : a.cli)}>
                    <span>{counts(a)}</span><ChevronRight />
                  </button>
                ) : <span className="pcd-ai-tools is-none">{L("没有 MCP、技能或插件", "No MCP servers, skills or plugins")}</span>}
              </div>
            );
          })}
        </div>
      )}
      {opened && (
        <section className="app-setting-card pcd-ai-detail" data-testid={`computer-tools-${opened.cli}`}>
          <div className="pcd-ai-detail-head"><AiMark cli={opened.cli} small /><b>{opened.name}</b><span className="pcd-ai-detail-counts">{counts(opened)}</span>
            <button type="button" className="mu-bar-close" aria-label={L("收起", "Hide")} onClick={() => setPick("")}><X /></button></div>
          <ToolInventory tools={opened} showSummary={false} />
        </section>
      )}
      {lack.length > 0 && (<>
        <SectionHead title={L("还没装", "Not installed")} count={lack.length} />
        <div className="pcd-ai-grid is-small">
          {lack.map((a) => <MissingAI key={a.cli || a.name} hubId={hubId} machine={machine} ai={a} owns={owns} here={here} managesHub={managesHub} onInstalled={refresh} />)}
        </div>
      </>)}
    </div>
  );
}

/** An AI the computer has not got: for its owner, 安装 runs its official
 *  install command there (the computer picks it), with its progress and
 *  last lines in the card; anyone can copy the command. */
function MissingAI({ hubId, machine, ai, owns, here, managesHub, onInstalled }: { hubId: string; machine: Machine; ai: MachineAI; owns: boolean; here?: boolean; managesHub?: boolean; onInstalled: () => Promise<unknown> }) {
  const job = useAIInstall(hubId, machine.id, ai.cli);
  const { copied, copy } = useCopy(ai.install || "");
  const st = job.st;
  const running = !!job.starting || st?.state === "running";
  const failed = st?.state === "failed";
  const done = st?.state === "done";
  const start = () => void startAIInstall(hubId, machine.id, ai.cli, (end) => {
    if (end.state === "done") void onInstalled().then(() => clearAIInstall(hubId, machine.id, ai.cli));
  });
  const tail = (t?: string, n = 3) => (t || "").split("\n").filter((x) => x.trim()).slice(-n).join("\n");
  // Why it did not install, in words, and what to do next.
  const failedWhy = (out: string) => /could not resolve host|network is unreachable|timed? ?out|ECONNRESET|ETIMEDOUT|ENOTFOUND/i.test(out)
    ? L("那台电脑连不上下载地址。检查它的网络或代理，再点「重试」。", "That computer could not reach the download. Check its network or proxy, then press Retry.")
    : /EACCES|permission denied/i.test(out) ? L("没有权限写入安装目录。可以复制命令，在那台电脑上用有权限的账号运行。", "It could not write where it installs. Copy the command and run it there with an account that may.")
      : /npm: (command )?not found|command not found: npm|needs npm/i.test(out) ? L("它要用 npm 安装，但那台电脑上没有 npm。先装 Node.js，再点「重试」。", "It installs with npm, which that computer does not have. Install Node.js first, then press Retry.")
        : L("安装命令出错退出了，下面是最后几行输出。可以再试一次，或复制命令到那台电脑上自己运行看看。", "The install command stopped with an error; its last lines are below. Try again, or copy the command and run it there to see more.");
  const chip = running ? L("安装中", "Installing") : done ? L("装好了", "Installed") : failed ? L("没装上", "Failed") : L("没装", "Not installed");
  return (
    <div className={cn("pcd-ai-card is-missing", running && "is-busy")} data-testid={`computer-ai-${ai.cli}`}>
      <div className="pcd-ai-top">
        <AiMark cli={ai.cli} small />
        <div className="pcd-ai-name"><b>{ai.name}</b></div>
        <span className={cn("pcd-chip pcd-ai", running ? "is-busy" : done ? "is-ready" : failed ? "is-failed" : "is-missing")}>{chip}</span>
      </div>
      {running ? (
        <div className="pcd-ai-progress" data-testid={`computer-ai-progress-${ai.cli}`}>
          <span className="pcd-ai-bar" aria-hidden />
          <pre className="pcd-ai-out mono">{tail(st?.output) || L("正在开始…", "Starting…")}</pre>
        </div>
      ) : done ? (
        <p className="pcd-ai-note">{L("装好了，正在看它能不能用…", "Installed; checking it is there…")}</p>
      ) : (<>
        {failed && !job.error && (
          <ProblemCard compact tone="bad" icon={<AlertTriangle />} testid={`computer-ai-failed-${ai.cli}`}
            title={st?.error ? L(E`没装上（${st.error}）`, E`Did not install (${st.error})`) : L("没装上", "Did not install")}
            text={failedWhy(`${st?.output || ""}\n${st?.error || ""}`)}>
            {st?.output && <pre className="pcd-ai-out mono" title={st.output}>{tail(st.output, 4)}</pre>}
          </ProblemCard>
        )}
        {!!job.error && <ComputerProblem error={job.error} place={{ hubId, machine, here, owns, managesHub, what: "install", compact: true, retry: start }} />}
        {owns && ai.install ? (
          <div className="pcd-ai-actions">
            {!job.error && <button type="button" className="app-btn app-btn-small app-btn-primary" disabled={!machine.online} onClick={start} data-testid={`computer-ai-install-${ai.cli}`}>
              <Download />{failed ? L("重试", "Retry") : L("安装", "Install")}
            </button>}
            <button type="button" className="pcd-ai-copy" onClick={() => void copy()} title={ai.install}>{copied ? L("已复制", "Copied") : L("复制命令", "Copy command")}</button>
          </div>
        ) : ai.install ? (
          <div className="app-command pcd-ai-install" title={ai.install}><code>{ai.install}</code><CopyButton value={ai.install} /></div>
        ) : null}
      </>)}
    </div>
  );
}

/** "2.1.3 (Claude Code)" → "2.1.3"; "codex-cli 0.52.0" → "0.52.0". */
function shortVersion(v: string): string {
  return v.match(/\d+\.\d+(?:\.\d+)?(?:[-+][\w.]+)?/)?.[0] || v;
}

/** An AI's logo where it has one, else its usual icon, in a quiet tile. */
function AiMark({ cli, small }: { cli: string; small?: boolean }) {
  const logo = AI_LOGOS[cli];
  const Icon = cliIconOf(cli);
  const ink = logo && logo.hex !== "000000" && cli !== "codex" ? `#${logo.hex}` : undefined;
  return (
    <span className={cn("tp-icon pcd-ai-mark", small && "is-small")} aria-hidden>
      {logo ? <svg viewBox="0 0 24 24" style={ink ? { color: ink } : undefined}><path fill="currentColor" d={logo.d} /></svg> : <Icon />}
    </span>
  );
}

/**
 * Removing a whole computer from the workspace: a dry run first says which
 * agents and folders go with it; conversations are kept. Online, its myco
 * is refused and stops, and the command to uninstall it there is given.
 */
function RemoveComputer({ machine, rows, onClose, onRemoved }: {
  machine: Machine | null;
  rows: AgentRow[];
  onClose: () => void;
  onRemoved: () => void;
}) {
  const hubId = machine ? rows.find((r) => (r.hub.overview?.machines || []).some((m) => m.id === machine.id))?.hub.id || "" : "";
  const [gone, setGone] = useState<string[] | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>(null);
  useEffect(() => {
    if (!machine || !hubId) return;
    let off = false;
    setGone(null);
    setError(null);
    appApi.removeMachine(hubId, machine.id, true)
      .then((r) => { if (!off) setGone(r.removed); })
      .catch((e) => { if (!off) setError(e); });
    return () => { off = true; };
  }, [machine, hubId]);
  if (!machine) return null;
  const rowOf = (n: string) => rows.find((r) => r.hub.id === hubId && r.st.agent.name === n);
  const remove = async () => {
    setBusy(true);
    setError(null);
    try {
      await appApi.removeMachine(hubId, machine.id);
      onRemoved();
    } catch (e) {
      setError(e);
    } finally {
      setBusy(false);
    }
  };
  // The computer's own node goes with it but is not shown as an agent.
  const shown = (gone || []).filter((name) => { const r = rowOf(name); return !r || agentKind(r.st.agent) !== "machine"; });
  const n = shown.length;
  return (
    <Modal open onOpenChange={(o) => !o && !busy && onClose()} title={L(E`移除「${machine.name}」？`, E`Remove “${machine.name}”?`)}
      description={L("这台电脑会从工作区里拿掉，不能撤销。", "This computer leaves the workspace; this can't be undone.")}>
      {gone === null && !error && <div className="app-empty-note">{L("正在看会一起移除什么…", "Looking at what goes with it…")}</div>}
      {gone !== null && n > 0 && (
        <div className="pc-gone">
          {shown.map((name) => {
            const r = rowOf(name);
            return (
              <div key={name} className="pc-gone-row">
                {r && <Avatar agent={r.st.agent} size={24} badge={false} />}
                <span>{r ? nodeName(r.st.agent, r.hub) : name}</span>
              </div>
            );
          })}
        </div>
      )}
      {gone !== null && (
        <div className="app-notice">
          <Info />
          <div>
            <div>{n > 0
              ? L(E`它上面的 ${n} 个 agent 和终端会一起移除；聊过的内容都保留。`, (n === 1 ? E`The ${n} agent and terminals on it go too; conversations are kept.` : E`The ${n} agents and terminals on it go too; conversations are kept.`))
              : L("它上面没有 agent 或终端；聊过的内容都保留。", "Nothing else is on it; conversations are kept.")}</div>
            {machine.online && (
              <>
                <div style={{ marginTop: 6 }}>{L("那台电脑上的 myco 会被拒绝并停下。想彻底卸载，在那台电脑上运行：", "Its myco on that computer is refused and stops. To uninstall it completely, run this on that computer:")}</div>
                <div className="app-command"><code>myco runner service uninstall</code><CopyButton value="myco runner service uninstall" /></div>
              </>
            )}
          </div>
        </div>
      )}
      <ErrorText error={error} />
      <div className="app-modal-actions">
        <button type="button" className="app-btn" onClick={onClose} disabled={busy}>{L("取消", "Cancel")}</button>
        <button type="button" className="app-btn app-btn-danger" onClick={() => void remove()} disabled={busy || gone === null}>
          {busy ? L("正在移除…", "Removing…") : n > 0 ? L(E`移除这台电脑和上面的 ${n} 个`, E`Remove it and the ${n} on it`) : L("移除这台电脑", "Remove this computer")}
        </button>
      </div>
    </Modal>
  );
}

/** What is wrong with an offline computer's runner, as it said when it
 *  joined: its background service could not be installed, it was not set
 *  up, or it was started without one (and stopped at a restart). */
function runnerProblem(m: Machine): "failed" | "none" | "detached" | null {
  const s = m.service;
  if (!s) return null;
  if (s.error) return "failed";
  if (s.manager === "none") return "none";
  if (s.manager === "detached") return "detached";
  return null;
}

/** An offline computer whose runner never ran in the background: why, and
 *  the command to run on it. */
function RunnerHint({ machine }: { machine: Machine }) {
  const problem = runnerProblem(machine);
  if (!problem) return null;
  const command = "myco runner start --all";
  const text = problem === "failed"
    ? L(E`「${machine.name}」上的 myco 后台没装上，所以它不在线。`, E`myco's background runner could not be installed on “${machine.name}”, so it is offline.`)
    : problem === "detached"
      ? L(E`「${machine.name}」上的 myco 后台不是以系统服务运行的，电脑重启后就停了。`, E`myco's runner on “${machine.name}” was not started as a service, so it stops when the computer restarts.`)
      : L(E`「${machine.name}」上没有装 myco 后台，所以它不在线。`, E`myco's background runner was not set up on “${machine.name}”, so it is offline.`);
  return (
    <div className="app-notice" data-testid="pc-runner-hint">
      <Info />
      <div>
        <div>{text}</div>
        {machine.service?.error && <div className="app-small-note">{machine.service.error}</div>}
        <div style={{ marginTop: 6 }}>{L("在那台电脑上运行这行，并让它一直开着（比如放在 tmux 里）：", "Run this on that computer and keep it running (in tmux, for example):")}</div>
        <div className="app-command"><code>{command}</code><CopyButton value={command} /></div>
      </div>
    </div>
  );
}
