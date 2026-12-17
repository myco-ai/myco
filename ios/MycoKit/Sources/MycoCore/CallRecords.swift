import Foundation
import MycoAPI

/// The phone's list of recent agent calls, and how each one ended: a call
/// the workspace held back (quiet hours, the daily limit) never rings, so
/// this is where the person sees that it was made at all.
public enum CallRecords {
    /// How a call ended, in a word or two, and whether the workspace's own
    /// call rules held it back (shown as a warning, not as a missed call).
    public struct Outcome: Equatable, Sendable {
        public var word: String
        public var heldBack: Bool
    }

    public static func outcome(of call: IncomingCall) -> Outcome {
        switch (call.state, call.detail ?? "") {
        case (_, "quiet_hours"): return Outcome(word: L("免打扰", "Quiet hours"), heldBack: true)
        case (_, "daily_limit"): return Outcome(word: L("超出每日上限", "Daily limit reached"), heldBack: true)
        case ("requested", _), ("ringing", _): return Outcome(word: L("正在呼叫", "Calling"), heldBack: false)
        case ("connected", _): return Outcome(word: L("通话中", "In progress"), heldBack: false)
        case ("ended", _): return Outcome(word: L("已接通", "Answered"), heldBack: false)
        case ("rejected", _): return Outcome(word: L("已拒接", "Declined"), heldBack: false)
        case ("timed_out", _): return Outcome(word: L("未接", "Missed"), heldBack: false)
        case ("cancelled", _): return Outcome(word: L("已取消", "Cancelled"), heldBack: false)
        case (_, "disabled"): return Outcome(word: L("来电已关闭", "Calls were off"), heldBack: true)
        default: return Outcome(word: L("没有响铃", "Did not ring"), heldBack: false)
        }
    }

    /// The calls of the last week, newest first, at most `limit`. A call
    /// without a time (very old Hubs) cannot be placed and is left out.
    public static func recent(_ calls: [IncomingCall], now: Date = Date(), limit: Int = 10) -> [IncomingCall] {
        let since = now.addingTimeInterval(-7 * 24 * 60 * 60)
        let dated = calls.filter { ($0.createdAt ?? .distantPast) >= since }
        return Array(dated.sorted { ($0.createdAt ?? .distantPast) > ($1.createdAt ?? .distantPast) }.prefix(limit))
    }

    /// When a call was made, on the phone's clock: "今天 23:01", "昨天 08:16",
    /// "12月15日 09:30".
    public static func when(_ date: Date, now: Date = Date(), calendar: Calendar = .current) -> String {
        let clock = String(format: "%02d:%02d", calendar.component(.hour, from: date), calendar.component(.minute, from: date))
        if calendar.isDate(date, inSameDayAs: now) { return L("今天 ", "Today ") + clock }
        if let yesterday = calendar.date(byAdding: .day, value: -1, to: now), calendar.isDate(date, inSameDayAs: yesterday) {
            return L("昨天 ", "Yesterday ") + clock
        }
        let month = calendar.component(.month, from: date), day = calendar.component(.day, from: date)
        return L("\(month)月\(day)日 ", "\(month)/\(day) ") + clock
    }

    /// Minutes since midnight as a clock time: 1320 → "22:00".
    public static func clock(_ minutes: Int) -> String {
        String(format: "%02d:%02d", (minutes / 60) % 24, minutes % 60)
    }

    /// Call quiet hours as the workspace keeps them, in its time zone:
    /// "22:00–08:00（Asia/Shanghai）", or nil when there are none (equal bounds).
    public static func quietHours(_ policy: IncomingCallPolicy) -> String? {
        guard policy.quietFrom != policy.quietTo else { return nil }
        let span = clock(policy.quietFrom) + "–" + clock(policy.quietTo)
        return policy.zone.isEmpty ? span : span + L("（\(policy.zone)）", " (\(policy.zone))")
    }

    /// The quiet hours a phone turns on when there were none: the Hub's default.
    public static let defaultQuiet = (from: 22 * 60, to: 8 * 60)
}
