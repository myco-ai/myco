import Foundation

/// Open tasks in a project that wait for someone's answer, approval or
/// secret (`GET /v1/tasks/waiting`, hubs from MYC-368). Read-only: asking
/// never answers or acknowledges anything.
public struct TasksWaiting: Codable, Sendable, Hashable {
    public var observedAt: Date
    public var project: String
    public var `for`: String
    /// More waits than `limit` asked for exist.
    public var truncated: Bool
    @LossyList public var items: [TaskWaitingItem]

    public init(observedAt: Date = Date(), project: String, for who: String = "", truncated: Bool = false, items: [TaskWaitingItem] = []) {
        self.observedAt = observedAt
        self.project = project
        self.for = who
        self.truncated = truncated
        _items = LossyList(wrappedValue: items)
    }
}

/// One wait: a question, an approval or a secret to enter.
public struct TaskWaitingItem: Codable, Sendable, Hashable, Identifiable {
    public var id: String
    /// question | approval | secret
    public var kind: String
    public var taskId: String
    public var threadId: String
    public var project: String
    public var from: String
    public var to: String
    public var waitingFor: String
    public var since: Date
    /// The question's start (at most 240 characters), or "(encrypted)".
    public var summary: String
    public var encrypted: Bool?
    public var questionId: String?
    public var approvalId: String?
    public var secretId: String?
    public var agent: TaskWaitingAgent

    public init(
        id: String, kind: String, taskId: String, threadId: String, project: String, from: String, to: String,
        waitingFor: String, since: Date, summary: String, encrypted: Bool? = nil, questionId: String? = nil,
        approvalId: String? = nil, secretId: String? = nil, agent: TaskWaitingAgent
    ) {
        self.id = id
        self.kind = kind
        self.taskId = taskId
        self.threadId = threadId
        self.project = project
        self.from = from
        self.to = to
        self.waitingFor = waitingFor
        self.since = since
        self.summary = summary
        self.encrypted = encrypted
        self.questionId = questionId
        self.approvalId = approvalId
        self.secretId = secretId
        self.agent = agent
    }
}

/// The agent that waits (its session binding only for its owner).
public struct TaskWaitingAgent: Codable, Sendable, Hashable {
    public var name: String
    public var displayName: String?
    public var machineId: String?
    public var binding: Binding?

    public init(name: String, displayName: String? = nil, machineId: String? = nil, binding: Binding? = nil) {
        self.name = name
        self.displayName = displayName
        self.machineId = machineId
        self.binding = binding
    }
}

extension HubError {
    /// The hub has no such route: it is older than what was asked of it
    /// (a 405, a 501 "unsupported", or a 404 that names no route rather
    /// than a missing thing). The way the desktop app tells (`isOldHub`).
    public var needsNewerHub: Bool {
        if status == 405 || status == 501 || error == "unsupported" { return true }
        guard status == 404 else { return false }
        // (a plain page, not the hub's JSON: an old hub's or its server's)
        if error.hasPrefix("http_") { return true }
        let text = message.lowercased()
        return text.hasPrefix("no route for") || text.contains("404 page not found") || text == "http 404"
    }
}
