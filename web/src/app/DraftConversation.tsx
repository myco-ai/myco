import { useImeGuard } from "@/app/useImeGuard";
import { TraceView } from "@/app/TraceView";
import { useEffect, useLayoutEffect, useRef, useState } from "react";
import { ArrowUp, Bot, Check, ChevronDown, ChevronRight, Cloud, Eye, Folder, FolderPlus, Laptop, Plus, Download, ShieldCheck, ShieldOff, Sparkles, X } from "lucide-react";
import { effortChoices, effortLabel, modelChoices, modelName } from "@/app/RunSettings";
import { ApiError, appApi, type LocalSession, type LocalState, type MachineInfo, type SpawnCli } from "@/appapi";
import type { Machine, Message, Project, RuntimeAccess } from "@/api";
import type { AgentRow } from "@/app/types";
import type { HubOverview } from "@/appapi";
import { machinesOfHub, thisComputerId } from "@/app/nodes";
import { COMMON_CLIS, NEW_CLIS, finishProjectMembership, autoFolder, insideDirs, shortDir, usedFolders } from "@/app/AddToProject";
import { LocalAgentLines } from "@/app/LocalAgents";
import { askable, cachedMachineInfo, fetchMachineInfo } from "@/app/machineInfoCache";
import { knownLocalSessions, loadLocalSessions } from "@/app/localSessions";
import { machineMakesFolders } from "@/app/hubVersion";
import { AttachButton, AttachList, dropFiles, pastedFiles, useAttachments } from "@/app/attach";
import { useAutoGrow } from "@/app/autogrow";
import { fitMenu } from "@/app/fitMenu";
import { ErrorText } from "@/app/dialogs";
import { ClaudeAuthFix, isClaudeAuthError } from "@/app/ClaudeAuthFix";
import { localPreferences } from "@/lib/localPreferences";
import { L, E } from "@/lib/i18n";
import { cn } from "@/lib/utils";
import { draftOf, keepDraft } from "@/app/drafts";
import { currentNewConversation, newConversationKey, setNewConversation, useNewConversations, type NewConversation } from "@/app/newConversation";
import { MessageContent } from "@/app/Markdown";
import { MessageAttachments } from "@/app/attachments";

/** What a draft picked last time, per workspace: the next one starts there. */
interface Last { machine?: string; cli?: SpawnCli; dirs?: Record<string, string>;
  /** per AI: the model and effort picked ("" its own default) */
  models?: Record<string, { model?: string; effort?: string }>;
  access?: RuntimeAccess }
const LAST_KEY = "myco-draft-last";
function readLast(hubId: string): Last {
  try { return (JSON.parse(localPreferences.getItem(LAST_KEY) || "{}") as Record<string, Last>)[hubId] || {}; } catch { return {}; }
}
function keepLast(hubId: string, next: Last) {
  try {
    const all = JSON.parse(localPreferences.getItem(LAST_KEY) || "{}") as Record<string, Last>;
    all[hubId] = next;
    localPreferences.setItem(LAST_KEY, JSON.stringify(all));
  } catch { /* not kept */ }
}

/** A conversation's name from its first message: the first line, short. */
export function nameFromMessage(text: string): string | undefined {
  const line = text.split("\n").map((l) => l.trim()).find(Boolean) || "";
  const chars = Array.from(line.replace(/\s+/g, " "));
  if (!chars.length) return undefined;
  return chars.length > 18 ? chars.slice(0, 18).join("").trim() + "…" : chars.join("");
}

const RANK: Record<string, number> = { readonly: 1, workspace: 2, full: 3 };

/**
 * A new conversation before it exists (as t3code and Claude Code start
 * one): no dialog, the caret in the box. Where it runs (computer, AI,
 * folder) sits under the box, picked already from what was used last
 * (else this computer, Claude Code and a new folder), a click to change.
 * The session starts when the first message is sent, named after it, and
 * that message is its first task. Bringing in a session that already
 * exists, another computer or an AI elsewhere is a step aside: the
 * computer's menu, the header, or a quiet line when this computer has
 * recent sessions not brought in (the 新建会话 dialog, as before).
 */
export function DraftConversation({ hubId, hub, project, rows, machineId, headActions, onClose, onCreated, onImport }: {
  hubId: string;
  /** the workspace (its computers), also before it has any agent */
  hub?: HubOverview;
  /** the project it starts in (else among the loose ones) */
  project?: Project;
  rows: AgentRow[];
  /** a computer to start on (from its page) */
  machineId?: string;
  /** a pane's own buttons (in a project, beside the coordinator): they
   *  close it, so no ✕ of its own */
  headActions?: React.ReactNode;
  onClose: () => void;
  /** made and its first message sent (or not: then it is said) */
  onCreated: (message: Message) => void;
  /** the dialog: "connect", "elsewhere", "m:<id>", or the sessions here */
  onImport: (start?: string) => void;
}) {
  const ov = hub || rows.find((r) => r.hub.id === hubId)?.hub;
  const machines = ov ? machinesOfHub(ov) : [];
  const [local, setLocal] = useState<LocalState | null>(null);
  useEffect(() => { appApi.local().then(setLocal).catch(() => setLocal(null)); }, []);
  const hereId = ov ? thisComputerId(ov, local) : undefined;
  const last = useRef(readLast(hubId)).current;
  const usable = (m?: Machine) => !!m && m.online && m.can_spawn;
  // Its computer: the one asked for, the last one, this one, any that can.
  const key = newConversationKey(hubId, project?.name);
  const job = useNewConversations().get(key);
  const [pickedId, setPickedId] = useState<string | undefined>(job?.machine ?? machineId);
  const fallback = [machineId, last.machine, hereId].map((id) => machines.find((m) => m.id === id)).find(usable)
    || machines.find((m) => m.id === hereId) || machines.find(usable) || machines[0];
  const machine = machines.find((m) => m.id === pickedId) || fallback;
  const here = !!machine && machine.id === hereId;
  const [cli, setCli] = useState<SpawnCli>(last.cli || "claude");
  const [dir, setDir] = useState<string | null>(null);
  const [text, setText] = useState(() => draftOf(key));
  const busy = job?.busy ?? false;
  const error = job?.error;
  const made = job?.agent;
  const changeText = (value: string) => { setText(value); keepDraft(key, value); };
  const [menu, setMenu] = useState<"" | "machine" | "cli" | "dir" | "model" | "access">("");
  const [typing, setTyping] = useState(false);
  const [typed, setTyped] = useState("");
  const att = useAttachments(hubId, key);
  const inputRef = useRef<HTMLTextAreaElement>(null);
  useAutoGrow(inputRef, text, 240);
  useEffect(() => { inputRef.current?.focus(); }, []);

  // What the computer allows and has (folders, AIs, access).
  const [info, setInfo] = useState<MachineInfo | undefined>(undefined);
  useEffect(() => {
    setInfo(undefined);
    if (!machine || !askable(machine)) return;
    const known = cachedMachineInfo(hubId, machine.id);
    if (known?.info) setInfo(known.info);
    let live = true;
    fetchMachineInfo(hubId, machine.id).then((i) => { if (live) setInfo(i); }).catch(() => undefined);
    return () => { live = false; };
  }, [hubId, machine?.id, machine?.online]); // eslint-disable-line react-hooks/exhaustive-deps

  // Its folder: picked here, else the last one on that computer (still
  // allowed), else a new one made when it starts.
  const lastDir = machine ? last.dirs?.[machine.id] : undefined;
  const chosenDir = dir ?? (lastDir && (!info || insideDirs(lastDir, info)) ? lastDir : "");
  const autoDir = machineMakesFolders(machine?.myco_version);
  const base = info?.new_dir || "~/myco";
  const folders = machine ? usedFolders(rows, hubId, machine.id).filter((d) => !info || insideDirs(d, info)) : [];
  const ai = info?.ais.find((a) => a.cli === cli);
  // The common ones, the one picked and any that computer has; the rest a
  // click away (更多).
  const [allClis, setAllClis] = useState(false);
  const shortList = NEW_CLIS.filter((c) => COMMON_CLIS.includes(c.value) || c.value === cli || (info?.ais.find((a) => a.cli === c.value)?.state ?? "missing") !== "missing");
  const clis = allClis ? NEW_CLIS : shortList;
  const moreClis = NEW_CLIS.length - shortList.length;
  // Its model and effort ("" the AI's own default), as last picked for
  // that AI; what the computer offers for it, else the known names.
  const [picked, setPicked] = useState<Record<string, { model?: string; effort?: string }>>(() => last.models || {});
  const model = picked[cli]?.model || "";
  const effort = picked[cli]?.effort || "";
  const pick = (changes: { model?: string; effort?: string }) => setPicked((p) => ({ ...p, [cli]: { ...p[cli], ...changes } }));
  const models = modelChoices(cli, ai?.models, model || undefined);
  const efforts = effortChoices(cli, ai?.models, model || undefined, effort || undefined);
  const hasModels = models.length > 0;
  const modelLabel = model ? modelName(model, { models: ai?.models }) : L("默认模型", "Default model");
  // Its access: workspace unless picked, never above what the computer allows.
  const [wantAccess, setWantAccess] = useState<RuntimeAccess>(last.access || "workspace");
  const maxAccess: RuntimeAccess = info?.max_access || "full";
  const access: RuntimeAccess = RANK[wantAccess] > RANK[maxAccess] ? maxAccess : wantAccess;
  const accessLabel = (a: RuntimeAccess) => a === "full" ? L("完全权限", "Full access") : a === "readonly" ? L("只读", "Read-only") : L("工作区权限", "Workspace access");
  const outside = !!info && !!chosenDir && !insideDirs(chosenDir, info);

  // A computer the AI is missing on: the first one it has.
  useEffect(() => {
    if (!info || last.cli) return;
    if (ai && ai.state === "missing") {
      const has = COMMON_CLIS.find((c) => info.ais.find((a) => a.cli === c && a.state !== "missing"));
      if (has) setCli(has);
    }
  }, [info]); // eslint-disable-line react-hooks/exhaustive-deps

  // This computer's recent sessions not brought in yet: said once, quietly.
  const [recent, setRecent] = useState<LocalSession[] | null>(() => knownLocalSessions()?.filter((s) => !s.joined) || null);
  useEffect(() => {
    loadLocalSessions().then((list) => setRecent(list.filter((s) => !s.joined))).catch(() => undefined);
  }, []);

  const blocked = !machine ? L("这个工作区还没有能开会话的电脑。", "This workspace has no computer to start a session on yet.")
    : !machine.online ? L(E`「${machine.name}」现在不在线。`, E`“${machine.name}” is away.`)
      : !machine.can_spawn ? L(E`「${machine.name}」还不能开新会话。`, E`“${machine.name}” cannot start sessions yet.`)
        : outside ? L(E`「${machine.name}」不允许在 ${chosenDir} 开工。`, E`“${machine.name}” does not allow ${chosenDir}.`)
          : !chosenDir && !autoDir ? L("选一个文件夹再发。", "Pick a folder to send.")
            : "";
  const canSend = !busy && !att.busy && (made
    ? !!job?.message || !!text.trim() || att.any
    : !blocked && (!!text.trim() || att.any));

  const delivered = useRef<string>();
  useLayoutEffect(() => {
    // The send receipt already identifies the conversation. An overview is
    // only a background snapshot and may not include the new agent yet.
    // Waiting for it here strands an accepted, running task in the draft.
    if (!job?.done || !job.message || delivered.current === job.message.id) return;
    delivered.current = job.message.id;
    onCreated(job.message);
  }, [job, onCreated]);

  const send = async () => {
    if (!canSend || currentNewConversation(key)?.busy || (!machine && !made)) return;
    const body = (job?.message || made ? job?.body ?? text : text).trim();
    const attachments = att.ids;
    let attempt: NewConversation = {
      hubId, project: project?.name, machine: made ? job!.machine : machine!.id,
      requestId: job?.requestId || crypto.randomUUID(),
      title: job?.message || made ? job!.title : nameFromMessage(body) || att.items[0]?.name || L("新会话", "New conversation"),
      agent: made, message: job?.message, busy: true, uncertain: job?.uncertain, body,
    };
    const update = (changes: Partial<NewConversation>) => {
      attempt = { ...attempt, ...changes };
      setNewConversation(key, attempt);
    };
    setMenu("");
    update({});
    // The box empties at once (what was sent shows as its first message)
    // and stays where it is, until the conversation takes over.
    setText("");
    let phase: "spawn" | "project" | "send" = "spawn";
    let finish: Promise<unknown> | undefined;
    try {
      let agent = made;
      if (!agent) {
        const where = chosenDir || autoFolder("", cli, base);
        const r = await appApi.spawn(hubId, machine!.id, { cli, dir: where, access, display_name: attempt.title, ...(model ? { model } : {}) });
        agent = r.agent;
        update({ agent });
        keepLast(hubId, { machine: machine!.id, cli, dirs: { ...(last.dirs || {}), ...(chosenDir ? { [machine!.id]: chosenDir } : {}) }, models: picked, access: wantAccess });
        // Its effort (and model again, kept as its run settings) before
        // its first run; a hub too old for it keeps the AI's default.
        if (effort || model) await appApi.setRunSettings(hubId, agent, { ...(model ? { model } : {}), ...(effort ? { effort } : {}) }).catch(() => undefined);
      }
      if (project) {
        phase = "project";
        // The first turn must be able to read the project's context. Only
        // membership is on the critical path. Sharing and role setup can overlap.
        const added = await appApi.putProjectMember(hubId, project.name, agent);
        finish = finishProjectMembership(hubId, added, rows, agent).then(() => null, (e: unknown) => e);
      }
      phase = "send";
      const message = attempt.message ?? await appApi.sendMessage(hubId, { to: agent, body,
        idempotency_key: attempt.requestId, attachments: attachments.length ? attachments : undefined, ...(project ? { project: project.name } : {}) });
      keepDraft(key, "");
      att.clear();
      update({ message, uncertain: false });
      phase = "project";
      const setupError = await finish;
      if (setupError) throw setupError;
      update({ busy: false, done: true });
    } catch (e) {
      // Not sent: what was typed comes back to the box.
      if (!attempt.message && body) { setText(body); keepDraft(key, body); }
      const msg = e instanceof Error ? e.message : String(e);
      update({ busy: false, uncertain: attempt.uncertain || (phase === "send" && !attempt.message && (!(e instanceof ApiError) || e.status >= 500 || e.status === 0)),
        error: /above this machine's limit/.test(msg)
          ? new Error(L("那台电脑不允许这么高的权限。", "That computer does not allow this much access."))
          : e });
    }
  };

  const { ignoreKeyDown, ...imeHandlers } = useImeGuard();
  const onKeyDown = (e: React.KeyboardEvent<HTMLTextAreaElement>) => {
    if (ignoreKeyDown(e)) return;
    if (e.key === "Enter" && !e.shiftKey && !e.nativeEvent.isComposing) { e.preventDefault(); void send(); }
    // Esc: an open menu first, then an empty draft goes.
    if (e.key === "Escape") {
      if (menu) { e.preventDefault(); setMenu(""); return; }
      if (!text && !job) onClose();
    }
  };
  const close = () => setMenu("");
  const cliLabel = NEW_CLIS.find((c) => c.value === cli)?.label || cli;
  const dirLabel = chosenDir ? shortDir(chosenDir) : L("新文件夹", "New folder");
  const recentCount = recent?.length || 0;

  return (
    <div className="conv-detail draft-conv" data-testid="draft-conversation">
      <header className="conv-head">
        <span className="draft-face" aria-hidden><Plus /></span>
        <div className="conv-head-titles">
          <h2>{job?.title ?? L("新会话", "New conversation")}</h2>
          <p><span className="conv-head-what">{busy || job?.done ? L("处理中", "Working") : project
            ? L(E`在「${project.title || project.name}」里 · 发出第一条消息时开始`, E`In “${project.title || project.name}” · starts with your first message`)
            : L("发出第一条消息时开始", "Starts with your first message")}</span></p>
        </div>
        <span className="conv-head-actions">
          <button type="button" className="app-btn app-btn-plain draft-import" onClick={() => onImport()} data-testid="draft-import">
            <Download />{L("导入已有会话", "Bring in a session")}
          </button>
          {headActions ?? <button type="button" className="app-btn app-btn-plain" onClick={onClose} title={L("不开了", "Discard")} aria-label={L("不开了", "Discard")}><X /></button>}
        </span>
      </header>
      <div className={cn("conv-scroll", !job && "draft-body")}>
        {job ? (
          <div className="conv-timeline">
            <div className="conv-msg is-me" data-testid="new-conversation-message">
              <div className="conv-bubble">
                <MessageContent body={job.message?.body ?? job.body ?? text.trim()} />
                <MessageAttachments hubId={hubId} items={job.message?.attachments ?? att.items.filter((a) => a.id).map((a) => ({ file_id: a.id!, name: a.name, size: a.size, sha256: "" }))} />
              </div>
              {(busy || job.done) && !job.message && <div className="conv-msg-meta is-shown" role="status">{L("处理中", "Working")}</div>}
            </div>
            {job.message && <TraceView key={job.message.id} hubId={hubId} task={job.message} />}
          </div>
        ) : <div className="conv-empty">
          <h3>{L("想让它做什么？", "What should it do?")}</h3>
          <p>{L("一句话就行。电脑、AI 和文件夹已经选好，在下面点一下能改。", "A sentence is enough. Its computer, AI and folder are picked below; click one to change it.")}</p>
          {/* Other ways in, as quiet cards: sessions on this computer, and
              AIs in the cloud (myco's own: one sentence and they join). */}
          <div className="draft-tips">
            {/* (always there, so nothing moves when the count comes) */}
            <button type="button" className="draft-tip" onClick={() => onImport()} data-testid="draft-recent">
              <Laptop className="draft-tip-icon" aria-hidden />
              <span className="draft-tip-text">
                <b>{L("接入这台电脑上已有的会话", "Bring in a session on this computer")}</b>
                <span>{recentCount > 0
                  ? L(E`最近有 ${recentCount > 99 ? "99+" : String(recentCount)} 个 Claude Code、Codex 会话还没接进来`, E`${recentCount > 99 ? "99+" : String(recentCount)} recent Claude Code and Codex sessions aren't in yet`)
                  : L("Claude Code、Codex 里已经在聊的，接进来接着用", "Claude Code and Codex sessions you already have, brought in as they are")}</span>
              </span>
              <ChevronRight className="draft-tip-go" aria-hidden />
            </button>
            <button type="button" className="draft-tip" onClick={() => onImport("elsewhere")} data-testid="draft-cloud"
              title={L("claude.ai、Grok、Muse、OpenAI Dots、Claude Duet…发一句话给它，它自己就加入", "claude.ai, Grok, Muse, OpenAI Dots, Claude Duet… send it one sentence and it joins by itself")}>
              <Cloud className="draft-tip-icon" aria-hidden />
              <span className="draft-tip-text">
                <b>{L("把云端的 AI 也拉进来", "Bring in AIs from the cloud")}</b>
                <span>{L("claude.ai、Grok、Muse…发一句话就自己加入", "claude.ai, Grok, Muse… one sentence and they join")}</span>
              </span>
              <ChevronRight className="draft-tip-go" aria-hidden />
            </button>
          </div>
        </div>}
      </div>
      {/* (stays while it starts, empty and still, where the conversation's
          own box will be: nothing jumps when it takes over) */}
      <div className={cn("conv-compose", (busy || !!job?.done) && "is-starting")}>
        {(blocked && machine && (!machine.can_spawn || !machine.online)) && (
          <div className="draft-note" role="status">
            {blocked}
            {machine.online && !machine.can_spawn && <button type="button" className="app-btn app-btn-small" onClick={() => onImport(`m:${machine.id}`)}>{L("去看看", "See why")}</button>}
          </div>
        )}
        {/* (in the box's column, as every notice above it) */}
        {here && !busy && !job?.done && <div className="draft-agents"><LocalAgentLines only={[cli]} hideReady /></div>}
        {!here && !busy && !job?.done && ai && (ai.state === "missing" || ai.state === "signed_out") && (
          <div className="draft-note" role="status">{ai.state === "missing"
            ? L(E`「${machine?.name}」上还没装 ${ai.name}`, E`${ai.name} is not installed on “${machine?.name}”`)
            : L(E`「${machine?.name}」上的 ${ai.name} 还没登录`, E`${ai.name} is not signed in on “${machine?.name}”`)}
            {(ai.state === "missing" ? ai.install : ai.login) && <code>{ai.state === "missing" ? ai.install : ai.login}</code>}
          </div>
        )}
        {/* Claude could not sign in here: the ways this computer has, then again. */}
        {error && cli === "claude" && here && !made && isClaudeAuthError(error) ? (
          <div className="draft-fix"><ClaudeAuthFix onRetry={() => { void send(); }} /></div>
        ) : error ? (
          <div className="draft-note is-bad" role="alert"><ErrorText error={error} /></div>
        ) : null}
        <div className="conv-compose-box" onClick={() => inputRef.current?.focus()} {...(!job?.uncertain && !job?.message ? dropFiles(att.add) : {})}>
          {!busy && !job?.uncertain && !job?.message && <AttachList items={att.items} onRemove={att.remove} />}
          <textarea
            ref={inputRef}
            className="conv-compose-input"
            value={text}
            onChange={(e) => changeText(e.target.value)}
            onPaste={(e) => {
              const files = pastedFiles(e);
              if (!files.length) return;
              if (!e.clipboardData.getData("text/plain")) e.preventDefault();
              att.add(files);
            }}
            {...imeHandlers} onKeyDown={onKeyDown}
            disabled={busy || !!job?.message || !!job?.uncertain}
            placeholder={busy || job?.done ? L("正在开始…", "Starting…") : L("说说要做什么…", "Say what to do…")}
            rows={1}
            aria-label={L("消息", "Message")}
          />
          <div className="conv-compose-bar">
            <div className="conv-compose-tools">
              <AttachButton onFiles={att.add} disabled={busy || !!job?.message || !!job?.uncertain} />
              {/* Its computer: the ones that can start sessions; bringing
                  one in, another computer, or an AI elsewhere at the end. */}
              <span className="run-pill-wrap">
                <button type="button" className="run-pill draft-chip is-machine" aria-expanded={menu === "machine"} disabled={busy || !!made}
                  onClick={(e) => { e.stopPropagation(); setMenu(menu === "machine" ? "" : "machine"); }} data-testid="draft-machine"
                  title={machine ? L(E`在哪台电脑上跑：${here ? L("这台电脑", "This computer") : machine.name}`, E`Which computer it runs on: ${here ? L("这台电脑", "This computer") : machine.name}`) : L("在哪台电脑上跑", "Which computer it runs on")}>
                  <Laptop className="run-pill-icon" aria-hidden />
                  <span className="run-pill-text">{machine ? (here ? L("这台电脑", "This computer") : machine.name) : L("没有电脑", "No computer")}</span>
                  <ChevronDown className="run-pill-chev" aria-hidden />
                </button>
                {menu === "machine" && (
                  <>
                    <span className="run-pill-scrim" onClick={close} />
                    <div ref={fitMenu} className="run-pill-menu" role="menu" onKeyDown={(e) => { if (e.key === "Escape") close(); }}>
                      <div className="run-pill-group">{L("电脑", "Computer")}</div>
                      {machines.map((m) => (
                        <button key={m.id} type="button" role="menuitemradio" aria-checked={m.id === machine?.id} className={cn("run-pill-item", m.id === machine?.id && "is-on")}
                          disabled={!m.online} onClick={() => { setPickedId(m.id); setDir(null); close(); }}>
                          <span>{m.id === hereId ? L(E`这台电脑（${m.name}）`, E`This computer (${m.name})`) : m.name}</span>
                          {!m.online && <span className="run-pill-sub">{L("不在线", "Away")}</span>}
                        </button>
                      ))}
                      <div className="run-pill-group">{L("也可以", "Or")}</div>
                      <button type="button" role="menuitem" className="run-pill-item" onClick={() => { close(); onImport(machine && !here ? `m:${machine.id}` : undefined); }} data-testid="draft-import-menu">
                        <Download className="draft-menu-icon" aria-hidden /><span>{L("导入已有会话…", "Bring in a session…")}</span>
                      </button>
                      <button type="button" role="menuitem" className="run-pill-item" onClick={() => { close(); onImport("connect"); }}>
                        <Plus className="draft-menu-icon" aria-hidden /><span>{L("连一台电脑…", "Connect a computer…")}</span>
                      </button>
                      <button type="button" role="menuitem" className="run-pill-item" onClick={() => { close(); onImport("elsewhere"); }}>
                        <Cloud className="draft-menu-icon" aria-hidden /><span>{L("云端或别处的 AI…", "An AI in the cloud or elsewhere…")}</span>
                      </button>
                    </div>
                  </>
                )}
              </span>
              {/* Which AI. */}
              <span className="run-pill-wrap">
                <button type="button" className="run-pill draft-chip is-cli" aria-expanded={menu === "cli"} disabled={busy || !!made}
                  onClick={(e) => { e.stopPropagation(); setMenu(menu === "cli" ? "" : "cli"); }} data-testid="draft-cli"
                  title={L("用哪个 AI", "Which AI")}>
                  <Bot className="run-pill-icon" aria-hidden />
                  <span className="run-pill-text">{cliLabel}</span>
                  <ChevronDown className="run-pill-chev" aria-hidden />
                </button>
                {menu === "cli" && (
                  <>
                    <span className="run-pill-scrim" onClick={close} />
                    <div ref={fitMenu} className="run-pill-menu" role="menu" onKeyDown={(e) => { if (e.key === "Escape") close(); }}>
                      <div className="run-pill-group">{L("用哪个 AI", "Which AI")}</div>
                      {clis.map((c) => {
                        const st = info?.ais.find((a) => a.cli === c.value)?.state;
                        return (
                          <button key={c.value} type="button" role="menuitemradio" aria-checked={cli === c.value} className={cn("run-pill-item", cli === c.value && "is-on")}
                            onClick={() => { setCli(c.value); close(); }}>
                            <span>{c.label}</span>
                            {st === "missing" && <span className="run-pill-sub">{L("没装", "Not installed")}</span>}
                            {st === "signed_out" && <span className="run-pill-sub">{L("没登录", "Signed out")}</span>}
                          </button>
                        );
                      })}
                      {!allClis && moreClis > 0 && (
                        <button type="button" role="menuitem" className="run-pill-item draft-more" onClick={() => setAllClis(true)} data-testid="draft-cli-more">
                          <span>{L(E`更多 · ${moreClis}`, E`More · ${moreClis}`)}</span><ChevronDown className="run-pill-chev" aria-hidden />
                        </button>
                      )}
                    </div>
                  </>
                )}
              </span>
              {/* Its folder: used before, typed, or a new one. */}
              <span className="run-pill-wrap">
                <button type="button" className={cn("run-pill draft-chip is-dir", (outside || (!chosenDir && !autoDir)) && "is-bad")} aria-expanded={menu === "dir"} disabled={busy || !!made}
                  onClick={(e) => { e.stopPropagation(); setTyped(chosenDir); setTyping(false); setMenu(menu === "dir" ? "" : "dir"); }} data-testid="draft-dir"
                  title={chosenDir || L(E`新建 ${autoFolder("", cli, base)}`, E`A new ${autoFolder("", cli, base)}`)}>
                  {chosenDir ? <Folder className="run-pill-icon" aria-hidden /> : <FolderPlus className="run-pill-icon" aria-hidden />}
                  <span className="run-pill-text">{!chosenDir && !autoDir ? L("选文件夹", "Pick a folder") : dirLabel}</span>
                  <ChevronDown className="run-pill-chev" aria-hidden />
                </button>
                {menu === "dir" && (
                  <>
                    <span className="run-pill-scrim" onClick={close} />
                    <div ref={fitMenu} className="run-pill-menu draft-dir-menu" role="menu" onKeyDown={(e) => { if (e.key === "Escape") close(); }}>
                      <div className="run-pill-group">{L("在哪个文件夹干活", "Which folder it works in")}</div>
                      {autoDir && (
                        <button type="button" role="menuitemradio" aria-checked={!chosenDir} className={cn("run-pill-item", !chosenDir && "is-on")} onClick={() => { setDir(""); close(); }}>
                          <span>{L("新建一个文件夹", "A new folder")}</span><span className="run-pill-sub">{autoFolder("", cli, base)}</span>
                        </button>
                      )}
                      {folders.slice(0, 8).map((d) => (
                        <button key={d} type="button" role="menuitemradio" aria-checked={d === chosenDir} className={cn("run-pill-item", d === chosenDir && "is-on")} onClick={() => { setDir(d); close(); }} title={d}>
                          <span className="mono">{shortDir(d)}</span>
                        </button>
                      ))}
                      {typing ? (
                        <form className="draft-dir-form" onSubmit={(e) => { e.preventDefault(); if (typed.trim()) { setDir(typed.trim()); close(); } }}>
                          <input className="app-input mono" autoFocus value={typed} onChange={(e) => setTyped(e.target.value)} placeholder={L("比如 ~/code/我的项目", "e.g. ~/code/my-project")} aria-label={L("文件夹", "Folder")} />
                          <button type="submit" className="app-btn app-btn-small" disabled={!typed.trim()}><Check /></button>
                        </form>
                      ) : (
                        <button type="button" role="menuitem" className="run-pill-item" onClick={() => setTyping(true)} data-testid="draft-dir-type">
                          <span>{L("填一个文件夹…", "Type a folder…")}</span>
                        </button>
                      )}
                      {info && !(info.dirs.length === 1 && info.dirs[0] === "~") && (
                        <p className="run-pill-note">{L(E`只允许在这里开工：${info.dirs.join("、")}`, E`Only in: ${info.dirs.join(", ")}`)}</p>
                      )}
                    </div>
                  </>
                )}
              </span>
              {/* Its model and effort (the AI's own default unless picked). */}
              {hasModels && (
                <span className="run-pill-wrap">
                  <button type="button" className="run-pill draft-chip is-model" aria-expanded={menu === "model"} disabled={busy || !!made}
                    onClick={(e) => { e.stopPropagation(); setMenu(menu === "model" ? "" : "model"); }} data-testid="draft-model"
                    title={L(E`模型：${modelLabel}${effort ? ` · ${effortLabel(effort)}` : ""}`, E`Model: ${modelLabel}${effort ? ` · ${effortLabel(effort)}` : ""}`)}>
                    <Sparkles className="run-pill-icon" aria-hidden />
                    <span className="run-pill-text">{modelLabel}</span>
                    {effort && <span className="run-pill-effort">{`\u00a0· ${effortLabel(effort)}`}</span>}
                    <ChevronDown className="run-pill-chev" aria-hidden />
                  </button>
                  {menu === "model" && (
                    <>
                      <span className="run-pill-scrim" onClick={close} />
                      <div ref={fitMenu} className="run-pill-menu" role="menu" onKeyDown={(e) => { if (e.key === "Escape") close(); }}>
                        <div className="run-pill-group">{L("模型", "Model")}</div>
                        <button type="button" role="menuitemradio" aria-checked={!model} className={cn("run-pill-item", !model && "is-on")} onClick={() => pick({ model: "" })}>
                          <span>{L("默认模型", "Default model")}</span><span className="run-pill-sub">{L(E`${cliLabel} 自己定`, E`${cliLabel} decides`)}</span>
                        </button>
                        {models.map((m) => (
                          <button key={m} type="button" role="menuitemradio" aria-checked={m === model} className={cn("run-pill-item", m === model && "is-on")} onClick={() => pick({ model: m })}>
                            <span>{modelName(m, { models: ai?.models })}</span>
                          </button>
                        ))}
                        {efforts.length > 0 && <>
                          <div className="run-pill-group">{L("推理强度", "Effort")}</div>
                          <button type="button" role="menuitemradio" aria-checked={!effort} className={cn("run-pill-item", !effort && "is-on")} onClick={() => { pick({ effort: "" }); close(); }}>
                            <span>{L("默认", "Default")}</span>
                          </button>
                          {efforts.map((x) => (
                            <button key={x} type="button" role="menuitemradio" aria-checked={x === effort} className={cn("run-pill-item", x === effort && "is-on")} onClick={() => { pick({ effort: x }); close(); }}>
                              <span>{effortLabel(x)}</span>
                            </button>
                          ))}
                        </>}
                      </div>
                    </>
                  )}
                </span>
              )}
              {/* Its access: as the conversation's own, an icon (what it may
                  touch, said on hover and in the menu). */}
              <span className="run-pill-wrap">
                <button type="button" className={cn("run-pill is-icon draft-chip", access === "full" && "is-full")} aria-expanded={menu === "access"} disabled={busy || !!made}
                  onClick={(e) => { e.stopPropagation(); setMenu(menu === "access" ? "" : "access"); }} data-testid="draft-access"
                  title={L(E`权限：${accessLabel(access)}`, E`Access: ${accessLabel(access)}`)} aria-label={L(E`权限：${accessLabel(access)}`, E`Access: ${accessLabel(access)}`)}>
                  {access === "full" ? <ShieldOff className="run-pill-icon" aria-hidden /> : access === "readonly" ? <Eye className="run-pill-icon" aria-hidden /> : <ShieldCheck className="run-pill-icon" aria-hidden />}
                </button>
                {menu === "access" && (
                  <>
                    <span className="run-pill-scrim" onClick={close} />
                    <div ref={fitMenu} className="run-pill-menu" role="menu" onKeyDown={(e) => { if (e.key === "Escape") close(); }}>
                      <div className="run-pill-group">{L("权限", "Access")}</div>
                      {(["readonly", "workspace", "full"] as RuntimeAccess[]).map((a) => {
                        const over = RANK[a] > RANK[maxAccess];
                        return (
                          <button key={a} type="button" role="menuitemradio" aria-checked={a === access} className={cn("run-pill-item", a === access && "is-on")} disabled={over}
                            onClick={() => { setWantAccess(a); close(); }}>
                            {a === "full" ? <ShieldOff className="draft-menu-icon" aria-hidden /> : a === "readonly" ? <Eye className="draft-menu-icon" aria-hidden /> : <ShieldCheck className="draft-menu-icon" aria-hidden />}
                            <span>{accessLabel(a)}</span>
                            <span className="run-pill-sub">{over ? L("这台电脑不允许", "Not allowed here")
                              : a === "readonly" ? L("只看不改", "Looks, changes nothing")
                              : a === "workspace" ? L("在文件夹里改", "Changes its folder")
                              : L("改任何文件、跑任何命令", "Any file, any command")}</span>
                          </button>
                        );
                      })}
                    </div>
                  </>
                )}
              </span>
            </div>
            <span className="conv-compose-hint" />
            <button type="button" className="conv-send" onClick={(e) => { e.stopPropagation(); void send(); }} disabled={!canSend}
              title={made ? L("重试", "Retry") : blocked || L("发送并开始", "Send and start")} aria-label={made ? L("重试", "Retry") : L("发送并开始", "Send and start")} data-testid="draft-send">
              {busy ? <span className="app-spinner" /> : <ArrowUp size={16} strokeWidth={2.4} />}
            </button>
          </div>
        </div>
      </div>
    </div>
  );
}
