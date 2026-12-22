import ClaudioCore
import SwiftUI

/// A small mic for a text field: tap to record, tap again to stop, and what was said is
/// appended to the field's text.
struct MicButton: View {
    @Binding var text: String

    private enum Phase { case idle, recording, transcribing }

    @Environment(InboxStore.self) private var store
    @State private var recorder = VoiceRecorder()
    @State private var phase: Phase = .idle
    @State private var error: String?

    var body: some View {
        Button(action: tap) {
            switch phase {
            case .idle:
                Image(systemName: "mic")
            case .recording:
                Image(systemName: "stop.circle.fill").foregroundStyle(.red).symbolEffect(.pulse)
            case .transcribing:
                ProgressView().controlSize(.small)
            }
        }
        .buttonStyle(.borderless)
        .disabled(phase == .transcribing)
        .accessibilityLabel(phase == .recording ? "Stop dictation" : "Dictate")
        .alert("Dictation", isPresented: Binding(get: { error != nil }, set: { if !$0 { error = nil } })) {
            Button("OK", role: .cancel) {}
        } message: {
            Text(error ?? "")
        }
        .onDisappear { recorder.cancel() }
    }

    private func tap() {
        switch phase {
        case .idle:
            Task {
                do {
                    _ = try MemaClient.configured()
                    try await recorder.start()
                    phase = .recording
                } catch {
                    self.error = error.localizedDescription
                }
            }
        case .recording:
            guard let file = recorder.stop() else { phase = .idle; return }
            phase = .transcribing
            Task {
                defer { phase = .idle }
                do {
                    let vocabulary = await store.appFolders()
                    let transcript = try await VoiceTranscriber.transcribe(file, vocabulary: vocabulary)
                    text = VoicePrompt.merge(draft: text, transcript: transcript)
                } catch Mema.Failure.noSpeech {
                    // Nothing heard: leave the field as it was.
                } catch {
                    self.error = error.localizedDescription
                }
            }
        case .transcribing:
            break
        }
    }
}

extension View {
    /// Puts a MicButton at the trailing edge of a text field, appending to `text`.
    func dictation(_ text: Binding<String>) -> some View {
        HStack(alignment: .firstTextBaseline) {
            self
            MicButton(text: text)
        }
    }
}
