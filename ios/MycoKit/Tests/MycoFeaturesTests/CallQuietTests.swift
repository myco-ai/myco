import Foundation
import Testing
import MycoAPI
import MycoCore
import MycoFake
@testable import MycoFeatures

/// The call quiet hours a phone edits are the workspace's own (the desktop's
/// too), and calls they held back show in the recent calls.
@MainActor
struct CallQuietTests {
    private func policy(from: Int = 1320, to: Int = 480, zone: String = "Asia/Shanghai", extra: [String: Any] = [:]) throws -> IncomingCallPolicy {
        var fields: [String: Any] = ["version": 4, "enabled": true, "daily_limit": 10, "used_today": 2, "zone": zone,
                                     "quiet_from": from, "quiet_to": to, "grants": []]
        fields.merge(extra) { $1 }
        return try HubJSON.decoder().decode(IncomingCallPolicy.self, from: JSONSerialization.data(withJSONObject: fields))
    }

    private func app(_ hub: FakeHub) -> AppModel {
        AppModel(session: WorkspaceSession(id: "w", name: "Demo", hub: hub), doors: .init(
            demo: { WorkspaceSession(id: "demo", name: "Demo", hub: FakeHub()) },
            notifier: { RecordingNotifier() }))
    }

    @Test func quietHoursChangedOnThePhoneAreSavedOnTheWorkspace() async throws {
        let hub = FakeHub()
        await hub.seedIncomingCallPolicy(try policy())
        let model = app(hub)
        await model.loadIncomingPolicy()
        await model.setIncomingQuietHours(from: 23 * 60 + 30, to: 7 * 60)
        let saved = try await hub.incomingCallPolicy()
        #expect(saved.quietFrom == 23 * 60 + 30 && saved.quietTo == 7 * 60)
        #expect(saved.version == 5)
        #expect(saved.dailyLimit == 10 && saved.zone == "Asia/Shanghai")
        #expect(model.incomingPolicy?.quietFrom == 23 * 60 + 30)
        #expect(model.incomingProblem == nil)
    }

    @Test func turningQuietHoursOffMakesTheBoundsEqualAndOnBringsTheDefault() async throws {
        let hub = FakeHub()
        await hub.seedIncomingCallPolicy(try policy())
        let model = app(hub)
        await model.loadIncomingPolicy()
        await model.setIncomingQuietHours(from: 1320, to: 1320)
        #expect(CallRecords.quietHours(try await hub.incomingCallPolicy()) == nil)
        await model.setIncomingQuietHours(from: CallRecords.defaultQuiet.from, to: CallRecords.defaultQuiet.to)
        let saved = try await hub.incomingCallPolicy()
        #expect(saved.quietFrom == 1320 && saved.quietTo == 480)
    }

    @Test func theTimeZoneIsSavedAndAnUnknownOneIsNot() async throws {
        let hub = FakeHub()
        await hub.seedIncomingCallPolicy(try policy())
        let model = app(hub)
        await model.loadIncomingPolicy()
        await model.setIncomingQuietZone("Not/AZone")
        #expect(try await hub.incomingCallPolicy().zone == "Asia/Shanghai")
        await model.setIncomingQuietZone("Europe/Berlin")
        #expect(try await hub.incomingCallPolicy().zone == "Europe/Berlin")
        #expect(model.incomingPolicy?.zone == "Europe/Berlin")
    }

    @Test func quietHoursThatCouldNotBeSavedAreNotShownAsSaved() async throws {
        let hub = FakeHub()
        await hub.seedIncomingCallPolicy(try policy(), refuseSave: true)
        let model = app(hub)
        await model.loadIncomingPolicy()
        await model.setIncomingQuietHours(from: 60, to: 120)
        #expect(model.incomingPolicy?.quietFrom == 1320)
        #expect(model.incomingProblem != nil)
    }

    @Test func aLimitAndQuietHoursChangedOneAfterTheOtherBothStay() async throws {
        let hub = FakeHub()
        await hub.seedIncomingCallPolicy(try policy())
        let model = app(hub)
        await model.loadIncomingPolicy()
        await model.setIncomingDailyLimit(5)
        await model.setIncomingQuietHours(from: 0, to: 360)
        let saved = try await hub.incomingCallPolicy()
        #expect(saved.dailyLimit == 5 && saved.quietFrom == 0 && saved.quietTo == 360)
    }

    // Who else may edit the quiet hours is the desktop's to grant: a phone
    // that does not know the field must leave it out, never send it empty.
    @Test func aSavedPolicySendsNeitherQuietEditorsNorTheCountOfToday() throws {
        var p = try policy(extra: ["quiet_editors": [["agent": "a", "agent_id": "ag_1"]]])
        p.usedToday = nil
        let json = try JSONSerialization.jsonObject(with: HubJSON.encoder().encode(p)) as? [String: Any] ?? [:]
        #expect(json["quiet_editors"] == nil)
        #expect(json["used_today"] == nil)
        #expect(json["quiet_from"] as? Int == 1320 && json["zone"] as? String == "Asia/Shanghai")
    }

    @Test func recentCallsAreTheLastWeekNewestFirstWithHeldBackOnesKept() async throws {
        let hub = FakeHub()
        let now = Date()
        func call(_ id: String, _ ago: TimeInterval, state: String, detail: String? = nil) -> IncomingCall {
            var c = IncomingCall(id: id, agent: "studio-claude-c41f", taskId: "t", event: "question", reason: "r", state: state, expiresAt: now)
            c.detail = detail
            c.createdAt = now.addingTimeInterval(-ago)
            return c
        }
        var undated = call("undated", 0, state: "ended")
        undated.createdAt = nil
        await hub.seedIncomingCalls([
            call("old", 8 * 86400, state: "ended"),
            call("morning", 7 * 3600, state: "ended"),
            call("night", 60, state: "failed", detail: "quiet_hours"),
            undated,
        ])
        let model = app(hub)
        await model.loadRecentCalls()
        #expect(model.recentCalls.map(\.id) == ["night", "morning"])
        #expect(CallRecords.outcome(of: model.recentCalls[0]).heldBack)
    }

    @Test func aCallsTimeIsReadFromTheWorkspace() throws {
        let raw = #"{"id":"call_1","agent":"a","task_id":"t","event":"question","reason":"r","channel":"app_call","urgency":"normal","state":"failed","detail":"quiet_hours","needs_approval":false,"created_at":"2026-12-17T15:01:11.483Z","expires_at":"2026-12-17T15:11:11Z","rang_at":"0001-01-01T00:00:00Z","quiet_until":"2026-12-18T08:00:00+08:00"}"#
        let call = try HubJSON.decoder().decode(IncomingCall.self, from: Data(raw.utf8))
        #expect(call.createdAt == HubJSON.parseDate("2026-12-17T15:01:11.483Z"))
        #expect(call.detail == "quiet_hours")
    }
}
