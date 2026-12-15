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

    public init(enabled: Bool, progressToo: Bool, quietHours: Bool, quietFrom: Int, quietTo: Int, zone: String, mutedTargets: [String]) {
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
    /// Empty in this release: no PushKit registration or VoIP delivery.
    public var voipToken = ""
    public var callMode: String
    public var notificationPrefs: PushNotificationPreferences

    public init(workspaceId: String, environment: String, alertToken: String, callMode: String, notificationPrefs: PushNotificationPreferences) {
        self.workspaceId = workspaceId
        self.environment = environment
        self.alertToken = alertToken
        self.callMode = callMode
        self.notificationPrefs = notificationPrefs
    }
}

/// Only capability/configuration flags are returned, never a device token.
public struct PushDeviceResult: Codable, Sendable, Hashable {
    public var supported: Bool
    public var configured: Bool
}
