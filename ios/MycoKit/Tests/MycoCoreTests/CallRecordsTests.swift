import Foundation
import Testing
import MycoAPI
@testable import MycoCore

struct CallRecordsTests {
    private func call(_ state: String, _ detail: String? = nil) -> IncomingCall {
        var c = IncomingCall(id: "c", agent: "a", taskId: "t", event: "question", reason: "r", state: state, expiresAt: Date())
        c.detail = detail
        return c
    }

    @Test func heldBackCallsSayWhy() {
        AppLanguage.$forced.withValue(.zh) {
            #expect(CallRecords.outcome(of: call("failed", "quiet_hours")) == .init(word: "免打扰", heldBack: true))
            #expect(CallRecords.outcome(of: call("failed", "daily_limit")) == .init(word: "超出每日上限", heldBack: true))
            #expect(CallRecords.outcome(of: call("ended")) == .init(word: "已接通", heldBack: false))
            #expect(CallRecords.outcome(of: call("timed_out", "expired")).word == "未接")
            #expect(CallRecords.outcome(of: call("failed", "desktop_offline")).heldBack == false)
        }
        AppLanguage.$forced.withValue(.en) {
            #expect(CallRecords.outcome(of: call("failed", "quiet_hours")).word == "Quiet hours")
        }
    }

    @Test func quietHoursReadInTheWorkspacesZone() throws {
        let raw = #"{"version":1,"enabled":true,"zone":"Asia/Shanghai","quiet_from":1320,"quiet_to":480,"grants":[]}"#
        var policy = try HubJSON.decoder().decode(IncomingCallPolicy.self, from: Data(raw.utf8))
        AppLanguage.$forced.withValue(.zh) {
            #expect(CallRecords.quietHours(policy) == "22:00–08:00（Asia/Shanghai）")
        }
        policy.quietTo = policy.quietFrom
        #expect(CallRecords.quietHours(policy) == nil)
    }

    @Test func whenACallWasMadeOnThePhonesClock() {
        var calendar = Calendar(identifier: .gregorian)
        calendar.timeZone = TimeZone(identifier: "Asia/Shanghai")!
        let now = ISO8601DateFormatter().date(from: "2026-12-17T15:30:00Z")! // 23:30 there
        AppLanguage.$forced.withValue(.zh) {
            #expect(CallRecords.when(ISO8601DateFormatter().date(from: "2026-12-17T15:01:00Z")!, now: now, calendar: calendar) == "今天 23:01")
            #expect(CallRecords.when(ISO8601DateFormatter().date(from: "2026-12-16T00:16:00Z")!, now: now, calendar: calendar) == "昨天 08:16")
            #expect(CallRecords.when(ISO8601DateFormatter().date(from: "2026-12-14T01:30:00Z")!, now: now, calendar: calendar) == "12月14日 09:30")
        }
    }
}
