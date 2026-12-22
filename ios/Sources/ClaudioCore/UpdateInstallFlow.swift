import Foundation

/// Decides when the app should quit after the user taps Install on the update banner.
///
/// Tapping Install opens the `itms-services` link, and iOS shows its own "Install Claudio?"
/// alert. While that alert is up the scene is `.inactive`. If the user cancels, the scene
/// returns to `.active` and the app keeps running. If the user confirms, iOS sends the app to
/// the background to show the download on the Home Screen; the app then quits so iOS can
/// replace it.
///
/// `.inactive` alone is not enough to quit: it also means the alert is still on screen, and
/// quitting then would take the decision away from the user. Only leaving to the background
/// after a successful open counts as a confirmation.
public struct UpdateInstallFlow: Equatable, Sendable {
    public enum Event: Equatable, Sendable {
        /// The user tapped Install on the banner.
        case tapped
        /// The open call for the install link finished.
        case openCompleted(success: Bool)
        /// The scene went `.inactive` (the system alert is showing).
        case sceneInactive
        /// The scene went to `.background` (the alert was confirmed).
        case sceneBackground
        /// The scene became `.active` again (the alert was cancelled, or the user came back).
        case sceneActive
    }

    public enum State: Equatable, Sendable {
        /// Nothing in progress: no tap, or the last attempt was cancelled or failed.
        case idle
        /// Install was tapped; the open call has not reported back yet.
        case tapped(leftForeground: Bool)
        /// The install link opened; waiting for the user to answer the system alert.
        case openSucceeded
        /// The link opened and the app then went to the background: the install was confirmed.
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

    /// True only once the install link opened and the app then left the foreground.
    public var shouldTerminate: Bool { state == .confirmed }

    public mutating func handle(_ event: Event) {
        switch (state, event) {
        case (_, .tapped):
            state = .tapped(leftForeground: false)

        case (.tapped(let left), .openCompleted(let success)):
            if !success {
                state = .idle
            } else {
                state = left ? .confirmed : .openSucceeded
            }

        case (.tapped, .sceneBackground):
            state = .tapped(leftForeground: true)
        case (.openSucceeded, .sceneBackground):
            state = .confirmed

        case (_, .sceneActive):
            // Back in the foreground: the alert was cancelled (or the user returned), so stay.
            state = .idle

        default:
            // `.sceneInactive` just means the alert is up; stale open results are ignored.
            break
        }
    }
}
