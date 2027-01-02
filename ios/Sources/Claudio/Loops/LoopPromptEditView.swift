import ClaudioCore
import SwiftUI

/// Focused editor for a single loop's action prompt. Sends only `prompt` on save and keeps
/// local edits isolated from background refreshes.
struct LoopPromptEditView: View {
    private let slug: String
    private let onSaved: (ClaudioLoop) -> Void

    @Environment(InboxStore.self) private var store
    @Environment(\.dismiss) private var dismiss

    @State private var state: LoopPromptEditState
    @State private var dictating = false
    @State private var saving = false
    @State private var saveError: String?

    init(
        loop: ClaudioLoop,
        onSaved: @escaping (ClaudioLoop) -> Void = { _ in }
    ) {
        self.slug = loop.slug
        self.onSaved = onSaved
        _state = State(initialValue: LoopPromptEditState(loop: loop))
    }

    private var canSave: Bool {
        state.canSave(isSaving: saving, isDictating: dictating)
    }

    var body: some View {
        NavigationStack {
            Form {
                Section("Action prompt") {
                    TextEditor(text: $state.prompt)
                        #if os(macOS)
                        .frame(minHeight: 320)
                        #else
                        .frame(minHeight: 240)
                        #endif
                        .accessibilityLabel("Action prompt")
                        .dictation($state.prompt, isRecording: $dictating)
                }

                if let saveError {
                    Section {
                        Text(saveError)
                            .font(.callout)
                            .foregroundStyle(.red)
                    }
                }
            }
            #if os(macOS)
            .formStyle(.grouped)
            .frame(minWidth: 520, minHeight: 440)
            #endif
            .navigationTitle("Edit prompt")
            .interactiveDismissDisabled(saving)
            #if os(iOS)
            .navigationBarTitleDisplayMode(.inline)
            #endif
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("Cancel") { dismiss() }
                        .disabled(saving)
                }
                ToolbarItem(placement: .confirmationAction) {
                    Button(saving ? "Saving…" : "Save") {
                        Task { await save() }
                    }
                    .disabled(!canSave)
                }
            }
            .dictationSubmit(
                label: "Save",
                canSend: { canSave },
                isSending: { saving },
                send: { Task { await save() } }
            )
        }
    }

    private func save() async {
        guard canSave else { return }
        saving = true
        saveError = nil
        defer { saving = false }
        do {
            let saved = try await store.updateLoop(slug: slug, state.updateRequest())
            onSaved(saved)
            dismiss()
        } catch {
            saveError = error.localizedDescription
        }
    }
}
