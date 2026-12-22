import Foundation
import Testing
@testable import ClaudioCore

struct AppUpdateCheckTests {
    private static let sampleManifest = """
    <?xml version="1.0" encoding="UTF-8"?>
    <!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
    <plist version="1.0">
    <dict>
        <key>items</key>
        <array>
            <dict>
                <key>assets</key>
                <array>
                    <dict>
                        <key>kind</key>
                        <string>software-package</string>
                        <key>url</key>
                        <string>https://files.example.com/files/Claudio-0.10.0.ipa</string>
                    </dict>
                </array>
                <key>metadata</key>
                <dict>
                    <key>bundle-identifier</key>
                    <string>com.example.claudio</string>
                    <key>bundle-version</key>
                    <string>0.10.0</string>
                    <key>kind</key>
                    <string>software</string>
                    <key>title</key>
                    <string>Claudio</string>
                </dict>
            </dict>
        </array>
    </dict>
    </plist>
    """

    @Test
    func parsesBundleVersionFromManifestPlist() {
        let data = Data(Self.sampleManifest.utf8)
        #expect(AppUpdateCheck.manifestVersion(from: data) == "0.10.0")
    }

    @Test
    func returnsNilForMalformedOrIncompleteManifest() {
        #expect(AppUpdateCheck.manifestVersion(from: Data("not a plist".utf8)) == nil)
        #expect(AppUpdateCheck.manifestVersion(from: Data()) == nil)

        let missingVersion = """
        <?xml version="1.0" encoding="UTF-8"?>
        <plist version="1.0">
        <dict>
            <key>items</key>
            <array>
                <dict>
                    <key>metadata</key>
                    <dict>
                        <key>title</key>
                        <string>Claudio</string>
                    </dict>
                </dict>
            </array>
        </dict>
        </plist>
        """
        #expect(AppUpdateCheck.manifestVersion(from: Data(missingVersion.utf8)) == nil)
    }

    @Test
    func comparesDottedVersionsNumerically() {
        #expect(AppUpdateCheck.compareVersions("0.9.0", "0.10.0") == .orderedAscending)
        #expect(AppUpdateCheck.compareVersions("0.10.0", "0.9.0") == .orderedDescending)
        #expect(AppUpdateCheck.compareVersions("0.10.0", "0.10.0") == .orderedSame)
        #expect(AppUpdateCheck.compareVersions("1.0", "1.0.0") == .orderedSame)
        #expect(AppUpdateCheck.compareVersions("1.0.1", "1.0") == .orderedDescending)
        #expect(AppUpdateCheck.compareVersions("2.0.0", "1.99.99") == .orderedDescending)
        #expect(AppUpdateCheck.compareVersions("", "1.0.0") == nil)
        #expect(AppUpdateCheck.compareVersions("1.0.0-beta", "1.0.0") == nil)
    }

    @Test
    func bannerDecisionShowsOnlyForNewerUndismissedVersions() {
        #expect(AppUpdateCheck.shouldShowBanner(running: "0.9.0", published: "0.10.0", dismissed: nil))
        #expect(!AppUpdateCheck.shouldShowBanner(running: "0.10.0", published: "0.10.0", dismissed: nil))
        #expect(!AppUpdateCheck.shouldShowBanner(running: "0.11.0", published: "0.10.0", dismissed: nil))
    }

    @Test
    func bannerDecisionRespectsDismissedVersionUntilANewerOneAppears() {
        #expect(!AppUpdateCheck.shouldShowBanner(running: "0.9.0", published: "0.10.0", dismissed: "0.10.0"))
        #expect(AppUpdateCheck.shouldShowBanner(running: "0.9.0", published: "0.10.1", dismissed: "0.10.0"))
        #expect(!AppUpdateCheck.shouldShowBanner(running: "0.9.0", published: "0.10.0", dismissed: "0.10.1"))
    }

    @Test
    func readsRunningVersionFromInfoDictionary() {
        #expect(AppUpdateCheck.runningVersion(infoDictionary: ["CFBundleShortVersionString": "0.9.0"]) == "0.9.0")
        #expect(AppUpdateCheck.runningVersion(infoDictionary: ["CFBundleShortVersionString": ""]) == nil)
        #expect(AppUpdateCheck.runningVersion(infoDictionary: nil) == nil)
    }
}
