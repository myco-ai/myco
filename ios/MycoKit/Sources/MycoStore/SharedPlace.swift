import Foundation

/// What the app shares with its widgets, which run in a process of their
/// own: an App Group folder for settings and what was shown last (no
/// secrets), and a keychain group for the tokens they sign in with.
public enum SharedPlace {
    /// The App Group both are in (Myco.entitlements, MycoWidgets.entitlements).
    public static let appGroup = "group.dev.myco.ios"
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

    /// The App Group's folder; nil when this build is not in the group.
    public static var folder: URL? {
        FileManager.default.containerURL(forSecurityApplicationGroupIdentifier: appGroup)
    }

    /// The tokens, where the widgets can read them; nil without the group.
    public static func secrets() -> KeychainStore? {
        guard let group = keychainGroup else { return nil }
        return KeychainStore(service: keychainService, accessGroup: group)
    }
}
