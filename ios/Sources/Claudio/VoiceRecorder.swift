import AVFoundation
import ClaudioCore
import Foundation
import Observation

enum VoiceError: LocalizedError {
    case microphoneDenied
    case captureFailed

    var errorDescription: String? {
        switch self {
        case .microphoneDenied:
            #if os(macOS)
            MicrophoneAccess.deniedMessage(onMac: true)
            #else
            MicrophoneAccess.deniedMessage(onMac: false)
            #endif
        case .captureFailed: "The microphone could not start recording."
        }
    }
}

/// Captures the microphone as 16 kHz mono samples: hands each batch to `onSamples` as it
/// arrives (for the live stream), keeps them all for the upload fallback, and reports the
/// level and length while it runs.
@MainActor @Observable
final class VoiceRecorder {
    nonisolated static let sampleRate = 16_000
    static let levelCount = 32
    /// One waveform bar per 80 ms of audio.
    private nonisolated static let samplesPerLevel = sampleRate * 80 / 1000

    private(set) var isRecording = false
    private(set) var elapsed: TimeInterval = 0
    /// Recent levels, 0...1, oldest first, for the waveform.
    private(set) var levels: [Float] = Array(repeating: 0, count: VoiceRecorder.levelCount)

    /// Each batch of samples, in capture order.
    @ObservationIgnored var onSamples: (([Float]) -> Void)?

    @ObservationIgnored private var engine: AVAudioEngine?
    @ObservationIgnored private var consumer: Task<Void, Never>?
    @ObservationIgnored private var samples: [Float] = []
    @ObservationIgnored private var levelPeak: Float = 0
    @ObservationIgnored private var levelFill = 0

    func start() async throws {
        if isRecording { return }
        #if os(iOS)
        guard await AVAudioApplication.requestRecordPermission() else { throw VoiceError.microphoneDenied }
        let session = AVAudioSession.sharedInstance()
        try session.setCategory(.playAndRecord, mode: .default, options: [.defaultToSpeaker])
        try session.setActive(true)
        #elseif os(macOS)
        guard await MacMicrophonePermission.request() else { throw VoiceError.microphoneDenied }
        #endif
        let engine = AVAudioEngine()
        let input = engine.inputNode
        let inputFormat = input.outputFormat(forBus: 0)
        guard inputFormat.sampleRate > 0, inputFormat.channelCount > 0,
              let target = AVAudioFormat(commonFormat: .pcmFormatFloat32, sampleRate: Double(Self.sampleRate),
                                         channels: 1, interleaved: false),
              let converter = AVAudioConverter(from: inputFormat, to: target) else {
            deactivateSession()
            throw VoiceError.captureFailed
        }
        let (stream, continuation) = AsyncStream.makeStream(of: [Float].self)
        input.installTap(onBus: 0, bufferSize: 1024, format: inputFormat,
                         block: Self.tapBlock(SampleConverter(converter: converter, target: target), continuation))
        engine.prepare()
        do {
            try engine.start()
        } catch {
            input.removeTap(onBus: 0)
            continuation.finish()
            deactivateSession()
            throw VoiceError.captureFailed
        }
        self.engine = engine
        samples = []
        levelPeak = 0
        levelFill = 0
        elapsed = 0
        levels = Array(repeating: 0, count: Self.levelCount)
        isRecording = true
        consumer = Task { [weak self] in
            for await batch in stream {
                self?.receive(batch)
            }
        }
    }

    /// Stops and returns every sample recorded.
    func stop() -> [Float] {
        guard isRecording else { return [] }
        finish()
        defer { samples = [] }
        return samples
    }

    /// Stops and throws the recording away.
    func cancel() {
        guard isRecording else { return }
        finish()
        samples = []
    }

    private func finish() {
        if let engine {
            engine.inputNode.removeTap(onBus: 0)
            engine.stop()
        }
        engine = nil
        consumer?.cancel()
        consumer = nil
        isRecording = false
        deactivateSession()
    }

    private func deactivateSession() {
        #if os(iOS)
        try? AVAudioSession.sharedInstance().setActive(false, options: .notifyOthersOnDeactivation)
        #endif
    }

    private func receive(_ batch: [Float]) {
        guard isRecording, !batch.isEmpty else { return }
        samples.append(contentsOf: batch)
        elapsed = Double(samples.count) / Double(Self.sampleRate)
        for sample in batch {
            levelPeak = max(levelPeak, abs(sample))
            levelFill += 1
            if levelFill == Self.samplesPerLevel {
                // dB of the window's peak, -50...0 mapped to 0...1.
                let db = 20 * log10(max(levelPeak, 0.000_01))
                levels.removeFirst()
                levels.append(max(0, min(1, (db + 50) / 50)))
                levelPeak = 0
                levelFill = 0
            }
        }
        onSamples?(batch)
    }

    /// The tap runs on the audio engine's realtime thread, so it is built outside the main
    /// actor: a closure formed in a @MainActor method would inherit that isolation and trap.
    private nonisolated static func tapBlock(
        _ converter: SampleConverter,
        _ continuation: AsyncStream<[Float]>.Continuation
    ) -> AVAudioNodeTapBlock {
        { buffer, _ in
            let samples = converter.convert(buffer)
            if !samples.isEmpty { continuation.yield(samples) }
        }
    }
}

/// Converts tap buffers to 16 kHz mono. Used only from the tap's thread, one buffer at a time.
private final class SampleConverter: @unchecked Sendable {
    let converter: AVAudioConverter
    let target: AVAudioFormat

    init(converter: AVAudioConverter, target: AVAudioFormat) {
        self.converter = converter
        self.target = target
    }

    func convert(_ buffer: AVAudioPCMBuffer) -> [Float] {
        let ratio = target.sampleRate / buffer.format.sampleRate
        let capacity = AVAudioFrameCount((Double(buffer.frameLength) * ratio).rounded(.up)) + 16
        guard let out = AVAudioPCMBuffer(pcmFormat: target, frameCapacity: capacity) else { return [] }
        var fed = false
        var error: NSError?
        converter.convert(to: out, error: &error) { _, status in
            if fed {
                status.pointee = .noDataNow
                return nil
            }
            fed = true
            status.pointee = .haveData
            return buffer
        }
        guard error == nil, let channel = out.floatChannelData else { return [] }
        return Array(UnsafeBufferPointer(start: channel[0], count: Int(out.frameLength)))
    }
}
