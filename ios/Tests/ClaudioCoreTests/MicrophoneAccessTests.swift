import Testing
@testable import ClaudioCore

struct MicrophoneAccessTests {
    @Test
    func authorizedRecordsAtOnce() {
        #expect(MicrophoneAccess.step(for: .authorized) == .record)
    }

    @Test
    func undecidedAsksFirst() {
        #expect(MicrophoneAccess.step(for: .notDetermined) == .ask)
    }

    @Test
    func deniedOrRestrictedRefuses() {
        #expect(MicrophoneAccess.step(for: .denied) == .refuse)
        #expect(MicrophoneAccess.step(for: .restricted) == .refuse)
    }

    @Test
    func deniedMessageNamesEachPlatformsSettings() {
        #expect(MicrophoneAccess.deniedMessage(onMac: false)
            == "Claudio can't use the microphone. Allow it in iOS Settings → Claudio.")
        #expect(MicrophoneAccess.deniedMessage(onMac: true)
            == "Claudio can't use the microphone. Allow it in System Settings → Privacy & Security → Microphone.")
    }
}
