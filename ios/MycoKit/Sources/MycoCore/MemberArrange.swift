import Foundation
import MycoAPI

/// How a list of conversations is laid out: grouped or not (by where each
/// stands, as Claude Code's project list does, or by the project's own
/// groups) and in which order within. Kept on this device, the same for
/// every project. The desktop's `memberArrange.tsx`.
public struct MemberArrange: Hashable, Sendable {
    public enum Group: String, Hashable, Sendable, CaseIterable {
        // (not `none`: it would read as Optional.none where a Group? is asked for)
        case plain = "none", state, custom
    }

    public enum Sort: String, Hashable, Sendable, CaseIterable {
        /// The list as it came: busy first.
        case busy
        /// Most recently active first.
        case recent
        case name
    }

    /// Nil: the default (the project's own groups when it has any, else by state).
    public var group: Group?
    public var sort: Sort

    public init(group: Group? = nil, sort: Sort = .busy) {
        self.group = group
        self.sort = sort
    }

    /// The grouping a project's list uses: what was picked, else its own
    /// groups when it has any; "custom" only when it has.
    public func group(hasCustom: Bool) -> Group {
        switch group {
        case .custom?: return hasCustom ? .custom : .state
        case let picked?: return picked
        case nil: return hasCustom ? .custom : .state
        }
    }

    static let projectKey = "myco-members-arrange"
    static let allKey = "myco-all-conversations-arrange"

    /// What was picked for projects' lists (`all`: the list of every conversation).
    public static func load(all: Bool = false, defaults: UserDefaults = .standard) -> MemberArrange {
        let raw = defaults.dictionary(forKey: all ? allKey : projectKey) as? [String: String] ?? [:]
        return MemberArrange(group: raw["group"].flatMap(Group.init(rawValue:)), sort: raw["sort"].flatMap(Sort.init(rawValue:)) ?? .busy)
    }

    public func save(all: Bool = false, defaults: UserDefaults = .standard) {
        var raw = ["sort": sort.rawValue]
        if let group { raw["group"] = group.rawValue }
        defaults.set(raw, forKey: all ? Self.allKey : Self.projectKey)
    }

    public static func groupWords(_ group: Group) -> String {
        switch group {
        case .plain: return L("不分组", "No groups")
        case .state: return L("按状态", "By state")
        case .custom: return L("我的分组", "My groups")
        }
    }

    public static func sortWords(_ sort: Sort) -> String {
        switch sort {
        case .busy: return L("在忙的在前", "Busy first")
        case .recent: return L("最近活跃的在前", "Recently active first")
        case .name: return L("按名字", "By name")
        }
    }
}

/// Where a conversation stands, for grouping by state: waiting on my
/// answer first, then at work, maybe stuck, with work queued, idle, away.
public enum StateGroup: String, Hashable, Sendable, CaseIterable {
    case asking, working, stuck, queued, idle, offline

    /// - Parameter isMe: whether a sender is me (a question to someone
    ///   else does not wait on me).
    public static func of(_ status: AgentStatus, isMe: (String) -> Bool) -> StateGroup {
        if asksYou(status, isMe: isMe) { return .asking }
        if status.state == "working" { return .working }
        if (status.stale ?? 0) > 0 { return .stuck }
        if status.state == "offline" { return .offline }
        if status.queued > 0 { return .queued }
        return .idle
    }

    /// A question of the agent waits on me: it says it asks, and the tasks
    /// it set aside to ask are mine (or it does not say which).
    public static func asksYou(_ status: AgentStatus, isMe: (String) -> Bool) -> Bool {
        guard (status.asking ?? 0) > 0 else { return false }
        let held = status.current.filter { $0.status == "held" && !($0.asking ?? "").isEmpty }
        return held.isEmpty || held.contains { isMe($0.from) }
    }

    public var words: String {
        switch self {
        case .asking: return L("等你回复", "Needs your input")
        case .working: return L("在干活", "Working")
        case .stuck: return L("可能卡住", "May be stuck")
        case .queued: return L("有活在排队", "Work queued")
        case .idle: return L("空闲", "Idle")
        case .offline: return L("不在线", "Offline")
        }
    }

    /// The rows by state, in this order, the empty states left out.
    public static func groups(_ rows: [AgentStatus], isMe: (String) -> Bool) -> [(state: StateGroup, rows: [AgentStatus])] {
        allCases.map { state in (state, rows.filter { of($0, isMe: isMe) == state }) }.filter { !$0.rows.isEmpty }
    }
}

public enum MemberOrder {
    /// When it last did something: a task it took up, its status line,
    /// its current work, or (away) when it was last seen.
    public static func activeAt(_ status: AgentStatus) -> Date {
        let name = status.agent.name
        var times: [Date] = status.current
            .filter { $0.to == name || $0.from == name }
            .map(\.updatedAt)
        if let at = status.agent.statusAt { times.append(at) }
        if status.state == "offline", let seen = status.agent.lastSeenAt { times.append(seen) }
        return times.max() ?? .distantPast
    }

    /// The rows in the order asked for (busy first is the list as it came).
    public static func sorted(_ rows: [AgentStatus], by sort: MemberArrange.Sort, name: (AgentStatus) -> String) -> [AgentStatus] {
        switch sort {
        case .busy: return rows
        case .recent: return rows.enumerated().sorted { a, b in
            let (x, y) = (activeAt(a.element), activeAt(b.element))
            return x != y ? x > y : a.offset < b.offset
        }.map(\.element)
        case .name: return rows.sorted { name($0).localizedStandardCompare(name($1)) == .orderedAscending }
        }
    }
}
