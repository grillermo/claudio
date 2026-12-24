import Foundation
import Testing
import ClaudioCore

@Test func decodesTheManifest() throws {
    let json = #"{"version":"0.2.0","build":"7","url":"https://files.chiq.me/files/Claudio-mac.zip","sha256":"ab","notes":["x"]}"#
    let m = try #require(MacUpdateManifest.decode(Data(json.utf8)))
    #expect(m.version == "0.2.0")
    #expect(m.build == "7")
    #expect(m.url.absoluteString == "https://files.chiq.me/files/Claudio-mac.zip")
    #expect(m.sha256 == "ab")
    #expect(m.notes == ["x"])
}

@Test func buildAndNotesAreOptional() throws {
    let json = #"{"version":"0.2.0","url":"https://x/y.zip","sha256":"ab"}"#
    let m = try #require(MacUpdateManifest.decode(Data(json.utf8)))
    #expect(m.build == nil)
    #expect(m.notes == nil)
}

@Test func rejectsAManifestWithoutAURLOrHash() {
    #expect(MacUpdateManifest.decode(Data(#"{"version":"0.2.0"}"#.utf8)) == nil)
    #expect(MacUpdateManifest.decode(Data(#"{"version":"0.2.0","url":"https://x/y.zip","sha256":""}"#.utf8)) == nil)
    #expect(MacUpdateManifest.decode(Data("not json".utf8)) == nil)
}

@Test func aNewerVersionShowsTheBannerUnlessDismissed() throws {
    let m = MacUpdateManifest(version: "0.2.0", url: URL(string: "https://x/y.zip")!, sha256: "ab")
    #expect(m.shouldOffer(running: "0.1.9", dismissed: nil))
    #expect(!m.shouldOffer(running: "0.2.0", dismissed: nil))
    #expect(!m.shouldOffer(running: "0.1.9", dismissed: "0.2.0"))
}

@Test func theDownloadMatchesTheHashInAnyCase() {
    let m = MacUpdateManifest(version: "0.2.0", url: URL(string: "https://x/y.zip")!, sha256: " ABcd\n")
    #expect(m.matches(digest: "abcd"))
    #expect(!m.matches(digest: "abce"))
}
