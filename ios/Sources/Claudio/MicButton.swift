import ClaudioCore
import SwiftUI

/// A small mic for a text field: tap to record, tap again to stop. What is said is written into
/// the field live, after what was already there, and the field stays editable meanwhile.
struct MicButton: View {
    @Binding var text: String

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
        .onChange(of: dictation.text) { _, live in
            if dictation.isRecording { text = live }
        }
        .onChange(of: text) { _, typed in dictation.userEdited(typed) }
        .onDisappear { dictation.cancel() }
    }

    private func tap() {
        switch phase {
        case .idle:
            Task {
                do {
                    try await dictation.start(draft: text) { await store.appFolders() }
                    phase = .recording
                } catch {
                    self.error = error.localizedDescription
                }
            }
        case .recording:
            phase = .finishing
            Task {
                defer { phase = .idle }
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
    /// Puts a MicButton at the trailing edge of a text field, writing into `text`.
    func dictation(_ text: Binding<String>) -> some View {
        HStack(alignment: .firstTextBaseline) {
            self
            MicButton(text: text)
        }
    }
}
