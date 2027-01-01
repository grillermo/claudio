import ClaudioCore
import SwiftUI
#if os(iOS)
import UIKit
#else
import AppKit
#endif

/// "New Task" by voice: records the moment it opens and writes what is said into the text box
/// live (mema's stream), and queues the task for the orchestrator to place.
///
/// On iOS, the editor is one native `UITextView` (`VoiceTextEditor` + `DictationDocument`) that
/// updates a tracked dictation range at the bottom through `NSTextStorage`, so focus never
/// juggles and the user's caret stays put. On macOS, it keeps the stacked SwiftUI fields
/// (`DictationSegments`). Pause stops listening (Resume dictates again below the text). The App
/// dropdown follows the server's pick as soon as the text says "project" or "app", until the
/// user chooses one by hand; with no app selected, Send asks the server (or which app, when it
/// can't tell).
struct VoiceTaskSheet: View {
    /// The task this one follows up; nil for a plain New Task.
    var origin: NewTaskOrigin?
    /// `origin` as the sheet opened, for the prompt: the presenter updates `origin` from the live
    /// store, and the submitted request composes from the initial snapshot.
    @State private var composeOrigin: NewTaskOrigin?
    /// Extra close step where `dismiss()` does nothing: the Mac's floating New Task panel
    /// (NewTaskPanel) closes itself here on both Cancel and Send. Nil in sheets.
    var onClose: (() -> Void)?
    /// Optional bridge for the Mac's floating panel so Esc closes only the skill list when open.
    var escapeHandler: NewTaskEscapeHandler?

    init(followUpTo: ClaudioTask? = nil) {
        self.init(origin: followUpTo.map(NewTaskOrigin.followUp))
    }

    init(origin: NewTaskOrigin?, onClose: (() -> Void)? = nil, escapeHandler: NewTaskEscapeHandler? = nil) {
        self.origin = origin
        _composeOrigin = State(initialValue: origin)
        self.onClose = onClose
        self.escapeHandler = escapeHandler
        let preselected = origin?.preselectedApp
        _selectedApp = State(initialValue: preselected)
        _autoPick = State(initialValue: VoiceAppAutoPick.State(preselectedApp: preselected))
        _draft = State(initialValue: NewTaskDraftBox(origin: origin))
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
        /// Recording or transcription failed, or the text is unusable: Record Again.
        case recordError(String)

        /// The case's name for the DevLog, without its message or app.
        var logName: String {
            String(String(describing: self).prefix { $0 != "(" })
        }
    }

    @Environment(InboxStore.self) private var store
    @Environment(\.dismiss) private var dismiss
    @Environment(\.scenePhase) private var scenePhase
    @State private var dictation = LiveDictation()
    @State private var phase: Phase = .starting
    /// A plain New Task's unsent text, kept so closing, crashing or freezing the app doesn't
    /// lose it (NewTaskDraft). A class so noting text on every dictation update mutates only
    /// this instance, never the view's own state.
    @State private var draft = NewTaskDraftBox()
    /// Pasted images, sent with the task. Project feedback takes none (`takesImages`).
    @State private var images = TaskImageAttachments()
    #if os(iOS)
    /// Single native UITextView controller and mirrored prompt text on iOS.
    @State private var iosEditor = VoiceTextEditorController()
    @State private var iosPromptText = ""
    @State private var iosEditing = false
    @State private var iosRestoreFocus = false
    /// Caret position in the single text view (UTF-16 offset) for `/skill` autocomplete.
    @State private var iosSkillCaret: Int?
    #else
    /// The prompt: the user's segments and, while recording, the live tail.
    @State private var segments = DictationSegments()
    /// The segment field with the caret, by segment id.
    @FocusState private var focusedSegment: Int?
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
    /// Caret position in the focused segment (UTF-16 offset), updated by user edits and selection moves.
    @State private var skillCaret: (segmentID: Int, offsetUTF16: Int)?
    /// Platform text-view bridge to restore the caret after inserting a `/skill-name `.
    @State private var activeTextView = ActiveTextViewBox()
    #endif
    @State private var apps: [String] = []
    @State private var filter = ""
    @FocusState private var filterFocused: Bool
    /// The App dropdown is open.
    @State private var appPickerOpen = false
    /// Prevents a double-tap or rapid shortcut from enqueueing the same sheet twice.
    @State private var submitted = false
    /// The pre-enqueue work under way (finishing dictation or picking an app), so Cancel can stop it.
    @State private var sending: Task<Void, Never>?
    /// The app the task goes to; nil lets Send ask the picker.
    @State private var selectedApp: String?
    @State private var autoPick = VoiceAppAutoPick.State()
    @State private var autoPickWait: Task<Void, Never>?
    /// The selected app's skills from `GET /api/skills`, for `/skill` autocomplete.
    @State private var skills: [Skill] = []
    /// Currently highlighted skill id for hardware keyboard navigation.
    @State private var highlightedSkillID: String?
    /// True after pressing Esc to dismiss the list until the user edits or moves the caret again.
    @State private var skillAutocompleteDismissed = false

    var body: some View {
        // Every render, so a render loop shows in the DevLog (throttled and counted there).
        let _ = log("tick.body")
        return NavigationStack {
            VStack(spacing: 16) {
                if let target = origin?.projectFeedbackTarget {
                    projectFeedbackHeader(for: target)
                }
                // The editor takes all the height the rest leaves; skill suggestions sit directly
                // below it so they never cover the text being typed.
                editor
                TaskImageStrip(images: images, isDisabled: isBusy)
                skillSuggestions
                content
                bottom
                if origin?.showsAppPicker ?? true {
                    appMenu
                }
            }
            .padding()
            .background {
                commandReturnShortcut
                unfocusedReturnShortcut
                #if os(macOS)
                PasteKeyMonitor(onPaste: pasteImages)
                #else
                unfocusedPasteShortcut
                #endif
            }
            #if os(macOS)
            .onExitCommand {
                if skillSuggestionsOpen {
                    dismissSkillSuggestions()
                } else {
                    cancel()
                }
            }
            #endif
            .navigationTitle(origin?.sheetTitle ?? "New Task")
            #if os(iOS)
            .navigationBarTitleDisplayMode(.inline)
            #endif
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("Cancel", action: cancel)
                        .keyboardShortcut(skillSuggestionsOpen ? nil : .cancelAction)
                }
                ToolbarItemGroup(placement: .keyboard) {
                    Spacer()
                    Button("Done") {
                        #if os(iOS)
                        // Whatever has the keyboard: the prompt, or a filter field, also the one in
                        // the App dropdown's popover, whose focus the sheet can't reach.
                        UIApplication.shared.sendAction(
                            #selector(UIResponder.resignFirstResponder), to: nil, from: nil, for: nil)
                        #else
                        focusedSegment = nil
                        #endif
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
        .onAppear {
            #if os(iOS)
            wireIOSEditor()
            #endif
            log("voice.appear")
        }
        .onChange(of: phase) { _, phase in log("voice.phase", ["phase": phase.logName]) }
        .onChange(of: scenePhase) {
            // Not a graceful-shutdown-only path: the throttled write has usually already landed
            // by the time this fires, but a pending one is flushed anyway.
            if scenePhase != .active { draft.flush() }
        }
        .task {
            #if os(iOS)
            wireIOSEditor()
            #endif
            if apps.isEmpty {
                let cached = store.cachedAppFolders
                if !cached.isEmpty { applyAppFolders(cached) }
            }
            escapeHandler?.dismissIfOpen = { dismissSkillSuggestionsIfOpen() }
            restoreDraftIfNeeded()
            await startRecording()
            if case .recordError = phase {
                applyAppFolders(await store.appFolders())
            }
        }
        // Restarts on every change of app, whoever made it (the user, a follow-up, auto-pick).
        .task(id: store.skillsKey(app: selectedApp)) { await loadSkills() }
        .onDisappear {
            log("voice.disappear")
            // The Mac panel's close button and Esc get here without Cancel: the draft stays
            // (only Cancel and a created task clear it), but a pending write still flushes.
            draft.flush()
            sending?.cancel()
            dictation.cancel()
            #if os(iOS)
            iosEditor.stopRecording()
            #endif
            autoPickWait?.cancel()
        }
    }

    private var isBusy: Bool {
        switch phase {
        case .transcribing, .picking: true
        default: false
        }
    }

    /// The text can still change (by dictation or typing), so the app picker keeps up with it.
    private var textCanChange: Bool {
        switch phase {
        case .starting, .recording, .paused, .chooseApp, .recordError: true
        default: false
        }
    }

    /// The joined prompt: what Send validates and sends, and what the app picker reads.
    private var text: String {
        #if os(iOS)
        iosPromptText
        #else
        segments.text
        #endif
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

    #if os(iOS)
    private var iosPlaceholder: String {
        if origin?.projectFeedbackTarget != nil {
            switch phase {
            case .recording: return "Listening… say your feedback"
            case .paused: return "Paused: type your feedback…"
            default: return "Say your feedback…"
            }
        }
        switch phase {
        case .recording: return "Listening… say what the task is"
        case .paused: return "Paused: type what the task is…"
        default: return "Say what the task is…"
        }
    }

    private func wireIOSEditor() {
        iosEditor.onTextChanged = { updated in
            if iosPromptText != updated {
                iosPromptText = updated
            }
            scheduleAutoPick()
            syncHighlightedSkill()
            noteDraftText(updated)
        }
        iosEditor.onCaretChanged = { caret in
            if iosSkillCaret != caret {
                iosSkillCaret = caret
                skillAutocompleteDismissed = false
                syncHighlightedSkill()
            }
        }
        iosEditor.onEditingChanged = { editing in
            if iosEditing != editing {
                iosEditing = editing
            }
        }
        iosEditor.onReturnPressed = {
            returnPressed()
        }
        iosEditor.onCommandReturn = {
            commandReturn()
        }
        iosEditor.canPasteImages = { takesImages && !isBusy && Pasteboard.hasImage }
        iosEditor.onPasteImages = { pasteImages() }
        iosEditor.onSkillKey = { key in
            guard skillSuggestionsOpen else { return false }
            switch key {
            case .down:
                highlightedSkillID = SkillAutocomplete.moveSelection(current: highlightedSkillID, step: 1, in: matchingSkills)
            case .up:
                highlightedSkillID = SkillAutocomplete.moveSelection(current: highlightedSkillID, step: -1, in: matchingSkills)
            case .tab, .return:
                pickHighlightedSkill()
            case .escape:
                dismissSkillSuggestions()
            }
            return true
        }
        iosEditor.onLog = { kind, extra in
            log(kind, extra)
        }
    }

    /// One native `UITextView` that stays editable while recording; speech updates only the
    /// tracked dictation range at the bottom through `NSTextStorage`.
    private var editor: some View {
        VoiceTextEditor(
            controller: iosEditor,
            placeholder: iosPlaceholder,
            isEditable: !isBusy
        )
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
        .background(RoundedRectangle(cornerRadius: 12).fill(.quaternary.opacity(0.5)))
        .clipShape(RoundedRectangle(cornerRadius: 12))
    }
    #else
    /// The first field's placeholder while the whole box is empty; the others have none.
    private func placeholder(for segment: DictationSegments.Segment) -> String {
        guard segment.id == segments.segments.first?.id, text.isEmpty else { return "" }
        if origin?.projectFeedbackTarget != nil {
            switch phase {
            case .recording: return "Listening… say your feedback"
            case .paused: return "Paused: type your feedback…"
            default: return "Say your feedback…"
            }
        }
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
                    .onGeometryChange(for: CGFloat.self, of: { $0.size.height }) {
                        log("tick.fieldsHeight", ["from": "\(fieldsHeight)", "to": "\($0)"])
                        fieldsHeight = $0
                    }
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
            .onGeometryChange(for: CGFloat.self, of: { $0.size.height }) {
                log("tick.editorHeight", ["from": "\(editorHeight)", "to": "\($0)"])
                editorHeight = $0
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
            .background(RoundedRectangle(cornerRadius: 12).fill(.quaternary.opacity(0.5)))
            .clipShape(RoundedRectangle(cornerRadius: 12))
            // New words keep the tail in view, unless the user is editing somewhere.
            .onChange(of: segments.live?.text) {
                guard focusedSegment == nil, let id = segments.live?.id else { return }
                log("tick.scrollToTail")
                proxy.scrollTo(id, anchor: .bottom)
            }
        }
        .disabled(isBusy)
        .onReceive(NotificationCenter.default.publisher(for: NSTextView.didChangeSelectionNotification)) { note in
            guard let tv = note.object as? NSTextView,
                  let focused = focusedSegment,
                  let seg = segments.segments.first(where: { $0.id == focused }),
                  tv.string == seg.text else { return }
            let range = tv.selectedRange()
            guard range.length == 0 else {
                skillCaret = nil
                return
            }
            if skillCaret?.segmentID != focused || skillCaret?.offsetUTF16 != range.location {
                skillCaret = (focused, range.location)
                skillAutocompleteDismissed = false
                syncHighlightedSkill()
            }
        }
        .onChange(of: focusedSegment) { _, focused in focusChanged(to: focused) }
        .onChange(of: text) {
            scheduleAutoPick()
            noteDraftText(text)
        }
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
            // While the `/skill` list is open, arrows move, Return/Tab pick, and Esc closes only it.
            .onKeyPress(.downArrow, phases: .down) { _ in
                guard skillSuggestionsOpen else { return .ignored }
                highlightedSkillID = SkillAutocomplete.moveSelection(current: highlightedSkillID, step: 1, in: matchingSkills)
                return .handled
            }
            .onKeyPress(.upArrow, phases: .down) { _ in
                guard skillSuggestionsOpen else { return .ignored }
                highlightedSkillID = SkillAutocomplete.moveSelection(current: highlightedSkillID, step: -1, in: matchingSkills)
                return .handled
            }
            .onKeyPress(.tab, phases: .down) { _ in
                guard skillSuggestionsOpen else { return .ignored }
                pickHighlightedSkill()
                return .handled
            }
            .onKeyPress(.escape, phases: .down) { _ in
                guard skillSuggestionsOpen else { return .ignored }
                dismissSkillSuggestions()
                return .handled
            }
            .onKeyPress(.return, phases: .down) { press in
                if press.modifiers.contains(.command) {
                    commandReturn()
                    return .handled
                }
                if skillSuggestionsOpen, !press.modifiers.contains(.shift) {
                    pickHighlightedSkill()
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
                let caret = SkillAutocomplete.caretUTF16AfterEdit(old: old, new: typed)
                segments.edit(id, to: typed)
                log("field.typed", [
                    "id": String(id), "oldLength": String(old.utf16.count),
                    "newLength": String(typed.utf16.count), "caret": String(caret),
                ])
                skillCaret = (id, caret)
                skillAutocompleteDismissed = false
                syncHighlightedSkill()
            }
        )
    }
    #endif

    #if os(iOS)
    /// The active `/skill` token at the caret in the single text view, or nil when none applies.
    private var activeSkillToken: SkillAutocomplete.Token? {
        guard !skillAutocompleteDismissed,
              !isBusy,
              !skills.isEmpty,
              let caret = iosSkillCaret,
              let token = SkillAutocomplete.token(in: iosPromptText, caretUTF16: caret) else {
            return nil
        }
        return token
    }

    private var matchingSkills: [Skill] {
        guard let token = activeSkillToken else { return [] }
        return SkillAutocomplete.matching(skills, query: token.query)
    }
    #else
    /// The active `/skill` token at the caret in the focused segment, or nil when none applies.
    private var activeSkillToken: (segmentID: Int, token: SkillAutocomplete.Token)? {
        guard !skillAutocompleteDismissed,
              !isBusy,
              !skills.isEmpty,
              let focused = focusedSegment,
              let caret = skillCaret,
              caret.segmentID == focused,
              let seg = segments.segments.first(where: { $0.id == focused }),
              let token = SkillAutocomplete.token(in: seg.text, caretUTF16: caret.offsetUTF16) else {
            return nil
        }
        return (focused, token)
    }

    private var matchingSkills: [Skill] {
        guard let active = activeSkillToken else { return [] }
        return SkillAutocomplete.matching(skills, query: active.token.query)
    }
    #endif

    private var skillSuggestionsOpen: Bool {
        !matchingSkills.isEmpty
    }

    /// Shows the selected app's skills: what is cached at once, then the server's answer, unless
    /// another app was selected meanwhile.
    private func loadSkills() async {
        let key = store.skillsKey(app: selectedApp)
        showSkills(store.cachedSkills(for: key))
        let fetched = await store.skills(for: key)
        guard !Task.isCancelled, key == store.skillsKey(app: selectedApp) else { return }
        showSkills(fetched)
    }

    private func showSkills(_ list: [Skill]) {
        skills = list
        syncHighlightedSkill()
    }

    private func syncHighlightedSkill() {
        let matches = matchingSkills
        guard !matches.isEmpty else {
            highlightedSkillID = nil
            return
        }
        if let current = highlightedSkillID, matches.contains(where: { $0.id == current }) {
            return
        }
        highlightedSkillID = matches.first?.id
    }

    private func dismissSkillSuggestions() {
        skillAutocompleteDismissed = true
        highlightedSkillID = nil
    }

    private func dismissSkillSuggestionsIfOpen() -> Bool {
        guard skillSuggestionsOpen else { return false }
        dismissSkillSuggestions()
        return true
    }

    private func pickHighlightedSkill() {
        let matches = matchingSkills
        guard !matches.isEmpty else { return }
        let chosen = matches.first { $0.id == highlightedSkillID } ?? matches[0]
        pickSkill(chosen)
    }

    /// Replaces the active `/skill` token with `/<name> ` without touching dictation or the live
    /// tail, and keeps the caret immediately after the inserted space.
    private func pickSkill(_ skill: Skill) {
        #if os(iOS)
        guard let token = activeSkillToken else { return }
        let replacement = SkillAutocomplete.replacing(token, in: iosPromptText, with: skill)
        let utf16 = iosPromptText.utf16
        let endOffset = max(0, min(token.rangeUTF16.upperBound, utf16.count))
        let endIdx = utf16.index(utf16.startIndex, offsetBy: endOffset)
        let hasTrailingSpace = endIdx < iosPromptText.endIndex && iosPromptText[endIdx] == " "
        let inserted = hasTrailingSpace ? "/\(skill.name)" : "/\(skill.name) "
        log("field.replace", [
            "reason": "skill",
            "oldLength": String(iosPromptText.utf16.count),
            "newLength": String(replacement.text.utf16.count),
        ])
        highlightedSkillID = nil
        skillAutocompleteDismissed = false
        iosEditor.replaceRange(token.rangeUTF16, with: inserted, caretUTF16: replacement.caretUTF16)
        #else
        guard let active = activeSkillToken,
              let seg = segments.segments.first(where: { $0.id == active.segmentID }) else { return }
        let replacement = SkillAutocomplete.replacing(active.token, in: seg.text, with: skill)
        log("field.replace", [
            "reason": "skill", "id": String(active.segmentID), "oldLength": String(seg.text.utf16.count),
            "newLength": String(replacement.text.utf16.count),
        ])
        segments.edit(active.segmentID, to: replacement.text)
        skillCaret = (active.segmentID, replacement.caretUTF16)
        highlightedSkillID = nil
        skillAutocompleteDismissed = false
        focus(active.segmentID)
        Task { @MainActor in
            await Task.yield()
            if !moveCaret(to: replacement.caretUTF16, expectedText: replacement.text) {
                DispatchQueue.main.async {
                    _ = moveCaret(to: replacement.caretUTF16, expectedText: replacement.text)
                }
            }
        }
        #endif
    }

    #if os(macOS)
    private func moveCaret(to offset: Int, expectedText: String) -> Bool {
        let set = activeTextView.setCaretUTF16(offset, expectedText: expectedText)
        log("field.caret", ["offset": String(offset), "set": String(set)])
        return set
    }
    #endif

    @ViewBuilder
    private var skillSuggestions: some View {
        let matches = matchingSkills
        if !matches.isEmpty {
            let activeID = highlightedSkillID.flatMap { id in matches.contains { $0.id == id } ? id : nil } ?? matches.first?.id
            ScrollViewReader { proxy in
                ScrollView {
                    LazyVStack(alignment: .leading, spacing: 0) {
                        ForEach(matches) { skill in
                            let isSelected = skill.id == activeID
                            Button {
                                pickSkill(skill)
                            } label: {
                                VStack(alignment: .leading, spacing: 2) {
                                    Text("/\(skill.name)")
                                        .font(.subheadline.weight(.semibold))
                                        .foregroundStyle(.primary)
                                        .lineLimit(1)
                                    if !skill.description.isEmpty {
                                        Text(skill.description)
                                            .font(.caption)
                                            .foregroundStyle(.secondary)
                                            .lineLimit(2)
                                    }
                                }
                                .frame(maxWidth: .infinity, alignment: .leading)
                                .padding(.horizontal, 10)
                                .padding(.vertical, 6)
                                .background(
                                    isSelected ? Color.accentColor.opacity(0.16) : .clear,
                                    in: RoundedRectangle(cornerRadius: 6)
                                )
                                .contentShape(.rect)
                            }
                            .buttonStyle(.plain)
                            .id(skill.id)
                        }
                    }
                    .padding(4)
                }
                .frame(maxHeight: 170)
                .background(RoundedRectangle(cornerRadius: 10).fill(.quaternary.opacity(0.5)))
                .clipShape(RoundedRectangle(cornerRadius: 10))
                .onChange(of: activeID) { _, id in
                    if let id { proxy.scrollTo(id) }
                }
            }
        }
    }

    #if os(macOS)
    /// A tap to edit while recording freezes the live tail, so new speech goes into a fresh
    /// field below the text being edited. Tapping the tail itself freezes it even when empty:
    /// the user is about to type there. Empty fields the caret left are dropped.
    private func focusChanged(to focused: Int?) {
        let programmatic = focused != nil && focused == programmaticFocus
        let wasHeld = segments.isHeld
        log("field.focus", ["programmatic": String(programmatic)])
        defer { log("field.focusDone", ["releasedHold": String(wasHeld)]) }
        if let focused, focused == programmaticFocus {
            programmaticFocus = nil
        } else if let focused, segments.isRecording {
            segments.freezeLive(force: focused == segments.live?.id)
        }
        segments.pruneEmpty(keeping: focused)
        segments.release()
        if focused == nil || skillCaret?.segmentID != focused {
            skillCaret = nil
            skillAutocompleteDismissed = false
            highlightedSkillID = nil
        }
    }

    /// Puts the caret in segment `id` without counting it as a tap to edit.
    private func focus(_ id: Int?) {
        guard let id, focusedSegment != id, segments.segments.contains(where: { $0.id == id }) else { return }
        log("field.programmaticFocus", ["to": String(id)])
        programmaticFocus = id
        focusedSegment = id
    }
    #endif

    /// A transcript update, logged by size only: whether it was held or written, and where.
    private func applySpeech(_ transcript: MemaLiveTranscript) {
        #if os(iOS)
        iosEditor.applySpeech(transcript)
        #else
        let held = segments.isHeld
        let before = segments.live?.text
        segments.apply(transcript)
        guard held || segments.live?.text != before else { return }
        log(held ? "speech.held" : "speech.written", ["words": String(transcript.wordCount)])
        #endif
    }

    /// A DevLog record with the box's shape (never its words).
    private func log(_ kind: String, _ extra: [String: String] = [:]) {
        guard DevLog.isEnabled else { return }
        #if os(iOS)
        let fields = iosEditor.logFields().merging(extra) { _, new in new }
        #else
        let fields = segments.logFields(focused: focusedSegment).merging(extra) { _, new in new }
        #endif
        DevLog.event(kind, fields)
    }

    private func projectFeedbackHeader(for target: ProjectFeedbackTarget) -> some View {
        HStack(spacing: 8) {
            Image(systemName: "square.stack.3d.up")
                .foregroundStyle(.secondary)
                .accessibilityHidden(true)
            Text(target.displayTitle)
                .font(.subheadline.weight(.semibold))
                .lineLimit(2)
            Spacer(minLength: 4)
            let app = target.app.trimmingCharacters(in: .whitespacesAndNewlines)
            if !app.isEmpty {
                Text(app)
                    .font(.caption.weight(.medium))
                    .foregroundStyle(.secondary)
                    .padding(.horizontal, 8)
                    .padding(.vertical, 3)
                    .background(.quaternary, in: Capsule())
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }

    private var appMenu: some View {
        HStack(spacing: 8) {
            Text("App").foregroundStyle(.secondary)
            if autoPick.inFlight != nil && !autoPick.manual {
                ProgressView().controlSize(.small)
            }
            Spacer()
            AppDropdown(
                apps: apps,
                selected: selectedApp,
                isOpen: $appPickerOpen,
                onOpen: {
                    #if os(iOS)
                    iosRestoreFocus = iosEditor.isFocused
                    #else
                    restoreFocus = focusedSegment
                    #endif
                },
                onClose: restoreEditorFocus,
                onPick: pickFromDropdown
            )
            .disabled(isBusy)
        }
    }

    /// Closing the dropdown gives the caret back to the editor if it had focus, without
    /// interrupting dictation.
    private func restoreEditorFocus() {
        #if os(iOS)
        let restore = iosRestoreFocus
        iosRestoreFocus = false
        guard restore, !isBusy else { return }
        Task { @MainActor in
            await Task.yield()
            if !appPickerOpen && !isBusy { iosEditor.focus() }
        }
        #else
        let restore = restoreFocus
        restoreFocus = nil
        guard restore != nil, !isBusy else { return }
        Task { @MainActor in
            await Task.yield()
            if !appPickerOpen && !isBusy { focus(restore) }
        }
        #endif
    }

    /// A row tapped in the dropdown.
    private func pickFromDropdown(_ app: String?) {
        if let app { store.rememberNewTaskApp(app) }
        chooseApp(app)
    }

    private func applyAppFolders(_ folders: [String]) {
        apps = folders
        if origin?.showsAppPicker ?? true, autoPick.canApplyDefault {
            selectedApp = VoiceAppAutoPick.initialApp(
                remembered: store.lastNewTaskApp,
                folders: folders,
                followUpApp: origin?.followUpTask?.app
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
            guard images.isConverting else {
                enqueueAndClose(app: app)
                return
            }
            phase = .picking
            sending = Task {
                guard await imagesSettled() else { return }
                enqueueAndClose(app: app)
            }
        }
    }

    /// Asks the picker about the text once it has stayed the same for the debounce interval.
    private func scheduleAutoPick() {
        autoPickWait?.cancel()
        guard origin?.showsAppPicker ?? true, textCanChange, autoPick.shouldAsk(text) else { return }
        autoPickWait = Task {
            try? await Task.sleep(for: VoiceAppAutoPick.debounce)
            guard !Task.isCancelled else { return }
            await autoPickNow()
        }
    }

    private func autoPickNow() async {
        let asked = text
        guard origin?.showsAppPicker ?? true, textCanChange, autoPick.shouldAsk(asked) else { return }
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
        case .paused, .recordError, .chooseApp: .stopped
        default: .unavailable
        }
    }

    private var commandAction: VoiceReturnKey.Action {
        VoiceReturnKey.action(state: commandState, text: text, command: true)
    }

    /// Cmd+Return: the Send button's path in every phase.
    private func commandReturn() {
        switch commandAction {
        case .finishAndSend: send()
        case .send: sendText()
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

    private var isEditorFocused: Bool {
        #if os(iOS)
        iosEditing
        #else
        focusedSegment != nil
        #endif
    }

    /// Plain Return while dictating with no field focused (the sheet opens recording, with no
    /// caret): stops the recording and sends, like the Send button. Off whenever a field has
    /// the caret, so Return reaches the field and its own handling.
    private var unfocusedReturnShortcut: some View {
        Button("Send") { _ = returnPressed() }
            .keyboardShortcut(.return, modifiers: [])
            .disabled(phase != .recording || isEditorFocused
                      || VoiceReturnKey.action(state: .recording, text: text) == .ignore)
            .opacity(0)
            .frame(width: 0, height: 0)
            .accessibilityHidden(true)
    }

    private var takesImages: Bool { origin?.projectFeedbackTarget == nil }

    /// Attaches the clipboard's images without touching the text, the focus or the dictation.
    /// False when the paste is not an image's, so whoever asked pastes as usual.
    private func pasteImages() -> Bool {
        guard takesImages, !isBusy, !submitted, let pasted = Pasteboard.imagesToAttach() else { return false }
        log("images.paste", ["count": String(pasted.count)])
        images.add(pasted)
        return true
    }

    #if os(iOS)
    /// Cmd+V with no field focused (the sheet opens recording, with no caret). Off whenever a
    /// field has the caret, so the paste reaches it; the prompt's own attaches images too.
    private var unfocusedPasteShortcut: some View {
        Button("Paste Image") { _ = pasteImages() }
            .keyboardShortcut("v", modifiers: .command)
            .disabled(!takesImages || isBusy || isEditorFocused || filterFocused || appPickerOpen)
            .opacity(0)
            .frame(width: 0, height: 0)
            .accessibilityHidden(true)
    }
    #endif

    @ViewBuilder
    private var content: some View {
        switch phase {
        case .starting:
            Label("Starting voice input", systemImage: "mic").foregroundStyle(.secondary)
        case .recording, .pausing, .paused, .transcribing, .picking:
            EmptyView()
        case .chooseApp(let reason):
            appChooser(reason: reason)
        case .recordError(let message):
            Label(message, systemImage: "mic.slash")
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
        case .chooseApp:
            recordAgainButton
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
                .focused($filterFocused)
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
        #if os(iOS)
        iosEditor.startRecording()
        #else
        segments.startRecording()
        #endif
        do {
            try await dictation.start(vocabulary: {
                let folders = await store.appFolders()
                applyAppFolders(folders)
                return folders
            }, onTranscript: { applySpeech($0) })
            phase = .recording
        } catch {
            #if os(iOS)
            iosEditor.stopRecording()
            #else
            segments.stopRecording()
            #endif
            phase = .recordError(error.localizedDescription)
        }
    }

    /// Stops the microphone and the stream and merges the last words into the live tail, which
    /// joins the user's text. Throws (leaving what was shown) when the transcript failed.
    private func finishDictation() async throws {
        do {
            let spoken = try await dictation.finishSpoken()
            log("voice.finishing")
            #if os(iOS)
            iosEditor.finishDictation(merging: spoken)
            #else
            segments.finish(merging: spoken)
            #endif
            log("voice.finished")
        } catch {
            #if os(iOS)
            iosEditor.stopRecording()
            #else
            segments.stopRecording()
            #endif
            throw error
        }
    }

    /// Stops listening, keeping everything said, and puts the caret at the end of the text
    /// unless the user is already editing.
    private func pause() {
        guard VoiceListening.toggle(in: listening) == .pause else { return }
        log("voice.pause")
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
            #if os(iOS)
            if !iosEditor.isFocused { iosEditor.focus(atEnd: true) }
            #else
            if focusedSegment == nil { focus(segments.segments.last?.id) }
            #endif
        }
    }

    /// Dictates again below the text, typed edits included.
    private func resume() {
        guard VoiceListening.toggle(in: listening) == .resume else { return }
        log("voice.resume")
        Task { await startRecording() }
    }

    private func cancel() {
        images.close()
        clearDraftIfNeeded()
        sending?.cancel()
        dictation.cancel()
        dismiss()
        onClose?()
    }

    private func send() {
        guard phase == .recording else { return }
        #if os(iOS)
        iosEditor.resignFocus()
        #else
        focusedSegment = nil
        #endif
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
        #if os(iOS)
        iosEditor.resignFocus()
        #else
        focusedSegment = nil
        #endif
        if phase == .paused {
            resetPrompt(to: VoicePrompt.appendingClipboard(clipboard, to: text) ?? text)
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
            resetPrompt(to: VoicePrompt.appendingClipboard(clipboard, to: text) ?? text)
            await submit(text)
        }
    }

    private func resetPrompt(to newText: String) {
        #if os(iOS)
        iosEditor.reset(to: newText)
        #else
        segments.reset(to: newText)
        #endif
    }

    /// A plain New Task or Project Feedback sheet picks up its saved draft, if any, before
    /// recording starts: `startRecording` begins dictation at the end of whatever text is already
    /// there, so new speech is added below it instead of overwriting it.
    private func restoreDraftIfNeeded() {
        images.save = { [draft] in try draft.saveImages($0) }
        images.restore(draft.restoreImages())
        let saved = draft.restore()
        guard !saved.isEmpty else { return }
        resetPrompt(to: saved)
    }

    /// The text changed by typing or dictation: notes it for the throttled draft save.
    private func noteDraftText(_ text: String) {
        draft.note(text)
    }

    /// The send was queued, or the user cancelled: forgets the draft for good.
    private func clearDraftIfNeeded() {
        draft.clear()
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

    private func submit(_ raw: String) async {
        guard !Task.isCancelled else { return }
        let prompt: String
        switch VoicePrompt.validate(raw) {
        case .success(let p): prompt = p
        case .failure(let problem):
            phase = .recordError(problem.localizedDescription)
            return
        }
        if prompt != text { resetPrompt(to: prompt) }
        autoPickWait?.cancel()
        autoPick.invalidate()
        if case .projectFeedback(let target) = composeOrigin {
            enqueueProjectFeedbackAndClose(target: target, userText: prompt)
            return
        }
        guard await imagesSettled() else { return }
        if let app = selectedApp {
            enqueueAndClose(app: app, userText: prompt)
            return
        }
        phase = .picking
        let pick = await store.pickApp(text: prompt)
        guard !Task.isCancelled else { return }
        if let app = pick.app {
            enqueueAndClose(app: app, userText: prompt)
        } else {
            if apps.isEmpty { apps = await store.appFolders() }
            phase = .chooseApp(reason: pick.reason ?? "no app matched")
        }
    }

    /// Waits for images still being converted, so a quick Send takes them along. False when the
    /// sheet was cancelled meanwhile, or when one was unreadable: the sheet then stays, paused,
    /// with the reason under the thumbnails.
    private func imagesSettled() async -> Bool {
        let allReadable = await images.settle()
        guard !Task.isCancelled else { return false }
        if !allReadable { phase = .paused }
        return allReadable
    }

    /// Hands validated project feedback off to the store's background queue, clears the project's
    /// draft, and closes the sheet at once.
    private func enqueueProjectFeedbackAndClose(target: ProjectFeedbackTarget, userText: String) {
        guard !submitted else { return }
        submitted = true
        store.enqueueProjectFeedback(project: target, text: userText)
        clearDraftIfNeeded()
        sending?.cancel()
        dictation.cancel()
        autoPickWait?.cancel()
        dismiss()
        onClose?()
    }

    /// Hands the validated task off to the store's background queue, clears the draft so the
    /// next sheet starts fresh, and closes the sheet or Mac panel at once.
    private func enqueueAndClose(app: String, userText: String? = nil) {
        guard !submitted else { return }
        let raw = userText ?? text
        let validated: String
        switch VoicePrompt.validate(raw) {
        case .success(let p): validated = p
        case .failure(let problem):
            phase = .recordError(problem.localizedDescription)
            return
        }
        submitted = true
        let fullPrompt = composeOrigin?.compose(userText: validated) ?? validated
        let edge: FollowUpEdge? = if case .followUp(let original) = composeOrigin {
            FollowUpContext.dependencyEdge(for: original)
        } else {
            nil
        }
        do {
            try store.enqueueNewTask(
                app: app, prompt: fullPrompt, userText: validated, images: images.ready, followUpEdge: edge)
        } catch {
            submitted = false
            images.report("Couldn't save the images on this device: \(error.localizedDescription)")
            phase = .paused
            return
        }
        images.close()
        clearDraftIfNeeded()
        sending?.cancel()
        dictation.cancel()
        autoPickWait?.cancel()
        dismiss()
        onClose?()
    }
}

/// Bridges Esc from macOS's `KeyablePanel.cancelOperation` to `VoiceTaskSheet` so pressing Esc
/// while the `/skill` list is open closes only the list instead of the whole panel.
@MainActor
final class NewTaskEscapeHandler {
    var dismissIfOpen: (() -> Bool)?
}

#if os(macOS)
/// Holds the active platform text view so picking a `/skill` restores the caret right after the
/// inserted `/name ` without disturbing dictation.
@MainActor
private final class ActiveTextViewBox {
    func setCaretUTF16(_ offset: Int, expectedText: String) -> Bool {
        guard let tv = NSApp.keyWindow?.firstResponder as? NSTextView,
              tv.string == expectedText else { return false }
        let clamped = max(0, min(offset, (tv.string as NSString).length))
        tv.setSelectedRange(NSRange(location: clamped, length: 0))
        return true
    }
}
#endif
