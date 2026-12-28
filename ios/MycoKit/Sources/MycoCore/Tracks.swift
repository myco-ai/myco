import Foundation
import MycoAPI

/// 推进中 (`myco track`): the things an agent, usually a coordinator, pushes
/// forward at the same time, at the top of its chat (the desktop app's
/// track bar). The rules, apart from the screen.
public enum TrackRules {
    /// The steps in hand: one, or several that go on together.
    public static func inHand(_ t: Track) -> [TrackStep] { t.steps.filter { $0.state == "doing" } }

    /// The person whose OK a step waits for now, "" when it is with an agent.
    public static func waitsFor(_ t: Track, _ s: TrackStep) -> String {
        guard t.isActive, s.state == "doing", s.returned == nil, let who = s.who, who.hasPrefix("@console:") else { return "" }
        return who
    }

    /// The steps in groups: those that go on together in one, others alone.
    public static func groups(_ steps: [TrackStep]) -> [[TrackStep]] {
        var out: [[TrackStep]] = []
        for s in steps {
            if s.together == true, !out.isEmpty { out[out.count - 1].append(s) } else { out.append([s]) }
        }
        return out
    }

    /// The steps that wait for me.
    public static func mine(_ t: Track, me: String) -> [TrackStep] {
        // (not known yet who I am: nothing is mine)
        guard !me.isEmpty else { return [] }
        return inHand(t).filter { waitsFor(t, $0) == me }
    }

    /// The one version of a step a person is asked about.
    public static func version(_ s: TrackStep) -> String { "\(s.id):\(s.round ?? 0)" }

    /// What it waits on me for: put away with these, it stays away until
    /// it asks again.
    public static func asked(_ t: Track, me: String) -> [String] { mine(t, me: me).map(version) }

    static func names(_ steps: [TrackStep]) -> String { steps.map(\.title).joined(separator: L("、", ", ")) }

    /// Where it stands, in a few words.
    public static func whereItStands(_ t: Track, me: String, name: (String) -> String) -> String {
        if t.state == "done" { return L("完成了", "Done") }
        if t.state == "dropped" {
            guard let outcome = t.outcome, !outcome.isEmpty else { return L("不做了", "Given up") }
            return L("不做了：\(outcome)", "Given up: \(outcome)")
        }
        let cur = inHand(t)
        guard let s = cur.first else { return "" }
        let yours = mine(t, me: me)
        if !yours.isEmpty { return L("等你审批：\(names(yours))", "Needs your OK: \(names(yours))") }
        if cur.count > 1 { return L("\(cur.count) 步同时进行：\(names(cur))", "\(cur.count) steps at the same time: \(names(cur))") }
        let who = waitsFor(t, s)
        if !who.isEmpty { return L("等\(name(who))审批：\(s.title)", "Waiting for \(name(who)): \(s.title)") }
        if s.returned != nil { return L("在改：\(s.title)", "Making changes: \(s.title)") }
        if let doer = s.who, !doer.isEmpty { return "\(s.title) · \(name(doer))" }
        return s.title
    }

    /// The word on the one step in hand, beside where it stands.
    public static func note(_ t: Track) -> String? {
        let cur = inHand(t)
        guard t.isActive, cur.count == 1, let s = cur.first, waitsFor(t, s).isEmpty, s.returned == nil,
              let note = s.note, !note.isEmpty else { return nil }
        return note
    }

    /// Since when these steps stand as they do (the longest); for one that
    /// ended, when it ended.
    public static func stands(_ t: Track, me: String) -> Date? {
        guard t.isActive else { return t.endedAt }
        let yours = mine(t, me: me)
        let steps = yours.isEmpty ? inHand(t) : yours
        return steps.compactMap { $0.returned?.at ?? $0.startedAt }.min() ?? t.updatedAt
    }

    /// How long: 刚刚, N 分钟, N 小时, N 天.
    public static func since(_ date: Date?, now: Date) -> String {
        guard let date else { return "" }
        let s = Int((now.timeIntervalSince(date)).rounded())
        if s < 60 { return L("刚刚", "just now") }
        let m = s / 60
        if m < 60 { return L("\(m) 分钟", "\(m) min") }
        let h = m / 60
        if h < 24 { return L("\(h) 小时", "\(h) h") }
        return L("\(h / 24) 天", "\(h / 24) d")
    }

    /// Under a step: who does it, and where it is.
    public static func small(_ s: TrackStep, of t: Track, me: String, name: (String) -> String, now: Date) -> String {
        let doer = name(s.who ?? t.agent)
        let clock = { (d: Date?) in d?.formatted(date: Calendar.current.isDateInToday(d ?? now) ? .omitted : .numeric, time: .shortened) ?? "" }
        switch s.state {
        case "done":
            if s.approved == true { return L("\(name(s.by ?? ""))通过 · \(clock(s.doneAt))", "\(name(s.by ?? "")) approved · \(clock(s.doneAt))") }
            return "\(doer) · \(clock(s.doneAt))"
        case "skipped": return L("跳过", "Skipped")
        case "todo": return doer
        default:
            if let back = s.returned {
                return L("\(name(t.agent))在改 · \(since(back.at, now: now))", "\(name(t.agent)) is on it · \(since(back.at, now: now))")
            }
            let who = waitsFor(t, s)
            let head = who.isEmpty ? doer : (who == me ? L("等你审批", "Needs your OK") : L("等\(doer)审批", "Waiting for \(doer)"))
            return "\(head) · \(since(s.startedAt, now: now))"
        }
    }

    /// What the agent is told when a step is approved, or sent back.
    public static func approveWords(_ s: TrackStep, of t: Track) -> String {
        L("「\(s.title)」通过了，继续推进「\(t.title)」。", "“\(s.title)” is approved. Carry on with “\(t.title)”.")
    }

    public static func changeWords(_ s: TrackStep, of t: Track, note: String) -> String {
        L("「\(s.title)」要改（\(t.title)）：\(note)", "“\(s.title)” needs changes (\(t.title)): \(note)")
    }

    /// What the agent is told when it is not pushed any more.
    public static func stopWords(_ t: Track) -> String {
        L("「\(t.title)」不用再推进了。", "No need to push “\(t.title)” forward any more.")
    }
}

/// An agent's tracks (going, and ended in the last day), read every few
/// seconds while its chat is open, with what I closed or put away on this
/// device. Older hubs: nothing.
@MainActor
@Observable
public final class TracksModel {
    private let hub: any HubAPI
    public let agent: String
    /// Who I am here (known once the workspace has said).
    private let whoAmI: @MainActor () -> String
    public var me: String { whoAmI() }
    private let defaults: UserDefaults

    public private(set) var all: [Track] = []
    /// The workspace is from before tracks.
    public private(set) var unsupported = false
    public private(set) var busy: String?
    public private(set) var failure: Failure?
    /// Ended ones closed (×), kept on this device.
    public private(set) var hidden: [String]
    /// Ones still going put away, with what each waited on me for then.
    public private(set) var away: [String: String]

    static let hiddenKey = "myco-track-bar-hidden"
    static let awayKey = "myco-track-bar-away"
    static let keep: TimeInterval = 86_400

    public init(hub: any HubAPI, agent: String, me: @escaping @MainActor () -> String, defaults: UserDefaults = .standard) {
        self.hub = hub
        self.agent = agent
        self.whoAmI = me
        self.defaults = defaults
        hidden = defaults.stringArray(forKey: Self.hiddenKey) ?? []
        away = (defaults.dictionary(forKey: Self.awayKey) as? [String: String]) ?? [:]
    }

    public func load() async {
        do {
            let list = try await hub.tracks(agent: agent)
            if list != all { all = list }
            unsupported = false
            bringBack()
        } catch let error as HubError where error.status == 404 || error.error == "not_found" || Failure.isTooOld(error) {
            unsupported = true
            all = []
        } catch is CancellationError {
            return
        } catch {
            // (a failed look keeps what was shown)
        }
    }

    /// Those of a chat: a project's chat shows that project's, the agent's
    /// own chat all.
    public func tracks(project: String?, now: Date = Date()) -> [Track] {
        all.filter { t in
            (project == nil || t.project == nil || t.project == project) && !hidden.contains(t.id)
                && (t.isActive || now.timeIntervalSince(t.endedAt ?? .distantPast) < Self.keep)
        }
    }

    public func isAway(_ t: Track) -> Bool {
        guard let was = away[t.id] else { return false }
        if !t.isActive { return true }
        let then = Set(was.split(separator: ",").map(String.init))
        return TrackRules.asked(t, me: me).allSatisfy { then.contains($0) }
    }

    public func yours(_ t: Track) -> Bool { !TrackRules.mine(t, me: me).isEmpty }

    /// Shown: what waits for me first, then in the order they were started;
    /// ended ones last.
    public func rows(project: String?, now: Date = Date()) -> [Track] {
        func rank(_ t: Track) -> Int { yours(t) ? 0 : (t.isActive ? 1 : 2) }
        return tracks(project: project, now: now).filter { !isAway($0) }.sorted {
            (rank($0), $0.createdAt, $0.id) < (rank($1), $1.createdAt, $1.id)
        }
    }

    /// Put away, still going.
    public func putAway(project: String?, now: Date = Date()) -> [Track] {
        tracks(project: project, now: now).filter { $0.isActive && isAway($0) }
    }

    /// Closes one that ended.
    public func hide(_ ids: [String]) {
        hidden = Array((hidden.filter { !ids.contains($0) } + ids).suffix(200))
        defaults.set(hidden, forKey: Self.hiddenKey)
    }

    /// Puts one still going away: it carries on, and is back when it needs
    /// my OK again.
    public func putAway(_ t: Track) {
        away[t.id] = TrackRules.asked(t, me: me).joined(separator: ",")
        saveAway()
    }

    public func putBack(_ tracks: [Track]) {
        for t in tracks { away[t.id] = nil }
        saveAway()
    }

    /// Back because it needs my OK: it stays (my answer does not send it
    /// away again).
    private func bringBack() {
        let back = all.filter { $0.isActive && away[$0.id] != nil && !isAway($0) }
        if !back.isEmpty { putBack(back) }
    }

    private func saveAway() {
        if away.count > 200 { away = Dictionary(uniqueKeysWithValues: away.sorted { $0.key < $1.key }.suffix(200).map { ($0.key, $0.value) }) }
        defaults.set(away, forKey: Self.awayKey)
    }

    /// My OK on a step.
    @discardableResult
    public func approve(_ s: TrackStep, of t: Track) async -> Bool {
        await act("ok:\(s.id)") {
            try await self.hub.decideTrack(t.id, TrackDecision(step: s.id, round: s.round, approve: true, body: TrackRules.approveWords(s, of: t)))
        }
    }

    /// What to change on a step: it goes back to the agent.
    @discardableResult
    public func sendBack(_ s: TrackStep, of t: Track, note: String) async -> Bool {
        let note = note.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !note.isEmpty else { return false }
        return await act("no:\(s.id)") {
            try await self.hub.decideTrack(t.id, TrackDecision(step: s.id, round: s.round, approve: false, note: note,
                                                               body: TrackRules.changeWords(s, of: t, note: note)))
        }
    }

    /// It is not pushed any more: the agent is told, and it goes from here.
    @discardableResult
    public func drop(_ t: Track) async -> Bool {
        let done = await act("end:\(t.id)") { try await self.hub.dropTrack(t.id, body: TrackRules.stopWords(t)) }
        if done { hide([t.id]) }
        return done
    }

    public func clearFailure() { failure = nil }

    private func act(_ what: String, _ call: @escaping () async throws -> Track) async -> Bool {
        guard busy == nil else { return false }
        busy = what
        failure = nil
        defer { busy = nil }
        do {
            let changed = try await call()
            if let i = all.firstIndex(where: { $0.id == changed.id }) { all[i] = changed }
            return true
        } catch {
            failure = Failure.of(error)
            await load()
            return false
        }
    }
}
