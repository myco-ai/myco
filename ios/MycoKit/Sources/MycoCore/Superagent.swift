import Foundation
import MycoAPI

/// My superagent in this workspace (the desktop app's Superagent.tsx): my
/// own agent with the app's powers, called Shroom when started for it.
/// What it may not do alone (deleting, stopping, opening access, …) waits
/// for me here, to approve or deny.
@MainActor
@Observable
public final class SuperagentModel {
    private let hub: any HubAPI

    /// Its name, if I have one.
    public private(set) var agent: String?
    /// How many of its requests wait for me.
    public private(set) var pending = 0
    /// The requests that wait for me (its, and other agents' such as a
    /// project's coordinator asking for a computer), oldest first.
    public private(set) var approvals: [Approval] = []

    /// Its own requests that wait for me: what its button counts, as its
    /// conversation shows them (a secret it asks for, as a box among its
    /// messages). Another agent's, such as a coordinator asking for a
    /// computer or a secret for some agent, wait on the workbench instead.
    public var itsPending: Int {
        guard let agent else { return 0 }
        return approvals.filter { $0.agent == agent }.count
    }
    /// Read at least once.
    public private(set) var loaded = false
    /// The workspace is from before superagents (v0.21.1).
    public private(set) var unsupported = false
    public private(set) var failure: Failure?
    /// A request being approved or denied, or a setup going on.
    public private(set) var busy: String?

    /// What a superagent started for me is called.
    public static let shroom = "Shroom"
    /// Where it works on the computer it is started on.
    public static let dir = "~/myco/shroom"

    public init(hub: any HubAPI) {
        self.hub = hub
    }

    public func load() async {
        do {
            let state = try await hub.superagent()
            agent = state.agent?.name
            pending = state.pending ?? 0
            unsupported = false
            // (all that wait for me: a coordinator asking for a computer
            // too, not only my superagent)
            approvals = try await hub.approvals().sorted { $0.createdAt < $1.createdAt }
            failure = nil
        } catch let error as HubError where error.status == 404 || Failure.isTooOld(error) {
            unsupported = true
            agent = nil
            pending = 0
            approvals = []
        } catch is CancellationError {
            return
        } catch {
            failure = Failure.of(error, canRetry: true)
        }
        loaded = true
    }

    /// Approves or denies one of its requests: approved, it is carried out
    /// once, as it came; either way the superagent is told.
    public func decide(_ approval: Approval, approve: Bool) async {
        guard busy == nil else { return }
        busy = approval.id
        defer { busy = nil }
        do {
            let decided = try await hub.decide(approval: approval.id, approve: approve)
            failure = nil
            approvals.removeAll { $0.id == approval.id }
            pending = max(0, pending - 1)
            // Carried out and refused (it went since, I may not after all).
            if approve, let result = decided.result, result >= 400 {
                failure = Failure(L("批准了，但没做成", "Approved, but it did not go through"),
                                  detail: "HTTP \(result) \(decided.resultBody ?? "")")
            }
        } catch {
            failure = Failure.of(error)
        }
        await load()
    }

    // MARK: Secrets (boxes in the conversation, like an agent's question)

    /// How each secret box I acted on stands, by approval id. Only that box
    /// is locked while it goes; the others stay as they are.
    public private(set) var secretBoxes: [String: SecretBox] = [:]
    /// Secret requests settled here: their boxes stay where they were, as
    /// a receipt, while this workspace is open.
    public private(set) var settled: [Approval] = []

    /// The secret boxes of an agent (nil: everyone's), waiting and settled,
    /// oldest first.
    public func secretApprovals(of agent: String?) -> [Approval] {
        let waiting = approvals.filter { SecretBox.kinds.contains($0.kind ?? "") && !settled.map(\.id).contains($0.id) }
        return (waiting + settled)
            .filter { agent == nil || $0.agent == agent }
            .sorted { $0.createdAt < $1.createdAt }
    }

    /// Enters the secret a "secret_request" asks for: sealed here for the
    /// agent's receiving key, then the request is approved with the sealed
    /// form. `value` is used once and not kept (the box has cleared its
    /// field already); `kept` are the commands left allowed (all asked: no
    /// narrowing). True when the workspace took it.
    @discardableResult
    public func enterSecret(_ approval: Approval, value: String, kept: Set<String>) async -> Bool {
        guard canAct(on: approval) else { return false }
        secretBoxes[approval.id] = .sending(L("正在加密保存…", "Encrypting and saving…"))
        var version: Int?
        do {
            let data = try SecretEntry.value(value)
            guard let id = approval.secret?.secretId, !id.isEmpty else { throw SecretEntry.Problem.gone }
            let commands = SecretEntry.narrowed(asked: SecretEntry.asked(approval), kept: kept)
            if commands?.isEmpty == true {
                secretBoxes[approval.id] = .failed(Failure(L("至少留一条命令", "Keep at least one command")))
                return false
            }
            let secret = try await hub.ownedSecret(id)
            let body = try SecretEntry.seal(data, for: secret, approval: approval, commands: commands)
            version = body.version
            _ = try await hub.enterSecret(approval: approval.id, body)
        } catch let problem as SecretEntry.Problem {
            secretBoxes[approval.id] = .failed(SecretEntry.words(problem))
            return false
        } catch {
            // Sent, but no clear answer: what happened is looked up, and
            // nothing is sent again.
            if version != nil, SecretBox.unclear(error) {
                return await check(approval, version: version)
            }
            secretBoxes[approval.id] = .failed(Failure.of(error))
            return false
        }
        await settleEntered(approval, version: version ?? 0)
        return true
    }

    /// Allows a "secret_command": this once, or always (the command is
    /// added to what the secrets may be used with).
    public func allowCommand(_ approval: Approval, remember: Bool) async {
        guard canAct(on: approval) else { return }
        secretBoxes[approval.id] = .sending(L("正在提交…", "Sending…"))
        do {
            _ = try await hub.allowSecretCommand(approval: approval.id, remember: remember)
        } catch {
            if SecretBox.unclear(error) {
                await check(approval, version: nil, remember: remember)
            } else {
                secretBoxes[approval.id] = .failed(Failure.of(error))
            }
            return
        }
        settle(approval, SecretBox.commandReceipt(approval, remember: remember))
    }

    /// Refuses a secret request or a command.
    public func refuseSecret(_ approval: Approval) async {
        guard canAct(on: approval) else { return }
        secretBoxes[approval.id] = .sending(L("正在提交…", "Sending…"))
        do {
            _ = try await hub.decide(approval: approval.id, approve: false)
        } catch {
            if SecretBox.unclear(error) {
                await check(approval, version: nil, refused: true)
            } else {
                secretBoxes[approval.id] = .failed(Failure.of(error))
            }
            return
        }
        settle(approval, SecretReceipt(words: L("已拒绝", "Refused"), at: Date(), allowed: false))
    }

    /// Not while that box is going, nor once it is settled.
    private func canAct(on approval: Approval) -> Bool {
        switch secretBoxes[approval.id] {
        case .sending, .checking, .done: return false
        case .failed, nil: return true
        }
    }

    private func settle(_ approval: Approval, _ receipt: SecretReceipt) {
        secretBoxes[approval.id] = .done(receipt)
        if !settled.contains(where: { $0.id == approval.id }) { settled.append(approval) }
        if approvals.contains(where: { $0.id == approval.id }) {
            approvals.removeAll { $0.id == approval.id }
            pending = max(0, pending - 1)
        }
    }

    /// The receipt of a value the workspace took: the commands it allows
    /// are the workspace's, not what was ticked here.
    private func settleEntered(_ approval: Approval, version: Int) async {
        var commands: [String]?
        if let id = approval.secret?.secretId, let secret = try? await hub.ownedSecret(id), secret.version >= version {
            commands = secret.commands
        }
        let name = approval.secret?.name ?? ""
        let words = commands.map { L("已加密保存「\(name)」，可用于：\($0.joined(separator: "、"))", "Saved \(name), encrypted; usable with: \($0.joined(separator: ", "))") }
            ?? L("已加密保存「\(name)」", "Saved \(name), encrypted")
        settle(approval, SecretReceipt(words: words, at: Date(), commands: commands, allowed: true))
    }

    /// After a request with no clear answer: is it still waiting? Only the
    /// workspace is asked, again until it answers; nothing is sent again.
    @discardableResult
    private func check(_ approval: Approval, version: Int?, remember: Bool = false, refused: Bool = false) async -> Bool {
        secretBoxes[approval.id] = .checking
        for attempt in 0..<20 {
            if attempt > 0 { try? await Task.sleep(for: SecretBox.checkEvery) }
            guard let waiting = try? await hub.approvals() else { continue }
            if waiting.contains(where: { $0.id == approval.id }) {
                // It did not get there: the box is as it was, the value gone.
                secretBoxes[approval.id] = .failed(Failure(
                    L("没有提交上：请重新操作", "It did not go through; try again"),
                    advice: approval.kind == "secret_request" ? L("值没有保留，需要重新输入。", "The value was not kept; enter it again.") : nil))
                return false
            }
            if refused {
                settle(approval, SecretReceipt(words: L("已拒绝", "Refused"), at: Date(), allowed: false))
                return true
            }
            switch approval.kind {
            case "secret_request":
                guard let id = approval.secret?.secretId, let secret = try? await hub.ownedSecret(id) else { continue }
                if let version, secret.version >= version, secret.state == "active" {
                    await settleEntered(approval, version: version)
                    return true
                }
                settle(approval, SecretReceipt(words: L("这个请求已经不在等你了", "This request is no longer waiting"), at: Date(), allowed: false))
                return false
            default:
                settle(approval, SecretBox.commandReceipt(approval, remember: remember))
                return true
            }
        }
        secretBoxes[approval.id] = .failed(Failure(L("还没核对上：等网络好了再看", "Could not check yet; look again once the connection is back")))
        return false
    }

    /// Makes one of my agents my superagent (`nil`: none). False when it did not work.
    @discardableResult
    public func set(_ name: String?) async -> Bool {
        guard busy == nil else { return false }
        busy = "set"
        defer { busy = nil }
        do {
            try await hub.setSuperagent(name)
            failure = nil
            await load()
            return true
        } catch {
            failure = Failure.of(error)
            return false
        }
    }

    /// Starts a new Shroom on one of my computers and makes it my
    /// superagent: its name, or nil and `failure` says why.
    public func start(on machine: String, cli: String) async -> String? {
        guard busy == nil else { return nil }
        busy = "start"
        defer { busy = nil }
        do {
            let result = try await hub.spawn(on: machine, SpawnRequest(cli: cli, dir: Self.dir, displayName: Self.shroom, access: "workspace"))
            guard let name = result.agent, !name.isEmpty else {
                failure = Failure(L("没开起来", "It did not start"), detail: result.error ?? (result.denied == true ? "denied" : nil))
                return nil
            }
            try await hub.setSuperagent(name)
            failure = nil
            await load()
            return name
        } catch {
            failure = Failure.of(error)
            return nil
        }
    }

    /// How long a request may still wait, in words.
    public static func left(_ approval: Approval, now: Date = Date()) -> String {
        let seconds = approval.expiresAt.timeIntervalSince(now)
        if seconds <= 0 { return L("已过期", "expired") }
        let hours = Int(seconds / 3_600)
        if hours >= 1 { return L("\(hours) 小时内有效", "\(hours)h left") }
        let minutes = max(1, Int((seconds / 60).rounded()))
        return L("\(minutes) 分钟内有效", "\(minutes)m left")
    }
}
