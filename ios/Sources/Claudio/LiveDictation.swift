import ClaudioCore
import Foundation
import Observation
import SwiftUI

/// Dictation into one text field, written live as the user speaks: the recorder feeds mema's
/// stream and every partial lands after the text the field held when recording started
/// (`LiveDictationAppender`). The field must be read-only while `isRecording`: each update
/// rewrites it as that text plus what has been said. When the server can't stream, the
/// recording is uploaded on stop instead.
@MainActor @Observable
final class LiveDictation {
    let recorder = VoiceRecorder()
    private(set) var isRecording = false

    @ObservationIgnored private var appender = LiveDictationAppender()
    @ObservationIgnored private var field: Binding<String>?
    @ObservationIgnored private var stream: MemaLiveStream?
    @ObservationIgnored private var promptTask: Task<String?, Never>?

    /// Starts recording into `field`: what is said goes after its current text.
    /// `vocabulary` gives the app names mema should expect; it is fetched while the recording starts.
    func start(into field: Binding<String>, vocabulary: @escaping @MainActor () async -> [String]) async throws {
        cancel()
        let client = try MemaClient.configured()
        appender = LiveDictationAppender(base: field.wrappedValue)
        self.field = field
        let promptTask = Task { Mema.vocabularyPrompt(apps: await vocabulary()) }
        self.promptTask = promptTask
        let stream = MemaLiveStream(client: client, prompt: { await promptTask.value }) { [weak self] transcript in
            guard let self, self.isRecording else { return }
            self.write(self.appender.merge(transcript))
        }
        try await recorder.start()
        recorder.onSamples = { [weak stream] in stream?.append($0) }
        stream.start()
        self.stream = stream
        isRecording = true
    }

    /// Stops recording, writes the rest of what was said at the end of the field and returns the
    /// field's whole text: the text it started with and everything said. Uses the live stream's
    /// text, or uploads the recording when the stream failed.
    func finish() async throws -> String {
        guard isRecording, field != nil else { return field?.wrappedValue ?? "" }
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
        let result = write(appender.finish(merging: spoken ?? ""))
        field = nil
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
        field = nil
    }

    /// Sets the field's text to `text`.
    @discardableResult
    private func write(_ text: String) -> String {
        if let field, field.wrappedValue != text { field.wrappedValue = text }
        return text
    }
}
