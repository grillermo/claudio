import SwiftUI
import ClaudioCore

struct QuestionDetailView: View {
    @Environment(InboxStore.self) private var store
    @Environment(\.dismiss) private var dismiss
    var question: Question
    @State private var draft = AnswerDraft()
    @State private var sending = false
    @State private var alert: String?
    @State private var dismissOnAlert = false
    @State private var confirmingDelete = false
    @State private var deleting = false
    /// True while the note or the free text has the keyboard, so typed digits stay text.
    @FocusState private var typing: TextInput?

    private enum TextInput: Hashable { case note, text }

    /// The live copy, so an answer from the terminal shows up while this screen is open.
    private var current: Question {
        store.open.first { $0.id == question.id } ?? store.answered.first { $0.id == question.id } ?? question
    }

    var body: some View {
        Form {
            Section {
                Text(current.question).font(.headline)
                Text(current.label).font(.caption).foregroundStyle(.secondary)
                if current.stale {
                    Label("The asking session stopped sending heartbeats. You can still answer; it gets the answer if resumed.", systemImage: "exclamationmark.triangle")
                        .font(.caption).foregroundStyle(.orange)
                }
            }
            if !current.summary.isEmpty {
                Section("Context") { Text(current.summary) }
            }
            if let a = current.answer {
                Section("Answer") { Text(AnswerSummary.text(a)) }
                if QuestionDeletion.canDelete(current) {
                    Section {
                        Button(role: .destructive) {
                            confirmingDelete = true
                        } label: {
                            Label(deleting ? "Deleting…" : "Delete Question", systemImage: "trash")
                        }
                        .disabled(deleting)
                    }
                }
            } else {
                if !current.options.isEmpty {
                    Section(current.multiSelect ? "Choose any" : "Choose one") {
                        ForEach(current.options, id: \.label) { option in
                            Button {
                                draft.toggle(option.label, multiSelect: current.multiSelect)
                            } label: {
                                HStack {
                                    VStack(alignment: .leading) {
                                        Text(option.label)
                                        if let d = option.description {
                                            Text(d).font(.caption).foregroundStyle(.secondary)
                                        }
                                    }
                                    Spacer()
                                    if draft.selected.contains(option.label) {
                                        Image(systemName: "checkmark").foregroundStyle(.tint)
                                    }
                                }
                            }
                            .foregroundStyle(.primary)
                        }
                    }
                    Section("Note (optional)") {
                        TextField("Add a comment to your choice", text: $draft.note, axis: .vertical)
                            .dictation($draft.note)
                            .focused($typing, equals: .note)
                    }
                }
                Section(current.options.isEmpty ? "Your answer" : "Or answer in your own words") {
                    TextField("Free text", text: $draft.text, axis: .vertical)
                        .dictation($draft.text)
                        .focused($typing, equals: .text)
                }
                Section {
                    Button {
                        // Re-check here too: the Cmd+Return shortcut must obey the
                        // same rules as a tap, even if the disabled state lags.
                        guard draft.canSend, !sending else { return }
                        Task { await send() }
                    } label: {
                        Text(sending ? "Sending…" : "Send answer")
                            .font(.headline)
                            .frame(maxWidth: .infinity)
                    }
                    .buttonStyle(.borderedProminent)
                    .controlSize(.large)
                    .disabled(!draft.canSend || sending)
                    // Cmd+Return sends from a hardware keyboard, also while a
                    // TextField has focus (UIKit key commands outrank the field).
                    .keyboardShortcut(.return, modifiers: .command)
                    .listRowBackground(Color.clear)
                    .listRowInsets(EdgeInsets())
                }
            }
        }
        .unsentInput(sending || (current.answer == nil && draft != AnswerDraft()))
        .navigationTitle(current.header)
        .statusToolbar()
        #if os(macOS)
        // The form takes key focus itself (no ring), so the digits work before any field is clicked.
        .focusable()
        .focusEffectDisabled()
        // 1–9 pick the matching option, as a click would (not while typing an answer).
        .onKeyPress(characters: .decimalDigits) { press in
            guard typing == nil, current.answer == nil, press.modifiers.isDisjoint(with: [.command, .control, .option]),
                  let index = OptionShortcut.index(for: press.characters, optionCount: current.options.count)
            else { return .ignored }
            draft.toggle(current.options[index].label, multiSelect: current.multiSelect)
            return .handled
        }
        #endif
        .confirmationDialog(QuestionDeletion.confirmTitle(current), isPresented: $confirmingDelete, titleVisibility: .visible) {
            Button("Delete", role: .destructive) {
                Task { await delete() }
            }
            Button("Cancel", role: .cancel) {}
        } message: {
            Text("The question and its answer are removed from Claudio.")
        }
        .alert(alert ?? "", isPresented: Binding(get: { alert != nil }, set: { if !$0 { alert = nil } })) {
            Button("OK") {
                if dismissOnAlert { dismiss() }
            }
        }
    }

    private func delete() async {
        deleting = true
        defer { deleting = false }
        do {
            try await store.deleteQuestion(current)
            dismiss()
        } catch {
            dismissOnAlert = false
            alert = "Could not delete: \(error.localizedDescription)"
        }
    }

    private func send() async {
        sending = true
        defer { sending = false }
        do {
            switch try await store.send(draft, for: current) {
            case .saved: dismiss()
            case .alreadyAnswered(let q):
                dismissOnAlert = true
                alert = "Already answered (\(q.answer.map(AnswerSummary.text) ?? "")). Your answer was not sent."
            }
        } catch {
            dismissOnAlert = false
            alert = error.localizedDescription
        }
    }
}
