import Foundation

/// The claudio-server the app talks to, and the one-time change of a saved address when the
/// server moved from the Mac Mini to the PC (docs/server-move.md).
public enum ServerAddress {
    /// The UserDefaults key behind the Server URL field in Settings.
    public static let settingKey = "serverURL"
    /// Set once the saved address has been checked, so an old address typed in later stays.
    public static let movedKey = "serverURLMovedToPC"

    /// The PC: a static address at home, carried over Tailscale away from home.
    public static let defaultURLString = "http://192.168.1.3:4610"

    /// The Mac Mini's LAN and Tailscale doors, which older builds used or were set to.
    static let retired = ["http://192.168.1.1:4610", "http://100.113.180.3:4610"]

    /// What to save instead of `stored`, or nil to leave it: only a retired address is
    /// replaced, whatever its case, surrounding spaces or trailing slashes.
    public static func replacement(for stored: String?) -> String? {
        guard var url = stored?.trimmingCharacters(in: .whitespacesAndNewlines).lowercased() else { return nil }
        while url.hasSuffix("/") { url.removeLast() }
        return retired.contains(url) ? defaultURLString : nil
    }

    /// Replaces a saved retired address, the first time it runs on this device.
    public static func migrate(_ defaults: UserDefaults) {
        guard !defaults.bool(forKey: movedKey) else { return }
        if let new = replacement(for: defaults.string(forKey: settingKey)) {
            defaults.set(new, forKey: settingKey)
        }
        defaults.set(true, forKey: movedKey)
    }
}
