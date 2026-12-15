import Foundation
import Observation
import UIKit

/// APNs issues an opaque token at launch. It is never logged or shown.
@MainActor
@Observable
public final class PushRegistration {
    public static let shared = PushRegistration()
    public private(set) var token: String?
    public private(set) var failed = false
    public var changed: (() -> Void)?
    private var lastAttempt: Date?

    public static var environment: String {
        Bundle.main.object(forInfoDictionaryKey: "MycoAPNSEnvironment") as? String == "production" ? "production" : "sandbox"
    }

    public func register() {
        if let lastAttempt, Date().timeIntervalSince(lastAttempt) < 30 { return }
        lastAttempt = Date()
        UIApplication.shared.registerForRemoteNotifications()
    }

    public func received(_ data: Data) {
        token = data.map { String(format: "%02x", $0) }.joined()
        failed = false
        changed?()
    }

    public func registrationFailed() {
        failed = true
        changed?()
    }
}
