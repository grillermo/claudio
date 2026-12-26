import Foundation
import Testing
@testable import ClaudioCore

struct ChangelogTests {
    private static let sample = """
    [
      {"platform":"ios","version":"0.2.0","build":"3","date":"2026-01-03","notes":"Two"},
      {"platform":"ios","version":"0.10.0","build":"2","date":"2026-01-02","notes":"Ten"},
      {"platform":"macos","version":"0.5.0","build":"1","date":"2026-01-01","notes":"Mac"}
    ]
    """

    @Test
    func decodesEveryField() {
        let entries = Changelog.decode(Self.sample)
        #expect(entries?.count == 3)
        #expect(entries?.first == ChangelogEntry(platform: "ios", version: "0.2.0", build: "3", date: "2026-01-03", notes: "Two"))
    }

    @Test
    func filtersByPlatform() {
        let entries = Changelog.decode(Self.sample) ?? []
        #expect(Changelog.filtered(entries, platform: "macos").map(\.version) == ["0.5.0"])
    }

    @Test
    func sortsNewestVersionFirst_notFileOrder() {
        let entries = Changelog.decode(Self.sample) ?? []
        // 0.10.0 is newer than 0.2.0 numerically, even though it sorts earlier as text and
        // appears second in the sample JSON.
        #expect(Changelog.filtered(entries, platform: "ios").map(\.version) == ["0.10.0", "0.2.0"])
    }

    @Test
    func decodeReturnsNilOnGarbage() {
        #expect(Changelog.decode("not json") == nil)
    }

    @Test
    func embeddedJSONIsWellFormedAndNonEmpty() {
        // Guards the file ./deploy and ./deploy-mac edit in place: a release that corrupts it
        // should fail here, not ship a blank Change Log.
        #expect(!Changelog.all.isEmpty)
        #expect(Changelog.all.allSatisfy { !$0.version.isEmpty && !$0.platform.isEmpty })
    }
}
