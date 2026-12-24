import ClaudioCore
import SwiftUI
#if os(iOS)
import UIKit
#else
import AppKit
#endif

/// "New Task" by voice: records the moment it opens and writes what is said into the field
/// live (mema's stream), after the text already there, and queues the task for the orchestrator
/// to place. The field is read-only while dictating; Pause stops listening so the rest can be
/// typed (Resume dictates again after the text, keeping the edits). The App dropdown follows the server's pick as soon as the text says
/// "project" or "app", until the user chooses one by hand; with no app selected, Send asks the
/// server (or which app, when it can't tell).
struct VoiceTaskSheet: View {
    /// The task this one follows up; nil for a plain New Task.
    var origin: NewTaskOrigin?
    var onCreated: (ClaudioTask) -> Void
    /// Cancel's extra step where `dismiss()` does nothing: the Mac's floating New Task panel
    /// (NewTaskPanel) closes itself here. Nil in sheets.
    var onCancel: (() -> Void)?

    init(followUpTo: ClaudioTask? = nil, onCreated: @escaping (ClaudioTask) -> Void) {
        self.init(origin: followUpTo.map(NewTaskOrigin.followUp), onCreated: onCreated)
    }

    init(origin: NewTaskOrigin?, onCancel: (() -> Void)? = nil, onCreated: @escaping (ClaudioTask) -> Void) {
        self.origin = origin
        self.onCreated = onCreated
        self.onCancel = onCancel
        let preselected = origin?.preselectedApp
        _selectedApp = State(initialValue: preselected)
        _autoPick = State(initialValue: VoiceAppAutoPick.State(preselectedApp: preselected))
    }

    private enum Phase: Equatable {
        case starting
        case recording
        /// Pause was pressed: the words said so far are being finished into the field.
        case pausing
        /// Not listening: the field keeps everything said and the user types; Send sends it.
        case paused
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
    /// The App dropdown is open, and what its filter field holds.
    @State private var appPickerOpen = false
    @State private var appQuery = ""
    @State private var lastApp: String?
    /// The app the task goes to; nil lets Send ask the picker.
    @State private var selectedApp: String?
    @State private var autoPick = VoiceAppAutoPick.State()
    @State private var autoPickWait: Task<Void, Never>?
    @FocusState private var editorFocused: Bool
    @FocusState private var appFilterFocused: Bool
    /// Whether the prompt editor had focus before the App dropdown opened, so closing it can restore focus.
    @State private var restoreEditorFocus = false
    /// Shift+Return was pressed: the line break it types stays in the field.
    @State private var allowNewline = false

    var body: some View {
        NavigationStack {
            VStack(spacing: 16) {
                // The editor takes all the height the rest leaves; the App selector sits at the
                // bottom, below the recording controls.
                editor
                content
                bottom
                appMenu
            }
            .padding()
            .background {
                commandReturnShortcut
                recordingReturnShortcut
            }
            .navigationTitle(origin?.sheetTitle ?? "New Task")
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
                    Button("Done") {
                        editorFocused = false
                        appFilterFocused = false
                    }
                }
            }
        }
        .presentationDetents([.fraction(NewTaskLayout.sheetFraction), .large])
        #if os(macOS)
        .frame(minWidth: 480, idealWidth: NewTaskLayout.panelSize.width,
               minHeight: 440, idealHeight: NewTaskLayout.panelSize.height)
        #endif
        .interactiveDismissDisabled(isBusy)
        .task {
            if apps.isEmpty {
                let cached = store.cachedAppFolders
                if !cached.isEmpty { applyAppFolders(cached) }
            }
            await startRecording()
            if case .recordError = phase {
                applyAppFolders(await store.appFolders())
            }
        }
        .onDisappear {
            dictation.cancel()
            autoPickWait?.cancel()
        }
    }

    private var isBusy: Bool {
        switch phase {
        case .transcribing, .picking, .creating: true
        default: false
        }
    }

    /// The text can still change (by dictation or typing), so the app picker keeps up with it.
    private var textCanChange: Bool {
        switch phase {
        case .starting, .recording, .paused, .chooseApp, .failed, .recordError: true
        default: false
        }
    }

    /// The user can type in the field: not while dictation owns it (starting, recording,
    /// pausing) nor while a send is going on.
    private var editable: Bool {
        switch phase {
        case .paused, .chooseApp, .failed, .recordError: true
        default: false
        }
    }

    /// Dictation owns the field: it is read-only and dimmed, with a hint below it.
    private var dictating: Bool {
        phase == .starting || phase == .recording
    }

    /// The phase as Pause/Resume and Send see it.
    private var listening: VoiceListening.Phase {
        switch phase {
        case .starting: .starting
        case .recording: .recording
        case .pausing: .pausing
        case .paused: .paused
        default: .other
        }
    }

    private var placeholder: String {
        switch phase {
        case .recording: "Listening… say what the task is"
        case .paused: "Paused: type what the task is…"
        default: "Say what the task is…"
        }
    }

    private var editor: some View {
        TextField(placeholder, text: $text, axis: .vertical)
            .font(.title3)
            .lineLimit(NewTaskLayout.editorLines)
            .focused($editorFocused)
            .submitLabel(.send)
            .disabled(!editable)
            .opacity(dictating ? 0.7 : 1)
            .padding(12)
            .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
            // The box fills the height the sheet leaves; a tap in its empty space below the
            // text still puts the caret in the field (the backdrop only gets taps the field misses).
            .background {
                RoundedRectangle(cornerRadius: 12)
                    .fill(.quaternary.opacity(0.5))
                    .onTapGesture { if editable { editorFocused = true } }
            }
            // A hardware keyboard's Return sends and Shift+Return types a line break. Cmd+Return
            // is taken here too, since the focused field can keep it from the sheet's shortcut;
            // both run commandReturn, which does nothing once a send has started. While
            // dictating the field can't have focus: recordingReturnShortcut takes Return then.
            .onKeyPress(.return, phases: .down) { press in
                if press.modifiers.contains(.command) {
                    commandReturn()
                    return .handled
                }
                if press.modifiers.contains(.shift) {
                    allowNewline = true
                    return .ignored
                }
                return returnPressed(over: text) ? .handled : .ignored
            }
            .onChange(of: text) { old, typed in
                // The software keyboard's Return reaches a multi-line field as a typed line
                // break: take it back out and send instead. Only typing can do that, and the
                // field takes typing only while it is editable (dictation writes no line breaks).
                if allowNewline {
                    allowNewline = false
                } else if editable, let kept = VoiceReturnKey.typedReturn(old: old, new: typed),
                          returnPressed(over: kept) {
                    return
                }
                scheduleAutoPick()
            }
    }

    private var appMenu: some View {
        HStack(spacing: 8) {
            Text("App").foregroundStyle(.secondary)
            if autoPick.inFlight != nil && !autoPick.manual {
                ProgressView().controlSize(.small)
            }
            Spacer()
            Button {
                restoreEditorFocus = editorFocused
                appPickerOpen = true
            } label: {
                HStack(spacing: 4) {
                    Text(selectedApp ?? "Automatic").lineLimit(1)
                    Image(systemName: "chevron.up.chevron.down").font(.caption)
                }
            }
            .popover(isPresented: $appPickerOpen, arrowEdge: .bottom) {
                appPicker.presentationCompactAdaptation(.popover)
            }
            .onChange(of: appPickerOpen) { _, open in
                if open {
                    Task { @MainActor in
                        await Task.yield()
                        if appPickerOpen { appFilterFocused = true }
                    }
                } else {
                    appQuery = ""
                    appFilterFocused = false
                    let shouldRestore = restoreEditorFocus
                    restoreEditorFocus = false
                    if shouldRestore && editable {
                        Task { @MainActor in
                            await Task.yield()
                            if !appPickerOpen && editable { editorFocused = true }
                        }
                    }
                }
            }
            .disabled(isBusy)
        }
    }

    /// The dropdown's open state: a filter field over Automatic and the app folders. Opening
    /// focuses the filter field; closing releases it and restores editor focus if it was active,
    /// without interrupting dictation.
    private var appPicker: some View {
        let shown = VoiceAppAutoPick.filteredApps(
            VoiceAppAutoPick.menuApps(folders: apps, selected: selectedApp), query: appQuery)
        let showsAutomatic = VoiceAppAutoPick.showsAutomatic(query: appQuery)
        return VStack(alignment: .leading, spacing: 0) {
            TextField("Filter apps", text: $appQuery)
                .focused($appFilterFocused)
                .textFieldStyle(.roundedBorder)
                .autocorrectionDisabled()
                #if os(iOS)
                .textInputAutocapitalization(.never)
                #endif
                .padding(10)
            Divider()
            ScrollView {
                LazyVStack(alignment: .leading, spacing: 0) {
                    if showsAutomatic {
                        appPickerRow("Automatic", checked: selectedApp == nil) { pickFromDropdown(nil) }
                        if !shown.isEmpty { Divider() }
                    }
                    ForEach(shown, id: \.self) { app in
                        appPickerRow(app, checked: app == selectedApp) { pickFromDropdown(app) }
                    }
                    if shown.isEmpty && !showsAutomatic {
                        Text("No matching apps")
                            .foregroundStyle(.secondary)
                            .padding(12)
                    }
                }
            }
            .frame(maxHeight: 320)
        }
        .frame(minWidth: 240, idealWidth: 280)
    }

    private func appPickerRow(_ title: String, checked: Bool, action: @escaping () -> Void) -> some View {
        Button(action: action) {
            HStack {
                Image(systemName: "checkmark")
                    .opacity(checked ? 1 : 0)
                    .foregroundStyle(Color.accentColor)
                Text(title).lineLimit(1)
                Spacer(minLength: 0)
            }
            .padding(.horizontal, 12)
            .padding(.vertical, 10)
            .contentShape(.rect)
        }
        .buttonStyle(.plain)
    }

    /// A row tapped in the dropdown: close it, clear the filter, then choose as before.
    private func pickFromDropdown(_ app: String?) {
        appPickerOpen = false
        appQuery = ""
        if let app { store.rememberNewTaskApp(app) }
        chooseApp(app)
    }

    private func applyAppFolders(_ folders: [String]) {
        apps = folders
        if autoPick.canApplyDefault {
            selectedApp = VoiceAppAutoPick.initialApp(
                remembered: store.lastNewTaskApp,
                folders: folders,
                followUpApp: origin?.task.app
            )
        }
    }

    /// A choice made in the dropdown: an app is kept whatever the text says next; Automatic
    /// hands the choice back to the picker.
    private func chooseApp(_ app: String?) {
        autoPick.choose(app)
        selectedApp = app
        if app == nil { scheduleAutoPick() } else { autoPickWait?.cancel() }
        // Already asked "Which app?": the dropdown answers it like the list does.
        if case .chooseApp = phase, let app { Task { await create(app: app) } }
    }

    /// Asks the picker about the text once it has stayed the same for the debounce interval.
    private func scheduleAutoPick() {
        autoPickWait?.cancel()
        guard textCanChange, autoPick.shouldAsk(text) else { return }
        autoPickWait = Task {
            try? await Task.sleep(for: VoiceAppAutoPick.debounce)
            guard !Task.isCancelled else { return }
            await autoPickNow()
        }
    }

    private func autoPickNow() async {
        let asked = text
        guard textCanChange, autoPick.shouldAsk(asked) else { return }
        let ticket = autoPick.begin(asked)
        let pick = await store.pickApp(text: VoiceAppAutoPick.normalized(asked))
        if autoPick.finish(ticket), let app = pick.app {
            selectedApp = app
        }
        // The text may have moved on while the request was out.
        scheduleAutoPick()
    }

    private var returnState: VoiceReturnKey.State {
        if case .recordError = phase { return .stopped }
        return VoiceListening.returnState(listening)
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

    /// Where the sheet is, as far as Cmd+Return cares: it sends from every phase that has text
    /// to send, including the ones where plain Return types a line break.
    private var commandState: VoiceReturnKey.State {
        switch phase {
        case .recording: .recording
        case .paused, .recordError, .chooseApp, .failed: .stopped
        default: .unavailable
        }
    }

    private var commandAction: VoiceReturnKey.Action {
        VoiceReturnKey.action(state: commandState, text: text, command: true)
    }

    /// Cmd+Return: the Send button's path in every phase (Retry's after a failed create).
    private func commandReturn() {
        switch commandAction {
        case .finishAndSend: send()
        case .send:
            if case .failed = phase { retry() } else { sendText() }
        case .ignore, .insertNewline: break
        }
    }

    /// The sheet's one Cmd+Return shortcut, on an invisible button so it is there whatever bar
    /// is showing. The bars' Send buttons carry no shortcut of their own.
    private var commandReturnShortcut: some View {
        Button("Send", action: commandReturn)
            .keyboardShortcut(.return, modifiers: .command)
            .disabled(commandAction == .ignore)
            .opacity(0)
            .frame(width: 0, height: 0)
            .accessibilityHidden(true)
    }

    /// Plain Return while dictating, when the read-only field can't take keys: stops the
    /// recording and sends, like the Send button. Off in every other phase, so Return reaches
    /// the editable field there.
    private var recordingReturnShortcut: some View {
        Button("Send") { _ = returnPressed(over: text) }
            .keyboardShortcut(.return, modifiers: [])
            .disabled(phase != .recording || VoiceReturnKey.action(state: .recording, text: text) == .ignore)
            .opacity(0)
            .frame(width: 0, height: 0)
            .accessibilityHidden(true)
    }

    @ViewBuilder
    private var content: some View {
        switch phase {
        case .starting:
            Label("Starting voice input", systemImage: "mic").foregroundStyle(.secondary)
        case .recording:
            Label("Dictating… pause to edit", systemImage: "waveform")
                .font(.footnote)
                .foregroundStyle(.secondary)
                .frame(maxWidth: .infinity, alignment: .leading)
        case .pausing, .paused, .transcribing, .picking, .creating:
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
            RecordingBar(recorder: dictation.recorder, onCancel: cancel, onPause: pause,
                         onPasteSend: pasteAndSend, onSend: send)
        case .pausing:
            status("Pausing…")
        case .paused:
            PausedBar(canSend: VoiceListening.canSend(listening, text: text),
                      onCancel: cancel, onResume: resume, onPasteSend: pasteAndSend, onSend: sendText)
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
                Button("Retry", action: retry)
                    .buttonStyle(.borderedProminent)
            }
        case .recordError:
            HStack {
                recordAgainButton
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
                            chooseApp(app)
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
            try await dictation.start(into: $text) {
                let folders = await store.appFolders()
                applyAppFolders(folders)
                return folders
            }
            phase = .recording
        } catch {
            phase = .recordError(error.localizedDescription)
        }
    }

    /// Stops the microphone and the stream, keeping everything said in the field, and hands
    /// the field to the keyboard.
    private func pause() {
        guard VoiceListening.toggle(in: listening) == .pause else { return }
        phase = .pausing
        Task {
            do {
                text = try await dictation.finish()
            } catch {
                phase = .recordError(error.localizedDescription)
                return
            }
            guard phase == .pausing else { return }
            phase = .paused
            // The field turns editable with this phase; focus it once it has.
            await Task.yield()
            if phase == .paused { editorFocused = true }
        }
    }

    /// Dictates again after the field's text, typed edits included (they become the draft).
    private func resume() {
        guard VoiceListening.toggle(in: listening) == .resume else { return }
        Task { await startRecording() }
    }

    private func cancel() {
        dictation.cancel()
        dismiss()
        onCancel?()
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

    /// Paste and Send: finishes what is being said, puts the clipboard's text at the end of the
    /// prompt and sends it, the way Send does. An empty clipboard leaves everything as it is.
    private func pasteAndSend() {
        guard phase == .recording || phase == .paused else { return }
        guard let clipboard = clipboardText(),
              VoicePrompt.appendingClipboard(clipboard, to: text) != nil else { return }
        editorFocused = false
        if phase == .paused {
            text = VoicePrompt.appendingClipboard(clipboard, to: text) ?? text
            sendText()
            return
        }
        phase = .transcribing
        Task {
            do {
                text = try await dictation.finish()
            } catch {
                phase = .recordError(error.localizedDescription)
                return
            }
            text = VoicePrompt.appendingClipboard(clipboard, to: text) ?? text
            await submit(text)
        }
    }

    private func clipboardText() -> String? {
        Pasteboard.string()
    }

    /// Sends the field's text after recording stopped. The phase moves on at once, so a second
    /// tap or Return can't send it twice.
    private func sendText() {
        guard phase != .picking else { return }
        if phase == .paused, !VoiceListening.canSend(.paused, text: text) { return }
        phase = .picking
        Task { await submit(text) }
    }

    /// Creates the task again in the app that failed. The phase moves on at once, so a second
    /// tap or Cmd+Return can't queue it twice.
    private func retry() {
        guard case .failed = phase, let app = lastApp else { return }
        phase = .creating(app: app)
        Task { await create(app: app) }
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
        autoPickWait?.cancel()
        autoPick.invalidate()
        if let app = selectedApp {
            await create(app: app)
            return
        }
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
            let prompt = origin?.compose(userText: text) ?? text
            let task = try await store.createTaskFromSheet(CreateTaskRequest(app: app, prompt: prompt))
            if case .followUp(let original) = origin {
                await store.linkFollowUp(task, to: original)
            }
            onCreated(task)
            dismiss()
        } catch {
            phase = .failed("Could not queue the task in \(app): \(error.localizedDescription)")
        }
    }
}
