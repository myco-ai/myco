import Foundation

/// Delivery choices for this personal console credential's device.
public struct PushNotificationPreferences: Codable, Sendable, Hashable {
    public var enabled: Bool
    public var progressToo: Bool
    public var quietHours: Bool
    public var quietFrom: Int
    public var quietTo: Int
    public var zone: String
    public var mutedTargets: [String]
    /// What an alert shows of a message: "full" (its start), "none" (only
    /// that there is news). Hubs before v0.25.22 ignore it.
    public var preview: String?

    public init(enabled: Bool, progressToo: Bool, quietHours: Bool, quietFrom: Int, quietTo: Int, zone: String, mutedTargets: [String], preview: String? = nil) {
        self.preview = preview
        self.enabled = enabled
        self.progressToo = progressToo
        self.quietHours = quietHours
        self.quietFrom = quietFrom
        self.quietTo = quietTo
        self.zone = zone
        self.mutedTargets = mutedTargets
    }
}

/// No recipient, owner, installation ID or APNs signing credential is accepted.
public struct PushDeviceRequest: Codable, Sendable, Hashable {
    public var workspaceId: String
    public var environment: String
    public var alertToken: String
    public var voipToken: String
    public var locale: String?
    public var callMode: String
    public var notificationPrefs: PushNotificationPreferences

    public init(workspaceId: String, environment: String, alertToken: String, voipToken: String = "", locale: String = "en", callMode: String, notificationPrefs: PushNotificationPreferences) {
        self.workspaceId = workspaceId
        self.environment = environment
        self.alertToken = alertToken
        self.voipToken = voipToken
        self.locale = locale
        self.callMode = callMode
        self.notificationPrefs = notificationPrefs
    }
}

/// Only capability/configuration flags are returned, never a device token.
public struct PushDeviceResult: Codable, Sendable, Hashable {
    public var voip: Bool?
    public var supported: Bool
    public var configured: Bool
    /// How a call reaches this phone now: "voip", "call_alert" or nil (none,
    /// or a Hub too old to say).
    public var callDelivery: String?
    /// Apple refused the phone's VoIP token: register again before calls
    /// count as ready.
    public var callReregister: Bool?
}
