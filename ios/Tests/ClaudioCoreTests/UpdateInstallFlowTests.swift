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

    private func flow(_ events: [UpdateInstallFlow.Event]) -> UpdateInstallFlow {
        var flow = UpdateInstallFlow()
        for event in events { flow.handle(event) }
        return flow
    }

    private let alertClosed: [UpdateInstallFlow.Event] = [
        .tapped, .openCompleted(success: true), .sceneInactive, .sceneActive,
    ]

    @Test
    func closedAlertCountsDownThenTerminates() {
        var flow = flow(alertClosed)
        #expect(flow.state == .countingDown(remaining: 3, held: false))
        flow.handle(.tick(busy: false))
        #expect(flow.state == .countingDown(remaining: 2, held: false))
        flow.handle(.tick(busy: false))
        #expect(!flow.shouldTerminate)
        flow.handle(.tick(busy: false))
        #expect(flow.shouldTerminate)
    }

    @Test
    func alertClosedBeforeOpenReportsCountsDown() {
        #expect(flow([.tapped, .sceneInactive, .sceneActive, .openCompleted(success: true)]).state
            == .countingDown(remaining: 3, held: false))
    }

    @Test
    func keepOpenStopsTheCountdownForGood() {
        var flow = flow(alertClosed + [.tick(busy: false), .keepOpen])
        #expect(flow.state == .idle)
        // Leaving the app later, without a new install, must not quit it.
        for event: UpdateInstallFlow.Event in [.tick(busy: false), .sceneInactive, .sceneBackground] {
            flow.handle(event)
        }
        #expect(!flow.shouldTerminate)
        #expect(self.flow(alertClosed + [.sceneBackground, .keepOpen]).state == .idle)
    }

    @Test
    func busyUserHoldsTheCountdownAndRestartsIt() {
        var flow = flow(alertClosed + [.tick(busy: false), .tick(busy: false), .tick(busy: true)])
        #expect(flow.state == .countingDown(remaining: 3, held: true))
        flow.handle(.tick(busy: true))
        #expect(flow.state == .countingDown(remaining: 3, held: true))
        flow.handle(.tick(busy: false))
        #expect(flow.state == .countingDown(remaining: 3, held: false))
    }

    @Test
    func blockedExitGoesBackToAHeldCountdown() {
        #expect(flow([.tapped, .openCompleted(success: true), .sceneBackground, .exitBlocked]).state
            == .countingDown(remaining: 3, held: true))
        #expect(flow([.exitBlocked]).state == .idle)
    }

    @Test
    func leavingDuringTheCountdownTerminates() {
        #expect(UpdateInstallFlow.shouldTerminate(after: alertClosed + [.sceneBackground]))
        #expect(flow(alertClosed + [.sceneInactive]).state == .alertShowing)
    }

    @Test
    func returningBeforeTheExitCountsDownAgain() {
        #expect(flow([.tapped, .openCompleted(success: true), .sceneBackground, .sceneActive]).state
            == .countingDown(remaining: 3, held: false))
    }

    @Test
    func alertThatNeverShowsEndsTheFlow() {
        var flow = flow([.tapped, .openCompleted(success: true), .sceneActive])
        #expect(flow.state == .openSucceeded)
        flow.handle(.alertTimedOut)
        #expect(flow.state == .idle)
        #expect(self.flow(alertClosed + [.alertTimedOut]).state == .countingDown(remaining: 3, held: false))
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
    func retryAfterKeepOpenTerminatesOnConfirm() {
        #expect(UpdateInstallFlow.shouldTerminate(after: [
            .tapped, .openCompleted(success: true), .sceneInactive, .sceneActive, .keepOpen,
            .tapped, .openCompleted(success: true), .sceneInactive, .sceneBackground,
        ]))
    }

    @Test
    func statesFollowTheSequence() {
        var flow = UpdateInstallFlow()
        #expect(flow.state == .idle)
        flow.handle(.tapped)
        #expect(flow.state == .tapped(.unchanged))
        flow.handle(.openCompleted(success: true))
        #expect(flow.state == .openSucceeded)
        flow.handle(.sceneInactive)
        #expect(flow.state == .alertShowing)
        flow.handle(.sceneBackground)
        #expect(flow.state == .confirmed)
    }
}
