/** GET/PUT /v1/console/voice. Keys are private to the member's devices. */
export interface VoiceSettings {
  llm_base_url?: string; llm_model?: string; llm_key?: string;
  tts_provider?: string; tts_speaker?: string; tts_rate?: number;
  tts_model?: string; tts_region?: string; tts_keys?: Record<string, string>;
  /** Omitted preserves the recognition key; empty clears its separate value. */
  asr_key?: string;
  updated_at: string;
}

// Types mirror internal/api (the hub's JSON contract).
export interface Binding { harness?: string; session_id?: string; environment?: string; workdir?: string }
export interface Delivery { mode: string; url?: string; has_secret?: boolean; params?: Record<string, string> }

/** What a node is. `machine` is a machine node (`xxx-machine`), not shown as a node. */
export type AgentKind = "agent" | "shell" | "human" | "machine";
export type RuntimeAccess = "readonly" | "workspace" | "full";
/** app: chosen for this node in the App; self: reported by the session itself. */
export type ModelSource = "app" | "self" | "configured" | "cli-config" | "observed" | "default" | "provider";
/** pinned: chosen for this node; machine: the machine's current setting; env_file: entered by hand; missing: the pinned one is gone. */
export type ProviderSource = "pinned" | "machine" | "env_file" | "missing";
/** One usage window of a plan (5 hours, 7 days, ...). */
export interface QuotaBalance { currency: "USD"; limit?: number; remaining?: number; unlimited?: boolean }
export interface QuotaWindow {
  /** Key spending allowance, not a time window or total account credit. */
  balance?: QuotaBalance;
  name: string;
  label?: string;
  /** share used, 0..1 (remaining is 1 - used) */
  used: number;
  /** absent when the source does not say */
  resets_at?: string;
  /** "allowed" or "warning" (legacy "allowed_warning") while still usable; other statuses refuse work. */
  status?: string;
  /** the window's length (5 hours: 18000; a week: 604800) */
  duration_sec?: number;
  /** the models it counts, when it is one model's bucket (e.g. "opus") */
  model_scope?: string;
}
/** Why the last read failed (or "ok"); absent from older hubs. */
export type QuotaStatus = "ok" | "unsupported" | "no_credentials" | "auth_required" | "throttled" | "transient_error" | "schema_changed";
export interface Quota {
  /** Usage borrowed from the same owner/provider/plan/account; no donor name is exposed. */
  shared?: boolean;
  shared_at?: string;
  source: "claude" | "codex" | string;
  /** the last successful read; zero (year 1) when there never was one */
  at: string;
  /** empty when there never was a successful read */
  windows: QuotaWindow[];
  /** whose usage: codex, claude, opencode_go, minimax; unknown: no supported source on this connection */
  provider?: string;
  /** an opaque reference to the login on that computer (no path, account or token) */
  profile_ref?: string;
  /** the computer it was read on */
  machine_id?: string;
  /** how it was read: native, event, cache, official_api */
  source_kind?: string;
  status?: QuotaStatus | string;
  /** when it was last tried (at is the last success) */
  checked_at?: string;
  error_code?: string;
  /** chatgpt_subscription, claude_subscription, go, coding_plan */
  plan?: string;
}
/** What the node runs unless told otherwise; absent on nodes reported by old runners. */
export interface EncryptedProvider { id: string; from: string; body: string }
export interface ProviderOption { ref: string; name: string; host?: string; model?: string }
export interface RunSettings {
  /** the provider chosen from the App for an agent on another computer. Absent: unmanaged by
   *  the hub; "": follow its computer; "cc-switch:<id>"; "custom": a custom address, private to
   *  that computer (its key was sealed for the agent) */
  provider?: string;
  /** present while a sealed key waits for its runner to take it (it applies before its next task) */
  provider_encrypted?: EncryptedProvider;
  /** present while a provider the hub keeps (encryption off, i119) waits for its runner to fetch it */
  provider_hub?: { id: string; from: string };
  model?: string;
  effort?: string;
  /** Agent owner's choice; omitted on old hubs means disabled. */
  mcp_tools?: boolean;
  /** permission level chosen by the node's owner ("" follows the machine); only its owner may change it */
  access?: RuntimeAccess | "";
  /** the App's last request to list the provider's models again (a time); runners with "models_refresh" ask when it changes */
  models_refresh?: string;
  /** the member's model provider its custom provider came from, and the version of its key (i115) */
  provider_ref?: { id: string; key_version?: number };
}

/** One of the member's model providers (i115), as the App's backend lists it:
 *  never the key, only whether this device can open it and its last four characters. */
/** Local App connection test; older App backends omit models_source. */
export interface ModelProviderTestResponse { models: RuntimeModel[]; models_source?: "provider" | "catalog" }

export interface ModelProvider {
  id: string;
  name: string;
  /** a catalogue id (opencode_go, deepseek, kimi, minimax, zhipu, qwen, doubao, openrouter) or "custom" */
  vendor: string;
  anthropic_base?: string;
  openai_base?: string;
  small_model?: string;
  models?: RuntimeModel[];
  models_at?: string;
  key_version: number;
  key_readable: boolean;
  key_hint?: string;
  /** this device sealed the key again for the member's devices now */
  rewrapped?: boolean;
  /** the workspace's copy of its vendor, addresses or small model is not what was sealed with the key (the sealed ones are shown and used) */
  settings_changed?: boolean;
  /** saved before its addresses were sealed with its key: used only once saved again with the key */
  seal_again?: boolean;
  /** who keeps the key (i119): "e2e", sealed for the member's devices, or "hub", kept by the hub (its administrator could read it) */
  custody?: "e2e" | "hub";
  /** the hub kept the key but its own key file is gone: enter the key again */
  key_lost?: boolean;
  /** sealed for the member's devices, but the workspace has encryption off now: usable once handed to the hub (after the person agrees) */
  move_to_hub?: boolean;
  created_at: string;
  updated_at: string;
}
/** What the node actually runs; absent on nodes reported by old runners. */
/** A model a CLI offers: the id --model takes, a display name, the efforts it supports. */
export interface RuntimeModel { id: string; name?: string; efforts?: string[] }
export interface MCPServer { name: string; transport: string; host?: string; scope: "user" | "project" | "plugin"; enabled?: boolean }
export interface ToolSkill { name: string; description?: string; scope: "user" | "project"; managed_by?: string }
export interface ToolPlugin { name: string; marketplace?: string; enabled: boolean }
export interface RunnerSlots {
  /** how many run now, or the limit when fewer run (after the limit was
   *  lowered, running ones finish: then above limit) */
  max_concurrent: number;
  /** the limit in force (runners newer than v0.23.9; older: max_concurrent) */
  limit?: number;
  in_use: number;
  waiting: number;
  at: string;
  queue?: { message_id: string; position: number }[];
}
/** How many agent CLIs a computer's runner runs at once (shared between
 *  its workspaces), and how many run and wait now. */
/** Owner-only folder additions through a computer's machine connection. */
export interface MachineDirsChange {
  dirs: string[]; changed: boolean; already_allowed?: string[]; not_listed?: string[]; via?: "here" | "ssh" | "wsl" | "node";
}
export interface MachineConcurrency {
  limit: number;
  in_use: number;
  waiting: number;
  /** where limit comes from: machine.yaml's setting (from the App or myco
   *  machine concurrency), the runner's --max-concurrent, or the default */
  source: "setting" | "flag" | "default";
  flag?: number;
  /** the highest limit it takes */
  ceiling: number;
}
export interface Runtime {
 machine_health?: MachineHealth;
  runner_instance?: string;
  restarting_until?: string;
  runner_slots?: RunnerSlots;
  cli: string;
  cli_version?: string;
  /** Private account email; returned only to its owner and workspace admins. */
  account?: string;
  model?: string;
  model_source?: ModelSource;
  /** reasoning effort (low/medium/high/... depends on the CLI) */
  effort?: string;
  effort_source?: ModelSource;
  access?: RuntimeAccess;
  /** the highest access its machine lets the owner choose (spawn.max_access); absent from older runners */
  max_access?: RuntimeAccess;
  /** model provider's name (never its key): "magpie 网关", the cc-switch provider's name, or the host */
  provider?: string;
  /** where its requests go, host:port only (runners that report it) */
  provider_host?: string;
  /** who serves its model: "anthropic", "openai" or a third party's host name only (runners from v0.25.26) */
  provider_vendor?: string;
  /** a machine node: what each agent CLI started there goes through (runners from v0.25.26) */
  cli_providers?: { cli: string; vendor: string; models?: string[] }[];
  /** the providers its computer offers (cc-switch, never a key), when its runner can switch them remotely */
  providers?: ProviderOption[];
  provider_source?: ProviderSource;
  /** plan usage, when the CLI writes it on this computer */
  quota?: Quota;
  /** what its runner supports beyond the basics; absent from older runners ("remote_provider": its provider can be switched from the App) */
  // fork / fork_pending / fork_unsupported describe verified session-copy support.
  features?: string[];
  /** why its runner went offline, said as it stopped: "stopped" (absent from older runners and while it runs) */
  away?: "stopped" | string;
  /** where its runner runs when that explains going offline: "wsl" */
  env?: "wsl" | string;
  /** the models its CLI offers on that computer, in the CLI's order (Codex; runners from v0.21.1) */
  models?: RuntimeModel[];
  /** where models came from: "provider" (the vendor of its API key listed them, at models_at), "catalog" (myco's built-in list: the vendor could not be asked yet) or "cli" (the CLI's own list); absent from older runners */
  models_from?: "provider" | "catalog" | "cli" | string;
  models_at?: string;
  mcp?: MCPServer[];
  skills?: ToolSkill[];
  plugins?: ToolPlugin[];
  tool_warnings?: string[];
}
export interface Skill { name: string; summary?: string; examples?: string[] }

/** A project: nodes working together on a goal (hubs from v0.18.25). */
export interface ProjectStorage {
 files_used?: number; files_max?: number; bytes_used?: number; bytes_max?: number;
 docs_used?: number; docs_max?: number; files_max_override?: number; bytes_max_override?: number;
 can_manage_storage?: boolean;
}
export interface Project extends ProjectStorage {
  skills_protocol?: number;
  name: string; title: string; goal?: string; brief?: string;
  links: ProjectLink[];
  visibility: "members" | "team";
  owner?: string; owner_id?: string; archived?: boolean;
  created_at: string; updated_at: string;
  members: ProjectMember[];
  docs: ProjectDoc[];
  /** edit the content (owner, admins, coordinators); manage it (people) */
  can_edit: boolean; can_manage: boolean;
  /** its member groups, in order (hubs from v0.21.34: always present
   *  there, even empty; absent before, and the App then groups nothing) */
  groups?: string[];
  /** the computers (ids) its coordinators may start agents on (hubs from
   *  v0.21.2; absent before) */
  machines?: string[];
  /** Absent on older workspaces; only people managing the project may change it. */
  coordinator_invites?: boolean;
  coordinator_automations?: boolean;
  /** the project's memory document, with its body (hubs from v0.21.10;
   *  absent before): what members learned and all keep in mind */
  memory?: ProjectDoc;
}
export interface ProjectLink { title?: string; url: string }
export interface ProjectMember {
  name: string; role: "member" | "coordinator"; note?: string; added_by?: string; added_at: string;
  /** its group in this project ("" or absent: none) */
  group?: string;
  /** its card, when the viewer may see the node */
  agent?: Agent;
}
/** One step of a task's run (GET …/messages/{id}/trace). */
export interface TraceStep {
  /** Runner observation time, Unix ms; Hub event.at is later ingestion time.
   * Cross-host subtraction requires measured clock-skew bounds. */
  observed_at_ms?: number;
  kind: "text" | "thinking" | "tool" | "tool_result" | "usage" | "error" | "output" | "delta" | "task" | string;
  /** output: stdout/stderr; delta: text/thinking (pieces share a block id). */
  stream?: string;
  text?: string; tool?: string; id?: string; input?: string; output?: string; failed?: boolean;
  /** task: a background task (a helper agent, a command left running):
   * running, then completed, failed or stopped; tool is its type. */
  status?: string;
  input_tokens?: number; output_tokens?: number; cost_usd?: number; duration_ms?: number;
}
export interface TraceEvent { seq: number; kind: string; data: TraceStep; at?: string }
export interface Trace { message: string; status: string; events: TraceEvent[] }
export interface ProjectDoc {
  name: string; size: number; updated_by?: string; updated_at: string; body?: string;
  /** set for uploaded files (from v0.18.29) */
  content_type?: string;
  /** not text: download it (files/{name}) */
  binary?: boolean;
}
export interface Agent {
  /** Current bound-machine owner, only from /v1/me; absent means unknown. */
  machine_owner_id?: string;
  /** only from /v1/me: that owner came from an administrator's transfer the computer has not confirmed */
  machine_owner_unconfirmed?: boolean;
  /** only from /v1/me: that owner's name */
  machine_owner?: string;
  updating?: boolean;
  /** what it is watching for in the background (myco watch); absent on older hubs */
  watching?: number;
  goal?: GoalBrief;
  id: string; name: string; display_name?: string; aliases?: string[]; description: string;
  /** the face people chose: "look:c3-p1-f2-s1" (a drawn one) or "pic:<hash>"
   *  (a picture: GET /v1/agents/{name}/avatar); absent = drawn from the id */
  avatar?: string;
  status_text?: string; status_at?: string;
  /** names of skills (hubs before skills: the only list) */
  capabilities: string[];
  /** what others can pick it for; absent on hubs before v0.18.21 */
  skills?: Skill[];
  /** team (everyone on the hub) or private (only its owner and their agents); absent = team */
  visibility?: "team" | "private";
  labels: string[];
  binding: Binding; delivery: Delivery; allow_from: string[]; enrolled_by?: string; invited_by?: string;
  online: boolean; created_at: string; last_seen_at?: string;
  kind?: AgentKind; machine_id?: string; runtime?: Runtime;
  /** the model and effort chosen for this node in the App ("" = follow the
   *  computer's setting); from v0.19.5, and only those who may manage it */
  run_settings?: RunSettings;
  /** the person who added it (member name) */
  owner?: string; owner_id?: string;
  /** its resume line's state, for those who may manage it (hubs from
   *  v0.19.5; absent on older hubs and before a line is made) */
  resume?: AgentResume;
}
/** An agent's resume line: running its command in a new sandbox brings the
 *  same agent (same name, id and history) back. */
export interface AgentResume {
  created_at: string;
  last_used_at?: string;
  /** the sandbox it was last run in */
  last_used_env?: string;
}
/** A real computer (or server) that runs nodes. Cloud sessions are not machines. */
export interface MachineProcess { pid: number; name: string; created: string; cpu: number; memory: number; agent?: string; suspicious: boolean; ref?: string }
export interface MachineHealth { owner_id?: string; incident?: string; at: string; runner_instance: string; complete: boolean; alert: boolean; load_ratio: number; load_metric: "load1_per_core" | "cpu_busy" | ""; cores: number; memory_total: number; memory_available: number; processes: MachineProcess[] }
export interface Machine {
 project_skills?: boolean;
 machine_health?: MachineHealth;
 can_stop_process?: boolean;
  updating?: boolean;
  id: string; name: string; hostname: string;
  os: "darwin" | "linux" | "windows" | "cloud";
  arch?: string; myco_version?: string;
  online: boolean; last_seen_at?: string;
  /** False when the runner is too old or not running; such a machine cannot spawn. */
  can_spawn: boolean;
  /** its machine node's name (a provider is sealed for it; hubs with model providers) */
  node?: string;
  /** Names of the nodes on it (machine nodes excluded). */
  agents: string[];
  /** Its runners predate machine reporting: grouped by host name, cannot be renamed. */
  legacy?: boolean;
  /** whose machine it is (member name) */
  owner?: string; owner_id?: string;
  /** an administrator gave it to owner on the hub and the computer has not
   *  confirmed it yet (myco machine owner confirm, run there): until then
   *  owner cannot allow more folders on it or change its limits */
  owner_unconfirmed?: boolean;
  /** How its runner runs in the background, as the computer said when it
   *  joined (hubs after v0.24.27; absent when it never said). manager:
   *  launchd, systemd, systemd-system, windows-logon, detached (started
   *  without a service: stops at reboot) or none; error: why the service
   *  could not be installed. */
  service?: MachineService;
}
export interface MachineService { manager?: string; error?: string }
export interface MachineRemoveResult { machine: Machine; removed: string[]; dry_run: boolean }
/** Automations (hubs from v0.19.22): a task sent, as its owner, to one
 *  agent on a schedule or when its webhook is called. */
/** A link saved for later (POST /v1/read-later, hubs from v0.24.19). */
export interface ReadLaterSave { url: string; title?: string; note?: string; tags?: string[]; source?: string; page?: string }
export interface ReadLaterSaved {
  page: Page; page_created?: boolean; id: string; collection: string; version?: number;
  result: "saved" | "restored" | "already"; handed_to?: string;
}
export interface AutomationSchedule { cron: string; tz?: string }
/** An automation of yours whose latest run was skipped because the last
 *  task it sent is not finished, until a later run is sent (GET exchanges,
 *  in your chat with its agent; hubs from v0.24.19). */
export interface SkippedAutomation { id: string; name: string; at: string; reason: string }

export interface AutomationRun {
  id: string; automation_id: string; at: string;
  trigger: "schedule" | "webhook" | "manual" | "condition matched"; outcome: "sent" | "skipped" | "failed";
  message_id?: string; error?: string;
  /** what a webhook call carried (hubs from v0.20.18); in a list of runs
   *  without its body: appApi.automationRun has it */
  request?: WebhookRequest;
  /** the workflow run it started (a workflow automation) */
  workflow_run?: string;
}
export interface WebhookRequest { content_type?: string; headers?: Record<string, string>; body?: string; size: number }
/** A web page published to a hub (hubs from v0.19.24): a folder of static
 *  files, in versions, opened in the App's page panel. */
export interface PageVersion { n: number; entry: string; files: number; size: number; sha256: string; by: string; at: string }
export interface Page {
  attachments_version?: number;
  id: string; name: string; project?: string; publisher: string; version: number; entry: string; url: string;
  versions: PageVersion[]; created_at: string; updated_at: string; can_manage: boolean;
  /** who may change its records (hubs from v0.22.2): "managers", or everyone who sees it (absent); read_only: not you */
  editors?: "managers"; read_only?: boolean;
  /** the agent its owner chose to handle its work (hubs from v0.24.19): myco.send goes there */
  handler?: string;
  /** a server on its publisher's computer (port there), forwarded while
   *  `myco page serve` runs; online: forwarded now */
  live?: boolean; port?: number; online?: boolean;
  /** the template it was made from (hubs from v0.20.5) */
  /** the app it was made from; latest: the app's newer version (hubs from v0.20.7) */
  template?: { id: string; slug: string; name: string; version: string; permissions?: string[]; os?: string[]; net?: string[]; latest?: string; requires_isolation?: boolean; host_capabilities?: string[];
    /** hubs from v0.22.9: permissions and os are all it declares (the App refuses the rest; not said for a page of myco's own apps kept from before declarations); official: one of myco's own */
    declares?: boolean; official?: boolean };
}
/** A template in the workspace's library (hubs from v0.20.5): official
 *  ones (myco's own) first. */
export interface Template {
  locales?: Record<string, { name?: string; description?: string }>;
  id: string; slug: string; name: string; description?: string; kind: string; version: string; publisher: string;
  /** its shelf (hubs from v0.20.6): office, dev, tools, life, creative, game, other */
  category?: string;
  /** its icon, SVG markup (hubs from v0.20.7): shown as a mask, tinted */
  icon?: string;
  official?: boolean; requires_isolation?: boolean; host_capabilities?: string[]; can_manage: boolean; guide?: string; permissions?: string[]; os?: string[]; net?: string[]; export?: string[];
  /** its screenshots (hubs from v0.21.5): paths in its folder, a dark one
   *  beside when there is one; a workspace's own list them when got alone */
  shots?: { src: string; dark?: string }[];
  data?: Record<string, { fields: Record<string, string>; single?: boolean }>;
  versions: { version: string; files: number; size: number; by: string; at: string }[];
  created_at: string; updated_at: string;
}
/** What opening a page gives: where its files are served (a loopback origin
 *  of the App's own), for which version. */
export interface PageOpen { url: string; lease?: string; isolated?: boolean; recovery?: boolean; storage_scope?: string; version: number; latest: number; name: string; entry: string; live?: boolean; online?: boolean; port?: number }
/** A page's shared state (the bridge's myco.update): null before anyone wrote. */
export interface PageState { state: unknown; version: number; updated_by?: string; updated_at?: string }

/** What a conversation keeps at hand (置顶; hubs from v0.20.3): a web
 *  address, a file, or one of its messages. Both parties see the same. */
/** Something a person should hear about (GET /v1/console/notices, hub
 *  v0.21.21+). The hub decides once whether it is announced (`announce`;
 *  when not, `quiet` says why), so every device agrees. */
export type NoticeKind =
  | "asking" | "decision" | "approval" | "failed" | "run_failed" | "stuck"
  | "answered" | "said" | "mention"
  | "progress";
export type NoticeTier = "needs_you" | "results" | "activity";

export interface Notice {
  seq: number;
  id: string;
  kind: NoticeKind;
  tier: NoticeTier;
  key: string;
  ref?: string;
  /** Where it leads: "agent:<name>", "project:<name>", "workflow:<id>?run=<run>", "superagent". */
  target?: string;
  project?: string;
  actor?: string;
  subject?: string;
  message_id?: string;
  announce: boolean;
  quiet?: "tier" | "muted" | "paused" | "quiet_hours" | "off" | "node_type";
  created_at: string;
  read_at?: string;
  resolved_at?: string;
  message?: Message;
}

export interface NoticeFeed {
  notices: Notice[];
  /** Read after this next time. */
  last: number;
  /** Open needs-you notices. */
  badge: number;
}

/** What a person chose (GET/PUT /v1/console/notice-prefs). */
export interface NoticePrefs {
  off?: boolean;
  tiers?: Partial<Record<NoticeTier, boolean>>;
  /** Minutes from midnight in an IANA zone; from > to spans the night. */
  quiet?: { from: number; to: number; zone?: string };
  paused_until?: string;
  /** Scope ("agent:<name>", "project:<name>", "workflow:<id>", "superagent") → when the mute ends ("0001-01-01T00:00:00Z": never). */
  mutes?: Record<string, string>;
  updated_at?: string;
}

export interface Pin {
  id: string;
  kind: "link" | "file" | "message";
  title: string;
  /** the address (link), the message's id (message) */
  target?: string;
  file?: Attachment;
  added_by: string;
  at: string;
}
export interface PinList { a: string; with: string; pins: Pin[]; max: number }
/** A page's records (hubs from v0.20.5). */
/** Record queries require the host's data-query feature. Fields/sort accept CSV or arrays. */
export interface PageRecordQuery {
 fields?: string | string[]; where?: string | string[]; sort?: string | string[];
 limit?: number; after?: string; count?: boolean;
}
export interface PageRecordList { records: PageRecord[]; seq: number; next?: string; query_version?: number }
export interface PageRecordCount { count: number; seq: number; query_version: number }
export interface PageRecord { collection: string; id: string; data: Record<string, unknown>; version: number; updated_by?: string; updated_at: string }
export interface PageChange { seq: number; collection: string; record: string; op: "put" | "delete"; data?: Record<string, unknown>; version: number; by?: string; at: string }
export interface PageChanges { changes: PageChange[]; seq: number; reset?: boolean }
export interface PinCreate { a?: string; with: string; kind: Pin["kind"]; title?: string; target?: string; file?: Attachment }

export interface Automation {
  id: string; name: string; owner: string; from: string; to: string; project?: string; body: string;
  starts_at?: string; ends_at?: string; once?: boolean; disabled_reason?: string; created_by?: string; approved_by?: string;
  schedule?: AutomationSchedule; webhook: boolean; webhook_url?: string; skip_if_busy: boolean; enabled: boolean;
  created_at: string; updated_at: string; next_run_at?: string; last_run?: AutomationRun;
  /** It starts this workflow instead of sending a task (hubs from v0.21). */
  workflow?: string; workflow_name?: string; inputs?: Record<string, string>;
}
export interface AutomationRequest {
  name?: string; to?: string; project?: string; body?: string;
  starts_at?: string; ends_at?: string; once?: boolean;
  schedule?: AutomationSchedule; clear_schedule?: boolean;
  webhook?: boolean; rotate_secret?: boolean; skip_if_busy?: boolean; enabled?: boolean;
  workflow?: string; inputs?: Record<string, string>;
}
export interface AutomationResponse { automation: Automation; webhook_secret?: string }

/** Workflows (hubs from v0.21): steps the workspace hands to agents,
 *  computers and people, in order. */
/** A JSON Schema (draft 2020-12): all of it is kept and checked by the
 *  hub; the App reads the common keywords. */
export interface WfSchema {
  type?: string | string[]; title?: string; description?: string; required?: string[];
  properties?: Record<string, WfSchema>; items?: WfSchema; enum?: unknown[]; default?: unknown; format?: string;
  [keyword: string]: unknown;
}
export interface WfStepDef {
  id: string; title?: string; agent?: string; role?: string; prompt?: string; computer?: string; run?: string; parse?: string;
  human?: string; options?: string[]; output?: WfSchema; outputSchema?: WfSchema; inputSchema?: WfSchema;
  timeout?: string; retry?: number; dispatch?: "first" | "all"; join?: "all" | { from: string[] };
}
export interface WfEdgeDef { from: string; to: string; when?: string; maxIterations?: number; else?: string; onError?: boolean; map?: Record<string, unknown> }
export interface WorkflowDef {
  name: string; title?: string; description?: string; tags?: string[]; group?: string; project?: string;
  inputs?: WfSchema; steps: WfStepDef[]; edges?: WfEdgeDef[]; entry?: string; allowUnboundedCycles?: boolean;
}
export interface Workflow {
  id: string; name: string; title?: string; tags?: string[]; group?: string; description?: string; project?: string; owner?: string; version: number; enabled: boolean;
  steps: number; active: number; run_counts?: WorkflowRunCounts; last_run?: WorkflowRun; definition?: WorkflowDef; created_at: string; updated_at: string;
}
export interface WorkflowRunCounts { total: number; running: number; waiting: number; succeeded: number; failed: number; cancelled: number }
export type RunStatus = "running" | "waiting" | "succeeded" | "failed" | "cancelled";
export type StepStatus = "running" | "waiting" | "done" | "failed" | "cancelled";
export interface RunStep {
  cancel_reason?: "run_ended" | "manual" | string;
  id: string; step: string; title?: string; kind: "agent" | "computer" | "human"; attempt: number; status: StepStatus;
  target?: string; message_id?: string; input?: string; payload?: unknown; output?: Record<string, unknown>; summary?: string; error?: string;
  retries?: number; bounced?: boolean; options?: string[]; started_at: string; ended_at?: string; due_at?: string;
  /** hubs from v0.21.1: send-backs, tasks sent, time taken (to now while open), cost */
  bounces?: number; attempts?: number; tasks?: string[]; duration_ms?: number; usage?: Usage;
}
export interface RunEvent { at: string; kind: string; step?: string; text: string }
/** What agents' runs cost, as their CLIs report it. */
export interface Usage { input_tokens?: number; output_tokens?: number; cost_usd?: number }
export interface RunMetrics {
  duration_ms: number; active_ms: number; waiting_ms: number; steps: number; done: number; failed: number;
  attempts: number; retries: number; bounces: number; usage?: Usage;
}
export interface RunArtifact {
  step: string; step_run: string; try: number; kind: "reply" | "progress"; message: string; from: string; at: string;
  file_id: string; name: string; size: number; content_type?: string;
}
export interface RunEvaluation {
  id: number; run: string; step?: string; name: string; value: number; unit?: string; direction?: "higher" | "lower" | "";
  note?: string; by?: string; at: string;
}
export interface WorkflowRetry { from?: string; resume_cancelled?: boolean }
export interface WorkflowRetryReport { resumed: string[]; skipped_unknown: string[]; skipped_manual: string[] }
export interface WorkflowRun {
  resume_cancelled_supported?: boolean; retry?: WorkflowRetryReport;
  id: string; workflow_id: string; name: string; version: number; project?: string; status: RunStatus;
  inputs?: Record<string, unknown>; owner?: string; by?: string; trigger?: string; error?: string; current?: string[];
  steps?: RunStep[]; events?: RunEvent[]; definition?: WorkflowDef; created_at: string; updated_at: string; ended_at?: string;
  /** hubs from v0.21.1 */
  duration_ms?: number; metrics?: RunMetrics; artifacts?: RunArtifact[]; evaluations?: RunEvaluation[];
}
export interface StepLogEntry {
  at: string; kind: "task" | "progress" | "reply" | "failure" | "event" | "stdout" | "stderr" | "trace" | string;
  sub?: string; try?: number; from?: string; text?: string; attachments?: Attachment[];
}
export interface StepLog { run: string; step: RunStep; entries: StepLogEntry[]; clipped?: boolean }
export interface Dist { n: number; avg: number; min: number; p50: number; p90: number; p95: number; max: number }
export interface WorkflowStepStats {
  step: string; title?: string; kind: string; runs: number; done: number; failed: number; retries: number; bounces: number;
  duration_ms: Dist; usage?: Usage; last_error?: string; last_error_run?: string; last_error_at?: string;
}
export interface WorkflowRunPoint {
  id: string; status: RunStatus; version: number; created_at: string; duration_ms: number; error?: string; failed_step?: string; cost_usd?: number;
}
export interface WorkflowStats {
  workflow: string; name: string; total: number; by_status: Partial<Record<RunStatus, number>>; success_rate: number; sample: number;
  version?: number; duration_ms: Dist; active_ms: Dist; waiting_ms: Dist; usage?: Usage; cost_per_run?: number;
  steps: WorkflowStepStats[];
  versions: { version: number; runs: number; succeeded: number; failed: number; cancelled: number; duration_ms: Dist }[];
  evaluations: { name: string; unit?: string; direction?: string; values: Dist; last: number; last_run: string }[];
  recent: WorkflowRunPoint[]; failures: WorkflowRunPoint[];
}
export interface RunCompareStep { status: StepStatus; runs: number; attempts: number; duration_ms: number; usage?: Usage; summary?: string; error?: string }
export interface RunComparison {
  a: { run: WorkflowRun; metrics: RunMetrics }; b: { run: WorkflowRun; metrics: RunMetrics }; same_version: boolean;
  steps: { step: string; title?: string; a?: RunCompareStep; b?: RunCompareStep; faster_in?: "a" | "b"; delta_ms: number; delta_cost_usd?: number }[];
  evaluations: { name: string; unit?: string; direction?: string; a?: number; b?: number; delta: number; better?: "a" | "b" }[];
}
export interface WorkflowApplyResponse { workflow: Workflow; created: boolean; changed: boolean; warnings?: string[] }
export interface WorkflowCheck { valid: boolean; problems?: string[]; warnings?: string[] }
export interface WorkflowDecision { run: WorkflowRun; step: RunStep }
export interface AutomationDetail { automation: Automation; runs: AutomationRun[] }
/** Handing a node over to another session (「换一个来接着做」, hubs after
 *  v0.19.22): the name and conversations stay, the session changes. */
export interface HandoverSide { binding: Binding; machine_id?: string; machine_name?: string; runtime?: Runtime }
export interface Handover {
  id: string; agent: string; at: string; by?: string; note?: string;
  from: HandoverSide; to: HandoverSide;
  /** waiting: a command made, nobody ran it yet; expired: not run in time, or another took over */
  state: "waiting" | "done" | "expired";
  done_at?: string;
  /** tasks that went back to the queue when it was taken */
  open_tasks: string[];
  /** the handover this one undid (a switch back) */
  back?: string;
  expires_at: string;
}
export interface HandoverLink { handover: Handover; url?: string; command?: string; command_ps1?: string }
export interface HandoverRequest { machine: string; cli?: string; dir?: string; model?: string; access?: RuntimeAccess; note?: string; back?: string }
export interface HandoverResult {
  handover: Handover;
  spawn?: { agent: string; session_id: string; cli: string; workdir: string; access: RuntimeAccess; reply: string };
}
export interface Attachment { file_id: string; name: string; size: number; sha256: string; content_type?: string }
export interface Message {
  parent_id?: string;
  reassign_note?: string;
  id: string; from: string; to: string; thread_id: string; reply_to?: string; after?: string; type: string; body: string;
  status: string; attempts: number; ever_delivered?: boolean; error?: string; broadcast_id?: string; project?: string; attachments?: Attachment[];
  /** the automation that sent it (hubs from v0.19.22) */
  automation?: string;
  /** On a task a workflow sent: its run (hubs from v0.21). */
  workflow?: string;
  /** On a reply: the structured result handed back with it. */
  result?: Record<string, unknown>;
  /** why the hub let it past its recipient's allow list ("project:<name>": a
   *  project with a terminal on that computer; hubs from v0.21.2) */
  granted_by?: string;
  /** the person behind the sender (member name) */
  from_owner?: string;
  /** a progress update asking the task's sender to decide (body: the
   *  question, then the choices as a numbered list) */
  ask?: boolean;
  /** on a task: the question it waits on */
  asking?: string;
  /** A held task waiting for a delegated reply. */
  held_for?: "reply";
  /** On a task: what its recipient thinks you may want to say next (v0.19.15+); the input offers it, Tab takes it. */
  suggest?: string;
  /** on a steer: the question it answers */
  answers?: string;
  /** end-to-end encrypted (decrypted by the app when it may read it) */
  e2e?: boolean;
  /** why the app could not decrypt it */
  unreadable?: string;
  /** when an accepted task last had activity: its runner touches it while the
   *  run goes on. Absent on hubs and messages without a runner. */
  active_at?: string;
  created_at: string; updated_at: string;
}
/** Another node a node exchanged messages with. */
export interface Peer { agent: string; messages: number; last?: Message }
export type State = "working" | "pending" | "idle" | "offline";
export interface AgentStatus { agent: Agent; state: State; queued: number; in_progress: number; held: number;
  /** what it is watching for in the background (myco watch; absent on
   *  older hubs): counted apart from held and queued */
  watching?: number;
  /** its goal at work (myco goal; absent on older hubs) */
  goal?: GoalBrief;
  /** held tasks waiting on a question to their sender (absent on older hubs) */
  asking?: number;
  /** acked tasks that show no life (the agent is away, or none was touched
   *  for 5 min under a runner / 30 in a session, or the session returned
   *  to inbox wait after its last task activity): open, not in in_progress,
   *  and not making it "working". Absent on hubs before v0.20.28. */
  stale?: number;
  stale_tasks?: string[];
  current?: Message[];
  /** how it receives right now: a session keeps `inbox wait` running, or a runner wakes the session per message */
  receiving?: "session" | "runner";
  /** the runner recently found the session in use and handed messages back */
  session_in_use?: boolean;
  /** a session's `myco inbox wait`: open now (a message reaches it at
   *  once), or closed (it is doing something else; it reads its inbox when
   *  it waits again); absent before it waited since the hub started, and on
   *  hubs before v0.24.4. inbox_wait_at: since when open, or when closed. */
  inbox_wait?: "open" | "closed";
  inbox_wait_at?: string;
  /** a session of it waits on a question to you in the session itself
   *  (Claude Code's AskUserQuestion, or ExitPlanMode: a plan to approve),
   *  as its hook said, since session_asking_at; hubs from v0.25.15 */
  session_asking?: string;
  session_asking_at?: string }
export interface Overview {
  generated_at: string; viewer: { kind: "agent" | "admin"; name?: string }; online_window_seconds: number;
  totals: { agents: number; working: number; pending: number; idle: number; offline: number };
  agents: AgentStatus[]; machines?: Machine[]; recent: Message[];
}
export interface Session {
  hub: string; version: string; agent?: string; admin: boolean;
  hub_version?: string; latest_version?: string; update_available?: boolean;
}
export type ViewAs = "agent" | "admin";

async function get<T>(path: string): Promise<T> {
  const r = await fetch(path, { credentials: "same-origin", headers: { Accept: "application/json" } });
  const text = await r.text();
  let data: unknown = null;
  try { data = text ? JSON.parse(text) : null; } catch { /* non-JSON */ }
  if (!r.ok) {
    const e = data as { message?: string; suggestion?: string } | null;
    throw new Error([e?.message || `HTTP ${r.status}`, e?.suggestion].filter(Boolean).join(" — "));
  }
  return data as T;
}

export const api = {
  session: () => get<Session>("api/session"),
  overview: (as: ViewAs) => get<Overview>(`api/overview?as=${as}`),
  thread: (id: string, as: ViewAs) => get<{ messages: Message[] }>(`api/threads/${encodeURIComponent(id)}?as=${as}`),
};

/** A person on a hub. Members manage what they own; owner and admins manage everything. */
export type MemberRole = "owner" | "admin" | "member";
export interface Member { id: string; name: string; display_name?: string; role: MemberRole; created_at: string; removed?: boolean }
/** Who this app is on a hub (absent on hubs without members). */
/** One device (app) of a person on a hub: its own credential. */
export interface Device { id: string; name: string; active: boolean; created_at: string; last_used_at?: string }
/** A hub's backups (its owner; hubs from v0.21.12). */
export interface Backup { name: string; size: number; created_at: string }
export interface Backups { backups: Backup[]; keep: number; daily: boolean; restore?: string }
export interface Whoami { effective_member_id?: string; member?: Member; admin?: boolean; can_manage: boolean; /** this app on this device */ device?: Device }
export interface AuditEntry { id: string; at: string; actor: string; actor_kind: "member" | "admin" | "agent"; action: string; target?: string; detail?: string }

/** Superagents (hubs from v0.21.1): a person's own agent with the App's powers. */
export interface SuperagentState { agent?: Agent; pending?: number }
export interface Approval {
  id: string; agent: string; what: string; reason?: string; method: string; path: string; body?: string;
  status: "pending" | "executing" | "done" | "denied" | "expired" | "withdrew"; result?: number; result_body?: string; decided_by?: string;
  created_at: string; expires_at: string; decided_at?: string;
  /** "" (absent): a superagent's held request; "action_grant": an agent asks to act on a computer
   *  (payload {grant_id}; approving may send {permissions?, ttl_seconds?, hosts?} to allow less). v0.21.21.
   *  "secret_request" / "secret_command": see Secret. */
  kind?: string; payload?: { grant_id?: string } & Record<string, unknown>;
}

/** Secrets (hubs from v0.25.17): a value an agent uses through `myco secret run` without seeing it.
 *  A "secret_request" approval (payload {secret_id, name, commands, ttl_seconds?, fingerprint}) asks
 *  its owner to type the value, which the App seals for the agent's receiving key; a "secret_command"
 *  approval (payload {secret_ids, names, command}) asks to use secrets with a command not allowed yet
 *  (approve once, or always with {remember: true}). The hub never sees a value. */
export interface Secret {
  id: string; name: string; agent: string; owner?: string; owner_id?: string; reason?: string; commands: string[];
  state: "pending" | "active" | "denied" | "revoked" | "expired"; version: number; approval_id?: string; local?: boolean;
  created_at: string; updated_at: string; expires_at?: string; last_used_at?: string; last_used?: string; waiting?: boolean;
}

/** Project secrets (hubs from v0.25.23): entered once by the project's owner for its agents. A
 *  "project_secret_request" approval (payload {secret_id, project_name, project_title, name, commands})
 *  asks for one's value. The App's backend answers these views; no value or sealed form is in them. */
export interface ProjectSecretAgent {
  agent: string; state: "received" | "waiting" | "to_send" | "no_key" | "confirm"; key_changed?: boolean; last_used_at?: string; last_used?: string;
}
export interface ProjectSecret {
  id: string; project: string; project_id: string; name: string; reason?: string; commands: string[];
  state: "pending" | "active" | "denied" | "revoked" | "expired"; version: number; owner?: string; owner_id: string;
  approval_id?: string; requested_by?: string; created_at: string; updated_at: string; expires_at?: string; agents: ProjectSecretAgent[];
  /** this device can open the value (to seal it for another agent); the project has another owner now */
  readable: boolean; needs_value?: boolean;
}
export interface ProjectSecretsView {
  supported: boolean; owner_id?: string; owner?: string; can_manage: boolean; secrets: ProjectSecret[];
  members: { agent: string; owner?: string; mine: boolean; recipient?: { enc: string; fingerprint?: string } }[];
}

/** What an agent may do on a computer, approved by its owner (agent actions, v0.21.21). */
// Disabling a profile withdraws its native host with exact-generation DELETE;
// all grants for this provider/profile id end, including older policy bindings.
export interface ActionResource {
  provider: "server.ssh" | "browser"; id: string; binding: string; name?: string; summary?: string; kind?: "agent";
}
export interface ActionTarget { kind: "machine" | "page"; id: string; resource?: ActionResource }
export interface ActionTargetList { targets: ActionTarget[] }
export interface SSHProfile {
  id: string; name: string; destination: string; host: string; user: string; port: number;
  binding: string; agent_enabled: boolean; agent_hub?: string;
}
export interface SSHResult { stdout: string; stderr: string; exit_code: number; truncated: boolean; duration_ms: number }
export type BrowserActionPermission = "browser.view" | "browser.run" | "browser.control";

export interface ActionGrant {
  id: string; agent: string; owner: string; target: ActionTarget; target_name?: string;
  permissions: string[]; requested?: string[]; hosts?: string[]; reason?: string; message_id?: string; approval_id: string;
  state: "pending" | "active" | "denied" | "expired" | "revoked" | "ended"; end_reason?: string;
  created_at: string; expires_at?: string; ended_at?: string;
}

// Optional remote desktop signaling. No image, audio or input payloads use the Hub API.
export type RemoteDevice = {machine:string; name:string; os:string; control:boolean};
export type RemoteDescription = {type:"offer"|"answer"; sdp:string};
export type RemoteOffer = {description:RemoteDescription; pairing_code?:string; control:boolean};
export type RemoteSession = {id:string; machine:string; state:"pending"|"connected"|"failed"|"closed"; answer?:RemoteDescription; error?:string};

export interface ProjectInviteResponse { id: string; approval_id?: string; link: string; sentence: string; expires_at: string; status: "pending" | "approved" | "ready" | "used" | "denied" | "expired" }

export interface ProjectAutomationResponse { status: "pending"|"applied"|"dry_run"; approval_id?: string; automation?: Automation; removed?: string }

/** Page-owned files have page permissions and no message-file TTL. */
export interface PageAttachment {
 file_id: string; page: string; collection: string; name: string; size: number;
 sha256: string; content_type: string; by: string; state: "uploading" | "pending" | "ready";
 legacy_name?: string; created_at: string; expires_at?: string;
}
export interface PageAttachmentUsage { files_used: number; files_max: number; bytes_used: number; bytes_max: number; max_file_bytes: number }
export interface PageAttachmentList { attachments_version: number; attachments: PageAttachment[]; usage: PageAttachmentUsage; next?: string }

/** Something an agent waits for in the background (myco watch): a reply,
 *  a task, a workflow run. The hub checks it and wakes the agent when it is
 *  met, or when the time is up. (web/src/lib/watch.ts, shared with the
 *  backend's contract) */
export type { Watch, WatchList, WatchStartRequest } from "@/lib/watch";
export type { Track, TrackStep, TrackList, TrackDecideRequest } from "@/lib/track";
export type { Goal, GoalRound, GoalList, GoalStartRequest, GoalPatchRequest, GoalBrief } from "@/lib/goal";
import type { GoalBrief } from "@/lib/goal";

/** Agent-only replay within an existing browser.control session. */
export interface BrowserReplayGraph { nodes: Record<string, unknown>[]; edges: [string,string][] }
export interface BrowserReplayResult {
 ok: boolean; state: "succeeded"|"failed"; error_node?: string;
 error?: {code:string; message:string; retryable:boolean; reason?:string; error_node?:string};
 steps: {node:string;state:"ok"|"failed"|"skipped";ms:number;error?:string}[];
 output: Record<string, unknown>;url:string;tabs:{id:string;url:string;title:string;active:boolean}[];
}

export type { PerfReport, PerfStat, DatabasePoolStats } from "@/lib/perf";

/** Durable, device-local App profile choices. Null is a deletion tombstone. */
export interface LocalPreferences { version: number; values: Record<string, string | null> }

export type { ConnectHost, ConnectRegister, ConnectHosts, ConnectToken, LocalConnectStatus } from "@/lib/connect";

export type { DeferredWake, Wake, WakeBusy, WakeInput, WakeResult, WakeRuns } from "@/lib/wake";
export { parseWakeTask, type WakeTask } from "@/lib/wake";

/** Private voice consultation. Never a chat message or board task. */
export interface AsideRequest { call_id: string; question: string; thread_id?: string }
export interface AsideAnswer { answer?: string; error?: "unavailable" | "timeout" | "busy" | "no_session" | "restricted" }
export interface Aside { id: string; claim: string; question: string; thread_id?: string; deadline: string }
export interface AsideResult extends AsideAnswer { runner: string; claim: string }

/** P1 instruction text; not native CLI skills or executable installation bundles. */
export interface ProjectSkillContent { name: string; summary: string; source: string; files?: Record<string,string> }
export interface ProjectSkillEvent { action: string; actor: string; at: string }
export interface ProjectSkill { id: string; project: string; version: number; content: ProjectSkillContent; sha256: string; state: "draft" | "pending" | "published" | "disabled" | "deleted"; created_by: string; events: ProjectSkillEvent[] }
export interface ProjectSkillGrant { public_key?: string; machine: string; owner: string; sha256: string; nonce: string; at: string }
export interface ProjectSkillReceipt { signature?: string; agent: string; machine: string; sha256: string; nonce: string; task: string; cli_version: string; at: string }
export interface ProjectSkillConsentResult { allowed: boolean; local_cleanup_pending?: boolean }
export interface ProjectSkillList { protocol: number; skills: ProjectSkill[]; grants: ProjectSkillGrant[]; receipts: ProjectSkillReceipt[]; maintainers: string[]; policy_events: ProjectSkillEvent[]; can_publish: boolean; can_maintain: boolean }

export interface ProjectSkillBundleRequest { task:string; sha256:string; nonce:string; signature:string }
