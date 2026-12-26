import SwiftUI
import ClaudioCore

struct QuestionDetailView: View {
    var question: Question

    var body: some View {
        // Another question gets a screen of its own: nothing typed is carried over to it.
        QuestionScreen(question: question).id(question.id)
    }
}

private struct QuestionScreen: View {
    @Environment(InboxStore.self) private var store
    @Environment(\.dismiss) private var dismiss
    var question: Question
    @State private var draft = AnswerDraft()
    @State private var sending = false
    /// True while a mic still writes into the note or the free text.
    @State private var dictatingNote = false
    @State private var dictatingText = false
    @State private var alert: String?
    /// The server the screen was opened on: the question's id means something else on another.
    @State private var server: URL?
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
        Group {
            if isOtherServer {
                ContentUnavailableView("This question is from another server", systemImage: "server.rack")
            } else {
                form
            }
        }
        .unsentInput(!isOtherServer && (sending || unsent != nil))
        .onAppear(perform: load)
        .onChange(of: draft) { old, new in
            guard !isOtherServer else { return }
            store.keptAnswers.update(from: old.kept, to: new.kept, for: question.id)
        }
        .onChange(of: current.answer) { forgetIfSent() }
    }

    private var isOtherServer: Bool { server.map { $0 != store.serverURL } ?? false }
    private var isDeleted: Bool { store.deletedQuestions.contains(question.id) }
    private var unsent: String? { draft.unsent(for: current) }

    /// Shows what was chosen or typed here and not sent, if anything.
    private func load() {
        if server == nil { server = store.serverURL }
        guard !isOtherServer else { return }
        draft = store.keptAnswers[question.id] ?? draft
        forgetIfSent()
    }

    /// The question's answer is this draft (the reply to our send was lost): nothing to keep.
    private func forgetIfSent() {
        guard !isOtherServer, current.answer != nil, draft.kept != nil, unsent == nil else { return }
        // Directly too: a draft loaded and emptied in one update never shows as a change.
        store.keptAnswers.update(from: draft, to: nil, for: question.id)
        draft = AnswerDraft()
    }

    private var form: some View {
        Form {
            Section {
                CopyableMarkdownView(source: current.question, prominent: true)
                Text(current.label).font(.caption).foregroundStyle(.secondary)
                    .copyOnTap(CopyOnTap.text(for: current.label))
                if current.stale {
                    Label("The asking session stopped sending heartbeats. You can still answer; it gets the answer if resumed.", systemImage: "exclamationmark.triangle")
                        .font(.caption).foregroundStyle(.orange)
                }
            }
            if !current.summary.isEmpty {
                Section("Context") { CopyableMarkdownView(source: current.summary) }
            }
            // Not while sending: the answer may be ours, on its way back.
            if let unsent, !sending, isDeleted || current.answer != nil {
                Section("Your answer was not sent") {
                    Label(isDeleted ? "This question was deleted." : "It was answered on another device first.",
                          systemImage: "exclamationmark.triangle")
                        .font(.callout)
                        .foregroundStyle(.orange)
                    Text(unsent).textSelection(.enabled)
                    HStack {
                        Button("Copy") { Pasteboard.copy(unsent) }
                        Spacer()
                        Button("Discard", role: .destructive) { draft = AnswerDraft() }
                    }
                    .buttonStyle(.borderless)
                }
            }
            if isDeleted {
                if unsent == nil {
                    Label("This question was deleted.", systemImage: "trash").foregroundStyle(.secondary)
                }
            } else if let a = current.answer {
                Section("Answer") {
                    let answer = AnswerSummary.copyText(a)
                    VStack(alignment: .leading, spacing: 10) {
                        Text(AnswerSummary.text(a)).textSelection(.enabled)
                        CopyChips(source: answer, includesCode: true, all: answer)
                    }
                }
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
                            optionRow(option)
                        }
                    }
                    Section("Note (optional)") {
                        TextField("Add a comment to your choice", text: $draft.note, axis: .vertical)
                            .dictation($draft.note, isRecording: $dictatingNote)
                            .focused($typing, equals: .note)
                    }
                }
                Section(current.options.isEmpty ? "Your answer" : "Or answer in your own words") {
                    TextField("Free text", text: $draft.text, axis: .vertical)
                        .dictation($draft.text, isRecording: $dictatingText)
                        .focused($typing, equals: .text)
                }
                Section {
                    Button {
                        // Re-check here too: the Cmd+Return shortcut must obey the
                        // same rules as a tap, even if the disabled state lags.
                        guard draft.canSend, !sending else { return }
                        startSending()
                    } label: {
                        Text(sending ? "Sending…" : "Send answer")
                            .font(.headline)
                            .frame(maxWidth: .infinity)
                    }
                    .buttonStyle(.borderedProminent)
                    .controlSize(.large)
                    .disabled(!draft.canSend || sending)
                    .listRowBackground(Color.clear)
                    .listRowInsets(EdgeInsets())
                }
            }
        }
        #if os(macOS)
        .formStyle(.grouped)
        #endif
        .dictationSubmit(
            label: "Send answer",
            canSend: { !isOtherServer && !isDeleted && current.answer == nil && draft.canSend },
            isSending: { sending },
            send: startSending
        )
        .navigationTitle(current.header)
        .statusToolbar()
        #if os(macOS)
        // The form takes key focus itself (no ring), so the digits work before any field is clicked.
        .focusable()
        .focusEffectDisabled()
        // 1–9 pick the matching option, as a click would (not while typing an answer).
        .onKeyPress(characters: .decimalDigits) { press in
            guard typing == nil, !isDeleted, current.answer == nil, press.modifiers.isDisjoint(with: [.command, .control, .option]),
                  let index = OptionShortcut.index(for: press.characters, optionCount: current.options.count)
            else { return .ignored }
            tap(current.options[index])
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
            Button("OK") {}
        }
    }

    /// An option's button, with its copy buttons beside and below it, never inside: a tap on a
    /// single-choice option sends the answer. Every button here needs an explicit style, since
    /// a list row with an automatic one gives it all the row's taps.
    private func optionRow(_ option: Option) -> some View {
        let text = CopyableText.text(for: option)
        return VStack(alignment: .leading, spacing: 6) {
            HStack(alignment: .top, spacing: 4) {
                Button {
                    tap(option)
                } label: {
                    HStack {
                        VStack(alignment: .leading, spacing: 4) {
                            Text(MarkdownTextView.inline(option.label))
                                .allowsHitTesting(false)
                            if let d = option.description, !d.isEmpty {
                                MarkdownTextView(source: d, font: .caption, isStatic: true)
                                    .foregroundStyle(.secondary)
                            }
                        }
                        Spacer(minLength: 0)
                        if sending, !current.multiSelect, draft.selected.contains(option.label) {
                            ProgressView().controlSize(.small)
                        } else if draft.selected.contains(option.label) {
                            Image(systemName: "checkmark").foregroundStyle(.tint)
                        }
                    }
                    .frame(maxWidth: .infinity, minHeight: 36, alignment: .leading)
                    .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                // A single-choice tap sends, so it waits for the mic's last words.
                .disabled(sending || (!current.multiSelect && dictating))
                CopyButton(text: text, name: "option \(option.label)")
            }
            CopyChips(source: text, includesCode: true)
        }
    }

    private var dictating: Bool { dictatingNote || dictatingText }

    /// A click, a tap or a digit key on an option; a single-choice question sends at once.
    private func tap(_ option: Option) {
        switch draft.tapping(option.label, multiSelect: current.multiSelect, sending: sending, dictating: dictating) {
        case .ignore: break
        case .select(let new): draft = new
        case .send(let new):
            draft = new
            startSending()
        }
    }

    /// Sets `sending` before the task runs, so a second tap in between cannot send twice.
    private func startSending() {
        sending = true
        Task { await send() }
    }

    private func delete() async {
        deleting = true
        defer { deleting = false }
        do {
            try await store.deleteQuestion(current)
            dismiss()
        } catch {
            alert = "Could not delete: \(error.localizedDescription)"
        }
    }

    private func send() async {
        defer { sending = false }
        // Taken before the await: after a server switch the same id is another question.
        let box = store.keptAnswers
        let sentTo = store.serverURL
        let sent = draft
        do {
            switch try await store.send(sent, for: current) {
            case .saved:
                // Only what was sent: another screen of this question may have kept newer text.
                box.update(from: sent, to: nil, for: question.id)
                guard sentTo == store.serverURL else { return }
                draft = AnswerDraft()
                dismiss()
            case .alreadyAnswered(let q):
                // Mine, saved by a send whose reply was lost: done. Someone else's: the screen
                // shows it above the text that was not sent.
                guard sent.unsent(for: q) == nil else { return }
                box.update(from: sent, to: nil, for: question.id)
                if sentTo == store.serverURL { dismiss() }
            }
        } catch {
            // A deleted question says so on the screen.
            if !isDeleted { alert = error.localizedDescription }
        }
    }
}
