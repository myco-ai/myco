import Foundation
import Testing
import MycoAPI
import MycoFake
@testable import MycoCore

@MainActor
struct RemoteNoticeTests {
    @Test func rejectsUnknownNavigationAndUnboundedMetadata() throws {
        #expect(RemoteNoticeRoute(fields: ["workspace": "w", "page": "https://evil.invalid", "notice_id": "n"]) == nil)
        #expect(RemoteNoticeRoute(fields: ["workspace": "w", "page": "agent:", "notice_id": "n"]) == nil)
        #expect(RemoteNoticeRoute(fields: ["workspace": "w", "page": "agent:a\n", "notice_id": "n"]) == nil)
        #expect(RemoteNoticeRoute(fields: ["workspace": String(repeating: "x", count: 513), "page": "agent:a", "notice_id": "n"]) == nil)
        let route = try #require(RemoteNoticeRoute(fields: ["workspace": "w", "page": "agent:helper", "notice_id": "n", "message_id": "m"]))
        #expect(route.party == "helper")
    }

    @Test func remoteAndLocalDeliveryShareMessageDeduplication() async throws {
        let hub = FakeHub()
        let session = WorkspaceSession(id: "w", name: "Demo", hub: hub)
        await session.refresh()
        var settings = NotificationSettings()
        settings.enabled = true
        let notifier = RecordingNotifier()
        let desk = NotificationDesk(notifier: notifier, settings: settings)
        await desk.check(session, active: true)
        await hub.deliver(from: "studio-claude-c41f", body: "A new answer")
        await session.refresh()
        let notice = try #require(session.notices.first)
        let route = try #require(RemoteNoticeRoute(fields: ["workspace": "w", "page": "agent:studio-claude-c41f", "notice_id": "n", "message_id": notice.id]))
        #expect(await desk.receiveRemote(route, session: session, active: false))
        #expect(await desk.receiveRemote(route, session: session, active: false) == false)
        await desk.check(session, active: false)
        #expect(notifier.posted.isEmpty)
    }

    @Test func remoteAlertsRespectMuteQuietAndVisibleConversation() async throws {
        let session = WorkspaceSession(id: "w", name: "Demo", hub: FakeHub())
        var settings = NotificationSettings()
        settings.enabled = true
        settings.muted = [NotificationSettings.muteKey(workspace: "w", party: "helper")]
        let desk = NotificationDesk(notifier: RecordingNotifier(), settings: settings)
        let fields = ["workspace": "w", "page": "agent:helper", "notice_id": "n"]
        #expect(await desk.receiveRemote(try #require(RemoteNoticeRoute(fields: fields)), session: session, active: false) == false)
        desk.settings.muted = []
        desk.onScreen = ("w", "helper")
        #expect(await desk.receiveRemote(try #require(RemoteNoticeRoute(fields: fields.merging(["notice_id": "n2"]) { _, b in b })), session: session, active: true) == false)
        desk.settings.quietHours = true
        desk.settings.quietFrom = 0
        desk.settings.quietTo = 1439
        let stamp = Calendar.current.date(bySettingHour: 12, minute: 0, second: 0, of: Date())!
        let quiet = NotificationDesk(notifier: RecordingNotifier(), settings: desk.settings, now: { stamp })
        #expect(await quiet.receiveRemote(try #require(RemoteNoticeRoute(fields: fields)), session: session, active: false) == false)
    }
}
