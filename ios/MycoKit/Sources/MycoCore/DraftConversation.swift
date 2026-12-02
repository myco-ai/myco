import Foundation
import Observation
import MycoAPI

/// A new conversation before it exists (the desktop app's draft): no
/// dialog, the input ready. Where it runs (a computer, an AI, a folder) is
/// picked already, from what was used last, a tap to change. Sending the
/// first message starts it: the session on that computer, named after
/// the message, then (in a project) into the project, then the message
/// as its first task. What was sent shows at once, before the session is
/// there; the start goes on when the page is left.
@MainActor
@Observable
public final class DraftConversationModel {
    /// The project it starts in; nil: among the conversations of no project.
    public let project: String?
    private let session: WorkspaceSession

    // MARK: What it will be

    /// The computer picked here; nil: the one used last, else the first
    /// that can start sessions.
    public var pickedMachine: String? {
        didSet { if pickedMachine != oldValue { pickedFolder = nil; Task { await loadInfo() } } }
    }
    /// The AI.
    public var cli: String
    /// The folder picked here: nil, the last one used on that computer
    /// (while still allowed); "": a new one.
    public var pickedFolder: String?
    public var text = ""

    /// What each computer said it allows and has, by computer.
    public private(set) var infos: [String: MachineInfo] = [:]
    /// Why a computer could not say, by computer.
    public private(set) var infoProblems: [String: Failure] = [:]
    private var infoAsked: [String: Date] = [:]

    // MARK: The start, once sent

    /// A start under way, or one that ended (done, or not).
    public struct Job: Sendable, Hashable {
        public var title: String
        public var body: String
        public var files: [Attachment]
        public var machine: String
        /// The same for every try: the message is sent once, however many.
        public var requestID: String
        /// The session it made, once there.
        public var agent: String?
        /// The first message, once sent.
        public var message: Message?
        public var busy: Bool
        public var done = false
        public var failure: Failure?
        /// The message may have gone: only the same one is tried again.
        public var uncertain = false
        public var startedAt: Date
        /// What it is doing now, said.
        public var step: Step = .starting

        public enum Step: Sendable, Hashable {
            case starting, joiningProject, sending
        }
    }

    public private(set) var job: Job?

    /// The files that go with the first message.
    public private(set) var pending: [PendingFile] = []
    private var payloads: [String: Data] = [:]
    private var pendingCount = 0

    init(session: WorkspaceSession, project: String?) {
        self.session = session
        self.project = project
        let last = DraftMemory.last(of: session.id)
        cli = last.cli ?? "claude"
    }

    // MARK: Derived

    /// The computers it can be started on, those that can start one first.
    public var machines: [Machine] {
        session.machines.filter { $0.canSpawn == true }
    }

    private static func usable(_ m: Machine?) -> Bool { m.map { $0.online && $0.canSpawn == true } ?? false }

    /// Where it runs: the one picked, the last one, any that can.
    public var machine: Machine? {
        let all = session.machines
        if let pickedMachine, let m = all.first(where: { $0.id == pickedMachine }) { return m }
        let last = DraftMemory.last(of: session.id).machine
        if let m = all.first(where: { $0.id == last }), Self.usable(m) { return m }
        return all.first(where: Self.usable) ?? all.first { $0.canSpawn == true } ?? all.first
    }

    public var info: MachineInfo? { machine.flatMap { infos[$0.id] } }

    /// The folder it will work in: picked, else the last one on that
    /// computer (still allowed), else "" (a new one).
    public var folder: String {
        if let pickedFolder { return pickedFolder }
        guard let machine, let last = DraftMemory.last(of: session.id).dirs?[machine.id] else { return "" }
        if let info, !NewConversation.inside(last, info) { return "" }
        return last
    }

    /// A new folder can be made for it there.
    public var makesFolder: Bool { NewConversation.makesFolders(machine?.mycoVersion) }

    /// The new folder it would get.
    public var newFolder: String { NewConversation.autoFolder(cli: cli, base: info?.newDir) }

    /// Folders other conversations work in on that computer, allowed there.
    public var usedFolders: [String] {
        guard let machine else { return [] }
        return NewConversation.usedFolders(session.statuses.map(\.agent), machine: machine.id)
            .filter { dir in info.map { NewConversation.inside(dir, $0) } ?? true }
    }

    /// The AI picked, as that computer has it.
    public var ai: MachineAI? { info?.ais.first { $0.cli == cli } }

    /// Why it cannot be sent now; nil when it can.
    public var block: DraftBlock? {
        guard let machine else { return .noComputer }
        if !machine.online { return .away(machine.name) }
        if machine.canSpawn != true { return .cannotStart(machine.name) }
        if let info, !folder.isEmpty, !NewConversation.inside(folder, info) { return .outside(machine.name, folder: folder) }
        if folder.isEmpty && !makesFolder { return .pickFolder }
        return nil
    }

    /// The AI is not ready there: what is said, and the command for it.
    public var aiNote: (words: String, command: String?)? {
        guard let ai, let machine else { return nil }
        switch ai.state {
        case "missing":
            return (L("「\(machine.name)」上还没装 \(ai.name)", "\(ai.name) is not installed on “\(machine.name)”"), ai.install)
        case "signed_out":
            return (L("「\(machine.name)」上的 \(ai.name) 还没登录", "\(ai.name) is not signed in on “\(machine.name)”"), ai.login)
        default:
            return nil
        }
    }

    private var trimmed: String { text.trimmingCharacters(in: .whitespacesAndNewlines) }

    private var readyFiles: [PendingFile] {
        pending.filter { if case .ready = $0.state { return true } else { return false } }
    }

    /// The send button: words or files, nothing still going up, and
    /// (before the session exists) a place to start it.
    public var canSend: Bool {
        if job?.busy == true || pending.contains(where: { $0.state == .uploading }) { return false }
        if let job, job.agent != nil || job.uncertain { return true }
        return block == nil && (!trimmed.isEmpty || !readyFiles.isEmpty)
    }

    /// Once the session is there (or the message may have gone), what is
    /// sent is what was sent the first time.
    public var locked: Bool { job.map { $0.busy || $0.agent != nil || $0.uncertain || $0.message != nil } ?? false }

    // MARK: Asking the computer

    /// Asks the computer on screen what it allows and has (once in a
    /// while: an answer younger than 15 seconds is used as it is).
    public func loadInfo(force: Bool = false) async {
        guard let machine, machine.online, machine.canSpawn == true, NewConversation.tellsInfo(machine.mycoVersion) else { return }
        if !force, let at = infoAsked[machine.id], Date().timeIntervalSince(at) < 15 { return }
        infoAsked[machine.id] = Date()
        do {
            let info = try await ConversationStart.info(of: machine.id, hub: session.hub)
            infos[machine.id] = info
            infoProblems[machine.id] = nil
            // The AI picked by default is not there: the first common one it has.
            if DraftMemory.last(of: session.id).cli == nil, let ai = info.ais.first(where: { $0.cli == cli }), ai.state == "missing",
               let has = NewConversation.common.first(where: { c in info.ais.contains { $0.cli == c && $0.state != "missing" } }) {
                cli = has
            }
        } catch is CancellationError {
            infoAsked[machine.id] = nil
        } catch {
            infoProblems[machine.id] = Failure.of(error)
        }
    }

    // MARK: Files

    public func attach(_ data: Data, name: String, contentType: String) async {
        pendingCount += 1
        let id = "draft-\(pendingCount)"
        var preview: Data?
        if contentType.hasPrefix("image/") {
            preview = await Task.detached { Pictures.thumbnail(data) }.value
        }
        var file = PendingFile(id: id, name: name, size: data.count, contentType: contentType, preview: preview, state: .uploading)
        guard data.count <= HubFile.maxSize else {
            file.state = .failed(L("超过 50 MB，发不了", "Larger than 50 MB: it cannot be sent"))
            pending.append(file)
            return
        }
        payloads[id] = data
        pending.append(file)
        await upload(id)
    }

    public func removePending(_ id: String) {
        pending.removeAll { $0.id == id }
        payloads[id] = nil
    }

    public func retryPending(_ id: String) async {
        guard let index = pending.firstIndex(where: { $0.id == id }), case .failed = pending[index].state, payloads[id] != nil else { return }
        pending[index].state = .uploading
        await upload(id)
    }

    /// Something picked could not be read on this device.
    public func couldNotRead(_ name: String) {
        readProblem = Failure(L("读不了「\(name)」", "Could not read \"\(name)\""))
    }

    /// A file that could not be read, said under the input.
    public private(set) var readProblem: Failure?

    private func upload(_ id: String) async {
        guard let data = payloads[id], let file = pending.first(where: { $0.id == id }) else { return }
        let state: PendingFile.State
        do {
            let stored = try await session.hub.upload(data, name: file.name, contentType: file.contentType)
            await session.shelf.keep(data, as: Attachment(fileId: stored.id, name: stored.name, size: stored.size, contentType: stored.contentType))
            payloads[id] = nil
            state = .ready(fileID: stored.id)
        } catch {
            state = .failed((error as? HubError)?.message ?? L("没传上去", "It did not go up"))
        }
        guard let index = pending.firstIndex(where: { $0.id == id }) else { return }
        pending[index].state = state
    }

    // MARK: Sending

    /// Sends the first message: starts the session if it is not there yet,
    /// puts it in the project, sends. Runs on when the page is left;
    /// `job` says how it went.
    public func send() {
        guard canSend, job?.busy != true else { return }
        readProblem = nil
        var next: Job
        if let job, locked {
            // The session is there, or the message may have gone: the same again.
            next = job
        } else {
            guard let target = machine?.id else { return }
            let body = trimmed
            let files = readyFiles.compactMap { file -> Attachment? in
                guard case .ready(let id) = file.state else { return nil }
                return Attachment(fileId: id, name: file.name, size: Int64(file.size), contentType: file.contentType)
            }
            let title = NewConversation.name(fromMessage: body) ?? files.first?.name ?? L("新会话", "New conversation")
            next = Job(
                title: title, body: body, files: files, machine: target, requestID: UUID().uuidString, busy: true,
                startedAt: Date())
        }
        next.busy = true
        next.failure = nil
        next.step = next.agent == nil ? .starting : .sending
        job = next
        let plan = (
            cli: cli, dir: folder.isEmpty ? newFolder : folder, access: NewConversation.access(info),
            remember: folder.isEmpty ? nil : folder)
        Task { await run(plan) }
    }

    private func run(_ plan: (cli: String, dir: String, access: String, remember: String?)) async {
        guard var job else { return }
        let hub = session.hub
        var phase = Job.Step.starting
        do {
            var agent = job.agent
            if agent == nil {
                let name = try await ConversationStart.session(
                    on: job.machine, SpawnRequest(cli: plan.cli, dir: plan.dir, displayName: job.title, access: plan.access), hub: hub)
                agent = name
                job.agent = name
                DraftMemory.remember(of: session.id, machine: job.machine, cli: plan.cli, folder: plan.remember)
            }
            guard let agent else { return }
            var rest: Task<Void, any Error>?
            if let project {
                phase = .joiningProject
                job.step = phase
                self.job = job
                // The first turn must be able to read the project: being in
                // it is waited for; its coordinator and computers are not.
                rest = try await ConversationStart.join(
                    agent, project: project, hub: hub, isAgent: session.isAgentCheck(also: agent), computers: session.myComputers(in: project))
            }
            phase = .sending
            job.step = phase
            self.job = job
            let message: Message
            if let sent = job.message {
                message = sent
            } else {
                message = try await hub.send(SendRequest(
                    to: agent, body: job.body, project: project, attachments: job.files.map(\.fileId), idempotencyKey: job.requestID))
            }
            job.message = message
            job.uncertain = false
            self.job = job
            text = ""
            pending = []
            payloads = [:]
            // (what did not work there leaves the conversation as it is)
            _ = try? await rest?.value
            await session.refresh()
            job.busy = false
            job.done = true
            self.job = job
        } catch {
            job.busy = false
            let failure = Failure.of(error, canRetry: true)
            // A send that may have gone is only ever tried again as itself.
            if phase == .sending, job.message == nil, failure.kind == .transient || (error as? HubError).map({ ($0.status ?? 0) >= 500 }) == true {
                job.uncertain = true
            }
            job.failure = failure
            self.job = job
            if job.agent != nil { await session.refresh() }
        }
    }

    /// Done with it (its conversation is open now): the next one starts empty.
    public func clear() {
        job = nil
        text = ""
        pending = []
        payloads = [:]
        pickedFolder = nil
        readProblem = nil
    }

    /// The start that did not work, given up: its words come back to edit.
    public func discardFailedStart() {
        guard let job, !job.busy, job.agent == nil, !job.uncertain else { return }
        text = job.body
        self.job = nil
    }
}

/// What a draft picked last time, per workspace: the next one starts there.
public enum DraftMemory {
    public struct Last: Codable, Sendable, Hashable {
        public var machine: String?
        public var cli: String?
        public var dirs: [String: String]?
    }

    static let key = "myco-draft-last"
    private static var defaults: UserDefaults { .standard }

    public static func last(of workspace: String) -> Last {
        guard let data = defaults.data(forKey: key),
              let all = try? JSONDecoder().decode([String: Last].self, from: data) else { return Last() }
        return all[workspace] ?? Last()
    }

    public static func remember(of workspace: String, machine: String, cli: String, folder: String?) {
        var all = (defaults.data(forKey: key).flatMap { try? JSONDecoder().decode([String: Last].self, from: $0) }) ?? [:]
        var last = all[workspace] ?? Last()
        last.machine = machine
        last.cli = cli
        if let folder { last.dirs = (last.dirs ?? [:]).merging([machine: folder]) { _, new in new } }
        all[workspace] = last
        if let data = try? JSONEncoder().encode(all) { defaults.set(data, forKey: key) }
    }
}
