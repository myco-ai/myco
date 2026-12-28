import Foundation

/// What the app sends: `POST /v1/console/messages`.
public struct SendRequest: Codable, Sendable, Hashable {
    public var to: String
    public var body: String
    /// The thread it continues; nil starts a new one.
    public var threadId: String?
    /// Puts a new thread in this project.
    public var project: String?
    /// A task from this sender to the same recipient: delivery waits until
    /// it closes (hubs from v0.19.2).
    public var after: String?
    /// Files uploaded from this device (`upload`), by id: attaching one
    /// lets the recipient read it. Left out when there are none.
    public var attachments: [String]?
    /// The same key sent again (a send that may or may not have gone)
    /// answers the message it made the first time, not a second one.
    public var idempotencyKey: String?

    public init(
        to: String, body: String, threadId: String? = nil, project: String? = nil, after: String? = nil, attachments: [String] = [],
        idempotencyKey: String? = nil
    ) {
        self.to = to
        self.body = body
        self.threadId = threadId
        self.project = project
        self.after = after
        self.attachments = attachments.isEmpty ? nil : attachments
        self.idempotencyKey = idempotencyKey
    }
}

/// A file kept by the workspace: what an upload answers with.
public struct HubFile: Codable, Sendable, Hashable, Identifiable {
    public var id: String
    public var name: String
    public var size: Int64
    public var contentType: String?

    public init(id: String, name: String, size: Int64, contentType: String? = nil) {
        self.id = id
        self.name = name
        self.size = size
        self.contentType = contentType
    }
}

/// A person's voice chat settings as the hub keeps them (`api.VoiceSettings`):
/// the model the voice thinks with, the speech service it speaks with, and
/// their keys. `updatedAt` is when the person changed them, on whichever
/// device: the newest wins.
public struct VoiceDocument: Codable, Sendable, Hashable {
    public var llmBaseUrl: String?
    public var llmModel: String?
    public var llmKey: String?
    /// The speech service ("doubao", ...). Its ids have no underscore:
    /// they are keys of `ttsKeys`, and JSON keys are rewritten on the way.
    public var ttsProvider: String?
    public var ttsSpeaker: String?
    /// How fast it talks, -50...100.
    public var ttsRate: Int?
    /// The speech services' keys, by service.
    public var ttsKeys: [String: String]?
    /// The key for Doubao speech recognition, when it is not the Doubao
    /// speech key. Nil leaves what a workspace holds as it is (as older
    /// devices do); empty takes it away.
    public var asrKey: String?
    public var updatedAt: Date

    public init(
        llmBaseUrl: String? = nil, llmModel: String? = nil, llmKey: String? = nil, ttsProvider: String? = nil,
        ttsSpeaker: String? = nil, ttsRate: Int? = nil, ttsKeys: [String: String]? = nil, asrKey: String? = nil, updatedAt: Date
    ) {
        self.llmBaseUrl = llmBaseUrl
        self.llmModel = llmModel
        self.llmKey = llmKey
        self.ttsProvider = ttsProvider
        self.ttsSpeaker = ttsSpeaker
        self.ttsRate = ttsRate
        self.ttsKeys = ttsKeys
        self.asrKey = asrKey
        self.updatedAt = updatedAt
    }

    /// Nothing was ever set (the hub answers the year 1).
    public var neverSet: Bool { updatedAt.timeIntervalSince1970 < 0 }
}

/// Which recent list to ask the hub for.
public enum RecentScope: Sendable, Hashable {
    /// What I talk to, one row per party (`group=pair&side=me`).
    case myPairs
    /// One project's threads.
    case project(String)
    /// Every thread this device may read, newest first.
    case everything
    /// What I talk to whose messages say it (`group=pair&side=me&q=`).
    case search(String)
}

/// One page of a conversation, newest first; `more`: older ones exist.
public struct MessagePage: Sendable, Hashable {
    public var messages: [Message]
    public var more: Bool
    /// With `more`, where a batch of changes goes on (`exchangeChanges`).
    public var next: String?

    public init(messages: [Message], more: Bool, next: String? = nil) {
        self.messages = messages
        self.more = more
        self.next = next
    }
}

/// A link that lets machines and agents join the workspace.
public struct JoinLink: Codable, Sendable, Hashable {
    public var joinUrl: String
    /// The hub's join script ends with the agent's last step, so one
    /// command is all an agent needs (hubs before this leave it out).
    public var agentGuide: Bool?

    public init(joinUrl: String, agentGuide: Bool? = true) {
        self.joinUrl = joinUrl
        self.agentGuide = agentGuide
    }
}

/// One workspace (a hub), as this device sees it. Every method is one of
/// the hub's `/v1/console/*` calls; nothing here caches, decrypts or knows
/// about more than one workspace.
public protocol HubAPI: Sendable {
    func registerPushDevice(_ request: PushDeviceRequest) async throws -> PushDeviceResult
    func pushDeviceStatus() async throws -> PushDeviceResult
    func revokePushDevice() async throws
    func incomingCalls() async throws -> [IncomingCall]
    func incomingCallPolicy() async throws -> IncomingCallPolicy
    func saveIncomingCallPolicy(_ policy: IncomingCallPolicy) async throws -> IncomingCallPolicy
    func incomingCallPresence(_ available: Bool) async throws
    func incomingCallAction(_ id: String, action: String) async throws -> IncomingCall
    func connectedIncomingCall(_ id: String) async throws -> IncomingCall
    func incomingCallContext(_ id: String) async throws -> IncomingCallContext
    func recordIncomingCall(_ id: String, entry: String, body: String) async throws -> Message
    /// `GET /v1/console/me`
    func whoami() async throws -> Whoami
    /// `GET /v1/overview`
    func overview() async throws -> Overview
    /// `GET /v1/projects`
    func projects() async throws -> [Project]
    /// `GET /v1/console/recent`: newest first.
    func recent(_ scope: RecentScope) async throws -> [RecentItem]
    /// `GET /v1/console/exchanges`: the messages between two parties in
    /// every thread, newest first, a page at a time. `before`: only those
    /// older than this (to page back); nil is the newest page.
    func exchanges(between a: String, and b: String, before: Date?) async throws -> MessagePage
    /// `GET /v1/console/exchanges?updated_since=`: what between the two
    /// was sent or changed since `since`, oldest change first; `cursor`
    /// (a page's `next`) goes on with the same batch. Hubs before v0.18.35
    /// answer the newest page instead, which is merged the same way.
    func exchangeChanges(between a: String, and b: String, since: Date, cursor: String?) async throws -> MessagePage
    /// `GET /v1/console/agents/{name}/peers`: the nodes an agent exchanged
    /// messages with (not the console), most recent first; for a member,
    /// those in their scope.
    func peers(of agent: String) async throws -> [String]
    /// `GET /v1/console/messages/{id}/trace`
    func trace(of messageID: String, after seq: Int) async throws -> Trace
    /// `POST /v1/console/messages`
    func send(_ request: SendRequest) async throws -> Message
    /// `POST /v1/console/messages/{id}/steer`: adds to a task being worked
    /// on, with files if any (their ids).
    func steer(_ messageID: String, body: String, attachments: [String]) async throws
    /// The same, as a notification's reply sends it: it answers question
    /// `question` of task `messageID`, and the same key sends once. The hub
    /// answers `conflict` when the task no longer waits on that question
    /// (answered elsewhere). Hubs before v0.25.22 take it as a correction.
    func answer(_ messageID: String, question: String, body: String, idempotencyKey: String) async throws
    /// `POST /v1/console/files?name=`: keeps a file in the workspace as
    /// mine, to attach to what I send next. A workspace too old for this
    /// answers `not_found`.
    func upload(_ data: Data, name: String, contentType: String) async throws -> HubFile
    /// `GET /v1/console/files/{id}`: a file attached to a message this
    /// device may read.
    func file(_ id: String) async throws -> Data
    /// `POST /v1/console/messages/{id}/stop`
    func stop(_ messageID: String) async throws
    /// `POST /v1/console/messages/{id}/dismiss`: closes an open task for
    /// its recipient without a reply (marked done). Its node's owner, or
    /// someone who manages the workspace.
    func dismiss(_ messageID: String) async throws

    // Remote Desktop (v0.21.11+; older hubs answer not_found).
    func remoteComputers() async throws -> [RemoteComputer]
    func connectRemote(machine: String, offer: RemoteOffer) async throws -> RemoteConnection
    func remoteConnection(_ id: String) async throws -> RemoteConnection
    func disconnectRemote(_ id: String) async throws

    // Workflows (v0.21+; older workspaces answer 404)
    /// `GET /v1/workflows`
    func workflows() async throws -> [Workflow]
    /// `GET /v1/workflows/{ref}`: with its definition.
    func workflow(_ ref: String) async throws -> Workflow
    /// `PATCH /v1/workflows/{ref}` `{enabled}`.
    func setWorkflow(_ ref: String, enabled: Bool) async throws
    /// `POST /v1/workflows/{ref}/runs` `{inputs}`.
    func startWorkflow(_ ref: String, inputs: [String: JSONValue]) async throws -> WorkflowRun
    /// `GET /v1/workflow-runs?workflow=&limit=`, newest first.
    func workflowRuns(workflow: String?, limit: Int) async throws -> [WorkflowRun]
    /// `GET /v1/workflow-runs/{id}`: with its steps.
    func workflowRun(_ id: String) async throws -> WorkflowRun
    /// `POST /v1/workflow-runs/{id}/cancel`
    func cancelRun(_ id: String) async throws -> WorkflowRun
    /// `POST /v1/workflow-runs/{id}/retry`: at the step that failed.
    func retryRun(_ id: String) async throws -> WorkflowRun
    /// `POST /v1/workflow-runs/{id}/decide` `{step, choice, note}`.
    func decide(run id: String, step: String, choice: String, note: String?) async throws -> WorkflowRun
    /// `GET /v1/workflow-decisions`: the decisions waiting for me.
    func workflowDecisions() async throws -> [WorkflowDecision]

    /// `GET /v1/projects/{name}/machines`: the workspace's computers, and
    /// which the project's coordinators may start agents on (v0.21.2+).
    func projectMachines(_ project: String) async throws -> [ProjectMachine]
    /// `PUT` (allowed) or `DELETE` `/v1/projects/{name}/machines/{machine}`.
    func setProjectMachine(_ project: String, machine: String, allowed: Bool) async throws

    // Superagents (v0.21.1+; older workspaces answer 404)
    /// `GET /v1/console/superagent`
    func superagent() async throws -> SuperagentState
    /// `PUT /v1/console/superagent` (`nil`: `DELETE`, an ordinary agent again).
    func setSuperagent(_ agent: String?) async throws
    /// `GET /v1/console/approvals?status=pending`
    func approvals() async throws -> [Approval]

    // Tracks (推进中, v0.25.6+; older workspaces answer 404)

    /// `GET /v1/tracks?agent=&state=recent`: those going, and those that
    /// ended in the last few days.
    func tracks(agent: String) async throws -> [Track]
    /// `POST /v1/tracks/{id}/decide`; 409 when the step waits no more.
    func decideTrack(_ id: String, _ decision: TrackDecision) async throws -> Track
    /// `POST /v1/tracks/{id}/drop`: it is not pushed any more; `body`
    /// tells the agent.
    func dropTrack(_ id: String, body: String) async throws -> Track

    // Watches and goals (v0.22+; older workspaces answer 404)
    /// `GET /v1/watches?agent=&state=active|all`
    func watches(agent: String, all: Bool) async throws -> [Watch]
    /// `POST /v1/watches/{id}/stop`
    func stopWatch(_ id: String) async throws -> Watch
    /// `POST /v1/watches/{id}/extend`: the deadline `seconds` from now.
    func extendWatch(_ id: String, seconds: Int) async throws -> Watch
    /// `GET /v1/goals?agent=&state=active|all`
    func goals(agent: String, all: Bool) async throws -> [Goal]
    /// `GET /v1/goals/{id}`: the goal and its rounds.
    func goal(_ id: String) async throws -> (goal: Goal, rounds: [GoalRound])
    /// `POST /v1/goals`
    func startGoal(_ request: GoalRequest) async throws -> Goal
    /// `POST /v1/goals/{id}/pause`, `/resume` or `/stop`.
    func controlGoal(_ id: String, _ action: String) async throws -> Goal
    /// `PATCH /v1/goals/{id}`: how often it is woken.
    func setGoalInterval(_ id: String, seconds: Int) async throws -> Goal

    // Notices (v0.21.21+) and usage (v0.21.34+); older workspaces answer 404
    /// `GET /v1/console/notices?after=&limit=`: what this person should
    /// hear about, oldest first.
    func notices(after: Int64?, limit: Int) async throws -> HubNoticePage
    /// `POST /v1/console/notices/read`: what leads to `target` (nil: all)
    /// is read; one that does not wait for an answer is settled.
    func readNotices(target: String?) async throws
    /// `GET /v1/console/usage?from=&to=&project=`: tokens used, by day.
    func usage(from: String, to: String, project: String?) async throws -> UsageReport
    /// `POST /v1/console/approvals/{id}/approve` or `/deny`.
    func decide(approval id: String, approve: Bool) async throws -> Approval
    /// `GET /v1/console/secrets/{id}`: a secret I own, with the agent's
    /// receiving key (v0.25.17+).
    func ownedSecret(_ id: String) async throws -> OwnedSecret
    /// `POST /v1/console/approvals/{id}/approve` with a sealed value: enters
    /// the secret a "secret_request" asks for.
    func enterSecret(approval id: String, _ value: SecretValue) async throws -> Approval
    /// `POST /v1/console/approvals/{id}/approve` `{remember}`: a
    /// "secret_command" allowed once, or always (added to the secrets'
    /// commands).
    func allowSecretCommand(approval id: String, remember: Bool) async throws -> Approval
    /// `POST /v1/machines/{id}/spawn`: a session on a computer, or its myco
    /// brought up to date (`cli: "upgrade"`).
    func spawn(on machine: String, _ request: SpawnRequest) async throws -> SpawnResult
    /// `GET /v1/console/hidden`: the messages this person took out of
    /// their own view, on any of their devices. Nothing is deleted. A
    /// workspace from before v0.19.9 answers `not_found`.
    func hidden() async throws -> [String]
    /// `POST /v1/console/hidden`: takes messages out of this person's
    /// view, or puts them back; answers the list as it is then.
    func setHidden(hide: [String], show: [String]) async throws -> [String]
    /// `GET /v1/console/voice`: what this person set for voice chats, kept
    /// on the hub for all their devices, keys included. A workspace from
    /// before this answers `not_found`.
    func voiceSettings() async throws -> VoiceDocument
    /// `PUT /v1/console/voice`: keeps them, unless the hub holds newer
    /// ones; answers what it holds then.
    func putVoiceSettings(_ document: VoiceDocument) async throws -> VoiceDocument
    /// `PUT /v1/agents/{name}/run-settings`: the model and effort its
    /// runner starts it with from its next run ("" follows its computer's
    /// setting). For whoever owns the agent or manages the workspace. A
    /// workspace from before v0.19.5 answers `not_found`.
    /// `access` nil: left as it is.
    func setRunSettings(of agent: String, model: String, effort: String, access: String?) async throws -> Agent
    /// The same, asking its runner to list its provider's models again
    /// (`models_refresh`); nothing else changes. Runners with the
    /// "models_refresh" feature read it within a minute.
    func listModelsAgain(of agent: String) async throws -> Agent
    /// `GET /v1/agents/{name}/handovers`: the times another session took
    /// this agent over, newest first. For whoever owns it or manages the
    /// workspace. A workspace from before v0.19.23 answers `not_found`.
    func handovers(of agent: String) async throws -> [Handover]
    /// `POST /v1/agents/{name}/handover`: a new session on a computer
    /// takes the agent over (or, with `back`, an earlier one takes it
    /// back). Answers when the new session has read the handover note:
    /// that takes minutes.
    func handOver(_ agent: String, _ request: HandoverRequest) async throws -> HandoverResult
    /// `POST /v1/agents/{name}/handover-link`: a one-time command (a day)
    /// that makes whichever session runs it take the agent over.
    func handoverLink(of agent: String, note: String?, back: String?) async throws -> HandoverLink
    /// `GET /v1/pins?with=`: what my conversation with an agent keeps
    /// above its messages, in their order. A workspace from before v0.20.3
    /// answers `not_found`.
    func pins(with agent: String) async throws -> [Pin]
    /// `POST /v1/pins`: the same thing pinned again is not added twice;
    /// past twenty, `conflict`.
    func addPin(_ request: PinRequest) async throws -> Pin
    /// `DELETE /v1/pins/{id}?with=`
    func removePin(_ id: String, with agent: String) async throws
    /// `GET /v1/templates`: the apps this workspace offers (myco's own,
    /// and its own). A workspace from before v0.20.5 answers `not_found`.
    func apps() async throws -> [AppTemplate]
    /// `POST /v1/templates/{id}/use`: a page made from an app, with its
    /// sample data when asked.
    func useApp(_ id: String, name: String, project: String?, sample: Bool) async throws -> Page
    /// `GET /v1/pages?project=`: the pages I may see, newest first.
    func pages() async throws -> [Page]
    /// One of a page's own calls under `/v1/pages/{id}/` (its state, its
    /// records, its change feed), passed as JSON both ways: what the page
    /// bridge needs. A conflict (409) comes back, not thrown: its body has
    /// the latest.
    func pageRequest(_ method: String, page: String, path: String, query: [String: String], body: Data?) async throws -> PageAnswer
    /// Where this workspace is: its links (a page's address) begin with it.
    var address: URL? { get }
    /// `GET /v1/pages/{id}`: a web page an agent published, with its
    /// versions. A workspace from before v0.19.24 answers `not_found`, as
    /// for a page that is gone or not mine to see.
    func page(_ id: String) async throws -> Page
    /// `GET /v1/pages/{id}/v/{n}/{path}`: one file of a version ("" is the
    /// file it opens on). For a live page (`version` nil),
    /// `GET /v1/pages/{id}/live/{path}`: what its server answers, whatever
    /// the status.
    func pageFile(_ id: String, version: Int?, path: String) async throws -> PageFile
    /// `POST /v1/enrollments` with `kind: "link"` and `harness: "exec"`:
    /// a link for one computer (one use, a day). Its command, run in a
    /// folder there, makes that folder a computer the agents in
    /// `allowFrom` may run commands in. For the workspace's owner and
    /// admins only.
    func computerLink(allowFrom: [String]) async throws -> JoinLink
    /// `PUT /v1/projects/{name}/members/{agent}`: puts a node in a project.
    func addProjectMember(_ agent: String, to project: String) async throws
    /// `POST /v1/projects`: a new project, mine. `name` is its short
    /// address (lowercase letters, digits, `-`, `_`); a taken one answers
    /// `conflict`.
    func createProject(name: String, title: String, goal: String?) async throws -> Project
    /// `PUT /v1/projects/{name}/files/{file}`: a file in a project, up to
    /// 20 MB; its agents can read it. A workspace from before v0.18.29
    /// answers `not_found`.
    func uploadProjectFile(_ data: Data, name: String, contentType: String, to project: String) async throws
    /// `PUT /v1/projects/{name}/members/{agent}` with a role (`member` or
    /// `coordinator`, its owner's call): answers the project as it is then.
    func setProjectMember(_ agent: String, in project: String, role: String?) async throws -> Project
    /// `PUT /v1/agents/{name}/profile` with `allow_add`: lets these nodes
    /// send to a node of mine (a project's computer, to its new agent).
    func allowSenders(_ senders: [String], to agent: String) async throws
    /// `GET /v1/console/automations`: mine, or everyone's for whoever
    /// manages the workspace. A workspace from before v0.19.22 answers
    /// `not_found`.
    func automations() async throws -> [Automation]
    /// `GET /v1/console/automations/{id}`: one, with its last runs.
    func automation(_ id: String) async throws -> AutomationDetail
    /// `POST /v1/console/automations`: `name`, `to`, `body`, and a
    /// schedule or a webhook. It sends from my console address.
    func createAutomation(_ request: AutomationRequest) async throws -> AutomationSaved
    /// `PATCH /v1/console/automations/{id}`: what is left out stays.
    func updateAutomation(_ id: String, _ request: AutomationRequest) async throws -> AutomationSaved
    /// `DELETE /v1/console/automations/{id}`: its runs go too; what it
    /// sent stays.
    func deleteAutomation(_ id: String) async throws
    /// `POST /v1/console/automations/{id}/run`: sends it once now, also
    /// when it is turned off.
    func runAutomation(_ id: String) async throws -> AutomationRun
    /// `POST /v1/enrollments` with `kind: "link"`: a link to hand to an
    /// agent or a machine (ten uses, a week), as the desktop app makes.
    func joinLink() async throws -> JoinLink

    // Wakeups (`/v1/wakes`): a person manages those of the agents they
    // own. Older hubs answer `unsupported` or `not_found`.

    /// `GET /v1/wakes?agent=`
    func wakes(of agent: String) async throws -> [Wake]
    /// `POST /v1/wakes?agent=`
    func addWake(for agent: String, _ input: WakeInput) async throws -> WakeResult
    /// `PUT /v1/wakes/{id}` (hubs after v0.24.19): name, note, busy rule
    /// and schedule; a condition stays as it is.
    func editWake(_ id: String, _ input: WakeInput) async throws -> WakeResult
    /// `PATCH /v1/wakes/{id}` with `enabled`: pause or go on.
    func setWake(_ id: String, enabled: Bool) async throws -> WakeResult
    /// `POST /v1/wakes/{id}/run`: wakes it now.
    func runWake(_ id: String) async throws -> WakeResult
    /// `DELETE /v1/wakes/{id}`
    func removeWake(_ id: String) async throws
    /// `GET /v1/wakes/{id}/runs?limit=` (hubs after v0.24.19), newest first.
    func wakeRuns(_ id: String, limit: Int) async throws -> [AutomationRun]
    /// `GET|PATCH /v1/wakes/policy?agent=`: whether it may set its own
    /// (only for its owner or an administrator). nil reads it.
    func wakePolicy(of agent: String, set policy: String?) async throws -> WakePolicy
    /// `GET /v1/tasks/waiting?project=&limit=`: what in a project waits for
    /// me (hubs from MYC-368). An older hub answers with an error whose
    /// `needsNewerHub` is true; nothing is pieced together from elsewhere.
    func tasksWaiting(project: String, limit: Int) async throws -> TasksWaiting
}

extension HubAPI {
    public func tasksWaiting(project: String, limit: Int) async throws -> TasksWaiting {
        throw HubError(error: "unsupported", message: "Upgrade the workspace to see what waits for you.", status: 501)
    }
}

extension HubAPI {
    /// Adds words alone to a task being worked on.
    public func steer(_ messageID: String, body: String) async throws {
        try await steer(messageID, body: body, attachments: [])
    }
}

extension HubFile {
    /// The largest file a workspace takes by default (its `--max-file-size`).
    public static let maxSize = 50 * 1024 * 1024
}

extension HubAPI {
    public func remoteComputers() async throws -> [RemoteComputer] { throw HubError(error: "not_found", message: "Remote Desktop is unavailable on this workspace.") }
    public func connectRemote(machine: String, offer: RemoteOffer) async throws -> RemoteConnection { throw HubError(error: "not_found", message: "Remote Desktop is unavailable on this workspace.") }
    public func remoteConnection(_ id: String) async throws -> RemoteConnection { throw HubError(error: "not_found", message: "Remote Desktop is unavailable on this workspace.") }
    public func disconnectRemote(_ id: String) async throws { throw HubError(error: "not_found", message: "Remote Desktop is unavailable on this workspace.") }
}

extension HubAPI {
    public func incomingCalls() async throws -> [IncomingCall] { throw HubError(error: "not_found", message: "Incoming calls are unavailable.") }
    public func incomingCallPolicy() async throws -> IncomingCallPolicy { throw HubError(error: "not_found", message: "Incoming calls are unavailable.") }
    public func saveIncomingCallPolicy(_ policy: IncomingCallPolicy) async throws -> IncomingCallPolicy { throw HubError(error: "not_found", message: "Incoming calls are unavailable.") }
    public func incomingCallPresence(_ available: Bool) async throws {}
    public func incomingCallAction(_ id: String, action: String) async throws -> IncomingCall { throw HubError(error: "not_found", message: "Incoming calls are unavailable.") }
    public func connectedIncomingCall(_ id: String) async throws -> IncomingCall { throw HubError(error: "not_found", message: "Incoming calls are unavailable.") }
    public func incomingCallContext(_ id: String) async throws -> IncomingCallContext { throw HubError(error: "unsupported", message: "Upgrade the workspace for incoming call context.") }
    public func recordIncomingCall(_ id: String, entry: String, body: String) async throws -> Message { throw HubError(error: "unsupported", message: "Upgrade the workspace to save consultation records.") }
}

extension HubAPI {
    public func registerPushDevice(_ request: PushDeviceRequest) async throws -> PushDeviceResult { throw HubError(error: "not_found", message: "Remote notifications are unavailable.") }
    public func pushDeviceStatus() async throws -> PushDeviceResult { throw HubError(error: "not_found", message: "Remote notifications are unavailable.") }
    public func revokePushDevice() async throws {}
}
