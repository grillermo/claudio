import Foundation
import Testing
@testable import ClaudioCore

struct UpdateAutoPromptTests {
    private func decide(
        running: String = "0.48.0", published: String = "0.49.0",
        dismissed: String? = nil, prompted: String? = nil,
        sceneActive: Bool = true, installing: Bool = false, blockers: UpdateBlockers = [],
        installTapped: Bool = false
    ) -> UpdateAutoPrompt.Decision {
        UpdateAutoPrompt.decide(
            running: running, published: published, dismissed: dismissed, prompted: prompted,
            sceneActive: sceneActive, installing: installing, blockers: blockers,
            installTapped: installTapped)
    }

    @Test func newerVersionPromptsWhenIdle() {
        #expect(decide() == .prompt)
    }

    @Test func sameOlderOrMalformedVersionIsSkipped() {
        #expect(decide(published: "0.48.0") == .skip)
        #expect(decide(published: "0.47.0") == .skip)
        #expect(decide(published: "latest") == .skip)
    }

    @Test(arguments: [UpdateBlockers.dictating, .typing, .modal, .unsentInput, .sending, [.typing, .modal]])
    func anyBlockerWaits(_ blockers: UpdateBlockers) {
        #expect(decide(blockers: blockers) == .wait)
    }

    @Test func inactiveSceneOrRunningInstallWaits() {
        #expect(decide(sceneActive: false) == .wait)
        #expect(decide(installing: true) == .wait)
    }

    @Test func promptsOncePerVersion() {
        #expect(decide(prompted: "0.49.0") == .skip)
        #expect(decide(prompted: "0.49.0", blockers: .typing) == .skip)
        #expect(decide(published: "0.50.0", prompted: "0.49.0") == .prompt)
    }

    @Test func noPromptAfterATappedInstallEvenWhenAVersionArrivesLater() {
        #expect(decide(installTapped: true) == .skip)
        #expect(decide(published: "0.50.0", prompted: "0.49.0", installTapped: true) == .skip)
        // Not .wait: the prompt must not come once Keep open ends the install.
        #expect(decide(installing: true, installTapped: true) == .skip)
    }

    @Test func dismissedVersionIsNotPrompted() {
        #expect(decide(dismissed: "0.49.0") == .skip)
        #expect(decide(published: "0.50.0", dismissed: "0.49.0") == .prompt)
    }

    @Test func versionEventDecodes() throws {
        let json = Data(#"{"type":"app.version","ios_version":"0.47.0"}"#.utf8)
        let event = try JSON.decoder.decode(ServerEvent.self, from: json)
        #expect(event.type == "app.version")
        #expect(event.iosVersion == "0.47.0")
        let other = try JSON.decoder.decode(ServerEvent.self, from: Data(#"{"type":"x"}"#.utf8))
        #expect(other.iosVersion == nil)
    }
}
