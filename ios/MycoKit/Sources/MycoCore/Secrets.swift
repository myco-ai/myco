import Foundation
import MycoAPI
import MycoCrypto

/// Entering a secret an agent asked for (hub v0.25.17+, the computer App's
/// `enterSecret`): the value is sealed here for the receiving key of the
/// agent that asked, so only its computer can open it; the hub, the
/// workspace and the agent itself never see it in the clear. It is never
/// kept: not in a draft, a log or a notification.
public enum SecretEntry {
    /// At most this many bytes, as the computer App allows.
    public static let limit = 32 << 10

    public enum Problem: Error, Equatable, Sendable {
        case empty
        case tooLong
        /// The request names no secret, or is no longer waiting.
        case gone
        /// The agent has no valid receiving key, or it is not the one it asked with.
        case noKey
        case keyChanged
    }

    /// The value as it is sealed: trailing line breaks dropped (pasted
    /// values often carry one), not empty, at most 32 KiB.
    public static func value(_ typed: String) throws -> Data {
        var text = typed
        while let last = text.unicodeScalars.last, last == "\n" || last == "\r" {
            text.unicodeScalars.removeLast()
        }
        let data = Data(text.utf8)
        if data.isEmpty { throw Problem.empty }
        if data.count > limit { throw Problem.tooLong }
        return data
    }

    /// The commands to allow: nil when all that were asked for are kept
    /// (the hub then allows all of them), else those kept, in the order asked.
    public static func narrowed(asked: [String], kept: Set<String>) -> [String]? {
        let chosen = asked.filter { kept.contains($0) }
        return chosen.count == asked.count ? nil : chosen
    }

    /// Seals value for the agent's receiving key and builds the body that
    /// approves the request. A fresh signing identity each time, as the
    /// computer App does.
    public static func seal(_ value: Data, for secret: OwnedSecret, approval: Approval, commands: [String]?) throws -> SecretValue {
        guard let recipient = secret.recipient, secret.agent == approval.agent else { throw Problem.noKey }
        let keys = Envelope.PublicKeys(enc: recipient.encKey, sign: recipient.signKey)
        guard keys.isValid else { throw Problem.noKey }
        // The key must be the one the agent had when it asked (shown on the card).
        if let asked = approval.secret?.fingerprint, !asked.isEmpty, keys.fingerprint != asked {
            throw Problem.keyChanged
        }
        let version = secret.version + 1
        let header = Envelope.Header.secret(owner: secret.ownerId ?? "", agent: secret.agent, secretID: secret.id, version: version)
        let sender = Envelope.Identity()
        let sealed = try Envelope.seal(value, header: header, readers: [keys.enc], as: sender)
        return SecretValue(sealed: sealed, signKey: sender.publicKeys.sign, version: version, commands: commands)
    }

    /// The commands a request asks for, at least one.
    public static func asked(_ approval: Approval) -> [String] {
        (approval.secret?.commands ?? []).filter { !$0.isEmpty }
    }

    /// In words, for the card.
    public static func words(_ problem: Problem) -> Failure {
        switch problem {
        case .empty, .tooLong:
            return Failure(L("请输入密钥的值（最多 32 KiB）", "Enter the value (at most 32 KiB)"))
        case .gone:
            return Failure(L("这个请求已经不在等你了", "This request is no longer waiting"))
        case .noKey:
            return Failure(L("这个 agent 还没有接收密钥的钥匙，让它在自己的电脑上重新请求",
                             "This agent has no key to receive secrets; let it ask again from its computer"))
        case .keyChanged:
            return Failure(L("这个 agent 的接收密钥在请求之后变了：请拒绝，让它重新请求",
                             "The agent's receiving key changed after it asked; deny this and let it ask again"))
        }
    }
}

/// How a secret box stands once I acted on it (a box I have not touched
/// has no state: it waits).
public enum SecretBox: Hashable, Sendable {
    /// Going to the workspace: only this box is locked, with these words.
    case sending(String)
    /// Sent, with no clear answer: the workspace is asked how it stands.
    case checking
    /// Not done; the box waits again (a value typed is not kept).
    case failed(Failure)
    /// The workspace took it: the box gives way to a receipt.
    case done(SecretReceipt)

    public static let kinds: Set<String> = ["secret_request", "secret_command"]
    /// How often a box with no clear answer asks again.
    static let checkEvery: Duration = .seconds(3)

    /// The request may or may not have reached the workspace: it did not
    /// answer, or something in front of it answered for it.
    public static func unclear(_ error: any Error) -> Bool {
        if error is CancellationError { return true }
        guard let error = error as? HubError else { return false }
        if error.error == "unreachable" || error.error == "bad_response" { return true }
        return [408, 502, 503, 504].contains(error.status ?? 0)
    }

    static func commandReceipt(_ approval: Approval, remember: Bool) -> SecretReceipt {
        let names = (approval.secret?.names ?? []).joined(separator: "、")
        let command = approval.secret?.command ?? ""
        let words = remember
            ? L("一直允许用「\(names)」运行：\(command)", "Always allowed with \(names): \(command)")
            : L("仅这一次允许用「\(names)」运行：\(command)", "Allowed once with \(names): \(command)")
        return SecretReceipt(words: words, at: Date(), commands: command.isEmpty ? nil : [command], allowed: true)
    }
}

/// What a settled secret box says in its place.
public struct SecretReceipt: Hashable, Sendable {
    public var words: String
    public var at: Date
    /// The commands the workspace allows now (its answer, not the ticks).
    public var commands: [String]?
    /// Allowed (or entered), not refused.
    public var allowed: Bool

    public init(words: String, at: Date, commands: [String]? = nil, allowed: Bool) {
        self.words = words
        self.at = at
        self.commands = commands
        self.allowed = allowed
    }
}
