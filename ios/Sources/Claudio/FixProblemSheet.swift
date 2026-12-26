import ClaudioCore
import SwiftUI

/// "Fix problem": a typed sheet over a stuck or failed task (no voice capture flow, but the
/// instructions field has the usual mic). It shows the task's title, status and error, takes
/// optional instructions, and creates the fix task in the task's own app. Empty instructions
/// are fine: the agent works the fix out from the context FixProblemContext appends.
struct FixProblemSheet: View {
    var task: ClaudioTask
    var onCreated: (ClaudioTask) -> Void
    /// `task` as the sheet opened, for the prompt: the presenter passes the live task, and a
    /// Retry must compose the same request.
    @State private var composeTask: ClaudioTask

    init(task: ClaudioTask, onCreated: @escaping (ClaudioTask) -> Void) {
        self.task = task
        _composeTask = State(initialValue: task)
        self.onCreated = onCreated
    }

    @Environment(InboxStore.self) private var store
    @Environment(\.dismiss) private var dismiss
    @State private var instructions = ""
    @State private var creating = false
    @State private var errorMessage: String?
    @State private var createOnce = CreateOnce()
    /// The fix task this problem already has.
    @State private var openFix: ClaudioTask?
    @FocusState private var instructionsFocused: Bool

    var body: some View {
        NavigationStack {
            Form {
                ErrorSection(message: errorMessage)
                if let openFix {
                    Section {
                        Button("Show task #\(openFix.id)") {
                            onCreated(openFix)
                            dismiss()
                        }
                    }
                }
                Section("Task") {
                    LabeledContent("Title", value: FixProblemSheetModel.displayTitle(for: task))
                    LabeledContent("Status") {
                        let text = TaskStatusText.detailsPill(task.status == TaskHold.onHoldStatus ? TaskHold.onHoldStatus : task.badgeStatus)
                        StatusPill(text: text, color: taskStatusColor(task.badgeStatus))
                    }
                    if let error = FixProblemSheetModel.errorPreview(for: task) {
                        VStack(alignment: .leading, spacing: 4) {
                            HStack {
                                Text("Error").foregroundStyle(.secondary)
                                Spacer()
                                if let fullError = task.error, !CopyableText.isBlank(fullError) {
                                    CopyButton(text: fullError, compact: true, name: "error")
                                }
                            }
                            Text(error)
                                .font(.callout.monospaced())
                                .foregroundStyle(.red)
                                .textSelection(.enabled)
                        }
                    }
                }
                Section {
                    TextField(FixProblemSheetModel.instructionsLabel, text: $instructions, axis: .vertical)
                        .lineLimit(3...10)
                        .focused($instructionsFocused)
                        .dictation($instructions)
                        .disabled(creating)
                } header: {
                    Text(FixProblemSheetModel.instructionsLabel)
                } footer: {
                    Text(FixProblemSheetModel.instructionsHint)
                }
                Section {
                    Button(action: submit) {
                        HStack {
                            if creating { ProgressView() }
                            Text(creating ? "Creating…" : "Create fix task")
                                .font(.headline)
                        }
                        .frame(maxWidth: .infinity, minHeight: 36)
                    }
                    .buttonStyle(.borderedProminent)
                    .tint(.orange)
                    .disabled(creating)
                    .listRowInsets(EdgeInsets())
                    .listRowBackground(Color.clear)
                }
            }
            #if os(macOS)
            .formStyle(.grouped)
            #endif
            .dictationSubmit(
                label: "Create fix task",
                canSend: { true },
                isSending: { creating },
                send: submit
            )
            .navigationTitle(FixProblemSheetModel.title)
            #if os(iOS)
            .navigationBarTitleDisplayMode(.inline)
            #endif
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("Cancel") { dismiss() }
                        .keyboardShortcut(.cancelAction)
                        .disabled(creating)
                }
            }
        }
        .presentationDetents([.medium, .large])
        #if os(macOS)
        .frame(minWidth: 440, idealWidth: 520, minHeight: 320, idealHeight: 460)
        #endif
        .interactiveDismissDisabled(creating)
    }

    /// Creates the fix task the way the New Task sheet does. A failure keeps the sheet open
    /// with the instructions as typed.
    private func submit() {
        guard !creating else { return }
        guard let request = FixProblemSheetModel.request(instructions: instructions, for: composeTask) else {
            errorMessage = "Task #\(task.id) has no app to create the fix task in."
            return
        }
        creating = true
        errorMessage = nil
        openFix = nil
        Task {
            do {
                let created = try await store.createTaskFromSheet(createOnce.stamp(request))
                onCreated(created)
                dismiss()
            } catch let error as APIError where error.statusCode == 409 {
                // Someone else dealt with it: the message says how, and the text stays.
                errorMessage = error.message
                openFix = error.code == TransitionRefusal.fixExists ? error.task : nil
                creating = false
            } catch {
                errorMessage = "Could not create the fix task in \(request.app): \(error.localizedDescription)"
                creating = false
            }
        }
    }
}
