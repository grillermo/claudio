/// What VoiceRecorder does with the microphone permission before it records. iOS asks
/// AVAudioApplication; macOS reads AVCaptureDevice's status, mapped to Authorization.
public enum MicrophoneAccess {
    /// The system's answer so far, independent of the framework that reports it.
    public enum Authorization: Sendable {
        case authorized, notDetermined, denied, restricted
    }

    public enum Step: Sendable, Equatable {
        /// Already allowed: start recording.
        case record
        /// Never asked: show the system prompt, then record only if it is granted.
        case ask
        /// Denied or blocked by a profile: fail with deniedMessage.
        case refuse
    }

    public static func step(for authorization: Authorization) -> Step {
        switch authorization {
        case .authorized: .record
        case .notDetermined: .ask
        case .denied, .restricted: .refuse
        }
    }

    /// The error shown when the microphone is off, pointing at where to turn it on.
    public static func deniedMessage(onMac: Bool) -> String {
        let place = onMac ? "System Settings → Privacy & Security → Microphone" : "iOS Settings → Claudio"
        return "Claudio can't use the microphone. Allow it in \(place)."
    }
}
