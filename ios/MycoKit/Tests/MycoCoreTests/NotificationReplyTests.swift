import Foundation
import Testing
import MycoAPI
import MycoFake
@testable import MycoCore

/// Answering a question from its notification, and notifications that do
/// not show what was said.
@MainActor
struct NotificationReplyTests {
    @Test func aRemoteOrLocalQuestionCarriesWhatItAnswers() {
        let remote: [AnyHashable: Any] = ["aps": ["category": "MYCO_ASK"], "workspace_id": "w1", "task_id": "t1", "question_id": "q1", "kind": "notice"]
        let reply = NotificationReply.of(remote, text: "  1  ", install: "i1")
        #expect(reply == NotificationReply(workspace: "w1", task: "t1", question: "q1", text: "1", key: "notif:i1:q1"))
        let local: [AnyHashable: Any] = ["workspace": "w2", "page": "agent:a", "task_id": "t2", "question_id": "q2"]
        #expect(NotificationReply.of(local, text: "Tokyo", install: "i1")?.workspace == "w2")
        // Nothing typed, or not a question: nothing to send.
        #expect(NotificationReply.of(remote, text: "  ", install: "i1") == nil)
        #expect(NotificationReply.of(["workspace_id": "w1", "message_id": "m"], text: "hi", install: "i1") == nil)
        // Another device answers with another key.
        #expect(NotificationReply.of(remote, text: "1", install: "i2")?.key != reply?.key)
    }

    @Test func theOutcomeIsToldOnlyWhenItWasNotSent() {
        #expect(NotificationReply.outcome(of: nil) == .sent)
        #expect(NotificationReply.outcome(of: HubError(error: "conflict", message: "")) == .answeredElsewhere)
        #expect(NotificationReply.outcome(of: HubError(error: "invalid_state", message: "")) == .answeredElsewhere)
        #expect(NotificationReply.outcome(of: HubError(error: "unreachable", message: "")) == .failed)
        #expect(NotificationReply.words(.sent) == nil)
        AppLanguage.$forced.withValue(.zh) {
            #expect(NotificationReply.words(.answeredElsewhere)?.title == "这个问题已经回答过了")
        }
    }

    @Test func theSameAnswerGoesOnceAndOnlyToItsQuestion() async throws {
        let hub = FakeHub()
        await hub.addSecretDemo()
        try await hub.answer("msg_ask_task", question: "msg_ask_q", body: "1", idempotencyKey: "k1")
        // A retry of the same reply: still one answer.
        try await hub.answer("msg_ask_task", question: "msg_ask_q", body: "1", idempotencyKey: "k1")
        #expect(await hub.answeredWithKey.count == 1)
        // Another device, after it was answered: refused.
        await #expect(throws: HubError.self) {
            try await hub.answer("msg_ask_task", question: "msg_ask_q", body: "2", idempotencyKey: "k2")
        }
    }

    @Test func aQuestionsNoticeCanBeAnsweredAndPreviewsCanBeOff() async {
        let hub = FakeHub()
        let session = WorkspaceSession(id: "w1", name: "Demo", hub: hub)
        await session.refresh()
        let notifier = RecordingNotifier()
        var settings = NotificationSettings()
        settings.enabled = true
        let desk = NotificationDesk(notifier: notifier, settings: settings)
        await desk.check(session, active: true)

        var question = Message(id: "q1", from: "vps-codex-90aa", to: FakeHub.me, threadId: "t1", replyTo: "t1", type: "progress", body: "A or B?", status: "done", createdAt: Date())
        question.ask = true
        await hub.add(question)
        await session.refresh()
        await desk.check(session, active: false)
        #expect(notifier.posted.last?.taskId == "t1")
        #expect(notifier.posted.last?.questionId == "q1")
        #expect(notifier.posted.last?.body == "A or B?")

        // Previews off: only that there is news, and nothing to answer.
        desk.settings.showsPreview = false
        await hub.deliver(from: "studio-claude-c41f", body: "secret plans")
        var second = question
        second.id = "q2"
        second.threadId = "t2"
        second.replyTo = "t2"
        second.createdAt = Date().addingTimeInterval(1)
        await hub.add(second)
        await session.refresh()
        await desk.check(session, active: false)
        let quiet = notifier.posted.suffix(2)
        #expect(quiet.count == 2)
        #expect(quiet.allSatisfy { $0.title == "myco" && !$0.body.contains("secret") && !$0.body.contains("A or B") && $0.taskId == nil })
    }

    @Test func previewsAreOnUnlessTurnedOffAndOldSettingsStillRead() throws {
        var settings = NotificationSettings()
        #expect(settings.showsPreview)
        settings.showsPreview = false
        let data = try JSONEncoder().encode(settings)
        #expect(try JSONDecoder().decode(NotificationSettings.self, from: data).showsPreview == false)
        // Kept before previews could be turned off.
        let old = #"{"enabled":true,"progressToo":false,"quietHours":false,"quietFrom":1380,"quietTo":480,"muted":[]}"#
        #expect(try JSONDecoder().decode(NotificationSettings.self, from: Data(old.utf8)).showsPreview)
    }
}
