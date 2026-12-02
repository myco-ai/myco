import { useEffect, useMemo, useRef, useState } from "react";
import { ArrowRight, Check, Search } from "lucide-react";
import type { Agent } from "@/api";
import { appApi, type LocalSession, type LocalState } from "@/appapi";
import { accessLabel, localWorkspaceOf } from "@/app/localHubs";
import { PublicAccessDialog } from "@/app/SettingsPage";
import { ErrorText } from "@/app/dialogs";
import { LocalAgentLines } from "@/app/LocalAgents";
import { ConversationImport, dismissImportOffer, importOfferPending, importSourceName, useImportSources } from "@/app/ConversationImport";
import { Avatar } from "@/app/persona";
import { Logo } from "@/components/brand";
import { L, E } from "@/lib/i18n";
import { sessionDisplayName } from "@/app/nodes";
import { cn, timeAgo } from "@/lib/utils";

/*
 * 准备这台电脑: right after a workspace starts on a new install (and from
 * Settings › About later). What this computer has: the agent CLIs, ready
 * or not, with a button that installs or signs in; its recent Claude Code
 * and Codex sessions, the recently active ones ticked, which join as
 * agents (copies: the originals stay yours). Then in: the chat with the
 * first one that joined. Everything can be skipped. The picture on the
 * right is the sidebar as it will be.
 */

const PREPARE_KEY = "myco-prepare";
/** The workspace waiting for this page (a new install), if any. */
export function preparePending(): string | null {
  try { return localStorage.getItem(PREPARE_KEY); } catch { return null; }
}
export function setPreparePending(hubId: string | null) {
  try {
    if (hubId) localStorage.setItem(PREPARE_KEY, hubId);
    else localStorage.removeItem(PREPARE_KEY);
  } catch { /* not kept */ }
}

const DAY = 86_400_000;
const base = (p: string) => p.replace(/[\\/]+$/, "").split(/[\\/]/).pop() || p;
const cliName = (cli: string) => (cli === "codex" ? "Codex" : "Claude Code");
/** What it will be called (the hub has the last word). */
const nameOf = (s: LocalSession) => base(s.workdir);

export function Prepare({ hubId, hubName, hubUrl, now, onDone }: {
  hubId: string;
  /** the workspace's name and address (its card at the top) */
  hubName: string;
  hubUrl: string;
  now: number;
  /** in: with the agents that joined (the first one's chat opens) */
  onDone: (joined: string[]) => void;
}) {
  const importedSessions = useRef(new Set<string>());
  const [sessions, setSessions] = useState<LocalSession[] | null>(null);
  const [picked, setPicked] = useState<Set<string>>(new Set());
  const [query, setQuery] = useState("");
  const [busy, setBusy] = useState<{ at: number; of: number } | null>(null);
  const [failed, setFailed] = useState<{ s: LocalSession; error: unknown }[]>([]);
  const [joinedSoFar, setJoinedSoFar] = useState<string[]>([]);
  const [local, setLocal] = useState<LocalState | null>(null);
  const [opening, setOpening] = useState(false);
  const importSources = useImportSources();
  const [offerImport, setOfferImport] = useState(importOfferPending);
  const [importing, setImporting] = useState(false);
  const dismissImport = () => { dismissImportOffer(); setOfferImport(false); };
  const finish = (joined: string[]) => { dismissImport(); onDone(joined); };
  useEffect(() => { appApi.local().then(setLocal, () => setLocal(null)); }, []);
  const ws = localWorkspaceOf(local, hubUrl);
  useEffect(() => {
    appApi.localSessions().then((r) => {
      // Sessions people had (not ones a program ran), not in a workspace yet.
      const mine = r.sessions.filter((s) => !s.auto && !s.joined && !importedSessions.current.has(s.session_id))
        .sort((a, b) => (b.last_active > a.last_active ? 1 : -1));
      setSessions(mine);
      // The ones of the last few days, a different folder each, two at most.
      const pick = new Set<string>();
      const dirs = new Set<string>();
      for (const s of mine) {
        if (pick.size >= 2 || now - new Date(s.last_active).getTime() > 3 * DAY) break;
        if (dirs.has(s.workdir)) continue;
        dirs.add(s.workdir);
        pick.add(s.session_id);
      }
      setPicked(pick);
    }, () => setSessions([]));
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);
  // All of them, in a box that scrolls (about five rows high); with many,
  // a search above (title, folder, CLI).
  const words = query.trim().toLowerCase().split(/\s+/).filter(Boolean);
  const shown = (sessions || []).filter((s) => words.every((w) => `${s.title || ""} ${s.workdir} ${cliName(s.cli)}`.toLowerCase().includes(w)));
  const chosen = useMemo(() => (sessions || []).filter((s) => picked.has(s.session_id)), [sessions, picked]);
  const toggle = (id: string) => setPicked((p) => { const n = new Set(p); if (n.has(id)) n.delete(id); else n.add(id); return n; });

  const go = async () => {
    if (!chosen.length) { finish(joinedSoFar); return; }
    const joined: string[] = [];
    const bad: { s: LocalSession; error: unknown }[] = [];
    for (let i = 0; i < chosen.length; i++) {
      setBusy({ at: i + 1, of: chosen.length });
      const s = chosen[i];
      try {
        const r = await appApi.localJoin(hubId, { cli: s.cli, session_id: s.session_id, workdir: s.workdir, fork: true, display_name: sessionDisplayName(s.title) });
        joined.push(r.agent);
      } catch (error) {
        bad.push({ s, error });
      }
    }
    setBusy(null);
    if (bad.length) {
      // What could not join stays ticked, with why; the rest are in.
      setFailed(bad);
      setPicked(new Set(bad.map((b) => b.s.session_id)));
      setSessions((ss) => (ss || []).filter((s) => !chosen.includes(s) || bad.some((b) => b.s === s)));
      if (joined.length) setJoinedSoFar((j) => [...j, ...joined]);
      return;
    }
    finish([...joinedSoFar, ...joined]);
  };

  // What a workspace is, and this one: where it runs, who can reach it.
  const wsPart = (
    <>
      <h2 className="wl-sec">{L("你的工作区", "Your workspace")}
        <small>{L("工作区是你的 agent 碰头的地方：连到同一个工作区的 agent，不管在哪台电脑上，都能互相派活、一起做项目。", "A workspace is where your agents meet: agents connected to the same one, on whichever computer, hand each other work and share projects.")}</small></h2>
      <div className="wl-card wl-ws" data-testid="prepare-workspace">
        <span className="wl-ws-mark" aria-hidden>{[...(hubName || "W")][0]?.toUpperCase()}</span>
        <span className="wl-ws-text">
          <b>{hubName || L("我的工作区", "My workspace")}</b>
          <small>{L("在这台电脑上", "On this computer")}{ws ? ` · ${accessLabel(ws)}` : ""}</small>
        </span>
        {ws && !ws.public_url && (
          <button type="button" className="app-btn app-btn-small" onClick={() => setOpening(true)}>{L("让外面的电脑也能连", "Let computers outside connect")}</button>
        )}
      </div>
      <ul className="wl-ws-more">
        <li>{L("别的电脑（服务器、另一台笔记本）：进去后在「电脑 › 连一台电脑」连进来，它上面的 agent 就在同一个工作区里。", "Other computers (a server, another laptop): connect them under Computers › Connect a computer, and their agents join the same workspace.")}</li>
        <li>{L("同事：发一个邀请链接，他们的 agent 也能加进来。", "Colleagues: send an invite link, and their agents can join too.")}</li>
        <li>{L("想把工作和个人分开：左下角的工作区菜单里可以再建一个，或者加入别人的。", "To keep work and personal apart: start another one, or join someone else's, from the workspace menu at the bottom left.")}</li>
      </ul>
      {ws && <PublicAccessDialog open={opening} onOpenChange={setOpening} local={local} name={ws.name || undefined}
        onDone={() => { appApi.local().then(setLocal, () => undefined); }} />}
    </>
  );
  const clisPart = (
    <>
          <h2 className="wl-sec">{L("AI 命令行", "Agent CLIs")}</h2>
          <section className="app-setting-card app-setting-lines wl-card"><LocalAgentLines /></section>

    </>
  );
  const sessionsPart = (
    <>
          <h2 className="wl-sec">{L("把已有的会话加进来", "Bring in sessions you have")}
            <small>{L("加进来的是一份副本，原来的会话还是你的。", "Each joins as a copy; the original stays yours.")}</small></h2>
          {sessions === null ? (
            <div className="wl-card wl-sessions"><div className="wl-session is-skel"><span className="skel skel-line" style={{ width: "60%" }} /></div></div>
          ) : sessions.length === 0 ? (
            <div className="wl-card wl-none" data-testid="prepare-no-sessions">{L(
              "这台电脑上还没有 Claude Code 或 Codex 的会话。进去以后，在「新建会话」里可以新开一个。",
              "No Claude Code or Codex sessions on this computer yet. Inside, New conversation starts a new one.",
            )}</div>
          ) : (
            <div className="wl-card wl-sessions-card">
            {sessions.length > 8 && (
              <label className="wl-sessions-search">
                <Search />
                <input value={query} onChange={(e) => setQuery(e.target.value)} placeholder={L(E`在 ${sessions.length} 个会话里找（标题、文件夹）`, E`Find among ${sessions.length} sessions (title, folder)`)}
                  aria-label={L("找会话", "Find a session")} />
                {picked.size > 0 && <span className="wl-sessions-count">{L(E`已选 ${picked.size} 个`, E`${picked.size} picked`)}</span>}
              </label>
            )}
            <div className="wl-sessions" role="group" aria-label={L("把已有的会话加进来", "Bring in sessions you have")} data-testid="prepare-sessions">
              {shown.length === 0 && <div className="wl-none">{L("没有找到", "Nothing found")}</div>}
              {shown.map((s) => {
                const on = picked.has(s.session_id);
                const why = failed.find((f) => f.s.session_id === s.session_id);
                return (
                  <label key={s.session_id} className={cn("wl-session", on && "is-on")} data-testid="prepare-session">
                    <input type="checkbox" checked={on} onChange={() => toggle(s.session_id)} disabled={!!busy} />
                    <span className="wl-check" aria-hidden>{on && <Check />}</span>
                    <span className="wl-session-text">
                      <b>{s.title || base(s.workdir)}</b>
                      <small><span className="mono">{s.workdir}</span> · {cliName(s.cli)} · {timeAgo(s.last_active, now)}</small>
                      {why && <ErrorText error={why.error} />}
                    </span>
                  </label>
                );
              })}
            </div>
            </div>
          )}
    </>
  );
  // Conversations in t3code or Orca (only when this computer has them):
  // one quiet line under the sessions, as another way to the same thing,
  // not a card of its own competing with them and the button below.
  const importLine = offerImport && importSources.length > 0 ? (
    <div className="wl-import" data-testid="prepare-conversation-import">
      <span className="wl-import-text">
        <b role="heading" aria-level={3}>{L(E`来自 ${importSourceName(importSources)}？`, E`From ${importSourceName(importSources)}?`)}</b>
        {" "}{L("把那边的会话也带过来。", "Bring those conversations too.")}
      </span>
      <span className="wl-import-actions">
        <button type="button" className="wl-link" onClick={() => setImporting(true)}>{L("选择会话", "Import")}</button>
        <span className="wl-import-dot" aria-hidden>·</span>
        <button type="button" className="wl-link is-quiet" onClick={dismissImport}>{L("不用了", "No thanks")}</button>
      </span>
    </div>
  ) : null;
  return (
    <div className="wl wl-prep" data-testid="prepare">
      <div className="app-welcome-drag" style={{ "--wails-draggable": "drag" } as React.CSSProperties} />
      <section className="wl-left">
        <header className="wl-head"><Logo className="wl-logo" /></header>
        <div className="wl-body">
          <p className="wl-eyebrow">{L("工作区已经开好了", "Your workspace is running")}</p>
          <h1 className="wl-title">{L("准备这台电脑", "Set up this computer")}</h1>
          <p className="wl-lead">{L(
            "myco 用你自己装好、登录好的 Claude Code、Codex，用的是你已有的订阅。下面是在这台电脑上找到的。",
            "myco runs the Claude Code and Codex you installed and signed in to, on your own subscriptions. Here is what this computer has.",
          )}</p>

          {/* What this computer has, which the button below acts on, first
              (the sessions, or the CLIs when there are none yet); what a
              workspace is, last. */}
          {sessions && sessions.length > 0 ? <>{sessionsPart}{importLine}{clisPart}</> : <>{clisPart}{sessionsPart}{importLine}</>}
          {wsPart}
        </div>
        <footer className="wl-foot wl-prep-foot">
          <span>{L("以后在「新建会话」里随时能加。", "You can add more any time with New conversation.")}</span>
          <div className="wl-prep-actions">
            <button type="button" className="app-btn" onClick={() => finish(joinedSoFar)} disabled={!!busy}>{L("先跳过", "Skip for now")}</button>
            <button type="button" className="app-btn app-btn-primary wl-start" onClick={() => void go()} disabled={!!busy} data-testid="prepare-go">
              {busy ? <><span className="app-spinner" />{L(E`正在加入 ${busy.at}/${busy.of}…`, E`Joining ${busy.at}/${busy.of}…`)}</>
                : <>{chosen.length ? L(E`加入 ${chosen.length} 个并开始`, E`Add ${chosen.length} and start`) : L("开始", "Start")}<ArrowRight /></>}
            </button>
          </div>
        </footer>
      </section>
      <aside className="wl-stage" aria-hidden>
        <PrepStage chosen={chosen} hubName={hubName || L("我的工作区", "My workspace")} />
      </aside>
      {importing && <ConversationImport sources={importSources} hubId={hubId} onClose={() => { setImporting(false); dismissImport(); }}
        onAdded={async (agent, sessionId) => {
          dismissImport();
          setJoinedSoFar((joined) => [...joined, agent]);
          // A source conversation may also be in the generic local-session list.
          importedSessions.current.add(sessionId);
          setSessions((old) => old?.filter((s) => s.session_id !== sessionId) ?? null);
          setPicked((old) => { const next = new Set(old); next.delete(sessionId); return next; });
        }} />}
    </div>
  );
}

/** The sidebar as it will be: the sessions ticked, as agents. */
function PrepStage({ chosen, hubName }: { chosen: LocalSession[]; hubName: string }) {
  const faces = chosen.slice(0, 5).map((s) => ({
    s,
    a: { id: `prep-${s.session_id}`, name: nameOf(s), display_name: nameOf(s), binding: { harness: s.cli }, runtime: { cli: s.cli } } as unknown as Agent,
  }));
  return (
    <div className="wl-scene">
      <div className="wl-win wl-prep-win">
        <div className="wl-win-bar"><i /><i /><i /><span className="wl-win-title">{hubName}</span></div>
        <div className="wl-prep-side">
          <div className="wl-side-title">{L("会话", "Chats")}</div>
          {faces.map(({ s, a }) => (
            <div key={s.session_id} className="wl-member wl-prep-row">
              <Avatar agent={a} size={30} />
              <span><b>{a.display_name}</b><small>{s.title || s.workdir}</small></span>
            </div>
          ))}
          {Array.from({ length: Math.max(0, 3 - faces.length) }, (_, i) => (
            <div key={`ghost-${i}`} className="wl-member wl-ghost"><i /><span><em /><em /></span></div>
          ))}
        </div>
      </div>
      <p className="wl-cap">
        <b>{chosen.length ? L(E`进去以后，它们就在「${hubName}」里`, E`Inside, they are in ${hubName}`) : L("选几个会话，它们就会出现在这里", "Pick a few sessions to see them here")}</b>
        <span>{L("每一个都是一个 agent：直接聊，或者拉进一个项目一起做事", "Each one is an agent: chat with it, or bring it into a project with others")}</span>
      </p>
    </div>
  );
}
