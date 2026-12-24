import ClaudioCore
import SwiftUI

/// A small mic for a text field: tap to record, tap again to stop. What is said is written into
/// the field live, after the text it held when recording started; `isRecording` is true from
/// the tap until the last words are in, so the field can be read-only meanwhile.
struct MicButton: View {
    @Binding var text: String
    @Binding var isRecording: Bool

    private enum Phase { case idle, recording, finishing }

    @Environment(InboxStore.self) private var store
    @State private var dictation = LiveDictation()
    @State private var phase: Phase = .idle
    @State private var error: String?

    var body: some View {
        Button(action: tap) {
            switch phase {
            case .idle:
                Image(systemName: "mic")
            case .recording:
                Image(systemName: "stop.circle.fill").foregroundStyle(.red).symbolEffect(.pulse)
            case .finishing:
                ProgressView().controlSize(.small)
            }
        }
        .buttonStyle(.borderless)
        .disabled(phase == .finishing)
        .accessibilityLabel(phase == .recording ? "Stop dictation" : "Dictate")
        .alert("Dictation", isPresented: Binding(get: { error != nil }, set: { if !$0 { error = nil } })) {
            Button("OK", role: .cancel) {}
        } message: {
            Text(error ?? "")
        }
        .onDisappear {
            dictation.cancel()
            isRecording = false
        }
    }

    private func tap() {
        switch phase {
        case .idle:
            isRecording = true
            Task {
                do {
                    try await dictation.start(into: $text) { await store.appFolders() }
                    phase = .recording
                } catch {
                    isRecording = false
                    self.error = error.localizedDescription
                }
            }
        case .recording:
            phase = .finishing
            Task {
                defer {
                    phase = .idle
                    isRecording = false
                }
                do {
                    text = try await dictation.finish()
                } catch {
                    self.error = error.localizedDescription
                }
            }
        case .finishing:
            break
        }
    }
}

extension View {
    /// Puts a MicButton at the trailing edge of a text field, writing into `text`. The field is
    /// read-only while the mic records. Pass `isRecording` to know when that is: it is true from the
    /// tap on the mic until the last words are in `text`.
    func dictation(_ text: Binding<String>, isRecording: Binding<Bool>? = nil) -> some View {
        modifier(DictationField(text: text, sharedRecording: isRecording))
    }
}

private struct DictationField: ViewModifier {
    @Binding var text: String
    /// The caller's flag, used instead of `ownRecording` when given.
    var sharedRecording: Binding<Bool>?
    @State private var ownRecording = false

    func body(content: Content) -> some View {
        let isRecording = sharedRecording ?? $ownRecording
        HStack(alignment: .firstTextBaseline) {
            content.disabled(isRecording.wrappedValue)
            MicButton(text: $text, isRecording: isRecording)
        }
    }
}
