import Foundation
import Testing
import ClaudioCore

@Test func devLogStaysOffWithoutAURL() {
    #expect(DevLogEndpoint.resolve(infoValue: nil, setting: nil) == nil)
    #expect(DevLogEndpoint.resolve(infoValue: "", setting: "  ") == nil)
    // An unexpanded build setting must not count as a URL.
    #expect(DevLogEndpoint.resolve(infoValue: "$(CLAUDIO_DEVLOG_URL)", setting: nil) == nil)
    #expect(DevLogEndpoint.parse("ftp://runner.local/api/devlog") == nil)
    #expect(DevLogEndpoint.parse("http://") == nil)
    #expect(DevLogEndpoint.resolve(infoValue: 42, setting: nil) == nil)
}

@Test func devLogTakesAFullURLAsIs() {
    #expect(DevLogEndpoint.parse("http://runner.local:19480/api/devlog")?.absoluteString
        == "http://runner.local:19480/api/devlog")
    #expect(DevLogEndpoint.parse(" https://runner.local/custom ")?.absoluteString == "https://runner.local/custom")
}

@Test func devLogFillsInSchemeAndPath() {
    #expect(DevLogEndpoint.parse("10.0.0.7:19480")?.absoluteString == "http://10.0.0.7:19480/api/devlog")
    #expect(DevLogEndpoint.parse("http://runner.local:19480/")?.absoluteString == "http://runner.local:19480/api/devlog")
}

@Test func devLogBuildURLWinsOverTheSetting() {
    let url = DevLogEndpoint.resolve(infoValue: "http://build.local:19480/api/devlog", setting: "other.local:19480")
    #expect(url?.host == "build.local")
    let fallback = DevLogEndpoint.resolve(infoValue: "$(CLAUDIO_DEVLOG_URL)", setting: "other.local:19480")
    #expect(fallback?.host == "other.local")
}
