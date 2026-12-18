import Foundation
import Testing
import MycoAPI
import MycoFake
@testable import MycoCore

/// An agent's wakeups: what the editor sends, what each row says, and the
/// page's list against a workspace.
@MainActor
struct WakesTests {
    let shanghai = TimeZone(identifier: "Asia/Shanghai")!
    /// Tuesday 2026-11-17 16:30 in Shanghai.
    let tuesday = Date(timeIntervalSince1970: 1_794_904_200)

    @Test func aNewOneWakesInHalfAnHourByDefault() throws {
        var draft = WakeDraft(now: tuesday, zone: "Asia/Shanghai")
        #expect(draft.mode == .later)
        #expect(draft.missing(now: tuesday) != nil)
        draft.note = "  看一下邮件  "
        draft.name = " 邮件 "
        let input = try draft.input(now: tuesday)
        #expect(input.note == "看一下邮件")
        #expect(input.name == "邮件")
        #expect(input.inSec == 1_800)
        #expect(input.busy == "queue")
        #expect(input.cron == nil && input.at == nil && input.cmd == nil)
        // A time an hour on, up to the next five minutes.
        #expect(WakeDraft.defaultAt(now: tuesday.addingTimeInterval(60)) == tuesday.addingTimeInterval(3_900))

        draft.delay = .custom
        draft.customMinutes = 0
        #expect(draft.missing(now: tuesday) != nil)
        draft.customMinutes = 90
        #expect(try draft.input(now: tuesday).inSec == 5_400)
    }

    @Test func eachWayToWakeIsSentAsTheWorkspaceTakesIt() throws {
        var draft = WakeDraft(now: tuesday, zone: "Asia/Shanghai")
        draft.note = "巡检"
        draft.mode = .at
        draft.at = tuesday.addingTimeInterval(30)
        #expect(throws: WakeDraft.Invalid.self) { try draft.input(now: tuesday) }
        draft.at = tuesday.addingTimeInterval(91 * 86_400)
        #expect(throws: WakeDraft.Invalid.self) { try draft.input(now: tuesday) }
        draft.at = tuesday.addingTimeInterval(7_200)
        #expect(try draft.input(now: tuesday).at == "2026-11-17T10:30:00Z")

        draft.mode = .recurring
        draft.schedule.set(.daily(hour: 8, minute: 15))
        var input = try draft.input(now: tuesday)
        #expect(input.cron == "15 8 * * *")
        #expect(input.tz == "Asia/Shanghai")
        draft.schedule.set(.cron("0 9 *"))
        #expect(draft.missing(now: tuesday) != nil)

        draft.mode = .condition
        #expect(draft.missing(now: tuesday) != nil)
        draft.command = "gh run list -L 1"
        draft.match = "^failure$"
        draft.interval = 2.5
        draft.cooldown = 0
        draft.each = true
        input = try draft.input(now: tuesday)
        #expect(input.cmd == "gh run list -L 1")
        #expect(input.everySec == 150)
        #expect(input.cooldownSec == 0)
        #expect(input.eachMatch == true)
        #expect(input.match == "^failure$")
        draft.interval = 0.5
        #expect(draft.missing(now: tuesday) != nil)
    }

    @Test func oneThatExistsOpensAsItIsAndKeepsWhatIsNotShown() throws {
        var recurring = Wake(id: "wak_1", agent: "ops", name: "巡检", note: "看磁盘", project: "infra", cron: "0 9 * * 1-5", tz: "UTC", busy: "skip")
        recurring.startsAt = tuesday
        recurring.endsAt = tuesday.addingTimeInterval(86_400)
        var draft = WakeDraft(recurring, now: tuesday, zone: "Asia/Shanghai")
        #expect(draft.mode == .recurring)
        #expect(draft.schedule.every == .weekdays(hour: 9, minute: 0))
        #expect(draft.schedule.zone == "UTC")
        #expect(draft.busy == "skip")
        #expect(draft.modes == [.later, .at, .recurring])
        draft.note = "看磁盘和内存"
        let input = try draft.input(now: tuesday)
        #expect(input.note == "看磁盘和内存")
        #expect(input.project == "infra")
        #expect(input.starts == "2026-11-17T08:30:00Z")
        #expect(input.ends == "2026-11-18T08:30:00Z")
        #expect(input.cron == "0 9 * * 1-5" && input.tz == "UTC")

        // A condition cannot change: what is sent is what it was.
        let condition = Wake(id: "wak_2", agent: "ops", name: "CI", note: "看 CI", cmd: "gh run list", match: "^failure$",
                             everySec: 90, condMode: "each", cooldownSec: 600)
        var locked = WakeDraft(condition, now: tuesday)
        #expect(locked.conditionLocked)
        #expect(locked.modes == [.condition])
        #expect(locked.interval == 1.5)
        #expect(locked.cooldown == 10)
        #expect(locked.each)
        locked.command = "something else"
        locked.interval = 0
        let kept = try locked.input(now: tuesday)
        #expect(kept.cmd == "gh run list")
        #expect(kept.everySec == 90)
        #expect(kept.cooldownSec == 600)
        #expect(kept.eachMatch == true)

        let once = Wake(id: "wak_3", agent: "ops", name: "一次", note: "提醒", at: tuesday.addingTimeInterval(3_600))
        let draftOnce = WakeDraft(once, now: tuesday)
        #expect(draftOnce.mode == .at)
        #expect(draftOnce.at == tuesday.addingTimeInterval(3_600))
    }

    @Test func eachRowSaysWhereItStands() {
        AppLanguage.$forced.withValue(.zh) {
            var wake = Wake(id: "wak_1", agent: "ops", createdBy: "@console:alice", name: "巡检", note: "看磁盘",
                            cron: "0 9 * * *", tz: "Asia/Shanghai", nextRunAt: tuesday.addingTimeInterval(59_400))
            #expect(WakeWords.schedule(wake, now: tuesday, here: shanghai) == "每天 09:00")
            #expect(WakeWords.schedule(wake, now: tuesday, here: TimeZone(identifier: "UTC")!) == "每天 09:00 · Asia/Shanghai")
            #expect(WakeWords.setBy(wake) == "由 @console:alice 设置")
            #expect(WakeWords.setBy(wake, me: "@console:alice") == "由你设置")
            wake.enabled = false
            #expect(WakeWords.state(wake, now: tuesday) == "已暂停")
            wake.enabled = true
            wake.lastRun = AutomationRun(id: "r", at: tuesday, trigger: "schedule", outcome: "skipped", error: "skipped: busy")
            wake.skippedCount = 3
            #expect(WakeWords.state(wake, now: tuesday) == "等它忙完 · 已推迟 3 次")
            #expect(WakeWords.last(wake, now: tuesday)?.hasSuffix("已推迟") == true)
            wake.lastRun?.outcome = "sent"
            #expect(WakeWords.state(wake, now: tuesday).hasPrefix("下次 "))
            wake.waitingReason = "waiting_for_runner"
            #expect(WakeWords.state(wake, now: tuesday) == "等待 runner")

            let mine = Wake(id: "wak_2", agent: "ops", createdBy: "ops", name: "x", note: "y", at: tuesday.addingTimeInterval(600))
            #expect(WakeWords.setBy(mine) == nil)
            #expect(WakeWords.schedule(mine, now: tuesday, here: shanghai) == "一次 · 今天 16:40")
            #expect(WakeWords.interval(300) == "每 5 分钟检查条件")
            #expect(WakeWords.interval(90) == "每 1.5 分钟检查条件")
            #expect(WakeWords.interval(7_200) == "每 2 小时检查条件")
            #expect(WakeWords.interval(30) == "每 30 秒检查条件")

            #expect(WakeWords.run(AutomationRun(id: "a", at: tuesday, trigger: "schedule", outcome: "sent")) == "已唤醒")
            #expect(WakeWords.run(AutomationRun(id: "b", at: tuesday, trigger: "schedule", outcome: "skipped", error: "skipped: quota")) == "已推迟：等待额度恢复")
            #expect(WakeWords.run(AutomationRun(id: "c", at: tuesday, trigger: "schedule", outcome: "failed", error: "agent gone")) == "失败：agent gone")
        }
    }

    @Test func aWakeupFromAnOlderHubStillReads() throws {
        let json = #"{"id":"wak_1","agent":"ops","name":"巡检","note":"看","enabled":true,"cron":"0 9 * * *","tz":"UTC","cooldown_sec":0}"#
        let wake = try HubJSON.decoder().decode(Wake.self, from: Data(json.utf8))
        #expect(wake.busy == "queue")
        #expect(wake.cron == "0 9 * * *")
        #expect(wake.cmd == nil)
    }

    @Test func thePageListsThemAndActsOnThem() async throws {
        let hub = FakeHub(scenario: .cards)
        let model = WakesModel(hub: hub, agent: "vps-codex-90aa")
        await model.load()
        #expect(model.list?.map(\.id) == ["wak_demo", "wak_ci"])
        let daily = try #require(model.list?.first)

        await model.setEnabled(daily, false)
        #expect(model.list?.first?.enabled == false)
        #expect(try await hub.wakes(of: "vps-codex-90aa").first?.enabled == false)
        await model.setEnabled(try #require(model.list?.first), true)

        // Woken now: a task from it to itself, marked as the wakeup's.
        #expect(await model.runNow(daily))
        let sent = try #require(await hub.allMessages().last)
        #expect(sent.automation == "wak_demo")
        #expect(sent.from == "vps-codex-90aa" && sent.to == "vps-codex-90aa")
        #expect(SystemTexts.wakeTask(sent.body)?.trigger == "manual")
        #expect(model.list?.first?.lastRun?.trigger == "manual")
        #expect(try await model.runs(of: "wak_demo").count == 4)

        var draft = WakeDraft()
        draft.name = "提醒"
        draft.note = "看一下 PR"
        let added = try await model.save(draft)
        #expect(added.status == "applied")
        #expect(model.list?.count == 3)
        var change = WakeDraft(try #require(added.wake))
        change.note = "看一下 PR 和 CI"
        _ = try await model.save(change)
        #expect(model.list?.last?.note == "看一下 PR 和 CI")
        #expect(await model.remove(try #require(model.list?.last)))
        #expect(model.list?.count == 2)

        await model.loadPolicy()
        #expect(model.policy == "allow")
        await model.setPolicy("off")
        #expect(model.policy == "off")
        await #expect(throws: HubError.self) { _ = try await model.save(draft) }

        await hub.setUnreachable(true)
        await model.load()
        #expect(model.failure?.kind == .transient)
        #expect(model.list?.count == 2)
        await hub.setUnreachable(false)
    }

    @Test func aWorkspaceFromBeforeWakeupsSaysSo() async {
        let hub = FakeHub(scenario: .cards)
        await hub.setTooOldForWakes(true)
        let model = WakesModel(hub: hub, agent: "vps-codex-90aa")
        await model.load()
        #expect(model.unsupported)
        #expect(model.list == [])
        #expect(model.failure == nil)
    }
}
