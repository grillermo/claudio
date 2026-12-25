import Foundation

/// Home Screen quick actions, registered at launch from `available(infoDictionary:)`.
/// Each raw value is the item's `UIApplicationShortcutItem.type`.
public enum AppQuickAction: String, Equatable, Sendable {
    case installLatest = "claudio.install-latest"

    /// Info.plist key that ./deploy fills with its pinned OTA manifest URL.
    public static let otaManifestURLInfoKey = "ClaudioOTAManifestURL"

    public init?(shortcutType: String) {
        self.init(rawValue: shortcutType)
    }

    /// Builds made outside ./deploy carry no manifest URL, so they offer no
    /// Install Latest action: there is no release for them to install.
    public static func available(infoDictionary: [String: Any]?) -> [AppQuickAction] {
        otaManifestURL(infoDictionary: infoDictionary) == nil ? [] : [.installLatest]
    }

    public func url(infoDictionary: [String: Any]?) -> URL? {
        switch self {
        case .installLatest:
            // Same link as the install page's button: iOS asks to install straight
            // away. ./deploy republishes the manifest under this pinned name on
            // every release, so it always installs the newest build.
            Self.otaManifestURL(infoDictionary: infoDictionary).flatMap {
                URL(string: "itms-services://?action=download-manifest&url=\($0.absoluteString)")
            }
        }
    }

    /// Whether opening `link` (a notification's, say) installs this app over itself, so it has
    /// to quit for iOS to replace it. The manifest URL may arrive percent-encoded.
    public static func installsThisApp(_ link: URL, infoDictionary: [String: Any]?) -> Bool {
        guard link.scheme?.lowercased() == "itms-services",
              let manifest = otaManifestURL(infoDictionary: infoDictionary),
              let query = URLComponents(url: link, resolvingAgainstBaseURL: false)?.queryItems else {
            return false
        }
        return query.first { $0.name == "url" }?.value == manifest.absoluteString
    }

    public static func otaManifestURL(infoDictionary: [String: Any]?) -> URL? {
        guard let value = infoDictionary?[otaManifestURLInfoKey] as? String,
              !value.isEmpty,
              !value.hasPrefix("$(") else {
            return nil
        }
        return URL(string: value)
    }
}
