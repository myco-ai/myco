import Foundation
import MycoAPI
import MycoStore

/// What the Home and Lock Screen widgets show of one workspace: what waits
/// for me, which agents are at work, and how much quota is left. Read by
/// `WidgetFeed.load`; kept in the App Group so a widget that cannot reach
/// the workspace still shows what it read last.
public struct WidgetSnapshot: Codable, Sendable, Hashable {
    public var workspace: String
    public var workspaceName: String
    /// When it was read.
    public var at: Date
    public var waiting: Waiting
    /// The agents at work (at most `WidgetFeed.workersKept`).
    public var working: [Worker]
    public var workingCount: Int
    /// The tightest limit of each account, tightest first (at most three).
    public var quota: [QuotaLine]
    /// Why this is not fresh: the last read failed (the rest is older).
    public var problem: Problem?

    public enum Problem: String, Codable, Sendable, Hashable {
        /// No workspace joined, or its token is gone.
        case signedOut
        /// The workspace did not answer.
        case unreachable
    }

    public struct Waiting: Codable, Sendable, Hashable {
        /// The workspace is older than `/v1/tasks/waiting`: nothing to count.
        public var needsNewerHub: Bool
        public var count: Int
        /// There are more than `count` (a project's list was cut).
        public var more: Bool
        /// Newest first (at most `WidgetFeed.waitsKept`).
        public var items: [Wait]

        public init(needsNewerHub: Bool = false, count: Int = 0, more: Bool = false, items: [Wait] = []) {
            self.needsNewerHub = needsNewerHub
            self.count = count
            self.more = more
            self.items = items
        }
    }

    public struct Wait: Codable, Sendable, Hashable, Identifiable {
        public var id: String
        /// question | approval | secret
        public var kind: String
        /// The agent that asks: its name (for the link) and as people call it.
        public var agent: String
        public var agentName: String
        public var project: String
        public var taskId: String
        public var since: Date
        /// The question's first words; nil when previews are off or it is sealed.
        public var summary: String?

        public init(id: String, kind: String, agent: String, agentName: String, project: String, taskId: String, since: Date, summary: String?) {
            self.id = id
            self.kind = kind
            self.agent = agent
            self.agentName = agentName
            self.project = project
            self.taskId = taskId
            self.since = since
            self.summary = summary
        }
    }

    public struct Worker: Codable, Sendable, Hashable, Identifiable {
        public var name: String
        public var displayName: String
        /// What it says it does (its status line, else its task's first
        /// line); nil when previews are off.
        public var line: String?
        public var id: String { name }

        public init(name: String, displayName: String, line: String?) {
            self.name = name
            self.displayName = displayName
            self.line = line
        }
    }

    public struct QuotaLine: Codable, Sendable, Hashable, Identifiable {
        public var id: String
        /// "Claude · 协调者": the account's kind and an agent that uses it
        /// (never the account's e-mail: a Lock Screen is seen by others).
        public var title: String
        /// "5h", "7d", "月".
        public var window: String
        /// Whole percent left, 0...100.
        public var left: Int
        public var resetsAt: Date?
        public var spent: Bool
        /// ok, low or out: as the composer colours it.
        public var level: String
        /// When the numbers were read (by the agent's runner).
        public var observedAt: Date?

        public init(id: String, title: String, window: String, left: Int, resetsAt: Date?, spent: Bool, level: String, observedAt: Date?) {
            self.id = id
            self.title = title
            self.window = window
            self.left = left
            self.resetsAt = resetsAt
            self.spent = spent
            self.level = level
            self.observedAt = observedAt
        }
    }

    public init(
        workspace: String, workspaceName: String, at: Date, waiting: Waiting = Waiting(), working: [Worker] = [],
        workingCount: Int = 0, quota: [QuotaLine] = [], problem: Problem? = nil
    ) {
        self.workspace = workspace
        self.workspaceName = workspaceName
        self.at = at
        self.waiting = waiting
        self.working = working
        self.workingCount = workingCount
        self.quota = quota
        self.problem = problem
    }

    /// Nothing joined: what a widget says before the app is set up.
    public static func signedOut(at: Date = Date()) -> WidgetSnapshot {
        WidgetSnapshot(workspace: "", workspaceName: "", at: at, problem: .signedOut)
    }

    /// The same, with every question's words taken out (previews turned off).
    public var withoutPreview: WidgetSnapshot {
        var copy = self
        copy.waiting.items = copy.waiting.items.map { var one = $0; one.summary = nil; return one }
        copy.working = copy.working.map { var one = $0; one.line = nil; return one }
        return copy
    }
}

/// Reads a workspace for the widgets.
public enum WidgetFeed {
    public static let waitsKept = 3
    public static let workersKept = 4
    /// The projects asked at most (the oldest projects are left out).
    public static let projectsAsked = 20

    /// What the widgets show now. Throws when the workspace cannot be read
    /// at all; a hub too old for what waits still gives the rest.
    public static func load(
        _ hub: any HubAPI, workspace: String, name: String, showsPreview: Bool, now: Date = Date()
    ) async throws -> WidgetSnapshot {
        async let overviewRead = hub.overview()
        async let projectsRead = hub.projects()
        let overview = try await overviewRead
        let projects = try await projectsRead
        let agents = overview.agents.map(\.agent)
        func named(_ name: String) -> String {
            guard let agent = agents.first(where: { $0.name == name }) else { return name }
            return Naming.name(of: agent, among: agents, machines: overview.machines)
        }
        let waiting = try await waits(hub, projects: projects, showsPreview: showsPreview, named: named)
        let busy = overview.agents.filter { status in
            guard Naming.kind(of: status.agent) == .agent else { return false }
            switch MemberState.of(status, now: now) {
            case .working, .possiblyStuck: return true
            default: return false
            }
        }
        let workers = busy.map { status in
            SnapshotWorker.of(status, displayName: named(status.agent.name), showsPreview: showsPreview)
        }.sorted { ($0.line == nil ? 1 : 0, $0.displayName) < ($1.line == nil ? 1 : 0, $1.displayName) }
        return WidgetSnapshot(
            workspace: workspace, workspaceName: name, at: now, waiting: waiting,
            working: Array(workers.prefix(workersKept)), workingCount: workers.count,
            quota: quotaLines(overview.agents, named: named, now: now))
    }

    /// What waits for me across the projects I see, newest first.
    static func waits(
        _ hub: any HubAPI, projects: [Project], showsPreview: Bool, named: (String) -> String
    ) async throws -> WidgetSnapshot.Waiting {
        let asked = projects.filter { $0.archived != true }
            .sorted { $0.updatedAt > $1.updatedAt }
            .prefix(projectsAsked).map(\.name)
        enum Answer: Sendable { case list(TasksWaiting), gone, old, failed(HubError) }
        let answers = await withTaskGroup(of: Answer.self) { group in
            for project in asked {
                group.addTask {
                    do { return .list(try await hub.tasksWaiting(project: project, limit: 50)) }
                    catch let error as HubError where error.needsNewerHub { return .old }
                    catch let error as HubError where error.error == "not_found" || error.error == "permission_denied" { return .gone }
                    catch let error as HubError { return .failed(error) }
                    catch { return .failed(HubError.unreachable(error.localizedDescription)) }
                }
            }
            var all: [Answer] = []
            for await answer in group { all.append(answer) }
            return all
        }
        var items: [String: TaskWaitingItem] = [:]
        var more = projects.filter { $0.archived != true }.count > asked.count
        for answer in answers {
            switch answer {
            case .old: return WidgetSnapshot.Waiting(needsNewerHub: true)
            case .failed(let error): throw error
            case .gone: continue
            case .list(let list):
                more = more || list.truncated
                for item in list.items { items[item.id] = item }
            }
        }
        let newest = items.values.sorted { ($0.since, $0.id) > ($1.since, $1.id) }
        let kept = newest.prefix(waitsKept).map { item in
            WidgetSnapshot.Wait(
                id: item.id, kind: item.kind, agent: item.agent.name,
                agentName: item.agent.displayName.flatMap { $0.isEmpty ? nil : $0 } ?? named(item.agent.name),
                project: item.project, taskId: item.taskId, since: item.since,
                summary: showsPreview && item.encrypted != true ? summary(item) : nil)
        }
        return WidgetSnapshot.Waiting(count: newest.count, more: more, items: Array(kept))
    }

    /// A wait's words in one line: the question's first line, or what an
    /// approval or a secret asks for.
    static func summary(_ item: TaskWaitingItem) -> String? {
        let text = item.summary.trimmingCharacters(in: .whitespacesAndNewlines)
        switch item.kind {
        case "approval" where text.isEmpty: return L("等你批准", "Needs your approval")
        case "secret" where text.isEmpty: return L("等你填密钥", "Needs a secret from you")
        default:
            guard !text.isEmpty, text != "(encrypted)" else { return nil }
            let line = ConversationBuilder.firstLine(of: text)
            return line.isEmpty ? nil : line
        }
    }

    /// The tightest limit of each account the agents run on, tightest
    /// first. Accounts are told apart by their kind and their windows, so
    /// two agents on one account are one line.
    static func quotaLines(_ statuses: [AgentStatus], named: (String) -> String, now: Date) -> [WidgetSnapshot.QuotaLine] {
        var seen: Set<String> = []
        var lines: [WidgetSnapshot.QuotaLine] = []
        for status in statuses.sorted(by: { $0.agent.name < $1.agent.name }) {
            guard let quota = status.agent.runtime?.quota, QuotaWords.hasNumbers(quota, now: now),
                  let worst = QuotaWords.worst(quota, now: now) else { continue }
            let provider = quota.provider ?? status.agent.runtime?.cli ?? ""
            let key = provider + "|" + QuotaWords.liveWindows(quota, now: now)
                .map { "\($0.name):\($0.resetsAt?.timeIntervalSince1970 ?? 0):\(QuotaWords.left($0))" }.joined(separator: ",")
            guard seen.insert(key).inserted else { continue }
            let level: String
            switch QuotaWords.level(worst) {
            case .ok: level = "ok"
            case .low: level = "low"
            case .out: level = "out"
            }
            lines.append(WidgetSnapshot.QuotaLine(
                id: status.agent.name, title: providerName(provider) + " · " + named(status.agent.name),
                window: QuotaWords.short(worst), left: QuotaWords.left(worst), resetsAt: worst.resetsAt,
                spent: QuotaWords.spent(worst), level: level, observedAt: QuotaWords.observedAt(quota)))
        }
        return Array(lines.sorted { ($0.spent ? 0 : 1, $0.left, $0.id) < ($1.spent ? 0 : 1, $1.left, $1.id) }.prefix(3))
    }

    static func providerName(_ provider: String) -> String {
        switch provider.lowercased() {
        case "claude", "claude-cloud": return "Claude"
        case "codex": return "Codex"
        case "opencode_go": return "OpenCode Go"
        case "minimax": return "MiniMax"
        case "": return L("额度", "Quota")
        default: return provider.prefix(1).uppercased() + provider.dropFirst()
        }
    }
}

enum SnapshotWorker {
    static func of(_ status: AgentStatus, displayName: String, showsPreview: Bool) -> WidgetSnapshot.Worker {
        guard showsPreview else { return WidgetSnapshot.Worker(name: status.agent.name, displayName: displayName, line: nil) }
        var line = status.agent.statusText?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        if line.isEmpty, let task = status.current.filter({ $0.status == "acked" }).max(by: { $0.updatedAt < $1.updatedAt }),
           task.e2e != true {
            line = ConversationBuilder.firstLine(of: task.body)
        }
        return WidgetSnapshot.Worker(name: status.agent.name, displayName: displayName, line: line.isEmpty ? nil : line)
    }
}

/// Where a widget's tap leads: `myco://open?workspace=<id>&page=agent:<name>`
/// (and `&focus=<task>` to land on what waits). Only an already-joined
/// workspace and an agent's or project's conversation can be named.
public struct WidgetLink: Sendable, Hashable {
    public var workspace: String
    public var page: String
    public var focus: String?

    public init(workspace: String, page: String, focus: String? = nil) {
        self.workspace = workspace
        self.page = page
        self.focus = focus
    }

    public var url: URL {
        var components = URLComponents()
        components.scheme = "myco"
        components.host = "open"
        components.queryItems = [URLQueryItem(name: "workspace", value: workspace), URLQueryItem(name: "page", value: page)]
            + (focus.map { [URLQueryItem(name: "focus", value: $0)] } ?? [])
        return components.url!
    }

    public init?(_ url: URL) {
        guard url.scheme == "myco", url.host() == "open",
              let items = URLComponents(url: url, resolvingAgainstBaseURL: false)?.queryItems else { return nil }
        func value(_ name: String) -> String? {
            guard let text = items.first(where: { $0.name == name })?.value, !text.isEmpty, text.utf8.count <= 512,
                  !text.unicodeScalars.contains(where: { CharacterSet.controlCharacters.contains($0) }) else { return nil }
            return text
        }
        guard let workspace = value("workspace"), let page = value("page"),
              page.hasPrefix("agent:") && page.count > 6 || page.hasPrefix("project:") && page.count > 8 || page.hasPrefix("tab:")
        else { return nil }
        self.workspace = workspace
        self.page = page
        focus = value("focus")
    }
}

/// The workspace the widgets show, as the app hands it to them: its name
/// and settings in the App Group, its address and token in the shared
/// keychain group. Only the workspace on screen is shared.
public struct WidgetSource: Codable, Sendable, Hashable {
    public var id: String
    public var name: String
    public var showsPreview: Bool
    /// "zh", "en" or "system": the app's language.
    public var language: String

    public init(id: String, name: String, showsPreview: Bool, language: String) {
        self.id = id
        self.name = name
        self.showsPreview = showsPreview
        self.language = language
    }
}

/// The widgets' half of the App Group: what the app shares, and what was
/// read last. Files are protected until the first unlock, like the app's.
public enum WidgetShelf {
    struct Credential: Codable {
        var id: String
        var url: URL
        var token: String
    }

    static let credentialKey = "widget.workspace"

    static func file(_ name: String, in folder: URL?) -> URL? {
        folder?.appending(path: "widgets").appending(path: name)
    }

    static func write(_ data: Data?, to file: URL?) {
        guard let file else { return }
        guard let data else {
            try? FileManager.default.removeItem(at: file)
            return
        }
        try? FileManager.default.createDirectory(at: file.deletingLastPathComponent(), withIntermediateDirectories: true)
        try? data.write(to: file, options: [.atomic, .completeFileProtectionUntilFirstUserAuthentication])
    }

    /// Shares a workspace with the widgets (nil: none). What was read of
    /// another workspace, or with previews since turned off, is dropped.
    public static func publish(
        _ source: WidgetSource?, url: URL?, token: String?, folder: URL? = SharedPlace.folder,
        secrets: (any SecretStore)? = SharedPlace.secrets()
    ) async {
        if let source, let url, let token {
            let credential = try? JSONEncoder().encode(Credential(id: source.id, url: url, token: token))
            try? await secrets?.setSecret(credential.flatMap { String(data: $0, encoding: .utf8) }, for: credentialKey)
        } else {
            try? await secrets?.setSecret(nil, for: credentialKey)
        }
        let shared = source.flatMap { url != nil && token != nil ? $0 : nil }
        write(shared.flatMap { try? JSONEncoder().encode($0) }, to: file("source.json", in: folder))
        if let last = lastSnapshot(folder: folder), last.workspace != shared?.id || shared?.showsPreview != true {
            saveSnapshot(shared?.id == last.workspace ? last.withoutPreview : nil, folder: folder)
        }
    }

    public static func source(folder: URL? = SharedPlace.folder) -> WidgetSource? {
        guard let file = file("source.json", in: folder), let data = try? Data(contentsOf: file) else { return nil }
        return try? JSONDecoder().decode(WidgetSource.self, from: data)
    }

    /// A client for the shared workspace; nil when none is shared or its
    /// token is not there (the app was never opened since it was joined).
    public static func hub(for source: WidgetSource, secrets: (any SecretStore)? = SharedPlace.secrets(), network: URLSession? = nil) async -> (any HubAPI)? {
        guard let text = try? await secrets?.secret(for: credentialKey),
              let credential = try? JSONDecoder().decode(Credential.self, from: Data(text.utf8)),
              credential.id == source.id else { return nil }
        return HubClient(baseURL: credential.url, token: credential.token, session: network)
    }

    public static func lastSnapshot(folder: URL? = SharedPlace.folder) -> WidgetSnapshot? {
        guard let file = file("snapshot.json", in: folder), let data = try? Data(contentsOf: file) else { return nil }
        return try? HubJSON.decoder().decode(WidgetSnapshot.self, from: data)
    }

    public static func saveSnapshot(_ snapshot: WidgetSnapshot?, folder: URL? = SharedPlace.folder) {
        write(snapshot.flatMap { try? HubJSON.encoder().encode($0) }, to: file("snapshot.json", in: folder))
    }

    /// What a widget shows now: read afresh, else what was read last with
    /// why it is not fresh. Never throws.
    public static func current(now: Date = Date(), folder: URL? = SharedPlace.folder, secrets: (any SecretStore)? = SharedPlace.secrets()) async -> WidgetSnapshot {
        guard let source = source(folder: folder), let hub = await hub(for: source, secrets: secrets) else {
            return .signedOut(at: now)
        }
        do {
            let fresh = try await WidgetFeed.load(hub, workspace: source.id, name: source.name, showsPreview: source.showsPreview, now: now)
            saveSnapshot(fresh, folder: folder)
            return fresh
        } catch let error as HubError where error.error == "unauthenticated" || error.status == 401 {
            saveSnapshot(nil, folder: folder)
            return .signedOut(at: now)
        } catch {
            var last = lastSnapshot(folder: folder).flatMap { $0.workspace == source.id ? $0 : nil }
                ?? WidgetSnapshot(workspace: source.id, workspaceName: source.name, at: now)
            if !source.showsPreview { last = last.withoutPreview }
            last.problem = .unreachable
            return last
        }
    }
}
