import AVFoundation
import Foundation
import Observation

enum VoiceError: LocalizedError {
    case microphoneDenied
    case captureFailed

    var errorDescription: String? {
        switch self {
        case .microphoneDenied: "Claudio can't use the microphone. Allow it in iOS Settings → Claudio."
        case .captureFailed: "The microphone could not start recording."
        }
    }
}

/// Records one clip to a temporary AAC file and reports its level and length while it runs.
@MainActor @Observable
final class VoiceRecorder {
    private(set) var isRecording = false
    private(set) var elapsed: TimeInterval = 0
    /// Recent levels, 0...1, oldest first, for the waveform.
    private(set) var levels: [Float] = Array(repeating: 0, count: VoiceRecorder.levelCount)

    static let levelCount = 32

    private var recorder: AVAudioRecorder?
    private var meterTask: Task<Void, Never>?

    func start() async throws {
        if isRecording { return }
        #if os(iOS)
        guard await AVAudioApplication.requestRecordPermission() else { throw VoiceError.microphoneDenied }
        let session = AVAudioSession.sharedInstance()
        try session.setCategory(.playAndRecord, mode: .default, options: [.defaultToSpeaker])
        try session.setActive(true)
        #endif
        let url = FileManager.default.temporaryDirectory.appending(path: "claudio-voice-\(UUID().uuidString).m4a")
        let settings: [String: Any] = [
            AVFormatIDKey: kAudioFormatMPEG4AAC,
            AVSampleRateKey: 16_000,
            AVNumberOfChannelsKey: 1,
            AVEncoderAudioQualityKey: AVAudioQuality.high.rawValue,
        ]
        let recorder = try AVAudioRecorder(url: url, settings: settings)
        recorder.isMeteringEnabled = true
        guard recorder.record() else { throw VoiceError.captureFailed }
        self.recorder = recorder
        isRecording = true
        elapsed = 0
        levels = Array(repeating: 0, count: Self.levelCount)
        meterTask = Task { [weak self] in
            while !Task.isCancelled {
                self?.sample()
                try? await Task.sleep(for: .milliseconds(80))
            }
        }
    }

    /// Stops and returns the recording; the caller deletes it.
    func stop() -> URL? {
        guard let recorder else { return nil }
        let url = recorder.url
        finish(recorder)
        return url
    }

    /// Stops and throws the recording away.
    func cancel() {
        guard let recorder else { return }
        let url = recorder.url
        finish(recorder)
        try? FileManager.default.removeItem(at: url)
    }

    private func finish(_ recorder: AVAudioRecorder) {
        meterTask?.cancel()
        meterTask = nil
        recorder.stop()
        self.recorder = nil
        isRecording = false
        #if os(iOS)
        try? AVAudioSession.sharedInstance().setActive(false, options: .notifyOthersOnDeactivation)
        #endif
    }

    private func sample() {
        guard let recorder else { return }
        recorder.updateMeters()
        let power = recorder.averagePower(forChannel: 0) // dB, -160...0
        let level = max(0, min(1, (power + 50) / 50))
        levels.removeFirst()
        levels.append(level)
        elapsed = recorder.currentTime
    }
}
