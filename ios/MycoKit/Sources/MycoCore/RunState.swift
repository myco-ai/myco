import Foundation
import MycoAPI

/// Where a task stands, as people see it. The one place this is worked out
/// (docs/design/app-ui.md §6.11): only a task the node has taken on counts
/// as being worked on; one pulled but not acked, or held, is still waiting.
public enum RunState: Sendable, Hashable {
    /// Waiting its turn.
    case queued
    /// Taken on; `since` is when it last showed activity.
    case working(since: Date)
    /// Taken on, then quiet for too long: the result may be lost.
    case maybeStuck(quietSince: Date)
    /// Delivered to or taken on by a session that reads its own inbox,
    /// whose session left `myco inbox wait` `since` then, the task quiet as
    /// long: it may be waiting for me in that session, or busy with
    /// something else. Not a failure, and not stuck.
    case away(since: Date)
    /// Taken on, then its session went back to waiting for messages
    /// (`myco inbox wait`) after the task last moved: it took itself to be
    /// done and did not close the task. Not stuck: it is right there. The
    /// desktop app's `backInInbox`; it says so only once the task has been
    /// quiet `leftOpenAfter`.
    case leftOpen(quietSince: Date)
    case done
    case stopped
    case failed(reason: String)

    /// Quiet this long after a runner woke the node: possibly stuck.
    public static let stuckAfter: TimeInterval = 20 * 60
    /// The same for a node that only receives while its own session waits.
    public static let stuckAfterInSession: TimeInterval = 30 * 60
    /// How long a task left open stays quiet before a line says so (the
    /// desktop app's LEFT_OPEN_AFTER_MS).
    public static let leftOpenAfter: TimeInterval = 30 * 60
    /// The error the hub records when the sender stops a task.
    public static let stoppedBySender = "stopped by the sender"
    /// How long a session is out of its inbox, the task quiet as long,
    /// before it reads as away (the desktop app's AWAY_AFTER_MS).
    public static let awayAfter: TimeInterval = 10 * 60

    /// The desktop app's `awayInSession`: when the task's session went
    /// away, else nil. Only for an open task that asks nothing of me, on
    /// a node online and receiving in its own session.
    public static func away(_ task: Message, recipient: AgentStatus?, now: Date) -> Date? {
        guard task.status == "acked" || task.status == "delivered", (task.asking ?? "").isEmpty,
              let recipient, recipient.state != "offline", recipient.agent.online,
              recipient.inboxWait == "closed", let left = recipient.inboxWaitAt,
              receivesInSession(recipient)
        else { return nil }
        let moved = task.activeAt ?? task.updatedAt
        guard now.timeIntervalSince(left) >= awayAfter, now.timeIntervalSince(moved) >= awayAfter else { return nil }
        return left
    }

    /// A claude.ai cloud session's page, when the node says which session
    /// it is.
    public static func sessionLink(_ agent: Agent?) -> URL? {
        guard let agent, (agent.machineId ?? "").isEmpty else { return nil }
        let cli = agent.runtime?.cli ?? agent.binding.harness ?? ""
        let id = agent.binding.sessionId ?? ""
        guard cli == "claude-cloud", id.hasPrefix("session_"),
              id.dropFirst("session_".count).allSatisfy({ $0.isASCII && ($0.isLetter || $0.isNumber) }),
              id.count > "session_".count
        else { return nil }
        return URL(string: "https://claude.ai/code/" + id)
    }

    /// Its session went back to waiting for messages after the task last
    /// moved (`active` when known), and it is online: the desktop app's
    /// `backInInbox`. The hub counts such a task stale at once; it is not
    /// stuck.
    public static func backInInbox(_ task: Message, recipient: AgentStatus?, active: Date? = nil) -> Bool {
        guard task.status == "acked", let recipient, recipient.state != "offline", recipient.agent.online,
              recipient.inboxWait == "open", let since = recipient.inboxWaitAt
        else { return false }
        return since >= (active ?? task.activeAt ?? task.updatedAt)
    }

    public static func of(_ task: Message, recipient: AgentStatus?, now: Date) -> RunState {
        if let left = away(task, recipient: recipient, now: now) { return .away(since: left) }
        switch task.status {
        case "done":
            return .done
        case "failed":
            let reason = task.error ?? ""
            return reason == stoppedBySender ? .stopped : .failed(reason: reason)
        case "acked":
            let last = task.activeAt ?? task.updatedAt
            let offline = recipient.map { $0.state == "offline" || !$0.agent.online } ?? false
            let limit = receivesInSession(recipient) ? stuckAfterInSession : stuckAfter
            if offline { return .maybeStuck(quietSince: last) }
            if backInInbox(task, recipient: recipient, active: last) { return .leftOpen(quietSince: last) }
            if now.timeIntervalSince(last) >= limit {
                return .maybeStuck(quietSince: last)
            }
            return .working(since: task.updatedAt)
        default:
            return .queued
        }
    }

    /// It handles messages only while a session of its own runs: it says
    /// so (receiving "session"), or it is an inbox node or a cloud session.
    /// The desktop app's `receivesInSession`.
    public static func receivesInSession(_ status: AgentStatus?) -> Bool {
        guard let status else { return false }
        if status.receiving == "session" { return true }
        let agent = status.agent
        let cli = agent.runtime?.cli ?? agent.binding.harness ?? ""
        return cli == "inbox" || ((agent.machineId ?? "").isEmpty && cli.hasSuffix("-cloud"))
    }

    /// Its session is out of its inbox (see `away`).
    public var isAway: Bool {
        if case .away = self { return true } else { return false }
    }

    /// Still open: the input speaks to this task.
    public var isOpen: Bool {
        switch self {
        case .queued, .working, .maybeStuck, .away, .leftOpen: return true
        case .done, .stopped, .failed: return false
        }
    }
}

/// Why a task failed, in words. A reason the hub is known to give is
/// explained; anything else is shown as it came. The desktop app's
/// `failureWords`.
public enum FailureWords {
    public enum Kind: Sendable, Hashable {
        /// The hub gave up: taken several times, never started on.
        case notDelivered
        case timedOut
        case failed
    }

    public static func kind(of reason: String) -> Kind {
        let reason = reason.lowercased()
        if reason.contains("delivery attempts exhausted") { return .notDelivered }
        if reason.contains("lease expired") || reason.contains("timed out") || reason.contains("timeout") { return .timedOut }
        return .failed
    }

    /// A word or two ("Not delivered").
    public static func short(_ reason: String) -> String {
        switch kind(of: reason) {
        case .notDelivered: return L("没送到", "Not delivered")
        case .timedOut: return L("超时了", "Timed out")
        case .failed: return L("失败了", "Failed")
        }
    }

    /// One line for a notification: what happened, without the advice.
    public static func line(_ reason: String) -> String {
        if kind(of: reason) == .notDelivered {
            return L("没送到：它取走了几次，都没开始处理。", "Not delivered: it picked this up several times but never started on it.")
        }
        return long(reason)
    }

    /// What happened and what can be done about it.
    public static func long(_ reason: String) -> String {
        switch kind(of: reason) {
        case .notDelivered:
            return L("没送到：它取走了几次，都没开始处理。它那边的会话可能没在运行，或者卡住了。可以重新发送，或者先看看它在不在线。",
                     "Not delivered: it picked this up several times but never started on it. Its session may not be running, or may be stuck. Send it again, or check that it is online first.")
        case .timedOut:
            return L("超时了：", "Timed out: ") + reason
        case .failed:
            return reason.isEmpty ? L("失败了", "Failed") : L("失败了：", "Failed: ") + reason
        }
    }
}

/// What the send button does right now. Worked out here, read by the page.
public enum ComposerAction: Sendable, Hashable {
    /// A new message.
    case send
    /// Adds to the task being worked on.
    case steer
    /// Stops the task being worked on.
    case stop

    /// - Parameter hasText: something is there to send: words, or files.
    public static func resolve(hasOpenTask: Bool, hasText: Bool) -> ComposerAction {
        guard hasOpenTask else { return .send }
        return hasText ? .steer : .stop
    }
}
