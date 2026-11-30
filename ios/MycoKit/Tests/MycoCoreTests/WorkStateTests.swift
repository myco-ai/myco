import Foundation
import Testing
import MycoAPI
@testable import MycoCore
import MycoFake

/// Usage limits in words (as the desktop's quota.ts), and an agent's goal
/// and background waits.
@MainActor
struct WorkStateTests {
    let now = Date(timeIntervalSince1970: 1_795_000_000)

    @Test func theTightestWindowIsSaidAsTheDesktopSaysIt() {
        let five = QuotaWindow(name: "five_hour", durationSec: 18_000, used: 0.62, resetsAt: now.addingTimeInterval(9_000))
        let week = QuotaWindow(name: "seven_day", durationSec: 604_800, used: 0.41)
        let quota = Quota(provider: "claude", plan: "claude_subscription", at: now, windows: [week, five])
        #expect(QuotaWords.worst(quota, now: now) == five)
        #expect(QuotaWords.pill(five) == L("5h 剩 38%", "5h 38% left"))
        #expect(QuotaWords.short(week) == "7d")
        #expect(QuotaWords.label(five) == L("5 小时", "5 hours"))
        #expect(QuotaWords.level(five) == .ok)
        #expect(QuotaWords.level(QuotaWindow(name: "x", used: 0.85)) == .low)
        #expect(QuotaWords.level(QuotaWindow(name: "x", used: 0.97)) == .out)
        #expect(QuotaWords.row(five, now: now) == L("剩 38% · 3 小时后重置", "38% left · resets in 3 h"))
        #expect(QuotaWords.source(quota) == L("Claude · Claude 订阅", "Claude · Claude plan"))
        #expect(QuotaWords.outNote(quota, now: now) == nil)
        // A spent window is the tightest, whatever the numbers.
        let out = QuotaWindow(name: "seven_day", durationSec: 604_800, used: 0.5, resetsAt: now.addingTimeInterval(3_600), status: "rejected")
        let spent = Quota(provider: "claude", at: now, windows: [five, out])
        #expect(QuotaWords.worst(spent, now: now) == out)
        #expect(QuotaWords.pill(out) == L("7d 用完", "7d out"))
        #expect(QuotaWords.outNote(spent, now: now)?.contains(L("额度已用完", "quota is used up")) == true)
        // A failed read with no numbers never looks like a full quota.
        #expect(!QuotaWords.hasNumbers(Quota(provider: "codex", status: "auth_required")))
        #expect(QuotaWords.status(Quota(provider: "codex", status: "auth_required")) == L("需要在 CLI 重新登录", "Sign in again in the CLI"))
    }

    @Test func aWarningAndAnOldReadingNeverClaimTheAccountIsOut() {
        let week = QuotaWindow(name: "seven_day", durationSec: 604_800, used: 0.86,
                               resetsAt: now.addingTimeInterval(86_400), status: "warning")
        let quota = Quota(provider: "claude", at: now.addingTimeInterval(-86_400), windows: [week])
        #expect(!QuotaWords.spent(week))
        #expect(QuotaWords.tight(week))
        #expect(QuotaWords.pill(week) == L("7d 剩 14%", "7d 14% left"))
        #expect(QuotaWords.old(quota, now: now))
        #expect(QuotaWords.staleNote(quota, now: now) != nil)
        #expect(QuotaWords.outNote(quota, now: now) == nil)
        var shared = quota
        shared.profileRef = "profile"
        shared.checkedAt = now
        #expect(!QuotaWords.old(shared, now: now))
        #expect(QuotaWords.staleNote(shared, now: now) != nil)
        #expect(QuotaWords.outNote(shared, now: now) == nil)
        let reset = Quota(provider: "claude", at: now, windows: [QuotaWindow(name: "seven_day", used: 1,
                           resetsAt: now.addingTimeInterval(-1), status: "rejected")])
        #expect(!QuotaWords.hasNumbers(reset, now: now))
        #expect(QuotaWords.outNote(reset, now: now) == nil)
    }

    /// Numbers shared from another agent on the same account say so, with
    /// no name; a sign-in this agent must do still comes first.
    @Test func sharedUsageSaysWhenAndASignInStillComesFirst() throws {
        let five = QuotaWindow(name: "five_hour", durationSec: 18_000, used: 0.3, resetsAt: now.addingTimeInterval(9_000))
        var quota = Quota(provider: "claude", plan: "claude_subscription", at: now.addingTimeInterval(-600), windows: [five])
        #expect(QuotaWords.sharedNote(quota, now: now) == nil)
        quota.shared = true
        quota.sharedAt = now.addingTimeInterval(-300)
        #expect(QuotaWords.sharedNote(quota, now: now) == L("同账号的另一个 agent 5 分钟前上报", "Reported by another agent on the same account 5m ago"))
        #expect(!QuotaWords.needsAction(quota))
        // This agent must sign in again: that is what the pill says, and
        // the shared numbers stay.
        quota.status = "auth_required"
        #expect(QuotaWords.needsAction(quota))
        #expect(QuotaWords.actionShort(quota) == L("需重新登录", "Sign in again"))
        #expect(QuotaWords.hasNumbers(quota, now: now))
        quota.status = "no_credentials"
        #expect(QuotaWords.actionShort(quota) == L("需配置 key", "Needs a key"))
        // As the hub sends it.
        let json = #"{"provider":"claude","status":"ok","at":"2026-11-30T10:00:00Z","shared":true,"shared_at":"2026-11-30T10:05:00Z","windows":[]}"#
        let decoded = try HubJSON.decoder().decode(Quota.self, from: Data(json.utf8))
        #expect(decoded.shared == true)
        #expect(decoded.sharedAt == ISO8601DateFormatter().date(from: "2026-11-30T10:05:00Z"))
    }

    @Test func aGoalAndAWaitAreReadAndChanged() async {
        let hub = FakeHub()
        let ops = WorkStateModel(hub: hub, agent: "vps-codex-90aa")
        await ops.load()
        #expect(ops.watches.map(\.id) == ["wat_demo1"])
        #expect(ops.goal == nil)
        let watch = ops.watches[0]
        await ops.extend(watch, seconds: 3_600)
        #expect((ops.watches.first?.deadline.timeIntervalSinceNow ?? 0) > 3_500)
        await ops.stop(watch)
        #expect(ops.watches.isEmpty)
        #expect(ops.endedWatches.map(\.state) == ["stopped"])
        #expect(WorkStateModel.watchEnded(ops.endedWatches[0]).contains("等 CI 跑完再发版"))

        let backend = WorkStateModel(hub: hub, agent: "studio-codex-7f3a")
        await backend.load()
        #expect(backend.goal?.round == 3)
        #expect(backend.rounds.count == 3)
        await backend.control("pause")
        #expect(backend.goal?.state == "paused")
        #expect(WorkStateModel.goalNote(backend.goal!) != nil)
        await backend.control("resume")
        await backend.setInterval(3_600)
        #expect(backend.goal?.everySec == 3_600)
        await backend.control("stop")
        #expect(backend.goal == nil)
        #expect(backend.endedGoals.first?.state == "stopped")
        // A new one; one at a time.
        #expect(await backend.start(objective: "写文档", doneWhen: "README 更新", every: 900, rounds: 8, hours: 2, project: nil))
        #expect(backend.goal?.objective == "写文档")
        #expect(!(await backend.start(objective: "又一个", doneWhen: "x", every: 900, rounds: 8, hours: 2, project: nil)))
    }

    @Test func anOlderWorkspaceHasNeither() async {
        let hub = FakeHub()
        await hub.setWithoutWorkState(true)
        let model = WorkStateModel(hub: hub, agent: "vps-codex-90aa")
        await model.load()
        #expect(model.unsupported)
        #expect(model.watches.isEmpty && model.goal == nil)
    }

    @Test func clocksAreSaidInMinutesAndHours() {
        #expect(WorkStateModel.span(720) == L("12 分钟", "12 min"))
        #expect(WorkStateModel.span(4_800) == L("1 小时 20 分", "1 h 20 min"))
        let goal = Goal(id: "g", agent: "a", objective: "o", doneWhen: "d", maxRounds: 16, deadline: now.addingTimeInterval(9_000), round: 3,
                        nextWakeAt: now.addingTimeInterval(720), startedAt: now.addingTimeInterval(-4_800))
        let line = WorkStateModel.goalLine(goal, now: now)
        #expect(line.contains(L("第 3/16 轮", "Round 3/16")))
        #expect(line.contains(L("还有 12 分钟", "in 12 min")))
        #expect(line.contains(L("已进行 1 小时 20 分", "1 h 20 min so far")))
    }
}

/// A plan closed above a chat stays closed when the chat is opened again,
/// until a new plan comes.
struct ClosedPlansTests {
    @Test func aClosedPlanIsRememberedPerChat() throws {
        let defaults = try #require(UserDefaults(suiteName: "closed-plans-\(UUID().uuidString)"))
        let chat = ClosedPlans.chat(workspace: "w", agent: "coder", project: nil)
        #expect(ClosedPlans.closed(in: chat, defaults: defaults) == nil)
        ClosedPlans.close("t1.plan", in: chat, defaults: defaults)
        #expect(ClosedPlans.closed(in: chat, defaults: defaults) == "t1.plan")
        // Another chat, another project: their own.
        #expect(ClosedPlans.closed(in: ClosedPlans.chat(workspace: "w", agent: "coder", project: "p"), defaults: defaults) == nil)
        // A newer plan closed replaces it.
        ClosedPlans.close("t2.plan", in: chat, defaults: defaults)
        #expect(ClosedPlans.closed(in: chat, defaults: defaults) == "t2.plan")
    }
}
