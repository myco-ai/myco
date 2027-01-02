import { useImeGuard } from "@/app/useImeGuard";
import { SecretApprovalCard, useSecretApprovals } from "@/app/SecretApprovalCard";
import { composerQueue, queuedEditNeedsUpgrade, queuedEditRouteUnavailable } from "@/lib/composer-queue";
import { conversationStage } from "@/lib/conversation-timing";
import { parseWorkflowNote, parseWorkflowStep, WorkflowNoteCard, WorkflowStepCard } from "@/app/WorkflowNote";
import { localPreferences } from "@/lib/localPreferences";
import { runnerUpdating } from "@/lib/runner-state";
import { Fragment, useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import { Focus as FocusIcon, AlertTriangle, ArrowDown, ArrowLeft, ArrowRightLeft, ArrowUp, ArrowUpRight, Check, ChevronRight, Copy, AudioLines, Download, Images, ListTodo, Lock, MessageSquare, MoreHorizontal, Paintbrush, Pin as PinIcon, PinOff, Search, Settings2, Square, Target, Trash2, Undo2, Clock, WifiOff, X } from "lucide-react";
import { ExportChat } from "@/app/ExportChat";
import { BIG_PAGE, readAll } from "@/app/chatAll";
import { ChatPages } from "@/app/chatPages";
import { openOutside } from "@/app/links";
import { ApiError, appApi, isTransient } from "@/appapi";
import type { Agent, DeferredWake, Message, SkippedAutomation } from "@/api";
import { SHROOM, useIsSuperagent } from "@/app/superagentMark";
import type { AgentRow } from "@/app/types";
import { heldTaskLabel, backInInbox, awayInSession, sessionLink, ver, agentKind, canManage, isInbox, isMe, lastActivityAt, machineOfRow, personLabel, possiblyStuck, leftOpen, inboxOf, quietFor, runnerAway, SEEN_SLACK_MS, seenNow, sessionBusy, nodeName } from "@/app/nodes";
import { MessageContent, filesBelow, filesFor, inlineAttachmentIds, type InlineFiles } from "@/app/Markdown";
import { UI_REPLY } from "@/app/ui/UiBlock";
import { PromptSign, STOPPED, Terminal } from "@/app/Terminal";
import { runnerQueueText, waitsOnLimit } from "@/app/RunnerQueue";
import { RaiseLimit, ownsMachine } from "@/app/Concurrency";
import { TraceView, type PlanItem } from "@/app/TraceView";
import { AskCard, isLateAnswer, lateAnswer } from "@/app/AskCard";
import { useElsewhereNote } from "@/app/elsewhereNote";
import { currentWorkStatus } from "@/app/run-state";
import { WorkingLine } from "@/app/Working";
import { AccessPill, RunPill } from "@/app/RunSettings";
import { QuotaPill } from "@/app/QuotaTag";
import { quotaOutNote } from "@/app/quota";
import { forkAgent, forkEntry } from "@/app/Fork";
import { HandoffCard, handoffsFrom, withStale } from "@/app/Handoff";
import { TurnRail, type Turn } from "@/app/TurnRail";
import { summarize } from "@/app/summary";
import { ErrorText, Modal } from "@/app/dialogs";
import { recall, remember as rememberMemo } from "@/lib/memo";
import { useCopy } from "@/app/copy";
import { cn, timeAgo } from "@/lib/utils";
import { L, locale, E } from "@/lib/i18n";
import { Busy } from "@/app/Skeleton";
import { Avatar, whereOf, isWorkspace } from "@/app/persona";
import { AttachButton, AttachList, dropFiles, pastedFiles, useAttachments } from "@/app/attach";
import { useAutoGrow } from "@/app/autogrow";
import { MessageAttachments } from "@/app/attachments";
import { ChatFiles, type ChatApp, type ChatFile } from "@/app/ChatFiles";
import { ChatBgDialog } from "@/app/ChatBgDialog";
import { chatKey, useChatBg } from "@/app/chatBg";
import { openPage, PageCards, PagePinsContext, pageLinksIn, pageTargetOf, type PagePins } from "@/app/pages";
import { VersionsContext, versionsOf } from "@/app/preview";
import { sentTexts, useInputHistory } from "@/app/inputHistory";
import { drafted, Reveal } from "@/app/Reveal";
import { DictateButton } from "@/app/Dictate";
import { startCall, takePendingCall, useVoiceCall, useVoiceReady, VoiceBar, VoiceMark, viaVoice } from "@/app/VoiceBar";
import { ChatSearch, markActivePane, ownsFind, type SearchItem } from "@/app/ChatSearch";
import { TranslatableBody, TranslateToggle } from "@/app/translate";
import { useSlashMenu, type SlashCommand } from "@/app/slashMenu";
import { takePendingFind } from "@/app/CommandPalette";
import { setHidden, useHidden } from "@/app/hidden";
import { RecentlyDeleted } from "@/app/RecentlyDeleted";
import { noteChat } from "@/app/recentChats";
import { PinBar, pinThing, pinsChanged, titleOfMessage, usePins } from "@/app/pins";
import { PlanBar } from "@/app/PlanBar";
import { TrackBar, useTracks } from "@/app/TrackBar";
import { useWatches, WatchBar, WatchEnded } from "@/app/Watches";
import { AutomationTaskCard, WakeButton, WakeDialog, WakeTaskCard, useWakes } from "@/app/Wakes";
import { useAutomations } from "@/app/automationsOf";
import { GoalBar, GoalDialog, GoalEnded, useGoals } from "@/app/Goals";
import { GoalNoteCard, GoalTurnCard } from "@/app/GoalMessages";
import { parseGoalNote, parseGoalTurn } from "@/app/goalText";
import { parseWakeTask } from "@/api";
import { useContextMenu, type MenuItem } from "@/app/ContextMenu";
import { isPicture } from "@/app/attachments";

/** Answers already grown in (once each, even if the view is drawn again),
 *  and when this App first had each message. */
const revealed = new Set<string>();
const firstSeen = new Map<string, number>();
import { chatDraftKey, draftOf, keepDraft } from "@/app/drafts";
import { clearPendingSend, landPendingSend, setPendingSend, usePendingSend } from "@/app/pendingSends";
import { chatQueueKey, keepQueue, queueOf, queuedId, type Queued } from "@/app/queued";
import { hubAtLeast, hubHasHandover } from "@/app/hubVersion";
import { HandoverDivider, handoverEntry, openHandover, useHandovers } from "@/app/Handover";
import { ApprovalStrip, GrantStrip } from "@/app/Superagent";
import { ProgressShots, type ProgressShot } from "@/app/ProgressShots";

export type TaskOrigin = Pick<Message, "id" | "from" | "to" | "thread_id">;
export interface ConversationTarget {
  hubId: string;
  hubName: string;
  threadId: string;
  agent: string;
  // With peer: the whole history between agent and peer (all threads),
  // read-only, instead of one thread.
  peer?: string;
  /** A new conversation's first message goes into this project. */
  project?: string;
  /** Open at this message (older pages load until it is there), lit up,
   *  instead of at the bottom. */
  focus?: string;
  /** Your conversation with agent, and also agent's with these (read-only,
   *  the newest page of each): everything it was asked, by whom. */
  also?: string[];
  /** A task opened this session. Keep its reference after completion so
   * returning to the original exchange does not depend on open work. */
  taskOrigin?: TaskOrigin;
  // Where Back goes: the node panel it was opened from.
  returnTo?: { page: string; node?: { hubId: string; name: string }; project?: { hubId: string; name: string } };
}

const CONSOLE_PREFIX = "@console:";
const POLL_MS = 3000;

function isConsole(from: string): boolean {
  return from.startsWith(CONSOLE_PREFIX);
}

function clockTime(iso: string): string {
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return "";
  return d.toLocaleTimeString(locale(), { hour: "2-digit", minute: "2-digit", hour12: false });
}

function dayTime(iso: string): string {
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return "";
  return d.toLocaleString(locale(), { month: "short", day: "numeric", hour: "2-digit", minute: "2-digit", hour12: false });
}

/** 专注模式's keys, as the menu shows them: ⌘⇧F on a Mac, Ctrl+Shift+F elsewhere. */
export function focusKey(): string {
  return /Mac/i.test(navigator.platform || navigator.userAgent) ? "⌘⇧F" : "Ctrl+Shift+F";
}

/** Turns 专注模式 on or off (AppMode listens), for the chat whose pane el is in. */
export function toggleFocus(el?: Element | null) {
  if (el) markActivePane(el as HTMLElement);
  window.dispatchEvent(new CustomEvent("myco-focus-mode"));
}

// A pause this long between two messages gets a divider with the time.
const GAP_MS = 30 * 60 * 1000;

// Looking for an old message (opened from search, a quote, 再往前找): pages
// this big (the most any hub gives), this many at most (some 5000 messages
// back).
const SEEK_PAGE = BIG_PAGE;
const SEEK_PAGES = 25;

// A task open longer than this is not being worked on any more.
const OPEN_FOR_MS = 12 * 3600 * 1000;

/** What a node reported while working on a task, folded to one line ("3 条
 * 进展") that opens to the list. */
function ProgressFold({ items, hubId }: { items: Message[]; hubId: string }) {
  const [open, setOpen] = useState(false);
  return (
    <div className={cn("conv-steps", open && "is-open")}>
      <button type="button" className="conv-steps-toggle" onClick={() => setOpen((v) => !v)} aria-expanded={open}>
        <ChevronRight className="conv-steps-chev" />
        {L(E`${items.length} 条进展`, items.length === 1 ? "1 progress update" : E`${items.length} progress updates`)}
      </button>
      {open && (
        // Rendered as the node's own run draws them (Markdown, checklists,
        // components, files), not as their source.
        <ol className="trace-reports conv-steps-list" aria-label={L("进展", "Progress")}>
          {items.map((p) => {
            const files = filesFor(hubId, p.attachments);
            const rest = filesBelow(p.body, files);
            return (
              <li key={p.id} className="trace-report">
                <span className="trace-report-dot" aria-hidden />
                <div className="trace-report-text">
                  <TranslatableBody id={p.id} body={p.body} files={files} />
                  {rest.length > 0 && <div className="trace-report-files"><MessageAttachments hubId={hubId} items={rest} /></div>}
                  <PageCards body={p.body} />
                </div>
                <time className="trace-report-time" dateTime={p.created_at}>{clockTime(p.created_at)}</time>
              </li>
            );
          })}
        </ol>
      )}
    </div>
  );
}

/** text cut with "…" to fit on one line of input el (its font and width):
 *  a long suggestion as the placeholder. Without a width yet, 40 characters. */
let fitCanvas: HTMLCanvasElement | null = null;
function fitOneLine(text: string, el: HTMLTextAreaElement | null): string {
  const st = el ? getComputedStyle(el) : null;
  const width = el ? el.clientWidth - parseFloat(st!.paddingLeft || "0") - parseFloat(st!.paddingRight || "0") - 4 : 0;
  const ctx = width > 0 ? (fitCanvas ||= document.createElement("canvas")).getContext("2d") : null;
  if (!ctx || !st) return [...text].length > 40 ? [...text].slice(0, 39).join("") + "…" : text;
  ctx.font = `${st.fontStyle} ${st.fontWeight} ${st.fontSize} ${st.fontFamily}`;
  if (ctx.measureText(text).width <= width) return text;
  const chars = [...text];
  let lo = 0, hi = chars.length;
  while (lo < hi) {
    const mid = (lo + hi + 1) >> 1;
    if (ctx.measureText(chars.slice(0, mid).join("") + "…").width <= width) lo = mid; else hi = mid - 1;
  }
  return chars.slice(0, lo).join("") + "…";
}

function isOpen(status: string): boolean {
  return status !== "done" && status !== "failed";
}

/** ⌘ on a Mac, Ctrl elsewhere (the same key the input listens for). */
export function modKey(): string {
  const p = typeof navigator === "undefined" ? "" : navigator.platform || "";
  return /Mac|iPhone|iPad/.test(p) ? "⌘" : "Ctrl+";
}

// Conversations opened before: reopening one shows it at once while it
// refreshes (the shared page memory, saved across restarts in the app; see
// lib/memo). The hub stays the source of truth.
type SeenConversation = { messages: Message[]; more: boolean };
const cacheKey = (t: ConversationTarget) => ["conv", t.hubId, t.threadId || "", t.agent, t.peer || ""].join("\u0000");
/** Where each conversation was left in this window: how far above its
 *  bottom (0 = at the bottom). Coming back puts you there again. */
const leftAt = new Map<string, number>();
export function primeNewConversation(hubId: string, message: Message) {
  remember(["conv", hubId, "", message.to, message.from].join("\u0000"), [message], false);
}
function remember(key: string, messages: Message[], more: boolean) {
  rememberMemo<SeenConversation>(key, { messages, more });
}

// A full refresh every this many polls, whatever changed.
const FULL_EVERY = 20;

/** The newest change among messages, less 2 s (unix ms; 0 for none). */
function changedUntil(ms: Message[]): number {
  let t = 0;
  for (const m of ms) t = Math.max(t, new Date(m.updated_at || m.created_at).getTime() || 0);
  return t > 0 ? t - 2000 : 0;
}

/** When the oldest of messages was sent (unix ms; Infinity for none). */
const sentAt = (ms: Message[]) => ms.reduce((t, m) => Math.min(t, new Date(m.created_at).getTime()), Infinity);

/** Whether a is a later copy of the same message than b. */
function newerThan(a: Message, b: Message): boolean {
  const ta = new Date(a.updated_at || a.created_at).getTime();
  const tb = new Date(b.updated_at || b.created_at).getTime();
  if (ta !== tb) return ta > tb;
  // The same message, its worker seen on it since (a long, quiet command:
  // the work goes on).
  return new Date(a.active_at || 0).getTime() > new Date(b.active_at || 0).getTime();
}

/** Messages with changed ones put in (by id), in the order they were sent.
 *  Also how a message just sent goes in: the poll may have brought it
 *  already, and a plain append would show it twice. */
function mergeById(ms: Message[], changed: Message[]): Message[] {
  const by = new Map(ms.map((m) => [m.id, m]));
  // The newer of two copies stays: the answer to a send can come after a
  // poll that already brought the same message further along (taken,
  // answered); it must not put it back to 还没开始 and hide the reply.
  for (const m of changed) {
    const had = by.get(m.id);
    if (had && newerThan(had, m)) continue;
    by.set(m.id, m);
  }
  const at = (m: Message) => new Date(m.created_at).getTime();
  return [...by.values()].sort((a, b) => at(a) - at(b) || (a.id < b.id ? -1 : a.id > b.id ? 1 : 0));
}

// What an empty chat asks, one picked at random each time: about the
// project when this is its coordinator, else about the agent.
const ASK_PROJECT: [string, string][] = [
  ["你想在「{p}」里做成什么？", "What do you want done in {p}?"],
  ["「{p}」的下一步是什么？", "What's next for {p}?"],
  ["说说「{p}」接下来要做什么，{n} 会分给大家。", "Say what {p} needs next; {n} will hand it out."],
  ["今天想让「{p}」往前走哪一步？", "Which step should {p} take today?"],
];
const ASK_AGENT: [string, string][] = [
  ["想让 {n} 帮你做点什么？", "What should {n} do for you?"],
  ["有什么活，交给 {n} 吧。", "Got something? Hand it to {n}."],
  ["{n} 准备好了，交代第一件事吧。", "{n} is ready. What's the first thing?"],
  ["说说你想做成什么，{n} 来想办法。", "Say what you want done; {n} will work it out."],
  ["今天想和 {n} 一起做点什么？", "What shall you and {n} do today?"],
];

/** Things to ask first (an empty chat offers three; 换一批 shows others). */
const STARTERS_AGENT: [string, string][] = [
  ["带我看看这个项目：它是做什么的，怎么跑起来", "Show me around this project: what it does and how to run it"],
  ["看下我还没提交的改动，有没有问题", "Review my uncommitted changes for problems"],
  ["给这个仓库写一份 AGENTS.md", "Write an AGENTS.md for this repository"],
  ["跑一遍测试，挂了的告诉我为什么", "Run the tests and tell me why any fail"],
  ["找出这个项目里最值得先修的三个问题", "Find the three things in this project most worth fixing first"],
  ["看看最近一周的提交，写一段进展总结", "Read the last week's commits and sum up the progress"],
  ["把 README 里过时的地方改一下", "Fix what is out of date in the README"],
  ["列出依赖里该升级的，说说风险", "List the dependencies worth upgrading, and the risks"],
];
const STARTERS_PROJECT: [string, string][] = [
  ["把这个项目要做的事拆成几步，分给大家", "Break this project into steps and hand them out"],
  ["让项目里每个 agent 说说自己现在在做什么", "Ask each agent in the project what it is working on"],
  ["定一个这周的目标，排好谁先做什么", "Set a goal for this week and who does what first"],
  ["看看大家的进展，有卡住的就帮一把", "Check everyone's progress and help whoever is stuck"],
  ["整理一份这个项目的现状，发我看", "Write up where this project stands"],
  ["找出 agent 之间重复或冲突的工作", "Find work the agents are duplicating or clashing on"],
];
const STARTERS_OFF = "myco-starters-off";
const startersOff = () => { try { return localPreferences.getItem(STARTERS_OFF) === "1"; } catch { return false; } };

/** An empty chat: the agent's face, large, a question to start with, and
 *  a few things to ask (a click puts one in the box, to send or change). */
function EmptyChat({ agent, name, project, onStarter }: { agent?: Agent; name: string; project?: string; onStarter?: (text: string) => void }) {
  const [pick] = useState(() => Math.random());
  const list = project ? ASK_PROJECT : ASK_AGENT;
  const [zh, en] = list[Math.floor(pick * list.length) % list.length];
  const fill = (t: string) => t.replace("{n}", name).replace("{p}", project || "");
  const starters = project ? STARTERS_PROJECT : STARTERS_AGENT;
  const [page, setPage] = useState(() => Math.floor(pick * starters.length));
  const [off, setOff] = useState(startersOff);
  const shown = [0, 1, 2].map((i) => starters[(page + i) % starters.length]);
  return (
    <div className="conv-empty">
      {agent && <Avatar agent={agent} size={64} badge={false} />}
      <h3>{fill(L(zh, en))}</h3>
      <p>{L("一句话就行，它会自己想办法；在下面打字，回车发出去。", "A sentence is enough; it works out the rest. Type below and press Enter.")}</p>
      {onStarter && !off && (
        <div className="conv-starters" data-testid="chat-starters">
          {shown.map(([z, e]) => (
            <button key={z} type="button" className="conv-starter" onClick={() => onStarter(L(z, e))}>
              <span>{L(z, e)}</span><ArrowUpRight />
            </button>
          ))}
          <div className="conv-starters-foot">
            <button type="button" onClick={() => setPage((n) => n + 3)}>{L("换一批", "Others")}</button>
            <span aria-hidden>·</span>
            <button type="button" onClick={() => { try { localPreferences.setItem(STARTERS_OFF, "1"); } catch { /* not kept */ } setOff(true); }}>{L("不再显示", "Don't show again")}</button>
          </div>
        </div>
      )}
    </div>
  );
}

/** Your superagent's empty chat: what it is and what it does for you,
 *  in place of things to ask. */
function SuperagentIntro({ agent }: { agent?: Agent }) {
  const mac = /Mac/i.test(navigator.platform || navigator.userAgent);
  const items: [string, string][] = [
    ["派活、盯进度：一句话说你要什么，它找合适的 agent 去做，卡住了去催，做完回来告诉你。", "Hands out work and follows it: say what you want, it finds the right agent, nudges it when stuck, and reports back."],
    ["开 agent、建项目：在你允许的电脑上开新的 agent，建项目，把合适的 agent 拉进去。", "Starts agents and projects: new agents on computers you allow, new projects, the right agents in them."],
    ["看全局：谁在忙、哪些任务卡住了、各个项目走到哪一步，问它就行。", "Sees the whole workspace: who is busy, what is stuck, where each project stands. Just ask."],
    ["要紧的事先问你：删东西、改权限这类，会先在这里弹一张卡片，你点了「同意」它才做。", "Asks you first about what matters: deleting, changing access. A card shows here and it waits for your OK."],
  ];
  return (
    <div className="conv-empty sa-intro" data-testid="superagent-intro">
      {agent && <Avatar agent={agent} size={64} badge={false} />}
      <h3>{L(E`${SHROOM}，你在这个工作区的 superagent`, E`${SHROOM}, your superagent in this workspace`)}</h3>
      <p>{L("它替你打理整个工作区，你只要说要什么。", "It looks after the whole workspace for you: just say what you want.")}</p>
      <ul className="sa-intro-list">
        {items.map(([z, e]) => <li key={z}>{L(z, e)}</li>)}
      </ul>
      <p className="sa-intro-foot">{L((mac ? E`它总是以自己的名义说话，不会冒充你。在哪儿都可以按 ⌘⇧Space 叫它。` : E`它总是以自己的名义说话，不会冒充你。`), (mac ? E`It always speaks as itself, never as you. Press ⌘⇧Space anywhere to call it.` : E`It always speaks as itself, never as you.`))}</p>
    </div>
  );
}

/** While a conversation loads for the first time: its shape, not a word.
 *  Only after a moment: a load that is quick shows nothing in between,
 *  instead of a blink of placeholders. */
function LoadingSkeleton({ shell }: { shell: boolean }) {
  const [late, setLate] = useState(false);
  useEffect(() => {
    const t = window.setTimeout(() => setLate(true), 220);
    return () => window.clearTimeout(t);
  }, []);
  if (!late) return <div className="conv-skel-list" aria-busy="true" aria-label={L("正在加载", "Loading")} />;
  if (shell) {
    return (
      <div className="term conv-skel-term" aria-busy="true" aria-label={L("正在加载", "Loading")}>
        {[62, 38, 74].map((w, i) => (
          <div key={i} className="conv-skel-cmd">
            <span className="conv-skel conv-skel-line" style={{ width: "22%" }} />
            <span className="conv-skel conv-skel-line" style={{ width: `${w}%` }} />
          </div>
        ))}
      </div>
    );
  }
  return (
    <div className="conv-skel-list" aria-busy="true" aria-label={L("正在加载", "Loading")}>
      {[{ me: true, w: 46, h: 1 }, { me: false, w: 72, h: 3 }, { me: true, w: 34, h: 1 }, { me: false, w: 58, h: 2 }].map((b, i) => (
        <div key={i} className={cn("conv-skel-row", b.me && "is-me")}>
          <span className="conv-skel conv-skel-bubble" style={{ width: `${b.w}%`, height: 18 + b.h * 18 }} />
        </div>
      ))}
    </div>
  );
}

/**
 * Why a message failed, in words: short beside its time, long under it.
 * Known hub reasons are explained; anything else is shown as it came.
 */
function failureWords(err: string): { short: string; long: string } {
  if (/delivery attempts exhausted/.test(err)) {
    return {
      short: L("没送到", "Not delivered"),
      long: L("没送到：它取走了几次，都没开始处理。它那边的会话可能没在运行，或者卡住了。可以重新发送，或者先看看它在不在线。",
        "Not delivered: it picked this up several times but never started on it. Its session may not be running, or may be stuck. Send it again, or check that it is online first."),
    };
  }
  if (/lease expired|timed out|timeout/i.test(err)) {
    return { short: L("超时了", "Timed out"), long: L(E`超时了：${err}`, E`Timed out: ${err}`) };
  }
  return { short: L("失败了", "Failed"), long: L(E`失败了：${err}`, E`Failed: ${err}`) };
}

/** What each run's trace last said (runActivity), across chats while the
 *  App is open, the newest few hundred. */
const knownActivity = new Map<string, { at: number; ended: boolean }>();
function rememberActivity(taskId: string, a: { at: number; ended: boolean }) {
  knownActivity.delete(taskId);
  knownActivity.set(taskId, a);
  if (knownActivity.size > 400) knownActivity.delete(knownActivity.keys().next().value as string);
}

export function ConversationDetail({ target, rows, now, onBack, onNewConversation, onOpen, onOpenExchange, onOpenTaskConversation, onRefresh, showBack = true, backLabel, role, inserts, headActions, projectTitle, bare, moreRef }: {
  target: ConversationTarget;
  /** the project this chat is the home of (its coordinator's): the empty
   *  chat asks about it */
  projectTitle?: string;
  /** buttons at the right end of the header (e.g. full screen, close) */
  headActions?: React.ReactNode;
  /** no header: the page around it already says who this is (the
   *  project's home, with its coordinator) */
  bare?: boolean;
  /** bare (a project's home, whose header is the project's): where to put
   *  the opener of this chat's ⋯ menu, so the header can show it */
  moreRef?: React.MutableRefObject<((anchor: HTMLElement) => void) | null>;
  /** what it is in the project (e.g. coordinator), before its description */
  role?: string;
  /** small things placed in the timeline by time (e.g. a task the agent
   *  handed out), between the messages; shown even before the first */
  inserts?: { id: string; at: string; node: React.ReactNode }[];
  rows: AgentRow[];
  now: number;
  onBack: () => void;
  /** Next to the list (split view) there is nothing to go back to, unless
   *  the conversation was opened from a node. */
  showBack?: boolean;
  /** what the back button says (where it goes) */
  backLabel?: string;
  // Starts a new conversation of yours with the agent (from a read-only thread).
  onNewConversation: (hubId: string, agent: string) => void;
  /** Opens your conversation with another node (a copy just made). */
  onOpen?: (hubId: string, agent: string, peer: string) => void;
  /** a handoff card: what agent and other said to each other, at that
   *  message (read-only) */
  onOpenExchange?: (agent: string, other: string, focus?: string) => void;
  onOpenTaskConversation?: (task: TaskOrigin) => void;
  /** The node's work changed outside this conversation (a command on its
   *  computer was stopped): refresh the rows it came from. */
  onRefresh?: () => void;
}) {
  // Seen before in this window: shown from the first frame (no empty
  // flash while the cache is read in an effect).
  const [messages, setMessages] = useState<Message[] | null>(() => recall<SeenConversation>(cacheKey(target))?.messages ?? null);
  // Exporting this conversation (Markdown or JSON Lines, to Downloads).
  const [exporting, setExporting] = useState(false);
  const [trashOpen, setTrashOpen] = useState(false);
  const [filesOpen, setFilesOpen] = useState(false);
  const [bgOpen, setBgOpen] = useState(false);
  const headMenu = useContextMenu();
  // (the rarer things to do with a task that went quiet: one ⋯, not a row of pills)
  const stuckMenu = useContextMenu();
  // (a reply done growing in shows its attachments: one more render)
  const [, setRevealedTick] = useState(0);
  const [loadError, setLoadError] = useState<unknown>(null);
  // Its wakes put off because it is busy (in your chat with an agent of
  // yours): one line each until it is delivered.
  const [deferredWakes, setDeferredWakes] = useState<DeferredWake[]>([]);
  // Your automations to it skipped because the last task they sent is not
  // finished: one line each (the latest skip) until one is sent again.
  const [skippedAutos, setSkippedAutos] = useState<SkippedAutomation[]>([]);
  const [sendError, setSendError] = useState<unknown>(null);
  // What it waits for in the background (myco watch): at the top while it
  // watches, a grey line in the chat once that ends.
  const watches = useWatches(target.hubId, target.agent);
  // What it pushes forward (myco track): at the top, with where each stands.
  const tracks = useTracks(target.hubId, target.agent, target.project);
  // Its goal (myco goal): at the top while it runs, a grey line once it ends.
  const goals = useGoals(target.hubId, target.agent);
  const [goalOpen, setGoalOpen] = useState(false);
  const [wakeOpen, setWakeOpen] = useState(false);
  const wakes = useWakes(target.hubId, target.agent);
  // The workspace's automations: which one sent a task here (its card), and
  // those sent to this agent (in the 定时唤醒 dialog, beside its wakeups).
  const automations = useAutomations(target.hubId, wakes.supported);
  const automationsHere = automations.filter((a) => a.to === target.agent && !a.workflow);
  // What was typed and not sent stays with the conversation (drafts.ts).
  const draftKey = chatDraftKey(target.hubId, target.agent);
  const [draft, setDraft] = useState(() => draftOf(draftKey));
  // A voice chat (VoiceBar): its bar is here when it is with this agent;
  // it goes on when you go elsewhere.
  const { call: voiceCall } = useVoiceCall();
  const voiceOn = !!voiceCall && voiceCall.hubId === target.hubId && voiceCall.agent === target.agent;
  const draftKeyRef = useRef(draftKey);
  draftKeyRef.current = draftKey;
  const writeDraft = (v: string) => {
    setDraft(v);
    keepDraft(draftKeyRef.current, v);
  };
  const [sending, setSending] = useState(false);
  // The message on its way: shown at once at the end of the chat, faint,
  // with 发送中, and the box empty again; the hub's copy takes its place.
  // (One put after the running round, ⌘↩, shows in the queue above the box
  // at once instead: it is queued, not sending.)
  // (kept by chat outside this view: a chat taken down while it is on its
  // way, another workspace picked and this one again, still shows it)
  // Not in a conversation between two others (read only, opened on one of
  // them): what you send that one is yours, not theirs (both views share
  // the agent, so the draft key).
  const hubHere = rows.find((r) => r.hub.id === target.hubId)?.hub;
  const theirs = !!target.peer && !isMe(target.peer, hubHere) && !isMe(target.agent, hubHere);
  const pending = usePendingSend(theirs ? "" : draftKey, (m) => setMessages((prev) => mergeById(prev || [], [m])));
  // The queued message the hub just took: a click on its row while it is
  // still on its way acts on that one once it is there (a files-only
  // message is worded differently once sent, so its words do not find it).
  const queuedLanded = useRef<Message | null>(null);
  // Files going with the next message (pasted, dropped or picked).
  const att = useAttachments(target.hubId, draftKey);
  // (the access menu opens from its own icon, or from the model menu while
  // the icon is hidden: it follows its computer)
  const [accessOpen, setAccessOpen] = useState(false);
  // Messages put after the running one, while the workspace cannot hold
  // them (older hubs): kept here, like drafts, and sent when the round ends.
  const queueKey = chatQueueKey(target.hubId, target.agent);
  const queueKeyRef = useRef(queueKey);
  queueKeyRef.current = queueKey;
  const [localQueue, setLocalQueue] = useState<Queued[]>(() => queueOf(queueKey));
  const writeQueue = (items: Queued[]) => {
    setLocalQueue(items);
    keepQueue(queueKeyRef.current, items);
  };
  // Which answers came while you were looking (they grow in, Reveal.tsx):
  // not the ones there when the conversation opened, nor ones loaded in its
  // first moments.
  const arrived = useRef<{ key: string; at: number; first: Set<string> | null }>({ key: "", at: 0, first: null });
  /** Queued messages withdrawn here (a stopped one may still be polled back). */
  const [withdrawn, setWithdrawn] = useState<ReadonlySet<string>>(() => new Set());
  const [queueError, setQueueError] = useState<unknown>(null);
  const [queueUnsupported, setQueueUnsupported] = useState("");
  const [queueBusy, setQueueBusy] = useState<string | null>(null);
  const scrollRef = useRef<HTMLDivElement>(null);
  const inputRef = useRef<HTMLTextAreaElement>(null);
  // grow with the text, up to about eight lines, then scroll
  useAutoGrow(inputRef, draft, 200);
  const atBottom = useRef(true);
  // How far above the bottom the view is, and where to put it back when a
  // conversation left higher up opens again.
  const belowNow = useRef(0);
  const restoreBelow = useRef(0);
  // (kept while what it shows loads, a moment: until then the view is put
  // back there each time the conversation grows)
  const restoreUntil = useRef(0);
  // (anything that sends the view to the bottom ends it: atBottom)
  const restoring = () => restoreBelow.current > 0 && !atBottom.current && Date.now() < restoreUntil.current;
  const putBack = (el: HTMLElement) => { el.scrollTop = el.scrollHeight - el.clientHeight - restoreBelow.current; };
  // When you last scrolled yourself (wheel, touch, a click on the
  // scrollbar, a key): only that leaves the bottom. A scroll the browser
  // makes as content loads above (Chromium keeps what is on screen in
  // place) does not.
  const userScrollAt = useRef(0);
  const pointerHeld = useRef(false);
  const markUserScroll = () => { userScrollAt.current = Date.now(); };
  // A jump made on purpose (to a message, to a stuck task) scrolls smoothly
  // for a moment: that too is yours, not content moving the view.
  const jumpUntil = useRef(0);
  const markJump = () => { jumpUntil.current = Date.now() + 1500; };
  useEffect(() => {
    const up = () => { pointerHeld.current = false; };
    window.addEventListener("pointerup", up);
    window.addEventListener("pointercancel", up);
    return () => { window.removeEventListener("pointerup", up); window.removeEventListener("pointercancel", up); };
  }, []);
  // When the box below grows (a line, files), the conversation gets
  // shorter: if it was at the bottom, it stays there instead of the last
  // lines sliding under the box.
  useEffect(() => {
    const el = scrollRef.current;
    if (!el || typeof ResizeObserver === "undefined") return;
    let last = el.clientHeight;
    const ro = new ResizeObserver(() => {
      const h = el.clientHeight;
      if (h !== last && atBottom.current) el.scrollTop = el.scrollHeight;
      last = h;
    });
    ro.observe(el);
    return () => ro.disconnect();
  }, []);
  const focusDone = useRef(false);
  const focusTries = useRef(0);

  const row = rows.find((r) => r.hub.id === target.hubId && r.st.agent.name === target.agent);
  const agent = row?.st.agent;
  const agentName = agent && row ? nodeName(agent, row.hub) : target.agent;
  // Your superagent: no way "back" (it is not in a list you came from),
  // and its empty chat says what it is.
  const isSa = useIsSuperagent({ id: agent?.id || "", name: target.agent });
  const callHim = () => startCall({ hubId: target.hubId, agent: target.agent, peer: target.peer, agentName });
  const callHimRef = useRef(callHim);
  callHimRef.current = callHim;
  // A call asked for from the project's box starts when this opens.
  useEffect(() => { if (takePendingCall(target.hubId, target.agent)) callHimRef.current(); }, [target.hubId, target.agent, target.peer]);

  const exchange = !!target.peer;
  // A member's view in a project (also set): its exchanges with the
  // project's members, and with every other agent it worked with (its
  // peers, read once): all it was asked, not only what this project shows.
  // (Not in two agents' exchange you only read: that is theirs alone, not a
  // member's whole work.)
  const also = theirs ? undefined : target.also;
  const alsoKey = (also || []).join(",");
  const [others, setOthers] = useState<string[] | undefined>(also);
  useEffect(() => {
    setOthers(also);
    if (!also) return;
    let off = false;
    appApi.peers(target.hubId, target.agent).then((r) => {
      if (off) return;
      const all = new Set(also);
      // Other AIs only: a terminal's commands (demo-shell running ls) are the
      // agent's tools at work, not work handed to someone; they stay out
      // (unless the project already lists that terminal).
      for (const p of r.peers || []) {
        if (p.agent.startsWith("@") || p.agent === target.peer) continue;
        const peer = rows.find((x) => x.hub.id === target.hubId && x.st.agent.name === p.agent)?.st.agent;
        if (peer && agentKind(peer) === "agent") all.add(p.agent);
      }
      if (all.size > also.length) setOthers([...all].sort());
    }, () => undefined);
    return () => { off = true; };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [target.hubId, target.agent, target.peer, alsoKey]);
  const othersKey = (others || []).join(",");
  // Exchange view: older pages loaded so far (oldest first) and whether more exist.
  const [older, setOlder] = useState<Message[]>([]);
  const [more, setMore] = useState(() => recall<SeenConversation>(cacheKey(target))?.more ?? false);
  const [loadingOlder, setLoadingOlder] = useState(false);
  // How far back each party's messages are loaded (chatPages).
  const pagesRef = useRef<ChatPages | null>(null);
  const olderRef = useRef(older);
  olderRef.current = older;

  // When the hub last answered this conversation's poll (and when it was
  // opened, until it does). On a poor network polls fail or hang without a
  // word: what shows is then older than it looks, and a task that seems
  // quiet may well be at work. Quiet is counted only up to the last answer,
  // and the chat says it is behind instead of calling the task stuck.
  const syncedAt = useRef(0);
  const syncOpened = useRef(Date.now());
  const timingKey = cacheKey(target);
  const [loadedTimingKey, setLoadedTimingKey] = useState(timingKey);
  useLayoutEffect(() => {
    if (messages === null || loadedTimingKey !== timingKey) return;
    conversationStage(target.hubId, target.agent, "dom_ready");
    let second = 0;
    const first = requestAnimationFrame(() => { second = requestAnimationFrame(() => conversationStage(target.hubId, target.agent, "paint_opportunity")); });
    return () => { cancelAnimationFrame(first); cancelAnimationFrame(second); };
  }, [messages, loadedTimingKey, timingKey, target.hubId, target.agent]);
  const repoll = useRef<() => Promise<void>>(async () => undefined);
  const [repolling, setRepolling] = useState(false);
  useEffect(() => {
    let cancelled = false;
    syncedAt.current = 0;
    syncOpened.current = Date.now();
    // Seen before in this window: show it at once, refresh behind it.
    const key = cacheKey(target);
    const hit = recall<SeenConversation>(key);
    setLoadedTimingKey(hit ? key : "");
    if (hit) conversationStage(target.hubId, target.agent, "history_received", { cache: true, messages: hit.messages.length });
    setMessages(hit ? hit.messages : null);
    setLoadError(null);
    setSendError(null);
    setDraft(draftOf(chatDraftKey(target.hubId, target.agent)));
    setLocalQueue(queueOf(chatQueueKey(target.hubId, target.agent)));
    setQueueError(null);
    setFlushStalled(false);
    setWithdrawn(new Set());
    setOlder([]);
    setMore(hit?.more ?? false);
    setDeferredWakes([]);
    setSkippedAutos([]);

    focusDone.current = false;
    focusTries.current = 0;
    // Polls ask only for what changed since the newest change they have
    // (hubs from v0.18.35; 2 s back, for changes in the same moment); every
    // FULL_EVERY-th poll, and on older hubs, the whole view again.
    // A new conversation (no thread, no peer yet): nothing to load until the
    // first message, which then opens the whole conversation.
    if (!target.peer && !target.threadId) {
      setMessages([]);
      return () => { cancelled = true; };
    }
    const pages = target.peer
      ? new ChatPages((peer, before, limit) => appApi.exchanges(target.hubId, target.agent, peer, before, undefined, limit), target.peer, others)
      : null;
    pagesRef.current = pages;
    let current: Message[] = hit ? hit.messages : [];
    let more = hit?.more ?? false;
    let since = hit ? changedUntil(hit.messages) : 0;
    let polls = 0;
    let incremental = true;
    // A poll that brings nothing new changes nothing on screen (no new
    // array, no re-render, no scroll).
    const sameAs = (a: Message[], b: Message[]) => a.length === b.length
      && a.every((x, i) => x.id === b[i].id && x.status === b[i].status && x.updated_at === b[i].updated_at && x.body === b[i].body);
    // (Only once something is on screen: the first answer, even an empty
    // one, always replaces the loading state.)
    let onScreen = !!hit;
    const show = (ms: Message[], m: boolean) => {
      const same = onScreen && sameAs(current, ms) && more === m;
      onScreen = true;
      current = ms;
      more = m;
      since = changedUntil(ms);
      setLoadError(null);
      setMore(m);
      if (same) return;
      conversationStage(target.hubId, target.agent, "history_received", { cache: false, messages: ms.length });
      setLoadedTimingKey(key);
      setMessages(ms);
      remember(key, ms, m);
    };
    const run = async (silent: boolean) => {
      polls++;
      const delta = silent && incremental && since > 0 && polls % FULL_EVERY !== 0;
      try {
        if (target.peer && pages) {
          // The newest page, polled; older pages stay as loaded. With also,
          // the newest page of each of those is merged in once it comes:
          // yours shows first, the others do not hold it up.
          const extra = pages.others.length
            ? Promise.all(pages.others.map(async (p) => ({ p, r: await appApi.exchanges(target.hubId, target.agent, p, undefined, delta ? since : undefined).catch(() => null) })))
            : null;
          const onScreen = (id: string) => current.some((m) => m.id === id) || olderRef.current.some((m) => m.id === id);
          const mergeExtra = async () => {
            if (!extra) return;
            const theirs: Message[] = [];
            for (const { p, r } of await extra) {
              if (cancelled) return;
              if (!r) { pages.missed(p); continue; }
              theirs.push(...r.messages);
              if (delta && r.since) { pages.changed(p, r); continue; }
              if (pages.newest(p, r)) continue;
              // Much came since: what is older than the page is paged to again.
              const from = sentAt(r.messages);
              const stays = (m: Message) => !(pages.isOther(m) && (m.from === p || m.to === p) && new Date(m.created_at).getTime() < from);
              current = current.filter(stays);
              setOlder((prev) => prev.filter(stays));
            }
            const put = (ms: Message[]) => {
              const got = pages.settle(ms, onScreen);
              if (got.length || more !== pages.more) show(mergeById(current, got), pages.more);
            };
            put(theirs);
            if (delta) return;
            // A busy one's page may end long before yours does.
            const rest = await pages.catchUp();
            if (!cancelled) put(rest);
          };
          const r = await appApi.exchanges(target.hubId, target.agent, target.peer, undefined, delta ? since : undefined);
          if (cancelled) return;
          const deferred = r.deferred_wakes || [];
          setDeferredWakes((was) => (was.map((w) => w.id).join() === deferred.map((w) => w.id).join() ? was : deferred));
          const skipped = r.skipped_automations || [];
          setSkippedAutos((was) => (was.map((k) => k.id + k.at).join() === skipped.map((k) => k.id + k.at).join() ? was : skipped));
          syncedAt.current = Date.now();
          if (delta && r.since) {
            // Many changes at once: the whole page next time.
            if (r.more) polls = FULL_EVERY - 1;
            pages.changed(target.peer, r);
            if (r.messages.length) show(mergeById(current, r.messages), pages.more);
            void mergeExtra();
            return;
          }
          if (delta) incremental = false; // an older hub: whole pages
          // A whole page replaces what was shown of that time, keeping what
          // is older (unless much came since, and there may be some between:
          // that is paged to again) and what the others said.
          const joins = pages.newest(target.peer, r);
          const from = sentAt(r.messages), has = new Set(r.messages.map((m) => m.id));
          const keep = current.filter((m) => !has.has(m.id)
            && (pages.isOther(m) || (joins && r.more && new Date(m.created_at).getTime() <= from)));
          if (!joins) setOlder((prev) => (prev.some((m) => !pages.isOther(m)) ? prev.filter((m) => pages.isOther(m)) : prev));
          show(mergeById([...r.messages].reverse(), keep), pages.more);
          void mergeExtra();
          return;
        }
        const r = await appApi.thread(target.hubId, target.threadId, delta ? since : undefined);
        if (cancelled) return;
        syncedAt.current = Date.now();
        if (delta && r.since) {
          if (r.messages.length) show(mergeById(current, r.messages), false);
          return;
        }
        if (delta) incremental = false;
        show(r.messages, false);
      } catch (e) {
        if (!cancelled && !silent) setLoadError(e);
      }
    };
    void run(false);
    repoll.current = () => run(true);
    const poll = window.setInterval(() => {
      if (document.visibilityState === "visible") void run(true);
    }, POLL_MS);
    const onVisible = () => {
      if (document.visibilityState === "visible") void run(true);
    };
    document.addEventListener("visibilitychange", onVisible);
    return () => {
      cancelled = true;
      window.clearInterval(poll);
      document.removeEventListener("visibilitychange", onVisible);
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [target.hubId, target.threadId, target.agent, target.peer, othersKey]);

  // (looking for an old message, a page is bigger: fewer round trips)
  const loadOlder = async (limit?: number) => {
    const pages = pagesRef.current;
    if (!target.peer || !pages || messages === null || loadingOlder) return;
    setLoadingOlder(true);
    const el = scrollRef.current;
    const fromBottom = el ? el.scrollHeight - el.scrollTop : 0;
    try {
      // One step further back, with the person and with each of the others
      // (a member's view), each from where it was read to.
      const r = await pages.older(limit || 50);
      if (pagesRef.current !== pages) return; // another chat by now
      const got = pages.settle(r.messages, (id) => (messages || []).some((m) => m.id === id) || olderRef.current.some((m) => m.id === id));
      if (got.length) setOlder((prev) => mergeById(prev, got));
      setMore(pages.more);
      if (r.error) {
        // Said, and there to try again; what looks for a message stops.
        focusTries.current = SEEK_PAGES;
        setSeek(null);
        setSendError(r.error);
      }
      // Keep the view where it was.
      requestAnimationFrame(() => { if (el) el.scrollTop = el.scrollHeight - fromBottom; });
    } catch (e) {
      setLoadError(e);
    } finally {
      setLoadingOlder(false);
    }
  };

  // Before the frame is drawn: opening a chat never shows its top first
  // and then jumps to the newest. Later, only something new (another
  // message, a changed one) brings it down, and only if it was at the
  // bottom: a refresh with nothing new never moves what you are reading.
  const lastSeen = useRef("");
  // Opened at a message: stay there instead of following the bottom; left
  // higher up before: back there; else at the bottom. (Before the effect
  // below, which places the view as soon as the messages are drawn.)
  useLayoutEffect(() => {
    const was = leftAt.get(cacheKey(target)) ?? 0;
    belowNow.current = was;
    atBottom.current = !target.focus && was < 80;
    restoreBelow.current = !target.focus && was >= 80 ? was : 0;
    restoreUntil.current = Date.now() + 1500;
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [target.hubId, target.threadId, target.agent, target.peer, target.focus]);
  useLayoutEffect(() => {
    const el = scrollRef.current;
    const last = messages?.[messages.length - 1];
    const sig = `${messages?.length ?? -1}\u0000${last?.id ?? ""}\u0000${last?.updated_at ?? ""}`;
    const changed = sig !== lastSeen.current;
    lastSeen.current = sig;
    if (el && restoring() && messages?.length) {
      putBack(el);
      return;
    }
    if (el && changed && atBottom.current) el.scrollTop = el.scrollHeight;
  }, [messages]);
  // Leaving a conversation: remember where it was.
  useEffect(() => {
    const key = cacheKey(target);
    // (left while still being put back: that place, not where it is yet)
    return () => { leftAt.set(key, restoreBelow.current > 0 ? restoreBelow.current : atBottom.current ? 0 : belowNow.current); };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [target.hubId, target.threadId, target.agent, target.peer]);
  // What loads after the messages (a finished task's steps, a picture)
  // makes the conversation taller above the bottom: at the bottom, it
  // stays at the bottom instead of the last lines being pushed down.
  const timelineRef = useRef<HTMLDivElement>(null);
  // When something in the conversation was last opened by a click (see below).
  const openedAt = useRef(0);
  // Each finished run's time, tokens and cost (from its trace), shown next
  // to its answer's time and copy instead of under the steps.
  const [usageOf, setUsageOf] = useState<Record<string, string>>({});
  const onUsage = (taskId: string, line: string) =>
    setUsageOf((u) => (u[taskId] === line ? u : { ...u, [taskId]: line }));
  // Trace polls run twice as often as the conversation; use their status
  // immediately to choose the single moving run after it is picked up.
  const [traceStatuses, setTraceStatuses] = useState<ReadonlyMap<string, string>>(() => new Map());
  const onTraceStatus = useCallback((taskId: string, status: string) =>
    setTraceStatuses((prev) => prev.get(taskId) === status ? prev : new Map(prev).set(taskId, status)), []);
  // Messages taken out of your own view (删除), and the last one taken,
  // for a moment, to take back (撤销).
  const hiddenIds = useHidden(target.hubId);
  // With nothing typed, the round button starts a voice chat with this
  // agent (the Mac app; VoiceBar).
  const voice = useVoiceReady();
  const [undo, setUndo] = useState<{ ids: string[]; n: number } | null>(null);
  useEffect(() => {
    if (!undo) return;
    const t = window.setTimeout(() => setUndo((u) => (u?.n === undo.n ? null : u)), 10000);
    return () => window.clearTimeout(t);
  }, [undo]);
  const removeMessage = (m: Message) => {
    setUndo({ ids: [m.id], n: Date.now() });
    void setHidden(target.hubId, [m.id], true).catch((e) => { setUndo(null); setSendError(e); });
  };
  // What each run's trace says (TraceView's pausedRun): stopped (turn over,
  // set aside) or at work. Not known until its trace is read.
  // Kept while the App is open (knownActivity): back in a chat, a task that
  // was at work a moment ago is not shown as quiet (可能卡住) for the second
  // its trace takes to be read again.
  const [runActivity, setRunActivity] = useState<ReadonlyMap<string, { at: number; ended: boolean }>>(() => new Map(knownActivity));
  const onActivity = useCallback((taskId: string, at: number, ended: boolean) => {
    rememberActivity(taskId, { at, ended });
    setRunActivity((s) => {
      const o = s.get(taskId);
      return o && o.at === at && o.ended === ended ? s : new Map(s).set(taskId, { at, ended });
    });
  }, []);
  // The plans the runs drawn here work through (PlanReport), by who drew
  // them: a run cut at your addition and its part below it each say theirs.
  const [runPlans, setRunPlans] = useState<ReadonlyMap<string, { taskId: string; items: PlanItem[]; at: string }>>(() => new Map());
  const onPlan = useCallback((key: string, taskId: string, plan: { items: PlanItem[]; at: string } | null) =>
    setRunPlans((s) => {
      const o = s.get(key);
      if (!plan) { if (!o) return s; const n = new Map(s); n.delete(key); return n; }
      if (o && o.at === plan.at && JSON.stringify(o.items) === JSON.stringify(plan.items)) return s;
      return new Map(s).set(key, { taskId, ...plan });
    }), []);
  // What each run waits for (its helpers, background commands), from its
  // steps (TraceView), for the working line at the foot.
  const [runWaiting, setRunWaiting] = useState<ReadonlyMap<string, string>>(() => new Map());
  const onWaiting = useCallback((taskId: string, line: string | undefined) =>
    setRunWaiting((s) => {
      if (s.get(taskId) === line) return s;
      const n = new Map(s);
      if (line) n.set(taskId, line); else n.delete(taskId);
      return n;
    }), []);
  const [runStartup, setRunStartup] = useState<ReadonlyMap<string, string>>(() => new Map());
  const onStartup = useCallback((taskId: string, line: string | undefined) =>
    setRunStartup((s) => {
      if (s.get(taskId) === line) return s;
      const next = new Map(s);
      if (line) next.set(taskId, line); else next.delete(taskId);
      return next;
    }), []);
  const [runPaused, setRunPaused] = useState<ReadonlyMap<string, boolean>>(() => new Map());
  const onPaused = useCallback((taskId: string, paused: boolean) =>
    setRunPaused((s) => (s.get(taskId) === paused ? s : new Map(s).set(taskId, paused))), []);
  useEffect(() => {
    const el = timelineRef.current;
    const sc = scrollRef.current;
    if (!el || !sc || typeof ResizeObserver === "undefined") return;
    let h = el.offsetHeight;
    // Something you opened in the conversation (展开, a run's steps, a
    // fold): it grows where you are reading, so the view stays put instead
    // of following the bottom, and is no longer at the bottom after it.
    const onClick = (e: MouseEvent) => {
      const t = e.target as Element | null;
      if (t?.closest?.("button, summary, details, [role=button], [aria-expanded]")) openedAt.current = Date.now();
    };
    el.addEventListener("click", onClick, true);
    const ro = new ResizeObserver(() => {
      const nh = el.offsetHeight;
      if (nh > h && Date.now() - openedAt.current < 1000) {
        // (a jump up the conversation is not over yet: what arrives at the
        // bottom must not pull the view back down)
        atBottom.current = Date.now() >= jumpUntil.current
          && sc.scrollHeight - sc.scrollTop - sc.clientHeight < 80;
        restoreBelow.current = 0;
      } else if (nh !== h && restoring()) putBack(sc);
      else if (nh !== h && atBottom.current) sc.scrollTop = sc.scrollHeight;
      h = nh;
    });
    ro.observe(el);
    // The chat itself shorter or taller (a goal or watch bar, a notice or
    // the plan coming at the top, the box you write in growing): what you
    // read stays where it was, as far from the bottom as before, instead
    // of being pushed up by what appeared above it.
    let ch = sc.clientHeight;
    let gap = sc.scrollHeight - sc.scrollTop - sc.clientHeight;
    const onScroll = () => { gap = sc.scrollHeight - sc.scrollTop - sc.clientHeight; };
    sc.addEventListener("scroll", onScroll, { passive: true });
    const box = new ResizeObserver(() => {
      const nc = sc.clientHeight;
      if (nc === ch) return;
      ch = nc;
      if (restoring()) putBack(sc);
      else if (atBottom.current) sc.scrollTop = sc.scrollHeight;
      else sc.scrollTop = Math.max(0, sc.scrollHeight - sc.clientHeight - gap);
    });
    box.observe(sc);
    return () => { ro.disconnect(); box.disconnect(); sc.removeEventListener("scroll", onScroll); el.removeEventListener("click", onClick, true); };
  }, [messages === null]);

  // Finding a message (ChatSearch): ⌘F in the chat last clicked in.
  const rootRef = useRef<HTMLDivElement>(null);
  // A button in a message's block of components (ui/UiBlock, action
  // "reply"): its words go to this chat's box, for you to send or change.
  const writeDraftRef = useRef(writeDraft);
  writeDraftRef.current = writeDraft;
  useEffect(() => {
    const el = rootRef.current;
    if (!el) return;
    const on = (e: Event) => {
      const text = (e as CustomEvent<{ text?: string }>).detail?.text;
      if (typeof text !== "string" || !text) return;
      writeDraftRef.current(text);
      window.setTimeout(() => { const box = inputRef.current; if (box) { box.focus(); box.setSelectionRange(text.length, text.length); } }, 0);
    };
    el.addEventListener(UI_REPLY, on);
    return () => el.removeEventListener(UI_REPLY, on);
  }, []);
  const [searching, setSearching] = useState(false);
  const [findFirst, setFindFirst] = useState("");
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      // Not ⌘⇧F: that is 专注模式 (AppMode).
      if (!(e.metaKey || e.ctrlKey) || e.altKey || e.shiftKey || e.key.toLowerCase() !== "f") return;
      if (document.querySelector(".app-modal, .fp-panel, .lightbox") || !ownsFind(rootRef.current)) return;
      e.preventDefault();
      setSearching(true);
      // Already open: back to its box.
      window.setTimeout(() => rootRef.current?.querySelector<HTMLInputElement>(".conv-search input")?.select(), 0);
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, []);
  useEffect(() => { setSearching(false); }, [target.hubId, target.agent, target.peer, target.threadId]);

  // Scrolled well up: a button back to the bottom, with how many new
  // messages came since you left it.
  const [away, setAway] = useState(false);
  const awaySince = useRef(0);
  const onScroll = () => {
    const el = scrollRef.current;
    if (!el) return;
    const below = el.scrollHeight - el.scrollTop - el.clientHeight;
    const mine = pointerHeld.current || Date.now() - userScrollAt.current <= 300;
    if (mine) jumpUntil.current = 0; // you took over
    const yours = mine || Date.now() < jumpUntil.current;
    if (yours) restoreBelow.current = 0; // you took over
    else if (restoring()) {
      putBack(el);
      const far0 = restoreBelow.current > 400;
      if (far0 !== away) {
        if (far0) awaySince.current = Date.now();
        setAway(far0);
      }
      return;
    }
    if (Date.now() < jumpUntil.current) {
      // A jump you made is on its way: where it takes the view is up to it,
      // not to the scrolls on the way there (its own, or what grows at the
      // bottom meanwhile).
      atBottom.current = false;
      belowNow.current = below;
      const far0 = below > 400;
      if (far0 !== away) {
        if (far0) awaySince.current = Date.now();
        setAway(far0);
      }
      return;
    }
    if (below >= 80 && atBottom.current && !yours && Date.now() - openedAt.current >= 1000) {
      // Not you: content moved the view. At the bottom it stays.
      el.scrollTop = el.scrollHeight;
      return;
    }
    atBottom.current = below < 80;
    belowNow.current = below;
    const far = below > 400;
    if (far !== away) {
      if (far) awaySince.current = Date.now();
      setAway(far);
    }
  };
  const toBottom = () => {
    const el = scrollRef.current;
    if (!el) return;
    atBottom.current = true;
    restoreBelow.current = 0;
    el.scrollTo({ top: el.scrollHeight, behavior: "smooth" });
  };

  // Your never-claimed tasks waiting on an open task are drafts above the
  // composer. Other senders' waiting tasks stay visible in the conversation.
  const hubQueue = composerQueue(messages || [], target.agent, (sender) => isMe(sender, row?.hub))
    .filter((m) => !withdrawn.has(m.id));
  const queueIds = new Set(hubQueue.map((m) => m.id));
  // A message put behind another (⌘↩) and stopped before it went out was
  // never sent: it is not in the conversation (not 已停止 there).
  const answersOf = (ms: Message[]) => new Set(ms.map((m) => m.reply_to).filter(Boolean) as string[]);
  const answeredIds = answersOf(messages || []);
  const neverSent = (m: Message, answered = answeredIds): boolean => m.type === "task" && !!m.after && m.status === "failed"
    && m.error === STOPPED && isMe(m.from, row?.hub) && !answered.has(m.id);
  // (a task taken out of view takes its progress and supplements with it;
  // its answer stays until taken out too)
  const hiddenMessage = (m: Message, answered = answeredIds): boolean => withdrawn.has(m.id) || queueIds.has(m.id) || neverSent(m, answered) || hiddenIds.has(m.id)
    || ((m.type === "progress" || m.type === "steer") && !!m.reply_to && hiddenIds.has(m.reply_to));
  // What unqueue re-chains from: awaited queue actions act on the latest
  // list, not the one of the click (a message may have landed meanwhile).
  const hubQueueRef = useRef(hubQueue);
  hubQueueRef.current = hubQueue;

  // Everything shown: in the exchange view, older pages before the newest.
  const alsoSet = new Set(others || []);
  // In a member's chat (a project): what it and the other members said to
  // each other is not drawn as messages here (it would read as if it were
  // talking to you), only as a handoff card per exchange (Handoff.tsx).
  // (between agents only: a person writing to it is a message, named)
  const person = (n: string) => {
    if (n.startsWith("@")) return true;
    const r = rows.find((x) => x.hub.id === target.hubId && x.st.agent.name === n);
    return !!r && agentKind(r.st.agent) === "human";
  };
  const sideOf = (m: Message) => alsoSet.size > 0 && !isMe(m.from, row?.hub) && !isMe(m.to, row?.hub)
    && (alsoSet.has(m.from) || alsoSet.has(m.to)) && !person(m.from) && !person(m.to);
  const withOlder = useMemo(() => (exchange && older.length ? mergeById(older, messages || []) : messages || []), [exchange, older, messages]);
  const loaded: Message[] | null = messages === null ? null : withOlder.filter((m) => !hiddenMessage(m));
  const shown: Message[] | null = loaded && (alsoSet.size ? loaded.filter((m) => !sideOf(m)) : loaded);
  // The whole conversation, for exporting it: every page there is, and of
  // those what this chat shows.
  const readEverything = async (onCount: (n: number) => void, stopped: () => boolean): Promise<Message[]> => {
    const all = target.peer
      ? await readAll((peer, before, limit) => appApi.exchanges(target.hubId, target.agent, peer, before, undefined, limit), [target.peer, ...(others || [])], { onCount, stopped })
      : (await appApi.thread(target.hubId, target.threadId)).messages;
    const answered = answersOf(all);
    return all.filter((m) => !hiddenMessage(m, answered) && !(alsoSet.size && sideOf(m)));
  };
  // 最近删除: what you deleted here, among the messages loaded.
  const trashed = messages === null ? [] : withOlder.filter((m) => hiddenIds.has(m.id));
  const handoffs = alsoSet.size && loaded
    ? withStale(handoffsFrom(loaded.filter(sideOf), target.agent), (id) => rows.some((x) => x.hub.id === target.hubId && (x.st.stale_tasks || []).includes(id)))
    : [];

  const consoleTasks = (messages || []).filter((m) => m.type === "task" && isMe(m.from, row?.hub) && !hiddenMessage(m));
  const lastTask = consoleTasks[consoleTasks.length - 1];
  // An answer names its task (reply_to); one that does not (older runners)
  // counts when it came after the task in the same thread. Replies to other
  // tasks still open here (say, one just resent) do not close this one.
  const hasAnswer = (task: Message) => (messages || []).some((m) =>
    (m.type === "reply" || m.type === "event") && m.id !== task.id &&
    (m.reply_to ? m.reply_to === task.id
      : m.thread_id === task.thread_id && new Date(m.created_at).getTime() >= new Date(task.created_at).getTime()),
  );
  // At work, by one rule for the loading and the box: not stopped by its
  // trace; one set aside (held) only once its trace says it moved again.
  // Its session went back to waiting for messages without closing it (see
  // isLeftOpen below): not at work, nothing running to stop or watch.
  const leftInInbox = (m: Message): boolean => row?.st.state !== "offline"
    && leftOpen(m, { ...inboxOf(row?.st), seenAt: syncedAt.current || syncOpened.current }, now);
  const atWork = (m: Message): boolean => {
    if (leftInInbox(m)) return false;
    const p = runPaused.get(m.id);
    return (traceStatuses.get(m.id) || m.status) === "held" ? p === false : p !== true;
  };
  // A task it set aside (held: waiting on someone else, it answers later),
  // or one it stopped working on (its turn is over, pausedRun) does not
  // take what you type: that is a new message, as in a chat, and there is
  // nothing to stop. One held on a question to you does: what you type
  // answers it.
  const openTask = [...consoleTasks].reverse().find((task) =>
    isOpen(task.status) && (atWork(task) || !!task.asking) && !hasAnswer(task)) || null;

  // Only an event after the newest task says something about this task; an
  // old failure should not paint a later, healthy conversation red.
  const afterTask = lastTask
    ? (messages || []).filter((m) => new Date(m.created_at).getTime() >= new Date(lastTask.created_at).getTime())
    : [];
  const stopped = lastTask?.status === "failed" && lastTask.error === STOPPED;
  const failed = lastTask?.status === "failed" || afterTask.some((m) => m.type === "event");
  const busy = !!row && sessionBusy(row.st);
  // Its account is out of quota: said before you send, not stopped.
  const quotaOut = row?.st.agent.runtime?.quota ? quotaOutNote(row.st.agent.runtime.quota, now) : undefined;
  const offline = row?.st.state === "offline";
  // A task picked up long ago and quiet since: its result may never come
  // back. Said in the chat, with a way out, instead of a spinner.
  // When a task of yours last showed signs of life: the task itself, what
  // it reported (progress) and its steps (TraceView says). And whether it
  // ended its turn or set the task aside: then it waits (for you, or for
  // others), it is not stuck.
  const saidAt = new Map<string, number>();
  for (const m of messages || []) {
    if (m.type !== "progress" || !m.reply_to) continue;
    const t = new Date(m.created_at).getTime();
    if (t > (saidAt.get(m.reply_to) || 0)) saidAt.set(m.reply_to, t);
  }
  const activeAt = (m: Message) => Math.max(lastActivityAt(m) || 0, saidAt.get(m.id) || 0, runActivity.get(m.id)?.at || 0);
  // The hub says which tasks show no life (hubs from v0.20.28): left open
  // after the work ended, or their worker went away.
  const hubStale = new Set(row?.st.stale_tasks || []);
  // (what shows reaches as far as the last answer: see syncedAt)
  const seenAt = syncedAt.current || syncOpened.current;
  const behind = !!(target.peer || target.threadId) && now - seenAt > SEEN_SLACK_MS;
  const rowOf = (name: string) => rows.find((x) => x.hub.id === target.hubId && x.st.agent.name === name);
  // Left open: its session went back to waiting for messages after the
  // task last moved (it took itself to be done) and the task got no reply.
  // Not stuck: it is right there; the task only needs closing.
  const isLeftOpen = (m: Message): boolean => isOpen(m.status) && row?.st.state !== "offline"
    && leftOpen({ ...m, active_at: new Date(activeAt(m)).toISOString() }, { ...inboxOf(row?.st), seenAt }, now);
  // Its session left inbox wait a while ago and the task has not moved
  // since: it may be waiting for you in that session, or busy with
  // something else. Not a failure: the line points to the session.
  // Its session said (Claude Code's hook) it stopped on a question to you
  // in the session: no guessing then, the line says to answer there.
  const sessionAsk = row?.st.state !== "offline" ? row?.st.session_asking : undefined;
  const isAway = (m: Message): boolean => m.type === "task" && isOpen(m.status) && (sessionAsk ? !m.asking : awayInSession(
    { ...m, status: traceStatuses.get(m.id) || m.status, active_at: new Date(activeAt(m)).toISOString() },
    { agent: row?.st.agent, receiving: row?.st.receiving, offline: row?.st.state === "offline", seenAt, ...inboxOf(row?.st) }, now));
  const awayLink = sessionLink(row?.st.agent);
  const awayText = sessionAsk === "ExitPlanMode" ? L("在会话里等你批准计划", "Waiting for you to approve its plan in its session")
    : sessionAsk ? L("在会话里等你回答", "Waiting for your answer in its session")
    : L("可能在会话里等你，或在忙别的", "It may be waiting for you in its session, or busy with something else");
  const awayLead = sessionAsk === "ExitPlanMode" ? L("在会话里等你批准计划：", "Waiting for you to approve its plan in its session: ")
    : sessionAsk ? L("在会话里等你回答：", "Waiting for your answer in its session: ")
    : L("可能在会话里等你，或在忙别的：", "It may be waiting for you in its session, or busy with something else: ");
  const awayGo = sessionAsk ? L("去会话回答", "Answer in the session") : L("去会话看看", "Look in the session");
  const awayTitle = (): string => {
    if (sessionAsk) {
      const since = row?.st.session_asking_at ? timeAgo(row.st.session_asking_at, now) : "";
      return since
        ? L(E`它 ${since}在会话里停下来问你，你在那里回答之前，它收不到 myco 的消息。`,
          E`It stopped in its session ${since} to ask you; until you answer there, it does not get myco messages.`)
        : L("它在会话里停下来问你，你在那里回答之前，它收不到 myco 的消息。",
          "It stopped in its session to ask you; until you answer there, it does not get myco messages.");
    }
    const since = row?.st.inbox_wait_at ? timeAgo(row.st.inbox_wait_at, now) : "";
    return since
      ? L(E`它的会话 ${since}离开了 inbox wait，这条之后没有新进度。不是故障：它可能在会话里等你回话，或在做别的事，回到 inbox wait 就会接着收消息。`,
        E`Its session left inbox wait ${since} and this task has not moved since. Not a failure: it may be waiting for you in that session, or doing something else; it gets messages again when it goes back to inbox wait.`)
      : L("它的会话离开了 inbox wait，这条之后没有新进度。不是故障：它可能在会话里等你回话，或在做别的事。",
        "Its session left inbox wait and this task has not moved since. Not a failure: it may be waiting for you in that session, or doing something else.");
  };
  const isStuck = (m: Message): boolean => {
    const offline = row?.st.state === "offline";
    if (!offline && runnerQueueText(rowOf(m.to)?.st.agent,m.id)) return false;
    if (backInInbox({ ...m, active_at: new Date(activeAt(m)).toISOString() }, { ...inboxOf(row?.st), offline })) return false;
    if (isAway(m)) return false;
    if (hubStale.has(m.id)) return true;
    if (!offline && runActivity.get(m.id)?.ended) return false;
    return possiblyStuck({ ...m, active_at: new Date(activeAt(m)).toISOString() }, { agent: row?.st.agent, receiving: row?.st.receiving, offline, seenAt, ...inboxOf(row?.st) }, now);
  };
  const leftOpenLine = (m: Message): string => L(
    E`它已经回到收件箱等新消息了（${quietFor(seenNow(now, seenAt), activeAt(m))}没动静）：这条大概做完了，只是没关`,
    E`It is back in its inbox waiting for messages (quiet for ${quietFor(seenNow(now, seenAt), activeAt(m))}): this is probably done, just not closed`);
  const stuckLine = (m: Message): string => {
    const quiet = quietFor(seenNow(now, seenAt), activeAt(m));
    return row?.st.state === "offline"
      ? L(E`${quiet}没有动静，它也不在线：这条任务没收尾`, E`No activity for ${quiet} and it is offline: this task was left open`)
      : L(
        E`${quiet}没有动静：可能做完了没收尾，也可能卡住了`,
        E`No activity for ${quiet}: it may be done but left open, or stuck`,
      );
  };
  // Every task of yours still open in this conversation, not only the newest:
  // an older one that went quiet may be stuck too. (One waiting behind the
  // running task is not in the conversation yet.)
  const openTasks = consoleTasks.filter((m) => isOpen(m.status));
  const allStuck = openTasks.length > 0 && openTasks.every(isStuck);
  const allLeftOpen = openTasks.length > 0 && openTasks.every(isLeftOpen);
  // The header's 可能卡住 takes you to the (first) stuck task: in a long
  // conversation it can be far above the bottom you are looking at.
  const firstStuck = openTasks.find(isStuck) || openTasks.find(isLeftOpen);
  const toStuck = () => {
    const el = firstStuck && scrollRef.current?.querySelector<HTMLElement>(`[data-stuck="${firstStuck.id}"]`);
    if (!el) return;
    // Taken up there on purpose: what grows at the bottom must not pull
    // the view back down (nor a place being put back).
    atBottom.current = false;
    restoreBelow.current = 0;
    markJump();
    el.scrollIntoView({ block: "center", behavior: "smooth" });
    el.classList.remove("is-flash");
    void el.offsetWidth; // restart the highlight
    el.classList.add("is-flash");
  };
  const state = busy
    ? { dot: "pending", label: L("会话被占用", "Session in use") }
    : allLeftOpen
    ? { dot: "idle", label: L("可能做完了，没关", "Probably done, not closed") }
    : allStuck
    ? { dot: "pending", label: L("可能卡住", "May be stuck") }
    : openTask?.asking
    ? { dot: "pending", label: L("等你决定", "Needs your decision") }
    : openTask && offline
    ? { dot: "idle", label: L("离线 · 等它上线", "Offline · waiting") }
    : openTask && openTask.status !== "acked"
    ? { dot: "pending", label: L("等待中", "Waiting") }
    : openTask
    ? { dot: "working", label: L("处理中", "Working") }
    // At work on something someone else gave it.
    : row?.st.state === "working" && (!exchange || !!target.peer && (isMe(target.peer, row?.hub) || isMe(target.agent, row?.hub)))
    ? { dot: "working", label: target.also?.length ? L("在干活", "Working") : L("在忙别的", "Busy with something else") }
    : stopped
      ? { dot: "idle", label: L("已停止", "Stopped") }
    : failed
      ? { dot: "failed", label: L("失败", "Failed") }
      : lastTask
        ? { dot: "idle", label: L("已完成", "Done") }
        : { dot: "idle", label: L("空闲", "Idle") };
  // An older hub cannot hold a queued message: the App sends it once the
  // round it waits for has ended (all of them, in order).
  const [flushStalled, setFlushStalled] = useState(false);
  const flushing = useRef(false);
  useEffect(() => {
    if (openTask || flushStalled || flushing.current || localQueue.length === 0) return;
    flushing.current = true;
    const items = localQueue;
    // The box may move to another conversation while this runs: its queue is
    // this one's, and its messages belong in this one's flow.
    const flushKey = chatQueueKey(target.hubId, target.agent);
    const here = () => queueKeyRef.current === flushKey;
    (async () => {
      let done = 0;
      try {
        for (; done < items.length; done++) {
          const it = items[done];
          const send = (thread_id?: string) => appApi.sendMessage(target.hubId, {
            to: target.agent, body: it.body, thread_id, attachments: it.attachments,
          });
          let m: Message;
          try {
            m = await send(it.threadId);
          } catch (e) {
            // The thread was closed or renamed under us: the message still goes.
            if (!it.threadId || (e as { code?: string }).code !== "not_found") throw e;
            m = await send(undefined);
          }
          if (here()) setMessages((prev) => mergeById(prev || [], [m]));
        }
        keepQueue(flushKey, []);
        if (here()) setLocalQueue([]);
      } catch (e) {
        keepQueue(flushKey, items.slice(done));
        if (here()) {
          setQueueError(e);
          setFlushStalled(true);
          setLocalQueue(items.slice(done));
        }
      } finally {
        flushing.current = false;
      }
    })();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [openTask?.id, localQueue, flushStalled, target.hubId, target.agent]);
  // The runner found the agent's session open elsewhere (a terminal, an
  // editor, the Codex app): it waits and retries rather than write into it.
  // Why a task has not started: said in the chat instead of a spinner.
  const updating = !!agent && runnerUpdating(agent);
  const waitingReason = updating ? L("对方正在更新，完成后会继续处理", "The node is updating; it continues when ready") : busy
    ? L("对方的会话正开在别处（终端、编辑器或桌面版），空出来后会处理", "The session is open elsewhere (a terminal, an editor or a desktop app); it starts when that is free")
    : offline
      ? agent && isInbox(agent)
        ? L("对方只在会话里接收消息，等它的会话再挂上 inbox wait 就会处理", "The node receives only in its session; it starts when its session runs inbox wait again")
        : L("对方离线，上线后会处理", "The node is offline; it starts when the node is back")
      : row && runnerAway(row.st, row.hub)
        ? L("它那台电脑上的 myco 没在运行（可能在重启），恢复后会接着做", "The node's runner is not running (maybe restarting); it starts when the runner is back")
        : undefined;
  // The same, in a few words: under your message that waits (the full
  // sentence when the pointer is on it).
  const waitingShort = updating ? L("正在更新，完成后继续", "Updating; continues when ready") : busy ? L("会话开在别处，空出来再看", "Its session is busy elsewhere")
    : offline ? L("对方离线，上线后再看", "Offline; it reads it when back")
    : waitingReason ? L("对方的 myco 没在运行，恢复后再看", "Its runner is not running")
    : "";

  // Busy elsewhere: a copy of the session (a new node on the same machine
  // and folder) can take the work now; the original stays as it is.
  const machine = row ? machineOfRow(row) : undefined;
  // An inbox node has no CLI session to copy and no runner to start it.
  const copyEntry = forkEntry(row);
  const [copying, setCopying] = useState(false);
  const [copyError, setCopyError] = useState<unknown>(null);
  const copyAndContinue = async () => {
    if (!agent || !machine || !row) return;
    setCopying(true);
    setCopyError(null);
    try {
      const copy = await forkAgent(row);
      // The waiting task moves to the copy.
      if (openTask) {
        await appApi.stop(target.hubId, openTask.id).catch(() => {});
        await appApi.sendMessage(target.hubId, { to: copy, body: openTask.body });
      }
      const me = row.hub.me?.member ? CONSOLE_PREFIX + row.hub.me.member.name : target.peer || "";
      onOpen?.(target.hubId, copy, target.peer || me);
    } catch (e) {
      setCopyError(e);
    } finally {
      setCopying(false);
    }
  };

  // A thread you take no part in (two nodes working together) is only
  // shown: writing into it would land in their conversation, not yours.
  const observed = exchange
    ? !isMe(target.agent, row?.hub) && !isMe(target.peer || "", row?.hub)
    : !!messages && messages.length > 0 && !messages.some((m) => isMe(m.from, row?.hub) || isMe(m.to, row?.hub));
  // A task it sent itself from one of its wakes: its run and answer go on
  // here as for work someone gave it (the hub sends both along).
  const ownWake = (m: Message) => !observed && m.type === "task" && !!m.automation && m.from === m.to && m.to === target.agent;
  // Your chat with it, opened: one of the recent ones (⌘K).
  useEffect(() => {
    if (exchange && !observed && target.agent && !target.agent.startsWith("@")) noteChat(target.hubId, target.agent);
  }, [target.hubId, target.agent, exchange, observed]);
  const parties = exchange
    ? [target.agent, target.peer!]
    : observed && messages
      ? [...new Set(messages.flatMap((m) => [m.from, m.to]))].filter((n) => n && !n.startsWith("@"))
      : [];

  // With an exec (shell) node on one side, the messages read as a terminal.
  const isExecNode = (n?: string) => !!n && rows.some((x) => x.hub.id === target.hubId && x.st.agent.name === n && x.st.agent.binding.harness === "exec");
  const execNode = [target.agent, target.peer, ...parties].find((n) => isExecNode(n));
  // Your own session with a shell node: you type at a prompt, as in a terminal.
  const shellMode = !observed && isExecNode(target.agent);
  const secretApprovals = useSecretApprovals(target.hubId, target.agent, !observed && !shellMode && !execNode);
  // The other side is one of your computers (a folder on one): its header
  // offers its settings.
  const computer = !observed && !!row && isWorkspace(row.st.agent);
  // Another session took it over (「换一个来接着做」): a line where it did,
  // and the header offers it to whoever may.
  const handoverOk = !observed && !!row && agentKind(row.st.agent) === "agent" && hubHasHandover(row.hub.hub_version);
  const handovers = useHandovers(target.hubId, target.agent, handoverOk);
  const hoEntry = handoverOk ? handoverEntry(row || undefined) : { show: false, why: undefined };
  // What the agent offers you to say next (on your newest task, once it is
  // not at work any more): the empty input shows it, Tab takes it.
  const suggestion = !shellMode && !openTask && lastTask?.suggest?.trim() && !lastTask.unreadable ? lastTask.suggest.trim() : "";

  // Enter adds to the running task; ⌘/Ctrl+Enter puts the next one behind
  // it. A hub from v0.19.2 holds both (a steer may carry files, a queued
  // message knows what it waits for); older hubs get the text as a steer,
  // and the queue is kept in the App until the round ends.
  const queueOnHub = hubAtLeast(row?.hub.hub_version, "0.19.2");
  // A task nobody works on right now (its node is offline, or it went
  // quiet: the chat says so under it, with ways to close it) takes nothing
  // you type and has nothing running to stop: the box is the ordinary one,
  // and what you type is a new message. A question to you still takes the
  // answer.
  const dormant = !!openTask && !openTask.asking && (offline || isStuck(openTask) || isLeftOpen(openTask));
  const steerTask = dormant ? null : openTask;
  const supplementing = !shellMode && !!steerTask;
  const mod = modKey();
  // Either way (typing at it, or reading what other nodes ran on it) the
  // pane is a terminal.
  const termMode = shellMode || !!execNode;
  // 聊天背景: this conversation's own, else the default (not a terminal).
  const chatBg = useChatBg(termMode ? "" : chatKey(target.hubId, target.agent));

  // 置顶 (pins.tsx): what this conversation keeps at hand, above it; the
  // same list for both parties (hubs from v0.20.3). Not in a terminal.
  const pinState = usePins(target.hubId, termMode ? "" : target.agent, target.peer);
  const pins = pinState.supported ? pinState.pins || [] : null;
  const [pinAdding, setPinAdding] = useState(false);
  const pinMenu = useContextMenu();
  const pinOf = (m: Message) => pins?.find((p) => p.kind === "message" && p.target === m.id);
  const pinMessage = async (m: Message, el: Element) => {
    if (!pins) return;
    const files = (m.attachments || []).filter((f) => !isPicture(f));
    const one = (body: () => Promise<unknown>) => void body().catch((e) => setSendError(e));
    const asMessage = () => one(() => pinThing(target.hubId, { with: target.agent, ...(target.peer ? { a: target.peer } : {}), kind: "message", target: m.id, title: titleOfMessage(m.body) || L("一条消息", "A message") }));
    const done = pinOf(m);
    if (done) {
      one(async () => { await appApi.removePin(target.hubId, done.id, target.agent, target.peer); pinsChanged(target.hubId); });
      return;
    }
    if (!files.length) { asMessage(); return; }
    // A message with files: the message, or one of its files.
    pinMenu.openUnder(el, [
      { label: L("置顶这条消息", "Pin this message"), onSelect: asMessage },
      "sep",
      ...files.map((f) => ({ label: L(E`置顶文件「${f.name}」`, E`Pin the file “${f.name}”`), onSelect: () => one(() => pinThing(target.hubId, { with: target.agent, ...(target.peer ? { a: target.peer } : {}), kind: "file", file: f, title: f.name })) })),
    ]);
  };
  // A page's card (in a message or a progress update): right-click pins
  // its link above the conversation, or takes it off.
  const pagePinOf = (id: string) => pins?.find((p) => {
    if (p.kind !== "link" || !p.target) return false;
    const t = pageTargetOf(p.target);
    return t?.kind === "page" && t.id === id;
  });
  const pagePins: PagePins | null = pins ? {
    pinned: (id) => !!pagePinOf(id),
    toggle: ({ id, url, name }) => {
      const done = pagePinOf(id);
      const work = done
        ? appApi.removePin(target.hubId, done.id, target.agent, target.peer).then(() => pinsChanged(target.hubId))
        : pinThing(target.hubId, { with: target.agent, ...(target.peer ? { a: target.peer } : {}), kind: "link", target: url, title: name });
      void work.catch((e) => setSendError(e));
    },
  } : null;
  // A pinned message: brought to the middle; in a long exchange, older
  // pages load until it turns up (a few at most).
  const [seek, setSeek] = useState<{ id: string; tries: number } | null>(null);

  // Commands sent here, for ↑ / ↓ (newest last); -1 = not browsing.
  const history = consoleTasks.map((m) => m.body).filter((b) => b && !b.includes("\n"));
  const histPos = useRef(-1);
  const histDraft = useRef("");
  // In a chat, ↑ / ↓ from an empty box: what you sent here (tasks and
  // what you added to them).
  const chatHistory = useInputHistory(
    sentTexts((messages || []).filter((m) => (m.type === "task" || m.type === "steer") && isMe(m.from, row?.hub) && !hiddenMessage(m) && !m.unreadable).map((m) => m.body)),
    draft, (v) => writeDraft(v));

  const nameOf = (from: string): string => {
    if (isConsole(from)) return personLabel(from, row?.hub);
    const r = rows.find((x) => x.hub.id === target.hubId && x.st.agent.name === from);
    return r ? nodeName(r.st.agent, r.hub) : from;
  };

  // The rail at the left: each turn, with how the answer starts. In your own
  // conversation a turn is something you said. Watching two nodes, it is a
  // task either of them gave the other, and the preview says who gave it.
  // A terminal has no rail: it is read from the bottom, like a terminal.
  const turns: Turn[] = [];
  for (const m of shown || []) {
    // A supplement belongs to the task it names, not a turn of its own.
    if (m.type === "progress" || m.type === "event" || m.type === "steer") continue;
    // With others' work merged in, a task one of them gave it starts a
    // turn too (a member's pane is mostly the coordinator's tasks).
    const fromOther = !observed && alsoSet.has(m.from) && m.type === "task" && m.to === target.agent;
    const starts = observed ? m.type === "task" : isMe(m.from, row?.hub) || fromOther || ownWake(m);
    if (starts) turns.push({ id: m.id, who: observed || fromOther ? nameOf(m.from) : undefined, question: summarize(m), answer: "" });
    else if (turns.length && !turns[turns.length - 1].answer) turns[turns.length - 1].answer = summarize(m);
  }
  const turnIds = new Set(turns.map((t) => t.id));
  const hasRail = !shellMode && !execNode && turns.length >= 2;

  // Someone else's task that its node is still on (two nodes working
  // together): the foot of the conversation shows it at work. Your own
  // tasks show their run as it goes (TraceView) instead.
  // (the handoff cards, with the rest of what goes between the messages)
  const baseInserts = handoffs.length
    ? [...(inserts || []), ...handoffs.map((h) => ({
      id: h.id,
      at: h.at,
      node: <HandoffCard h={h} row={rowOf(h.other)} name={nameOf(h.other)} now={now}
        onOpen={() => (onOpenExchange ? onOpenExchange(target.agent, h.other, h.id) : onOpen?.(target.hubId, target.agent, h.other))} />,
    }))]
    : inserts;
  const handoverLines = row ? handovers.filter((h) => h.state === "done").map((h) => ({
    id: "ho_" + h.id, at: h.done_at || h.at, node: <HandoverDivider h={h} hub={row.hub} />,
  })) : [];
  // What it watched for and how that ended (met, the time up, stopped):
  // one grey line where it ended.
  const watchLines = watches.ended.map((w) => ({
    id: "wat_" + w.id, at: w.ended_at!, node: <WatchEnded w={w} nameOf={(n) => (isMe(n, row?.hub) ? L("你", "You") : nameOf(n))} />,
  }));
  const goalLines = goals.ended.map((g) => ({
    id: "gol_" + g.id, at: g.ended_at!, node: <GoalEnded g={g} nameOf={(n) => (isMe(n, row?.hub) ? L("你", "You") : nameOf(n))} />,
  }));
  // A wake waiting for it to be free: at the foot of the chat while it
  // waits (the wake itself takes its place once it goes out).
  const wakeLines = deferredWakes.map((w) => {
    const most = Math.max(1, Math.round((Date.parse(w.until) - Date.parse(w.since)) / 60_000));
    return {
      id: "dwk_" + w.id, at: new Date(Math.max(now, Date.parse(w.since))).toISOString(), node: (
        <div className="watch-ended" data-testid="wake-deferred" title={L(E`最晚 ${clockTime(w.until)} 送达`, E`Delivered by ${clockTime(w.until)} at the latest`)}>
          <Clock />
          <span>{L(E`唤醒「${w.name}」已推迟：对方正忙，空闲后送达（最晚 ${most} 分钟）`, E`Wakeup “${w.name}” put off: it is busy; it goes out once it is free (within ${most} minutes)`)}</span>
          <span className="watch-ended-time">{clockTime(w.since)}</span>
        </div>
      ),
    };
  });
  // An automation of yours skipped because its last task is not finished:
  // one grey line where it was skipped, gone once a run is sent again.
  const skipLines = skippedAutos.map((k) => ({
    id: "ask_" + k.id, at: k.at, node: (
      <div className="watch-ended" data-testid="automation-skipped" title={k.reason}>
        <Clock />
        <span>{L(E`定时任务「${k.name}」${clockTime(k.at)} 已跳过：上一条还没做完`, E`Automation “${k.name}” skipped at ${clockTime(k.at)}: the last task it sent is not finished`)}</span>
      </div>
    ),
  }));
  const secretLines = secretApprovals.items.map((a) => ({ id: `secret_${a.id}`, at: a.created_at,
    node: <SecretApprovalCard key={`${target.hubId}/${a.id}`} hubId={target.hubId} approval={a} who={agentName} now={now}
      secret={secretApprovals.secrets.find((s) => s.approval_id === a.id)} onHandled={secretApprovals.handled} onCheck={async () => (await secretApprovals.retry())?.find((item) => item.id === a.id)} /> }));
  const allInserts = secretLines.length || handoverLines.length || watchLines.length || goalLines.length || wakeLines.length || skipLines.length ? [...(baseInserts || []), ...handoverLines, ...watchLines, ...goalLines, ...wakeLines, ...skipLines, ...secretLines] : baseInserts;

  // What each task got, by the task's id. Answers and progress updates
  // point at their task (reply_to). One without it (older runners) answers
  // the earliest task its sender has not answered in that thread; progress
  // without it belongs to the latest task its sender had there.
  const answerOf = new Map<string, Message>();
  const taskOfAnswer = new Map<string, string>();
  const progressOf = new Map<string, Message[]>();
  const taskOfProgress = new Map<string, string>();
  if (!termMode && shown) {
    const lastTaskTo = new Map<string, string>();
    const unanswered = new Map<string, string[]>();
    for (const m of shown) {
      const key = (to: string) => `${m.thread_id}\u0000${to}`;
      if (m.type === "task") {
        lastTaskTo.set(key(m.to), m.id);
        unanswered.set(key(m.to), [...(unanswered.get(key(m.to)) || []), m.id]);
      }
      if (m.type === "reply" || m.type === "event") {
        const waiting = unanswered.get(key(m.from)) || [];
        const task = m.reply_to || waiting[0];
        if (task && !answerOf.has(task)) {
          answerOf.set(task, m);
          taskOfAnswer.set(m.id, task);
          unanswered.set(key(m.from), waiting.filter((id) => id !== task));
        }
      }
      if (m.type === "progress") {
        const task = m.reply_to || lastTaskTo.get(`${m.thread_id}\u0000${m.from}`);
        if (task) {
          progressOf.set(task, [...(progressOf.get(task) || []), m]);
          taskOfProgress.set(m.id, task);
        }
      }
    }
  }

  // Someone else's tasks that are not answered yet (two nodes working
  // together): the foot of the conversation shows the node at work on the
  // first, and how many wait behind it. Your own tasks show their run as it
  // goes (TraceView) instead. A task left open for half a day, or one for a
  // node that is offline, is not being worked on.
  const working = (() => {
    if (termMode || !shown) return null;
    // (one that has gone quiet may be stuck: the lists say so; no mushroom)
    const open = shown.filter((m) => {
      if (m.type !== "task" || isMe(m.from, row?.hub) || !isOpen(m.status) || m.status === "held" || answerOf.has(m.id)) return false;
      // A task someone else gave the member shown here has its own line of
      // work under it (with the mushroom): not a second one at the bottom.
      if (!observed && alsoSet.has(m.from) && m.to === target.agent) return false;
      if (ownWake(m)) return false;
      const w = rowOf(m.to);
      return Date.now() - new Date(m.created_at).getTime() < OPEN_FOR_MS && w?.st.state !== "offline"
        && !possiblyStuck(m, { agent: w?.st.agent, receiving: w?.st.receiving, offline: false, seenAt: w?.hub.seen_at }, now);
    });
    if (!open.length) return null;
    // Only an acknowledged task is at work: queued, pulled-but-not-acked
    // (delivered) tasks wait for a turn.
    const task = open.find((m) => m.status === "acked") || open[0];
    const said = progressOf.get(task.id);
    return {
      task,
      queued: task.status !== "acked",
      behind: open.filter((m) => m !== task && m.to === task.to).length,
      // what it last said about this task, else what it says it is doing
      status: currentWorkStatus(task, said || [], rowOf(task.to)?.st.agent, now),
    };
  })();

  // An agent in one long session (it receives in its conversation) picks up
  // what you send next and goes on, while its steps and progress still go
  // to the task it took first, which stays open. In time, then: a run shows
  // what came before your next message (until), and the one for that next
  // message shows what the earlier ones still open got since (borrow).
  // (A runner's agent starts the next one only after the first is done.)
  const untilOf = new Map<string, string>();
  const borrowOf = new Map<string, { ids: string[]; since: string; label?: string }>();
  {
    // In time, always: what an earlier task still open gets after you sent
    // your next message goes under that message, not above it (whether or
    // not the agent has taken the next one up: until it has, it says it is
    // still on the one before).
    const mine = (shown || []).filter((m) => m.type === "task" && !m.e2e && isMe(m.from, row?.hub))
      .sort((a, b) => a.created_at.localeCompare(b.created_at));
    mine.forEach((t, i) => {
      const st = traceStatuses.get(t.id) || t.status;
      const taken = (st !== "queued" && st !== "delivered") || !!progressOf.get(t.id)?.length;
      const earlier = mine.slice(0, i).filter((p) => isOpen(p.status) && !answerOf.has(p.id));
      const ids = earlier.map((p) => p.id);
      if (!ids.length) return;
      const last = earlier[earlier.length - 1];
      borrowOf.set(t.id, { ids, since: t.created_at, label: taken ? undefined : titleOfMessage(last.body) || L("上一件", "the one before") });
      for (const id of ids) if (!untilOf.has(id)) untilOf.set(id, t.created_at);
      // (and this one's own window ends where a later one takes over)
      const next = mine[i + 1];
      if (next && !untilOf.has(t.id)) untilOf.set(t.id, next.created_at);
    });
  }
  // What each run shows of what was reported, by the same windows.
  // (strays: reports on a task no run here shows, that came while this one
  // was going on: see runOfStray)
  const straysOf = new Map<string, Message[]>();
  const withStrays = (id: string, said: Message[] | undefined): Message[] | undefined => {
    const strays = straysOf.get(id);
    return strays ? [...(said || []), ...strays].sort((a, b) => a.created_at.localeCompare(b.created_at)) : said;
  };
  const saidIn = (taskId: string): Message[] | undefined => {
    const until = cutOf(taskId);
    const borrow = borrowOf.get(taskId);
    const own = (progressOf.get(taskId) || []).filter((m) => !until || m.created_at < until);
    // (another task's, only until this one is answered: after that they
    // go on in the chat, in time, not above this one's answer)
    const ans = answerOf.get(taskId)?.created_at;
    const more = borrow ? borrow.ids.flatMap((id) => progressOf.get(id) || [])
      .filter((m) => m.created_at >= borrow.since && (!until || m.created_at < until) && (!ans || m.created_at < ans)) : [];
    const all = more.length ? [...own, ...more].sort((a, b) => a.created_at.localeCompare(b.created_at)) : own;
    return withStrays(taskId, all.length ? all : undefined);
  };

  // One loading in the chat, the newest: of the runs at work (acknowledged,
  // or reporting progress), only the newest one moves; an older one still
  // open says quietly that it is not finished. Someone else's task at the
  // foot counts too.
  const liveRun = (() => {
    if (termMode || !shown) return null;
    let newest: Message | null = null;
    for (const m of shown) {
      if (m.type !== "task" || m.e2e || !isOpen(m.status) || answerOf.has(m.id) || m.asking || !atWork(m)) continue;
      const status = traceStatuses.get(m.id) || m.status;
      if (status !== "acked" && status !== "held" && !progressOf.get(m.id)?.length) continue;
      const ours = isMe(m.from, row?.hub) && !isStuck(m);
      const theirs = !observed && alsoSet.has(m.from) && m.to === target.agent || ownWake(m);
      if (!ours && !theirs) continue;
      if (!newest || new Date(m.created_at).getTime() >= new Date(newest.created_at).getTime()) newest = m;
    }
    return newest;
  })();
  const footLive = !!working && !working.queued && !runnerQueueText(rowOf(working.task.to)?.st.agent,working.task.id)
    && (!liveRun || new Date(working.task.created_at).getTime() > new Date(liveRun.created_at).getTime());
  const liveId = footLive ? "" : liveRun?.id || "";
  // Screenshots from the progress of tasks still open here, newest first:
  // kept in reach over the foot of the chat (ProgressShots).
  const floatShots: ProgressShot[] = (() => {
    if (termMode || observed || !shown) return [];
    const seen = new Set<string>();
    const out: ProgressShot[] = [];
    for (const m of shown) {
      if (m.type !== "task" || !isOpen(traceStatuses.get(m.id) || m.status) || answerOf.has(m.id)) continue;
      for (const p of progressOf.get(m.id) || []) {
        if (p.unreadable) continue;
        for (const a of p.attachments || []) {
          if (!isPicture(a) || seen.has(a.file_id)) continue;
          seen.add(a.file_id);
          out.push({ a, msg: p.id, at: p.created_at });
        }
      }
    }
    return out.sort((x, y) => Date.parse(y.at) - Date.parse(x.at));
  })();
  // The one at work, wherever its loading is (another waits behind it).
  const atWorkId = liveId || (footLive && working ? working.task.id : "");
  // Its plan, pinned at the top (PlanBar): the newest any of its parts
  // drew. Kept a moment once it stops, to say all is done.
  const planOf = (taskId: string) => {
    let best: { items: PlanItem[]; at: string } | null = null;
    for (const p of runPlans.values()) if (p.taskId === taskId && (!best || p.at >= best.at)) best = p;
    return best;
  };
  // With nothing at work: the newest plan written in the chat (a
  // coordinator's board of what is left outlives the task that wrote it);
  // PlanBar lets one that is all done go.
  const newestPlanTask = (() => {
    let best: { taskId: string; at: string } | null = null;
    for (const p of runPlans.values()) if (!best || p.at > best.at) best = p;
    return best?.taskId || "";
  })();
  const planTask = atWorkId && planOf(atWorkId) ? atWorkId : newestPlanTask;
  const pinnedPlan = planTask ? planOf(planTask) : null;
  // A task of yours not opened yet, or set aside: a few words under it,
  // like a receipt, not a line of its own (it is a message, not a state).
  // Gone once it starts; nothing is said while it works or after it stops.
  const receiptOf = (m: Message): { text: string; title?: string } | null => {
    // One of its own wakes: whether it took it up. Closed as done with no
    // reply and no steps reads as if the wake went unanswered; the work it
    // set off may be in what it sent others (handoffs) or outside myco.
    if (ownWake(m)) {
      if (m.e2e || answerOf.has(m.id) || progressOf.get(m.id)?.length) return null;
      if (m.status === "done") return { text: L("处理完了，没有回复这次唤醒", "Done, no reply to this wakeup"),
        title: L("它把这次唤醒标成了完成，但没有回复它：做的事可能在它发给别人的消息（比如交接）里，也可能发去了 myco 以外的地方。",
          "It marked this wakeup done without replying to it: what it did may be in what it sent others (handoffs, say), or outside myco.") };
      const st = traceStatuses.get(m.id) || m.status;
      if (isOpen(m.status) && st !== "acked" && st !== "held") return { text: L("还没开始处理", "Not picked up yet"),
        title: L("这次唤醒已经送到它那里，它还没开始处理", "This wakeup reached it; it has not started on it yet") };
      return null;
    }
    // Closed as done without a word here (no answer, no progress, nothing
    // said after it): say so, else it reads as if nothing happened.
    if (m.type === "task" && !m.e2e && !observed && isMe(m.from, row?.hub) && m.status === "done" && !answerOf.has(m.id)
      && !progressOf.get(m.id)?.length && !(shown || []).some((x) => x.from === m.to && x.id !== m.id && x.created_at >= m.created_at)) {
      return { text: L("它处理完了，没在这里回复", "Done, no reply here"),
        title: L("它把这条标成了完成，但没有在这段对话里回话：可能回在了别处，也可能觉得不用回。想要结果的话再问它一句。",
          "It marked this done without replying in this conversation: it may have answered elsewhere, or thought no reply was needed. Ask it again if you want the result.") };
    }
    if (m.type !== "task" || m.e2e || !isMe(m.from, row?.hub) || !isOpen(m.status) || answerOf.has(m.id) || isStuck(m)) return null;
    const st = m.status === "held" ? m.status : traceStatuses.get(m.id) || m.status;
    if (st === "held") return { text: heldTaskLabel(m, nameOf(m.from)) };
    if (m.asking || isAway(m)) return null;
    if (runnerQueueText(rowOf(m.to)?.st.agent,m.id)) return null;
    if (st === "acked" || progressOf.get(m.id)?.length) return null;
    if (waitingShort) return { text: waitingShort, title: waitingReason };
    if (atWorkId && atWorkId !== m.id) return { text: L("排在后面", "Queued behind the current one"), title: L("它做完手上这件就看这条", "It reads this once it is done with the one at hand") };
    if (row && row.st.in_progress > 0) return { text: L("在忙别的，做完再看", "Busy with another task"), title: L("它正在做另一件事，做完就看这条", "It reads this once it is done with the task at hand") };
    // A session that reads its own inbox (inbox wait): say whether it is
    // waiting now (it gets this at once) or off doing something (it reads
    // it when it waits again), and how long.
    const wait = row && (row.st.receiving === "session" || (agent && isInbox(agent))) ? row.st.inbox_wait : undefined;
    const waitAt = row?.st.inbox_wait_at;
    const since = waitAt ? timeAgo(waitAt, now) : "";
    if (wait === "open") return {
      text: L("它在等消息，马上就看", "It is waiting for messages; it reads this now"),
      title: since ? L(E`它的会话从 ${since}起就在 inbox wait 里等消息，这条一到就会读到`, E`Its session has been in inbox wait since ${since}; it gets this as soon as it arrives`)
        : L("它的会话正在 inbox wait 里等消息，这条一到就会读到", "Its session is in inbox wait; it gets this as soon as it arrives"),
    };
    if (wait === "closed") return {
      text: since ? L(E`它在忙别的（${since}离开收件箱），回来再看`, E`Busy elsewhere (left its inbox ${since}); reads it when back`)
        : L("它在忙别的，回到收件箱再看", "Busy elsewhere; reads it when back at its inbox"),
      title: L("它的会话不在 inbox wait 里：可能在做别的事、在等你回话，或者会话已经结束。等它再运行 myco inbox wait 时会读到这条；一直没动静的话，到它的会话里让它继续听收件箱。",
        "Its session is not in inbox wait: it may be doing something else, waiting on you, or its session ended. It reads this when it runs myco inbox wait again; if nothing happens, ask it in its session to keep listening to its inbox."),
    };
    return { text: L("还没开始看", "Not opened yet") };
  };

  // The task the box is working on (its stop button) with nothing at work
  // drawn near the foot: not picked up yet, set to stuck, or waiting its
  // turn. What it waits on is said under that task, which may be far
  // above what you added since; so it is said at the foot too, with a way
  // back to it. Else only the stop button says anything is going on.
  const idleFoot = (() => {
    if (!openTask || openTask.asking || atWorkId || termMode || observed || !shown) return null;
    const i = shown.findIndex((m) => m.id === openTask.id);
    if (i >= 0 && !shown.slice(i + 1).some((m) => m.type !== "progress")) return null;
    const stuck = isStuck(openTask);
    // (stuck: its own line, with stop and resend, is under the task, and
    // the header's 可能卡住 takes you there; said again over the box it
    // was the same news twice)
    if (stuck && i >= 0) return null;
    // (away: said under the task, with the way to its session; the foot
    // says it again when the task is far above)
    if (isAway(openTask)) return { stuck: false, away: true, text: awayText,
      which: L(E`你 ${clockTime(openTask.created_at)} 发的那条：`, E`Your message from ${clockTime(openTask.created_at)}:`), shownHere: i >= 0 };
    // Which message it is about: the foot sits far below it, so a bare
    // "not opened yet" would not say whose.
    const receipt = !stuck && !runnerQueueText(rowOf(openTask.to)?.st.agent, openTask.id) ? receiptOf(openTask)?.text : undefined;
    const text = stuck ? L("它手上那件可能卡住了，没在动", "The task it is on may be stuck; nothing is moving")
      : runnerQueueText(rowOf(openTask.to)?.st.agent, openTask.id) || receipt
        || L("还在做之前那件，暂时没有新动静", "Still on the earlier task, nothing new to show yet");
    const which = receipt ? L(E`你 ${clockTime(openTask.created_at)} 发的那条：`, E`Your message from ${clockTime(openTask.created_at)}:`) : "";
    return { stuck, away: false, text, which, shownHere: i >= 0 };
  })();

  // Jump to a message (from a quote of it) and light it up for a moment.
  // (a progress or supplement drawn inside its task's run has no place of
  // its own: its task is where it is)
  const jumpTo = (id: string, smooth = true) => {
    const at = (x?: string) => x ? scrollRef.current?.querySelector<HTMLElement>(`[data-msg="${CSS.escape(x)}"]`) : null;
    const el = at(id) || at(runOfStray.get(id)) || at(taskOfProgress.get(id)) || at(byId.get(id)?.reply_to);
    if (!el) return false;
    atBottom.current = false;
    restoreBelow.current = 0;
    markJump();
    el.scrollIntoView({ block: "center", behavior: smooth ? "smooth" : "auto" });
    el.classList.remove("is-flash");
    void el.offsetWidth;
    el.classList.add("is-flash");
    window.setTimeout(() => el.classList.remove("is-flash"), 1600);
    return true;
  };

  // Opened at a message (a task in the project's group): once it is shown,
  // bring it to the middle; in a long exchange, load older pages until it
  // turns up (a few at most).
  useEffect(() => {
    if (!target.focus || focusDone.current || shown === null) return;
    const id = target.focus;
    const t = requestAnimationFrame(() => {
      if (focusDone.current) return;
      if (jumpTo(id, false)) {
        focusDone.current = true;
        // Found by search (⌘K): the words it was found by are marked here.
        const q = takePendingFind(id);
        if (q) { setFindFirst(q); setSearching(true); }
        return;
      }
      if (exchange && more && !loadingOlder && focusTries.current < SEEK_PAGES) {
        focusTries.current++;
        void loadOlder(SEEK_PAGE);
      } else if (!loadingOlder && (!more || focusTries.current >= SEEK_PAGES)) {
        // Not found: show the newest, as usual, and say so; found by
        // search, the search stays open on its words (it can look further).
        focusDone.current = true;
        atBottom.current = true;
        const el = scrollRef.current;
        if (el) el.scrollTop = el.scrollHeight;
        const q = takePendingFind(id);
        if (q) {
          setFindFirst(q);
          setSearching(true);
          setSendError(new Error(L("没找到这条消息：可能被删了，或者太早了", "Could not find that message: it may be deleted, or too far back")));
        }
      }
    });
    return () => cancelAnimationFrame(t);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [shown?.length, more, loadingOlder, target.focus]);
  useEffect(() => {
    if (!seek || shown === null) return;
    const t = requestAnimationFrame(() => {
      if (jumpTo(seek.id)) { setSeek(null); return; }
      if (exchange && more && !loadingOlder && seek.tries < SEEK_PAGES) {
        setSeek({ id: seek.id, tries: seek.tries + 1 });
        void loadOlder(SEEK_PAGE);
      } else if (!loadingOlder) {
        setSeek(null);
        setSendError(new Error(L("没找到这条消息：可能被删了，或者太早了", "Could not find that message: it may be deleted, or too far back")));
      }
    });
    return () => cancelAnimationFrame(t);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [seek, shown?.length, more, loadingOlder]);

  // The thread a message continues in the exchange view: the latest one you
  // take part in under your current name (older tasks were signed with the
  // device, and the hub only lets a thread's participants write into it).
  const continuedThread = (): string | undefined => {
    const me = row?.hub.me?.member ? CONSOLE_PREFIX + row.hub.me.member.name : null;
    for (let i = (shown?.length || 0) - 1; i >= 0; i--) {
      const m = shown![i];
      if (!me || m.from === me || m.to === me) return m.thread_id;
    }
    return undefined;
  };

  const projectStarted = useRef(false);
  // "clear" in a shell session is the terminal's own business, not a command
  // for the node (which has no screen to clear): everything so far goes off
  // the screen, and comes back with the line that then heads the terminal.
  // It is remembered on this computer, across restarts of the App, by the
  // time of the last message cleared (the hub's time, as every message
  // carries it, not this clock's).
  const clearKey = `myco-term-clear:${target.hubId}/${target.agent}`;
  const [clearedAfter, setClearedAfter] = useState<string | null>(() => {
    try { return localPreferences.getItem(clearKey); } catch { return null; }
  });
  const setCleared = (id: string | null) => {
    setClearedAfter(id);
    try { if (id) localPreferences.setItem(clearKey, id); else localPreferences.removeItem(clearKey); } catch { /* storage unavailable */ }
  };
  const clearScreen = () => {
    // The latest by time, which is not always the last in the list.
    const latest = (shown || []).reduce<Message | null>((x, m) => (!x || new Date(m.created_at) > new Date(x.created_at) ? m : x), null);
    if (latest) setCleared(latest.created_at);
    writeDraft("");
    histPos.current = -1;
  };
  const clearedTime = clearedAfter ? new Date(clearedAfter).getTime() : NaN;
  const onScreen = shown && !Number.isNaN(clearedTime) ? shown.filter((m) => new Date(m.created_at).getTime() > clearedTime) : shown;
  const cleared = !!shown && !!onScreen && onScreen.length < shown.length;

  const send = async (mode: "now" | "next" = "now") => {
    const typed = draft.trim();
    if (shellMode && (typed === "clear" || typed === "cls")) { clearScreen(); return; }
    // Pressed while the one before is still on its way (a slow workspace):
    // not dropped; it goes once that one is through, if the box still says
    // the same (sendLater).
    if (sending && (typed || att.any) && !att.busy && !busy) { setSendLater({ mode, text: typed }); return; }
    if ((!typed && !att.any) || att.busy || sending || busy) return;
    const body = att.body(typed);
    const attachments = att.ids.length ? att.ids : undefined;
    // While this round runs: Enter adds to it, ⌘/Ctrl+Enter puts the next
    // one behind it. With nothing running, both send a message.
    const supplement = mode === "now" && supplementing && !!openTask;
    const queuedNext = mode === "next" && supplementing && !!openTask;
    setSending(true);
    setSendError(null);
    setQueueError(null);
    const startedAt = Date.now();
    // Shown in the chat at once and out of the box (not a spinner in the
    // box); put back in the box if it does not go. A queued one (kept here
    // for an older hub) shows in the queue instead.
    const files = att.take();
    const localQueued = queuedNext && !queueOnHub;
    // (by the chat it was sent in, whatever this view shows by the time it ends)
    const sendKey = draftKey;
    const pendingRequest = { body: typed, files, queued: queuedNext, at: startedAt };
    if (!localQueued && !shellMode) setPendingSend(sendKey, pendingRequest);
    writeDraft("");
    histPos.current = -1;
    atBottom.current = true;
    let putBackDone = false;
    const putBack = () => {
      putBackDone = true;
      // (anything typed meanwhile stays, after it)
      const now = inputRef.current?.value || "";
      writeDraft(now.trim() ? `${typed}\n${now}` : typed);
      att.restore(files);
    };
    try {
      if (!target.peer && !target.threadId) {
        // The first message of a new conversation: then the whole one.
        const first = await appApi.sendMessage(target.hubId, { to: target.agent, body, attachments, ...(target.project ? { project: target.project } : {}) });
        chatHistory.reset();
        if (onOpen) onOpen(target.hubId, target.agent, first.from);
        else setMessages([first]);
        return;
      }
      // Opened from a project: the first message starts a thread in it.
      const inProject = !!target.project && !projectStarted.current;
      const threadId = inProject ? undefined : exchange ? continuedThread() : target.threadId;
      const sendNew = (thread_id?: string, after?: string) => appApi.sendMessage(target.hubId, {
        to: target.agent, body, thread_id, attachments,
        ...(inProject && !thread_id ? { project: target.project } : {}),
        ...(after ? { after } : {}),
      });
      const sendThread = (thread_id?: string) => sendNew(thread_id).catch((e) => {
        // The hub does not count you in that thread (sent under an older
        // name): start a new one; the exchange view shows every thread.
        if (exchange && thread_id && (e as { code?: string }).code === "not_found") return sendNew(undefined);
        throw e;
      });
      if (inProject) projectStarted.current = true;
      let m: Message;
      if (supplement) {
        // An older hub has nowhere to put files with a correction: they go
        // as a new message, as before.
        // The round may have ended just now: then this is a new message.
        m = attachments && !queueOnHub
          ? await sendThread(threadId)
          : await appApi.steer(target.hubId, openTask!.id, body, attachments).catch((e) => {
            if ((e as { code?: string }).code === "invalid_state") return sendThread(threadId);
            throw e;
          });
      } else if (queuedNext) {
        if (queueOnHub) {
          // Behind the last one already waiting: they go one after another.
          m = await sendNew(threadId, hubQueue[hubQueue.length - 1]?.id || openTask!.id);
          queuedLanded.current = m;
        } else {
          // This hub cannot hold it: keep it here and send it when the
          // round ends (queued.ts).
          writeQueue([...localQueue, { id: queuedId(), body, attachments, threadId, at: Date.now() }]);
          setFlushStalled(false);
          chatHistory.reset();
          inputRef.current?.focus();
          return;
        }
      } else {
        m = await sendThread(threadId);
      }
      // The hub signs your messages with your name there: when this view
      // assumed another, follow the one it used.
      if (exchange && m.from && target.peer && m.from !== target.peer && m.type !== "steer" && onOpen) {
        onOpen(target.hubId, target.agent, m.from);
        return;
      }
      setMessages((prev) => mergeById(prev || [], [m]));
      landPendingSend(sendKey, m);
      chatHistory.reset();
      atBottom.current = true;
      inputRef.current?.focus();
    } catch (e) {
      // Slow or dropped: it may have got there all the same. Look before
      // saying it did not (and before anyone sends it twice).
      if (isTransient(e)) {
        const got = await landed(body, startedAt).catch(() => null);
        if (got) {
          setMessages((prev) => mergeById(prev || [], [got]));
          landPendingSend(sendKey, got);
          chatHistory.reset();
          return;
        }
      }
      putBack();
      setSendError(e);
    } finally {
      // Sent: the pictures' previews are not needed any more.
      if (!putBackDone) files.forEach((f) => f.preview?.startsWith("blob:") && URL.revokeObjectURL(f.preview));
      clearPendingSend(sendKey, pendingRequest);
      setSending(false);
    }
  };
  // A send pressed while another was on its way: made once that one is
  // through, if what is in the box is still what was pressed on.
  const [sendLater, setSendLater] = useState<{ mode: "now" | "next"; text: string } | null>(null);
  useEffect(() => {
    if (sending || !sendLater) return;
    setSendLater(null);
    if (draft.trim() === sendLater.text) void send(sendLater.mode);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [sending, sendLater]);
  // A queue row's buttons stay usable while a message is on its way: a
  // click waits for it, then acts. Taking one out re-chains those behind it
  // from what is on the hub, and one still on its way has no id to take out
  // yet (once it is there, it does).
  const queueWaiters = useRef<(() => void)[]>([]);
  const queueSettled = () => (sending || sendLater)
    ? new Promise<void>((resolve) => { queueWaiters.current.push(resolve); })
    : Promise.resolve();
  useEffect(() => {
    if (sending || sendLater) return;
    const waiters = queueWaiters.current;
    queueWaiters.current = [];
    waiters.forEach((resolve) => resolve());
  }, [sending, sendLater]);
  /** A message of yours with this text, sent since then, if the hub has it. */
  const landed = async (body: string, since: number): Promise<Message | null> => {
    await new Promise((r) => setTimeout(r, 1500));
    const list = target.peer ? (await appApi.exchanges(target.hubId, target.agent, target.peer)).messages
      : target.threadId ? (await appApi.thread(target.hubId, target.threadId)).messages : [];
    return list.find((m) => m.body === body && isMe(m.from, row?.hub) && new Date(m.created_at).getTime() >= since - 10_000) || null;
  };

  const { ignoreKeyDown, ...imeHandlers } = useImeGuard();
  const onKeyDown = (e: React.KeyboardEvent<HTMLTextAreaElement>) => {
    if (ignoreKeyDown(e)) return;
    // "/" commands (slashMenu): their menu has the keys while it is open.
    if (slash.onKeyDown(e)) return;
    // Tab takes what the agent offered you to say next.
    if (e.key === "Tab" && !e.shiftKey && !e.nativeEvent.isComposing && suggestion && !draft) {
      e.preventDefault();
      writeDraft(suggestion);
      chatHistory.reset();
      return;
    }
    if (!shellMode && chatHistory.onKeyDown(e)) return;
    if (shellMode && (e.key === "ArrowUp" || e.key === "ArrowDown") && !e.nativeEvent.isComposing && !draft.includes("\n") && history.length > 0) {
      e.preventDefault();
      let pos = histPos.current;
      if (e.key === "ArrowUp") {
        if (pos === -1) { histDraft.current = draft; pos = history.length - 1; } else if (pos > 0) pos -= 1;
      } else {
        if (pos === -1) return;
        pos = pos + 1 < history.length ? pos + 1 : -1;
      }
      histPos.current = pos;
      writeDraft(pos === -1 ? histDraft.current : history[pos]);
      return;
    }
    // Ctrl+L clears the screen, as in a terminal.
    if (shellMode && e.ctrlKey && e.key === "l") {
      e.preventDefault();
      clearScreen();
      return;
    }
    // Ctrl+C with nothing typed stops the running command, as in a terminal.
    if (shellMode && e.ctrlKey && e.key === "c" && !draft && openTask) {
      e.preventDefault();
      void stop(openTask);
      return;
    }
    if (e.key !== "Enter" || e.shiftKey || e.nativeEvent.isComposing) return;
    e.preventDefault();
    // Enter adds to the running task; ⌘/Ctrl+Enter puts the next one behind
    // it. In a terminal both just send the command, as before.
    if (!shellMode && steerTask && (e.metaKey || e.ctrlKey)) void send("next");
    else void send("now");
  };

  // Stop a running task you sent: the hub closes it, its runner ends the run.
  const [stopError, setStopError] = useState<unknown>(null);
  const stop = async (task: Message) => {
    setStopError(null);
    try {
      const m = await appApi.stop(target.hubId, task.id);
      setMessages((prev) => prev && prev.map((x) => (x.id === m.id ? m : x)));
    } catch (e) {
      setStopError(e);
    }
  };
  // Its open tasks that are not in this conversation (other agents gave
  // them, or other chats): listed from the ⋯ menu. Said above the box only
  // when one needs a look (gone quiet, or waiting on an answer), until that
  // is put away: work that is simply going on is not news.
  // Not: one shown here as a handoff card (a member's task to it, which
  // says how it goes), unless it shows no life; nor one that just came (its
  // card follows with the conversation's next read).
  const staleTasks = new Set(row?.st.stale_tasks || []);
  const elsewhere = (row?.st.current || []).filter((m) => m.to === target.agent && m.type === "task"
    && (m.status === "acked" || m.status === "held") && !(messages || []).some((x) => x.id === m.id)
    && !((alsoSet.has(m.from) && !staleTasks.has(m.id)) || (now - new Date(m.created_at).getTime() < 90_000 && !staleTasks.has(m.id))));
  const elsewhereNote = useElsewhereNote(target.hubId);
  const isQuiet = (m: Message) => staleTasks.has(m.id) && isStuck(m);
  const waitsOnOther = (m: Message) => m.status === "held" && !!m.asking && !isMe(m.from, row?.hub);
  const elsewhereNews = elsewhereNote.fresh(elsewhere.filter((m) => isQuiet(m) || waitsOnOther(m)));
  const elsewhereStale = elsewhereNews.filter(isQuiet).length;
  const askingOthers = elsewhereNews.filter(waitsOnOther);
  const whoIs = (n: string) => {
    const x = (row?.hub.overview?.agents || []).find((y) => y.agent.name === n);
    return x ? nodeName(x.agent, row?.hub) : personLabel(n, row?.hub);
  };
  // A task left open: close it as done (nothing more to come), or ask its
  // agent where it stands (a note in the task it reads with it).
  const [nudged, setNudged] = useState<Set<string>>(new Set());
  // Closing it for its recipient is for whoever manages that agent.
  const canClose = !!row && canManage(row.hub, row.st.agent.owner_id);
  const markDone = async (task: Message) => {
    setStopError(null);
    setResending(task.id);
    try {
      const m = await appApi.dismissMessage(target.hubId, task.id);
      setMessages((prev) => prev && prev.map((x) => (x.id === m.id ? m : x)));
      onRefresh?.();
    } catch (e) {
      setStopError(e);
    } finally {
      setResending(null);
    }
  };
  const nudge = async (task: Message) => {
    setStopError(null);
    setResending(task.id);
    try {
      await appApi.steer(target.hubId, task.id, L(
        "这条任务现在怎么样了？做完了就回复结果；还没做完就接着做，并发一下进度。",
        "Where does this task stand? If it is done, reply with the result; if not, carry on and send your progress."));
      setNudged((s) => new Set(s).add(task.id));
    } catch (e) {
      setStopError(e);
    } finally {
      setResending(null);
    }
  };

  // Its open work from elsewhere, handled here (查看并处理): a small dialog
  // listing it, each with the ways to settle it, instead of a trip to its
  // profile. What is settled leaves the list at once.
  const [elsewhereOpen, setElsewhereOpen] = useState(false);
  const [settled, setSettled] = useState<Set<string>>(new Set());
  const settle = async (task: Message, how: "done" | "stop") => {
    setStopError(null);
    setResending(task.id);
    try {
      if (how === "done") await appApi.dismissMessage(target.hubId, task.id);
      else await appApi.stop(target.hubId, task.id);
      setSettled((s) => new Set(s).add(task.id));
      onRefresh?.();
    } catch (e) {
      setStopError(e);
    } finally {
      setResending(null);
    }
  };
  // All of them at once (a long list): one after another, stopping at the
  // first that fails (the ones done stay done). Asked once on the button.
  const [allBusy, setAllBusy] = useState(false);
  const [allConfirm, setAllConfirm] = useState(false);
  useEffect(() => {
    if (!allConfirm) return;
    const t = window.setTimeout(() => setAllConfirm(false), 4000);
    return () => window.clearTimeout(t);
  }, [allConfirm]);
  const settleAll = async (tasks: Message[]) => {
    setStopError(null);
    setAllBusy(true);
    try {
      for (const t of tasks) {
        await appApi.dismissMessage(target.hubId, t.id);
        setSettled((s) => new Set(s).add(t.id));
      }
      onRefresh?.();
    } catch (e) {
      setStopError(e);
    } finally {
      setAllBusy(false);
      setAllConfirm(false);
    }
  };
  // Its profile, over this page (the head's face or name): nothing moves.
  const openProfileHere = () => window.dispatchEvent(new CustomEvent("myco-open-profile", { detail: { hubId: target.hubId, name: target.agent, stay: true } }));

  // Commands other nodes sent to the computer in view. The terminal shows
  // only your own conversation with it, so these have no row there: the
  // overview knows what it is on, and which of it may have gone quiet.
  const shellRow = termMode
    ? rows.find((x) => x.hub.id === target.hubId && x.st.agent.name === (shellMode ? target.agent : execNode))
    : undefined;
  const [stoppedShell, setStoppedShell] = useState<ReadonlySet<string>>(() => new Set());
  const [moreStuck, setMoreStuck] = useState(false);
  const [stuckError, setStuckError] = useState<unknown>(null);
  const [stoppingStuck, setStoppingStuck] = useState(false);
  const shellStuck = (shellRow?.st.current || []).filter((m) =>
    m.type === "task" && m.to === shellRow?.st.agent.name && !isMe(m.from, shellRow?.hub) && !stoppedShell.has(m.id)
    && possiblyStuck(m, { agent: shellRow?.st.agent, receiving: shellRow?.st.receiving, offline: shellRow?.st.state === "offline", seenAt: shellRow?.hub.seen_at }, now));
  const canStopShell = canManage(shellRow?.hub, shellRow?.st.agent.owner_id);
  const shellFrom = [...new Set(shellStuck.map((m) => nameOf(m.from)))];
  const stoppedShellNow = (ids: string[]) => setStoppedShell((prev) => new Set([...prev, ...ids]));
  const stopOnShell = async (m: Message) => {
    setStuckError(null);
    try {
      const stopped = await appApi.stop(target.hubId, m.id);
      stoppedShellNow([m.id]);
      setMessages((prev) => prev && prev.map((x) => (x.id === stopped.id ? stopped : x)));
      onRefresh?.();
    } catch (e) {
      setStuckError(e);
    }
  };
  const stopAllOnShell = async () => {
    if (stoppingStuck) return;
    setStuckError(null);
    setStoppingStuck(true);
    try {
      const all = shellStuck;
      const results = await Promise.allSettled(all.map((m) => appApi.stop(target.hubId, m.id)));
      stoppedShellNow(all.filter((_, i) => results[i].status === "fulfilled").map((m) => m.id));
      // Some may be already closed or out of this app's reach: say why.
      const failed = results.find((r): r is PromiseRejectedResult => r.status === "rejected");
      if (failed) setStuckError(failed.reason);
      onRefresh?.();
    } finally {
      setStoppingStuck(false);
    }
  };

  // A task that may have lost its result: stop it, then send the same message
  // to the same node again in the same conversation, as a fresh task.
  const [resending, setResending] = useState<string | null>(null);
  const resend = async (task: Message) => {
    if (resending) return;
    setStopError(null);
    setResending(task.id);
    try {
      const stopped = await appApi.stop(target.hubId, task.id);
      const fresh = await appApi.sendMessage(target.hubId, { to: task.to, body: task.body, thread_id: task.thread_id });
      setMessages((prev) => {
        const next = prev ? prev.map((x) => (x.id === stopped.id ? stopped : x)) : [stopped];
        return mergeById(next, [fresh]);
      });
      atBottom.current = true;
    } catch (e) {
      setStopError(e);
    } finally {
      setResending(null);
    }
  };

  // A task that failed: the same message to the same node again, in the same
  // conversation, as a fresh task (the failed one stays, marked).
  const sendAgain = async (task: Message) => {
    if (resending) return;
    setStopError(null);
    setResending(task.id);
    try {
      const fresh = await appApi.sendMessage(target.hubId, { to: task.to, body: task.body, thread_id: task.thread_id });
      setMessages((prev) => mergeById(prev || [], [fresh]));
      atBottom.current = true;
    } catch (e) {
      setStopError(e);
    } finally {
      setResending(null);
    }
  };

  // Your messages waiting behind this round, in order: on the hub (v0.19.2)
  // or here. Both are one list above the box, with edit and withdraw.
  type QueueItem = { key: string; body: string; server?: Message; local?: Queued; sending?: boolean };
  const queueRows: QueueItem[] = [
    ...localQueue.map((q) => ({ key: q.id, body: q.body, local: q })),
    ...hubQueue.map((m) => ({ key: m.id, body: m.body, server: m })),
    // (on its way to the hub's queue: in it at once; a click on its buttons
    // waits until it is there, then acts)
    ...(pending?.queued ? [{ key: "pending", body: pending.body || pending.files.map((f) => f.name).join("、"), sending: true }] : []),
  ];
  const queueRowsRef = useRef(queueRows);
  queueRowsRef.current = queueRows;
  // One row acted on at a time: two take-outs re-chain the same messages.
  const queueActing = useRef(false);
  // The row a click meant, once anything on its way is through: a row that
  // was still on its way is the hub's copy now (same words), with an id.
  const queueRowNow = (item: QueueItem): QueueItem | undefined => {
    if (item.sending && queuedLanded.current) {
      const landed = queueRowsRef.current.find((r) => r.key === queuedLanded.current!.id);
      if (landed) return landed;
    }
    return queueRowsRef.current.find((r) => r.key === item.key)
      ?? [...queueRowsRef.current].reverse().find((r) => !!r.server && r.body === item.body);
  };
  const dropLocal = (id: string) => {
    writeQueue(localQueue.filter((x) => x.id !== id));
    setFlushStalled(false);
  };
  const queueVersion = row?.hub.hub_version;
  const queueSupportKey = `${target.hubId}:${queueVersion || ""}`;
  const queueNeedsUpgrade = queuedEditNeedsUpgrade(queueVersion, queueUnsupported === queueSupportKey);
  const queueUpgradeHint = queueVersion
    ? L(E`工作区版本较旧（${ver(queueVersion)}），升级到 v0.24.31 或更新版本后才能编辑或撤回排队消息。`, E`This workspace uses ${ver(queueVersion)}. Upgrade to v0.24.31 or later to edit or withdraw queued messages.`)
    : L("工作区版本较旧，升级到 v0.24.31 或更新版本后才能编辑或撤回排队消息。", "Upgrade this workspace to v0.24.31 or later to edit or withdraw queued messages.");
  // Taking one out of the queue on the hub: the ones waiting behind it go
  // back behind what it waited on, in order (they are stopped last first,
  // so none is let go on the way, then sent again).
  const unqueue = async (gone: Message) => {
    if (queueNeedsUpgrade) throw new ApiError(queueUpgradeHint, 409, "hub_too_old");
    const chain: Message[] = [];
    for (let cur = gone.id; ;) {
      const next = hubQueueRef.current.find((x) => x.after === cur);
      if (!next || chain.includes(next)) break;
      chain.push(next);
      cur = next.id;
    }
    for (const x of [...chain].reverse()) await appApi.withdrawQueued(target.hubId, x.id);
    await appApi.withdrawQueued(target.hubId, gone.id);
    setWithdrawn((prev) => new Set([...prev, gone.id, ...chain.map((x) => x.id)]));
    let after = gone.after;
    const resent: Message[] = [];
    for (const x of chain) {
      const re = await appApi.sendMessage(target.hubId, {
        to: x.to, body: x.body, thread_id: x.thread_id, ...(after ? { after } : {}),
        ...(x.attachments?.length ? { attachments: x.attachments.map((a) => a.file_id) } : {}),
      });
      resent.push(re);
      after = re.id;
    }
    if (resent.length) setMessages((prev) => mergeById(prev || [], resent));
  };
  const queueActionError = (error: unknown) => {
    if (queuedEditRouteUnavailable(error)) {
      setQueueUnsupported(queueSupportKey);
      return null; // Keep the queued message and show the upgrade note in place.
    }
    const code = (error as { code?: string })?.code;
    if (code === "invalid_state") return new Error(L("这条消息已被取走或结束，不能再编辑或撤回。", "This message has been picked up or ended and can no longer be edited or withdrawn."));
    if (code === "permission_denied") return new Error(L("只能编辑或撤回你自己发出的排队消息。", "You can only edit or withdraw queued messages you sent yourself."));
    return error;
  };
  const withdrawQueueItem = async (item: QueueItem) => {
    setQueueError(null);
    if (item.local) { dropLocal(item.local.id); return; }
    if (queueActing.current) return;
    queueActing.current = true;
    setQueueBusy(item.key);
    try {
      let row = item;
      if (sending || sendLater) {
        await queueSettled();
        row = queueRowNow(item) || item;
        if (row !== item) setQueueBusy(row.key);
      }
      if (row.server) await unqueue(row.server);
    } catch (e) {
      setQueueError(queueActionError(e));
    } finally {
      queueActing.current = false;
      setQueueBusy(null);
    }
  };
  // Taking a queued message back to edit: its words and its files go back
  // into the box (files sent alone had words made for them: not those).
  const filesOnly = (body: string, n: number) => n > 0
    && /^(发来一个文件：|发来 \d+ 个文件：|Sent a file: |Sent \d+ files: )/.test(body);
  const editQueueItem = async (item: QueueItem) => {
    if (item.local) {
      dropLocal(item.local.id);
      const ids = item.local.attachments || [];
      writeDraft(filesOnly(item.body, ids.length) ? "" : item.body);
      att.restore(ids.map((id, i) => ({ id, name: L(E`附件 ${i + 1}`, E`File ${i + 1}`) })));
      inputRef.current?.focus();
      return;
    }
    if (queueActing.current) return;
    queueActing.current = true;
    setQueueError(null);
    setQueueBusy(item.key);
    try {
      let row = item;
      if (sending || sendLater) {
        await queueSettled();
        row = queueRowNow(item) || item;
        if (row !== item) setQueueBusy(row.key);
      }
      if (!row.server) return;
      await unqueue(row.server);
      const files = row.server.attachments || [];
      writeDraft(filesOnly(row.body, files.length) ? "" : row.body);
      att.restore(files.map((a) => ({
        id: a.file_id, name: a.name, size: a.size,
        preview: /^image\//.test(a.content_type || "") ? appApi.attachmentUrl(target.hubId, a.file_id) : undefined,
      })));
      inputRef.current?.focus();
    } catch (e) {
      setQueueError(queueActionError(e));
    } finally {
      queueActing.current = false;
      setQueueBusy(null);
    }
  };

  // What you send shows at the end at once: the view goes there.
  useEffect(() => {
    if (!pending) return;
    const el = scrollRef.current;
    if (el) el.scrollTop = el.scrollHeight;
  }, [pending]);
  // The view stays at the bottom while something there grows (a live trace).
  const followBottom = () => {
    const el = scrollRef.current;
    if (el && atBottom.current) el.scrollTop = el.scrollHeight;
  };

  // What the timeline lists. Watching two nodes, progress is folded under
  // the answer it led to, or shown by the node at work; only the last
  // progress of a task that ended without an answer here stands in for
  // all of it.
  // A task with its run shown under it (yours, or one another member gave
  // the agent you are looking at, or its own wakeup): progress belongs to that run.
  const inRun = (task?: Message) => !!task && task.type === "task" && !task.e2e
    && (isMe(task.from, row?.hub) || (alsoSet.has(task.from) && task.to === target.agent) || ownWake(task));
  const byId = new Map((shown || []).map((m) => [m.id, m]));
  // A supplement is drawn inside the task it names, not as a turn of its
  // own (only one loading/status for the task remains).
  const steersOf = new Map<string, Message[]>();
  // What answered a question an agent asked: shown on its card.
  const answerTo = new Map<string, Message>();
  // Only while nothing came between the task and it: in time order, a
  // supplement sent after other messages (an answer to another task, work
  // handed out) is drawn where it was sent, quoting its task.
  const at = (m: { created_at: string }) => new Date(m.created_at).getTime();
  // (work the agent handed out while at it is part of its run, not
  // something that came between: what you added still goes into the run,
  // above what it did after, instead of to the foot under it)
  const handedOut = new Set(handoffs.filter((h) => h.dir === "out").map((h) => h.id));
  const between = (task: Message, s: Message) => (shown || []).some((m) =>
    at(m) > at(task) && at(m) < at(s) && m.id !== task.id && m.type !== "progress"
      && !(m.type === "steer" && (m.reply_to === task.id || m.answers)))
    || (allInserts || []).some((x) => !handedOut.has(x.id) && new Date(x.at).getTime() > at(task) && new Date(x.at).getTime() < at(s));
  // A task whose run is shown: what you added goes into the run at the time
  // you sent it, so what the agent did after it is under it (as in Claude
  // Code and Codex), and the loading stays last.
  const runSteers = new Map<string, Message[]>();
  for (const m of shown || []) {
    if (m.type === "steer" && m.answers && byId.get(m.answers)) { answerTo.set(m.answers, m); continue; }
    if (m.type !== "steer" || !m.reply_to || !byId.get(m.reply_to)) continue;
    const task = byId.get(m.reply_to)!;
    // (sent after something else came, its own task's answer too: where it
    // was sent, in time, not back up inside that task's run)
    if (between(task, m)) continue;
    if (inRun(task)) { runSteers.set(task.id, [...(runSteers.get(task.id) || []), m]); continue; }
    steersOf.set(m.reply_to, [...(steersOf.get(m.reply_to) || []), m]);
  }
  for (const q of shown || []) {
    if (!q.ask || q.unreadable || answerTo.has(q.id)) continue;
    // (the same words asked twice: an answer is for the one in its thread)
    const late = (shown || []).find((m) => isMe(m.from, row?.hub) && isLateAnswer(q, m)
      && (m.thread_id === q.thread_id || !(shown || []).some((o) => o.ask && o.thread_id === m.thread_id && isLateAnswer(o, m))));
    if (late) answerTo.set(q.id, late);
  }
  // What you added after something else came in between is drawn where it
  // was sent; the task goes on, so in time its process stops there and
  // what it does after goes on under that addition (with its loading),
  // not above it. Each addition's window runs to the next one, or to your
  // next task (untilOf).
  // The run that shows a task's steps at a time: its own, until your next
  // task; after that, the latest of your tasks that borrows them (a long
  // session goes on filing them under the older task). An addition to an
  // older task sent after a newer one cuts that newer run, or what the
  // older task does after it would go on growing above it.
  const hostOf = (taskId: string, at: string): string | undefined => {
    const u = untilOf.get(taskId);
    if (!u || at < u) return taskId;
    let host: string | undefined;
    for (const [id, b] of borrowOf) {
      if (b.ids.includes(taskId) && b.since <= at && (!host || b.since > borrowOf.get(host)!.since)) host = id;
    }
    return host;
  };
  const laterSteers = new Map<string, Message[]>();
  for (const m of shown || []) {
    if (m.type !== "steer" || m.answers || !m.reply_to || !isMe(m.from, row?.hub)) continue;
    const task = byId.get(m.reply_to);
    if (!task || !inRun(task) || runSteers.get(task.id)?.includes(m) || steersOf.get(task.id)?.includes(m)) continue;
    const host = hostOf(task.id, m.created_at);
    if (!host || !inRun(byId.get(host))) continue;
    laterSteers.set(host, [...(laterSteers.get(host) || []), m].sort((a, b) => a.created_at.localeCompare(b.created_at)));
  }
  // A note of yours (one a workflow sends in your name, say) that comes
  // while a task of yours is still at work cuts its run the same way: what
  // it does after goes on under the note, not above it. (Not a decision
  // you made: that is one quiet line.)
  const partTask = new Map<string, string>();
  for (const m of shown || []) {
    if (m.type !== "note" || !isMe(m.from, row?.hub) || decisionOf(m.body)) continue;
    let task: Message | undefined;
    for (const x of shown || []) {
      if (x.type !== "task" || !inRun(x) || x.created_at >= m.created_at) continue;
      const ans = answerOf.get(x.id);
      if (ans ? ans.created_at <= m.created_at : !isOpen(x.status)) continue;
      if (!task || x.created_at > task.created_at) task = x;
    }
    if (!task) continue;
    const host = hostOf(task.id, m.created_at);
    if (!host || !inRun(byId.get(host))) continue;
    partTask.set(m.id, task.id);
    laterSteers.set(host, [...(laterSteers.get(host) || []), m].sort((a, b) => a.created_at.localeCompare(b.created_at)));
  }
  // Each addition's part: the task it adds to, from when it was sent; and
  // the run it cut (host), when that is another task, whose own steps go on
  // there too.
  const steerWindow = new Map<string, { task: Message; host?: Message; from: string; until?: string; last: boolean }>();
  for (const [hid, list] of laterSteers) {
    const hostTask = byId.get(hid)!;
    list.forEach((s, i) => {
      const task = byId.get(partTask.get(s.id) || s.reply_to!)!;
      steerWindow.set(s.id, { task, host: hostTask.id !== task.id ? hostTask : undefined, from: s.created_at, until: list[i + 1]?.created_at ?? untilOf.get(hid), last: i === list.length - 1 });
    });
  }
  // Where a run's own part ends: the first addition drawn later, else your
  // next task.
  const cutOf = (taskId: string) => laterSteers.get(taskId)?.[0]?.created_at ?? untilOf.get(taskId);
  // Its loading (and what it reports about activity) belongs to the last
  // part still open: under the last addition when that part has no end.
  const goesOnBelow = (taskId: string) => { const l = laterSteers.get(taskId); return !!l?.length && !steerWindow.get(l[l.length - 1].id)?.until; };
  // A task that waits only because its computer runs as many agents as it
  // may: its owner can raise the limit right there.
  const queueActionFor = (m: Message): React.ReactNode => {
    const r = rowOf(m.to);
    const slots = r ? waitsOnLimit(r.st.agent, m.id) : undefined;
    const machine = r && slots ? machineOfRow(r) : undefined;
    return r && slots && machine && ownsMachine(r.hub, machine) ? <RaiseLimit hub={r.hub} machine={machine} slots={slots} /> : undefined;
  };
  // Questions are answered by whoever sent the task they are on. One asked
  // on a wakeup of the agent's own is addressed to the agent itself: it is
  // you who sees it, so you answer, with a new message (answerLate).
  const mayAnswerTask = (t: Message) => isMe(t.from, row?.hub) || ownWake(t);
  // Your earlier tasks a run goes on with (borrow), still open: a question
  // one of them asks there is answered for it.
  const othersIn = (taskId: string): Message[] | undefined => {
    const list = (borrowOf.get(taskId)?.ids || []).map((id) => byId.get(id)).filter((t): t is Message => !!t && isOpen(t.status) && !answerOf.has(t.id));
    return list.length ? list : undefined;
  };
  // Whether a run draws this report (or question): its task's own, up to
  // where that is cut; an addition's part, for its task, or for the run it
  // cut while that is open (until the part's task is answered); a later
  // task's run that goes on with it, until that one is answered. What no
  // run draws (an earlier task still at work after the later one was
  // answered) goes in the chat, in time.
  const drawnInRun = (p: Message): boolean => {
    const tid = taskOfProgress.get(p.id) || "";
    const t = byId.get(tid);
    if (!t || !inRun(t)) return false;
    if (!isMe(t.from, row?.hub)) return true; // someone else's: its run shows all of it
    const at = p.created_at;
    const cut = cutOf(tid);
    if (!cut || at < cut) return true;
    for (const w of steerWindow.values()) {
      if (at < w.from || (w.until && at >= w.until)) continue;
      if (w.task.id === tid) return true;
      const ans = answerOf.get(w.task.id)?.created_at;
      if (w.host?.id === tid && isOpen(w.host.status) && !answerOf.has(tid) && (!ans || at < ans)) return true;
    }
    for (const [bid, b] of borrowOf) {
      if (!b.ids.includes(tid) || at < b.since) continue;
      const u = cutOf(bid);
      const ans = answerOf.get(bid)?.created_at;
      if ((!u || at < u) && (!ans || at < ans)) return true;
    }
    return false;
  };
  // A report no run draws (its task is not loaded, or has ended) would go in
  // the chat under the run its agent was at when it came, and so under what
  // that run did later, and its loading. It goes into that run instead, in
  // time. Only one that would stand right under it: not with another message
  // in between. (A question stays a card in the chat.)
  const runOfStray = new Map<string, string>();
  if (!termMode && !observed) {
    let last: Message | undefined;
    for (const m of shown || []) {
      if (m.type === "progress") {
        if (m.ask || !last || drawnInRun(m)) continue;
        const w = steerWindow.get(last.id);
        const t = w ? w.task : last;
        if (!w && !inRun(t) || t.to !== m.from) continue;
        const end = [answerOf.get(t.id)?.created_at ?? (isOpen(t.status) ? undefined : t.updated_at), w ? w.until : isMe(t.from, row?.hub) ? cutOf(t.id) : undefined];
        if (end.some((x) => x && m.created_at >= x)) continue;
        runOfStray.set(m.id, last.id);
        straysOf.set(last.id, [...(straysOf.get(last.id) || []), m]);
        continue;
      }
      if (m.type === "steer" && (m.answers && answerTo.get(m.answers) === m
        || m.reply_to && (steersOf.get(m.reply_to)?.includes(m) || runSteers.get(m.reply_to)?.includes(m)))) continue;
      last = m;
    }
  }
  // An answer goes to the task the question was asked on.
  const answerAsk = async (text: string, task: Message, questionId: string, idempotencyKey: string) => {
    const m = await appApi.answerQuestion(target.hubId, task.id, questionId, text, idempotencyKey);
    setMessages((prev) => mergeById(prev || [], [m]));
    atBottom.current = true;
  };
  // Nothing waits on the question any more (the task ended, or it asked
  // something else since): the choice goes as a new message in its thread.
  // (A thread the hub does not let you write in, a wakeup's say: a new one.)
  const answerLate = async (ask: Message, choice: string, idempotency_key: string) => {
    const sendOn = (thread_id?: string) => appApi.sendMessage(target.hubId, { to: ask.from, body: lateAnswer(ask, choice), thread_id, idempotency_key,
      ...(!thread_id && target.project ? { project: target.project } : {}) });
    const m = await sendOn(ask.thread_id).catch((e) => {
      if (["not_found", "permission_denied"].includes((e as { code?: string }).code || "")) return sendOn();
      throw e;
    });
    setMessages((prev) => mergeById(prev || [], [m]));
    atBottom.current = true;
  };
  // A question whose task is not among the messages loaded (a long task's
  // many reports push it off the page): to you all the same. The task may
  // still wait on it; when the hub says it does not, the choice goes late.
  const answerUnloaded = async (ask: Message, text: string, key: string) => {
    try {
      const m = await appApi.answerQuestion(target.hubId, ask.reply_to!, ask.id, text, key);
      setMessages((prev) => mergeById(prev || [], [m]));
      atBottom.current = true;
    } catch (e) {
      if (!["conflict", "invalid_state", "not_found"].includes((e as { code?: string }).code || "")) throw e;
      await answerLate(ask, text, key);
    }
  };
  const mayStillWait = (ask: Message) => !!ask.reply_to && !answerOf.has(ask.reply_to)
    && !(progressOf.get(ask.reply_to) || []).some((p) => p.ask && p.created_at > ask.created_at);
  // A message queued behind a task joins the conversation when that task
  // ends (its answer), not when it was written: it goes after that answer.
  const sinceAt = (m: Message): number => {
    const t = new Date(m.created_at).getTime();
    const prev = m.after ? byId.get(m.after) : undefined;
    if (!prev) return t;
    const end = answerOf.get(prev.id);
    return Math.max(t, end ? new Date(end.created_at).getTime() + 1 : !isOpen(prev.status) ? new Date(prev.updated_at).getTime() : t);
  };
  if (arrived.current.key !== cacheKey(target)) arrived.current = { key: cacheKey(target), at: Date.now(), first: null };
  const now0 = Date.now();
  for (const m of messages || []) if (!firstSeen.has(m.id)) firstSeen.set(m.id, now0);
  // What the first load brought (however long it took): already there, so
  // it never grows in again.
  if (messages && !arrived.current.first) arrived.current.first = new Set(messages.map((m) => m.id));
  // A message's own files, for pictures its text places (attachment:…).
  const filesOf = (m: Message): InlineFiles | undefined => (m.attachments && m.attachments.length > 0 ? { hubId: target.hubId, items: m.attachments } : undefined);
  const growsIn = (m: Message) => m.type === "reply" && !isMe(m.from, row?.hub) && !m.unreadable && !revealed.has(m.id)
    && !(m.reply_to && drafted.has(m.reply_to))
    && !arrived.current.first?.has(m.id)
    // (written before you opened the conversation: you are not watching it come)
    && new Date(m.created_at).getTime() > arrived.current.at - 30_000
    && (firstSeen.get(m.id) ?? 0) - arrived.current.at > 2000;
  const visible = (shown || []).filter((m) => {
    if (m.type === "steer" && m.answers && answerTo.get(m.answers) === m) return false;
    if (m.type === "steer" && m.reply_to && (steersOf.get(m.reply_to)?.includes(m) || runSteers.get(m.reply_to)?.includes(m))) return false;
    if (m.type !== "progress") return true;
    if (!observed) return !drawnInRun(m) && !runOfStray.has(m.id);
    const task = taskOfProgress.get(m.id) || "";
    if (answerOf.has(task) || task === working?.task.id) return false;
    const all = progressOf.get(task);
    return !all || all[all.length - 1] === m;
  });
  if (visible.some((m) => m.after)) {
    const at = new Map(visible.map((m) => [m.id, sinceAt(m)]));
    // What answers a released message comes after it too (stable sort).
    visible.sort((a, b) => Math.max(at.get(a.id)!, a.reply_to && at.has(a.reply_to) ? at.get(a.reply_to)! : 0)
      - Math.max(at.get(b.id)!, b.reply_to && at.has(b.reply_to) ? at.get(b.reply_to)! : 0));
  }
  // Messages under the run at work (tasks it handed out, your supplements):
  // its loading goes to the foot of the chat, under them, not above.
  const liveIndex = liveId && shown ? shown.findIndex((m) => m.id === liveId) : -1;
  // (a question on another task stands there as a card of its own)
  const ownPlace = new Set(observed ? [] : visible.filter((m) => m.type === "progress").map((m) => m.id));
  const liveFoot = liveIndex >= 0 && (shown!.slice(liveIndex + 1).some((m) =>
    m.type === "progress" ? ownPlace.has(m.id) : !(m.reply_to === liveId && (m.type === "reply" || m.type === "event" || m.type === "steer")))
    || (allInserts || []).some((x) => x.at > shown![liveIndex].created_at));
  // Inserts by time: each goes before the first message newer than it.
  const placed = new Map<string, React.ReactNode[]>();
  const trailing: React.ReactNode[] = [];
  {
    // All of them, from the start (an empty chat shows them too, so none
    // appear all at once when you write); only while older messages are
    // still to load, the ones from before what is loaded wait for them.
    // (From the oldest message loaded, cards' own ones included: a member's
    // exchanges with others are cards, not messages, and must not wait for
    // older messages of yours that may never come.)
    const firstLoaded = (loaded || []).reduce((min, m) => Math.min(min, new Date(m.created_at).getTime()), Infinity);
    const start = exchange && more && Number.isFinite(firstLoaded) ? firstLoaded : -Infinity;
    const ins = [...(allInserts || [])]
      .filter((x) => new Date(x.at).getTime() >= start)
      .sort((a, b) => a.at.localeCompare(b.at));
    let k = 0;
    for (const m of visible) {
      while (k < ins.length && new Date(ins[k].at).getTime() <= new Date(m.created_at).getTime()) {
        placed.set(m.id, [...(placed.get(m.id) || []), <Fragment key={"x" + ins[k].id}>{ins[k].node}</Fragment>]);
        k++;
      }
    }
    for (; k < ins.length; k++) trailing.push(<Fragment key={"x" + ins[k].id}>{ins[k].node}</Fragment>);
  }
  // The message just before each one (what an answer may be answering).
  const prevShown = new Map<string, string>();
  visible.forEach((m, i) => { if (i > 0) prevShown.set(m.id, visible[i - 1].id); });

  // showName: the first of a run of messages from one sender (watching two
  // nodes, names are shown once per run, as a chat groups them).
  // The newest message shown: one above it still growing in finishes at
  // once (it would read out of order).
  const newestId = visible[visible.length - 1]?.id;
  // The line about a task of yours that went quiet (stuck, left open, or its
  // session is elsewhere) comes after all it set off: the cards of what it
  // handed out, what you added, grey lines. Between them it read as if the
  // later ones came after it. So: before your next task, or, with none, at
  // the foot, where the loading of a run at work goes too.
  const lineBefore = new Map<string, Message[]>();
  const lineMoved = new Set<string>();
  let lineFoot: Message | undefined;
  if (!termMode && !observed) visible.forEach((m, i) => {
    if (m.type !== "task" || m.e2e || !isMe(m.from, row?.hub) || !(isLeftOpen(m) || isAway(m) || isStuck(m))) return;
    const next = visible.slice(i + 1).find((x) => x.type === "task" && isMe(x.from, row?.hub));
    if (next) lineBefore.set(next.id, [...(lineBefore.get(next.id) || []), m]);
    // (idleFoot: the foot already says where that one stands)
    else if (idleFoot) return;
    else lineFoot = m;
    lineMoved.add(m.id);
  });
  const openLine = (m: Message) => (
    <>
      {isLeftOpen(m) && (<div className="conv-stuck is-left-open" data-stuck={m.id} data-testid="task-left-open">
        <span className="dot idle" aria-hidden />
        <span className="conv-stuck-text">{leftOpenLine(m)}</span>
        <span className="conv-stuck-actions">
          {canClose && (
            <button type="button" className="conv-stuck-act" disabled={resending === m.id} onClick={() => void markDone(m)}
              title={L("已经做完了：关掉这条任务，不再算在干活", "It is done: close this task so it no longer counts as work")}>
              {L("标记完成", "Mark done")}
            </button>
          )}
          <button type="button" className="conv-stuck-act" disabled={resending === m.id || nudged.has(m.id)} onClick={() => void nudge(m)}
            title={L("问它这条做完了没有：做完了它会回复结果", "Ask whether it is done: it replies with the result if so")}>
            {nudged.has(m.id) ? L("已经问了", "Asked") : L("问一下", "Ask")}
          </button>
        </span>
      </div>)}
      {isAway(m) && (<div className="conv-stuck is-left-open" data-stuck={m.id} data-testid="task-away" title={awayTitle()}>
        <span className="dot idle" aria-hidden />
        <span className="conv-stuck-text">{awayLead}{awayLink
          ? <button type="button" className="conv-stuck-jump" onClick={() => openOutside(awayLink)}>{awayGo}<ArrowUpRight aria-hidden /></button>
          : sessionAsk ? L("去会话回答", "answer in its session") : L("去会话看看", "look in its session")}</span>
      </div>)}
      {isStuck(m) && (<div className="conv-stuck" data-stuck={m.id}>
        <span className="dot pending" aria-hidden />
        <span className="conv-stuck-text">{stuckLine(m)}</span>
        {/* One quiet link for the usual next step (ask where it
            stands); closing, stopping and resending behind ⋯: a row
            of pills read like an ad pinned over the chat. */}
        <span className="conv-stuck-actions">
          <button type="button" className="conv-stuck-act" disabled={resending === m.id || nudged.has(m.id)} onClick={() => void nudge(m)}
            title={L("问它这条任务怎么样了", "Ask it where this task stands")}>
            {resending === m.id ? L("正在重发…", "Resending…") : nudged.has(m.id) ? L("已经催了", "Asked") : L("再催一下", "Nudge")}
          </button>
          <button type="button" className="conv-stuck-more" disabled={resending === m.id} aria-haspopup="menu"
            aria-label={L("这条任务的其他操作", "More for this task")} title={L("标记完成、停止或重发", "Mark done, stop or resend")}
            onClick={(e) => stuckMenu.openUnder(e.currentTarget, [
              ...(canClose ? [{ label: L("标记完成", "Mark done"), icon: Check, onSelect: () => void markDone(m) }] : []),
              { label: L("重发", "Resend"), icon: ArrowUpRight, onSelect: () => void resend(m) },
              { label: L("停止", "Stop"), icon: Square, onSelect: () => void stop(m), danger: true },
            ])}>
            <MoreHorizontal />
          </button>
        </span>
      </div>)}
    </>
  );

  const renderMessage = (m: Message, showName = true) => {
      if (m.type === "progress" && m.ask && !observed) {
        // A question no run shows (its run was answered before it came):
        // here, in time, answerable for the task it is on.
        const t = byId.get(taskOfProgress.get(m.id) || "");
        return (
          <div className="conv-ask" key={m.id} data-msg={m.id}>
            <AskCard hubId={target.hubId} ask={m} answer={answerTo.get(m.id)}
              open={t ? isOpen(t.status) && t.asking === m.id && !answerOf.has(t.id) : mayStillWait(m)}
              canAnswer={t ? mayAnswerTask(t) : isMe(m.to, row?.hub)}
              onAnswer={!t ? (text, key) => answerUnloaded(m, text, key) : ownWake(t) ? undefined : (text, key) => answerAsk(text, t, m.id, key)}
              onLate={(text, key) => answerLate(m, text, key)} />
          </div>
        );
      }
      if (m.type === "progress") {
        // (drawn as a run draws what it reported: rendered, not its
        // Markdown source; the same progress moves between here and its
        // run as the run is read, and must not change its look when it does)
        const files = filesFor(target.hubId, m.attachments);
        const rest = filesBelow(m.body, files);
        const line = (
          <ol className="trace-reports conv-progress" key={m.id} data-msg={m.id} aria-label={L("进展", "Progress")}>
            <li className="trace-report">
              <span className="trace-report-dot" aria-hidden />
              <div className="trace-report-text">
                <TranslatableBody id={m.id} body={m.body} files={files} />
                {rest.length > 0 && <div className="trace-report-files"><MessageAttachments hubId={target.hubId} items={rest} /></div>}
                <PageCards body={m.body} />
              </div>
              <time className="trace-report-time" dateTime={m.created_at}>{clockTime(m.created_at)}</time>
            </li>
          </ol>
        );
        if (!observed) return line;
        // Watching two nodes, progress is folded under the answer, or shown
        // by the node at work; what is left (a task that ended without an
        // answer here) is one folded line on its sender's side.
        const items = progressOf.get(taskOfProgress.get(m.id) || "") || [m];
        return (
          <div key={m.id} className={cn("conv-msg is-progress", m.from === target.agent ? "is-me" : "is-agent")}>
            {showName && <div className="conv-msg-name">{nameOf(m.from)}</div>}
            <ProgressFold items={items} hubId={target.hubId} />
          </div>
        );
      }
      // What you decided on an agent's request: the hub tells the agent in
      // a note from you, with the ids it needs; here it is one quiet line.
      const decided = m.type === "note" ? decisionOf(m.body) : null;
      if (decided) {
        const who = isMe(m.from, row?.hub) ? L("你", "You") : decided.who;
        return (
          <div className={cn("conv-decision", !decided.ok && "is-denied", decided.failed && "is-failed")} key={m.id} data-msg={m.id} title={clockTime(m.created_at)}>
            {decided.ok && !decided.failed ? <Check /> : <X />}
            <span>
              {decided.ok
                ? L(E`${who}同意了：${decided.what}`, E`${who} approved: ${decided.what}`)
                : L(E`${who}没有同意：${decided.what}`, E`${who} declined: ${decided.what}`)}
              {decided.failed && <span className="conv-decision-fail">{L("，但没做成", ", but it did not go through")}</span>}
            </span>
          </div>
        );
      }
      if (m.type === "event") {
        // (the hub's own line, "task failed: why": said in words, quietly)
        const failed = /^task failed:\s*/i.exec(m.body);
        // A workflow's step that was not done says so in its own card: the
        // hub's line about it would say the same thing twice.
        const about = failed && m.reply_to ? byId.get(m.reply_to) : undefined;
        if (about?.workflow && about.type === "task" && !about.unreadable && parseWorkflowStep(about.body)) return null;
        return (
          <div className="conv-event" key={m.id} data-msg={m.id}>
            <AlertTriangle />
            <span>{failed ? L(E`这条任务没完成：${m.body.slice(failed[0].length)}`, E`This task was not done: ${m.body.slice(failed[0].length)}`) : m.body}</span>
            <span className="conv-event-time">{clockTime(m.created_at)}</span>
          </div>
        );
      }
      // In an observed thread, the node you opened is on the right. With
      // others merged in, whoever gives it work (you or another member) is
      // on the right, named; its answers to them say whom they answer.
      const fromOther = !observed && alsoSet.has(m.from);
      const toOther = !observed && m.from === target.agent && alsoSet.has(m.to);
      const mine = observed ? m.from === target.agent : isMe(m.from, row?.hub) || fromOther;
      // An answer that does not come right after what it answers (several
      // answered at once, others in between) quotes it, as chat apps do, so
      // it is never an answer to nothing. Watching two nodes, its progress
      // folds under it (in your own chats it is in the run).
      const answers = taskOfAnswer.get(m.id);
      // (what you sent yourself, a supplement too, is never given a quote
      // you did not write: it read as if you had replied to that message)
      const quoted = answers;
      const asked = quoted ? shown?.find((x) => x.id === quoted) : undefined;
      const askedWake = asked?.automation && asked.type === "task" && !asked.unreadable ? parseWakeTask(asked.body) : null;
      const askedAuto = asked?.automation && !askedWake && asked.type === "task" && asked.from !== asked.to ? automations.find((a) => a.id === asked.automation) : undefined;
      // (an answer naming a message not loaded here quotes "an earlier one")
      const quote = !!quoted && prevShown.get(m.id) !== quoted && (!!asked || !!m.reply_to);
      const steps = observed && answers ? progressOf.get(answers) : undefined;
      const usage = answers ? usageOf[answers] : undefined;
      const voiced = m.unreadable ? null : viaVoice(m.body);
      const failedNote = m.status === "failed" && m.error === STOPPED ? L("已停止", "Stopped")
        : m.status === "failed" && m.error ? failureWords(m.error).short : "";
      // A task of yours that failed (not one you stopped): what happened, in
      // words, and sending it again is one click.
      const retry = m.type === "task" && m.status === "failed" && !!m.error && m.error !== STOPPED && isMe(m.from, row?.hub) && !observed;
      const receipt = receiptOf(m);
      // A workflow's run ended (the note it sends whoever started it): a card.
      const wfNote = m.workflow && m.type === "note" && !m.unreadable ? parseWorkflowNote(m.body) : null;
      // A step it gave an agent: what to do, the rest folded.
      const wfStep = m.workflow && m.type === "task" && !m.unreadable ? parseWorkflowStep(m.body) : null;
      // A goal's round (the hub's task in your name) and how it ended (its
      // note to you): cards in the App's language.
      const goalTurn = !m.workflow && m.type === "task" && !m.unreadable ? parseGoalTurn(m.body) : null;
      const goalNote = !m.workflow && m.type === "note" && !m.unreadable ? parseGoalNote(m.body) : null;
      // A wake's delivery: its note, and the hub's footer for the agent
      // (name, why, next, pause) as one chip instead of four lines of text.
      const wakeTask = m.automation && m.type === "task" && !m.unreadable ? parseWakeTask(m.body) : null;
      const text = wakeTask ? wakeTask.note : m.body;
      // A task an automation sent in your name (the hub ran it, maybe one a
      // coordinator set up): which automation, not a message you wrote.
      const autoTask = !wakeTask && m.automation && m.type === "task" && m.from !== m.to && !m.unreadable ? m.automation : "";
      // Sent by a workflow or a goal in your name: the workspace's, shown as such.
      // (a wake's delivery is the workspace's too, whoever it is from)
      const bySystem = !!(wfNote || wfStep || goalTurn || autoTask) && isMe(m.from, row?.hub) || !!wakeTask;
      return (
        <Fragment key={m.id}>
        <div className={cn("conv-msg", mine || wakeTask ? "is-me" : "is-agent", bySystem && "is-system", (fromOther || toOther || (alsoSet.size > 0 && showName && isMe(m.from, row?.hub))) && "is-other")} data-msg={m.id} data-turn={turnIds.has(m.id) ? m.id : undefined}>
          {/* (what a workflow sent in your name is the workspace's, not yours:
              no "你" over it; its card says which workflow) */}
          {bySystem ? null
            : fromOther ? <div className="conv-msg-name">{nameOf(m.from)}</div>
            : alsoSet.size > 0 && isMe(m.from, row?.hub) ? (showName ? <div className="conv-msg-name">{L("你", "You")}</div> : null)
            : toOther ? <div className="conv-msg-name">{L(E`回复 ${nameOf(m.to)}`, E`To ${nameOf(m.to)}`)}</div>
            : showName && <div className="conv-msg-name">{nameOf(m.from)}</div>}
          {steps && steps.length > 0 && <ProgressFold items={steps} hubId={target.hubId} />}
          <div className="conv-bubble">
            {quote && (asked ? (
              <button type="button" className="conv-quote" onClick={() => jumpTo(asked.id)} title={L("跳到这条消息", "Go to this message")}>
                {/* (a wake's task: which wakeup, and its note, not the
                    hub's footer for the agent) */}
                <span className="conv-quote-name">{askedWake ? [L("定时唤醒", "Wakeup"), askedWake.name].filter(Boolean).join(" · ") : askedAuto ? [L("自动化", "Automation"), askedAuto.name].filter(Boolean).join(" · ") : nameOf(asked.from)}</span>
                <span className="conv-quote-text">{asked.unreadable ? L("已加密的消息", "An encrypted message") : (askedWake ? askedWake.note : asked.body).replace(/\s+/g, " ").trim()}</span>
              </button>
            ) : (
              <span className="conv-quote is-gone">{L("回复更早的一条消息", "Replying to an earlier message")}</span>
            ))}
            {m.type === "note" && !wfNote && !goalNote && <span className="conv-tag neutral">{L("备注", "Note")}</span>}
            {mine && voiced && <VoiceMark heard={voiced.heard} />}
            {goalTurn ? <GoalTurnCard turn={goalTurn} />
              : goalNote ? <GoalNoteCard note={goalNote} />
              : wfNote ? <WorkflowNoteCard hubId={target.hubId} note={wfNote} />
              : wfStep && m.workflow ? <WorkflowStepCard hubId={target.hubId} runId={m.workflow} step={wfStep}
                failed={m.status === "failed" && m.error && m.error !== STOPPED ? m.error : ""} />
              : m.unreadable
              ? <span className="conv-unreadable"><Lock />{L("已加密，只有双方的主人能看", "Encrypted: only the owners of both sides can read it")}</span>
              : mine && voiced ? <MessageContent body={voiced.text} />
              : wakeTask ? <WakeTaskCard task={wakeTask} onOpen={() => setWakeOpen(true)}><TranslatableBody id={m.id} body={text} files={filesOf(m)} /></WakeTaskCard>
              : autoTask && bySystem ? <AutomationTaskCard hubId={target.hubId} id={autoTask} automation={automations.find((a) => a.id === autoTask)}><MessageContent body={text} foldId={m.id} files={filesOf(m)} /></AutomationTaskCard>
              : growsIn(m) ? <Reveal body={text} foldId={m.id} files={filesOf(m)} finish={m.id !== newestId} onDone={() => { revealed.add(m.id); setRevealedTick((n) => n + 1); }} />
              // What an agent wrote can be read in the App's language.
              : !mine && m.type !== "event" ? <TranslatableBody id={m.id} body={text} files={filesOf(m)} />
              : <MessageContent body={text} foldId={m.id} files={filesOf(m)} />}
            {/* (after its text has grown in: pictures first, then the
                words filling in above them, reads oddly) */}
            {/* (less those its text already shows: attachment:…) */}
            {!growsIn(m) && (() => {
              const f = filesOf(m);
              if (!f) return null;
              const inText = m.unreadable ? new Set<string>() : inlineAttachmentIds(text, f);
              const rest = f.items.filter((a) => !inText.has(a.file_id));
              return rest.length > 0 ? <MessageAttachments hubId={target.hubId} items={rest} /> : null;
            })()}
            {!growsIn(m) && !m.unreadable && !wfNote && !wfStep && <PageCards body={text} />}
            {(steersOf.get(m.id) || []).map((s) => (
              <div className="conv-supplement" key={s.id} data-supplement={s.id}>
                <div className="conv-supplement-head">
                  <span className="conv-supplement-time">{clockTime(s.created_at)}</span>
                </div>
                {s.unreadable
                  ? <span className="conv-unreadable"><Lock />{L("已加密，只有双方的主人能看", "Encrypted: only the owners of both sides can read it")}</span>
                  : (() => {
                    const v = viaVoice(s.body);
                    return v ? <><VoiceMark heard={v.heard} /><MessageContent body={v.text} /></> : <MessageContent body={s.body} files={filesFor(target.hubId, s.attachments)} />;
                  })()}
                {(() => {
                  const rest = s.unreadable ? s.attachments || [] : filesBelow(s.body, filesFor(target.hubId, s.attachments));
                  return rest.length > 0 ? <MessageAttachments hubId={target.hubId} items={rest} /> : null;
                })()}
              </div>
            ))}
          </div>
          {/* The time and copy stay out of the way until the pointer is on the
              message; a failure or an encryption mark is always shown. */}
          <div className={cn("conv-msg-meta", (!bySystem && (failedNote || receipt || m.automation || m.workflow) || (wakeTask && receipt)) && "is-shown", !bySystem && m.status === "failed" && m.error !== STOPPED && "is-failed", !bySystem && (m.e2e || (row?.hub.e2e && !m.from.startsWith("@"))) && "is-shown")}>
            {m.e2e && <Lock className="conv-lock" aria-label={L("端到端加密", "End-to-end encrypted")} />}
            {!m.e2e && row?.hub.e2e && !m.from.startsWith("@") && <span className="conv-plain">{L("未加密", "Unencrypted")}</span>}
            {usage && <span className="conv-usage">{usage}</span>}
            {wakeTask || (autoTask && bySystem) ? null : m.automation && m.from === m.to ? <span className="conv-auto" data-testid="self-wake"><Clock size={11} />{L("自我唤醒", "Self wakeup")}</span> : m.automation && <span className="conv-auto" data-testid="via-automation" title={L("由自动化替你发出", "Sent for you by an automation")}>{L("自动", "Auto")}</span>}
            {m.workflow && !bySystem && <span className="conv-auto" data-testid="via-workflow" title={L("工作流里的一步，由工作区替你发出", "A step of a workflow, sent for you by the workspace")}>{L("工作流", "Workflow")}</span>}
            {receipt && <span className="conv-receipt" title={receipt.title}>{receipt.text}</span>}
            {/* (a workflow's card says a failure itself, in its own words) */}
            {(!bySystem && failedNote) || clockTime(m.created_at)}
            {!m.unreadable && !mine && m.type !== "event" && <TranslateToggle id={m.id} body={text} />}
            {!m.unreadable && <CopyMessage text={text} />}
            {pins && !m.unreadable && (() => {
              const on = !!pinOf(m);
              return (
                <button type="button" className={cn("conv-msg-copy conv-msg-pin", on && "is-on")} onClick={(e) => void pinMessage(m, e.currentTarget)}
                  title={on ? L("取消置顶", "Unpin") : L("置顶：放到对话上方，点一下就到", "Pin: above the conversation, one click away")}
                  aria-label={on ? L("取消置顶", "Unpin") : L("置顶", "Pin")} aria-pressed={on}>
                  {on ? <PinOff /> : <PinIcon />}
                </button>
              );
            })()}
            <button type="button" className="conv-msg-copy conv-msg-del" onClick={() => removeMessage(m)}
              title={L("删除（只从你这边去掉）", "Delete (from your view only)")} aria-label={L("删除", "Delete")}><Trash2 /></button>
          </div>
        </div>
        {/* (a workflow's step is retried by the workflow, not sent again by hand) */}
        {retry && !bySystem && (
          <div className="conv-stuck is-failed" data-failed={m.id}>
            <span className="dot failed" aria-hidden />
            <span className="conv-stuck-text">{failureWords(m.error!).long}</span>
            <span className="conv-stuck-actions">
              <button type="button" className="conv-steer-btn" disabled={resending === m.id} onClick={() => void sendAgain(m)}>
                {resending === m.id ? L("正在发送…", "Sending…") : L("重新发送", "Send again")}
              </button>
            </span>
          </div>
        )}
        {/* What the agent did for a task you gave it (its runner reports it):
            the start of its turn, on its side of the conversation. A task that
            went quiet after it was picked up may have lost its result: say so,
            and offer to stop it and send it again. */}
        {/* What you added later, drawn where you sent it: the task's steps
            and progress since then go on under it (its loading too, while
            this is the last part). */}
        {(m.type === "steer" || m.type === "note") && steerWindow.has(m.id) && (() => {
          const w = steerWindow.get(m.id)!;
          const t = w.task;
          const live = w.last && !w.until;
          // (the run it cut, still open: what that one does goes on here too)
          const also = w.host && isOpen(w.host.status) && !answerOf.has(w.host.id) ? w.host : undefined;
          // (the cut run's own, only until this one is answered: after
          // that they go on in the chat, in time)
          const ans = answerOf.get(t.id)?.created_at;
          const said = [t, ...(also ? [also] : [])].flatMap((x) => (progressOf.get(x.id) || [])
            .filter((p) => x === t || !ans || p.created_at < ans))
            .filter((x) => x.created_at >= w.from && (!w.until || x.created_at < w.until))
            .sort((a, b) => a.created_at.localeCompare(b.created_at));
          return (
            <TraceView hubId={target.hubId} task={t} cli={rowOf(t.to)?.st.agent.runtime?.cli} onStatus={live ? onTraceStatus : undefined} onGrow={followBottom} onPlan={onPlan}
              answered={answerOf.has(t.id)} quiet={!live || (t.id !== liveId && also?.id !== liveId)} footed={live && (t.id === liveId || also?.id === liveId) && liveFoot}
              onPaused={live ? onPaused : undefined} onActivity={live ? onActivity : undefined} onWaiting={live ? onWaiting : undefined} onStartup={onStartup}
              from={w.from} until={w.until} said={withStrays(m.id, said.length ? said : undefined)} activityReports={progressOf.get(t.id)}
              borrow={also ? { ids: [also.id], since: w.from } : undefined}
              answers={answerTo} canAnswer={mayAnswerTask} onAnswer={answerAsk} onLate={answerLate} others={also ? [also] : undefined} />
          );
        })()}
        {m.type === "task" && !m.e2e && isMe(m.from, row?.hub) && (
          <>
            {/* (its run stays: what it did and said; the line about being
                stuck goes after what it set off: lineBefore, lineFoot) */}
            <TraceView hubId={target.hubId} task={m} cli={rowOf(m.to)?.st.agent.runtime?.cli} queueText={runnerQueueText(rowOf(m.to)?.st.agent, m.id)} queueAction={queueActionFor(m)} onStatus={onTraceStatus} onGrow={followBottom} onPlan={onPlan} answered={answerOf.has(m.id)} quiet={m.id !== liveId || goesOnBelow(m.id) || isAway(m)} footed={m.id === liveId && liveFoot} onPaused={goesOnBelow(m.id) ? undefined : onPaused} onActivity={goesOnBelow(m.id) ? undefined : onActivity} onWaiting={goesOnBelow(m.id) ? undefined : onWaiting} onStartup={onStartup} until={cutOf(m.id)} borrow={borrowOf.get(m.id)} steers={runSteers.get(m.id)} said={saidIn(m.id)} activityReports={progressOf.get(m.id)} onUsage={answerOf.has(m.id) ? onUsage : undefined}
          answers={answerTo} canAnswer={mayAnswerTask} onAnswer={answerAsk} onLate={answerLate} others={othersIn(m.id)} />
            {!lineMoved.has(m.id) && openLine(m)}
          </>
        )}
        {/* What it did for a task someone else gave it, the same way. */}
        {m.type === "task" && !m.e2e && (fromOther && m.to === target.agent || ownWake(m)) && (
          <TraceView hubId={target.hubId} task={m} cli={rowOf(m.to)?.st.agent.runtime?.cli} queueText={runnerQueueText(rowOf(m.to)?.st.agent, m.id)} queueAction={queueActionFor(m)} onStatus={onTraceStatus} onGrow={followBottom} onPlan={onPlan} answered={answerOf.has(m.id)} quiet={m.id !== liveId} footed={m.id === liveId && liveFoot} onPaused={onPaused} onWaiting={onWaiting} onStartup={onStartup} steers={runSteers.get(m.id)} said={withStrays(m.id, progressOf.get(m.id))} onUsage={answerOf.has(m.id) ? onUsage : undefined} answers={answerTo} canAnswer={ownWake(m)} onLate={ownWake(m) ? answerLate : undefined} />
        )}
        </Fragment>
      );
  };

  // What search looks in: the messages shown, and supplements drawn inside
  // their task (found as that task).
  const searchItems: SearchItem[] = [];
  if (searching) {
    for (const m of visible) {
      if (m.unreadable) continue;
      searchItems.push({ id: m.id, text: m.body });
      for (const st of steersOf.get(m.id) || []) if (!st.unreadable) searchItems.push({ id: m.id, text: st.body });
      for (const st of runSteers.get(m.id) || []) if (!st.unreadable) searchItems.push({ id: st.id, text: st.body });
    }
  }

  // A file sent again under the same name is its next version.
  const versions = versionsOf(shown || []);

  // The header's ⋯ menu: what is used now and then.
  const headMore: MenuItem[] = [
    ...(!termMode ? [
      { label: L("文件和应用", "Files and apps"), icon: Images, onSelect: () => setFilesOpen(true) },
      { label: L("聊天背景", "Chat background"), icon: Paintbrush, onSelect: () => setBgOpen(true) },
      "sep" as const,
    ] : []),
    ...(!termMode && pins ? [{ label: L("置顶一个网址", "Pin an address"), icon: PinIcon, onSelect: () => setPinAdding(true) }] : []),
    // 设定目标 (myco goal): woken on schedule to push it, until it is done.
    ...(!termMode && !observed && wakes.supported && agent && agentKind(agent) === "agent" ? [{ label: L("定时唤醒", "Wakeups"), icon: Clock, onSelect: () => setWakeOpen(true) }] : []),
    ...(!termMode && !observed && goals.supported && !goals.current && agent && agentKind(agent) === "agent"
      ? [{ label: L("设定目标", "Set a goal"), icon: Target, onSelect: () => setGoalOpen(true) }] : []),
    // Its open work from other chats and agents.
    ...(!termMode && !observed && elsewhere.length > 0 ? [{ label: L(E`别处来的任务（${elsewhere.length}）`, E`Work from elsewhere (${elsewhere.length})`), icon: ListTodo, onSelect: () => setElsewhereOpen(true) }] : []),
    // (bare: the header has no find button, so find is here)
    ...(bare && !termMode ? [{ label: L("在这段对话里找", "Find in this chat"), icon: Search, hint: `${mod}F`, onSelect: () => setSearching(true) }] : []),
    // 专注模式 (AppMode): this chat alone, full screen, centred.
    { label: L("专注模式", "Focus mode"), icon: FocusIcon, hint: focusKey(), onSelect: () => toggleFocus(rootRef.current) },
    ...(hoEntry.show ? [{ label: hoEntry.why ? L("换一个来接着做（现在不行）", "Hand over (not now)") : L("换一个来接着做", "Hand over to another session"), icon: ArrowRightLeft, disabled: !!hoEntry.why, onSelect: () => openHandover({ hubId: target.hubId, name: target.agent }) }] : []),
    ...(!observed && (shown?.length || 0) > 0 ? [{ label: L("导出这段对话", "Export this conversation"), icon: Download, onSelect: () => setExporting(true) }] : []),
    ...(!termMode && trashed.length > 0 ? [{ label: L(E`最近删除（${trashed.length}）`, E`Recently deleted (${trashed.length})`), icon: Trash2, onSelect: () => setTrashOpen(true) }] : []),
  ].filter((it, i, all) => it !== "sep" || i < all.length - 1);
  // "/" in the box: setting a goal and exporting first, then the rest of
  // the ⋯ menu's things, and stopping what it is doing.
  const slashCommands: SlashCommand[] = termMode || shellMode || observed ? [] : [
    ...(wakes.supported && agent && agentKind(agent) === "agent" ? [{ key: "wake", label: L("定时唤醒", "Wakeups"), icon: Clock, aliases: ["huanxing", "唤醒"], run: () => setWakeOpen(true) }] : []),
    ...(goals.supported && !goals.current && agent && agentKind(agent) === "agent"
      ? [{ key: "goal", label: L("设定目标", "Set a goal"), hint: L("按时叫醒它推进", "woken to push it"), icon: Target, aliases: ["mubiao", "目标"], run: () => setGoalOpen(true) }] : []),
    ...((shown?.length || 0) > 0 ? [{ key: "export", label: L("导出这段对话", "Export this conversation"), icon: Download, aliases: ["daochu", "导出"], run: () => setExporting(true) }] : []),
    { key: "find", label: L("在这段对话里找", "Find in this chat"), hint: `${mod}F`, icon: Search, aliases: ["search", "sousuo", "zhao", "找"], run: () => setSearching(true) },
    { key: "files", label: L("文件和应用", "Files and apps"), icon: Images, aliases: ["wenjian", "apps", "文件"], run: () => setFilesOpen(true) },
    ...(pins ? [{ key: "pin", label: L("置顶一个网址", "Pin an address"), icon: PinIcon, aliases: ["zhiding", "置顶"], run: () => setPinAdding(true) }] : []),
    ...(hoEntry.show && !hoEntry.why ? [{ key: "handover", label: L("换一个来接着做", "Hand over to another session"), icon: ArrowRightLeft, aliases: ["jieli", "交接"], run: () => openHandover({ hubId: target.hubId, name: target.agent }) }] : []),
    { key: "focus", label: L("专注模式", "Focus mode"), hint: focusKey(), icon: FocusIcon, aliases: ["zhuanzhu", "专注"], run: () => toggleFocus(rootRef.current) },
    { key: "background", label: L("聊天背景", "Chat background"), icon: Paintbrush, aliases: ["bg", "beijing", "背景"], run: () => setBgOpen(true) },
    ...(trashed.length > 0 ? [{ key: "trash", label: L("最近删除", "Recently deleted"), hint: String(trashed.length), icon: Trash2, aliases: ["huishouzhan", "回收站"], run: () => setTrashOpen(true) }] : []),
    // (last: "/" then Enter must not stop it by accident)
    ...(openTask ? [{ key: "stop", label: L("停止当前任务", "Stop the current task"), icon: Square, aliases: ["tingzhi", "停止"], run: () => { void stop(openTask); } }] : []),
  ];
  const slash = useSlashMenu(slashCommands, draft, () => { writeDraft(""); chatHistory.reset(); });
  // A project's home shows this chat's ⋯ menu in its own header.
  if (moreRef) moreRef.current = (anchor: HTMLElement) => headMenu.openUnder(anchor, headMore);
  // Everything sent in the chat so far (what is loaded), for 文件和应用:
  // files, and the apps (pages) linked in its messages.
  const chatFiles: ChatFile[] = filesOpen ? (shown || []).flatMap((m) => [
    ...(m.unreadable ? [] : (m.attachments || []).map((a) => ({ a, msg: m.id, from: m.from, at: m.created_at }))),
    ...(steersOf.get(m.id) || []).flatMap((x) => (x.unreadable ? [] : (x.attachments || []).map((a) => ({ a, msg: m.id, from: x.from, at: x.created_at })))),
  ]) : [];
  const chatApps: ChatApp[] = filesOpen ? (shown || []).flatMap((m) => [
    ...(m.unreadable ? [] : pageLinksIn(m.body || "").map((p) => ({ ...p, msg: m.id, from: m.from, at: m.created_at }))),
    ...(steersOf.get(m.id) || []).flatMap((x) => (x.unreadable ? [] : pageLinksIn(x.body || "").map((p) => ({ ...p, msg: m.id, from: x.from, at: x.created_at })))),
  ]) : [];

  // What you are sending may come back with a refresh before the send
  // itself answers: then it is shown once, as the message it now is.
  const pendingLanded = !!pending && !!pending.body && [...older, ...(messages || [])].some((m) =>
    isMe(m.from, row?.hub) && (m.body || "").trim().startsWith(pending.body.trim()) && new Date(m.created_at).getTime() >= (pending.at || 0) - 5_000);
  const origin = target.taskOrigin, focused = target.focus ? byId.get(target.focus) : undefined;
  const taskJump = origin && onOpenExchange
    ? { id: "back-to-task", icon: Undo2, label: L("返回原任务", "Back to task"), go: () => onOpenExchange(origin.to, origin.from, origin.id) }
    : focused?.type === "task" && onOpenTaskConversation
      ? { id: "task-open-conversation", icon: MessageSquare, label: L(E`打开 ${nameOf(focused.to)} 的会话`, E`Open conversation with ${nameOf(focused.to)}`), go: () => onOpenTaskConversation(focused) }
      : null;
  // The line under the name: what this chat is with.
  const headWhat = observed
    ? L("它们之间的对话，你只能看", "Their conversation; you can only read it")
    : shellMode ? (agent ? whereOf({ hub: row!.hub, st: row!.st }) : "") : [role, agent?.description].filter(Boolean).join(" · ") || L("和你的一对一", "Just you and it");
  return (
    <VersionsContext.Provider value={versions}>
    <PagePinsContext.Provider value={pagePins}>
    <div className={cn("conv-detail", hasRail && "has-rail", chatBg && "has-bg")} ref={rootRef} onPointerDown={() => markActivePane(rootRef.current)}>
      {/* 聊天背景 (chatBg.ts): this conversation's own, filling its pane */}
      {chatBg && (
        <div className="conv-bg" aria-hidden>
          <div className="cbg-layer" style={{ background: chatBg.css }} />
          {chatBg.veil > 0 && <div className="cbg-veil" style={{ opacity: chatBg.veil }} />}
        </div>
      )}
      {!bare && <header className="conv-head">
        {(showBack || target.returnTo) && !isSa && (
          <button type="button" className="app-btn app-btn-plain" onClick={onBack}
            aria-label={backLabel || L("返回", "Back")} title={backLabel || L("返回", "Back")}>
            <ArrowLeft />
          </button>
        )}
        {/* Who this is with: their faces, their names, and what they do. */}
        <span className={cn("conv-head-faces", !observed && agent && "is-link")} {...(!observed && agent ? {
          role: "button", tabIndex: 0, title: L("看它的资料", "See its profile"), "data-testid": "chat-head-profile",
          onClick: openProfileHere, onKeyDown: (e: React.KeyboardEvent) => { if (e.key === "Enter" || e.key === " ") { e.preventDefault(); openProfileHere(); } },
        } : {})}>
          {(observed ? parties : [target.agent]).map((n) => {
            const r = rows.find((x) => x.hub.id === target.hubId && x.st.agent.name === n);
            return r ? <Avatar key={n} agent={r.st.agent} size={30} badge={false} /> : null;
          })}
        </span>
        <div className="conv-head-titles">
          {!observed && agent
            ? <h2 title={headWhat || undefined}><button type="button" className="conv-head-name" onClick={openProfileHere} data-testid="chat-head-name">{agentName}</button></h2>
            : <h2 title={headWhat || undefined}>{observed ? parties.map(nameOf).join(" 和 ") : agentName}</h2>}
          {/* 清爽 keeps the head to one line: the description goes (it
              stays on hover over the name); a hub it cannot reach still
              says so. */}
          <p>
            <span className="conv-head-what">{headWhat}</span>
            {row?.hub.stale && <><span className="conv-head-what"> · </span><span className="app-stale" title={row.hub.stale.error || undefined}>{L(E`连不上 · 显示的是 ${timeAgo(row.hub.stale.at, now)}的内容`, E`Can't reach it · showing ${timeAgo(row.hub.stale.at, now)}`)}</span></>}
          </p>
        </div>
        {/* No running state here (已完成, 在干活…): the foot of the chat
            shows that. Only a task that may be stuck is called out, and
            this takes you to it. */}
        {!observed && firstStuck && (
          <button type="button" className="conv-head-state is-link" onClick={toStuck} title={L("跳到可能卡住的任务", "Go to the task that may be stuck")}>
            <span className={cn("dot", state.dot)} />
            {state.label}
          </button>
        )}
        {/* Find, and the pane's own buttons (full width, close): one group,
            one spacing, one icon size. */}
        {(!termMode || headActions || computer || taskJump) && (
          <span className="conv-head-actions">
            {/* From a task to the conversation it is done in, and back. */}
            {taskJump && (
              <button type="button" className={cn("app-btn app-btn-plain conv-head-find", headActions && "sp-pane-btn")} data-testid={taskJump.id}
                onClick={taskJump.go} title={taskJump.label} aria-label={taskJump.label}>
                <taskJump.icon />
              </button>
            )}
            {/* A computer: who may use it, its projects, removing it. */}
            {computer && (
              <button type="button" className={cn("app-btn app-btn-plain conv-head-find", headActions && "sp-pane-btn")} data-testid="computer-settings-open"
                onClick={() => window.dispatchEvent(new CustomEvent("myco-computer-settings", { detail: { hubId: target.hubId, name: target.agent } }))}
                title={L("这台电脑：谁能用、项目、移除", "This computer: who can use it, projects, remove")} aria-label={L("这台电脑的设置", "This computer's settings")}>
                <Settings2 />
              </button>
            )}
            {/* Used now and then: one ⋯ menu; find stays out, next to the
                pane's own buttons (full width, close). */}
            {headMore.length > 0 && (
              <button type="button" className={cn("app-btn app-btn-plain conv-head-find", headActions && "sp-pane-btn")} data-testid="chat-more"
                onClick={(e) => headMenu.openUnder(e.currentTarget, headMore)} title={L("更多", "More")} aria-label={L("更多", "More")} aria-haspopup="menu">
                <MoreHorizontal />
              </button>
            )}
            {!termMode && !observed && wakes.supported && agent && agentKind(agent) === "agent" && <WakeButton wakes={wakes.list} automations={automationsHere} onClick={() => setWakeOpen(true)} />}
            {!termMode && (
              <button type="button" className={cn("app-btn app-btn-plain conv-head-find", headActions && "sp-pane-btn", searching && "is-on")} onClick={() => setSearching((v) => !v)}
                title={L(E`在这段对话里找（${mod}F）`, E`Find in this chat (${mod}F)`)} aria-label={L("在这段对话里找", "Find in this chat")}>
                <Search />
              </button>
            )}
            {headActions}
          </span>
        )}
      </header>}
      {pins && (
        <PinBar hubId={target.hubId} withWhom={target.agent} a={target.peer} pins={pins} setPins={(p) => pinState.setPins(p)}
          onJump={(id) => setSeek({ id, tries: 0 })} adding={pinAdding} onAdding={setPinAdding} />
      )}
      {/* What the agent is on while the chat scrolls (tracks, plan, goal, watches):
          one block on its own surface, apart from the messages. */}
      <div className="conv-tops" data-testid="conv-tops">
        <TrackBar key={`${target.hubId}/${target.agent}/${target.project || ""}`} hubId={target.hubId} tracks={tracks.list} nameOf={nameOf} isMe={(n) => isMe(n, row?.hub)}
          mayEnd={!!row && canManage(row.hub, row.st.agent.owner_id)} onChanged={(t) => { tracks.put(t); void repoll.current?.(); }} onReload={() => void tracks.reload()}
          onLink={(link) => {
            if (link.startsWith("msg_")) { setSeek({ id: link, tries: 0 }); return; }
            const page = pageTargetOf(link);
            if (page) openPage(page);
            else void appApi.openUrl(link).catch(setSendError);
          }} />
        {pinnedPlan && <PlanBar key={planTask} taskId={planTask} items={pinnedPlan.items} live={planTask === atWorkId} />}
        <GoalBar hubId={target.hubId} goal={goals.current} onChanged={goals.put} />
        <WatchBar hubId={target.hubId} watches={watches.active} onChanged={watches.put} />
      </div>
      {pinMenu.element}
      {headMenu.element}
      {stuckMenu.element}
      <WakeDialog open={wakeOpen} onOpenChange={setWakeOpen} hubId={target.hubId} agent={target.agent} project={target.project} onAdded={wakes.refresh} wakes={wakes.list} automations={automationsHere} onJump={(id) => setSeek({ id, tries: 0 })} />
      <GoalDialog open={goalOpen} onOpenChange={setGoalOpen} hubId={target.hubId} agent={target.agent} name={agentName}
        project={target.project} onStarted={goals.put} />
      {!termMode && <ChatBgDialog open={bgOpen} onClose={() => setBgOpen(false)} chat={chatKey(target.hubId, target.agent)} name={agentName} />}
      <ChatFiles open={filesOpen} onOpenChange={setFilesOpen} hubId={target.hubId} items={chatFiles} apps={chatApps} now={now}
        nameOf={(n) => (isMe(n, row?.hub) ? L("你", "You") : nameOf(n))}
        more={exchange && more} loadingMore={loadingOlder} onMore={() => void loadOlder()} onJump={(id) => setSeek({ id, tries: 0 })} />
      <RecentlyDeleted open={trashOpen} onClose={() => setTrashOpen(false)} hubId={target.hubId} messages={trashed} now={now}
        nameOf={(n) => (isMe(n, row?.hub) ? L("你", "You") : nameOf(n))}
        more={exchange && more} loadingMore={loadingOlder} onMore={() => void loadOlder(SEEK_PAGE)} />
      <ExportChat open={exporting} onClose={() => setExporting(false)} hubId={target.hubId} withWhom={agentName}
        messages={shown || []} more={exchange && more} readAll={readEverything} nameOf={(n) => (isMe(n, row?.hub) ? L("你", "You") : nameOf(n))} />

      {/* The terminal shows only your own commands; ones other nodes sent to
          this computer may be stuck with nothing on screen. Say so above it,
          with what they were and a way to stop them. */}
      {termMode && shellStuck.length > 0 && (
        <div className={cn("shell-stuck", moreStuck && "is-open")} data-shell-stuck>
          <div className="shell-stuck-line">
            <span className="dot pending" aria-hidden />
            <span className="shell-stuck-text">
              {L(
                E`这台电脑上有 ${shellStuck.length} 条命令可能卡住（来自 ${shellFrom.join("、")}）`,
                (shellStuck.length === 1 ? E`${shellStuck.length} command on this computer may be stuck (from ${shellFrom.join(", ")})` : E`${shellStuck.length} commands on this computer may be stuck (from ${shellFrom.join(", ")})`),
              )}
            </span>
            <button type="button" className="shell-stuck-toggle" aria-expanded={moreStuck} onClick={() => setMoreStuck((v) => !v)}>
              <ChevronRight />
              {moreStuck ? L("收起", "Hide") : L("查看", "Show")}
            </button>
            {canStopShell && (
              <button type="button" className="conv-steer-btn" disabled={stoppingStuck} onClick={() => void stopAllOnShell()}>
                {stoppingStuck ? L("正在停止…", "Stopping…") : L("全部停止", "Stop all")}
              </button>
            )}
          </div>
          {moreStuck && (
            <ul className="shell-stuck-list">
              {shellStuck.map((m) => {
                const cmd = (m.body || "").split("\n")[0].trim();
                const quiet = quietFor(seenNow(now, shellRow?.hub.seen_at), lastActivityAt(m));
                return (
                  <li key={m.id} className="shell-stuck-row">
                    <span className="shell-stuck-cmd" title={m.body}>{cmd || nameOf(m.from)}</span>
                    <span className="shell-stuck-meta">{nameOf(m.from)} · {L(E`${quiet}没有动静`, E`quiet for ${quiet}`)}</span>
                    {canStopShell && (
                      <button type="button" className="conv-steer-btn" onClick={() => void stopOnShell(m)}>
                        {L("停止", "Stop")}
                      </button>
                    )}
                  </li>
                );
              })}
            </ul>
          )}
          <ErrorText error={stuckError} />
        </div>
      )}

      <div className={cn("conv-body", hasRail && "has-rail", termMode && "is-shell")}>
      {hasRail && <TurnRail turns={turns} scroller={scrollRef} />}
      {searching && !termMode && (
        <ChatSearch items={searchItems} root={timelineRef} initial={findFirst} onJump={(id) => jumpTo(id)} onClose={() => { setSearching(false); setFindFirst(""); }}
          onLoadMore={exchange && more ? () => void loadOlder(SEEK_PAGE) : undefined} loading={loadingOlder} />
      )}
      {undo && (
        <div className="conv-undo" role="status">
          <span>{L("已删除", "Deleted")}</span>
          <button type="button" onClick={() => {
            const ids = undo.ids;
            setUndo(null);
            void setHidden(target.hubId, ids, false).catch(setSendError);
          }}>{L("撤销", "Undo")}</button>
          {!termMode && <button type="button" className="conv-undo-more" onClick={() => { setUndo(null); setTrashOpen(true); }}
            title={L("你删掉的消息都在这里，随时能恢复", "Everything you deleted is here, to restore any time")}>{L("最近删除", "Recently deleted")}</button>}
        </div>
      )}
      {floatShots.length > 0 && <ProgressShots hubId={target.hubId} shots={floatShots} scroller={scrollRef} />}
      {away && (() => {
        const fresh = (visible || []).filter((m) => !isMe(m.from, row?.hub) && m.type !== "progress" && (firstSeen.get(m.id) ?? 0) > awaySince.current).length;
        const label = fresh ? L(E`${fresh} 条新消息`, E`${fresh} new`) : L("回到底部", "Back to the bottom");
        return (
          <button type="button" className={cn("conv-to-bottom", fresh > 0 && "has-new")} onClick={toBottom} title={L("回到底部", "Back to the bottom")} aria-label={label}>
            <ArrowDown />{fresh > 0 && <span>{label}</span>}
          </button>
        );
      })()}
      <div className="conv-scroll" ref={scrollRef} onScroll={onScroll}
        onWheel={markUserScroll} onTouchMove={markUserScroll} onKeyDown={markUserScroll}
        onPointerDown={() => { pointerHeld.current = true; markUserScroll(); }}>
        <div ref={timelineRef} className={cn("conv-timeline", termMode && "is-shell", observed && "is-observed")}>
          {shown === null ? (
            loadError && !isTransient(loadError) ? (
              <ErrorText error={loadError} />
            ) : loadError ? (
              // The hub is slow or down: keep the placeholders, say so
              // quietly; polling retries and the note goes once it answers.
              <>
                <LoadingSkeleton shell={isExecNode(target.agent) || isExecNode(target.peer)} />
                <div className="conv-retry-note">{L("暂时连不上，正在重试…", "Can't reach this hub right now; retrying…")}</div>
              </>
            ) : (
              <LoadingSkeleton shell={isExecNode(target.agent) || isExecNode(target.peer)} />
            )
          ) : shown.length === 0 && !shellMode && trailing.length === 0 && !(pending && !pending.queued) ? (
            observed
              ? <div className="app-empty-note">{L("它们还没说过话。", "They haven't talked yet.")}</div>
              : isSa ? <SuperagentIntro agent={agent} />
              : <EmptyChat key={target.agent} agent={agent} name={agentName} project={projectTitle}
                onStarter={(t) => { writeDraft(t); window.setTimeout(() => { const el = inputRef.current; if (el) { el.focus(); el.setSelectionRange(t.length, t.length); } }, 0); }} />
          ) : (
            <>
            {exchange && more && !(shellMode && cleared) && (
              <div className="conv-older">
                <button type="button" className="app-btn app-btn-small" onClick={() => void loadOlder()} disabled={loadingOlder}>
                  <Busy busy={loadingOlder}>{L("加载更早的消息", "Load earlier messages")}</Busy>
                </button>
              </div>
            )}
            {shellMode ? (
              <>
              <div onMouseUp={() => { if (window.getSelection()?.isCollapsed !== false) inputRef.current?.focus(); }} className="term-wrap">
                {cleared && (
                  <button type="button" className="term-restore" onClick={() => setCleared(null)}>
                    {L("已清屏 · 显示之前的内容", "Cleared · show what was here")}
                  </button>
                )}
                <Terminal messages={onScreen || shown} execNode={target.agent} nameOf={nameOf} hubE2E={!!row?.hub.e2e} live cwd={agent?.binding.workdir}
                  hubId={target.hubId} onGrow={followBottom}>
                  <div className="term-input-line">
                    <span className="term-prompt">{agent?.binding.workdir ? <span className="term-cwd">{agent.binding.workdir}</span> : null}<PromptSign /></span>
                    <textarea
                      ref={inputRef}
                      className="term-input"
                      value={draft}
                      onChange={(e) => { writeDraft(e.target.value); histPos.current = -1; }}
                      {...imeHandlers} onKeyDown={onKeyDown}
                      rows={1}
                      autoFocus
                      spellCheck={false}
                      autoCapitalize="off"
                      autoCorrect="off"
                      placeholder={shown.length === 0 ? L("输入命令，回车执行", "Type a command, Enter to run") : ""}
                      aria-label={L("命令", "Command")}
                    />
                  </div>
                </Terminal>
              </div>
              <div className="term-foot">
                {openTask
                  ? <button type="button" className="term-foot-stop" onClick={() => void stop(openTask)}>{L("正在执行 · Ctrl+C 停止", "Running · Ctrl+C to stop")}</button>
                  : <span>{L(E`在 ${agentName} 上执行`, E`Runs on ${agentName}`)}</span>}
                <span>{L("回车执行 · Shift+Enter 换行 · ↑↓ 历史命令", "Enter to run · Shift+Enter for a new line · ↑↓ history")}</span>
              </div>
              <ErrorText error={sendError || stopError} />
              </>
            ) : execNode ? <Terminal messages={shown} execNode={execNode} nameOf={nameOf} hubE2E={!!row?.hub.e2e} hubId={target.hubId} onGrow={followBottom} /> : visible.map((m, i) => {
              // Inserts that come before this message (by time).
              const before = placed.get(m.id);
              // A divider with the time only where the conversation picks up
              // again after a while, not between every two threads.
              const divider = i > 0 && new Date(m.created_at).getTime() - new Date(visible[i - 1].created_at).getTime() > GAP_MS
                ? <div className="conv-thread-divider" key={"d" + m.id}><span>{dayTime(m.created_at)}</span></div>
                : null;
              const prev = visible[i - 1];
              const runStart = !prev || !!divider || prev.from !== m.from || prev.type === "event" || m.type === "event";
              const item = renderMessage(m, runStart);
              // Keyed by the message, not its place: older messages loaded
              // above (or one hidden) would remount everything below, and an
              // unfolded long message would fold again.
              return <Fragment key={"m" + m.id}>{before}{lineBefore.get(m.id)?.map((t) => <Fragment key={"open" + t.id}>{openLine(t)}</Fragment>)}{divider}{item}</Fragment>;
            })}
            {!shellMode && !execNode && trailing}
            {lineFoot && openLine(lineFoot)}
            {/* What you just sent, until the workspace has it: drawn as
                yours, but not one of yours yet (not .is-me). */}
            {pending && !pending.queued && !pendingLanded && (
              <div className="conv-msg is-pending" data-testid="chat-sending">
                <div className="conv-bubble">
                  {pending.body && <MessageContent body={pending.body} />}
                  {pending.files.length > 0 && <MessageAttachments hubId={target.hubId} items={pending.files.map((f) => ({ file_id: f.id, name: f.name, size: f.size, sha256: "" }))} />}
                </div>
                <div className="conv-msg-meta is-shown conv-sending"><SendingMark /></div>
              </div>
            )}
            {idleFoot && openTask && (
              <div className={cn("conv-stuck conv-stuck-foot", !idleFoot.stuck && "is-left-open")} data-testid="open-task-foot">
                <span className={cn("dot", idleFoot.stuck ? "pending" : "idle")} aria-hidden />
                <span className="conv-stuck-text" title={idleFoot.away ? awayTitle() : undefined}>{idleFoot.which && <><span className="conv-stuck-which">{idleFoot.which}</span>{idleFoot.which.endsWith("：") ? "" : " "}</>}{idleFoot.text}</span>
                {idleFoot.away && awayLink && (
                  <button type="button" className="conv-stuck-jump" onClick={() => openOutside(awayLink)}
                    title={L("打开它的会话", "Open its session")}>{awayGo}<ArrowUpRight aria-hidden /></button>
                )}
                {idleFoot.shownHere && (
                  <button type="button" className="conv-stuck-jump" onClick={() => jumpTo(openTask.id)}
                    title={L("跳到它手上那条任务", "Jump to the task it is on")}>{L("跳过去", "Jump to it")}<ArrowUp aria-hidden /></button>
                )}
              </div>
            )}
            {/* The run at work, when messages sit under it. */}
            {liveFoot && liveRun && !runnerQueueText(rowOf(liveRun.to)?.st.agent,liveRun.id) && (() => {
              // What it is doing now, not what it said when it took this one
              // up: an agent in one long session goes on answering newer
              // messages while this task stays open. Its newest progress
              // (any task), unless it has answered since (then what it says
              // it is doing, or a word); the clock from the latest thing in
              // the chat.
              const by = liveRun.to;
              const since = [liveRun.created_at, ...(runSteers.get(liveRun.id) || []).map((x) => x.created_at),
                ...(visible || []).filter((m) => m.type !== "progress").map((m) => m.created_at)]
                .reduce((a, c) => (new Date(c).getTime() > new Date(a).getTime() ? c : a));
              const reports = [liveRun.id, ...(borrowOf.get(liveRun.id)?.ids || [])].flatMap((id) => progressOf.get(id) || []);
              // (else what it waits for: helpers it started, which may take
              // minutes with nothing said)
              // A session that reads its own inbox and has said nothing since:
              // back in its inbox (waiting for messages: this one may be done
              // but not closed), or out of it (busy in its session, no word).
              const st = rowOf(by)?.st;
              const inSession = !!st && (st.receiving === "session" || isInbox(st.agent));
              const waitAt = st?.inbox_wait_at ? new Date(st.inbox_wait_at).getTime() : 0;
              const backInInbox = inSession && st?.inbox_wait === "open" && waitAt >= new Date(since).getTime();
              const away = isAway(liveRun);
              const sessionLine = !inSession || !st?.inbox_wait || backInInbox ? undefined
                : away ? L("可能在会话里等你，或在忙别的：去会话看看", "It may be waiting for you in its session, or busy with something else: look in its session")
                : st.inbox_wait === "closed" ? L(E`在会话里忙（${timeAgo(st.inbox_wait_at, now)}离开收件箱），还没报进度`, E`Busy in its session (left its inbox ${timeAgo(st.inbox_wait_at, now)}), no progress yet`)
                    : undefined;
              const status = currentWorkStatus(liveRun, reports, st?.agent, now, since) || runWaiting.get(liveRun.id) || sessionLine;
              // Back in its inbox with nothing said since: it is not at
              // work, and a mushroom with a clock read as if it were. No
              // line; the task's own line says it was left open once it
              // has been quiet a while.
              if (backInInbox && !status) return null;
              return <WorkingLine key={liveRun.id} name={nameOf(by)} since={since} status={status} startup={runStartup.get(liveRun.id)} side="left" idle={away && status === sessionLine} />;
            })()}
            {working && footLive && (
              <WorkingLine key={working.task.id} name={nameOf(working.task.to)} since={working.task.created_at}
                status={working.status} behind={working.behind}
                side={observed && working.task.to === target.agent ? "right" : "left"} />
            )}
            </>
          )}
        </div>
      </div>
      </div>

      {shellMode ? null : observed ? (
        <div className="conv-observe">
          <span>{L("这是它们之间的对话，你只能看。", "This is a record of nodes working together. You can only view it.")}</span>
          <button type="button" className="app-btn" onClick={() => onNewConversation(target.hubId, target.agent)}>
            {L(E`给 ${agentName} 发任务`, E`Give ${agentName} a task`)}
          </button>
        </div>
      ) : (
      <div className="conv-compose">
        {busy && (
          <div className="conv-busy">
            <span className="dot pending" />
            <span className="conv-busy-text">
              {openTask
                ? L("这个会话正开在别处，任务在等它空出来。", "This session is open somewhere else; the task waits until it is free.")
                : L("这个会话正开在别处（终端、编辑器或桌面版），现在发的消息要等它空出来才会处理。", "This session is open somewhere else (a terminal, an editor or a desktop app); messages wait until it is free.")}
            </span>
            {copyEntry.show && onOpen && (
              <button type="button" className="conv-steer-btn" disabled={copying || !!copyEntry.why} onClick={() => void copyAndContinue()}
                title={copyEntry.why || L("复制一个一模一样的它（同一台电脑、同一个文件夹），在副本里接着做；原来的不动", "Copy this session into a new node (same machine and folder) and carry on there; the original session is left alone")}>
                {copying ? L("正在复制…", "Copying…") : L("复制一份", "Fork a copy")}
                {copyEntry.why && <span className="app-small-note">{copyEntry.why}</span>}
              </button>
            )}
            {openTask && (
              <button type="button" className="conv-steer-btn" onClick={() => void stop(openTask)}>{L("停止", "Stop")}</button>
            )}
          </div>
        )}
        {busy && <ErrorText error={copyError} />}
        {!shellMode && quotaOut && <div className="conv-busy conv-quota-out" role="status"><span className="dot over" /><span className="conv-busy-text">{quotaOut}</span></div>}
        {elsewhereNews.length > 0 && (
          <div className="conv-busy" data-testid="open-elsewhere">
            <span className="dot idle" />
            <span className="conv-busy-text">
              {askingOthers.length === elsewhereNews.length
                ? L(E`它有 ${askingOthers.length} 条别处来的任务在等 ${[...new Set(askingOthers.map((m) => whoIs(m.from)))].join("、")} 回答它的问题`,
                  (askingOthers.length > 1 ? E`It has ${askingOthers.length} tasks from elsewhere waiting on ${[...new Set(askingOthers.map((m) => whoIs(m.from)))].join(", ")} to answer its question` : E`It has ${askingOthers.length} task from elsewhere waiting on ${[...new Set(askingOthers.map((m) => whoIs(m.from)))].join(", ")} to answer its question`))
                : elsewhereStale === elsewhereNews.length
                  ? L(E`它有 ${elsewhereNews.length} 条别处来的任务好一阵没有动静`, (elsewhereNews.length > 1 ? E`It has ${elsewhereNews.length} open tasks from elsewhere with no activity for a while` : E`It has ${elsewhereNews.length} open task from elsewhere with no activity for a while`))
                  : L(E`它还有 ${elsewhereNews.length} 条别处来的任务没做完，其中 ${elsewhereStale} 条好一阵没有动静`, E`It has ${elsewhereNews.length} more open tasks from elsewhere, ${elsewhereStale} with no activity for a while`)}
              {askingOthers.length > 0 && askingOthers.length < elsewhereNews.length && L(E`，其中 ${askingOthers.length} 条在等 ${[...new Set(askingOthers.map((m) => whoIs(m.from)))].join("、")} 回答它的问题`,
                (askingOthers.length > 1 ? E`; ${askingOthers.length} wait on ${[...new Set(askingOthers.map((m) => whoIs(m.from)))].join(", ")} to answer its question` : E`; ${askingOthers.length} waits on ${[...new Set(askingOthers.map((m) => whoIs(m.from)))].join(", ")} to answer its question`))}
              {L("。", ".")}
            </span>
            <button type="button" className="conv-stuck-act" onClick={() => setElsewhereOpen(true)} data-testid="open-elsewhere-handle">
              {L("查看", "See")}
            </button>
            <button type="button" className="conv-stuck-more" onClick={() => elsewhereNote.putAway(elsewhereNews)} data-testid="open-elsewhere-dismiss"
              title={L("不再提醒这些（右上角 ⋯ 里还能看）", "Hide this (still in the ⋯ menu above)")} aria-label={L("不再提醒", "Hide")}>
              <X />
            </button>
          </div>
        )}
        {elsewhereOpen && (
          <Modal open onOpenChange={(o) => !o && setElsewhereOpen(false)} wide title={L(E`${agentName} 手上别处来的任务`, E`${agentName}'s open work from elsewhere`)}
            description={L("别的成员或 agent 交给它、还没做完的任务。可以催一下，做完了就标记完成，不用再做就停掉。", "Tasks other members or agents gave it that are not done yet. Ask where one stands, mark it done, or stop it.")}>
            <div className="app-list conv-elsewhere" data-testid="elsewhere-list">
              {elsewhere.filter((m) => !settled.has(m.id)).length === 0 && <div className="app-empty-note">{L("都处理完了。", "All settled.")}</div>}
              {elsewhere.filter((m) => !settled.has(m.id)).map((m) => {
                const quiet = staleTasks.has(m.id);
                const fromAgent = (row?.hub.overview?.agents || []).some((y) => y.agent.name === m.from);
                return (
                  <div key={m.id} className="app-msg-wrap" data-testid="elsewhere-item">
                    <div className="app-msg is-static">
                      <span className="meta">
                        <span className={cn("app-msg-status", m.status, quiet && "is-stuck")}>{m.status === "held" && m.asking
                          ? L(E`在等 ${whoIs(m.from)} 回答`, E`Waiting on ${whoIs(m.from)} to answer`) : quiet ? L("好一阵没动静", "Quiet for a while") : m.status === "held" ? L("暂挂", "On hold") : L("在做", "In progress")}</span>
                        <span className="who">{L(E`${whoIs(m.from)} 交来`, E`from ${whoIs(m.from)}`)}</span>
                        <span className="time">{timeAgo(m.active_at || m.updated_at, now)}</span>
                      </span>
                      <span className="body">{m.body}</span>
                    </div>
                    <span className="app-msg-actions">
                      {fromAgent && onOpenExchange && (
                        <button type="button" className="app-msg-dismiss" onClick={() => { setElsewhereOpen(false); onOpenExchange(target.agent, m.from, m.id); }}>{L("看对话", "Open")}</button>
                      )}
                      <button type="button" className="app-msg-dismiss" disabled={resending === m.id || nudged.has(m.id)} onClick={() => void nudge(m)}
                        title={L("问它这条现在怎么样了（它会接着做或回复结果）", "Ask where it stands (it carries on or replies)")}>{nudged.has(m.id) ? L("已催", "Asked") : L("催一下", "Ask")}</button>
                      {canClose && <button type="button" className="app-msg-dismiss" disabled={resending === m.id} onClick={() => void settle(m, "done")}
                        title={L("不回复，直接关掉：已经做完了，或者不用再做", "Close it without a reply: it is done, or no longer needed")}>{L("标记完成", "Mark done")}</button>}
                      {canClose && <button type="button" className="app-msg-dismiss" disabled={resending === m.id} onClick={() => void settle(m, "stop")}
                        title={L("停止这条任务（交来的一方会收到「已停止」）", "Stop it (whoever gave it is told it was stopped)")}>{L("停止", "Stop")}</button>}
                    </span>
                  </div>
                );
              })}
            </div>
            <ErrorText error={stopError} />
            <div className="app-modal-actions">
              {(() => {
                const left = elsewhere.filter((m) => !settled.has(m.id));
                if (!canClose || left.length < 2) return null;
                return (
                  <button type="button" className={cn("app-btn", allConfirm && "app-btn-primary")} disabled={allBusy || !!resending} data-testid="elsewhere-all-done"
                    style={{ marginRight: "auto" }}
                    title={L("不回复，把这些都关掉：已经做完了，或者不用再做", "Close all of these without a reply: they are done, or no longer needed")}
                    onClick={() => { if (allConfirm) void settleAll(left); else setAllConfirm(true); }}>
                    {allBusy ? L("正在标记…", "Marking…")
                      : allConfirm ? L(E`再点一次，把 ${left.length} 条都标记完成`, E`Click again to mark all ${left.length} done`)
                        : L(E`全部标记完成（${left.length}）`, E`Mark all done (${left.length})`)}
                  </button>
                );
              })()}
              <button type="button" className="app-btn" onClick={() => setElsewhereOpen(false)}>{L("好了", "Done")}</button>
            </div>
          </Modal>
        )}
        {!busy && offline && (
          <div className="conv-busy">
            <span className="dot idle" />
            <span className="conv-busy-text">
              {agent && isInbox(agent)
                ? L("对方只在会话里接收消息，现在发的消息等它的会话再挂上 inbox wait 后处理。", "The node receives only in its session; messages sent now are handled when its session runs inbox wait again.")
                : L("对方离线，现在发的消息会在它上线后处理。", "The node is offline; messages sent now are handled when it is back.")}
            </span>
          </div>
        )}
        {queueRows.length > 0 && (
          <div className="conv-queue" data-queue>
            {queueRows.map((item) => (
              <div className="conv-queue-row" data-queue-row={item.key} key={item.key}>
                <span className="conv-queue-text" title={item.body}>
                  <span className="conv-queue-label">{L("排队中：", "Queued: ")}</span>
                  {item.body.split("\n")[0].trim() || L("（附件）", "(files)")}
                </span>
                <button type="button" className="conv-queue-btn" disabled={queueBusy === item.key || (!item.local && queueNeedsUpgrade)}
                  title={!item.local && queueNeedsUpgrade ? queueUpgradeHint : undefined}
                  onClick={(e) => { e.stopPropagation(); void editQueueItem(item); }}>
                  {L("编辑", "Edit")}
                </button>
                <button type="button" className="conv-queue-btn" disabled={queueBusy === item.key || (!item.local && queueNeedsUpgrade)}
                  title={!item.local && queueNeedsUpgrade ? queueUpgradeHint : undefined}
                  onClick={(e) => { e.stopPropagation(); void withdrawQueueItem(item); }}>
                  {L("撤回", "Withdraw")}
                </button>
              </div>
            ))}
          </div>
        )}
        {queueNeedsUpgrade && queueRows.some((item) => !item.local) && (
          <div className="draft-note" role="status" data-testid="queue-upgrade-needed">{queueUpgradeHint}</div>
        )}
        <ErrorText error={queueError} />
        {voiceOn && !shellMode && (
          <VoiceBar agent={agent} />
        )}
        <ApprovalStrip hubId={target.hubId} agent={target.agent} name={agentName} />
        <GrantStrip hubId={target.hubId} agent={target.agent} name={agentName} />
        <SendTrouble error={sendError} stop={stopError} onRetry={sendError ? () => void send() : undefined}
          onClose={() => { setSendError(null); setStopError(null); }} />
        {/* Only while it is at work: a chat that has ended has nothing to
            wait for, whatever the network. */}
        {behind && !!atWorkId && !sendError && !stopError && (
          <div className="conv-trouble conv-behind" role="status" data-testid="chat-behind">
            <WifiOff />
            <span className="conv-trouble-text">
              <b>{L("网络不太好", "Poor connection")}</b>
              {now - seenAt < 60_000
                ? L("这里的消息有一会儿没更新了，", "This chat hasn't updated for a little while; ")
                : L(E`这里的消息 ${quietFor(now, seenAt)}没更新了，`, E`this chat hasn't updated for ${quietFor(now, seenAt)}; `)}
              {L("agent 那边可能还在继续。正在自动重试。", "the agent may well be at work. Retrying by itself.")}
            </span>
            <button type="button" className="app-btn app-btn-small" disabled={repolling}
              onClick={() => { setRepolling(true); void repoll.current().finally(() => setRepolling(false)); }}>
              {repolling ? L("正在重试…", "Retrying…") : L("重试", "Retry")}
            </button>
          </div>
        )}
        <div className="conv-compose-box" onClick={() => inputRef.current?.focus()} {...dropFiles(att.add)}>
          {slash.menu}
          <AttachList items={att.items} onRemove={att.remove} />
          <textarea
            ref={inputRef}
            className="conv-compose-input"
            value={draft}
            aria-expanded={slash.open || undefined}
            onChange={(e) => { writeDraft(e.target.value); chatHistory.reset(); }}
            onPaste={(e) => {
              const files = pastedFiles(e);
              if (!files.length) return;
              // A file on the clipboard goes as a file (its text, if any, too).
              if (!e.clipboardData.getData("text/plain")) e.preventDefault();
              att.add(files);
            }}
            {...imeHandlers} onKeyDown={onKeyDown}
            disabled={busy}
            placeholder={busy
              ? L("会话正开在别处，暂时不能发；可以「复制一份来对话」", "The session is open elsewhere, so you can't send now; you can talk to a copy")
              : supplementing && openTask?.asking
                ? L(E`回答 ${agentName} 的问题…`, E`Answer ${agentName}'s question…`)
              : supplementing
                ? L(E`补充给 ${agentName}…（${mod}↩ 排到下一条）`, E`Add to ${agentName}… (${mod}↩ queues the next one)`)
                : (suggestion && fitOneLine(suggestion, inputRef.current)) || L(E`发给 ${agentName}…`, E`Message ${agentName}…`)}
            rows={1}
            aria-label={L("消息", "Message")}
          />
          <div className="conv-compose-bar">
            {/* left: what you can do to the running task; room for attachments
                and voice input later */}
            <div className="conv-compose-tools">
              <AttachButton onFiles={att.add} disabled={busy} />
              {/* its model and effort, small (RunSettings) */}
              {!shellMode && !observed && row && <RunPill row={row} onRefresh={async () => { await onRefresh?.(); }} onAccess={() => setAccessOpen(true)} />}
              {!shellMode && !observed && row && <AccessPill row={row} onRefresh={async () => { await onRefresh?.(); }} open={accessOpen} onOpenChange={setAccessOpen} />}
              {/* its account's tightest quota window (owner only) */}
              {!shellMode && !observed && row && <QuotaPill row={row} now={now} />}
            </div>
            {/* Only what is not obvious: while it works, Enter adds to the
                task and ⌘↩ queues the next one. */}
            <span className="conv-compose-hint">
              {supplementing ? L(E`Enter 补充 · ${mod}↩ 排到下一条`, E`Enter to add · ${mod}↩ to queue`)
                : suggestion && !draft ? <><kbd className="conv-kbd">Tab</kbd>{L(" 填入建议", " to use the suggestion")}</> : ""}
            </span>
            {/* Speaking instead of typing, beside Send (as in Codex and Claude). */}
            {!shellMode && <DictateButton input={inputRef} value={draft} onText={(t) => { writeDraft(t); chatHistory.reset(); }} disabled={busy} />}
            {steerTask && !draft.trim() && !att.items.length && !sending ? (
              // Nothing to send while it works: the same button stops it.
              <button
                type="button"
                className="conv-send is-stop"
                onClick={(e) => { e.stopPropagation(); void stop(steerTask); }}
                title={L("停止这个任务：agent 不再继续做", "Stop this task: the agent stops working on it")}
                aria-label={L("停止", "Stop")}
              >
                <Square size={11} strokeWidth={0} fill="currentColor" />
              </button>
            ) : !shellMode && !voiceOn && voice?.ready && !draft.trim() && !att.items.length && !sending ? (
              // Nothing typed: the same place starts a voice chat with it (as in ChatGPT).
              <button
                type="button"
                className="conv-send is-call"
                onClick={(e) => { e.stopPropagation(); callHim(); }}
                title={voiceCall ? L(E`挂断和 ${voiceCall.agentName} 的通话，改和 ${agentName} 语音聊天`, E`Hang up on ${voiceCall.agentName} and voice chat with ${agentName}`)
                  : L(E`和 ${agentName} 语音聊天`, E`Voice chat with ${agentName}`)}
                aria-label={L("语音聊天", "Voice chat")}
                disabled={busy}
              >
                <AudioLines size={16} strokeWidth={2.2} />
              </button>
            ) : (
              <button
                type="button"
                className="conv-send"
                onClick={(e) => { e.stopPropagation(); void send(); }}
                disabled={sending || att.busy || (!draft.trim() && !att.any)}
                title={supplementing ? L("补充给这条任务", "Add to this task") : L("发送", "Send")}
                aria-label={supplementing ? L("补充给这条任务", "Add to this task") : L("发送", "Send")}
              >
                <ArrowUp size={16} strokeWidth={2.4} />
              </button>
            )}
          </div>
        </div>
      </div>
      )}
    </div>
    </PagePinsContext.Provider>
    </VersionsContext.Provider>
  );
}

/** Copies a reply; shown with the time when the pointer is on the message. */
function CopyMessage({ text }: { text: string }) {
  const { copied, copy } = useCopy(text);
  return (
    <button type="button" className="conv-msg-copy" onClick={() => void copy()} title={L("复制", "Copy")} aria-label={L("复制", "Copy")}>
      {copied ? <Check /> : <Copy />}
    </button>
  );
}

/** Why a message did not go (or a stop did not take), above the box: in
 *  words, the text still in the box, 重试 and ✕; the raw error on hover. */
function SendTrouble({ error, stop, onRetry, onClose }: { error: unknown; stop: unknown; onRetry?: () => void; onClose: () => void }) {
  const e = error || stop;
  if (!e) return null;
  const transient = isTransient(e);
  const raw = e instanceof Error ? e.message : String(e);
  const said = (e as { suggestion?: string } | null)?.suggestion;
  const head = error ? L("没发出去", "Not sent") : L("没能停下", "Did not stop");
  const why = transient
    ? L("工作区暂时连不上，或者响应太慢。", "The workspace can't be reached right now, or is answering too slowly.")
    : raw;
  return (
    <div className="conv-trouble" role="alert" data-testid="send-trouble" title={transient ? raw : undefined}>
      <AlertTriangle />
      <span className="conv-trouble-text"><b>{head}</b>{why}{error ? L("内容还在输入框里。", " What you wrote is still in the box.") : ""}{said && !transient ? <small>{said}</small> : null}</span>
      {onRetry && <button type="button" className="app-btn app-btn-small" onClick={onRetry}>{L("重试", "Retry")}</button>}
      <button type="button" className="conv-trouble-x" onClick={onClose} aria-label={L("关掉", "Dismiss")}><X /></button>
    </div>
  );
}

/** A note the hub sends an agent when you decide on its request
 *  ("[myco] glenn 同意了：create scheduled task "x" in project p（apr_…）。…"):
 *  who, what in words, and how it went. Anything else: null. */
export function decisionOf(body: string): { who: string; ok: boolean; what: string; failed: boolean } | null {
  const m = /^\[myco\] (.+?) (同意了|没有同意)：([\s\S]+?)（apr_[A-Za-z0-9]+）[，。]?([\s\S]*)$/.exec(body.trim());
  if (!m) return null;
  const [, who, verb, raw, rest] = m;
  const task = /^(create|update|delete) scheduled task "(.+)" in project (.+)$/.exec(raw.trim());
  const what = task
    ? L((task[1] === "create" ? E`创建项目「${task[3]}」的定时任务「${task[2]}」` : (task[1] === "delete" ? E`删除项目「${task[3]}」的定时任务「${task[2]}」` : E`修改项目「${task[3]}」的定时任务「${task[2]}」`)),
      (task[1] === "create" ? E`create “${task[2]}” in project “${task[3]}”` : (task[1] === "delete" ? E`delete “${task[2]}” in project “${task[3]}”` : E`change “${task[2]}” in project “${task[3]}”`)))
    : raw.trim();
  return { who, ok: verb === "同意了", what, failed: /^但没做成/.test(rest.trim()) };
}

/** 发送中: a ring turning in the accent colour and dots that come one by
 *  one (still in reduced motion: the words alone). */
export function SendingMark() {
  return (
    <span className="send-mark" role="status">
      <span className="send-ring" aria-hidden />
      <span>{L("发送中", "Sending")}</span>
      <span className="send-dots" aria-hidden><i>.</i><i>.</i><i>.</i></span>
    </span>
  );
}

