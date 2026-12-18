import Foundation

/// A time an agent is woken: a note sent to it as a task, once, on a
/// schedule, or when a command's result matches (`GET /v1/wakes`; the
/// hub's `api.Wake`). Wakeups share the automations' storage, with their
/// own permissions: a person manages those of the agents they own.
public struct Wake: Codable, Sendable, Hashable, Identifiable {
    public var id: String
    public var agent: String
    public var createdBy: String?
    public var name: String
    public var note: String
    public var project: String?
    /// Recurring: five fields, in `tz`.
    public var cron: String?
    public var tz: String?
    /// Once, at this time.
    public var at: Date?
    public var startsAt: Date?
    public var endsAt: Date?
    public var enabled: Bool
    /// queue | steer | skip: what happens while it is busy on a task.
    public var busy: String
    public var disabledReason: String?
    public var nextRunAt: Date?
    public var lastRun: AutomationRun?
    public var skippedCount: Int?
    public var lastSkipReason: String?
    /// A condition: this command, run by its runner every `everySec`.
    public var cmd: String?
    public var match: String?
    public var everySec: Int?
    /// edge (once, when it starts to match) | each (every match)
    public var condMode: String?
    public var cooldownSec: Int?
    public var lastCheck: WakeCheck?
    public var waitingReason: String?

    public init(
        id: String, agent: String, createdBy: String? = nil, name: String, note: String, project: String? = nil,
        cron: String? = nil, tz: String? = nil, at: Date? = nil, enabled: Bool = true, busy: String = "queue",
        nextRunAt: Date? = nil, lastRun: AutomationRun? = nil, cmd: String? = nil, match: String? = nil,
        everySec: Int? = nil, condMode: String? = nil, cooldownSec: Int? = nil
    ) {
        self.id = id
        self.agent = agent
        self.createdBy = createdBy
        self.name = name
        self.note = note
        self.project = project
        self.cron = cron
        self.tz = tz
        self.at = at
        self.enabled = enabled
        self.busy = busy
        self.nextRunAt = nextRunAt
        self.lastRun = lastRun
        self.cmd = cmd
        self.match = match
        self.everySec = everySec
        self.condMode = condMode
        self.cooldownSec = cooldownSec
    }
}

extension Wake {
    private enum Keys: String, CodingKey {
        case id, agent, createdBy, name, note, project, cron, tz, at, startsAt, endsAt, enabled, busy, disabledReason,
             nextRunAt, lastRun, skippedCount, lastSkipReason, cmd, match, everySec, condMode, cooldownSec, lastCheck, waitingReason
    }

    /// Older hubs leave out `busy` (and may leave out more): those take
    /// the defaults rather than dropping the wakeup.
    public init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: Keys.self)
        id = try c.decode(String.self, forKey: .id)
        agent = try c.decodeIfPresent(String.self, forKey: .agent) ?? ""
        createdBy = try c.decodeIfPresent(String.self, forKey: .createdBy)
        name = try c.decodeIfPresent(String.self, forKey: .name) ?? ""
        note = try c.decodeIfPresent(String.self, forKey: .note) ?? ""
        project = try c.decodeIfPresent(String.self, forKey: .project)
        cron = try c.decodeIfPresent(String.self, forKey: .cron)
        tz = try c.decodeIfPresent(String.self, forKey: .tz)
        at = try c.decodeIfPresent(Date.self, forKey: .at)
        startsAt = try c.decodeIfPresent(Date.self, forKey: .startsAt)
        endsAt = try c.decodeIfPresent(Date.self, forKey: .endsAt)
        enabled = try c.decodeIfPresent(Bool.self, forKey: .enabled) ?? true
        busy = try c.decodeIfPresent(String.self, forKey: .busy) ?? "queue"
        disabledReason = try c.decodeIfPresent(String.self, forKey: .disabledReason)
        nextRunAt = try c.decodeIfPresent(Date.self, forKey: .nextRunAt)
        lastRun = try? c.decodeIfPresent(AutomationRun.self, forKey: .lastRun)
        skippedCount = try c.decodeIfPresent(Int.self, forKey: .skippedCount)
        lastSkipReason = try c.decodeIfPresent(String.self, forKey: .lastSkipReason)
        cmd = try c.decodeIfPresent(String.self, forKey: .cmd)
        match = try c.decodeIfPresent(String.self, forKey: .match)
        everySec = try c.decodeIfPresent(Int.self, forKey: .everySec)
        condMode = try c.decodeIfPresent(String.self, forKey: .condMode)
        cooldownSec = try c.decodeIfPresent(Int.self, forKey: .cooldownSec)
        lastCheck = try? c.decodeIfPresent(WakeCheck.self, forKey: .lastCheck)
        waitingReason = try c.decodeIfPresent(String.self, forKey: .waitingReason)
    }
}

/// The last time a condition was checked.
public struct WakeCheck: Codable, Sendable, Hashable {
    public var at: Date
    public var result: String?
    public var matched: Bool
}

/// What makes or changes a wakeup (`POST`/`PUT /v1/wakes`): exactly one
/// of `cron`, `at`, `inSec` or `cmd`.
public struct WakeInput: Codable, Sendable, Hashable {
    public var name: String?
    public var note: String
    public var busy: String?
    public var project: String?
    public var cron: String?
    public var tz: String?
    /// RFC 3339, with its zone.
    public var at: String?
    /// 60 ... 7,776,000, counted on the hub's clock.
    public var inSec: Int?
    public var starts: String?
    public var ends: String?
    public var cmd: String?
    public var match: String?
    public var everySec: Int?
    public var cooldownSec: Int?
    public var eachMatch: Bool?

    public init(name: String? = nil, note: String, busy: String? = nil, project: String? = nil) {
        self.name = name
        self.note = note
        self.busy = busy
        self.project = project
    }
}

/// What a change to a wakeup came to: `applied`, or `pending` an approval
/// (the agent's policy asks first).
public struct WakeResult: Codable, Sendable, Hashable {
    public var status: String
    public var wake: Wake?
    public var run: AutomationRun?
    public var approvalId: String?

    public init(status: String, wake: Wake? = nil, run: AutomationRun? = nil, approvalId: String? = nil) {
        self.status = status
        self.wake = wake
        self.run = run
        self.approvalId = approvalId
    }
}

/// Whether an agent may set its own wakeups: allow | ask | off.
public struct WakePolicy: Codable, Sendable, Hashable {
    public var policy: String

    public init(policy: String) {
        self.policy = policy
    }
}

struct WakesEnvelope: Decodable { @LossyList var wakes: [Wake] }
struct WakeRunsEnvelope: Decodable { @LossyList var runs: [AutomationRun] }
