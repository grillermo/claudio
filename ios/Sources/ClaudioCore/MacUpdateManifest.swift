import Foundation

/// The JSON manifest ./deploy-mac publishes next to Claudio-mac.zip
/// (`{"version","build","url","sha256","notes"}`). The Mac's update banner reads it instead of
/// the iOS OTA manifest.plist.
public struct MacUpdateManifest: Codable, Hashable, Sendable {
    public var version: String
    public var build: String?
    public var url: URL
    /// Lowercase hex SHA-256 of the zip at `url`.
    public var sha256: String
    public var notes: [String]?

    public init(version: String, build: String? = nil, url: URL, sha256: String, notes: [String]? = nil) {
        self.version = version
        self.build = build
        self.url = url
        self.sha256 = sha256
        self.notes = notes
    }

    /// nil when the data is not a manifest, or has no version, URL or hash.
    public static func decode(_ data: Data) -> MacUpdateManifest? {
        guard let m = try? JSONDecoder().decode(MacUpdateManifest.self, from: data),
              !m.version.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty,
              !m.normalizedHash.isEmpty else {
            return nil
        }
        return m
    }

    /// Same rule as the iOS banner (AppUpdateCheck.shouldShowBanner).
    public func shouldOffer(running: String, dismissed: String?) -> Bool {
        AppUpdateCheck.shouldShowBanner(running: running, published: version, dismissed: dismissed)
    }

    /// Whether a download's hex digest is the one this release published. The hashing itself
    /// is CryptoKit in the app (MacUpdateInstaller): ClaudioCore's tests run on Linux.
    public func matches(digest: String) -> Bool {
        !normalizedHash.isEmpty && digest.lowercased() == normalizedHash
    }

    private var normalizedHash: String {
        sha256.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
    }
}
