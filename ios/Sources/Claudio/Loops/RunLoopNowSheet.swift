import ClaudioCore
import SwiftUI

/// Asks for each `{{placeholder}}` in a loop's prompt before calling `POST /api/loops/{slug}/run`.
struct RunLoopNowSheet: View {
    var loop: ClaudioLoop
    var onRun: (RunLoopRequest) async throws -> Void

    @Environment(\.dismiss) private var dismiss
    @State private var values: [String: String] = [:]
    @State private var submitting = false
    /// The variables whose mic is recording.
    @State private var recording: Set<String> = []
    @State private var errorMessage: String?

    private var placeholders: [String] { RunNowForm.placeholders(for: loop) }

    /// Empty without placeholders to ask for: a schedule loop's `{{x}}` is plain text.
    private var validationErrors: [String: String] {
        placeholders.isEmpty ? [:] : RunNowForm.validate(prompt: loop.prompt, values: values)
    }

    private var canRun: Bool {
        !submitting && recording.isEmpty && validationErrors.isEmpty
    }

    var body: some View {
        NavigationStack {
            Form {
                Section {
                    ForEach(placeholders, id: \.self) { name in
                        VStack(alignment: .leading, spacing: 4) {
                            Text(name)
                                .font(.caption)
                                .foregroundStyle(.secondary)
                            TextField("Enter \(name)", text: binding(for: name))
                                .autocorrectionDisabled()
                                #if os(iOS)
                                .textInputAutocapitalization(.never)
                                #endif
                                .dictation(binding(for: name), isRecording: recordingBinding(for: name))
                            if let fieldError = validationErrors[name], !(values[name] ?? "").isEmpty {
                                Text(fieldError)
                                    .font(.caption)
                                    .foregroundStyle(.red)
                            }
                        }
                    }
                } header: {
                    Text("Variables")
                } footer: {
                    Text("Single-line values, up to \(LoopPlaceholders.maxVarLength) characters each.")
                }

                if let errorMessage {
                    Section {
                        Text(errorMessage)
                            .font(.callout)
                            .foregroundStyle(.red)
                    }
                }
            }
            #if os(macOS)
            .formStyle(.grouped)
            .frame(minWidth: 380, minHeight: 240)
            #endif
            .navigationTitle("Run \(loop.name)")
            .interactiveDismissDisabled(submitting)
            #if os(iOS)
            .navigationBarTitleDisplayMode(.inline)
            #endif
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("Cancel") { dismiss() }
                        .disabled(submitting)
                }
                ToolbarItem(placement: .confirmationAction) {
                    Button(submitting ? "Running…" : "Run now") {
                        Task { await submit() }
                    }
                    .disabled(!canRun)
                }
            }
            .dictationSubmit(
                label: "Run now",
                canSend: { canRun },
                isSending: { submitting },
                send: { Task { await submit() } }
            )
        }
    }

    private func binding(for name: String) -> Binding<String> {
        Binding(
            get: { values[name] ?? "" },
            set: { values[name] = $0 }
        )
    }

    private func recordingBinding(for name: String) -> Binding<Bool> {
        Binding(
            get: { recording.contains(name) },
            set: { isRecording in
                if isRecording {
                    recording.insert(name)
                } else {
                    recording.remove(name)
                }
            }
        )
    }

    private func submit() async {
        guard canRun else { return }
        submitting = true
        errorMessage = nil
        defer { submitting = false }
        let request = RunNowForm.makeRequest(placeholders: placeholders, values: values)
        do {
            try await onRun(request)
            dismiss()
        } catch {
            errorMessage = error.localizedDescription
        }
    }
}
