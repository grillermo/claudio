import ClaudioCore
import Foundation
import Observation

/// Dictation into one text field, written live as the user speaks: the recorder feeds mema's
/// stream, every partial lands in `text` at once, and the user can keep typing or editing the
/// field meanwhile (`LiveDictationBuffer` keeps their edits and never repeats words they
/// already took over). When the server can't stream, the recording is uploaded on stop
/// instead, as before.
@MainActor @Observable
final class LiveDictation {
    let recorder = VoiceRecorder()
    /// The field's text while recording: what was there, the edits, and what was said so far.
    var text: String { buffer.text }
    private(set) var isRecording = false

    private var buffer = LiveDictationBuffer()
    @ObservationIgnored private var stream: MemaLiveStream?
    @ObservationIgnored private var promptTask: Task<String?, Never>?

    /// Starts recording on top of `draft`, which stays the user's. `vocabulary` gives the app
    /// names mema should expect; it is fetched while the recording starts.
    func start(draft: String, vocabulary: @escaping @MainActor () async -> [String]) async throws {
        cancel()
        let client = try MemaClient.configured()
        buffer = LiveDictationBuffer()
        buffer.reconcile(withViewText: draft, selection: Self.end(of: draft))
        let promptTask = Task { Mema.vocabularyPrompt(apps: await vocabulary()) }
        self.promptTask = promptTask
        let stream = MemaLiveStream(client: client, prompt: { await promptTask.value }) { [weak self] transcript in
            guard let self, self.isRecording else { return }
            self.buffer.apply(transcript)
        }
        try await recorder.start()
        recorder.onSamples = { [weak stream] in stream?.append($0) }
        stream.start()
        self.stream = stream
        isRecording = true
    }

    /// The user changed the field while recording.
    func userEdited(_ newText: String) {
        guard isRecording, newText != buffer.text else { return }
        buffer.reconcile(withViewText: newText, selection: Self.end(of: newText))
    }

    /// Stops recording and returns the field's whole text: the draft, the edits and everything
    /// said. Uses the live stream's text, or uploads the recording when the stream failed.
    func finish() async throws -> String {
        guard isRecording else { return buffer.text }
        let samples = recorder.stop()
        recorder.onSamples = nil
        let stream = self.stream
        self.stream = nil
        var spoken: String?
        if let stream {
            do {
                spoken = try await stream.finish()
            } catch {
                stream.cancel()
            }
        }
        if spoken == nil {
            do {
                spoken = try await VoiceTranscriber.transcribe(samples: samples, prompt: await promptTask?.value)
            } catch Mema.Failure.noSpeech {
                spoken = ""
            } catch {
                isRecording = false
                throw error
            }
        }
        isRecording = false
        let result = buffer.finish(merging: spoken ?? "")
        return result
    }

    /// Stops and throws away whatever was said after the draft.
    func cancel() {
        recorder.cancel()
        recorder.onSamples = nil
        stream?.cancel()
        stream = nil
        promptTask?.cancel()
        isRecording = false
    }

    private static func end(of text: String) -> NSRange {
        NSRange(location: (text as NSString).length, length: 0)
    }
}
