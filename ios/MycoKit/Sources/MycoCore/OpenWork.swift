import Foundation
import MycoAPI

/// An agent's open work, as the desktop app shows it in the profile (当前
/// 工作) and in its chat: each task says what it waits on, and the tasks
/// from elsewhere it still holds are said in its chat.
public enum OpenWork {
    /// What a task of its open work waits on, in words.
    public static func line(of task: Message, in status: AgentStatus, name: (String) -> String) -> String {
        if task.status == "held", let asking = task.asking, !asking.isEmpty {
            return L("在等 \(name(task.from)) 回答", "Waiting on \(name(task.from))'s answer")
        }
        if (status.staleTasks ?? []).contains(task.id) { return L("没收尾", "Left open") }
        switch task.status {
        case "queued", "delivered": return L("待处理", "Queued")
        case "held": return L("已挂起", "Held")
        default: return L("处理中", "In progress")
        }
    }

    /// The tasks it holds from elsewhere: given by others, taken up, not
    /// in this conversation, and not just given (a minute and a half),
    /// unless they are left open.
    public static func elsewhere(_ status: AgentStatus?, agent: String, shown: Set<String>, now: Date = Date()) -> [Message] {
        guard let status else { return [] }
        let stale = Set(status.staleTasks ?? [])
        return status.current.filter { task in
            task.to == agent && task.type == "task" && (task.status == "acked" || task.status == "held")
                && !shown.contains(task.id)
                && (stale.contains(task.id) || now.timeIntervalSince(task.createdAt) >= 90)
        }
    }

    /// Those of them worth a look, as the desktop app says them: gone
    /// quiet, or waiting on someone else's answer to its question. Work
    /// that simply goes on is not news (it is in the chat's ⋯ menu).
    public static func news(_ elsewhere: [Message], status: AgentStatus?, me: String) -> [Message] {
        let stale = Set(status?.staleTasks ?? [])
        return elsewhere.filter { stale.contains($0.id) || waitsOnOther($0, me: me) }
    }

    static func waitsOnOther(_ task: Message, me: String) -> Bool {
        task.status == "held" && !(task.asking ?? "").isEmpty && task.from != me
    }

    /// What the line said of a task: its question, or that it went quiet.
    /// Put away (×), that is not said again; a new question is.
    public static func key(of task: Message) -> String { task.id + "\u{0}" + (task.asking.flatMap { $0.isEmpty ? nil : $0 } ?? "quiet") }

    /// What was put away (×), per workspace and agent, kept on this device.
    public static func closedKey(workspace: String, agent: String) -> String { "myco-closed-elsewhere." + workspace + "." + agent }

    public static func closed(workspace: String, agent: String, in defaults: UserDefaults = .standard) -> Set<String> {
        Set(defaults.stringArray(forKey: closedKey(workspace: workspace, agent: agent)) ?? [])
    }

    public static func close(_ tasks: [Message], workspace: String, agent: String, in defaults: UserDefaults = .standard) -> Set<String> {
        let keys = closed(workspace: workspace, agent: agent, in: defaults).union(tasks.map(key(of:)))
        // (the newest few hundred are enough)
        defaults.set(Array(keys.sorted().suffix(400)), forKey: closedKey(workspace: workspace, agent: agent))
        return keys
    }

    /// Those not put away yet.
    public static func fresh(_ tasks: [Message], closed: Set<String>) -> [Message] {
        tasks.filter { !closed.contains(key(of: $0)) }
    }

    /// The line in its chat about those worth a look (`news`).
    public static func words(_ news: [Message], status: AgentStatus?, me: String, name: (String) -> String) -> String {
        let stale = Set(status?.staleTasks ?? [])
        let n = news.count
        let quiet = news.filter { stale.contains($0.id) }.count
        let asking = news.filter { waitsOnOther($0, me: me) }
        var who: [String] = []
        for task in asking where !who.contains(name(task.from)) { who.append(name(task.from)) }
        let whoZh = who.joined(separator: "、"), whoEn = who.joined(separator: ", ")
        var text: String
        if asking.count == n {
            text = L("它有 \(n) 条别处来的任务在等 \(whoZh) 回答它的问题",
                     n == 1 ? "It has 1 task from elsewhere waiting on \(whoEn) to answer its question" : "It has \(n) tasks from elsewhere waiting on \(whoEn) to answer its question")
        } else if quiet == n {
            text = L("它有 \(n) 条别处来的任务好一阵没有动静", n == 1 ? "It has 1 open task from elsewhere with no activity for a while" : "It has \(n) open tasks from elsewhere with no activity for a while")
        } else {
            text = L("它还有 \(n) 条别处来的任务没做完，其中 \(quiet) 条好一阵没有动静", "It has \(n) more open tasks from elsewhere, \(quiet) with no activity for a while")
            if !asking.isEmpty {
                text += L("，其中 \(asking.count) 条在等 \(whoZh) 回答它的问题",
                          asking.count == 1 ? "; 1 waits on \(whoEn) to answer its question" : "; \(asking.count) wait on \(whoEn) to answer its question")
            }
        }
        return text + L("。", ".")
    }
}
