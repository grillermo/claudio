#if os(macOS)
import AVFoundation
import ClaudioCore

/// The Mac's microphone permission, from AVCaptureDevice (AVAudioSession is iOS only).
/// Needs NSMicrophoneUsageDescription and the audio-input entitlement in the ClaudioMac target.
enum MacMicrophonePermission {
    static var authorization: MicrophoneAccess.Authorization {
        switch AVCaptureDevice.authorizationStatus(for: .audio) {
        case .authorized: .authorized
        case .notDetermined: .notDetermined
        case .restricted: .restricted
        default: .denied
        }
    }

    /// True when the app may record: already allowed, or the user just allowed it.
    static func request() async -> Bool {
        switch MicrophoneAccess.step(for: authorization) {
        case .record: true
        case .ask: await AVCaptureDevice.requestAccess(for: .audio)
        case .refuse: false
        }
    }
}
#endif
