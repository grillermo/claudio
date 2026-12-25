import Foundation

/// What the user or the app is in the middle of. Any of these holds back the automatic install
/// prompt, and the exit that follows it, so a draft or a dictation is never lost.
public struct UpdateBlockers: OptionSet, Equatable, Sendable {
    public let rawValue: Int
    public init(rawValue: Int) { self.rawValue = rawValue }

    /// A recording is starting, running or being transcribed.
    public static let dictating = UpdateBlockers(rawValue: 1 << 0)
    /// A text field has the keyboard.
    public static let typing = UpdateBlockers(rawValue: 1 << 1)
    /// A sheet, alert, dialog or popover is up.
    public static let modal = UpdateBlockers(rawValue: 1 << 2)
    /// A screen holds text or choices that were not sent or saved.
    public static let unsentInput = UpdateBlockers(rawValue: 1 << 3)
    /// A request that changes something on the server has not been answered.
    public static let sending = UpdateBlockers(rawValue: 1 << 4)
}

/// Decides when the app opens the install link by itself for a published version.
public enum UpdateAutoPrompt {
    public enum Decision: Equatable, Sendable {
        /// This version is not to be prompted: not newer, dismissed, or prompted before.
        case skip
        /// Prompt for it, but not yet: ask again shortly.
        case wait
        case prompt
    }

    /// - Parameters:
    ///   - prompted: the last version whose install link was opened, by the app or by a tap.
    ///   - installing: an install link is already open, or its countdown is running.
    ///   - installTapped: a tapped link installed Claudio during this launch. Whatever version
    ///     it installs may only be known later, so nothing else is prompted until a relaunch.
    public static func decide(
        running: String,
        published: String,
        dismissed: String?,
        prompted: String?,
        sceneActive: Bool,
        installing: Bool,
        blockers: UpdateBlockers,
        installTapped: Bool = false
    ) -> Decision {
        guard !installTapped else { return .skip }
        // A prompted version is skipped by the same rule as a dismissed one: until a newer one.
        guard AppUpdateCheck.shouldShowBanner(running: running, published: published, dismissed: dismissed),
              AppUpdateCheck.shouldShowBanner(running: running, published: published, dismissed: prompted) else {
            return .skip
        }
        return sceneActive && !installing && blockers.isEmpty ? .prompt : .wait
    }
}
