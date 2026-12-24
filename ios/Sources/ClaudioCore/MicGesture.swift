import Foundation

/// What a press on a dictation mic means. The review page's mic (internal/api/reviewui/web/
/// dictate.js, `decide`) follows these same rules, with the same threshold; keep them in step.
///
/// - A tap (pressed and released on the button) starts recording when idle and stops it when
///   recording; the transcript is kept.
/// - While recording, a press held at least `holdThreshold` and released on the button cancels:
///   what this recording dictated is discarded.
/// - Releasing off the button (the finger slid away while still down) does nothing: for a hold
///   that is how the cancel is itself cancelled, and recording simply continues.
/// - While the recording is starting or finishing, presses do nothing.
public enum MicGesture {
    public enum Phase: String, Equatable, Sendable {
        case idle, starting, recording, finishing
    }

    public enum Action: String, Equatable, Sendable {
        case start, stop, cancel, none
    }

    /// How long a press must be held, in seconds, to count as a hold.
    public static let holdThreshold: TimeInterval = 0.5

    /// The action for a press in `phase`, held for `heldFor` seconds and released inside the
    /// button or not.
    public static func decide(phase: Phase, heldFor: TimeInterval, releasedInside: Bool) -> Action {
        guard releasedInside else { return .none }
        let isHold = heldFor >= holdThreshold
        switch phase {
        case .idle: return .start // a slow tap is still a tap
        case .recording: return isHold ? .cancel : .stop
        case .starting, .finishing: return .none
        }
    }

    /// Whether letting go right now would cancel: what the button shows while a press is down.
    public static func cancelArmed(phase: Phase, heldFor: TimeInterval, inside: Bool) -> Bool {
        decide(phase: phase, heldFor: heldFor, releasedInside: inside) == .cancel
    }
}
