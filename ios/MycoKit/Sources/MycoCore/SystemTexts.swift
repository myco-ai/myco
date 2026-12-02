import Foundation
import MycoAPI

/// The workspace's own messages in a chat, read into their parts so the
/// page can show them as cards in the app's language instead of the hub's
/// text. Ports of the desktop's `goalText.ts` and `WorkflowNote.tsx`.
///
/// A goal (internal/app/goals.go) sends two kinds: a round's task, sent to
/// the agent in my name, and the note when it ends or pauses. A workflow
/// (internal/app/workflows.go) sends a step's task to an agent and, when
/// the run ends, a note to whoever started it.
public enum SystemTexts {
    /// A goal's round, the task the workspace sends the agent:
    ///
    ///     Goal turn 3/16 · gol_…
    ///     READ-ONLY OBJECTIVE: …
    ///     DONE WHEN: …
    ///     Deadline: 2026-11-29T13:38:14Z
    ///     Previous summary: …
    ///     Next step: …
    ///     Advance this goal … (for the agent)
    public struct GoalTurn: Hashable, Sendable {
        public var id: String
        public var round: Int
        public var max: Int
        public var objective: String
        public var doneWhen: String
        public var deadline: Date?
        public var previous: String
        public var next: String
        /// The instructions for the agent, as written.
        public var rest: String
    }

    /// How a goal ended, or that it paused waiting for me:
    ///
    ///     Goal gol_…: achieved
    ///     Objective: …
    ///     Rounds: 4/16
    ///     Progress: …
    ///     Next step: …
    ///     Reason: …
    ///     [Waiting: …]
    ///     [请决定下一步怎么做…]
    public struct GoalNote: Hashable, Sendable {
        public var id: String
        public var state: String
        public var objective: String
        public var round: Int
        public var max: Int
        public var progress: String
        public var next: String
        public var reason: String
        public var waiting: String
    }

    /// A workflow step given to an agent:
    ///
    ///     [工作流「myco-release」· 第 6 步 finish · 第 2 次]
    ///
    ///     <what this step is to do>
    ///
    ///     ---
    ///     这是工作流里的一步：… (its input, how to hand back a result)
    public struct WorkflowStep: Hashable, Sendable {
        public var name: String
        public var n: Int
        public var label: String
        public var attempt: Int
        public var prompt: String
        public var rest: String
    }

    /// A workflow run that ended, the note to whoever started it:
    ///
    ///     [工作流「myco-release」完成了]   (or 失败了：why, 取消了)
    ///     运行 run_…
    ///     - select（wsl-shell）：退出码 0
    ///     详情：myco workflow run show --id run_…
    public struct WorkflowNote: Hashable, Sendable {
        public enum Status: String, Hashable, Sendable { case succeeded, failed, cancelled }
        public struct Step: Hashable, Sendable {
            public var label: String
            public var target: String
            public var line: String
            /// It did not go well (a failure or a timeout).
            public var bad: Bool {
                line.range(of: #"^(超时了|失败|出错|运行结束了|取消)|timed out|failed|error"#, options: [.regularExpression, .caseInsensitive]) != nil
            }
        }
        public var name: String
        public var status: Status
        public var why: String
        public var runID: String
        public var steps: [Step]
    }

    // (each space after a colon is optional: an empty last value loses
    // its space when the message is trimmed)
    private static let turn = try! NSRegularExpression(pattern:
        #"^Goal turn (\d+)/(\d+) · (\S+)\nREAD-ONLY OBJECTIVE: ?([\s\S]*?)\nDONE WHEN: ?([\s\S]*?)\nDeadline: ?(\S*)\nPrevious summary: ?([\s\S]*?)\nNext step: ?([\s\S]*?)\n(Advance this goal[\s\S]*)$"#)
    private static let note = try! NSRegularExpression(pattern:
        #"^Goal (\S+): (\w+)\nObjective: ?([\s\S]*?)\nRounds: ?(\d+)/(\d+)\nProgress: ?([\s\S]*?)\nNext step: ?([\s\S]*?)\nReason: ?([\s\S]*?)(?:\nWaiting: ?([\s\S]*?))?(?:\n请决定下一步怎么做[\s\S]*)?$"#)
    private static let stepHead = try! NSRegularExpression(pattern: #"^\[工作流「(.+?)」· 第 (\d+) 步 (.+?)(?: · 第 (\d+) 次)?\]$"#)
    private static let noteHead = try! NSRegularExpression(pattern: #"^\[工作流「(.+?)」(完成了|失败了|取消了)(?:：(.*))?\]$"#)
    private static let noteStep = try! NSRegularExpression(pattern: #"^- (.*)（([^（）]*)）：(.*)$"#)

    /// The groups of a whole-string match; "" for a group that did not take part.
    private static func groups(_ re: NSRegularExpression, _ text: String) -> [String]? {
        let range = NSRange(text.startIndex..., in: text)
        guard let m = re.firstMatch(in: text, range: range) else { return nil }
        return (0..<m.numberOfRanges).map { i in
            Range(m.range(at: i), in: text).map { String(text[$0]) } ?? ""
        }
    }

    private static func trim(_ s: String) -> String { s.trimmingCharacters(in: .whitespacesAndNewlines) }

    public static func goalTurn(_ body: String) -> GoalTurn? {
        guard let g = groups(turn, trim(body.replacingOccurrences(of: "\r", with: ""))) else { return nil }
        return GoalTurn(
            id: g[3], round: Int(g[1]) ?? 0, max: Int(g[2]) ?? 0,
            objective: trim(g[4]), doneWhen: trim(g[5]), deadline: HubJSON.parseDate(g[6]),
            previous: trim(g[7]), next: trim(g[8]), rest: trim(g[9]))
    }

    public static func goalNote(_ body: String) -> GoalNote? {
        guard let g = groups(note, trim(body.replacingOccurrences(of: "\r", with: ""))) else { return nil }
        return GoalNote(
            id: g[1], state: g[2], objective: trim(g[3]), round: Int(g[4]) ?? 0, max: Int(g[5]) ?? 0,
            progress: trim(g[6]), next: trim(g[7]), reason: trim(g[8]), waiting: trim(g[9]))
    }

    public static func workflowStep(_ body: String) -> WorkflowStep? {
        let text = body.replacingOccurrences(of: "\r", with: "")
        let firstLine = text.split(separator: "\n", maxSplits: 1, omittingEmptySubsequences: false).first.map(String.init) ?? ""
        guard let head = groups(stepHead, trim(firstLine)) else { return nil }
        let after = text.count > firstLine.count ? String(text.dropFirst(firstLine.count + 1)) : ""
        var prompt = after, rest = ""
        if let cut = after.range(of: #"\n-{3,}\n这是工作流里的一步"#, options: .regularExpression) {
            prompt = String(after[..<cut.lowerBound])
            rest = String(after[cut.lowerBound...]).replacingOccurrences(of: #"^\n-{3,}\n"#, with: "", options: .regularExpression)
        }
        return WorkflowStep(
            name: head[1], n: Int(head[2]) ?? 0, label: head[3], attempt: Int(head[4]) ?? 1,
            prompt: trim(prompt), rest: trim(rest))
    }

    public static func workflowNote(_ body: String) -> WorkflowNote? {
        // (its run on the same line as the head reads the same)
        let text = body.replacingOccurrences(of: "\r", with: "")
            .replacingOccurrences(of: #"^(\[工作流「[^\n]*?\])[ \t]+(运行 \S+)"#, with: "$1\n$2", options: .regularExpression)
        let lines = text.components(separatedBy: "\n")
        guard lines.count >= 2, let head = groups(noteHead, trim(lines[0])),
              trim(lines[1]).hasPrefix("运行 "), !trim(lines[1]).dropFirst(3).contains(" ")
        else { return nil }
        let status: WorkflowNote.Status = head[2] == "完成了" ? .succeeded : head[2] == "失败了" ? .failed : .cancelled
        var steps: [WorkflowNote.Step] = []
        for raw in lines.dropFirst(2) {
            let line = trim(raw)
            if line.isEmpty || line.hasPrefix("详情：") { continue }
            if let m = groups(noteStep, line) {
                steps.append(.init(label: m[1], target: m[2], line: m[3]))
            } else if !steps.isEmpty {
                steps[steps.count - 1].line += "\n" + line
            }
        }
        return WorkflowNote(name: head[1], status: status, why: head[3], runID: String(trim(lines[1]).dropFirst(3)), steps: steps)
    }

    /// A goal's ending or pausing reason (the hub's words) in the app's language.
    public static func goalOutcomeWords(_ outcome: String) -> String {
        switch outcome {
        case "blocked or four rounds without progress": return L("卡住了，或连续 4 轮没有进展", "Blocked, or four rounds without progress")
        case "round_limit": return L("轮次用完了", "Out of rounds")
        case "deadline reached": return L("到了截止时间", "The deadline passed")
        case "target agent removed": return L("这个会话被移除了", "The conversation was removed")
        case "target left the project": return L("这个会话离开了项目", "The conversation left the project")
        default: return outcome
        }
    }

    /// What a goal waits on (the hub's words) in the app's language.
    public static func goalWaitingWords(_ reason: String) -> String {
        func number(after prefix: String, before suffix: String = "") -> String? {
            guard reason.hasPrefix(prefix), reason.hasSuffix(suffix) else { return nil }
            let middle = String(reason.dropFirst(prefix.count).dropLast(suffix.count))
            return Int(middle) != nil ? middle : nil
        }
        if let n = number(after: "agent busy: ", before: " open tasks") { return L("正忙于 \(n) 项任务", "Busy with \(n) tasks") }
        if let n = number(after: "ordinary tasks queued: ") { return L("先处理 \(n) 项排队任务", "\(n) queued tasks go first") }
        if reason.hasPrefix("goal turn still open: ") { return L("上一轮任务仍未结束", "The previous turn is still open") }
        if reason.hasPrefix("scheduling error: ") {
            let why = String(reason.dropFirst("scheduling error: ".count))
            return L("调度出错（\(why)）", "Scheduling error (\(why))")
        }
        return reason
    }

    /// How a goal ended, in a few words ("目标达成").
    public static func goalOutcome(_ note: GoalNote) -> String {
        switch note.state {
        case "achieved": return L("目标达成", "Goal achieved")
        case "abandoned": return L("目标放弃了", "Goal given up")
        case "paused": return L("目标暂停了，等你决定", "Goal paused, waiting for you")
        default:
            if note.reason == "round_limit" { return L("目标轮次用完了", "Goal out of rounds") }
            switch note.state {
            case "expired": return L("目标到期了", "Goal out of time")
            case "stopped": return L("目标停止了", "Goal stopped")
            case "blocked": return L("目标卡住了", "Goal blocked")
            default: return L("目标：\(note.state)", "Goal: \(note.state)")
            }
        }
    }

    /// "目标 · 第 4/16 轮 · 截止 11/29 13:38": a goal card's head.
    public static func goalHead(round: Int, max: Int, deadline: Date? = nil) -> String {
        var parts = [L("目标", "Goal"), L("第 \(round)/\(max) 轮", "round \(round) of \(max)")]
        if let deadline {
            let locale = Locale(identifier: AppLanguage.current == .zh ? "zh-Hans" : "en")
            let due = deadline.formatted(.dateTime.month(.defaultDigits).day().hour(.twoDigits(amPM: .omitted)).minute().locale(locale))
            parts.append(L("截止 \(due)", "due \(due)"))
        }
        return parts.joined(separator: " · ")
    }

    /// "工作流 · myco-release · 第 6 步 finish · 第 2 次": a step card's head.
    public static func workflowHead(_ step: WorkflowStep) -> String {
        var parts = [L("工作流 · \(step.name)", "Workflow · \(step.name)"), L("第 \(step.n) 步 \(step.label)", "step \(step.n), \(step.label)")]
        if step.attempt > 1 { parts.append(L("第 \(step.attempt) 次", "try \(step.attempt)")) }
        return parts.joined(separator: " · ")
    }

    public static func workflowOutcome(_ status: WorkflowNote.Status) -> String {
        switch status {
        case .succeeded: return L("完成了", "Finished")
        case .failed: return L("失败了", "Failed")
        case .cancelled: return L("取消了", "Cancelled")
        }
    }
}
