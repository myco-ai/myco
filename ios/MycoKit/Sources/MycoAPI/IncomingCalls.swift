import Foundation

/// Owner-scoped routing metadata. Receiving a call grants no task authority.
public struct IncomingCall: Codable, Sendable, Hashable, Identifiable {
    public var id: String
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

    public init(id: String, agent: String, taskId: String, event: String, reason: String, state: String = "requested", needsApproval: Bool = true, expiresAt: Date) {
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
