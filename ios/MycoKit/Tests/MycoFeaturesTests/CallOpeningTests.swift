import Foundation
import Testing
import MycoAPI
@testable import MycoCore
import MycoFake
@testable import MycoFeatures

@MainActor
struct CallOpeningTests {
    func connected(reason: String) throws -> IncomingCall {
        let fields: [String: Any] = ["id": "call_" + UUID().uuidString, "agent": "studio-claude-c41f", "task_id": "original", "event": "question",
                                     "reason": reason, "channel": "app_call", "urgency": "normal", "state": "connected",
                                     "needs_approval": false, "expires_at": "2099-01-01T00:00:00Z"]
        return try HubJSON.decoder().decode(IncomingCall.self, from: JSONSerialization.data(withJSONObject: fields))
    }

    func voice(_ hub: FakeHub, _ call: IncomingCall) -> IncomingCallVoice {
        let session = WorkspaceSession(id: "w", name: "Demo", hub: hub)
        return IncomingCallVoice(session: session, conversation: session.conversation(with: call.agent), request: call)
    }

    @Test func theOpeningLineSaysWhoIsCallingAndWhy() throws {
        let hub = FakeHub()
        let call = try connected(reason: "登录页的文案需要你定一下。\nDetails: see task")
        let line = try #require(voice(hub, call).openingLine(language: .zh))
        #expect(line.hasPrefix("你好，我是"))
        #expect(line.hasSuffix("打给你是因为登录页的文案需要你定一下。"))
        #expect(!line.contains("Details"))
        let english = try #require(voice(hub, try connected(reason: "A decision needs your attention")).openingLine(language: .en))
        #expect(english.hasSuffix("I'm calling because a decision needs your attention. "))
        let bare = try #require(voice(hub, try connected(reason: "")).openingLine(language: .zh))
        #expect(!bare.contains("因为"))
    }

    @Test func theModelIsToldWhatWasAlreadySaid() throws {
        let hub = FakeHub()
        let one = voice(hub, try connected(reason: "需要你选一个方案"))
        let line = try #require(one.openingLine(language: .zh))
        let lead = try #require(one.opening(language: .zh))
        #expect(lead.contains(line))
        #expect(lead.contains("不要重复"))
    }

    @Test func aReasonIsSaidInOneBreath() {
        #expect(IncomingCallVoice.spoken("  需要你决定。 ") == "需要你决定")
        #expect(IncomingCallVoice.spoken(String(repeating: "长", count: 120)).count == 80)
        #expect(IncomingCallVoice.lowered("API keys expire today") == "API keys expire today")
        #expect(IncomingCallVoice.lowered("The build broke") == "the build broke")
    }

    @Test func theContextReadOnAcceptIsTheOneTheOpeningUses() async throws {
        let hub = FakeHub()
        let call = try connected(reason: "需要你决定")
        await hub.seedIncomingCalls([call])
        let one = voice(hub, call)
        one.prefetch()
        let context = await one.context(fresh: false)
        #expect(context.contains("Reason you called: 需要你决定"))
        #expect(await hub.callContextReads == 1)
        // Asked again for the latest, it is read again.
        _ = await one.context(fresh: true)
        #expect(await hub.callContextReads == 2)
    }

    @Test func aTimelineKeepsEachStageOnceAndClosesAtTheFirstSound() {
        let timeline = CallTimeline()
        timeline.mark("accepted")
        timeline.mark("accepted")
        timeline.mark("context")
        timeline.finish("first_sound")
        timeline.mark("late")
        #expect(timeline.marks.map(\.stage) == ["accepted", "context", "first_sound"])
        #expect(timeline.summary.hasPrefix("accepted="))
        #expect(timeline.marks.map(\.ms) == timeline.marks.map(\.ms).sorted())
    }
}
