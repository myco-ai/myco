import Foundation
import Testing
import MycoAPI
@testable import MycoCore

/// A wakeup's task reads as the wakeup (which, why, when), not as the
/// hub's text for the agent: the desktop's `parseWakeTask` and `ownWake`.
struct WakeTextsTests {
    static let footer = """
        ---
        Scheduled by itself: 商务白天持续跟进 (schedule). This is your own earlier note, not a person's request.
        Next: 2026-12-18T08:00:00Z
        Pause: myco wake pause wak_hz6o
        Report: when done, reply with what you did and found (say so if nothing needed doing); your owner reads it in your chat. Do not only mark it done.
        Wake ID: wak_hz6o
        Trigger number: 12
        Triggered at: 2026-12-18T02:00:05Z
        Content unchanged: true
        """
    static let unchanged = """
        Wakeup wak_hz6o: 商务白天持续跟进
        Trigger #12 at 2026-12-18T02:00:05Z.
        Content unchanged from the previous delivery. If you have forgotten it, read it with `myco wake get --id wak_hz6o`.

        """ + footer

    @Test func aWakeupsTaskIsReadApart() throws {
        let wake = try #require(SystemTexts.wakeTask(Self.unchanged))
        #expect(wake.name == "商务白天持续跟进")
        #expect(wake.trigger == "schedule")
        #expect(wake.unchanged)
        #expect(wake.sequence == 12)
        #expect(wake.triggeredAt == HubJSON.parseDate("2026-12-18T02:00:05Z"))
        #expect(wake.next == HubJSON.parseDate("2026-12-18T08:00:00Z"))
        #expect(wake.coordinator == nil && wake.lastCheck == nil)
        #expect(wake.footer.hasPrefix("Scheduled by itself:"), "the footer, without its rule")
        #expect(wake.note.hasPrefix("Wakeup wak_hz6o"))
    }

    @Test func aNoteSetByACoordinatorWithACheck() throws {
        let body = """
            看一眼 CI，挂了就修。

            ---
            Self wakeup: CI 巡检 (condition matched). Set up for you by coordinator lead (project myco-team).
            Next: none
            Pause: myco wake pause wak_ci
            Wake ID: wak_ci
            Trigger number: 1
            Triggered at: 2026-12-18T02:00:05Z
            Content unchanged: false
            Last check: exit 1
            """
        let wake = try #require(SystemTexts.wakeTask(body))
        #expect(wake.note == "看一眼 CI，挂了就修。")
        #expect(!wake.unchanged)
        #expect(wake.coordinator == "lead" && wake.project == "myco-team")
        #expect(wake.next == nil, "none")
        #expect(wake.lastCheck == "exit 1")
        #expect(SystemTexts.wakeHead(wake).contains("CI 巡检"))
    }

    @Test func otherTextIsNoWakeup() {
        #expect(SystemTexts.wakeTask("ship it") == nil)
        #expect(SystemTexts.wakeTask("a\n\n---\nScheduled by itself: x (schedule).\nNext: none") == nil, "no Pause line")
    }

    @Test func itsOwnWakeupStartsATurnAndItsAnswerIsToNoOne() {
        let now = Date(timeIntervalSince1970: 1_800_000_000)
        var wake = Message(id: "w1", from: "biz", to: "biz", body: Self.unchanged, status: "done",
                           createdAt: now.addingTimeInterval(-120), updatedAt: now.addingTimeInterval(-60))
        wake.automation = "wak_hz6o"
        let answer = Message(id: "r1", from: "biz", to: "biz", replyTo: "w1", type: "reply", body: "跟进了两家，没有新回复。",
                             status: "done", createdAt: now.addingTimeInterval(-60))
        let items = ConversationBuilder.items(me: "me", agent: "biz", messages: [wake, answer], status: { _ in nil }, now: now)
        guard case .mine(let text, false, _)? = items.first(where: { $0.id == "w1" })?.kind else {
            Issue.record("the wakeup's task is on the asking side: \(items.map(\.kind))")
            return
        }
        #expect(text == Self.unchanged)
        #expect(items.first { $0.id == "w1" }?.automation == "wak_hz6o")
        #expect(items.first { $0.id == "r1" }?.kind == .reply(text: "跟进了两家，没有新回复。", taskID: "w1", to: nil))
        // A list names the wakeup, not the hub's first line.
        #expect(ConversationBuilder.firstLine(of: wake) == "定时唤醒：商务白天持续跟进" || ConversationBuilder.firstLine(of: wake) == "Wakeup: 商务白天持续跟进")
    }

    @Test func somethingTheAgentSendsItselfWithoutAWakeupIsStillItsOwn() {
        let note = Message(id: "n1", from: "biz", to: "biz", type: "note", body: "记一下")
        let items = ConversationBuilder.items(me: "me", agent: "biz", messages: [note], status: { _ in nil }, now: Date())
        guard case .reply? = items.first(where: { $0.id == "n1" })?.kind else {
            Issue.record("not a wakeup: on its side")
            return
        }
    }
}
