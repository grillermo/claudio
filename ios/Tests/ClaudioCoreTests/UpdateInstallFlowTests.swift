import Testing
@testable import ClaudioCore

struct UpdateInstallFlowTests {
    @Test
    func confirmedInstallTerminates() {
        #expect(UpdateInstallFlow.shouldTerminate(after: [
            .tapped, .openCompleted(success: true), .sceneInactive, .sceneBackground,
        ]))
    }

    @Test
    func alertShownBeforeOpenReportsStillTerminatesOnConfirm() {
        #expect(UpdateInstallFlow.shouldTerminate(after: [
            .tapped, .sceneInactive, .openCompleted(success: true), .sceneBackground,
        ]))
    }

    @Test
    func backgroundBeforeOpenReportsTerminatesOnceOpenSucceeds() {
        #expect(!UpdateInstallFlow.shouldTerminate(after: [.tapped, .sceneInactive, .sceneBackground]))
        #expect(UpdateInstallFlow.shouldTerminate(after: [
            .tapped, .sceneInactive, .sceneBackground, .openCompleted(success: true),
        ]))
    }

    @Test
    func alertStillShowingDoesNotTerminate() {
        #expect(!UpdateInstallFlow.shouldTerminate(after: [.tapped, .openCompleted(success: true)]))
        #expect(!UpdateInstallFlow.shouldTerminate(after: [
            .tapped, .openCompleted(success: true), .sceneInactive,
        ]))
    }

    @Test
    func cancelledAlertKeepsAppRunning() {
        var flow = UpdateInstallFlow()
        for event: UpdateInstallFlow.Event in [.tapped, .openCompleted(success: true), .sceneInactive, .sceneActive] {
            flow.handle(event)
        }
        #expect(flow.state == .idle)
        #expect(!flow.shouldTerminate)
        // Leaving the app later, without a new tap, must not quit it.
        flow.handle(.sceneInactive)
        flow.handle(.sceneBackground)
        #expect(!flow.shouldTerminate)
    }

    @Test
    func failedOpenNeverTerminates() {
        #expect(!UpdateInstallFlow.shouldTerminate(after: [
            .tapped, .openCompleted(success: false), .sceneInactive, .sceneBackground,
        ]))
        #expect(!UpdateInstallFlow.shouldTerminate(after: [
            .tapped, .sceneBackground, .openCompleted(success: false),
        ]))
    }

    @Test
    func backgroundWithoutTapDoesNotTerminate() {
        #expect(!UpdateInstallFlow.shouldTerminate(after: [.sceneInactive, .sceneBackground]))
        #expect(!UpdateInstallFlow.shouldTerminate(after: [.openCompleted(success: true), .sceneBackground]))
    }

    @Test
    func retryAfterCancelTerminatesOnConfirm() {
        #expect(UpdateInstallFlow.shouldTerminate(after: [
            .tapped, .openCompleted(success: true), .sceneInactive, .sceneActive,
            .tapped, .openCompleted(success: true), .sceneInactive, .sceneBackground,
        ]))
    }

    @Test
    func statesFollowTheSequence() {
        var flow = UpdateInstallFlow()
        #expect(flow.state == .idle)
        flow.handle(.tapped)
        #expect(flow.state == .tapped(leftForeground: false))
        flow.handle(.openCompleted(success: true))
        #expect(flow.state == .openSucceeded)
        flow.handle(.sceneInactive)
        #expect(flow.state == .openSucceeded)
        flow.handle(.sceneBackground)
        #expect(flow.state == .confirmed)
    }
}
