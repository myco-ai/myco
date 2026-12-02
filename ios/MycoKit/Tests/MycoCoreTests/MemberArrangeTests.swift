import Foundation
import Testing
import MycoAPI
@testable import MycoCore

/// A list of conversations by state, as Claude Code's project list (and
/// the desktop's memberArrange.tsx), and in the order picked.
struct MemberArrangeTests {
    let now = Date(timeIntervalSince1970: 1_800_000_000)

    func status(_ name: String, _ state: String, queued: Int = 0, asking: Int? = nil, stale: Int? = nil,
                current: [Message] = [], statusAt: Date? = nil, seen: Date? = nil) -> AgentStatus {
        var agent = Agent(id: "id-" + name, name: name)
        agent.statusAt = statusAt
        agent.lastSeenAt = seen
        return AgentStatus(agent: agent, state: state, queued: queued, current: current, asking: asking, stale: stale)
    }

    @Test func eachStandsInOneStateInTheDesktopsOrder() {
        func isMe(_ who: String) -> Bool { who == "me" }
        var mine = Message(id: "t1", from: "me", to: "a", body: "?", status: "held")
        mine.asking = "q1"
        var theirs = Message(id: "t2", from: "boss", to: "b", body: "?", status: "held")
        theirs.asking = "q2"
        let rows = [
            status("idle", "idle"),
            status("away", "offline"),
            status("asks-me", "idle", asking: 1, current: [mine]),
            // A question to someone else does not wait on me.
            status("asks-boss", "idle", asking: 1, current: [theirs]),
            status("busy", "working"),
            status("stuck", "idle", stale: 1),
            status("queued", "pending", queued: 2),
        ]
        #expect(StateGroup.of(rows[2], isMe: isMe) == .asking)
        #expect(StateGroup.of(rows[3], isMe: isMe) == .idle)
        let groups = StateGroup.groups(rows, isMe: isMe)
        #expect(groups.map(\.state) == [.asking, .working, .stuck, .queued, .idle, .offline])
        #expect(groups.map { $0.rows.map(\.agent.name) } == [["asks-me"], ["busy"], ["stuck"], ["queued"], ["idle", "asks-boss"], ["away"]])
        #expect(StateGroup.asking.words == L("等你回复", "Needs your input"))
    }

    @Test func theOrderIsTheOnePicked() {
        let rows = [
            status("b-old", "idle", statusAt: now.addingTimeInterval(-3_600)),
            status("a-new", "idle", statusAt: now.addingTimeInterval(-60)),
            status("c-away", "offline", seen: now.addingTimeInterval(-600)),
        ]
        let name = { (s: AgentStatus) in s.agent.name }
        #expect(MemberOrder.sorted(rows, by: .busy, name: name).map(\.agent.name) == ["b-old", "a-new", "c-away"])
        #expect(MemberOrder.sorted(rows, by: .recent, name: name).map(\.agent.name) == ["a-new", "c-away", "b-old"])
        #expect(MemberOrder.sorted(rows, by: .name, name: name).map(\.agent.name) == ["a-new", "b-old", "c-away"])
    }

    @Test func whatWasPickedIsKeptAndTheDefaultFollowsTheProject() throws {
        let defaults = try #require(UserDefaults(suiteName: "arrange-\(UUID().uuidString)"))
        // Nothing picked: the project's own groups when it has any.
        #expect(MemberArrange.load(defaults: defaults) == MemberArrange())
        #expect(MemberArrange().group(hasCustom: true) == .custom)
        #expect(MemberArrange().group(hasCustom: false) == .state)
        // My groups, in a project with none: by state.
        #expect(MemberArrange(group: .custom).group(hasCustom: false) == .state)
        MemberArrange(group: .plain, sort: .recent).save(defaults: defaults)
        #expect(MemberArrange.load(defaults: defaults) == MemberArrange(group: .plain, sort: .recent))
        // The list of every conversation keeps its own.
        #expect(MemberArrange.load(all: true, defaults: defaults) == MemberArrange())
    }
}
