import Foundation

/// Owner-scoped routing metadata. Receiving a call grants no task authority.
public struct IncomingCall: Codable, Sendable, Hashable, Identifiable {
    public var id: String
    public var callUuid: String?
    public var agent: String
    public var taskId: String
    public var questionId: String?
    public var event: String
    public var reason: String
    public var channel: String
    public var urgency: String
    public var state: String
    public var detail: String?
    public var needsApproval: Bool
    public var expiresAt: Date
    /// When the agent asked to call; absent from very old Hubs.
    public var createdAt: Date?

    public init(id: String, agent: String, taskId: String, event: String, reason: String, state: String = "requested", needsApproval: Bool = false, expiresAt: Date) {
        self.id = id
        self.agent = agent
        self.taskId = taskId
        self.event = event
        self.reason = reason
        self.channel = "app_call"
        self.urgency = "normal"
        self.state = state
        self.needsApproval = needsApproval
        self.expiresAt = expiresAt
    }

    public var pending: Bool { state == "requested" || state == "ringing" }
    public var active: Bool { pending || state == "connected" }
}

public struct IncomingCallPolicy: Codable, Sendable, Hashable {
    public var version: Int64
    public var enabled: Bool
    /// Calls that may ring a day (1–100); nil on Hubs before the setting,
    /// where it is 3. Omitted on save, the Hub keeps the current limit.
    public var dailyLimit: Int?
    /// Calls that have rung today, filled in by newer Hubs; never saved.
    public var usedToday: Int?
    public var zone: String
    public var quietFrom: Int
    public var quietTo: Int
    public var grants: [Grant]

    public struct Grant: Codable, Sendable, Hashable {
        public var channel: String
        public var agentId: String
        public var agent: String
        public var event: String
        public var urgent: Bool
        public var bypassQuiet: Bool
    }
}

/// A connected call's original task and its latest progress, never newer work.
public struct IncomingCallContext: Codable, Sendable, Hashable {
    public var call: IncomingCall
    public var agentName: String
    public var agentDisplayName: String
    public var agentDescription: String?
    public var task: Message
    public var messages: [Message]

    public init(call: IncomingCall, agentName: String, agentDisplayName: String, agentDescription: String? = nil, task: Message, messages: [Message]) {
        self.call = call; self.agentName = agentName; self.agentDisplayName = agentDisplayName
        self.agentDescription = agentDescription; self.task = task; self.messages = messages
    }
}
