import type { AgentCall, CallPolicy } from "@/lib/calls";
import { conversationRequest } from "@/lib/conversation-timing";
import { READ_TIMEOUT_MS } from "./lib/read-timeout";
import type { DeferredWake, SkippedAutomation, Wake, WakeInput, WakeResult, WakeRuns } from "@/api";
import type { ManagedMcpServer, McpAction, McpActionResult, McpMachineStatus, McpServers, ProjectMcpSettings } from "@/lib/managedMcp";
import type { LocalConnectStatus } from "@/lib/connect";
import type { LocalBackupJob } from "@/lib/backups";
import type { UsageResponse } from "@/lib/usage";
import type { Roster } from "@/lib/coordination-stats";
import type { QuestionAnswerRequest, TaskWaiting } from "@/lib/task-waiting";
import type { ReadLaterSave, ReadLaterSaved, PageAttachment, PageAttachmentList, Page, PageChanges, PageOpen, PageRecord, PageRecordQuery, PageRecordList, PageRecordCount, PageState, Pin, Template, PinCreate, PinList, Automation, AutomationDetail, Backup, Backups, Handover, HandoverLink, HandoverRequest, HandoverResult, AutomationRequest, AutomationResponse, AutomationRun, Workflow, WorkflowApplyResponse, WorkflowCheck, WorkflowDecision, WorkflowDef, WorkflowRun, WorkflowStats, StepLog, RuntimeModel, MCPServer, ToolSkill, ToolPlugin, SuperagentState, Approval, Secret, ProjectSecretsView, ActionGrant, RunEvaluation, RunComparison, RunStatus, Agent, AuditEntry, Project, ProjectDoc, ProjectLink, Skill, Device, Machine, Member, MemberRole, Message, NoticeFeed, NoticePrefs, Overview, Peer, RuntimeAccess, Whoami, Trace, Watch, WatchList, Track, TrackList, TrackDecideRequest, Goal, GoalList, GoalStartRequest, GoalPatchRequest, ModelProvider, ModelProviderTestResponse, MachineConcurrency } from "@/api";
import { L } from "@/lib/i18n";
import { latencySend } from "@/lib/latency";

// Types mirror the App backend (cmd/myco-app) which proxies to enrolled hubs.
/** GET /app/notices: whether this computer shows notices, per workspace
 *  (an older hub keeps none) and the badge. */
export interface NoticeState {
  available: boolean;
  hubs: Record<string, { supported: boolean; badge: number; error?: string }>;
  badge: number;
}
/** The optional local browser component, without credentials or profile paths. */
export interface BrowserProfileSettings { proxy: {server: string; bypass: string[]; username: string; has_password: boolean} | null; user_agent: string; lang: string; args: string[] }
export interface BrowserProfileSettingsInput { proxy: {server: string; bypass: string[]; username: string; password?: string} | null; user_agent: string; lang: string; args: string[] }
export interface BrowserProfileRemoveInput { id: string }
export interface BrowserProfile { kind?: "agent"; id: string; name: string; running: boolean; agents: boolean; settings?: BrowserProfileSettings }
export interface BrowserRecording { id: string; profile: string; url: string; started_at: string; origin: "browser" | "page" }
export interface BrowserStatus { features?: string[]; recordings?: BrowserRecording[]; update_available?: boolean; protocol: number; version: string; installed: boolean; supported: boolean; reason?: string; browsers: string[]; machine: string; profiles: BrowserProfile[] }

export interface BrowserApproval { script_id: string; version: number; digest: string; profile: string; approved_at: string; name: string }
export interface BrowserApprovalReview { script_id: string; version: number; profile: string; profile_name: string; name: string; digest: string; urls: string[]; code: {script: string; node: string; type: string; code: string}[]; children: string[]; script: unknown; scripts: Record<string, unknown> }

export interface Hub {
  id: string;
  name: string;
  url: string;
  ok: boolean;
  error?: string;
  hub_version?: string;
  update_available?: boolean;
  /** other addresses its links can carry (a hub on this computer links with its LAN address) */
  aliases?: string[];
}

/** Voice calls: what the person chose (no keys) and whether this App can. */
export interface VoiceConfig {
  /** This computer’s dictation recognizer; empty and legacy auto mean system. */
  input_recognition?: "auto" | "doubao" | "system";
 /** Call recognition is a separate, explicit local choice; default system. */
 call_recognition?: "doubao" | "system";
  llm_base_url?: string;
  llm_model?: string;
  /** the speech service the voice speaks with (one of VoiceInfo.tts_providers) */
  tts_provider?: string;
  tts_speaker?: string;
  /** how fast it talks, -50..100 (0 = normal) */
  tts_rate?: number;
  tts_model?: string;
  tts_region?: string;
  /** words speech recognition should listen for (calls and dictation), one
   *  per line, optionally with how they are misheard: "Claude = 克劳德, cloud" */
  words?: string[];
  /** correct names in what was heard with the model, in the background (on unless false) */
  polish?: boolean;
}
/** A speech service this App can speak with: the settings page draws these. */
export interface VoiceTTSProvider {
  id: string;
  name: string;
  name_en: string;
  default_speaker?: string;
  help?: string;
  help_en?: string;
  /** the voices to choose from (another may still be typed in, like a cloned one) */
  voices?: TTSVoice[];
  /** this App holds a key for it */
  has_key: boolean;
}
/** One voice on a speech service's list. lang: zh, en, ja, … (mx = Mexican Spanish, tl = Filipino). */
export interface TTSVoice { id: string; name: string; name_en?: string; lang: string; gender: "female" | "male" }
/** How one workspace's hub stands with the voice settings kept on it. */
export interface VoiceSyncHub { id: string; name: string; state: "synced" | "unsupported" | "unreachable" }
export type VoiceState = "idle" | "listening" | "thinking" | "speaking";
export interface VoiceInfo {
  /** this App has a microphone and speaker for calls (the Mac app) */
  available: boolean;
  config: VoiceConfig;
  has_llm_key: boolean;
  has_tts_key: boolean;
  /** Independently stored recognition key; no secret value is returned. */
  has_asr_key?: boolean;
  /** Doubao synthesis key is available as a recognition fallback. */
  has_asr_fallback_key?: boolean;
  session: { on: boolean; state: VoiceState; muted: boolean; hub_id?: string; agent?: string; call_id?: string };
  /** a call can start: a microphone here, the model and the voice set up (v0.19.12+) */
  ready?: boolean;
  /** the speech services to choose from (absent before v0.19.15: Doubao alone) */
  tts_providers?: VoiceTTSProvider[];
  /** the settings (keys too) are kept on the workspaces' hubs for the person's other devices */
  share?: boolean;
  /** how each hub stood at the last look */
  sync?: VoiceSyncHub[];
}
/** One line of a call: id stays the line's own; seq orders its changes. */
export interface VoiceLine {
  seq: number;
  id: number;
  kind: "user" | "hearing" | "assistant" | "action" | "notice";
  text: string;
  interrupted?: boolean;
  /** what was heard before names in it were corrected (text is corrected) */
  corrected?: string;
  task?: { hub_id: string; id: string; agent?: string; thread_id?: string };
  at: string;
}
export interface VoiceEvents { state: VoiceState; on: boolean; muted?: boolean; seq: number; events: VoiceLine[] }

/** The workspaces of a hub's server: whether it serves several (v0.19.9+),
 *  and whether this App may make more there (it signs in as the owner of
 *  the server's default workspace). */
export interface WorkspaceState {
  supported: boolean;
  allowed: boolean;
  /** the server's own address */
  server: string;
  workspaces: { name: string; url: string; created_at: string }[];
}

/** A computer already on this hub's server, in another of its workspaces. */
export interface ServerMachine {
  hub_id: string;
  hub_name: string;
  machine_id: string;
  name: string;
  hostname?: string;
  os?: string;
  online: boolean;
  can_spawn: boolean;
}

/** An agent's chat-app bot on this computer (its details; no secrets). */
export interface IMBridge {
  name: string;
  platform: "feishu" | "lark" | "slack" | string;
  agent?: string;
  has_owner: boolean;
  /** no owner yet: "/claim <code>" sent to the bot makes the sender it */
  claim?: string;
  /** no owner, and its claim code no longer works (expired or too many wrong tries) */
  claim_expired?: boolean;
  /** It answers as the agent with the voice chats' model (front desk). */
  desk?: boolean;
  /** Its owner's own instructions for the front desk (this bot only). */
  prompt?: string;
  node?: string;
  hub?: string;
  online: boolean;
}

export interface HubOverview {
  id: string;
  name: string;
  ok: boolean;
  error?: string;
  /** the hub's version, from the App's hub list (not its overview) */
  hub_version?: string;
  overview?: Overview;
  /** who this app is on the hub (absent on hubs without members) */
  me?: Whoami;
  /** the hub has end-to-end encryption on */
  e2e?: boolean;
  /** set by the App: the hub could not be reached, and this is what it
   *  showed last (at: when; error: why it is unreachable now) */
  stale?: { at: string; error?: string };
  /** set by the App: when what this shows was last fetched (unix ms).
   *  How long a task has been quiet is only known up to then: on a poor
   *  network the answer may simply not have come through. */
  seen_at?: number;
}

/** Said on window when an agent's profile was saved from this App. */
export const AGENT_UPDATED = "myco-agent-updated";
export interface AgentUpdated { hubId: string; agent: Agent }
/** Said on window when a project was changed from this App (made, edited,
 *  a member added or taken out): the project as the hub returned it, so
 *  every list shows it at once instead of at the next refresh. */
export const PROJECT_UPDATED = "myco-project-updated";
export interface ProjectUpdated { hubId: string; project: Project }
async function announced(hubId: string, made: Promise<Project>): Promise<Project> {
  const project = await made;
  if (project && typeof project === "object" && project.name) {
    window.dispatchEvent(new CustomEvent<ProjectUpdated>(PROJECT_UPDATED, { detail: { hubId, project } }));
  }
  return project;
}

export interface AppOverview {
  generated_at: string;
  hubs: HubOverview[];
}

export interface NewHub { name: string; url: string; token: string }
/** A console link (`https://host/c/myco_console_…`) added to the App. */
export interface NewHubLink { name?: string; link: string }
export interface PendingLink { link: string }
/** What deleting a machine removes: the machine and the nodes on it. */
export interface MachineRemoval {
  machine: Machine;
  /** node names (display names are resolved by the App) */
  removed: string[];
  dry_run: boolean;
}
export interface ProfileInput {
  display_name?: string; description?: string;
  /** "" (the default face), "look:..." or a picture as a data: URL */
  avatar?: string;
}

/** CLIs that a machine can be asked to start a new session with. */
/** An agent CLI to start a session with, or "exec": a shell node that runs the commands it is sent. */
export type SpawnCli = "claude" | "codex" | "pi" | "kiro" | "cursor" | "gemini" | "opencode" | "exec"
  | "qoder" | "qwen" | "kimi" | "goose" | "copilot" | "auggie" | "codebuddy" | "kilo" | "cline" | "grok" | "antigravity" | "atomcode";
/** The App's form for a model provider (i115): the key only when it is new or changes. */
export interface ModelProviderInput {
  name: string;
  vendor: string;
  anthropic_base?: string;
  openai_base?: string;
  small_model?: string;
  api_key?: string;
}

export interface SpawnInput {
  cli: SpawnCli;
  /** Directory on that machine; `~/...` is that machine's home directory. */
  dir: string;
  name?: string;
  description?: string;
  model?: string;
  access?: RuntimeAccess;
  /** A shell node's allowed senders (cli "exec"): agents that may send it commands. */
  allow_from?: string[];
  /** one of the member's model providers (i115): sealed for that computer by this App */
  provider?: string;
  /** copy this session (same CLI, on that machine) instead of starting an empty one */
  fork_from?: string;
  display_name?: string;
}
/** What a computer allows and has, as its machine node says
 *  (GET /app/hubs/{id}/machines/{mid}/info; "too_old" from an older myco). */
/** GET /app/local/concurrency. */
export interface LocalConcurrency {
  /** runner.max_concurrent in machine.yaml (0: not set) */
  setting: number;
  /** what the runner running here does; null when none says it follows the
   *  setting (none running, or one older than it: restart it) */
  runner: MachineConcurrency | null;
  default: number;
  ceiling: number;
  /** this computer joined a workspace (the setting can be written) */
  joined: boolean;
}

export interface MachineInfo {
  /** folders sessions may start in, as written there ("~/code/x"); ["~"]: anywhere in its home */
  dirs: string[];
  /** where a new conversation's folder goes when none is given ("~/myco") */
  new_dir: string;
  /** the highest access a session there may get */
  max_access: RuntimeAccess;
  /** how many agent CLIs it runs at once (machines newer than v0.23.9) */
  concurrency?: MachineConcurrency;
  ais: MachineAI[];
  sessions: MachineSession[];
  /** its home directory (what "~" stands for there) */
  home?: string;
  /** which Linux it is, and whether under WSL (newer machines, Linux only) */
  system?: MachineSystem;
}
/** What a Linux computer says of its distribution (os-release). */
export interface MachineSystem {
  id?: string;
  id_like?: string;
  name?: string;
  version?: string;
  wsl?: boolean;
}
/** The end of a computer's background runner log (owner only, secrets
 *  masked there): its 控制台. */
export interface MachineLog {
  /** where it is there, "~" for its home */
  path: string;
  /** its last lines, oldest first (at most 400) */
  lines: string[];
  /** the whole file's size in bytes */
  size: number;
  /** it has more before these lines */
  truncated?: boolean;
  /** when it was read there */
  at: string;
}
/** What a computer shows of its files (owner only, read-only): a folder's
 *  entries or a file's text, inside the folders sessions may start in. */
export interface MachineFiles {
  /** as resolved there, "~" for its home */
  path: string;
  /** the folders it shows, as written there */
  roots: string[];
  entries?: MachineFileEntry[];
  /** more than 500 entries: the rest left out */
  more?: boolean;
  file?: MachineFileContent;
  /** with thumbs: its pictures' thumbnails, by name */
  thumbs?: Record<string, MachineImage>;
}
export interface MachineFileEntry {
  name: string;
  dir?: boolean;
  link?: boolean;
  size: number;
  modified: string;
}
export interface MachineFileContent {
  size: number;
  modified: string;
  /** up to 100 KB of it */
  text?: string;
  truncated?: boolean;
  /** not text: no contents */
  binary?: boolean;
  /** a picture's preview (newer computers), scaled down to travel */
  image?: MachineImage;
}
/** Installing an AI on a computer: running, done, failed, or none (never
 *  started); output is the last lines it printed. */
export interface MachineAIInstall {
  cli: string;
  state: "running" | "done" | "failed" | "none";
  command?: string;
  output?: string;
  error?: string;
  started_at?: string;
  finished_at?: string;
}
/** A picture as a computer sends it: base64 data; width and height are
 *  the original's. */
export interface MachineImage {
  type: string;
  data: string;
  width?: number;
  height?: number;
}
export interface MachineAI {
  cli: string;
  name: string;
  /** missing | signed_out | ready | unknown */
  state: string;
  version?: string;
  /** commands to run on that computer */
  install?: string;
  login?: string;
  /** the models it offers there (Codex from v0.21.1; Claude Code and
   *  OpenCode from v0.25.15); absent: not known, any name may work */
  models?: RuntimeModel[];
  mcp?: MCPServer[];
  skills?: ToolSkill[];
  plugins?: ToolPlugin[];
  tool_warnings?: string[];
}
export interface MachineSession {
  cli: "claude" | "codex";
  session_id: string;
  workdir: string;
  last_active: string;
  title?: string;
  /** the agent it already is in this workspace */
  joined?: string;
  joined_elsewhere?: boolean;
  /** a program ran it (claude -p, codex exec, myco), not a person */
  auto?: boolean;
}
export interface SpawnResult {
  /** the new node's name */
  agent: string;
  session_id: string;
  cli: string;
  workdir: string;
  access: RuntimeAccess;
  /** the effort set for it, when one was asked for (computers from v0.25.15) */
  effort?: string;
  /** The new session's first reply. */
  reply: string;
}
export interface JoinLinkInput {
  uses?: number; expires_hours?: number;
  /** the computer that runs the command also lets agents open terminals on it
   *  (myco machine join --allow-shell): running it there is that computer's consent */
  allow_shell?: boolean;
  /** a shell-node link: the folder the command is run in becomes a computer
   *  (exec node) that these agents may send commands to */
  shell_node?: boolean;
  allow_from?: string[];
  /** the agent that joins through it becomes your superagent (hubs from v0.21.5) */
  superagent?: boolean;
}
export interface JoinLink {
  join_url: string;
  command: string;
  /** the same for Windows PowerShell (newer App backends) */
  ps_command?: string;
  /** the command also lets that computer run terminals (?shell=1) */
  allow_shell?: boolean;
  /** the hub's join script ends with the agent's last step, and
   *  join_url + "/" + project joins that project too (older hubs: absent) */
  agent_guide?: boolean;
}

/** A Claude Code or Codex session on this computer, found from its transcript. */
export interface LocalSession {
  cli: "claude" | "codex";
  session_id: string;
  workdir: string;
  last_active: string;
  /** The session's first request, shortened; may be empty. */
  title?: string;
  /** Set when this session is already an agent somewhere (the first one). */
  joined?: { agent: string; hub: string; hub_name?: string };
  /** Every workspace it joined (one session can be an agent of several). */
  joined_all?: { agent: string; hub: string; hub_name?: string }[];
  /** a program ran it (claude -p, codex exec, myco), not a person */
  auto?: boolean;
}
export interface ImportConversation {
  id: string; source: string; title: string; provider: string; harness?: string;
  session_id?: string; workdir?: string; last_active: string; unsupported?: string; forkable: boolean;
}
export interface ImportSource { source: string; path: string; unsupported?: string }
export interface LocalJoinInput {
  import_source?: string;
  import_id?: string;
  cli: string;
  session_id: string;
  workdir: string;
  display_name?: string;
  /** join a copy of the session (default in the app): the original stays the user's */
  fork?: boolean;
}
export interface LocalJoinResult {
  agent: string;
  created: boolean;
  /** "running" when this computer's runner serves the new agent. */
  runner: string;
}

/** One console conversation: a thread with an agent, newest activity first. */
export interface Conversation {
  thread_id: string;
  agent?: string;
  updated_at: string;
  first: Message;
  last: Message;
  messages: number;
}
export interface ConversationQuery { agent?: string; q?: string; before?: number }
/** One row of the recent list: a thread, or an agent's exchange with a shell node. */
export interface RecentItem {
  kind: "thread" | "pair";
  thread_id: string;
  /** pair: the agent (or console) and the shell node */
  other?: string;
  node?: string;
  participants: string[];
  updated_at: string;
  messages: number;
  first: Message;
  last: Message;
  task?: Message;
  answer?: Message;
  /** the newest task not finished yet: can be older than task (one stuck
   *  behind a newer task that finished). Hubs before v0.18.40 leave it out. */
  open?: Message;
  /** with q: the newest message whose body contains it (a search opens
   *  there). Absent when only a name matched; hubs before v0.25.22 leave it out. */
  match?: Message;
  /** queued | held | working | done | failed, or "" without a task */
  state?: "queued" | "held" | "working" | "done" | "failed" | "";
  /** the project the thread belongs to */
  project?: string;
}
/** How the App reaches out: the environment's proxy, none, or one set here. */
export interface ProxySetting {
  mode: "system" | "none" | "manual";
  type?: "http" | "https" | "socks5";
  host?: string;
  port?: number;
  user?: string;
  /** a password is kept in the keychain (never sent back) */
  has_password?: boolean;
}
export type ProxyInput = Omit<ProxySetting, "has_password"> & { password?: string; clear_password?: boolean };
export interface RecentQuery {
  scope?: "mine"; label?: string; q?: string; before?: number; project?: string;
  /** "pair": one row per pair of parties (hubs before v0.18.28 list threads) */
  group?: "pair";
  /** with group "pair": "me" keeps the pairs you are in, "others" the rest */
  side?: "me" | "others";
}
/** fallback: the hub predates the recent list; use its conversations. */
export interface RecentList { items: RecentItem[]; more: boolean; fallback?: boolean }
export interface SendMessageInput {
  idempotency_key?: string;
  to: string;
  body: string;
  /** Omit to start a new conversation. */
  thread_id?: string;
  /** Deliver after this task ends (v0.19.2). */
  after?: string;
  type?: string;
  /** Puts a new conversation in a project. */
  project?: string;
  /** files uploaded with uploadAttachment, sent with the message */
  attachments?: string[];
}

/** How the App window is hosted: native macOS shell or a plain browser. */
export type Shell = "mac" | "browser";
export interface AppInfo {
  version: string; shell: Shell;
  /** the desktop app does speech to text (POST app/dictation) */
  dictation?: boolean;
  /** the desktop app asks for a face's picture with its own panel (macOS) */
  pick_image?: boolean;
  /** the desktop app opens links in the default browser (POST /app/open-url) */
  open_url?: boolean;
  /** the desktop app puts its window in full screen (PUT /app/window/fullscreen) */
  fullscreen?: boolean;
  /** the desktop app opens a page in a window of its own (POST app/hubs/{id}/pages/{pid}/window) */
  page_windows?: boolean;
  /** the desktop app installs a page as an app (a launcher; macOS) */
  install_apps?: boolean;
}
/** A page installed as an app on this computer. */
export interface InstalledApp { hub: string; page: string; name: string; path: string; at: number }
/** Everything the boot probe needs to decide the mode and lay out the shell. */
export interface AppBootstrap { hubs: Hub[]; info: AppInfo }

/** The myco CLI installed on this machine. */
export interface MycoInstall { path: string; version: string }
/** A Hub running on this machine (started from the App). */
export interface LocalHub {
  /** The name `myco hub up --name` gave it; "" is the default one. Absent on
   *  older backends, which know a single local hub. */
  name?: string;
  running: boolean;
  local_url: string;
  public_url?: string;
  version?: string;
  /** Whether it is already in the App's hub list. */
  added: boolean;
}
export interface LocalTool { path: string }
export interface LocalTools { cloudflared: LocalTool | null; tailscale: LocalTool | null }
/** An agent CLI on this computer (GET /app/local/agents). */
export interface LocalAgent {
  cli: string;
  name: string;
  /** missing, signed_out, ready, or unknown (installed; sign-in not visible without spending quota) */
  state: "missing" | "signed_out" | "ready" | "unknown";
  path?: string;
  version?: string;
  install: string;
  install_mirror?: string;
  login: string;
  /** a program the install command needs ("npm") */
  needs?: string;
}

export interface LocalState {
  myco: MycoInstall | null;
  /** The default hub on this computer (older backends have only this one). */
  hub: LocalHub | null;
  /** Every hub on this computer (v0.19.4+); fall back to `hub` when absent. */
  hubs?: LocalHub[];
  tools: LocalTools;
  device: string;
  /** This computer's host name, as its runners report it for their machine. */
  hostname?: string;
  /** This computer's machine names, one per hub it joined. */
  machines?: string[];
  /** this computer's machine nodes, one per workspace it joined: name exactly which computer is this one */
  machine_nodes?: string[];
  /** This computer allows shell nodes and full-access sessions (spawn.max_access: full). */
  shell_allowed?: boolean;
  /** this computer's own IP addresses (LAN, Tailscale…), loopback left out */
  addrs?: string[];
}
export type LocalTunnel = "cloudflare" | "tailscale" | "none" | "connect";
export interface StartLocalHubInput { tunnel: LocalTunnel; hostname?: string; /** Another hub on this computer (`myco hub up --name`); omit for the default one. */ name?: string;
  /** what to call it in the App, in the App's language (newer consoles; older ones name the first "我的工作区") */
  display?: string }
export interface StartLocalHubResult {
  hub: Hub;
  public_url: string;
  join_url?: string;
  warnings: string[];
}

/** myco.os: the capabilities there are, and which work on this computer. */
export interface OsList {
  os: string;
  arch: string;
  caps: { name: string; job?: boolean; about: string; available: boolean; missing?: string }[];
}
/** The page that uses them (for the App's log). */
export interface OsPage { hub: string; id: string; name: string }
/** A page asking for a group of the computer's capabilities the person has not allowed (consent_required). */
export interface CredentialDescriptor {name:string;origin:string;authentication:"bearer"|"token"|"private-token";paths:{path:string;prefix?:boolean}[]}
export interface CredentialConfirmation extends CredentialDescriptor {confirmation:string;private_network:boolean;verified:boolean;sources:{id:string;cli:string;host:string;login:string;origin:string;base_path:string}[]}

export interface OsConsent { group: string; host?: string; declared: boolean; once_only: boolean }
export type OsAnswer = "once" | "always" | "deny";
/** What the person allowed a page: always (kept), once (this run), denied, and hosts beyond its declared ones. */
export interface OsGrantRow { hub: string; page: string; name?: string; always?: string[]; once?: string[]; denied?: string[]; hosts?: string[] }
/** What a job (fs.scan, exec.spawn) sent since the last read, and its end. */
export interface OsBatch {
  events: { n: number; type: string; data?: unknown }[] | null;
  next: number;
  dropped?: boolean;
  done: boolean;
  value?: unknown;
  error?: { code: string; message: string };
}

/** An error returned by the App backend or a hub (same shape as the hub API). */
export class ApiError extends Error {
  error_node?: string;
  status: number;
  /** what a conflict answers with (a page's latest state) */
  latest?: unknown;
  /** consent_required: what to ask the person for (myco.os) */
  consent?: OsConsent;
  code?: string;
  suggestion?: string;
  /** Safe operation diagnostic or recovery reason, when available. */
  reason?: string;
  /** The request's id (X-Request-Id): the same in the App backend's and
   *  the hub's logs, to find this request there. */
  requestId?: string;
  /** How long the App waited for it, in milliseconds: next to the hub's
   *  logged time for the same id, it shows where the time went. */
  elapsedMs?: number;
  constructor(message: string, status: number, code?: string, suggestion?: string) {
    super(message);
    this.name = "ApiError";
    this.status = status;
    this.code = code;
    this.suggestion = suggestion;
  }
}

/** The hub could not be reached or answered too slowly: a later try may
 *  well work, and the raw text ("context deadline exceeded") means nothing
 *  to a person. */
export function isTransient(e: unknown): boolean {
  if (e instanceof ApiError) {
    if (e.code === "unavailable" || e.code === "timeout") return true;
    // A timeout or a dropped connection, whatever code the console put on
    // it ("context deadline exceeded" under "internal", say).
    if (/deadline exceeded|timed? ?out|connection (refused|reset)|no such host|\bEOF\b/i.test(e.message)) return true;
    // An error with a code of its own (fork_failed, say) is that error,
    // whatever the status: not a hub that is down or slow.
    if (e.code) return false;
    if (e.status === 502 || e.status === 503 || e.status === 504) return true;
    return /deadline exceeded|timed? ?out|connection (refused|reset)|no such host|EOF/i.test(e.message);
  }
  return e instanceof TypeError; // fetch itself failed
}

/** The hub is older than the app and lacks this feature: it answers an
 *  unknown path with 404 ("no route for …", or Go's plain "404 page not
 *  found") or 405. A real "agent x not found" is not this. */
/** A workspace's backups with the copies on this computer. */
export interface BackupsView extends Backups { local: Backup[]; dir: string; auto: boolean; job?: LocalBackupJob }

export function isOldHub(e: unknown): boolean {
  if (!(e instanceof ApiError)) return false;
  if (e.status === 405) return true;
  return e.status === 404 && /no route for|404 page not found|^HTTP 404$/i.test(e.message);
}

/** A hub's status error (raw text from the App backend) for people. The
 *  raw text stays available as a tooltip. */
export function hubErrorText(raw?: string): string {
  if (!raw) return L("App 无法连接这个 Hub。", "The app can’t connect to this Hub.");
  if (/keychain|token|unauthori|permission|revoked/i.test(raw)) {
    return L("这台设备在这个 Hub 上的凭据失效了，到「设置 → Hub」重新添加。", "This device's credentials for this hub no longer work. Add the hub again in Settings → Hubs.");
  }
  return L("暂时连不上这个 Hub，或者它响应太慢。会自动重试。", "Can't reach this hub right now, or it is answering too slowly. It retries by itself.");
}

export function errorMessage(e: unknown): string {
  if (e instanceof ApiError) return e.message;
  return e instanceof Error ? e.message : String(e);
}

export function errorSuggestion(e: unknown): string | undefined {
  return e instanceof ApiError ? e.suggestion : undefined;
}

/** A host in the SSH config, as ssh -G resolves it. */
export interface SSHHost { name: string; user?: string; host: string; port?: number; jump?: string; connected?: string }
export interface WSLDistro { name: string; default?: boolean; running?: boolean; version?: number; connected?: string }
export interface RemoteRoute { via: "ssh" | "wsl"; target: string; port?: number }
/** Why reaching or setting up a computer failed, and what to try in a terminal. */
export interface RemoteError { code: string; message: string; command?: string }
/** What a check-up found on a computer (found: myco, myco_path, service, since, linger, running, proxy, no_proxy, os). */
export interface Diagnosis {
  route: RemoteRoute;
  found: Record<string, string>;
  hubs: { url: string; mine?: boolean; direct?: string; proxy?: string }[];
  log?: string[];
}
/** How Claude Code signs in for agents this computer starts (names and hosts only, never keys). */
export interface ClaudeAuth {
  account: "ready" | "signed_out" | "unknown" | "missing";
  cc_switch: { ref: string; id: string; name: string; host?: string; current?: boolean }[];
  shell?: string[];
  shell_host?: string;
  using: string;
  using_name?: string;
}
export interface ConnectStep { key: "login" | "install" | "online" | "add"; state: "pending" | "running" | "done" | "failed"; detail?: string }
export interface ConnectJob {
  id: string;
  hub: string;
  route: RemoteRoute;
  steps: ConnectStep[];
  found?: Record<string, string>;
  log?: string[];
  error?: RemoteError;
  machine_id?: string;
  /** setting up a workspace: its id in this App once added */
  hub_id?: string;
  done: boolean;
}

/** A request id: 16 hex digits. */
function newRequestId(): string {
  const b = new Uint8Array(8);
  crypto.getRandomValues(b);
  return [...b].map((x) => x.toString(16).padStart(2, "0")).join("");
}

/** Workspaces removed from this App, and when. Nothing asks one again
 *  afterwards (a poll already scheduled, a view on its way out): the
 *  request fails here, as the hub would answer it (404), without going
 *  out. An overview asked for after the removal that lists it again (it
 *  was added back) lifts this. */
const removedHubs = new Map<string, number>();
export function markHubRemoved(hubId: string) {
  removedHubs.set(hubId, Date.now());
}
function removedHubOf(path: string): string | undefined {
  const m = /^app\/hubs\/([^/?#]+)/.exec(path);
  const id = m ? decodeURIComponent(m[1]) : "";
  return id && removedHubs.has(id) ? id : undefined;
}

async function request<T>(method: string, path: string, body?: unknown, signal?: AbortSignal, timeoutMs?: number, extraHeaders?: Record<string, string>): Promise<T> {
  const gone = removedHubOf(path);
  if (gone) throw new ApiError(L("这个工作区已经从 App 里移除了", "This workspace was removed from the App"), 404, "not_found");
  const headers: Record<string, string> = { Accept: "application/json", ...extraHeaders };
  const raw = body instanceof Blob;
  if (body !== undefined) headers["Content-Type"] = raw ? (body.type || "application/octet-stream") : "application/json";
  // One id per request, made here and sent on (the backend passes it to
  // the hub): an error names it, also one that never got an answer.
  const requestId = headers["X-Request-Id"] || newRequestId();
  headers["X-Request-Id"] = requestId;
  const started = performance.now();
  const took = () => Math.round(performance.now() - started);
  const limit = timeoutMs ?? (method === "GET" ? READ_TIMEOUT_MS : 0);
  // (by hand, not AbortSignal.any: older Mac web views lack it)
  const ctl = limit > 0 ? new AbortController() : null;
  let timedOut = false;
  const timer = ctl ? window.setTimeout(() => { timedOut = true; ctl.abort(); }, limit) : 0;
  const onAbort = () => ctl?.abort();
  if (ctl && signal) {
    if (signal.aborted) ctl.abort();
    else signal.addEventListener("abort", onAbort, { once: true });
  }
  let r: Response;
  let text: string;
  let headersAt = started, bodyAt = started;
  try {
    r = await fetch(path, {
      method,
      credentials: "same-origin",
      headers,
      body: body === undefined ? undefined : raw ? body : JSON.stringify(body),
      signal: ctl ? ctl.signal : signal,
    });
    headersAt = performance.now();
    text = await r.text();
    bodyAt = performance.now();
  } catch (e) {
    const failedAt = performance.now();
    conversationRequest(path, requestId, started, headersAt === started ? failedAt : headersAt, failedAt, failedAt, 0);
    if (timedOut) throw Object.assign(new ApiError(L("等了太久没有回应", "No answer in time"), 0, "timeout"), { requestId, elapsedMs: took() });
    if (e instanceof Error && !(e instanceof DOMException && e.name === "AbortError")) Object.assign(e, { requestId, elapsedMs: took() });
    throw e;
  } finally {
    if (ctl) { window.clearTimeout(timer); signal?.removeEventListener("abort", onAbort); }
  }
  let data: unknown = null;
  try { data = text ? JSON.parse(text) : null; } catch { /* non-JSON */ }
  conversationRequest(path, requestId, started, headersAt, bodyAt, performance.now(), r.status);
  if (!r.ok) {
    const e = (data ?? {}) as { error?: string; message?: string; suggestion?: string; latest?: unknown; reason?: string; error_node?: string; group?: string; host?: string; declared?: boolean; once_only?: boolean };
    // A gateway's own page (no JSON) still says why: keep its first words for 详细信息.
    const page = data === null && r.status >= 500 ? text.replace(/<[^>]*>/g, " ").replace(/\s+/g, " ").trim().slice(0, 300) : "";
    throw Object.assign(new ApiError(e.message || page || `HTTP ${r.status}`, r.status, typeof e.error === "string" ? e.error : undefined, e.suggestion), { requestId: r.headers.get("X-Request-Id") || requestId, elapsedMs: took() }, e.latest ? { latest: e.latest } : {}, typeof e.reason === "string" ? { reason: e.reason } : {}, typeof e.error_node === "string" ? { error_node: e.error_node } : {},
      e.error === "consent_required" && e.group ? { consent: { group: e.group, host: e.host || undefined, declared: !!e.declared, once_only: !!e.once_only } } : {});
  }
  return data as T;
}

const enc = encodeURIComponent;

async function probeAppInfo(): Promise<AppInfo> {
  try {
    const r = await fetch("app/info", { credentials: "same-origin", headers: { Accept: "application/json" } });
    if (!r.ok) return { version: "", shell: "browser" };
    const d = (await r.json()) as Partial<AppInfo> | null;
    return { version: typeof d?.version === "string" ? d.version : "", shell: d?.shell === "mac" ? "mac" : "browser" };
  } catch {
    return { version: "", shell: "browser" };
  }
}

/**
 * Probe for App mode. Returns the hub list when the App backend answers 200;
 * otherwise null, which means "plain `myco ui`" and the existing UI is used.
 */
import { hydrate } from "@/lib/memo";

export async function probeAppMode(): Promise<AppBootstrap | null> {
  try {
    const r = await fetch("app/hubs", { credentials: "same-origin", headers: { Accept: "application/json" } });
    if (!r.ok) return null;
    const data: unknown = await r.json();
    if (!Array.isArray(data)) return null;
    // The App: what the pages showed last time, before the first one draws.
    const [info] = await Promise.all([probeAppInfo(), hydrate()]);
    return { hubs: data as Hub[], info };
  } catch {
    return null;
  }
}

/** GET /app/update: the app's own version against the latest release. */
export interface AppUpdate {
  current: string;
  latest?: string;
  available: boolean;
  can_install: boolean;
  reason?: string;
  error?: string;
  /** Where latest was found (github_api, github_download, github_page, mirror). */
  source?: string;
  /** Only the mirror answered: a newer release may exist ("up to date" is not known). */
  unconfirmed?: boolean;
  /** latest is older than this app: the mirror lags (never a downgrade). */
  source_behind?: boolean;
}

export interface LocalUpgrade {
 cli?: { id?: string; state: "running" | "succeeded" | "failed"; target?: string; at: string; result?: unknown; error?: string };
 installed?: string;
 runner?: { pid: number; version: string; instance: string; at: string; request_id?: string; state?: string; error?: string };
 restart?: { id: string; target: string; requested_at: string; deadline: string };
 pending: boolean; expired: boolean; unsupported: boolean; error?: string;
}

/** GET /app/cache/stats: the saved page data. */
export interface CacheStats { enabled: boolean; entries: number; bytes: number }

function mcpPath(hub: string, project?: string) {
  const base = `app/hubs/${enc(hub)}`;
  if (project) return `${base}/projects/${enc(project)}/mcp`;
  return `${base}/mcp/servers`;
}

function machineMcpPath(hub: string, machine: string) {
  return `app/hubs/${enc(hub)}/machines/${enc(machine)}/mcp`;
}

export const appApi = {
  mcpServers: (hub: string, signal?: AbortSignal) =>
    request<McpServers>("GET", mcpPath(hub), undefined, signal),
  putMcpServer: (hub: string, server: ManagedMcpServer) =>
    request<McpServers>("PUT", mcpPath(hub), server),
  projectMcp: (hub: string, project: string, signal?: AbortSignal) =>
    request<ProjectMcpSettings>("GET", mcpPath(hub, project), undefined, signal),
  putProjectMcp: (hub: string, project: string, settings: ProjectMcpSettings) =>
    request<ProjectMcpSettings>("PUT", mcpPath(hub, project), settings),
  machineMcp: (hub: string, machine: string, signal?: AbortSignal) =>
    request<McpMachineStatus>("GET", machineMcpPath(hub, machine), undefined, signal),
  machineMcpAction: (hub: string, machine: string, action: McpAction) =>
    request<McpActionResult>("POST", machineMcpPath(hub, machine), action, undefined, 65_000),
  setLocalMcpKey: (hub: string, machine: string, input: { name: string; project?: string; header_value?: string; env_values?: Record<string, string>; client_secret?: string }) =>
    request<void>("POST", `${machineMcpPath(hub, machine)}/key`, input),

  usage: (hubId: string, range: { from: string; to: string; project?: string }, signal?: AbortSignal) => {
    const query = new URLSearchParams({ from: range.from, to: range.to });
    if (range.project) query.set("project", range.project);
    return request<UsageResponse>("GET", `app/hubs/${enc(hubId)}/usage?${query}`, undefined, signal);
  },
  cacheStats: () => request<CacheStats>("GET", "app/cache/stats"),
  info: () => request<AppInfo>("GET", "app/info"),
  /** Speech to text in lang (desktop app): "system" types into the focused
   *  field itself; "listen" has text to ask for (dictationState). */
  startDictation: (lang: string, signal?: AbortSignal) => request<{ mode: "system" | "listen"; id?: string }>("POST", "app/dictation", { lang }, signal),
  /** What a listening heard after seq (waits a few seconds for more). */
  dictationState: (id: string, seq: number) =>
    request<{ seq: number; text: string; final?: boolean; done?: boolean; error?: string; notice?: string;
      /** a correction of names is under way; corrected is the last one */
      polishing?: boolean; corrected?: { from: string; to: string } }>("GET", `app/dictation/${enc(id)}?seq=${seq}`),
  stopDictation: (id: string) => request<void>("DELETE", `app/dictation/${enc(id)}`),
  // Translating messages (console translate.go): keys stay in the keychain.
  /** Messages taken out of your own view (删除), kept on the workspace. */
  hiddenMessages: (hubId: string) => request<{ ids: string[] }>("GET", `app/hubs/${enc(hubId)}/hidden`),
  updateHidden: (hubId: string, u: { hide?: string[]; show?: string[] }) => request<{ ids: string[] }>("POST", `app/hubs/${enc(hubId)}/hidden`, u),
  pickImage: () => request<{ cancelled?: boolean; name?: string; type?: string; data?: string }>("POST", "app/pick-image"),
  openUrl: (url: string) => request<{ ok: boolean }>("POST", "app/open-url", { url }),
  /** the App's network proxy (Settings › 代理) */
  proxy: () => request<ProxySetting>("GET", "app/proxy"),
  putProxy: (p: ProxyInput) => request<ProxySetting>("PUT", "app/proxy", p),
  testProxy: (p: ProxyInput & { url?: string }) => request<{ ok: boolean; ms?: number; reason?: string; error?: string }>("POST", "app/proxy/test", p),
  translate: (text: string, to: import("@/lib/i18n").Lang) => request<{ text: string; provider: string }>("POST", "app/translate", { text, to }),
  translateConfig: () => request<TranslateConfig>("GET", "app/translate/config"),
  putTranslateConfig: (c: { provider: string; base_url?: string; model?: string; key?: string; clear_key?: boolean }) =>
    request<TranslateConfig>("PUT", "app/translate/config", c),
  localUpgrade: (signal?: AbortSignal) => request<LocalUpgrade>("GET", "app/local/upgrade", undefined, signal),
 retryLocalUpgrade: () => request<LocalUpgrade>("POST", "app/local/upgrade"),
 restartLocalWhenIdle: () => request<LocalUpgrade>("POST", "app/local/upgrade/restart"),
 update: () => request<AppUpdate>("GET", "app/update"),
  /** Downloads and installs the latest app, then the app reopens itself. */
  installUpdate: () => request<{ installed: string; relaunching: boolean }>("POST", "app/update"),
  hubs: (signal?: AbortSignal) => request<Hub[]>("GET", "app/hubs", undefined, signal),
  addHub: (input: NewHub) => request<Hub>("POST", "app/hubs", input),
  /** Adds a hub from the App link printed by the hub installer. */
  addHubByLink: (input: NewHubLink) => request<Hub>("POST", "app/hubs", input),
  /** A console link the App was opened with, consumed once. */
  pendingLink: (signal?: AbortSignal) => request<PendingLink>("GET", "app/pending-link", undefined, signal),
  removeHub: (id: string) => request<void>("DELETE", `app/hubs/${enc(id)}`),
  overview: async (signal?: AbortSignal) => {
    const asked = Date.now();
    const ov = await request<AppOverview>("GET", "app/overview", undefined, signal);
    // (listed by an overview asked for after its removal: added back)
    for (const h of ov.hubs || []) if ((removedHubs.get(h.id) ?? Infinity) < asked) removedHubs.delete(h.id);
    return ov;
  },
  /** A thread; with since (unix ms), only what changed after it. since in
   *  the answer says the hub did that (hubs from v0.18.35); without it the
   *  messages are the whole thread. */
  thread: (hubId: string, threadId: string, since?: number, signal?: AbortSignal) =>
    request<{ messages: Message[]; since?: number }>("GET", `app/hubs/${enc(hubId)}/threads/${enc(threadId)}${since ? `?updated_since=${since}` : ""}`, undefined, signal),
  /** Metadata only; the Hub decides which project actions wait on this person. */
  taskWaiting: (hubId: string, project: string, forWhom?: string, limit = 100, signal?: AbortSignal) => {
    const q = new URLSearchParams({ project, limit: String(limit) });
    if (forWhom) q.set("for", forWhom);
    return request<TaskWaiting>("GET", `app/hubs/${enc(hubId)}/tasks/waiting?${q}`, undefined, signal);
  },
  /** A waiting item may predate the recent approvals window. */
  approval: (hubId: string, id: string, signal?: AbortSignal) =>
    request<Approval>("GET", `app/hubs/${enc(hubId)}/approvals/${enc(id)}`, undefined, signal),
  /** The hub's settings (end-to-end encryption); the owner may change them. */
  hubSettings: (hubId: string) => request<{ e2e: boolean }>("GET", `app/hubs/${enc(hubId)}/settings`),
  setHubSettings: (hubId: string, input: { e2e: boolean }) => request<{ e2e: boolean }>("PUT", `app/hubs/${enc(hubId)}/settings`, input),
  /** The nodes a node exchanged messages with (not the console), most recent first. */
  peers: (hubId: string, name: string) =>
    request<{ peers: Peer[] }>("GET", `app/hubs/${enc(hubId)}/agents/${enc(name)}/peers`),
  /** Messages between two nodes, newest first; before (unix ms) pages back. */
  /** Messages between a and b, newest first (before pages back); with since
   *  (unix ms), only what changed after it, oldest change first, when the
   *  answer's since says so (hubs from v0.18.35). */
  /** limit: messages per page (the hub's default is 50, at most 200). */
  exchanges: (hubId: string, a: string, b: string, before?: number, since?: number, limit?: number) =>
    request<{ messages: Message[]; more: boolean; since?: number; deferred_wakes?: DeferredWake[]; skipped_automations?: SkippedAutomation[] }>("GET", `app/hubs/${enc(hubId)}/exchanges?a=${enc(a)}&b=${enc(b)}${before ? `&before=${before}` : ""}${since ? `&updated_since=${since}` : ""}${limit ? `&limit=${limit}` : ""}`),
  /** Removes (or, with dry_run, lists) nodes offline for offline_days or more that you may manage. */
  cleanup: (hubId: string, offlineDays: number, dryRun: boolean) =>
    request<{ agents: Agent[]; removed: boolean; dry_run?: boolean }>("POST", `app/hubs/${enc(hubId)}/agents/cleanup`, { offline_days: offlineDays, dry_run: dryRun }),

  /** Claude Code / Codex sessions on this computer, newest first. */
  importSources: () => request<{ sources: ImportSource[] }>("GET", "app/local/import-sources"),
  importSessions: (source: string) => request<{ conversations: ImportConversation[] }>("GET", `app/local/import-sessions?from=${encodeURIComponent(source)}`),
  localSessions: () => request<{ sessions: LocalSession[] }>("GET", "app/local/sessions"),
  /** Makes one of those sessions an agent of the hub. */
  localJoin: (hubId: string, input: LocalJoinInput) =>
    request<LocalJoinResult>("POST", `app/hubs/${enc(hubId)}/local-join`, input),

  conversations: (hubId: string, query: ConversationQuery = {}) => {
    const q = new URLSearchParams();
    if (query.agent) q.set("agent", query.agent);
    if (query.q) q.set("q", query.q);
    if (query.before) q.set("before", String(query.before));
    const qs = q.toString();
    return request<{ conversations: Conversation[] }>(
      "GET", `app/hubs/${enc(hubId)}/conversations${qs ? `?${qs}` : ""}`,
    );
  },
  /** The recent list: threads and shell-node exchanges the caller may read. */
  recent: (hubId: string, query: RecentQuery = {}) => {
    const q = new URLSearchParams();
    if (query.scope) q.set("scope", query.scope);
    if (query.label && query.label !== "all") q.set("label", query.label);
    if (query.q) q.set("q", query.q);
    if (query.before) q.set("before", String(query.before));
    if (query.project) q.set("project", query.project);
    if (query.group) q.set("group", query.group);
    if (query.side) q.set("side", query.side);
    const qs = q.toString();
    return request<RecentList>("GET", `app/hubs/${enc(hubId)}/recent${qs ? `?${qs}` : ""}`).then((result) => ({
      ...result,
      items: result.items.map((item): RecentItem =>
        (item.open || item.task)?.status === "held" ? { ...item, state: "held" } : item),
    }));
  },
  /** Sends a task from this console; without thread_id it starts a conversation. */
  sendMessage: (hubId: string, input: SendMessageInput) =>
    latencySend(hubId, performance.now(), request<Message>("POST", `app/hubs/${enc(hubId)}/messages`, input)),
  /** Uploads a file to attach to the next message (as yours; sealed when the
   *  workspace encrypts). Older workspaces answer not_found. */
  uploadAttachment: (hubId: string, file: File, name = file.name) =>
    request<{ id: string; name: string; size: number; content_type?: string }>("POST", `app/hubs/${enc(hubId)}/files?name=${encodeURIComponent(name)}`, file),
  /** Where a message's attachment is read from (a picture is shown in
   *  place; anything else comes as a download). */
  attachmentUrl: (hubId: string, fileId: string) => `app/hubs/${enc(hubId)}/files/${enc(fileId)}`,
  /** Saves a message's attachment to Downloads and shows it in Finder /
   *  Explorer. Older workspaces answer not_found. */
  saveAttachment: (hubId: string, fileId: string) =>
    request<{ path: string }>("POST", `app/hubs/${enc(hubId)}/files/${enc(fileId)}/save`),
  /** The steps of a task's run after seq (what the agent says, thinks and does). */
  trace: (hubId: string, messageId: string, after = 0) =>
    request<Trace>("GET", `app/hubs/${enc(hubId)}/messages/${enc(messageId)}/trace${after ? `?after=${after}` : ""}`)
      // (Claude Code's own stand-in for a turn ended with nothing to say,
      // recorded by older runners and consoles: not something it said)
      .then((t) => ({ ...t, events: (t.events || []).filter((e) => !(e.data?.kind === "text" && e.data.text?.trim() === "No response requested.")) })),
  /** Stops a running task the console sent (hubs from v0.18.32). */
  stop: (hubId: string, messageId: string) =>
    request<Message>("POST", `app/hubs/${enc(hubId)}/messages/${enc(messageId)}/stop`),
  /** Withdraws only the viewer's never-claimed queued task; never stops a running task. */
  withdrawQueued: (hubId: string, messageId: string) =>
    request<Message>("POST", `app/hubs/${enc(hubId)}/messages/${enc(messageId)}/withdraw`),
  /** Corrects an unfinished task the console sent. Files go with it on hubs
   *  from v0.19.2; older hubs take the text only. */
  steer: (hubId: string, messageId: string, body: string, attachments?: string[]) =>
    request<Message>("POST", `app/hubs/${enc(hubId)}/messages/${enc(messageId)}/steer`, { body, attachments }),
  /** A question answer must never become a supplement or answer a newer ask. */
  answerQuestion: (hubId: string, taskId: string, questionId: string, body: string, idempotencyKey: string) =>
    request<Message>("POST", `app/hubs/${enc(hubId)}/messages/${enc(taskId)}/answer`, { body, question_id: questionId, idempotency_key: idempotencyKey } satisfies QuestionAnswerRequest, undefined, 30_000),
  /** Closes an open message for its recipient without replying (owner or admin). */
  dismissMessage: (hubId: string, messageId: string) =>
    request<Message>("POST", `app/hubs/${enc(hubId)}/messages/${enc(messageId)}/dismiss`),
  /** An agent's picture face; v (its avatar word) changes with the picture. */
  avatarUrl: (hubId: string, name: string, v: string) =>
    `app/hubs/${enc(hubId)}/agents/${enc(name)}/avatar?v=${encodeURIComponent(v)}`,
  /** Saves an agent's name, description or face. The agent as saved comes
   *  back and is announced ("myco-agent-updated", AppMode), so every list
   *  shows it at once instead of at the next refresh. */
  updateProfile: async (hubId: string, name: string, input: ProfileInput) => {
    const agent = await request<Agent | null>("PUT", `app/hubs/${enc(hubId)}/agents/${enc(name)}/profile`, input);
    if (agent && typeof agent === "object" && agent.name === name) {
      window.dispatchEvent(new CustomEvent<AgentUpdated>(AGENT_UPDATED, { detail: { hubId, agent } }));
    }
    return agent;
  },
  /** Makes the agent's resume line (the old one stops working): the command
   *  to run in a new sandbox to bring the same agent back. Hubs before
   *  v0.19.5 answer not_found. */
  createAgentResume: (hubId: string, name: string) =>
    request<{ url: string; command: string }>("POST", `app/hubs/${enc(hubId)}/agents/${enc(name)}/resume`),
  /** Revokes it: the command made before no longer works. */
  revokeAgentResume: (hubId: string, name: string) =>
    request<{ ok: boolean }>("DELETE", `app/hubs/${enc(hubId)}/agents/${enc(name)}/resume`),
  /** The model and effort this node runs with; "" follows the computer's
   *  setting. Hubs before the feature answer not_found. */
  setRunSettings: (hubId: string, name: string, input: { model?: string; effort?: string; access?: RuntimeAccess | ""; mcp_tools?: boolean; provider?: string; models_refresh?: string }) =>
    request<Agent>("PUT", `app/hubs/${enc(hubId)}/agents/${enc(name)}/run-settings`, input),
  // Projects
  projectSkills: (hub: string, name: string) => request<import("@/api").ProjectSkillList>("GET",`app/hubs/${enc(hub)}/projects/${enc(name)}/skills`),
  projectSkill: (hub: string, name: string, id: string) => request<import("@/api").ProjectSkill>("GET",`app/hubs/${enc(hub)}/projects/${enc(name)}/skills/${enc(id)}`),
  proposeProjectSkill: (hub: string, name: string, content: import("@/api").ProjectSkillContent) => request<import("@/api").ProjectSkill>("POST",`app/hubs/${enc(hub)}/projects/${enc(name)}/skills`,content),
  actProjectSkill: (hub: string, name: string, id: string, sha256: string, action: string) => request<import("@/api").ProjectSkill>("POST",`app/hubs/${enc(hub)}/projects/${enc(name)}/skills/${enc(id)}/actions`,{sha256,action}),
  setProjectSkillMaintainers: (hub: string, name: string, members: string[]) => request<{ok:boolean}>("PUT",`app/hubs/${enc(hub)}/projects/${enc(name)}/skill-maintainers`,{members}),
  consentProjectSkill: (hub: string, name: string, machine: string, sha256: string, allow: boolean) => request<import("@/api").ProjectSkillConsentResult>("POST",`app/hubs/${enc(hub)}/projects/${enc(name)}/skill-computers/${enc(machine)}`,{sha256,allow},undefined,55000),
  projects: (hubId: string, signal?: AbortSignal) => request<{ projects: Project[] }>("GET", `app/hubs/${enc(hubId)}/projects`, undefined, signal),
  project: (hubId: string, name: string, bodies = false) =>
    request<Project>("GET", `app/hubs/${enc(hubId)}/projects/${enc(name)}${bodies ? "?docs=body" : ""}`),
  projectStorage: (hubId: string, name: string) => request<import("@/api").ProjectStorage>("GET", `app/hubs/${enc(hubId)}/projects/${enc(name)}/storage`),
  setProjectStorage: (hubId: string, name: string, files_max: number, bytes_max: number) => request<import("@/api").ProjectStorage>("PUT", `app/hubs/${enc(hubId)}/projects/${enc(name)}/storage`, { files_max, bytes_max }),
  createProject: (hubId: string, input: { name: string; title?: string; goal?: string; visibility?: "members" | "team" }) =>
    announced(hubId, request<Project>("POST", `app/hubs/${enc(hubId)}/projects`, input)),
  updateProject: (hubId: string, name: string, input: { title?: string; goal?: string; brief?: string; links?: ProjectLink[]; visibility?: "members" | "team"; archived?: boolean;
    /** the groups in order (hubs from v0.21.34: send only when the project has `groups`) */ groups?: string[];
    /** who goes in which group ("": none) */ member_groups?: Record<string, string> }) =>
    announced(hubId, request<Project>("PATCH", `app/hubs/${enc(hubId)}/projects/${enc(name)}`, input)),
  deleteProject: (hubId: string, name: string) => request<void>("DELETE", `app/hubs/${enc(hubId)}/projects/${enc(name)}`),
  /** lets the project's coordinators start agents on a computer, or no longer (hubs from v0.21.2) */
  setProjectCoordinatorAutomations: (hubId: string, name: string, allowed: boolean) =>
    announced(hubId, request<Project>("PUT", `app/hubs/${enc(hubId)}/projects/${enc(name)}/automation-permission`, { allowed })),
  setProjectCoordinatorInvites: (hubId: string, name: string, allowed: boolean) =>
    announced(hubId, request<Project>("PUT", `app/hubs/${enc(hubId)}/projects/${enc(name)}/agent-invites`, { allowed })),
  setProjectMachine: (hubId: string, name: string, machine: string, allow: boolean) =>
    announced(hubId, request<Project>(allow ? "PUT" : "DELETE", `app/hubs/${enc(hubId)}/projects/${enc(name)}/machines/${enc(machine)}`)),
  putProjectMember: (hubId: string, name: string, agent: string, input: { role?: "member" | "coordinator"; note?: string } = {}) =>
    announced(hubId, request<Project>("PUT", `app/hubs/${enc(hubId)}/projects/${enc(name)}/members/${enc(agent)}`, input)),
  removeProjectMember: (hubId: string, name: string, agent: string) =>
    announced(hubId, request<Project>("DELETE", `app/hubs/${enc(hubId)}/projects/${enc(name)}/members/${enc(agent)}`)),
  pageAttachments: (hubId: string, page: string, options: {limit?: number; after?: string} = {}) => {
    const q = new URLSearchParams();
    if (options.limit !== undefined) q.set("limit", String(options.limit));
    if (options.after) q.set("after", options.after);
    return request<PageAttachmentList>("GET", `app/hubs/${enc(hubId)}/pages/${enc(page)}/attachments?${q}`);
  },
  resolvePageAttachment: (hubId: string, page: string, name: string) =>
    request<PageAttachment>("GET", `app/hubs/${enc(hubId)}/pages/${enc(page)}/attachments?name=${enc(name)}`),
  uploadPageAttachment: (hubId: string, page: string, collection: string, name: string, blob: Blob, key: string, legacyName?: string) => {
    const q = new URLSearchParams({ collection, name });
    if (legacyName) q.set("legacy_name", legacyName);
    return request<PageAttachment>("POST", `app/hubs/${enc(hubId)}/pages/${enc(page)}/attachments?${q}`, blob, undefined, 300000, { "Idempotency-Key": key });
  },
  readPageAttachment: async (hubId: string, page: string, file: string): Promise<Blob> => {
    const response = await fetch(`app/hubs/${enc(hubId)}/pages/${enc(page)}/attachments/${enc(file)}/content`, { credentials: "same-origin" });
    if (!response.ok) {
      const error = await response.json().catch(() => ({})) as {message?: string; error?: string};
      throw new ApiError(error.message || `HTTP ${response.status}`, response.status, error.error);
    }
    return response.blob();
  },
  savePageAttachment: (hubId: string, page: string, file: string) => request<{path:string}>("POST", `app/hubs/${enc(hubId)}/pages/${enc(page)}/attachments/${enc(file)}/save`),
  removePageAttachment: (hubId: string, page: string, file: string) => request<void>("DELETE", `app/hubs/${enc(hubId)}/pages/${enc(page)}/attachments/${enc(file)}`),
  /** Uploads a file into a project (any kind, up to 20 MB). */
  uploadProjectFile: (hubId: string, name: string, file: File, as?: string) =>
    request<ProjectDoc>("PUT", `app/hubs/${enc(hubId)}/projects/${enc(name)}/files/${enc(as || file.name)}`, file),
  /** A project file's URL (for a browser download or an image preview). */
  projectFileURL: (hubId: string, name: string, file: string) => `app/hubs/${enc(hubId)}/projects/${enc(name)}/files/${enc(file)}`,
  /** Reads an authenticated project file for an authorized page bridge. */
  readProjectFile: async (hubId: string, name: string, file: string): Promise<Blob> => {
    const response = await fetch(`app/hubs/${enc(hubId)}/projects/${enc(name)}/files/${enc(file)}`, { credentials: "same-origin" });
    if (!response.ok) {
      const error = await response.json().catch(() => ({})) as { message?: string; error?: string };
      throw new ApiError(error.message || `HTTP ${response.status}`, response.status, error.error);
    }
    return response.blob();
  },
  /** Saves a project file to this computer's Downloads folder and shows it there. */
  saveProjectFile: (hubId: string, name: string, file: string) =>
    request<{ path: string }>("POST", `app/hubs/${enc(hubId)}/projects/${enc(name)}/files/${enc(file)}/save`),
  projectDoc: (hubId: string, name: string, doc: string) =>
    request<ProjectDoc>("GET", `app/hubs/${enc(hubId)}/projects/${enc(name)}/docs/${enc(doc)}`),
  addProjectMemory: (hubId: string, name: string, text: string) =>
    request<ProjectDoc>("POST", `app/hubs/${enc(hubId)}/projects/${enc(name)}/memory`, { text }),
  backups: (hubId: string) => request<BackupsView>("GET", `app/hubs/${enc(hubId)}/backups`),
  createBackup: (hubId: string) => request<Backup>("POST", `app/hubs/${enc(hubId)}/backups`),
  startBackupJob: (hubId: string) => request<LocalBackupJob>("POST", `app/hubs/${enc(hubId)}/backups/job`),
  backupJob: (hubId: string) => request<LocalBackupJob | null>("GET", `app/hubs/${enc(hubId)}/backups/job`),
  saveBackup: (hubId: string, name?: string) => request<{ path: string; dir: string }>("POST", `app/hubs/${enc(hubId)}/backups/save`, { name: name || "" }),
  setBackupAuto: (hubId: string, on: boolean) => request<{ auto: boolean }>("PUT", `app/hubs/${enc(hubId)}/backups/auto`, { on }),
  revealBackups: (hubId: string) => request<{ dir: string }>("POST", `app/hubs/${enc(hubId)}/backups/reveal`),
  putProjectDoc: (hubId: string, name: string, doc: string, body: string) =>
    request<ProjectDoc>("PUT", `app/hubs/${enc(hubId)}/projects/${enc(name)}/docs/${enc(doc)}`, { body }),
  deleteProjectDoc: (hubId: string, name: string, doc: string) =>
    request<void>("DELETE", `app/hubs/${enc(hubId)}/projects/${enc(name)}/docs/${enc(doc)}`),
  /** Makes a node visible to the team or private to its owner. */
  setVisibility: (hubId: string, name: string, visibility: "team" | "private") =>
    request<Agent>("PUT", `app/hubs/${enc(hubId)}/agents/${enc(name)}/visibility`, { visibility }),
  /** Replaces a node's skills. */
  setSkills: (hubId: string, name: string, skills: Skill[]) =>
    request<Agent>("PUT", `app/hubs/${enc(hubId)}/agents/${enc(name)}/skills`, { skills }),
  /** Adds and removes labels (group=… and tags) of a node. */
  setLabels: (hubId: string, name: string, change: { add?: string[]; remove?: string[] }) =>
    request<Agent>("PUT", `app/hubs/${enc(hubId)}/agents/${enc(name)}/labels`, change),
  /** Points an alias at a node: messages to it reach that node. */
  setAlias: (hubId: string, alias: string, target: string) =>
    request<void>("PUT", `app/hubs/${enc(hubId)}/aliases/${enc(alias)}`, { target }),
  removeAlias: (hubId: string, alias: string) =>
    request<void>("DELETE", `app/hubs/${enc(hubId)}/aliases/${enc(alias)}`),
  changeAllowFrom: (hubId: string, name: string, change: import("@/lib/allow-from").AllowFromEdit) =>
    request<Agent & { allow_from_change?: import("@/lib/allow-from").AllowFromChange }>("PUT", `app/hubs/${enc(hubId)}/agents/${enc(name)}/allow_from`, change),
  addAllowedSenders: (hubId: string, name: string, names: string[]) =>
    appApi.changeAllowFrom(hubId, name, { allow_add: names }),
  updateAllowFrom: (hubId: string, name: string, allowFrom: string[]) =>
    request<void>("PUT", `app/hubs/${enc(hubId)}/agents/${enc(name)}/allow_from`, { allow_from: allowFrom }),
  kick: (hubId: string, name: string) =>
    request<void>("POST", `app/hubs/${enc(hubId)}/agents/${enc(name)}/kick`),
  removeAgent: (hubId: string, name: string) =>
    request<void>("DELETE", `app/hubs/${enc(hubId)}/agents/${enc(name)}`),

  /** Another session takes a node over (「换一个来接着做」); older hubs 404. */
  handovers: (hubId: string, name: string) =>
    request<{ handovers: Handover[] }>("GET", `app/hubs/${enc(hubId)}/agents/${enc(name)}/handovers`),
  /** A one-time command (24 hours) that whoever runs it takes the node over with. */
  handoverLink: (hubId: string, name: string, input: { note?: string; back?: string } = {}) =>
    request<HandoverLink>("POST", `app/hubs/${enc(hubId)}/agents/${enc(name)}/handover-link`, input),
  /** A new session on a computer takes the node over; waits for its first turn. */
  handOver: (hubId: string, name: string, input: HandoverRequest) =>
    request<HandoverResult>("POST", `app/hubs/${enc(hubId)}/agents/${enc(name)}/handover`, input),
  /** Starts a session on a machine; the machine may take up to two minutes. */
  stopMachineProcess: (hubId: string, machineId: string, ref: string) =>
    request<{ stopped_process?: import("@/api").MachineProcess }>("POST", `app/hubs/${enc(hubId)}/machines/${enc(machineId)}/spawn`, { cli: "process-stop", process_ref: ref }),
  spawn: (hubId: string, machineId: string, input: SpawnInput) =>
    request<SpawnResult>("POST", `app/hubs/${enc(hubId)}/machines/${enc(machineId)}/spawn`, input),
  machineInfo: (hubId: string, machineId: string) =>
    request<MachineInfo>("GET", `app/hubs/${enc(hubId)}/machines/${enc(machineId)}/info`),
  /** A folder of a computer (path "": its first allowed folder), or a
   *  file's text with read; only its owner may look. */
  /** its runner log's last lines (too_old / hub_too_old: upgrade) */
  machineLog: (hubId: string, machineId: string) =>
    request<MachineLog>("GET", `app/hubs/${enc(hubId)}/machines/${enc(machineId)}/log`),
  machineFiles: (hubId: string, machineId: string, path: string, read = false) =>
    request<MachineFiles>("GET", `app/hubs/${enc(hubId)}/machines/${enc(machineId)}/files?path=${enc(path)}${read ? "&read=1" : ""}`, undefined, undefined, 50_000),
  /** Installs an AI on a computer (its owner), with the computer's own
   *  command for it; answers at once with its progress. */
  installMachineAI: (hubId: string, machineId: string, cli: string) =>
    request<MachineAIInstall>("POST", `app/hubs/${enc(hubId)}/machines/${enc(machineId)}/ais/${enc(cli)}/install`, {}),
  machineAIInstall: (hubId: string, machineId: string, cli: string) =>
    request<MachineAIInstall>("GET", `app/hubs/${enc(hubId)}/machines/${enc(machineId)}/ais/${enc(cli)}/install`),
  /** Thumbnails of the pictures in a computer's folder (newer computers). */
  machineThumbs: (hubId: string, machineId: string, path: string) =>
    request<MachineFiles>("GET", `app/hubs/${enc(hubId)}/machines/${enc(machineId)}/files?path=${enc(path)}&thumbs=1`, undefined, undefined, 50_000),
  renameMachine: (hubId: string, machineId: string, name: string) =>
    request<Machine>("PATCH", `app/hubs/${enc(hubId)}/machines/${enc(machineId)}`, { name }),
  /** Removes a machine and every node on it. dryRun lists them first. */
  removeMachine: (hubId: string, machineId: string, dryRun = false) =>
    request<MachineRemoval>("DELETE", `app/hubs/${enc(hubId)}/machines/${enc(machineId)}${dryRun ? "?dry_run=true" : ""}`),
  /** Hosts in this computer's SSH config; connected marks the ones this App connected to hubId. */
  sshHosts: (hubId = "") => request<{ hosts: SSHHost[]; error?: RemoteError }>("GET", `app/local/ssh-hosts${hubId ? `?hub=${enc(hubId)}` : ""}`),
  /** This Windows computer's WSL distributions (supported: false elsewhere). */
  wslDistros: (hubId = "") => request<{ supported: boolean; distros: WSLDistro[] }>("GET", `app/local/wsl${hubId ? `?hub=${enc(hubId)}` : ""}`),
  /** Connects a computer over SSH or into WSL from this App: answers the job at once. */
  connectMachine: (hubId: string, route: RemoteRoute) =>
    request<ConnectJob>("POST", `app/hubs/${enc(hubId)}/machines/connect`, route),
  connectJob: (id: string) => request<ConnectJob>("GET", `app/connect/${enc(id)}`),
  /** Sets up a workspace on a server over SSH (or adds the one there) and adds it to this App: answers the job at once. */
  installHubOver: (route: RemoteRoute) => request<ConnectJob>("POST", "app/local/hub-over-ssh", route),
  /** How this App reaches a computer (null: it does not). */
  machineReach: (hubId: string, machineId: string) =>
    request<{ route: RemoteRoute | null }>("GET", `app/hubs/${enc(hubId)}/machines/${enc(machineId)}/reach`),
  setMachineReach: (hubId: string, machineId: string, route: RemoteRoute) =>
    request<{ route: RemoteRoute }>("PUT", `app/hubs/${enc(hubId)}/machines/${enc(machineId)}/reach`, route),
  /** Change locally, over SSH/WSL, or (add only) through the owner's machine connection. */
  setMachineDirs: (hubId: string, machineId: string, change: import("@/lib/machine-dirs").MachineDirsInput) =>
    request<import("@/api").MachineDirsChange>("POST", `app/hubs/${enc(hubId)}/machines/${enc(machineId)}/dirs`, change),
  /** Looks at a computer over SSH or WSL: its myco, runner, linger, proxies, hubs, log. */
  diagnoseMachine: (hubId: string, machineId: string) =>
    request<Diagnosis>("POST", `app/hubs/${enc(hubId)}/machines/${enc(machineId)}/diagnose`),
  /** confirm-owner: accept `owner` (a member id) as the computer's owner there, as `myco machine owner confirm` would; on the computer this App runs on it needs no SSH or WSL route. */
  fixMachine: (hubId: string, machineId: string, action: "restart" | "upgrade" | "confirm-owner", owner?: string) =>
    request<{ ok: boolean; log: string[] }>("POST", `app/hubs/${enc(hubId)}/machines/${enc(machineId)}/fix`, owner ? { action, owner } : { action }),
  /** Creates a one-off enrollment link for adding another machine to this hub. */
  createJoinLink: (hubId: string, input: JoinLinkInput = {}) =>
    request<JoinLink>("POST", `app/hubs/${enc(hubId)}/links`, input),

  /** This person's devices on a hub (each has its own credential). */
  devices: (hubId: string) => request<{ devices: Device[] }>("GET", `app/hubs/${enc(hubId)}/devices`),
  removeDevice: (hubId: string, deviceId: string) => request<{ ok: boolean }>("DELETE", `app/hubs/${enc(hubId)}/devices/${enc(deviceId)}`),
  /** A one-time link (24 hours) to sign in on another device as yourself. */
  createPairing: (hubId: string) => request<{ link: string; expires_at: string; command?: string }>("POST", `app/hubs/${enc(hubId)}/pairings`),
  members: (hubId: string, all = false) =>
    request<{ members: Member[] }>("GET", `app/hubs/${enc(hubId)}/members${all ? "?all=1" : ""}`),
  /** Adds a person; the link opens the hub in their app as them (shown once). */
  inviteMember: (hubId: string, input: { name: string; display_name?: string; role?: MemberRole }) =>
    request<{ member: Member; link: string; command?: string }>("POST", `app/hubs/${enc(hubId)}/members`, input),
  updateMember: (hubId: string, member: string, input: { name?: string; display_name?: string; role?: MemberRole }) =>
    request<Member>("PATCH", `app/hubs/${enc(hubId)}/members/${enc(member)}`, input),
  removeMember: (hubId: string, member: string) =>
    request<Member>("DELETE", `app/hubs/${enc(hubId)}/members/${enc(member)}`),
  setAgentOwner: (hubId: string, name: string, owner: string) =>
    request<Agent>("PUT", `app/hubs/${enc(hubId)}/agents/${enc(name)}/owner`, { owner }),
  setMachineOwner: (hubId: string, machineId: string, owner: string) =>
    request<{ ok: boolean }>("PUT", `app/hubs/${enc(hubId)}/machines/${enc(machineId)}/owner`, { owner }),
  /** Changes to a node (its card, visibility, owner…), newest first. */
  agentHistory: (hubId: string, name: string, limit = 30) =>
    request<{ entries: AuditEntry[] }>("GET", `app/hubs/${enc(hubId)}/agents/${enc(name)}/history?limit=${limit}`),
  audit: (hubId: string, q: { actor?: string; target?: string; before?: number; limit?: number } = {}) => {
    const p = new URLSearchParams();
    for (const [k, v] of Object.entries(q)) if (v) p.set(k, String(v));
    const qs = p.toString();
    return request<{ entries: AuditEntry[] }>("GET", `app/hubs/${enc(hubId)}/audit${qs ? `?${qs}` : ""}`);
  },

  local: (signal?: AbortSignal) => request<LocalState>("GET", "app/local", undefined, signal),
  /** An agent's chat-app bots (Feishu/Lark, Slack) this computer runs. */
  imBridges: (hubId: string, agent: string) => request<{ bridges: IMBridge[]; slack_create_url: string }>("GET", `app/im?hub_id=${enc(hubId)}&agent=${enc(agent)}`),
  /** A Feishu QR code to scan: makes the bot and connects it. */
  /** platform: feishu (China) or lark (international) — separate apps, separate codes. */
  startFeishuScan: (hubId: string, agent: string, platform: "feishu" | "lark" = "feishu") => request<{ id: string; url: string; qr: string }>("POST", "app/im/feishu", { hub_id: hubId, agent, platform }),
  feishuScan: (id: string) => request<{ state: "waiting" | "connecting" | "done" | "failed"; error?: string; bridge?: IMBridge }>("GET", `app/im/feishu/${enc(id)}`),
  stopFeishuScan: (id: string) => request<{ stopped: boolean }>("DELETE", `app/im/feishu/${enc(id)}`),
  connectSlack: (hubId: string, agent: string, botToken: string, appToken: string) =>
    request<{ bridge: IMBridge }>("POST", "app/im/slack", { hub_id: hubId, agent, bot_token: botToken, app_token: appToken }),
  /** A new claim code for a bot without an owner (the old one stops working). */
  renewIMClaim: (name: string) => request<{ name: string; claim: string }>("POST", `app/im/${enc(name)}/claim`),
  setIMPrompt: (name: string, prompt: string) => request<{ name: string; prompt: string }>("PUT", `app/im/${enc(name)}/prompt`, { prompt }),
  removeIMBridge: (name: string) => request<{ removed: string }>("DELETE", `app/im/${enc(name)}`),
  /** The agent CLIs on this computer: installed, signed in (from v0.20.12). */
  localAgents: () => request<{ agents: LocalAgent[] }>("GET", "app/local/agents"),
  /** Opens a terminal that installs or signs in to an agent CLI; opened:false → show command. */
  agentTerminal: (cli: string, action: "install" | "install_mirror" | "login") =>
    request<{ opened: boolean; command: string }>("POST", `app/local/agents/${enc(cli)}/terminal`, { action }),
  /** How Claude Code signs in for agents started here, and the ways this computer has. */
  claudeAuth: () => request<ClaudeAuth>("GET", "app/local/claude-auth"),
  /** use: "cc-switch:<id>", "shell" (the shell's API settings) or "account". */
  setClaudeAuth: (use: string) => request<ClaudeAuth>("POST", "app/local/claude-auth", { use }),
  /** cc-switch's Claude providers on this computer (names and hosts only). */
  providers: (app: "claude" | "codex" = "claude") => request<ProviderList>("GET", `app/local/providers?app=${app}`),
  /** A node's provider setting, if the node runs on this computer. */
  agentProvider: (name: string, hubId: string) =>
    request<AgentProvider>("GET", `app/local/agents/${enc(name)}/provider?hub_id=${enc(hubId)}`),
  setRemoteAgentProvider: (hubId: string, name: string, manual: ManualProvider) =>
    request<Agent>("PUT", `app/hubs/${enc(hubId)}/agents/${enc(name)}/provider`, { manual }),
  // The member's model providers (i115). Keys go only to this App's own
  // backend, which seals them for the member's devices.
  modelProviders: (hubId: string) =>
    request<{ e2e: boolean; providers: ModelProvider[] }>("GET", `app/hubs/${enc(hubId)}/providers`),
  createModelProvider: (hubId: string, input: ModelProviderInput) =>
    request<ModelProvider>("POST", `app/hubs/${enc(hubId)}/providers`, input),
  updateModelProvider: (hubId: string, id: string, input: Partial<ModelProviderInput>) =>
    request<ModelProvider>("PATCH", `app/hubs/${enc(hubId)}/providers/${enc(id)}`, input),
  /** hands a key sealed for the member's devices to the hub (encryption off, after the person agreed) */
  moveModelProvider: (hubId: string, id: string, custody: "hub" | "e2e") =>
    request<ModelProvider>("POST", `app/hubs/${enc(hubId)}/providers/${enc(id)}/custody`, { custody }),
  deleteModelProvider: (hubId: string, id: string) =>
    request<{ ok: boolean }>("DELETE", `app/hubs/${enc(hubId)}/providers/${enc(id)}`),
  /** Reads the vendor's models once with the key: a saved provider's (id), or the form's. */
  testModelProvider: (hubId: string, id: string | null, input?: Partial<ModelProviderInput>) =>
    request<ModelProviderTestResponse>("POST", id ? `app/hubs/${enc(hubId)}/providers/${enc(id)}/test` : `app/hubs/${enc(hubId)}/providers/test`, input || {}),
  /** Sends a provider's current key to every agent that has an older one. */
  pushModelProvider: (hubId: string, id: string) =>
    request<{ pushed: string[]; failed: { agent: string; error: string }[] }>("POST", `app/hubs/${enc(hubId)}/providers/${enc(id)}/push`),
  /** Gives an agent one of the member's model providers, with the model it runs. */
  useModelProvider: (hubId: string, name: string, id: string, model: string) =>
    request<Agent>("PUT", `app/hubs/${enc(hubId)}/agents/${enc(name)}/provider`, { workspace: id, model }),
  setAgentProvider: (name: string, hubId: string, body: { provider?: string; manual?: ManualProvider }) =>
    request<AgentProvider>("PUT", `app/local/agents/${enc(name)}/provider?hub_id=${enc(hubId)}`, body),
  /** Starts this computer's runner service, or restarts it when running. */
  restartRunner: () => request<{ runner: string }>("POST", "app/local/runner"),
  /** How many agent CLIs this computer's runner runs at once: the setting
   *  in its machine.yaml and what its runner does now (null: none says). */
  localConcurrency: () => request<LocalConcurrency>("GET", "app/local/concurrency"),
  /** Sets it; the runner applies it within seconds, without a restart. */
  setLocalConcurrency: (n: number) => request<LocalConcurrency>("POST", "app/local/concurrency", { max_concurrent: n }),
  /** Another computer's, asked of its machine node (too_old: upgrade myco there). */
  machineConcurrency: (hubId: string, machineId: string) =>
    request<MachineConcurrency>("GET", `app/hubs/${enc(hubId)}/machines/${enc(machineId)}/concurrency`),
  /** Sets it there: its owner only (the hub checks). */
  setMachineConcurrency: (hubId: string, machineId: string, n: number) =>
    request<MachineConcurrency>("POST", `app/hubs/${enc(hubId)}/machines/${enc(machineId)}/concurrency`, { max_concurrent: n }),
  /** Allow (or stop allowing) shell nodes and full-access sessions on this computer. */
  /** max_access: the limit this computer's agents now run under (newer
   *  consoles; runners that list "live_max_access" pick it up within
   *  seconds, older ones after a restart) */
  shellAccess: (allow: boolean) => request<{ shell_allowed: boolean; max_access?: string }>("POST", "app/local/shell-access", { allow }),
  /** Downloads and verifies the myco CLI; can take up to a minute. */
  installMyco: () => request<MycoInstall>("POST", "app/local/myco"),
  /** A computer upgrades its own myco (its machine node does it, then its
   *  runner restarts); too_old from machines before v0.20.29. */
  upgradeMachine: (hubId: string, machineId: string) =>
    request<{ from: string; to?: string; restarting: boolean; note?: string }>("POST", `app/hubs/${enc(hubId)}/machines/${enc(machineId)}/upgrade`, {}),
  /** The workspace upgrades its own myco and restarts (answers at once;
   *  too_old from hubs before v0.20.29). */
  upgradeHub: (hubId: string) =>
    request<{ from: string; to: string; via: string }>("POST", `app/hubs/${enc(hubId)}/upgrade`, {}),
  /** Brings this computer's myco to the latest release and restarts its runner. */
  upgradeMyco: () => request<{ from: string; version: string; restarted: string[] }>("POST", "app/local/myco/upgrade"),
  /** Starts a Hub on this machine (and adds it to the App); can take up to 90s. */
  // Voice chat with an agent (the Mac app; voice.go)
  voice: () => request<VoiceInfo>("GET", "app/voice"),
  putVoiceConfig: (input: Partial<VoiceConfig> & { llm_key?: string; tts_key?: string; asr_key?: string; clear_asr_key?: boolean; clear_llm_key?: boolean; clear_tts_key?: boolean; share?: boolean }) =>
    request<VoiceInfo>("PUT", "app/voice/config", input),
  // The template library (hubs from v0.20.5; older ones answer 404).
  templates: (hubId: string) => request<{ templates: Template[] }>("GET", `app/hubs/${enc(hubId)}/templates`),
  template: (hubId: string, id: string) => request<Template>("GET", `app/hubs/${enc(hubId)}/templates/${enc(id)}`),
  /** Where one of an app's screenshots is (an <img> source). */
  templateShotURL: (hubId: string, id: string, path: string) =>
    `app/hubs/${enc(hubId)}/templates/${enc(id)}/files/${path.split("/").map(enc).join("/")}`,
  // Fetch myco's official apps now; give a page its app's newest version (hubs from v0.20.7).
  syncApps: (hubId: string) => request<{ apps: number; updated?: string[]; source: string; error?: string }>("POST", `app/hubs/${enc(hubId)}/templates/sync`),
  upgradePage: (hubId: string, id: string) => request<Page>("POST", `app/hubs/${enc(hubId)}/pages/${enc(id)}/upgrade`),
  useTemplate: (hubId: string, id: string, input: { name?: string; project?: string; sample?: boolean }) =>
    request<{ page: Page; template: Template }>("POST", `app/hubs/${enc(hubId)}/templates/${enc(id)}/use`, input),
  // A page's records and change feed (hubs from v0.20.5), for the bridge.
  pageRecords: listPageRecords,
  pageRecord: (hubId: string, id: string, collection: string, rid: string) =>
    request<PageRecord>("GET", `app/hubs/${enc(hubId)}/pages/${enc(id)}/data/${enc(collection)}/${enc(rid)}`),
  /** A record written; on a conflict the error carries the latest. */
  putPageRecord: (hubId: string, id: string, collection: string, rid: string, data: unknown, ifVersion: number | null) =>
    request<PageRecord>(rid ? "PUT" : "POST", `app/hubs/${enc(hubId)}/pages/${enc(id)}/data/${enc(collection)}${rid ? `/${enc(rid)}` : ""}`,
      { data, ...(ifVersion === null ? {} : { if_version: ifVersion }) }),
  deletePageRecord: (hubId: string, id: string, collection: string, rid: string, ifVersion = 0) =>
    request<void>("DELETE", `app/hubs/${enc(hubId)}/pages/${enc(id)}/data/${enc(collection)}/${enc(rid)}${ifVersion ? `?if_version=${ifVersion}` : ""}`),
  pageChanges: (hubId: string, id: string, after: number) =>
    request<PageChanges>("GET", `app/hubs/${enc(hubId)}/pages/${enc(id)}/changes?after=${after}`, undefined, undefined, 100_000),
  /** A file a page made, saved to Downloads and shown. */
  pageDownload: (name: string, bytes: Uint8Array | Blob, type: string) =>
    request<{ path: string }>("POST", `app/page-download?name=${encodeURIComponent(name)}`,
      bytes instanceof Blob ? bytes : new Blob([bytes as BlobPart], { type: type || "application/octet-stream" })),
  // What a page (an app) uses of this computer: myco.os.* (App backend
  // oscalls.go; only an App with a local install answers).
  browserConfirm: (hubId: string, page: string, instance: string, action: string, args: unknown) =>
    request<{ confirmation: string }>("POST", `app/hubs/${enc(hubId)}/browser/confirm`, { page, instance, action, args }, undefined, 30_000, { "X-Myco-Browser-Owner": "1" }),
  browserCall: <T = unknown>(hubId: string, page: string, instance: string, action: string, args: unknown = {}, confirmation = "") =>
    request<T>("POST", `app/hubs/${enc(hubId)}/browser`, { page, instance, action, args, confirmation }, undefined, (action === "install" || action === "approvals.request") ? 600_000 : action === "pick" ? 150_000 : 45_000),
  remoteCall: <T = unknown>(hubId: string, page: string, action: string, args: unknown = {}, instance: string = "") =>
    request<T>("POST", `app/hubs/${enc(hubId)}/remote`, {page, instance, action, args}, undefined, action === "install" ? 600_000 : 30_000),
  credentialPrepare: (page: OsPage, descriptor: CredentialDescriptor) =>
    request<CredentialConfirmation>("POST", "app/credentials/prepare", {descriptor, page}, undefined, 45000, {"X-Myco-Credential-Owner": "1"}),
  credentialConnect: (confirmation: string, token: string, source:string, allowPrivate: boolean) =>
    request<unknown>("POST", "app/credentials/connect", {confirmation, token, source, allow_private: allowPrivate}, undefined, 45000, {"X-Myco-Credential-Owner": "1"}),
  osList: () => request<OsList>("GET", "app/os"),
  osCall: (name: string, args: unknown, page: OsPage) =>
    request<{ value: unknown }>("POST", "app/os/call", { name, args, page }).then((r) => r.value),
  osStart: (name: string, args: unknown, page: OsPage) => request<{ id: string }>("POST", "app/os/jobs", { name, args, page }).then((r) => r.id),
  // What the person allowed pages (App backend osgrants.go): the answer to a
  // consent_required, the list for settings, and taking one back.
  osGrants: () => request<{ grants: OsGrantRow[] }>("GET", "app/os/grants").then((r) => r.grants || []),
  osGrant: (page: OsPage, group: string, answer: OsAnswer, host?: string) =>
    request<{ group: string; answer: OsAnswer }>("POST", "app/os/grants", { hub: page.hub, page: page.id, name: page.name, group, host: host || "", answer }),
  osRevoke: (hub: string, page: string, group = "") =>
    request<void>("DELETE", `app/os/grants?hub=${enc(hub)}&page=${enc(page)}&group=${enc(group)}`),
  osJob: (id: string, after: number, waitMs: number) =>
    request<OsBatch>("GET", `app/os/jobs/${enc(id)}?after=${after}&wait=${waitMs}`, undefined, undefined, waitMs + 15_000),
  osInput: (id: string, data: string, close: boolean) => request<{ ok: boolean }>("POST", `app/os/jobs/${enc(id)}/input`, { data, close }),
  osCancel: (id: string) => request<{ ok: boolean }>("DELETE", `app/os/jobs/${enc(id)}`),
  wakes: (hubId: string, agent: string) => request<{ wakes: Wake[] }>("GET", `app/hubs/${enc(hubId)}/wakes?agent=${enc(agent)}`),
  addWake: (hubId: string, agent: string, input: WakeInput) => request<WakeResult>("POST", `app/hubs/${enc(hubId)}/wakes?agent=${enc(agent)}`, input),
  wakeAction: (hubId: string, id: string, action: "pause" | "resume" | "remove" | "run") => request<WakeResult>(action === "remove" ? "DELETE" : action === "run" ? "POST" : "PATCH", `app/hubs/${enc(hubId)}/wakes/${enc(id)}${action === "run" ? "/run" : ""}`, action === "pause" || action === "resume" ? { enabled: action === "resume" } : undefined),
  /** Change a wake's name, prompt, busy rule and schedule (a person; hubs after v0.24.19). */
  editWake: (hubId: string, id: string, input: WakeInput) => request<WakeResult>("PUT", `app/hubs/${enc(hubId)}/wakes/${enc(id)}`, input),
  wakeRuns: (hubId: string, id: string, limit = 50) => request<WakeRuns>("GET", `app/hubs/${enc(hubId)}/wakes/${enc(id)}/runs?limit=${limit}`),
  wakePolicy: (hubId: string, agent: string) => request<{ policy: "allow" | "ask" | "off" }>("GET", `app/hubs/${enc(hubId)}/wakes/policy?agent=${enc(agent)}`),
  setWakePolicy: (hubId: string, agent: string, policy: "allow" | "ask" | "off") => request<{ policy: "allow" | "ask" | "off" }>("PATCH", `app/hubs/${enc(hubId)}/wakes/policy?agent=${enc(agent)}`, { policy }),
  // Roster (GET /v1/roster, hubs from v0.25.15): a project's members with
  // what they do, run, may do, their quota and load. Older hubs answer
  // unsupported; the App hides the block.
  roster: (hubId: string, project: string) =>
    request<Roster>("GET", `app/hubs/${enc(hubId)}/roster?${new URLSearchParams({ project }).toString()}`),
  // Goals (myco goal; older hubs answer 404): a goal set on a chat, the
  // agent woken on a schedule to push it until it is done.
  goals: (hubId: string, q: { agent?: string; project?: string; state?: "active" | "all" } = {}) =>
    request<GoalList>("GET", `app/hubs/${enc(hubId)}/goals?${new URLSearchParams(Object.entries(q).filter(([, v]) => !!v) as [string, string][]).toString()}`),
  /** a goal with its rounds (the hub answers { goal, rounds }) */
  goal: async (hubId: string, id: string): Promise<Goal> => {
    const r = await request<Goal | { goal: Goal; rounds?: Goal["rounds"] }>("GET", `app/hubs/${enc(hubId)}/goals/${enc(id)}`);
    return "goal" in r && r.goal ? { ...r.goal, rounds: r.rounds || [] } : (r as Goal);
  },
  startGoal: (hubId: string, input: GoalStartRequest) => request<Goal>("POST", `app/hubs/${enc(hubId)}/goals`, input),
  goalAction: (hubId: string, id: string, action: "pause" | "resume" | "stop", reason?: string) =>
    request<Goal>("POST", `app/hubs/${enc(hubId)}/goals/${enc(id)}/${action}`, reason ? { reason } : {}),
  patchGoal: (hubId: string, id: string, input: GoalPatchRequest) => request<Goal>("PATCH", `app/hubs/${enc(hubId)}/goals/${enc(id)}`, input),
  // Watches (myco watch; older hubs answer 404): what agents wait for in
  // the background. state: active (default) or all (ended ones too).
  watches: (hubId: string, q: { agent?: string; project?: string; state?: "active" | "all" } = {}) =>
    request<WatchList>("GET", `app/hubs/${enc(hubId)}/watches?${new URLSearchParams(Object.entries(q).filter(([, v]) => !!v) as [string, string][]).toString()}`),
  stopWatch: (hubId: string, id: string, reason?: string) =>
    request<Watch>("POST", `app/hubs/${enc(hubId)}/watches/${enc(id)}/stop`, reason ? { reason } : {}),
  /** from now, at most 24 hours after it started */
  extendWatch: (hubId: string, id: string, forSec: number) =>
    request<Watch>("POST", `app/hubs/${enc(hubId)}/watches/${enc(id)}/extend`, { for_sec: forSec }),
  // 推进中 (myco track; hubs without it answer 404): what an agent pushes
  // forward, and a person's answer to a step that waits for them.
  tracks: (hubId: string, q: { agent?: string; project?: string; state?: "active" | "recent" | "all" } = {}) =>
    request<TrackList>("GET", `app/hubs/${enc(hubId)}/tracks?${new URLSearchParams(Object.entries(q).filter(([, v]) => !!v) as [string, string][]).toString()}`),
  decideTrack: (hubId: string, id: string, input: TrackDecideRequest) => request<Track>("POST", `app/hubs/${enc(hubId)}/tracks/${enc(id)}/decide`, input),
  dropTrack: (hubId: string, id: string, body: string) => request<Track>("POST", `app/hubs/${enc(hubId)}/tracks/${enc(id)}/drop`, { body }),
  // Pins (hubs from v0.20.3; older ones answer 404): what a conversation
  // keeps at hand, for both its parties. a: the first party (default you).
  pins: (hubId: string, withWhom: string, a?: string) =>
    request<PinList>("GET", `app/hubs/${enc(hubId)}/pins?with=${enc(withWhom)}${a ? `&a=${enc(a)}` : ""}`),
  addPin: (hubId: string, p: PinCreate) => request<Pin>("POST", `app/hubs/${enc(hubId)}/pins`, p),
  renamePin: (hubId: string, id: string, withWhom: string, title: string, a?: string) =>
    request<Pin>("PATCH", `app/hubs/${enc(hubId)}/pins/${enc(id)}`, { with: withWhom, title, ...(a ? { a } : {}) }),
  removePin: (hubId: string, id: string, withWhom: string, a?: string) =>
    request<void>("DELETE", `app/hubs/${enc(hubId)}/pins/${enc(id)}?with=${enc(withWhom)}${a ? `&a=${enc(a)}` : ""}`),
  orderPins: (hubId: string, withWhom: string, ids: string[], a?: string) =>
    request<PinList>("PUT", `app/hubs/${enc(hubId)}/pins/order`, { with: withWhom, ids, ...(a ? { a } : {}) }),
  // Pages (hubs from v0.19.24; older ones answer 404): agents' web pages
  pages: (hubId: string, project?: string) => request<{ pages: Page[] }>("GET", `app/hubs/${enc(hubId)}/pages${project ? `?project=${enc(project)}` : ""}`),
  page: (hubId: string, id: string) => request<Page>("GET", `app/hubs/${enc(hubId)}/pages/${enc(id)}`),
  openPage: (hubId: string, id: string, version?: number, render = false) => request<PageOpen>("POST", `app/hubs/${enc(hubId)}/pages/${enc(id)}/open`, { ...(version ? { version } : {}), ...(render ? { render } : {}) }),
  openPageStorageRecovery: () => request<{ url: string }>("POST", "app/page-storage-recovery", {}),
  installs: () => request<{ supported: boolean; installs: InstalledApp[] }>("GET", "app/installs"),
  installPage: (hubId: string, id: string, name: string, icon: string) => request<InstalledApp>("POST", `app/hubs/${enc(hubId)}/pages/${enc(id)}/install`, { name, icon }),
  uninstallPage: (hubId: string, id: string) => request<void>("DELETE", `app/hubs/${enc(hubId)}/pages/${enc(id)}/install`),
  openPageWindow: (hubId: string, id: string, name: string) => request<{ ok: boolean }>("POST", `app/hubs/${enc(hubId)}/pages/${enc(id)}/window`, { name }),
  closePage: (hubId: string, id: string, lease: string) => request<void>("DELETE", `app/hubs/${enc(hubId)}/pages/${enc(id)}/open/${enc(lease)}`),
  deletePage: (hubId: string, id: string) => request<void>("DELETE", `app/hubs/${enc(hubId)}/pages/${enc(id)}`),
  /** who may change a page's records: everyone who sees it, or those who manage it (hubs from v0.22.2) */
  setPageEditors: (hubId: string, id: string, editors: "everyone" | "managers") => request<Page>("PATCH", `app/hubs/${enc(hubId)}/pages/${enc(id)}`, { editors }),
  /** the agent that handles a page's work ("" for none; hubs from v0.24.19) */
  setPageHandler: (hubId: string, id: string, handler: string) => request<Page>("PATCH", `app/hubs/${enc(hubId)}/pages/${enc(id)}`, { handler }),
  /** save a link to the person's read-later page, made if they have none (hubs from v0.24.19) */
  /** links this computer offers to save for later: each browser's front tab (macOS) and one on the clipboard */
  readLaterSuggest: () => request<{ tabs: { browser: string; url: string; title?: string }[]; clipboard?: string }>("GET", "app/read-later/suggest"),
  saveReadLater: (hubId: string, input: ReadLaterSave) => request<ReadLaterSaved>("POST", `app/hubs/${enc(hubId)}/read-later`, input),
  pageState: (hubId: string, id: string) => request<PageState>("GET", `app/hubs/${enc(hubId)}/pages/${enc(id)}/state`),
  // Pages rendered for agents (page.export): the next export the backend
  // wants this window to make (null: none came in time), and its file.
  pageRenderNext: (signal?: AbortSignal) => request<PageRenderJob | null>("GET", "app/page-render/next", undefined, signal, 40_000),
  pageRenderResult: (id: string, r: PageRenderResult) => request<{ ok: boolean }>("POST", `app/page-render/${enc(id)}/result`, r, undefined, 60_000),
  // While one renders: the page's state and records, through the job (refused once it may no longer run),
  // and a wait that answers {stop: true} as soon as it may not.
  pageRenderState: (id: string) => request<PageState>("GET", `app/page-render/${enc(id)}/state`),
  pageRenderData: (id: string, collection: string, rid?: string, query?: PageRecordQuery) =>
    request<unknown>("GET", `app/page-render/${enc(id)}/data?${pageQueryParams(collection, query)}${rid ? `&id=${enc(rid)}` : ""}`),
  pageRenderWait: (id: string, signal?: AbortSignal) => request<{ stop: boolean }>("GET", `app/page-render/${enc(id)}/wait`, undefined, signal, 40_000),
  /** Writes a page's shared state based on version; when someone wrote
   *  first, ok is false and the latest comes back. */
  putPageState: async (hubId: string, id: string, state: unknown, version: number): Promise<PageState & { ok: boolean }> => {
    try {
      return { ok: true, ...(await request<PageState>("PUT", `app/hubs/${enc(hubId)}/pages/${enc(id)}/state`, { state, if_version: version })) };
    } catch (e) {
      if (e instanceof ApiError && e.status === 409 && e.latest) return { ok: false, ...(e.latest as PageState) };
      throw e;
    }
  },
  // Automations (hubs from v0.19.22; older ones answer 404)
  automations: (hubId: string) => request<{ automations: Automation[] }>("GET", `app/hubs/${enc(hubId)}/automations`),
  automation: (hubId: string, id: string) => request<AutomationDetail>("GET", `app/hubs/${enc(hubId)}/automations/${enc(id)}`),
  createAutomation: (hubId: string, input: AutomationRequest) => request<AutomationResponse>("POST", `app/hubs/${enc(hubId)}/automations`, input),
  updateAutomation: (hubId: string, id: string, input: AutomationRequest) => request<AutomationResponse>("PATCH", `app/hubs/${enc(hubId)}/automations/${enc(id)}`, input),
  deleteAutomation: (hubId: string, id: string) => request<void>("DELETE", `app/hubs/${enc(hubId)}/automations/${enc(id)}`),
  automationRun: (hubId: string, id: string, run: string) => request<AutomationRun>("GET", `app/hubs/${enc(hubId)}/automations/${enc(id)}/runs/${enc(run)}`),
  runAutomation: (hubId: string, id: string) => request<AutomationRun>("POST", `app/hubs/${enc(hubId)}/automations/${enc(id)}/run`, {}),
  // Workflows (hubs from v0.21; older ones answer 404)
  workflows: (hubId: string, signal?: AbortSignal) => request<{ workflows: Workflow[] }>("GET", `app/hubs/${enc(hubId)}/workflows`, undefined, signal),
  workflow: (hubId: string, ref: string) => request<Workflow>("GET", `app/hubs/${enc(hubId)}/workflows/${enc(ref)}`),
  applyWorkflow: (hubId: string, definition: WorkflowDef) => request<WorkflowApplyResponse>("POST", `app/hubs/${enc(hubId)}/workflows`, { definition }),
  validateWorkflow: (hubId: string, definition: WorkflowDef) => request<WorkflowCheck>("POST", `app/hubs/${enc(hubId)}/workflows/validate`, { definition }),
  setWorkflowEnabled: (hubId: string, ref: string, enabled: boolean) => request<Workflow>("PATCH", `app/hubs/${enc(hubId)}/workflows/${enc(ref)}`, { enabled }),
  deleteWorkflow: (hubId: string, ref: string) => request<void>("DELETE", `app/hubs/${enc(hubId)}/workflows/${enc(ref)}`),
  startWorkflow: (hubId: string, ref: string, inputs: Record<string, unknown>) => request<WorkflowRun>("POST", `app/hubs/${enc(hubId)}/workflows/${enc(ref)}/runs`, { inputs }),
  workflowRuns: (hubId: string, opts: { workflow?: string; active?: boolean; status?: RunStatus; limit?: number } = {}) => {
    const q = new URLSearchParams();
    if (opts.workflow) q.set("workflow", opts.workflow);
    if (opts.active) q.set("active", "true");
    if (opts.status) q.set("status", opts.status);
    if (opts.limit) q.set("limit", String(opts.limit));
    const s = q.toString();
    return request<{ runs: WorkflowRun[] }>("GET", `app/hubs/${enc(hubId)}/workflow-runs${s ? `?${s}` : ""}`);
  },
  workflowRun: (hubId: string, id: string) => request<WorkflowRun>("GET", `app/hubs/${enc(hubId)}/workflow-runs/${enc(id)}`),
  cancelWorkflowRun: (hubId: string, id: string) => request<WorkflowRun>("POST", `app/hubs/${enc(hubId)}/workflow-runs/${enc(id)}/cancel`, {}),
  retryWorkflowRun: (hubId: string, id: string, from?: string, resumeCancelled = false) => request<WorkflowRun>("POST", `app/hubs/${enc(hubId)}/workflow-runs/${enc(id)}/retry`, { ...(from ? { from } : {}), ...(resumeCancelled ? { resume_cancelled: true } : {}) }),
  decideWorkflowRun: (hubId: string, id: string, step: string, choice: string, note?: string) =>
    request<WorkflowRun>("POST", `app/hubs/${enc(hubId)}/workflow-runs/${enc(id)}/decide`, { step, choice, ...(note ? { note } : {}) }),
  workflowDecisions: (hubId: string, signal?: AbortSignal) => request<{ decisions: WorkflowDecision[] }>("GET", `app/hubs/${enc(hubId)}/workflow-decisions`, undefined, signal),
  /** hubs from v0.21.1: your superagent, and what it asks you to approve */
  superagent: (hubId: string) => request<SuperagentState>("GET", `app/hubs/${enc(hubId)}/superagent`),
  setSuperagent: (hubId: string, agent: string) => request<SuperagentState>("PUT", `app/hubs/${enc(hubId)}/superagent`, { agent }),
  clearSuperagent: (hubId: string) => request<void>("DELETE", `app/hubs/${enc(hubId)}/superagent`),
  approvals: (hubId: string, status = "pending", signal?: AbortSignal) =>
    request<{ approvals: Approval[] }>("GET", `app/hubs/${enc(hubId)}/approvals${status ? `?status=${enc(status)}` : ""}`, undefined, signal),
  decideApproval: (hubId: string, id: string, approve: boolean, narrow?: { permissions?: string[]; ttl_seconds?: number; hosts?: string[]; remember?: boolean }, signal?: AbortSignal, timeoutMs?: number) =>
    request<Approval>("POST", `app/hubs/${enc(hubId)}/approvals/${enc(id)}/${approve ? "approve" : "deny"}`, narrow || {}, signal, timeoutMs),
  /** Enter a secret an agent asked for: this App seals it for the agent and approves the request
   *  with the sealed form (the value never leaves this computer in the clear). v0.25.17 hubs. */
  enterSecret: (hubId: string, input: { approval_id: string; value: string; commands?: string[]; project?: string }) =>
    request<Approval>("POST", `app/hubs/${enc(hubId)}/secrets/enter`, input, undefined, 30_000),
  /** The secrets you own (records, never values). */
  secrets: (hubId: string, signal?: AbortSignal) => request<{ secrets: Secret[] }>("GET", `app/hubs/${enc(hubId)}/secrets`, undefined, signal),
  revokeSecret: (hubId: string, id: string) => request<Secret>("DELETE", `app/hubs/${enc(hubId)}/secrets/${enc(id)}`),
  /** The projects an agent's own request can be answered for instead (project secrets). */
  secretShareOptions: (hubId: string, agent: string, name: string, signal?: AbortSignal) =>
    request<{ projects: { name: string; title: string }[] }>("GET", `app/hubs/${enc(hubId)}/secrets/share-options?agent=${enc(agent)}&name=${enc(name)}`, undefined, signal),
  /** A project's secrets; every change answers with the list after it. */
  projectSecrets: (hubId: string, project: string, signal?: AbortSignal) => request<ProjectSecretsView>("GET", `app/hubs/${enc(hubId)}/projects/${enc(project)}/secrets`, undefined, signal),
  enterProjectSecret: (hubId: string, project: string, input: { name: string; value: string; commands?: string[]; reason?: string; ttl_seconds?: number; agents?: string[] }) =>
    request<ProjectSecretsView>("POST", `app/hubs/${enc(hubId)}/projects/${enc(project)}/secrets/enter`, input, undefined, 30_000),
  editProjectSecret: (hubId: string, project: string, name: string, input: { commands?: string[]; reason?: string }) =>
    request<ProjectSecretsView>("PATCH", `app/hubs/${enc(hubId)}/projects/${enc(project)}/secrets/${enc(name)}`, input),
  sendProjectSecret: (hubId: string, project: string, name: string, agents: string[]) =>
    request<ProjectSecretsView>("POST", `app/hubs/${enc(hubId)}/projects/${enc(project)}/secrets/${enc(name)}/send`, { agents }, undefined, 30_000),
  revokeProjectSecret: (hubId: string, project: string, name: string) =>
    request<ProjectSecretsView>("DELETE", `app/hubs/${enc(hubId)}/projects/${enc(project)}/secrets/${enc(name)}`),
  /** What agents may do on computers you decide for (v0.21.21 hubs). */
  actionGrants: (hubId: string, state = "active") =>
    request<{ grants: ActionGrant[] }>("GET", `app/hubs/${enc(hubId)}/action-grants${state ? `?state=${enc(state)}` : ""}`),
  revokeActionGrant: (hubId: string, id: string) =>
    request<ActionGrant>("POST", `app/hubs/${enc(hubId)}/action-grants/${enc(id)}/revoke`, {}),
  /** hubs from v0.21.1: figures over the last runs, a step's log, scores, two runs side by side */
  workflowStats: (hubId: string, ref: string, opts: { limit?: number; version?: number } = {}) => {
    const q = new URLSearchParams();
    if (opts.limit) q.set("limit", String(opts.limit));
    if (opts.version) q.set("version", String(opts.version));
    const s = q.toString();
    return request<WorkflowStats>("GET", `app/hubs/${enc(hubId)}/workflows/${enc(ref)}/stats${s ? `?${s}` : ""}`);
  },
  workflowStepLog: (hubId: string, run: string, step: string) =>
    request<StepLog>("GET", `app/hubs/${enc(hubId)}/workflow-runs/${enc(run)}/steps/${enc(step)}/log`),
  evaluateWorkflowRun: (hubId: string, run: string, ev: { name: string; value: number; unit?: string; direction?: string; note?: string; step?: string }) =>
    request<RunEvaluation>("POST", `app/hubs/${enc(hubId)}/workflow-runs/${enc(run)}/evaluations`, ev),
  compareWorkflowRuns: (hubId: string, a: string, b: string) =>
    request<RunComparison>("GET", `app/hubs/${enc(hubId)}/workflow-runs/compare?a=${enc(a)}&b=${enc(b)}`),
  /** Saves a conversation the app rendered (.md or .jsonl) to Downloads and shows it. */
  /** path is empty when it was canceled meanwhile (no file then). */
  saveExport: (id: string, name: string, content: string) => request<{ path: string }>("POST", "app/export", { id, name, content }),
  /** Calls an export off: no file is left, or path says where it already is. */
  cancelExport: (id: string) => request<{ path: string }>("POST", "app/export/cancel", { id }),
  /** One line in that voice, as WAV audio, to try it before saving (the key typed, else the one kept). */
  previewVoice: async (input: { tts_provider: string; tts_speaker: string; tts_rate: number; tts_model?: string; tts_region?: string; tts_key?: string; lang: string }): Promise<Blob> => {
    const r = await fetch("app/voice/preview", {
      method: "POST", credentials: "same-origin",
      headers: { "Content-Type": "application/json", Accept: "audio/wav, application/json" }, body: JSON.stringify(input),
    });
    if (!r.ok) {
      let e: { error?: string; message?: string; suggestion?: string } = {};
      try { e = await r.json(); } catch { /* non-JSON */ }
      throw new ApiError(e.message || `HTTP ${r.status}`, r.status, e.error, e.suggestion);
    }
    return r.blob();
  },
  /** Looks at the hubs for newer settings (set on another device), then answers as voice(). */
  voiceSync: () => request<VoiceInfo>("POST", "app/voice/sync", {}),
  /** A call with one agent, in the person's chat with it (peer: their address there). */
  voiceStart: (hubId: string, agent: string, peer: string | undefined, lang: string, callId?: string) =>
    request<VoiceInfo>("POST", "app/voice/start", { hub_id: hubId, agent, peer, lang, call_id: callId }),
  callPresence: (hub: string, available: boolean) => request<{ calls: AgentCall[] }>("PUT", `app/hubs/${enc(hub)}/calls/presence`, { available }),
  callAction: (hub: string, id: string, action: string, extra: { urgent?: boolean; bypass_quiet?: boolean } = {}) => request<AgentCall>("POST", `app/hubs/${enc(hub)}/calls/${enc(id)}/action`, { action, ...extra }),
  callPolicy: (hub: string) => request<CallPolicy>("GET", `app/hubs/${enc(hub)}/call-policy`),
  setCallPolicy: (hub: string, p: CallPolicy) => request<CallPolicy>("PUT", `app/hubs/${enc(hub)}/call-policy`, p),
  voiceStop: (callId?: string) => request<VoiceInfo>("POST", "app/voice/stop", { call_id: callId }),
  voiceMute: (muted: boolean, callId?: string) => request<VoiceInfo>("POST", "app/voice/mute", { muted, call_id: callId }),
  voiceEvents: (after: number) => request<VoiceEvents>("GET", `app/voice/events?after=${after}`),
  /** How loud you (in) and the voice (out) are now, 0..1; available false
   *  when this App cannot say (then the call picture moves by state). */
  voiceLevels: () => request<{ available: boolean; in: number; out: number }>("GET", "app/voice/levels"),
  /** Notices shown on this computer (the desktop app; `available` false in a browser). */
  notices: () => request<NoticeState>("GET", "app/notices"),
  /** What is on screen: the window in front, the conversation in it. Coming to one marks its notices read. */
  /** 专注模式: the desktop app's window in full screen, or back. */
  windowFullscreen: (on: boolean) => request<void>("PUT", "app/window/fullscreen", { on }),
  noticeFocus: (f: { front: boolean; hub?: string; target?: string }) => request<void>("PUT", "app/notices/focus", f),
  /** What still waits for you on a workspace (open needs-you notices, newest first) and its badge: the 待处理 list. */
  openNotices: (hubId: string) => request<NoticeFeed>("GET", `app/hubs/${enc(hubId)}/notices/open`),
  /** Marks as read what leads to target ("" or absent: all). Reading settles what is not an ask, a decision or an approval. */
  readNotices: (hubId: string, target?: string) => request<{ changed: number }>("POST", `app/hubs/${enc(hubId)}/notices/read`, target ? { target } : {}),
  noticePrefs: (hubId: string) => request<NoticePrefs>("GET", `app/hubs/${encodeURIComponent(hubId)}/notice-prefs`),
  setNoticePrefs: (hubId: string, p: NoticePrefs) => request<NoticePrefs>("PUT", `app/hubs/${encodeURIComponent(hubId)}/notice-prefs`, p),
  /** The language these pages show, for what the desktop app draws itself (its tray menu). */
  putUILang: (lang: import("@/lib/i18n").Lang) => request<{ lang: string }>("PUT", "app/ui-lang", { lang }),
  // Workspaces of a hub's server (hubs from v0.19.9 serve several at /w/<name>)
  workspaces: (hubId: string) =>
    request<WorkspaceState>("GET", `app/hubs/${enc(hubId)}/workspaces`),
  createWorkspace: (hubId: string, name: string, displayName: string) =>
    request<Hub>("POST", `app/hubs/${enc(hubId)}/workspaces`, { name, display_name: displayName }),
  serverMachines: (hubId: string) =>
    request<{ machines: ServerMachine[] }>("GET", `app/hubs/${enc(hubId)}/server-machines`),
  addMachineFrom: (hubId: string, fromHub: string, machineId: string) =>
    request<{ joined: string; machine_node?: string }>("POST", `app/hubs/${enc(hubId)}/machines/add-from`, { from_hub: fromHub, machine_id: machineId }),
  /** signal: cancelling stops it on this computer too (the request ends). */
  connectAccounts: () => request<{ accounts: { id: string; name: string }[] }>("GET", "app/local/connect/accounts"),
  localConnect: (name = "") => request<LocalConnectStatus>("GET", `app/local/connect?${new URLSearchParams({ name })}`),
  enableConnect: (account: string, name = "", signal?: AbortSignal) => request("POST", `app/local/connect?${new URLSearchParams({ name })}`, { account }, signal),
  disableConnect: (name = "") => request("DELETE", `app/local/connect?${new URLSearchParams({ name })}`),
  connectQR: (name = "") => request<{ image: string }>("GET", `app/local/connect/qr?${new URLSearchParams({ name })}`),
  startLocalHub: (input: StartLocalHubInput, signal?: AbortSignal) =>
    request<StartLocalHubResult>("POST", "app/local/hub", input, signal),
  stopLocalHub: (name?: string) =>
    request<{ stopped: true }>("POST", "app/local/hub/stop", name ? { name } : undefined),
};

/** A cc-switch provider (keys are never sent to the page). */
export interface ProviderInfo { ref: string; id: string; name: string; app: string; current?: boolean; host?: string; model?: string }
export interface ProviderList { cc_switch: boolean; providers: ProviderInfo[]; error?: string }
/** provider: "" follows this computer; "cc-switch:<id>" is pinned; "env_file" is a custom address
 *  (`manual`: its address, model and Codex protocol; never its key, only whether there is one). */
export interface AgentProvider { local: boolean; provider: string; harness?: string; env_host?: string; manual?: ManualInfo }
export type WireAPI = "chat" | "responses";
export interface ManualInfo { base_url: string; model?: string; wire_api?: WireAPI; has_key: boolean }
/** A custom address to save: the key every time (it is never read back); wire_api only for Codex. */
export interface ManualProvider { base_url: string; api_key: string; model?: string; wire_api?: WireAPI }

/** How messages are translated: the service, and which ones have a key. */
export type TranslateConfig = { provider: "deepl" | "google" | "openai"; base_url?: string; model?: string; keys: Record<string, boolean> };

/** An export the App's renderer makes for an agent (page.export). */
export interface PageRenderJob { id: string; hub_id: string; page_id: string; action: string; version: number; args?: Record<string, unknown> }
/** Its file (base64), or why not. */
export interface PageRenderResult { media_type?: string; data?: string; width?: number; height?: number; pages?: number; error?: { code: string; message: string; retryable?: boolean } }

// Keep unfiltered legacy calls typed as full lists, while count queries
// explicitly return a count-only response.
function listPageRecords(hubId: string, id: string, collection?: string): Promise<PageRecordList>;
function listPageRecords(hubId: string, id: string, collection: string | undefined, query: PageRecordQuery | undefined): Promise<PageRecordList | PageRecordCount>;
function listPageRecords(hubId: string, id: string, collection?: string, query?: PageRecordQuery): Promise<PageRecordList | PageRecordCount> {
  return request("GET", `app/hubs/${enc(hubId)}/pages/${enc(id)}/data?${pageQueryParams(collection, query)}`);
}
export function pageQueryParams(collection?: string, query?: PageRecordQuery): URLSearchParams {
  const p = new URLSearchParams();
  if (collection) p.set("collection", collection);
  const invalid = (message: string) => Object.assign(new Error(message), { code: "invalid_argument" });
  if (query !== undefined) {
    if (!query || typeof query !== "object" || Array.isArray(query)) throw invalid("query must be an object");
    p.set("query_version", "1");
    for (const key of ["fields", "where", "sort"] as const) {
      const value = query[key];
      if (value === undefined) continue;
      if (typeof value !== "string" && !(Array.isArray(value) && value.every(x => typeof x === "string"))) throw invalid(`${key} must be a string or string array`);
      if (key === "where") {
        for (const condition of typeof value === "string" ? [value] : value) p.append(key, condition);
      } else p.set(key, typeof value === "string" ? value : value.join(","));
    }
    if (query.limit !== undefined) {
      if (!Number.isInteger(query.limit)) throw invalid("limit must be an integer");
      p.set("limit", String(query.limit));
    }
    if (query.after !== undefined) {
      if (typeof query.after !== "string") throw invalid("after must be a cursor string");
      p.set("after", query.after);
    }
    if (query.count !== undefined) {
      if (typeof query.count !== "boolean") throw invalid("count must be boolean");
      p.set("count", String(query.count));
    }
  }
  return p;
}
