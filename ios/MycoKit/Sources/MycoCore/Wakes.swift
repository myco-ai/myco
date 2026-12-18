import Foundation
import MycoAPI

/// A wakeup being written or changed: what its editor holds, the desktop
/// app's `WakeDialog`. A wakeup wakes one agent with a note: once after a
/// while, once at a time, on a schedule, or when a command's result matches.
public struct WakeDraft: Sendable, Hashable {
    public enum Mode: String, Sendable, Hashable, CaseIterable {
        /// A while from now.
        case later
        /// At a time.
        case at
        /// On a schedule.
        case recurring
        /// When a command's result matches.
        case condition
    }

    /// How long from now: minutes, or this time tomorrow, or minutes of one's own.
    public enum Delay: Sendable, Hashable {
        case minutes(Int)
        case tomorrow
        case custom
    }

    public static let delays: [Delay] = [.minutes(15), .minutes(30), .minutes(60), .minutes(120), .minutes(240), .tomorrow, .custom]
    public static let nameLimit = 80
    public static let noteLimit = 8192

    public var mode: Mode = .later
    public var name = ""
    public var note = ""
    public var delay: Delay = .minutes(30)
    public var customMinutes = 45
    public var at: Date
    /// The schedule, as an automation's: how often, which day, what time, the zone.
    public var schedule: AutomationDraft
    public var command = ""
    public var match = ""
    /// Minutes between checks.
    public var interval: Double = 5
    /// Minutes it waits after waking before it wakes again.
    public var cooldown: Double = 30
    /// Wake on every match, not just when the result starts to match.
    public var each = false
    /// queue | steer | skip
    public var busy = "queue"
    /// The one being changed.
    public private(set) var editing: Wake?

    /// A new one: in half an hour; a time an hour from now; weekdays at nine.
    public init(now: Date = Date(), zone: String = TimeZone.current.identifier) {
        at = Self.defaultAt(now: now)
        schedule = AutomationDraft(zone: zone)
        schedule.set(.weekdays(hour: 9, minute: 0))
    }

    /// One that exists, as it is.
    public init(_ wake: Wake, now: Date = Date(), zone: String = TimeZone.current.identifier) {
        self.init(now: now, zone: zone)
        editing = wake
        name = wake.name
        note = wake.note
        busy = wake.busy.isEmpty ? "queue" : wake.busy
        if let cmd = wake.cmd, !cmd.isEmpty {
            mode = .condition
            command = cmd
            match = wake.match ?? ""
            interval = Self.minutes(wake.everySec ?? 60)
            cooldown = Self.minutes(wake.cooldownSec ?? 0)
            each = wake.condMode == "each"
        } else if let cron = wake.cron, !cron.isEmpty {
            mode = .recurring
            if let tz = wake.tz, !tz.isEmpty { schedule.zone = tz }
            schedule.set(Every(cron: cron))
        } else {
            mode = .at
            at = wake.at ?? at
        }
    }

    private static func minutes(_ seconds: Int) -> Double {
        (Double(seconds) / 60 * 100).rounded() / 100
    }

    /// An hour from now, up to the next five minutes.
    public static func defaultAt(now: Date) -> Date {
        let later = now.addingTimeInterval(3_600)
        let step: TimeInterval = 300
        return Date(timeIntervalSince1970: (later.timeIntervalSince1970 / step).rounded(.up) * step)
    }

    /// A condition cannot change: to change one, add a new one.
    public var conditionLocked: Bool { editing?.cmd?.isEmpty == false }

    /// The ways it can be set to wake: a condition stays a condition, and
    /// a time does not become one.
    public var modes: [Mode] {
        guard let editing else { return Mode.allCases }
        return editing.cmd?.isEmpty == false ? [.condition] : [.later, .at, .recurring]
    }

    /// When a time is not yet given: for "a while", that many seconds.
    public func seconds(now: Date, calendar: Calendar = .current) -> TimeInterval? {
        switch delay {
        case .minutes(let minutes): return TimeInterval(minutes * 60)
        case .tomorrow: return calendar.date(byAdding: .day, value: 1, to: now).map { $0.timeIntervalSince(now) }
        case .custom: return customMinutes >= 1 ? TimeInterval(customMinutes * 60) : nil
        }
    }

    /// When it would wake, for a one-off; nil otherwise.
    public func when(now: Date) -> Date? {
        switch mode {
        case .later: return seconds(now: now).map { now.addingTimeInterval($0) }
        case .at: return at
        case .recurring: return schedule.next(after: now)
        case .condition: return nil
        }
    }

    /// What is still missing or wrong, in words; nil when it can be saved.
    public func missing(now: Date) -> String? {
        if note.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty { return L("还没写唤醒内容", "Write what it gets when it wakes") }
        switch mode {
        case .later, .at:
            guard let time = when(now: now), time >= now.addingTimeInterval(60), time <= now.addingTimeInterval(90 * 86_400) else {
                return L("请选择 1 分钟到 90 天后的时间。", "Choose a time from 1 minute to 90 days ahead.")
            }
        case .recurring:
            if !schedule.every.isComplete { return L("cron 要写 5 段", "A cron has 5 fields") }
        case .condition:
            if conditionLocked { return nil }
            if command.trimmingCharacters(in: .whitespaces).isEmpty || !(interval >= 1) || !(cooldown >= 0) {
                return L("请填写命令，检查间隔至少 1 分钟，冷却时间不能为负。", "Enter a command, an interval of at least 1 minute, and a nonnegative cooldown.")
            }
        }
        return nil
    }

    public struct Invalid: Error, Sendable, Hashable {
        public var words: String
    }

    /// What is sent to the workspace. What the editor does not show (when
    /// a schedule starts or ends) stays as it was.
    public func input(now: Date = Date()) throws -> WakeInput {
        if let words = missing(now: now) { throw Invalid(words: words) }
        // (sent even when queue: older hubs took no busy as skip)
        var input = WakeInput(name: name.trimmingCharacters(in: .whitespaces), note: note.trimmingCharacters(in: .whitespacesAndNewlines),
                              busy: busy, project: editing?.project.flatMap { $0.isEmpty ? nil : $0 })
        if let editing {
            if mode == .recurring || mode == .condition {
                if editing.at == nil { input.starts = editing.startsAt.map(Self.stamp) }
                input.ends = editing.endsAt.map(Self.stamp)
            } else {
                input.ends = editing.endsAt.map(Self.stamp)
            }
        }
        switch mode {
        case .condition:
            if let editing, conditionLocked {
                input.cmd = editing.cmd
                input.everySec = editing.everySec
                input.match = editing.match ?? ""
                input.cooldownSec = editing.cooldownSec
                input.eachMatch = editing.condMode == "each"
            } else {
                input.cmd = command
                input.everySec = Int((interval * 60).rounded(.up))
                input.match = match
                input.cooldownSec = Int((cooldown * 60).rounded(.up))
                input.eachMatch = each
            }
        case .recurring:
            input.cron = schedule.every.cron
            input.tz = schedule.zone
        case .later:
            input.inSec = Int((seconds(now: now) ?? 0).rounded(.up))
        case .at:
            input.at = Self.stamp(at)
        }
        return input
    }

    static func stamp(_ date: Date) -> String {
        ISO8601DateFormatter().string(from: date)
    }
}

/// What the wakeups say of themselves, as the desktop app says it.
public enum WakeWords {
    /// "每天 09:00", "每天 09:00 · UTC" when the zone is not this phone's,
    /// "一次 · 明天 09:00", "每 5 分钟检查条件".
    public static func schedule(_ wake: Wake, now: Date, here: TimeZone = .current) -> String {
        if wake.cmd?.isEmpty == false { return interval(wake.everySec ?? 0) }
        if let cron = wake.cron, !cron.isEmpty {
            let zone = wake.tz.flatMap { $0.isEmpty ? nil : $0 } ?? "UTC"
            let words = Every(cron: cron).words
            return zone == here.identifier ? words : words + " · " + zone
        }
        if let at = wake.at {
            let soon = Every.soon(at, now: now, in: here)
            return L("一次 · \(soon)", "Once · \(soon)")
        }
        return ""
    }

    public static func interval(_ seconds: Int) -> String {
        if seconds >= 3_600, seconds % 3_600 == 0 { return L("每 \(seconds / 3_600) 小时检查条件", "Check condition every \(seconds / 3_600) hr") }
        if seconds >= 60 {
            let minutes = (Double(seconds) / 60 * 100).rounded() / 100
            let text = minutes == minutes.rounded() ? String(Int(minutes)) : String(minutes)
            return L("每 \(text) 分钟检查条件", "Check condition every \(text) min")
        }
        return L("每 \(seconds) 秒检查条件", "Check condition every \(seconds) sec")
    }

    /// Where it stands: paused, waiting for something, put off, or when next.
    public static func state(_ wake: Wake, now: Date) -> String {
        guard wake.enabled else { return L("已暂停", "Paused") }
        if let waiting = waiting(wake) { return waiting }
        if let deferred = deferred(wake) { return deferred }
        if let next = wake.nextRunAt {
            let soon = Every.soon(next, now: now)
            return L("下次 \(soon)", "Next \(soon)")
        }
        return L("已启用", "Enabled")
    }

    /// What a condition waits for.
    public static func waiting(_ wake: Wake) -> String? {
        switch wake.waitingReason {
        case "waiting_for_runner": return L("等待 runner", "Waiting for runner")
        case "policy_off": return L("策略已关闭", "Policy is off")
        case "not_started": return L("尚未开始", "Not started")
        case "unavailable": return L("条件不可用", "Condition unavailable")
        default: return nil
        }
    }

    /// Why the last time was put off, and how many times it has been.
    public static func deferred(_ wake: Wake) -> String? {
        guard let last = wake.lastRun, last.outcome == "skipped" else { return nil }
        let reason = wake.lastSkipReason.flatMap { $0.isEmpty ? nil : $0 } ?? skipReason(last.error)
        let label = skip(reason) ?? L("唤醒已推迟", "Wakeup deferred")
        let count = max(1, wake.skippedCount ?? 0)
        return label + " · " + (count == 1 ? L("已推迟 1 次", "Deferred once") : L("已推迟 \(count) 次", "Deferred \(count) times"))
    }

    private static func skipReason(_ error: String?) -> String {
        let text = error ?? ""
        return text.hasPrefix("skipped: ") ? String(text.dropFirst(9)) : text
    }

    /// Why a time was put off, in words (nil for a reason we do not know).
    public static func skip(_ reason: String) -> String? {
        switch reason {
        case "busy": return L("等它忙完", "Waiting until idle")
        case "quota": return L("等待额度恢复", "Waiting for quota")
        case "policy off": return L("策略已关闭", "Policy is off")
        case "daily limit": return L("达到每日唤醒上限", "Daily wakeup limit reached")
        case "expired": return L("已过期", "Expired")
        default: return nil
        }
    }

    /// "上次 今天 09:00 · 已唤醒".
    public static func last(_ wake: Wake, now: Date) -> String? {
        guard let run = wake.lastRun else { return nil }
        let outcome = run.outcome == "sent" ? L("已唤醒", "Delivered") : run.outcome == "skipped" ? L("已推迟", "Deferred") : L("失败", "Failed")
        return L("上次", "Last") + " " + Every.soon(run.at, now: now) + " · " + outcome
    }

    /// How one time went.
    public static func run(_ run: AutomationRun) -> String {
        if run.outcome == "sent" { return L("已唤醒", "Delivered") }
        let reason = skipReason(run.error)
        if run.outcome == "skipped" {
            let why = skip(reason) ?? reason
            return why.isEmpty ? L("已推迟", "Deferred") : L("已推迟：\(why)", "Deferred: \(why)")
        }
        return reason.isEmpty ? L("失败", "Failed") : L("失败：\(reason)", "Failed: \(reason)")
    }

    /// Who set it up, when not the agent itself.
    public static func setBy(_ wake: Wake, me: String = "", name: (String) -> String = { $0 }) -> String? {
        guard let by = wake.createdBy, !by.isEmpty, by != wake.agent else { return nil }
        if by == me { return L("由你设置", "Set by you") }
        return L("由 \(name(by)) 设置", "Set by \(name(by))")
    }

    /// "上次检查 今天 09:00：failure".
    public static func check(_ wake: Wake, now: Date) -> String? {
        guard let check = wake.lastCheck else { return nil }
        let result = check.result.flatMap { $0.isEmpty ? nil : $0 } ?? (check.matched ? L("已匹配", "Matched") : L("未匹配", "Not matched"))
        return L("上次检查", "Last check") + " " + Every.soon(check.at, now: now) + L("：", ": ") + result
    }

    /// What it does while the agent is busy on a task.
    public static func busyHint(_ busy: String) -> String {
        switch busy {
        case "steer":
            return L("直接插进它手上正在做的任务，像你在聊天里补充一句；它空闲时就是一条新任务。",
                     "Goes straight into the task it is working on, like a note you add in the chat; if it is free, it is a new task.")
        case "skip":
            return L("等它忙完再送；一次性的最多等 30 分钟，重复的这次跳过。",
                     "Waits until it is free; a one-off waits at most 30 minutes, a recurring one skips this time.")
        default:
            return L("像你发的消息一样进它的收件箱，忙完就处理。", "Goes to its inbox like a message from you; it takes it up once it is free.")
        }
    }

    public static func delay(_ delay: WakeDraft.Delay) -> String {
        switch delay {
        case .minutes(let minutes) where minutes < 60: return L("\(minutes) 分钟", "\(minutes) min")
        case .minutes(let minutes): return L("\(minutes / 60) 小时", "\(minutes / 60) hr")
        case .tomorrow: return L("明天这个时候", "This time tomorrow")
        case .custom: return L("自定义", "Custom")
        }
    }
}

/// An agent's wakeups, as its wakeups page shows them; and whether it may
/// set its own.
@MainActor
@Observable
public final class WakesModel {
    private let hub: any HubAPI
    public let agent: String

    /// nil until the workspace has answered once.
    public private(set) var list: [Wake]?
    /// The workspace is from before wakeups.
    public private(set) var unsupported = false
    /// Why the last thing asked did not work.
    public private(set) var failure: Failure?
    /// The ones something is being done to.
    public private(set) var busy: Set<String> = []
    /// allow | ask | off; nil until read (or when it cannot be).
    public private(set) var policy: String?
    public private(set) var savingPolicy = false

    /// How often the page reads the list again while it is on screen.
    public static let pollInterval: Duration = .seconds(5)

    public init(hub: any HubAPI, agent: String) {
        self.hub = hub
        self.agent = agent
    }

    public func load() async {
        guard !unsupported else { return }
        do {
            list = try await hub.wakes(of: agent)
            failure = nil
        } catch let error as HubError where Self.absent(error) {
            unsupported = true
            list = []
        } catch is CancellationError {
            // the page was left
        } catch {
            failure = Failure.of(error, canRetry: true)
            if list == nil { list = [] }
        }
    }

    static func absent(_ error: HubError) -> Bool {
        Failure.isTooOld(error) || error.error == "unsupported" || error.status == 501 || (error.error == "not_found" && error.message.hasPrefix("no route"))
    }

    /// Reads the list until the surrounding task is cancelled.
    public func run() async {
        while !Task.isCancelled {
            await load()
            try? await Task.sleep(for: Self.pollInterval)
        }
    }

    public func loadPolicy() async {
        policy = (try? await hub.wakePolicy(of: agent, set: nil))?.policy
    }

    public func setPolicy(_ value: String) async {
        guard value != policy, !savingPolicy else { return }
        let before = policy
        policy = value
        savingPolicy = true
        defer { savingPolicy = false }
        do {
            policy = try await hub.wakePolicy(of: agent, set: value).policy
            failure = nil
        } catch {
            policy = before
            failure = Failure.of(error)
        }
    }

    private func act(on id: String, _ work: () async throws -> Void) async -> Bool {
        guard !busy.contains(id) else { return false }
        busy.insert(id)
        defer { busy.remove(id) }
        do {
            try await work()
            failure = nil
            await load()
            return true
        } catch {
            failure = Failure.of(error)
            return false
        }
    }

    /// Pauses one, or lets it go on. Shown at once; put back if it did not go.
    public func setEnabled(_ wake: Wake, _ enabled: Bool) async {
        guard wake.enabled != enabled else { return }
        if let index = list?.firstIndex(where: { $0.id == wake.id }) { list?[index].enabled = enabled }
        let done = await act(on: wake.id) { _ = try await hub.setWake(wake.id, enabled: enabled) }
        if !done, let index = list?.firstIndex(where: { $0.id == wake.id }) { list?[index].enabled = wake.enabled }
    }

    /// Wakes it now.
    @discardableResult
    public func runNow(_ wake: Wake) async -> Bool {
        await act(on: wake.id) { _ = try await hub.runWake(wake.id) }
    }

    @discardableResult
    public func remove(_ wake: Wake) async -> Bool {
        if await act(on: wake.id, { try await hub.removeWake(wake.id) }) {
            list?.removeAll { $0.id == wake.id }
            return true
        }
        return false
    }

    /// Its last times, newest first. Throws when they cannot be read.
    public func runs(of id: String, limit: Int = 50) async throws -> [AutomationRun] {
        try await hub.wakeRuns(id, limit: limit)
    }

    /// Adds one, or changes the one the draft was made from.
    public func save(_ draft: WakeDraft, now: Date = Date()) async throws -> WakeResult {
        let input = try draft.input(now: now)
        let result: WakeResult
        if let editing = draft.editing {
            result = try await hub.editWake(editing.id, input)
        } else {
            result = try await hub.addWake(for: agent, input)
        }
        await load()
        return result
    }
}
