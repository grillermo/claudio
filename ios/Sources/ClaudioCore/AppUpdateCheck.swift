import Foundation

/// Pure logic for OTA update checks against the pinned `manifest.plist` published by `./deploy`.
public enum AppUpdateCheck {
    /// Reads the running app's marketing version (`CFBundleShortVersionString`) from Info.plist.
    public static func runningVersion(infoDictionary: [String: Any]?) -> String? {
        guard let raw = infoDictionary?["CFBundleShortVersionString"] as? String else {
            return nil
        }
        let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        return trimmed.isEmpty ? nil : trimmed
    }

    /// Extracts `items[0].metadata["bundle-version"]` from an Apple OTA `manifest.plist`.
    public static func manifestVersion(from data: Data) -> String? {
        guard let plist = try? PropertyListSerialization.propertyList(from: data, format: nil) as? [String: Any],
              let items = plist["items"] as? [[String: Any]],
              let metadata = items.first?["metadata"] as? [String: Any],
              let raw = metadata["bundle-version"] as? String else {
            return nil
        }
        let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        return trimmed.isEmpty ? nil : trimmed
    }

    /// Compares two dotted numeric version strings (e.g. `"0.9.0"` < `"0.10.0"`, `"1.0"` == `"1.0.0"`).
    /// Returns `nil` if either string is empty or contains non-numeric components.
    public static func compareVersions(_ lhs: String, _ rhs: String) -> ComparisonResult? {
        guard let left = parseComponents(lhs), let right = parseComponents(rhs) else {
            return nil
        }
        let count = max(left.count, right.count)
        for index in 0..<count {
            let l = index < left.count ? left[index] : 0
            let r = index < right.count ? right[index] : 0
            if l < r { return .orderedAscending }
            if l > r { return .orderedDescending }
        }
        return .orderedSame
    }

    /// Returns `true` when `published` is strictly newer than `running`.
    public static func isNewer(published: String, than running: String) -> Bool {
        compareVersions(published, running) == .orderedDescending
    }

    /// Decides whether to show the update banner for a running/published/dismissed triple.
    /// A dismissed version hides the banner until a still newer version is published.
    public static func shouldShowBanner(running: String, published: String, dismissed: String?) -> Bool {
        guard isNewer(published: published, than: running) else {
            return false
        }
        if let dismissed, !dismissed.isEmpty {
            if dismissed == published {
                return false
            }
            if let comparison = compareVersions(published, dismissed), comparison != .orderedDescending {
                return false
            }
        }
        return true
    }

    private static func parseComponents(_ version: String) -> [Int]? {
        let trimmed = version.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else { return nil }
        let parts = trimmed.split(separator: ".", omittingEmptySubsequences: false)
        var numbers: [Int] = []
        numbers.reserveCapacity(parts.count)
        for part in parts {
            guard !part.isEmpty, part.allSatisfy(\.isASCII), part.allSatisfy(\.isNumber),
                  let value = Int(part) else {
                return nil
            }
            numbers.append(value)
        }
        return numbers
    }
}
