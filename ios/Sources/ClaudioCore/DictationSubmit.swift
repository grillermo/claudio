/// The recording state of a single field mic (`MicButton`).
public enum DictationMicPhase: Equatable, Sendable {
    case idle
    case starting
    case recording
    case finishing

    /// Whether this mic is actively recording or finishing and must complete before sending.
    public var needsFinish: Bool {
        self == .recording || self == .finishing
    }
}

/// What a Cmd+Return submit shortcut should do given the screen's mics and sendability.
public enum DictationSubmitAction: Equatable, Sendable {
    /// No mic is recording or finishing; send immediately.
    case sendNow
    /// At least one mic is recording or finishing; finish every active mic first, then re-check.
    case finishThenSend
    /// Do nothing (already sending/submitting, a mic is still starting, or nothing is sendable).
    case ignore
}

/// Pure rules for Cmd+Return on screens with `.dictation()` fields.
public enum DictationSubmit {
    /// Decides what Cmd+Return should do right now.
    ///
    /// - Parameters:
    ///   - micPhases: The current phase of every registered mic on the screen.
    ///   - canSend: Whether the screen's send/save action is allowed right now (when no mic is active).
    ///   - isSending: Whether a send/save is already in flight.
    ///   - isFinishingToSend: Whether an earlier Cmd+Return is already finishing mics to send.
    public static func action(
        micPhases: [DictationMicPhase],
        canSend: Bool,
        isSending: Bool,
        isFinishingToSend: Bool
    ) -> DictationSubmitAction {
        if isSending || isFinishingToSend { return .ignore }
        if micPhases.contains(.starting) { return .ignore }
        if micPhases.contains(where: \.needsFinish) { return .finishThenSend }
        return canSend ? .sendNow : .ignore
    }

    /// Decides whether to send after all active mics have finished.
    ///
    /// - Parameters:
    ///   - results: One `Bool` per finished mic (`true` if it finished without error).
    ///   - canSend: Whether the screen's send/save action is allowed with the final text.
    ///   - isSending: Whether a send/save started in the meantime.
    public static func shouldSendAfterFinish(
        results: [Bool],
        canSend: Bool,
        isSending: Bool
    ) -> Bool {
        guard !isSending, canSend else { return false }
        return results.allSatisfy { $0 }
    }
}
