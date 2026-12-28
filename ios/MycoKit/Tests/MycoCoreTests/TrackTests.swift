import Foundation
import Testing
import MycoAPI
import MycoFake
@testable import MycoCore

/// 推进中: where each thing stands, and what I close or put away (the
/// desktop app's track bar).
@MainActor
struct TrackTests {
    let me = "@console:alice"
    let t0 = Date(timeIntervalSince1970: 1_800_000_000)
    let name: (String) -> String = { $0 == "@console:alice" ? "你" : ($0 == "@console:bob" ? "bob" : $0) }

    func track(_ steps: [TrackStep], state: String = "active", outcome: String? = nil) -> Track {
        Track(id: "trk_1", agent: "lead", title: "上线", state: state, steps: steps, outcome: outcome, createdAt: t0)
    }

    @Test func whereEachStands() {
        AppLanguage.$forced.withValue(.zh) {
            let mine = TrackStep(id: "a", title: "确认文案", state: "doing", who: me, startedAt: t0)
            #expect(TrackRules.whereItStands(track([mine]), me: me, name: name) == "等你审批：确认文案")
            #expect(TrackRules.waitsFor(track([mine]), mine) == me)
            let bobs = TrackStep(id: "a", title: "确认文案", state: "doing", who: "@console:bob")
            #expect(TrackRules.whereItStands(track([bobs]), me: me, name: name) == "等bob审批：确认文案")
            var back = mine
            back.returned = .init(by: me, note: "短一点", at: t0)
            #expect(TrackRules.whereItStands(track([back]), me: me, name: name) == "在改：确认文案")
            #expect(TrackRules.waitsFor(track([back]), back).isEmpty, "sent back: with the agent again")
            let two = [TrackStep(id: "a", title: "画图", state: "doing", who: "coder"),
                       TrackStep(id: "b", title: "写结论", state: "doing", together: true)]
            #expect(TrackRules.whereItStands(track(two), me: me, name: name) == "2 步同时进行：画图、写结论")
            #expect(TrackRules.whereItStands(track([two[0]]), me: me, name: name) == "画图 · coder")
            #expect(TrackRules.whereItStands(track(two, state: "done"), me: me, name: name) == "完成了")
            #expect(TrackRules.whereItStands(track(two, state: "dropped", outcome: "不需要了"), me: me, name: name) == "不做了：不需要了")
            // (before the workspace says who I am, nothing waits for me)
            #expect(TrackRules.mine(track(two), me: "").isEmpty)
            #expect(TrackRules.whereItStands(track(two), me: "", name: name) == "2 步同时进行：画图、写结论")
            // (an ended one waits for no one)
            #expect(TrackRules.waitsFor(track([mine], state: "done"), mine).isEmpty)
        }
    }

    @Test func stepsThatGoOnTogetherShareAGroup() {
        let steps = [TrackStep(id: "a", title: "a"), TrackStep(id: "b", title: "b"), TrackStep(id: "c", title: "c", together: true),
                     TrackStep(id: "d", title: "d", together: true), TrackStep(id: "e", title: "e")]
        #expect(TrackRules.groups(steps).map { $0.map(\.id) } == [["a"], ["b", "c", "d"], ["e"]])
    }

    @Test func sinceWhenInFewWords() {
        AppLanguage.$forced.withValue(.zh) {
            #expect(TrackRules.since(t0, now: t0.addingTimeInterval(30)) == "刚刚")
            #expect(TrackRules.since(t0, now: t0.addingTimeInterval(600)) == "10 分钟")
            #expect(TrackRules.since(t0, now: t0.addingTimeInterval(7_300)) == "2 小时")
            #expect(TrackRules.since(t0, now: t0.addingTimeInterval(3 * 86_400)) == "3 天")
        }
    }

    @Test func approvingMovesItOnAndTellsTheAgent() async throws {
        let hub = FakeHub()
        await hub.addTracks(agent: "lead", now: Date())
        let defaults = try #require(UserDefaults(suiteName: "track-tests-1"))
        defaults.removePersistentDomain(forName: "track-tests-1")
        let model = TracksModel(hub: hub, agent: "lead", me: { FakeHub.me }, defaults: defaults)
        await model.load()
        let rows = model.rows(project: nil)
        #expect(rows.map(\.id) == ["trk_launch", "trk_report"], "the one that waits for me first")
        let t = rows[0]
        let step = try #require(TrackRules.mine(t, me: FakeHub.me).first)
        // What to change: back with the agent, and it says so.
        #expect(await model.sendBack(step, of: t, note: "  标题短一点 "))
        let back = try #require(model.all.first { $0.id == t.id })
        #expect(back.steps[1].returned?.note == "标题短一点")
        #expect(!model.yours(back))
        // A decision on a step that waits no more is refused, and says why.
        #expect(!(await model.approve(step, of: t)))
        #expect(model.failure != nil)
        let words = await hub.trackWords
        #expect(words.count == 1 && words[0].contains("标题短一点"))
    }

    @Test func putAwayItComesBackWhenItNeedsMyOK() async throws {
        let hub = FakeHub()
        await hub.addTracks(agent: "lead", now: Date())
        let defaults = try #require(UserDefaults(suiteName: "track-tests-2"))
        defaults.removePersistentDomain(forName: "track-tests-2")
        let model = TracksModel(hub: hub, agent: "lead", me: { FakeHub.me }, defaults: defaults)
        await model.load()
        let report = try #require(model.all.first { $0.id == "trk_report" })
        model.putAway(report)
        #expect(model.rows(project: nil).map(\.id) == ["trk_launch"])
        #expect(model.putAway(project: nil).map(\.id) == ["trk_report"])
        // Kept on this device.
        let again = TracksModel(hub: hub, agent: "lead", me: { FakeHub.me }, defaults: defaults)
        await again.load()
        #expect(again.rows(project: nil).map(\.id) == ["trk_launch"])
        // The one waiting for me, put away: back once it asks a new version.
        let launch = try #require(model.all.first { $0.id == "trk_launch" })
        model.putAway(launch)
        #expect(model.rows(project: nil).isEmpty)
        var asked = launch
        asked.steps[1].round = 2
        #expect(!model.isAway(asked))
        model.putBack([report])
        #expect(model.rows(project: nil).map(\.id) == ["trk_report"])
        // An ended one closed goes; stopping one tells the agent.
        #expect(await model.drop(report))
        #expect(model.hidden.contains("trk_report"))
        let words = await hub.trackWords
        #expect(words.count == 1 && words[0].contains("整理周报"))
    }

    @Test func anOlderWorkspaceHasNone() async {
        let hub = FakeHub()
        await hub.setWithoutTracks(true)
        let model = TracksModel(hub: hub, agent: "lead", me: { FakeHub.me })
        await model.load()
        #expect(model.unsupported)
        #expect(model.rows(project: nil).isEmpty)
    }
}
