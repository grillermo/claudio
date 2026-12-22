import ClaudioCore
import SwiftUI

/// "New Task" by voice: records the moment it opens, transcribes with mema on Send, lets the
/// server pick the app (or asks which one), and queues the task for the orchestrator to place.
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
    @State private var recorder = VoiceRecorder()
    @State private var phase: Phase = .starting
    @State private var text = ""
    @State private var apps: [String] = []
    @State private var filter = ""
    @State private var lastApp: String?
    @FocusState private var editorFocused: Bool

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
        .task {
            async let folders = store.appFolders()
            await startRecording()
            apps = await folders
        }
        .onDisappear { recorder.cancel() }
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
        TextField("Say what the task is…", text: $text, axis: .vertical)
            .font(.title3)
            .lineLimit(3...10)
            .focused($editorFocused)
            .disabled(!editable)
            .padding(12)
            .background(.quaternary.opacity(0.5), in: .rect(cornerRadius: 12))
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
            RecordingBar(recorder: recorder, onCancel: cancel, onSend: send)
        case .transcribing:
            status("Processing · Transcribing audio")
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
                    Button("Send Text") { Task { await submit(text) } }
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
            _ = try MemaClient.configured()
            try await recorder.start()
            phase = .recording
        } catch {
            phase = .recordError(error.localizedDescription)
        }
    }

    private func cancel() {
        recorder.cancel()
        dismiss()
    }

    private func send() {
        guard phase == .recording, let file = recorder.stop() else { return }
        editorFocused = false
        phase = .transcribing
        Task {
            var transcript = ""
            do {
                transcript = try await VoiceTranscriber.transcribe(file, vocabulary: apps)
            } catch Mema.Failure.noSpeech {
                // Nothing heard: what was typed still counts.
            } catch {
                phase = .recordError(error.localizedDescription)
                return
            }
            text = VoicePrompt.merge(draft: text, transcript: transcript)
            await submit(text)
        }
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
