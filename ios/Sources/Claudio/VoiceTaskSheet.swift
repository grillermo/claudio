import ClaudioCore
import SwiftUI

/// "New Task" by voice: records the moment it opens and writes what is said into the field
/// live (mema's stream), lets the server pick the app on Send (or asks which one), and queues
/// the task for the orchestrator to place. The field stays editable while recording.
struct VoiceTaskSheet: View {
    var onQueued: (ClaudioTask) -> Void

    private enum Phase: Equatable {
        case starting
        case recording
        case transcribing
        case picking
        case chooseApp(reason: String)
        case creating(app: String)
        /// The task could not be created; Retry sends the same text.
        case failed(String)
        /// Recording or transcription failed, or the text is unusable: Record Again.
        case recordError(String)
    }

    @Environment(InboxStore.self) private var store
    @Environment(\.dismiss) private var dismiss
    @State private var dictation = LiveDictation()
    @State private var phase: Phase = .starting
    @State private var text = ""
    @State private var apps: [String] = []
    @State private var filter = ""
    @State private var lastApp: String?
    @FocusState private var editorFocused: Bool
    /// Shift+Return was pressed: the line break it types stays in the field.
    @State private var allowNewline = false

    var body: some View {
        NavigationStack {
            VStack(spacing: 16) {
                editor
                content
                Spacer(minLength: 0)
                bottom
            }
            .padding()
            .navigationTitle("New Task")
            #if os(iOS)
            .navigationBarTitleDisplayMode(.inline)
            #endif
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("Cancel", action: cancel)
                        .keyboardShortcut(.cancelAction)
                }
                ToolbarItemGroup(placement: .keyboard) {
                    Spacer()
                    Button("Done") { editorFocused = false }
                }
            }
        }
        .presentationDetents([.medium, .large])
        .interactiveDismissDisabled(isBusy)
        .task { await startRecording() }
        .onDisappear { dictation.cancel() }
    }

    private var isBusy: Bool {
        switch phase {
        case .transcribing, .picking, .creating: true
        default: false
        }
    }

    private var editable: Bool {
        switch phase {
        case .starting, .recording, .chooseApp, .failed, .recordError: true
        default: false
        }
    }

    private var editor: some View {
        TextField(phase == .recording ? "Listening… say what the task is" : "Say what the task is…",
                  text: $text, axis: .vertical)
            .font(.title3)
            .lineLimit(3...10)
            .focused($editorFocused)
            .submitLabel(.send)
            .disabled(!editable)
            .padding(12)
            .background(.quaternary.opacity(0.5), in: .rect(cornerRadius: 12))
            .onChange(of: dictation.text) { _, live in
                if dictation.isRecording { text = live }
            }
            // A hardware keyboard's Return sends; Shift+Return types a line break and
            // Cmd+Return is left to the Send button's shortcut.
            .onKeyPress(.return, phases: .down) { press in
                if press.modifiers.contains(.command) { return .ignored }
                if press.modifiers.contains(.shift) {
                    allowNewline = true
                    return .ignored
                }
                return returnPressed(over: text) ? .handled : .ignored
            }
            .onChange(of: text) { old, typed in
                // The software keyboard's Return reaches a multi-line field as a typed line
                // break: take it back out and send instead. Dictation's own updates are not keys.
                let fromDictation = dictation.isRecording && typed == dictation.text
                if allowNewline {
                    allowNewline = false
                } else if !fromDictation, let kept = VoiceReturnKey.typedReturn(old: old, new: typed),
                          returnPressed(over: kept) {
                    return
                }
                dictation.userEdited(typed)
            }
    }

    private var returnState: VoiceReturnKey.State {
        switch phase {
        case .recording: .recording
        case .recordError: .stopped
        default: .unavailable
        }
    }

    /// Return over `current` (the field without the key's line break): sends the same way the
    /// Send button does, or does nothing when the prompt can't go. False lets the line break in.
    private func returnPressed(over current: String) -> Bool {
        let action = VoiceReturnKey.action(state: returnState, text: current)
        if action == .insertNewline { return false }
        if text != current { text = current }
        switch action {
        case .finishAndSend: send()
        case .send: sendText()
        case .ignore, .insertNewline: break
        }
        return true
    }

    @ViewBuilder
    private var content: some View {
        switch phase {
        case .starting:
            Label("Starting voice input", systemImage: "mic").foregroundStyle(.secondary)
        case .recording, .transcribing, .picking, .creating:
            EmptyView()
        case .chooseApp(let reason):
            appChooser(reason: reason)
        case .failed(let message), .recordError(let message):
            Label(message, systemImage: phase == .recordError(message) ? "mic.slash" : "exclamationmark.triangle")
                .foregroundStyle(.red)
                .frame(maxWidth: .infinity, alignment: .leading)
        }
    }

    @ViewBuilder
    private var bottom: some View {
        switch phase {
        case .starting:
            ProgressView()
        case .recording:
            RecordingBar(recorder: dictation.recorder, onCancel: cancel, onSend: send)
        case .transcribing:
            status("Finishing the transcript…")
        case .picking:
            status("Finding the app…")
        case .creating(let app):
            status("Queueing the task in \(app)…")
        case .chooseApp:
            recordAgainButton
        case .failed:
            HStack {
                recordAgainButton
                Button("Retry") {
                    if let app = lastApp { Task { await create(app: app) } }
                }
                .buttonStyle(.borderedProminent)
                .keyboardShortcut(.return, modifiers: .command)
            }
        case .recordError:
            HStack {
                recordAgainButton.keyboardShortcut(.return, modifiers: .command)
                if !text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                    Button("Send Text", action: sendText)
                        .buttonStyle(.borderedProminent)
                }
            }
        }
    }

    private var recordAgainButton: some View {
        Button {
            Task { await startRecording() }
        } label: {
            Label("Record Again", systemImage: "mic")
        }
        .buttonStyle(.bordered)
    }

    private func status(_ message: String) -> some View {
        HStack(spacing: 8) {
            ProgressView()
            Text(message).foregroundStyle(.secondary)
        }
        .frame(height: 44)
    }

    private func appChooser(reason: String) -> some View {
        let shown = filter.isEmpty ? apps : apps.filter { $0.localizedCaseInsensitiveContains(filter) }
        return VStack(alignment: .leading, spacing: 8) {
            Text("Which app? (\(reason))").font(.subheadline).foregroundStyle(.secondary)
            TextField("Filter apps", text: $filter)
                .textFieldStyle(.roundedBorder)
                .autocorrectionDisabled()
                #if os(iOS)
                .textInputAutocapitalization(.never)
                #endif
            ScrollView {
                LazyVStack(alignment: .leading, spacing: 0) {
                    ForEach(shown, id: \.self) { app in
                        Button {
                            Task { await create(app: app) }
                        } label: {
                            Text(app).frame(maxWidth: .infinity, alignment: .leading).padding(.vertical, 8)
                        }
                        Divider()
                    }
                }
            }
            .frame(maxHeight: 220)
            if apps.isEmpty {
                Text("The server listed no app folders.").font(.caption).foregroundStyle(.secondary)
            }
        }
    }

    private func startRecording() async {
        phase = .starting
        do {
            try await dictation.start(draft: text) {
                let folders = await store.appFolders()
                apps = folders
                return folders
            }
            phase = .recording
        } catch {
            phase = .recordError(error.localizedDescription)
        }
    }

    private func cancel() {
        dictation.cancel()
        dismiss()
    }

    private func send() {
        guard phase == .recording else { return }
        editorFocused = false
        phase = .transcribing
        Task {
            do {
                text = try await dictation.finish()
            } catch {
                phase = .recordError(error.localizedDescription)
                return
            }
            await submit(text)
        }
    }

    /// Sends the field's text after recording stopped. The phase moves on at once, so a second
    /// tap or Return can't send it twice.
    private func sendText() {
        guard phase != .picking else { return }
        phase = .picking
        Task { await submit(text) }
    }

    private func submit(_ raw: String) async {
        let prompt: String
        switch VoicePrompt.validate(raw) {
        case .success(let p): prompt = p
        case .failure(let problem):
            phase = .recordError(problem.localizedDescription)
            return
        }
        text = prompt
        phase = .picking
        let pick = await store.pickApp(text: prompt)
        if let app = pick.app {
            await create(app: app)
        } else {
            if apps.isEmpty { apps = await store.appFolders() }
            phase = .chooseApp(reason: pick.reason ?? "no app matched")
        }
    }

    private func create(app: String) async {
        lastApp = app
        phase = .creating(app: app)
        do {
            let task = try await store.createTask(app: app, title: nil, prompt: text)
            onQueued(task)
            dismiss()
        } catch {
            phase = .failed("Could not queue the task in \(app): \(error.localizedDescription)")
        }
    }
}
