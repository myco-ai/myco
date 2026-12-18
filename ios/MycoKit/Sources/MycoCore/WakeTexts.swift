import Foundation
import MycoAPI

extension SystemTexts {
    /// A task a wakeup delivered (internal/app/wakes.go), read apart: the
    /// note it carries, and the footer the hub adds for the agent, which
    /// the app shows as a card's head and facts, not as text. The
    /// desktop's `parseWakeTask` (web/src/lib/wake.ts).
    ///
    ///     <note, or "Wakeup wak_…: name\nTrigger #12 at …\nContent unchanged …">
    ///
    ///     ---
    ///     Scheduled by itself: <name> (<trigger>). This is your own earlier note, …
    ///       or: Self wakeup: <name> (<trigger>). Set up for you by coordinator <c> (project <p>).
    ///     Next: 2026-12-18T08:00:00Z | none
    ///     Pause: myco wake pause wak_…
    ///     Report: …
    ///     Wake ID: wak_…
    ///     Trigger number: 12
    ///     Triggered at: 2026-12-18T02:00:05Z
    ///     Content unchanged: true
    ///     [Last check: …]
    public struct WakeTask: Hashable, Sendable {
        /// What it was set to say (empty or a stub when unchanged).
        public var note: String
        /// The footer as the agent reads it.
        public var footer: String
        public var name: String
        /// "schedule", "manual", "condition matched", …
        public var trigger: String
        public var coordinator: String?
        public var project: String?
        public var next: Date?
        public var lastCheck: String?
        /// The note is the same as last time: the hub sent a stub instead.
        public var unchanged: Bool
        public var sequence: Int?
        public var triggeredAt: Date?
    }

    private static let wakeFooter = try! NSRegularExpression(pattern:
        #"\n*-{3,}\n(?:Scheduled by itself|Self wakeup): ([\s\S]*?) \(([^()\n]+)\)\.([^\n]*)((?:\n[^\n]*)*)$"#)
    private static let wakeBy = try! NSRegularExpression(pattern: #"Set up for you by coordinator (.+?) \(project ([^)]*)\)"#)

    /// The wake a task carries; nil for any other text.
    public static func wakeTask(_ body: String) -> WakeTask? {
        let text = body.replacingOccurrences(of: "\r", with: "")
        let range = NSRange(text.startIndex..., in: text)
        guard let m = wakeFooter.firstMatch(in: text, range: range),
              let whole = Range(m.range, in: text) else { return nil }
        func group(_ i: Int) -> String { Range(m.range(at: i), in: text).map { String(text[$0]) } ?? "" }
        let lines = group(4)
        guard lines.range(of: #"\nPause: myco wake pause \S+"#, options: .regularExpression) != nil else { return nil }
        func line(_ key: String) -> String? {
            for row in lines.split(separator: "\n", omittingEmptySubsequences: true) where row.hasPrefix(key + ": ") {
                return row.dropFirst(key.count + 2).trimmingCharacters(in: .whitespaces)
            }
            return nil
        }
        let said = group(3)
        var coordinator: String?
        var project: String?
        if let by = wakeBy.firstMatch(in: said, range: NSRange(said.startIndex..., in: said)) {
            coordinator = Range(by.range(at: 1), in: said).map { String(said[$0]) }
            project = Range(by.range(at: 2), in: said).map { String(said[$0]) }
        }
        let footer = String(text[whole]).replacingOccurrences(of: #"^\s*-{3,}\n"#, with: "", options: .regularExpression)
        let next = line("Next").flatMap { $0 == "none" ? nil : HubJSON.parseDate($0) }
        return WakeTask(
            note: String(text[..<whole.lowerBound]).trimmingCharacters(in: .whitespacesAndNewlines),
            footer: footer.trimmingCharacters(in: .whitespacesAndNewlines),
            name: group(1), trigger: group(2), coordinator: coordinator, project: project,
            next: next, lastCheck: line("Last check"), unchanged: line("Content unchanged") == "true",
            sequence: line("Trigger number").flatMap { Int($0) },
            triggeredAt: line("Triggered at").flatMap { HubJSON.parseDate($0) })
    }

    /// "到点", "手动", "条件满足": why it went off.
    public static func wakeTriggerWords(_ trigger: String) -> String {
        switch trigger {
        case "schedule": return L("到点", "On schedule")
        case "manual": return L("手动", "By hand")
        case "condition matched": return L("条件满足", "Condition met")
        default: return trigger
        }
    }

    /// "定时唤醒 · 商务白天持续跟进 · 到点": a wake card's head.
    public static func wakeHead(_ wake: WakeTask) -> String {
        [L("定时唤醒", "Wakeup"), wake.name, wakeTriggerWords(wake.trigger),
         wake.coordinator.map { L("由 \($0) 设置", "Set by \($0)") } ?? ""]
            .filter { !$0.isEmpty }.joined(separator: " · ")
    }

    /// "第 12 次触发 · 12月18日 10:00" (the first is not counted: a one-off
    /// is always its first, and "#1" read as a stuck count).
    public static func wakeTriggered(_ wake: WakeTask) -> String? {
        guard let at = wake.triggeredAt else { return nil }
        let locale = Locale(identifier: AppLanguage.current == .zh ? "zh-Hans" : "en")
        let when = at.formatted(.dateTime.month(.abbreviated).day().hour(.twoDigits(amPM: .omitted)).minute().locale(locale))
        guard let n = wake.sequence, n > 1 else { return L("触发于 \(when)", "Triggered \(when)") }
        return L("第 \(n) 次触发 · \(when)", "Trigger #\(n) · \(when)")
    }
}
