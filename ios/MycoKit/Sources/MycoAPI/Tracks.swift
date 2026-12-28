import Foundation

/// 推进中的事 (`myco track`, hubs from v0.25.6): what an agent pushes
/// forward, a few steps each. The agent ticks them; a person's step waits
/// for their OK. Older hubs have no /v1/tracks (404).
public struct Track: Codable, Sendable, Hashable, Identifiable {
    public var id: String
    public var agent: String
    public var project: String?
    public var title: String
    /// active, done, dropped
    public var state: String
    @LossyList public var steps: [TrackStep]
    /// The person whose OK the first step in hand waits for.
    public var waitingFor: String?
    /// Why it ended, in the agent's words.
    public var outcome: String?
    public var createdAt: Date
    public var updatedAt: Date
    public var endedAt: Date?

    public init(
        id: String, agent: String, project: String? = nil, title: String, state: String = "active", steps: [TrackStep],
        waitingFor: String? = nil, outcome: String? = nil, createdAt: Date, updatedAt: Date? = nil, endedAt: Date? = nil
    ) {
        self.id = id
        self.agent = agent
        self.project = project
        self.title = title
        self.state = state
        self.steps = steps
        self.waitingFor = waitingFor
        self.outcome = outcome
        self.createdAt = createdAt
        self.updatedAt = updatedAt ?? createdAt
        self.endedAt = endedAt
    }

    public var isActive: Bool { state == "active" }
}

public struct TrackStep: Codable, Sendable, Hashable, Identifiable {
    public var id: String
    public var title: String
    /// todo, doing, done, skipped
    public var state: String
    /// It goes on at the same time as the step before it.
    public var together: Bool?
    /// An agent, or a person's sender; absent: the track's agent.
    public var who: String?
    public var note: String?
    /// What to look at: a web address or a message's id.
    public var link: String?
    /// How often a person was asked.
    public var round: Int?
    /// They wanted changes: it is with the agent again.
    public var returned: Returned?
    public var by: String?
    /// Ticked by the person's own OK.
    public var approved: Bool?
    public var startedAt: Date?
    public var doneAt: Date?

    public struct Returned: Codable, Sendable, Hashable {
        public var by: String
        public var note: String
        public var at: Date

        public init(by: String, note: String, at: Date) {
            self.by = by
            self.note = note
            self.at = at
        }
    }

    public init(
        id: String, title: String, state: String = "todo", together: Bool? = nil, who: String? = nil, note: String? = nil,
        link: String? = nil, round: Int? = nil, returned: Returned? = nil, by: String? = nil, approved: Bool? = nil,
        startedAt: Date? = nil, doneAt: Date? = nil
    ) {
        self.id = id
        self.title = title
        self.state = state
        self.together = together
        self.who = who
        self.note = note
        self.link = link
        self.round = round
        self.returned = returned
        self.by = by
        self.approved = approved
        self.startedAt = startedAt
        self.doneAt = doneAt
    }

    /// Done or skipped.
    public var isOver: Bool { state == "done" || state == "skipped" }
}

/// `POST /v1/tracks/{id}/decide`: a person's OK on a step, or what to change.
public struct TrackDecision: Codable, Sendable, Hashable {
    public var step: String
    public var round: Int?
    public var approve: Bool
    /// What to change (required without approve).
    public var note: String?
    /// What the agent is told, in the app's language.
    public var body: String?

    public init(step: String, round: Int? = nil, approve: Bool, note: String? = nil, body: String? = nil) {
        self.step = step
        self.round = round
        self.approve = approve
        self.note = note
        self.body = body
    }
}
