import Foundation

/// What the app shares with its widgets, which run in a process of their
/// own: a keychain group both are in (Myco.entitlements,
/// MycoWidgets.entitlements), for the workspace they show, its token and
/// what they read last. Nothing is shared through files or `UserDefaults`.
public enum SharedPlace {
    /// The keychain items the widgets may read are under this service.
    public static let keychainService = "dev.myco.ios.shared"

    /// The shared keychain group, with the team's prefix, as Info.plist
    /// says it (`MycoKeychainGroup`); nil in tests and previews, where there
    /// is none.
    public static var keychainGroup: String? {
        guard let group = Bundle.main.object(forInfoDictionaryKey: "MycoKeychainGroup") as? String,
              !group.isEmpty, !group.hasPrefix("$(") else { return nil }
        return group
    }

    /// The shared items; nil without the group.
    public static func secrets() -> KeychainStore? {
        guard let group = keychainGroup else { return nil }
        return KeychainStore(service: keychainService, accessGroup: group)
    }
}
