import ClaudioCore
import SwiftUI
#if os(iOS)
import UIKit
#else
import AppKit
#endif

/// "New Task" by voice: records the moment it opens and writes what is said into the text box
/// live (mema's stream), and queues the task for the orchestrator to place. The box stays
/// editable while dictating: it is a stack of fields (`DictationSegments`) that look like one,
/// and speech only ever writes the last one, the live tail. Tapping any field to edit freezes
/// the tail as it stands and starts a fresh one below, so new words keep arriving under the
/// text being edited. Pause stops listening (Resume dictates again below the text). The App
/// dropdown follows the server's pick as soon as the text says "project" or "app", until the
/// user chooses one by hand; with no app selected, Send asks the server (or which app, when it
/// can't tell).
struct VoiceTaskSheet: View {
    /// The task this one follows up; nil for a plain New Task.
    var origin: NewTaskOrigin?
    /// `origin` as the sheet opened, for the prompt: the presenter updates `origin` from the live
    /// store, and a Retry must compose the same request.
    @State private var composeOrigin: NewTaskOrigin?
    var onCreated: (ClaudioTask) -> Void
    /// Cancel's extra step where `dismiss()` does nothing: the Mac's floating New Task panel
    /// (NewTaskPanel) closes itself here. Nil in sheets.
    var onCancel: (() -> Void)?

    init(followUpTo: ClaudioTask? = nil, onCreated: @escaping (ClaudioTask) -> Void) {
        self.init(origin: followUpTo.map(NewTaskOrigin.followUp), onCreated: onCreated)
    }

    init(origin: NewTaskOrigin?, onCancel: (() -> Void)? = nil, onCreated: @escaping (ClaudioTask) -> Void) {
        self.origin = origin
        _composeOrigin = State(initialValue: origin)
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
    /// The prompt: the user's segments and, while recording, the live tail.
    @State private var segments = DictationSegments()
    @State private var apps: [String] = []
    @State private var filter = ""
    /// The App dropdown is open, and what its filter field holds.
    @State private var appPickerOpen = false
    @State private var appQuery = ""
    @State private var lastApp: String?
    @State private var createOnce = CreateOnce()
    /// The send under way, so Cancel can stop it before the task is created.
    @State private var sending: Task<Void, Never>?
    /// The app the task goes to; nil lets Send ask the picker.
    @State private var selectedApp: String?
    @State private var autoPick = VoiceAppAutoPick.State()
    @State private var autoPickWait: Task<Void, Never>?
    /// The segment field with the caret, by segment id.
    @FocusState private var focusedSegment: Int?
    @FocusState private var appFilterFocused: Bool
    /// The segment that had focus before the App dropdown opened, so closing it can restore focus.
    @State private var restoreFocus: Int?
    /// Focus the sheet moved by itself (restoring it, or after Pause): not a tap to edit, so it
    /// doesn't split the live tail.
    @State private var programmaticFocus: Int?
    /// Shift+Return was pressed: the line break it types stays in the field.
    @State private var allowNewline = false
    /// The text box's visible height, so its empty space below the text still takes taps.
    @State private var editorHeight: CGFloat = 0
    @State private var fieldsHeight: CGFloat = 0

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
                unfocusedReturnShortcut
            }
            .navigationTitle(origin?.sheetTitle ?? "New Task")
            #if os(iOS)
            .navigationBarTitleDisplayMode(.inline)
            #endif
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("Cancel", action: cancel)
                        .keyboardShortcut(.cancelAction)
                        // The create request is on its way: closing now would not stop it.
                        .disabled(isCreating)
                }
                ToolbarItemGroup(placement: .keyboard) {
                    Spacer()
                    Button("Done") {
                        focusedSegment = nil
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
            // The Mac panel's close button and Esc get here without Cancel.
            if !isCreating { sending?.cancel() }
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

    /// The joined prompt: what Send validates and sends, and what the app picker reads.
    private var text: String { segments.text }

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

    /// The first field's placeholder while the whole box is empty; the others have none.
    private func placeholder(for segment: DictationSegments.Segment) -> String {
        guard segment.id == segments.segments.first?.id, text.isEmpty else { return "" }
        switch phase {
        case .recording: return "Listening… say what the task is"
        case .paused: return "Paused: type what the task is…"
        default: return "Say what the task is…"
        }
    }

    /// One continuous-looking box: the segments stacked with no spacing, divider or padding of
    /// their own, in one scroll area over one rounded background. Every field takes the caret
    /// with a single tap, recording or not; the empty space below the text focuses the last one.
    private var editor: some View {
        ScrollViewReader { proxy in
            ScrollView {
                VStack(alignment: .leading, spacing: 0) {
                    VStack(alignment: .leading, spacing: 0) {
                        ForEach(segments.segments) { segment in segmentField(segment) }
                    }
                    .onGeometryChange(for: CGFloat.self, of: { $0.size.height }) { fieldsHeight = $0 }
                    // The box's empty space below the text: a tap there puts the caret in the
                    // last field, as a tap in one big field would.
                    Color.clear
                        .frame(maxWidth: .infinity)
                        .frame(height: max(24, editorHeight - fieldsHeight - 24))
                        .contentShape(.rect)
                        .onTapGesture { focusedSegment = segments.segments.last?.id }
                }
                .padding(12)
            }
            .onGeometryChange(for: CGFloat.self, of: { $0.size.height }) { editorHeight = $0 }
            .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
            .background(RoundedRectangle(cornerRadius: 12).fill(.quaternary.opacity(0.5)))
            .clipShape(RoundedRectangle(cornerRadius: 12))
            // New words keep the tail in view, unless the user is editing somewhere.
            .onChange(of: segments.live?.text) {
                guard focusedSegment == nil, let id = segments.live?.id else { return }
                proxy.scrollTo(id, anchor: .bottom)
            }
        }
        .disabled(isBusy)
        #if os(iOS)
        .onReceive(NotificationCenter.default.publisher(for: UITextView.textDidBeginEditingNotification)) { note in
            if let field = note.object as? UITextView { holdDictation(showing: field.text) }
        }
        #endif
        .onChange(of: focusedSegment) { _, focused in focusChanged(to: focused) }
        .onChange(of: text) { scheduleAutoPick() }
    }

    /// One segment's field: no background, border or padding of its own, so the stack reads
    /// as one text area.
    private func segmentField(_ segment: DictationSegments.Segment) -> some View {
        TextField(placeholder(for: segment), text: binding(for: segment.id), axis: .vertical)
            .font(.title3)
            .focused($focusedSegment, equals: segment.id)
            .submitLabel(.send)
            .id(segment.id)
            // A hardware keyboard's Return sends and Shift+Return types a line break. Cmd+Return
            // is taken here too, since the focused field can keep it from the sheet's shortcut;
            // both run commandReturn, which does nothing once a send has started.
            .onKeyPress(.return, phases: .down) { press in
                if press.modifiers.contains(.command) {
                    commandReturn()
                    return .handled
                }
                if press.modifiers.contains(.shift) {
                    allowNewline = true
                    return .ignored
                }
                return returnPressed() ? .handled : .ignored
            }
    }

    /// A segment field's text. Typing goes through here (dictation writes the model directly):
    /// the software keyboard's Return reaches a multi-line field as a typed line break, which is
    /// taken back out to send instead; any other edit goes to the segment, and an edit to the
    /// live tail freezes it first.
    private func binding(for id: Int) -> Binding<String> {
        Binding(
            get: { segments.segments.first { $0.id == id }?.text ?? "" },
            set: { typed in
                let old = segments.segments.first { $0.id == id }?.text ?? ""
                guard typed != old else { return }
                if allowNewline {
                    allowNewline = false
                } else if VoiceReturnKey.typedReturn(old: old, new: typed) != nil, returnPressed() {
                    return
                }
                segments.edit(id, to: typed)
            }
        )
    }

    /// A tap to edit while recording freezes the live tail, so new speech goes into a fresh
    /// field below the text being edited. Tapping the tail itself freezes it even when empty:
    /// the user is about to type there. Empty fields the caret left are dropped.
    private func focusChanged(to focused: Int?) {
        if let focused, focused == programmaticFocus {
            programmaticFocus = nil
        } else if let focused, segments.isRecording {
            segments.freezeLive(force: focused == segments.live?.id)
        }
        segments.pruneEmpty(keeping: focused)
        segments.release()
    }

    #if os(iOS)
    /// A field has just become first responder. `focusedSegment` only says so a little later, and
    /// until then the tapped field may still be the live tail. Speech written into it in that gap
    /// can land while the keyboard computes an autocorrection, and UIKit then waits forever on its
    /// own task queue: the app locks up until iOS kills it. So speech waits for `focusChanged`,
    /// or for a moment when the focus turns out not to change.
    private func holdDictation(showing shown: String) {
        guard segments.isRecording, !segments.isHeld else { return }
        segments.hold(showing: shown)
        Task { @MainActor in
            try? await Task.sleep(for: .milliseconds(500))
            segments.release()
        }
    }
    #endif

    /// Puts the caret in segment `id` without counting it as a tap to edit.
    private func focus(_ id: Int?) {
        guard let id, focusedSegment != id, segments.segments.contains(where: { $0.id == id }) else { return }
        programmaticFocus = id
        focusedSegment = id
    }

    private var appMenu: some View {
        HStack(spacing: 8) {
            Text("App").foregroundStyle(.secondary)
            if autoPick.inFlight != nil && !autoPick.manual {
                ProgressView().controlSize(.small)
            }
            Spacer()
            Button {
                restoreFocus = focusedSegment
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
                    let restore = restoreFocus
                    restoreFocus = nil
                    if restore != nil && !isBusy {
                        Task { @MainActor in
                            await Task.yield()
                            if !appPickerOpen && !isBusy { focus(restore) }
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
        if case .chooseApp = phase, let app {
            phase = .creating(app: app)
            sending = Task { await create(app: app) }
        }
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

    /// Return (without its line break): sends the same way the Send button does, or does
    /// nothing when the prompt can't go. False lets the line break in.
    private func returnPressed() -> Bool {
        let action = VoiceReturnKey.action(state: returnState, text: text)
        if action == .insertNewline { return false }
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

    /// Plain Return while dictating with no field focused (the sheet opens recording, with no
    /// caret): stops the recording and sends, like the Send button. Off whenever a field has
    /// the caret, so Return reaches the field and its own handling.
    private var unfocusedReturnShortcut: some View {
        Button("Send") { _ = returnPressed() }
            .keyboardShortcut(.return, modifiers: [])
            .disabled(phase != .recording || focusedSegment != nil
                      || VoiceReturnKey.action(state: .recording, text: text) == .ignore)
            .opacity(0)
            .frame(width: 0, height: 0)
            .accessibilityHidden(true)
    }

    @ViewBuilder
    private var content: some View {
        switch phase {
        case .starting:
            Label("Starting voice input", systemImage: "mic").foregroundStyle(.secondary)
        case .recording, .pausing, .paused, .transcribing, .picking, .creating:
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

    /// Starts dictating into a fresh live tail below the text.
    private func startRecording() async {
        phase = .starting
        segments.startRecording()
        do {
            try await dictation.start(vocabulary: {
                let folders = await store.appFolders()
                applyAppFolders(folders)
                return folders
            }, onTranscript: { segments.apply($0) })
            phase = .recording
        } catch {
            segments.stopRecording()
            phase = .recordError(error.localizedDescription)
        }
    }

    /// Stops the microphone and the stream and merges the last words into the live tail, which
    /// joins the user's text. Throws (leaving what was shown) when the transcript failed.
    private func finishDictation() async throws {
        do {
            segments.finish(merging: try await dictation.finishSpoken())
        } catch {
            segments.stopRecording()
            throw error
        }
    }

    /// Stops listening, keeping everything said, and puts the caret at the end of the text
    /// unless the user is already editing.
    private func pause() {
        guard VoiceListening.toggle(in: listening) == .pause else { return }
        phase = .pausing
        Task {
            do {
                try await finishDictation()
            } catch {
                phase = .recordError(error.localizedDescription)
                return
            }
            guard phase == .pausing else { return }
            phase = .paused
            if focusedSegment == nil { focus(segments.segments.last?.id) }
        }
    }

    /// Dictates again below the text, typed edits included.
    private func resume() {
        guard VoiceListening.toggle(in: listening) == .resume else { return }
        Task { await startRecording() }
    }

    private var isCreating: Bool {
        if case .creating = phase { true } else { false }
    }

    private func cancel() {
        guard !isCreating else { return }
        sending?.cancel()
        dictation.cancel()
        dismiss()
        onCancel?()
    }

    private func send() {
        guard phase == .recording else { return }
        focusedSegment = nil
        phase = .transcribing
        sending = Task {
            do {
                try await finishDictation()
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
        focusedSegment = nil
        if phase == .paused {
            segments.reset(to: VoicePrompt.appendingClipboard(clipboard, to: text) ?? text)
            sendText()
            return
        }
        phase = .transcribing
        sending = Task {
            do {
                try await finishDictation()
            } catch {
                phase = .recordError(error.localizedDescription)
                return
            }
            segments.reset(to: VoicePrompt.appendingClipboard(clipboard, to: text) ?? text)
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
        sending = Task { await submit(text) }
    }

    /// Creates the task again, in the app the menu shows now (the one that failed when it shows
    /// none). The phase moves on at once, so a second
    /// tap or Cmd+Return can't queue it twice.
    private func retry() {
        guard case .failed = phase, let app = selectedApp ?? lastApp else { return }
        phase = .creating(app: app)
        sending = Task { await create(app: app) }
    }

    private func submit(_ raw: String) async {
        guard !Task.isCancelled else { return }
        let prompt: String
        switch VoicePrompt.validate(raw) {
        case .success(let p): prompt = p
        case .failure(let problem):
            phase = .recordError(problem.localizedDescription)
            return
        }
        if prompt != text { segments.reset(to: prompt) }
        autoPickWait?.cancel()
        autoPick.invalidate()
        if let app = selectedApp {
            await create(app: app)
            return
        }
        phase = .picking
        let pick = await store.pickApp(text: prompt)
        guard !Task.isCancelled else { return }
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
            let prompt = composeOrigin?.compose(userText: text) ?? text
            let task = try await store.createTaskFromSheet(createOnce.stamp(CreateTaskRequest(app: app, prompt: prompt)))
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
