import Foundation

/// Conversations pinned to the top of the Chats list, per workspace and
/// kept on this device (as the desktop app keeps its own). The newest pin
/// comes first; the rest keep their order, most recent first.
public enum ChatPins {
    public static func key(workspace: String) -> String { "myco-pinned-chats." + workspace }

    public static func load(workspace: String, from defaults: UserDefaults = .standard) -> [String] {
        defaults.stringArray(forKey: key(workspace: workspace)) ?? []
    }

    public static func save(_ ids: [String], workspace: String, to defaults: UserDefaults = .standard) {
        defaults.set(ids, forKey: key(workspace: workspace))
    }

    /// Pins one row (to the top of the pinned) or takes its pin off.
    public static func setting(_ id: String, pinned: Bool, in ids: [String]) -> [String] {
        let rest = ids.filter { $0 != id }
        return pinned ? [id] + rest : rest
    }

    /// The rows with the pinned ones first, in the order they were pinned
    /// (newest first). A pin whose conversation is gone is left out.
    public static func ordered(_ rows: [ChatRow], pinned ids: [String]) -> [ChatRow] {
        guard !ids.isEmpty else { return rows }
        let byID = Dictionary(rows.map { ($0.id, $0) }, uniquingKeysWith: { first, _ in first })
        let top = ids.compactMap { byID[$0] }
        let pinned = Set(ids)
        return top + rows.filter { !pinned.contains($0.id) }
    }
}

/// The order of the other workspaces offered to switch to in one tap:
/// those with something new first, then the ones used most recently.
public enum WorkspaceOrder {
    public static let recentKey = "myco-recent-workspaces"

    public static func used(_ id: String, in recent: [String]) -> [String] {
        Array(([id] + recent.filter { $0 != id }).prefix(20))
    }

    public static func others(_ ids: [String], current: String?, recent: [String], unread: (String) -> Bool) -> [String] {
        let rank = Dictionary(recent.enumerated().map { ($1, $0) }, uniquingKeysWith: { first, _ in first })
        let position = Dictionary(ids.enumerated().map { ($1, $0) }, uniquingKeysWith: { first, _ in first })
        return ids.filter { $0 != current }.sorted { a, b in
            let ua = unread(a), ub = unread(b)
            if ua != ub { return ua }
            let ra = rank[a] ?? Int.max, rb = rank[b] ?? Int.max
            if ra != rb { return ra < rb }
            return (position[a] ?? 0) < (position[b] ?? 0)
        }
    }
}
