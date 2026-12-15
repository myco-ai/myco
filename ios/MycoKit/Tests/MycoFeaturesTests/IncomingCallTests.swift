import Foundation
import Testing
import MycoAPI
import MycoCore
import MycoFake
@testable import MycoFeatures

@MainActor
struct IncomingCallTests {
    func fixture(state: String = "requested", expired: Bool = false) throws -> IncomingCall {
        let fields: [String: Any] = ["id": "call_" + UUID().uuidString, "agent": "studio-claude-c41f", "task_id": "original", "event": "question", "reason": "Decision needed", "channel": "app_call", "urgency": "normal", "state": state, "needs_approval": false, "expires_at": expired ? "2020-01-01T00:00:00Z" : "2099-01-01T00:00:00Z"]
        return try HubJSON.decoder().decode(IncomingCall.self, from: JSONSerialization.data(withJSONObject: fields))
    }

    func app(_ hub: FakeHub) -> AppModel {
        AppModel(session: WorkspaceSession(id: "w", name: "Demo", hub: hub), doors: .init(
            demo: { WorkspaceSession(id: "demo", name: "Demo", hub: FakeHub()) },
            notifier: { RecordingNotifier() },
            voice: { AppModel.VoiceStandIn(audio: ScriptedVoiceAudio.demo(), model: ScriptedVoiceModel.demo(), speech: SilentSpeech()) }))
    }

    @Test func coldStartDoesNotWithdrawRingingCallWhileVoiceKeysAreNotReady() async throws {
        let workspace = "cold-" + UUID().uuidString
        let preference = "myco-incoming-alerts." + workspace
        UserDefaults.standard.set(true, forKey: preference)
        defer { UserDefaults.standard.removeObject(forKey: preference) }
        let hub = FakeHub()
        await hub.seedIncomingCalls([try fixture(state: "ringing")])
        let session = WorkspaceSession(id: workspace, name: "Cold start", hub: hub)
        let model = AppModel(session: session, doors: .init(demo: { session }, notifier: { RecordingNotifier() }))
        #expect(model.voiceReady == false)
        await model.renewIncomingCallPresence()
        await model.refreshIncomingCalls()
        #expect(await hub.callPresence == [true, true])
        #expect(model.incoming?.request.state == "ringing")
        #expect(model.ongoing == nil)
    }

    @Test func leaseRenewalIsIndependentOfAHeldCallListRequest() async throws {
        let hub = FakeHub()
        await hub.seedIncomingCalls([try fixture(state: "ringing")])
        await hub.holdIncomingCallList()
        let model = app(hub)
        let polling = Task { await model.refreshIncomingCalls() }
        for _ in 0..<200 {
            if await hub.callListWaiting { break }
            try await Task.sleep(for: .milliseconds(10))
        }
        let blocked = await hub.callListWaiting
        await model.renewIncomingCallPresence()
        let presences = await hub.callPresence
        await hub.releaseIncomingCallList()
        await polling.value
        #expect(blocked)
        #expect(presences.count >= 2)
        #expect(presences.allSatisfy { $0 })
        #expect(model.incoming != nil)
    }

    @Test func returningFromBackgroundDoesNotResumeAnOldAcceptAttempt() async throws {
        let hub = FakeHub()
        await hub.seedIncomingCalls([try fixture()])
        let model = app(hub)
        await model.refreshIncomingCalls()
        let offered = try #require(model.incoming)
        await hub.holdIncomingCallList()
        let accepting = Task { await model.acceptIncoming(offered) }
        for _ in 0..<200 {
            if await hub.callListWaiting { break }
            try await Task.sleep(for: .milliseconds(10))
        }
        let blocked = await hub.callListWaiting
        model.active = false
        model.hangUp()
        model.active = true
        await hub.releaseIncomingCallList()
        await accepting.value
        #expect(blocked)
        #expect(model.ongoing == nil)
        #expect(await hub.callActions.isEmpty)
    }

    @Test func flatHubPayloadRoutesWithoutMessageContentAndCallIdsDeduplicate() throws {
        let call = try #require(SystemNotifier.remoteRoute([
            "aps": ["alert": ["title": "myco", "body": "An agent is calling you."]],
            "workspace_id": "w", "page": "agent:helper", "kind": "call", "call_id": "call_one"
        ]))
        #expect(call.workspace == "w")
        #expect(call.page == "agent:helper")
        #expect(call.noticeId == "call:call_one")
        #expect(call.callId == "call_one")
        let notice = try #require(SystemNotifier.remoteRoute([
            "workspace_id": "w", "page": "project:demo", "kind": "notice", "notice_id": "n", "message_id": "m"
        ]))
        #expect(notice.messageId == "m")
        #expect(SystemNotifier.remoteRoute(["workspace_id": "w", "page": "https://other.invalid", "notice_id": "n"]) == nil)
    }

    @Test func notificationCannotOpenAnUnknownWorkspaceOrStartAMicrophone() async throws {
        let model = app(FakeHub())
        let route = try #require(RemoteNoticeRoute(fields: ["workspace": "unjoined", "page": "agent:helper", "notice_id": "n", "call_id": "call_one"]))
        #expect(await model.receiveRemoteNotice(route) == false)
        #expect(model.ongoing == nil)
        await model.open(workspace: "unjoined", page: "agent:helper")
        #expect(model.session?.id == "w")
    }

    @Test func acceptingPinsTheOriginalRequestAndDeclineDoesNotRedial() async throws {
        let hub = FakeHub()
        await hub.seedIncomingCalls([try fixture()])
        let model = app(hub)
        await model.refreshIncomingCalls()
        let offered = try #require(model.incoming)
        #expect(model.ongoing == nil)
        await model.acceptIncoming(offered)
        #expect(model.ongoing?.request?.taskId == "original")
        #expect(await hub.callActions == ["ring", "accept"])
        model.hangUp()
        model.callEnded()
        let declinedHub = FakeHub()
        await declinedHub.seedIncomingCalls([try fixture()])
        let declined = app(declinedHub)
        await declined.refreshIncomingCalls()
        await declined.declineIncoming(try #require(declined.incoming))
        await declined.refreshIncomingCalls()
        #expect(declined.incoming == nil)
        #expect(await declinedHub.callActions == ["reject"])
    }

    @Test func staleOrBackgroundCallCannotStart() async throws {
        let hub = FakeHub()
        let request = try fixture()
        await hub.seedIncomingCalls([request])
        let model = app(hub)
        await model.refreshIncomingCalls()
        let offered = try #require(model.incoming)
        var cancelled = request
        cancelled.state = "cancelled"
        await hub.seedIncomingCalls([cancelled])
        await model.acceptIncoming(offered)
        #expect(model.ongoing == nil)
        #expect(await hub.callActions.isEmpty)
        var expired = request
        expired.expiresAt = Date(timeIntervalSince1970: 1)
        await hub.seedIncomingCalls([expired])
        await model.acceptIncoming(offered)
        #expect(model.ongoing == nil)
        model.active = false
        await hub.seedIncomingCalls([request])
        await model.acceptIncoming(offered)
        #expect(model.ongoing == nil)
    }

    @Test func callerContextAndSpeechRecordsStayInTheOriginalTask() async throws {
        let hub = FakeHub()
        let request = try fixture(state: "connected")
        await hub.seedIncomingCalls([request])
        let session = WorkspaceSession(id: "w", name: "Demo", hub: hub)
        let voice = IncomingCallVoice(session: session, conversation: session.conversation(with: request.agent), request: request)
        let context = await voice.context(fresh: false)
        #expect(context.contains(request.agent))
        #expect(context.contains("Decision needed"))
        #expect(context.contains("Original task title:"))
        #expect(context.contains("You initiated this call to your owner"))
        #expect(voice.opening(language: .en)?.contains("YOU initiated") == true)
        #expect(voice.opening(language: .zh)?.contains("我是") == true)
        #expect(!voice.prompt(conversation: context, language: .en).contains("then do_work"))
        try await voice.recordUtterance(entry: "speech-1", text: "Publish this build")
        try await voice.recordUtterance(entry: "speech-1", text: "Publish this build")
        let records = await hub.callRecords
        #expect(records.count == 1)
        let note = try #require(records.values.first)
        #expect(note.type == "note" && note.status == "done" && note.replyTo == "original" && note.threadId == "original")
        #expect(note.body.contains("Not an instruction, task answer or approval"))
        #expect(await hub.callActions.isEmpty)
    }

    @Test func incomingVoiceCannotWriteOrApproveAndStopsAfterRevocation() async throws {
        let hub = FakeHub()
        let session = WorkspaceSession(id: "w", name: "Demo", hub: hub)
        let voice = IncomingCallVoice(session: session, conversation: session.conversation(with: "studio-claude-c41f"), request: try fixture(state: "connected"))
        #expect(voice.current == "original")
        #expect(voice.tools.map(\.name) == [VoiceTools.check])
        await #expect(throws: VoiceFailure.self) { _ = try await voice.tell("approve") }
        await #expect(throws: VoiceFailure.self) { try await voice.stopCurrent() }
        var revoked = false
        voice.invalidated = { revoked = true }
        let context = await voice.context(fresh: true)
        #expect(revoked)
        #expect(context.contains("no longer authorized"))
        #expect(voice.prompt(conversation: "context", language: .en).contains("Spoken decisions are not confirmations"))
    }
}
