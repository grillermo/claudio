import ClaudioCore
import Foundation
import Observation
import SwiftUI

/// Live dictation: the recorder feeds mema's stream and each transcript update goes to a sink.
/// `start(into:)` writes into one text field, after the text it held when recording started
/// (`LiveDictationAppender`); that field must be read-only while `isRecording`, since each update
/// rewrites it. `start(onTranscript:)` hands the transcript to the caller instead (the New Task
/// sheet's `DictationSegments`, which stays editable). When the server can't stream, the
/// recording is uploaded on stop instead.
@MainActor @Observable
final class LiveDictation {
    let recorder = VoiceRecorder()
    private(set) var isRecording = false
    /// True while `start` waits for the microphone.
    @ObservationIgnored private(set) var isStarting = false

    @ObservationIgnored private var appender = LiveDictationAppender()
    @ObservationIgnored private var field: Binding<String>?
    @ObservationIgnored private var stream: MemaLiveStream?
    @ObservationIgnored private var promptTask: Task<String?, Never>?

    /// Starts recording into `field`: what is said goes after its current text.
    /// `vocabulary` gives the app names mema should expect; it is fetched while the recording starts.
    func start(into field: Binding<String>, vocabulary: @escaping @MainActor () async -> [String]) async throws {
        appender = LiveDictationAppender(base: field.wrappedValue)
        try await start(vocabulary: vocabulary) { [weak self] transcript in
            guard let self else { return }
            let text = self.appender.merge(transcript)
            if field.wrappedValue != text { field.wrappedValue = text }
        }
        self.field = field
    }

    /// Starts recording and hands every transcript update (the whole recording so far) to
    /// `onTranscript`; `finishSpoken()` stops it.
    func start(
        vocabulary: @escaping @MainActor () async -> [String],
        onTranscript: @escaping @MainActor (MemaLiveTranscript) -> Void
    ) async throws {
        cancel()
        isStarting = true
        defer { isStarting = false }
        #if os(iOS)
        AppActivity.shared.add(self)
        #endif
        let client = try MemaClient.configured()
        let promptTask = Task { Mema.vocabularyPrompt(apps: await vocabulary()) }
        self.promptTask = promptTask
        let stream = MemaLiveStream(client: client, prompt: { await promptTask.value }) { [weak self] transcript in
            guard let self, self.isRecording else { return }
            onTranscript(transcript)
        }
        try await recorder.start()
        recorder.onSamples = { [weak stream] in stream?.append($0) }
        stream.start()
        self.stream = stream
        isRecording = true
    }

    /// Stops recording, writes the rest of what was said at the end of the field and returns the
    /// field's whole text: the text it started with and everything said.
    func finish() async throws -> String {
        guard isRecording, field != nil else { return field?.wrappedValue ?? "" }
        let spoken: String
        do {
            spoken = try await finishSpoken()
        } catch {
            field = nil
            throw error
        }
        let result = write(appender.finish(merging: spoken))
        field = nil
        return result
    }

    /// Stops recording and returns the whole recording's transcript: the live stream's text, or
    /// the upload's when the stream failed. Empty when nothing was said or not recording.
    func finishSpoken() async throws -> String {
        guard isRecording else { return "" }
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
        return spoken ?? ""
    }

    /// Stops and throws away whatever was said after the draft.
    func cancel() {
        recorder.cancel()
        recorder.onSamples = nil
        stream?.cancel()
        stream = nil
        promptTask?.cancel()
        isRecording = false
        field = nil
    }

    /// Sets the field's text to `text`.
    @discardableResult
    private func write(_ text: String) -> String {
        if let field, field.wrappedValue != text { field.wrappedValue = text }
        return text
    }
}
