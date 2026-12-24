import Foundation

/// Decides when the app should quit after it opened the install link of an update.
///
/// Opening the `itms-services` link makes iOS show its own "Install Claudio?" alert, during
/// which the scene is `.inactive`. iOS does not replace an app that stays in the foreground,
/// and it does not tell the app whether the user tapped Install or Cancel: either way the scene
/// may just become `.active` again. So once the alert closes, a short countdown runs, and the
/// app quits at its end unless the user taps Keep open. Leaving to the background after the
/// link opened quits right away.
///
/// The alert still being up (`.inactive`) never quits: the decision is the user's. Nor does
/// anything while the user is busy (`tick(busy:)`, `exitBlocked`): the countdown starts over
/// once they are done.
public struct UpdateInstallFlow: Equatable, Sendable {
    /// Seconds (ticks) between the alert closing and the app quitting.
    public static let countdownSeconds = 3

    public enum Event: Equatable, Sendable {
        /// The install link is being opened, by the banner's button or by the app.
        case tapped
        /// The open call for the install link finished.
        case openCompleted(success: Bool)
        /// The link opened long ago and no alert ever showed up.
        case alertTimedOut
        /// The scene went `.inactive` (the system alert is showing).
        case sceneInactive
        /// The scene went to `.background`.
        case sceneBackground
        /// The scene became `.active` again (the alert closed, or the user came back).
        case sceneActive
        /// A second of the countdown passed; `busy` when quitting now would lose something.
        case tick(busy: Bool)
        /// The user tapped Keep open.
        case keepOpen
        /// The app was about to quit but the user is in the middle of something.
        case exitBlocked
    }

    /// What the scene did between the tap and the open call's report.
    public enum SceneSinceTap: Equatable, Sendable {
        case unchanged, alertShowing, alertClosed, background
    }

    public enum State: Equatable, Sendable {
        /// Nothing in progress.
        case idle
        /// The link is being opened; the open call has not reported back yet.
        case tapped(SceneSinceTap)
        /// The link opened; the system alert is not up yet (iOS fetches the manifest first).
        case openSucceeded
        /// The link opened and the scene is inactive: the alert is up.
        case alertShowing
        /// The alert closed: quitting in `remaining` seconds. `held` while the user is busy.
        case countingDown(remaining: Int, held: Bool)
        /// The app should quit now.
        case confirmed
    }

    public private(set) var state: State = .idle

    public init() {}

    /// Replays `events` from a fresh flow and reports whether the app should quit.
    public static func shouldTerminate(after events: [Event]) -> Bool {
        var flow = UpdateInstallFlow()
        for event in events { flow.handle(event) }
        return flow.shouldTerminate
    }

    public var shouldTerminate: Bool { state == .confirmed }

    public mutating func handle(_ event: Event) {
        switch (state, event) {
        case (_, .tapped):
            state = .tapped(.unchanged)
        case (_, .keepOpen):
            state = .idle

        case (.tapped, .openCompleted(success: false)):
            state = .idle
        case (.tapped(let scene), .openCompleted(success: true)):
            switch scene {
            case .unchanged: state = .openSucceeded
            case .alertShowing: state = .alertShowing
            case .alertClosed: state = Self.fullCountdown
            case .background: state = .confirmed
            }
        case (.tapped, .sceneInactive):
            state = .tapped(.alertShowing)
        case (.tapped, .sceneBackground):
            state = .tapped(.background)
        case (.tapped(.alertShowing), .sceneActive), (.tapped(.background), .sceneActive):
            state = .tapped(.alertClosed)

        case (.openSucceeded, .alertTimedOut):
            state = .idle

        // Inactive during the countdown: an alert (or Control Center) is over the app again.
        case (.openSucceeded, .sceneInactive), (.countingDown, .sceneInactive):
            state = .alertShowing
        case (.openSucceeded, .sceneBackground), (.alertShowing, .sceneBackground),
             (.countingDown, .sceneBackground):
            state = .confirmed
        // `confirmed` too: the user came back before the app was gone.
        case (.alertShowing, .sceneActive), (.confirmed, .sceneActive):
            state = Self.fullCountdown

        case (.countingDown, .tick(busy: true)), (.confirmed, .exitBlocked):
            state = .countingDown(remaining: Self.countdownSeconds, held: true)
        case (.countingDown(_, held: true), .tick(busy: false)):
            state = Self.fullCountdown
        case (.countingDown(let remaining, held: false), .tick(busy: false)):
            state = remaining > 1 ? .countingDown(remaining: remaining - 1, held: false) : .confirmed

        default:
            break
        }
    }

    private static let fullCountdown = State.countingDown(remaining: countdownSeconds, held: false)
}
