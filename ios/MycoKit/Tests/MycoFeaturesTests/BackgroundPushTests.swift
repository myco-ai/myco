import Foundation
import Testing
import MycoAPI
import MycoCore
import MycoFake
import MycoStore
@testable import MycoFeatures

/// The workspaces joined, in memory, counting how often a hub is made.
private actor CountingBook: WorkspaceBook {
    let records: [WorkspaceRecord]
    let hub: FakeHub
    private(set) var hubsMade = 0

    init(records: [WorkspaceRecord], hub: FakeHub) {
        self.records = records
        self.hub = hub
    }

    func all() async -> [WorkspaceRecord] { records }
    func selected() async -> String? { records.first?.id }
    func select(_ id: String?) async {}
    func join(link: String) async throws -> WorkspaceRecord { throw JoinError.notALink }
    func hub(of id: String) async -> (any HubAPI)? {
        hubsMade += 1
        await Task.yield()
        return records.contains(where: { $0.id == id }) ? hub : nil
    }
    func rename(_ id: String, to name: String) async {}
    func leave(_ id: String) async {}
}

@MainActor
struct BackgroundPushTests {
    private func woken(_ book: CountingBook) -> AppModel {
        AppModel(session: nil, doors: .init(
            demo: { WorkspaceSession(id: "demo", name: "Demo", hub: FakeHub()) },
            book: book,
            notifier: { RecordingNotifier() }))
    }

    private func record(_ id: String) -> WorkspaceRecord {
        WorkspaceRecord(id: id, name: id, url: URL(string: "https://hub.example")!)
    }

    // PushKit can hand over a new VoIP token, and the system can run a
    // background refresh, before SwiftUI ever starts the app. The push sync
    // then needs the workspaces read, without the UI's `started`.
    @Test func aTokenThatArrivesWithoutTheUIStillHasWorkspacesToRegisterWith() async {
        let book = CountingBook(records: [record("w1"), record("w2")], hub: FakeHub())
        let model = woken(book)
        #expect(model.workspacesLoaded == false)
        async let first: Void = model.loadWithoutUI()
        async let second: Void = model.loadWithoutUI()
        _ = await (first, second)
        #expect(model.workspacesLoaded)
        #expect(model.started == false)
        #expect(model.workspaces.map(\.id) == ["w1", "w2"])
        // Both waited for one read: each workspace's session was made once.
        #expect(await book.hubsMade == 2)
    }

    @Test func aBackgroundRefreshReadsTheWorkspacesForThePushSync() async {
        let book = CountingBook(records: [record("w1")], hub: FakeHub())
        let model = woken(book)
        await model.refreshInBackground()
        #expect(model.workspacesLoaded)
        #expect(model.started == false)
        await model.refreshInBackground()
        #expect(await book.hubsMade == 1)
    }

    @Test func startingTheUIAfterABackgroundReadDoesNotLoseIt() async {
        let book = CountingBook(records: [record("w1")], hub: FakeHub())
        let model = woken(book)
        await model.loadWithoutUI()
        await model.start(restoring: true)
        #expect(model.started)
        #expect(model.workspacesLoaded)
        #expect(model.workspaces.map(\.id) == ["w1"])
    }

    private func result(_ fields: [String: Any]) throws -> PushDeviceResult {
        try HubJSON.decoder().decode(PushDeviceResult.self, from: JSONSerialization.data(withJSONObject: fields))
    }

    private func request(callMode: String) -> PushDeviceRequest {
        PushDeviceRequest(workspaceId: "w", environment: "production", alertToken: "", voipToken: callMode == "voip" ? "v" : "",
                          callMode: callMode, notificationPrefs: .init(enabled: false, progressToo: false, quietHours: false,
                                                                       quietFrom: 0, quietTo: 0, zone: "UTC", mutedTargets: []))
    }

    @Test func callsAreReadyOnlyWhenTheHubCanActuallyRingThisPhone() throws {
        let voip = request(callMode: "voip")
        #expect(AppModel.callsReady(voip, try result(["voip": true, "supported": true, "configured": true, "call_delivery": "voip"])))
        // An older Hub says nothing of delivery: accepting voip counts.
        #expect(AppModel.callsReady(voip, try result(["voip": true, "supported": true, "configured": true])))
        // Registered, but the Hub has no APNs key: nothing would ring.
        #expect(!AppModel.callsReady(voip, try result(["voip": true, "supported": true, "configured": false, "call_delivery": "voip"])))
        #expect(!AppModel.callsReady(voip, try result(["voip": true, "supported": false, "configured": false])))
        #expect(!AppModel.callsReady(voip, try result(["voip": false, "supported": true, "configured": true])))
        #expect(!AppModel.callsReady(voip, try result(["voip": true, "supported": true, "configured": true, "call_delivery": "call_alert"])))
        #expect(!AppModel.callsReady(voip, try result(["voip": true, "supported": true, "configured": true, "call_reregister": true])))
        #expect(!AppModel.callsReady(request(callMode: "off"), try result(["voip": true, "supported": true, "configured": true])))
    }

    private func policy(limit: Int) throws -> IncomingCallPolicy {
        let fields: [String: Any] = ["version": 1, "enabled": true, "daily_limit": limit, "used_today": 1, "zone": "UTC",
                                     "quiet_from": 0, "quiet_to": 0, "grants": []]
        return try HubJSON.decoder().decode(IncomingCallPolicy.self, from: JSONSerialization.data(withJSONObject: fields))
    }

    private func app(_ hub: FakeHub) -> AppModel {
        AppModel(session: WorkspaceSession(id: "w", name: "Demo", hub: hub), doors: .init(
            demo: { WorkspaceSession(id: "demo", name: "Demo", hub: FakeHub()) },
            notifier: { RecordingNotifier() }))
    }

    @Test func aDailyLimitThatCouldNotBeSavedIsNotShownAsSaved() async throws {
        let hub = FakeHub()
        await hub.seedIncomingCallPolicy(try policy(limit: 3), refuseSave: true)
        let model = app(hub)
        await model.loadIncomingPolicy()
        #expect(model.incomingPolicy?.dailyLimit == 3)
        await model.setIncomingDailyLimit(7)
        #expect(model.incomingPolicy?.dailyLimit == 3)
        #expect(model.incomingProblem != nil)
        #expect(try await hub.incomingCallPolicy().dailyLimit == 3)
    }

    @Test func aSavedDailyLimitIsTheHubsAnswer() async throws {
        let hub = FakeHub()
        await hub.seedIncomingCallPolicy(try policy(limit: 3))
        let model = app(hub)
        await model.loadIncomingPolicy()
        await model.setIncomingDailyLimit(7)
        #expect(model.incomingPolicy?.dailyLimit == 7)
        #expect(model.incomingProblem == nil)
        #expect(try await hub.incomingCallPolicy().dailyLimit == 7)
    }
}
