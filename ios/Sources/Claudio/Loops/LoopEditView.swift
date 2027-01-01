import ClaudioCore
import SwiftUI

/// Create or edit a recurring loop. Action prompt and Name both carry the dictation microphone.
struct LoopEditView: View {
    enum Mode {
        case create
        case edit(ClaudioLoop)

        var existingLoop: ClaudioLoop? {
            if case .edit(let loop) = self { return loop }
            return nil
        }

        var isNew: Bool { existingLoop == nil }
    }

    var mode: Mode
    var onSaved: (ClaudioLoop) -> Void = { _ in }
    var onDeleted: () -> Void = {}

    @Environment(InboxStore.self) private var store
    @Environment(\.dismiss) private var dismiss

    @State private var form: LoopFormState
    @State private var appFolders: [String] = []
    @State private var appDropdownOpen = false
    @State private var dictatingName = false
    @State private var dictatingPrompt = false
    @State private var saving = false
    @State private var deleting = false
    @State private var confirmingDelete = false
    @State private var saveError: String?

    init(
        mode: Mode,
        onSaved: @escaping (ClaudioLoop) -> Void = { _ in },
        onDeleted: @escaping () -> Void = {}
    ) {
        self.mode = mode
        self.onSaved = onSaved
        self.onDeleted = onDeleted
        if let existing = mode.existingLoop {
            _form = State(initialValue: LoopFormState(loop: existing))
        } else {
            _form = State(initialValue: LoopFormState())
        }
    }

    private var validationErrors: [LoopFormError] {
        LoopFormValidation.validate(form, isNew: mode.isNew)
    }

    private var canSave: Bool {
        !saving && !deleting && !dictatingName && !dictatingPrompt && validationErrors.isEmpty
    }

    private var available: AvailableModels? {
        store.savedAvailableModels.value
    }

    var body: some View {
        NavigationStack {
            Form {
                nameSection
                triggerSection
                promptSection
                runSection
                if let saveError {
                    Section {
                        Text(saveError)
                            .font(.callout)
                            .foregroundStyle(.red)
                    }
                }
                if let existing = mode.existingLoop {
                    Section {
                        Button("Delete Loop", role: .destructive) {
                            confirmingDelete = true
                        }
                        .disabled(saving || deleting)
                        .confirmationDialog(
                            "Delete “\(existing.name)”?",
                            isPresented: $confirmingDelete,
                            titleVisibility: .visible
                        ) {
                            Button("Delete", role: .destructive) {
                                Task { await performDelete(existing) }
                            }
                        } message: {
                            Text("Removes the loop and its history from Loops. Tasks it already created stay in Tasks.")
                        }
                    }
                }
            }
            #if os(macOS)
            .formStyle(.grouped)
            .frame(minWidth: 460, minHeight: 540)
            #endif
            .navigationTitle(mode.isNew ? "New loop" : "Edit loop")
            .interactiveDismissDisabled(saving || deleting)
            #if os(iOS)
            .navigationBarTitleDisplayMode(.inline)
            #endif
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("Cancel") { dismiss() }
                        .disabled(saving || deleting)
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
            .task(id: store.serverURL) {
                if appFolders.isEmpty { appFolders = store.cachedAppFolders }
                async let folders = store.appFolders()
                async let models: AvailableModels? = try? store.availableModels()
                let (loadedFolders, _) = await (folders, models)
                if !Task.isCancelled {
                    appFolders = loadedFolders
                    let known = loadedFolders.isEmpty ? store.apps.map(\.app) : loadedFolders
                    if mode.isNew, form.app.isEmpty, let first = LoopFormValidation.selectableApps(known).first {
                        form.app = first
                    }
                }
            }
        }
    }

    private var nameSection: some View {
        Section("Name") {
            TextField("Loop name", text: $form.name)
                .dictation($form.name, isRecording: $dictatingName)
            if mode.isNew, !form.name.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                if validationErrors.contains(.invalidSlug) {
                    Text(LoopFormError.invalidSlug.errorDescription ?? "")
                        .font(.caption)
                        .foregroundStyle(.red)
                }
            }
        }
    }

    private var triggerSection: some View {
        Section {
            Picker("Type", selection: $form.trigger) {
                ForEach(LoopTrigger.allCases, id: \.self) { kind in
                    Text(kind.title).tag(kind)
                }
            }
            switch form.trigger {
            case .schedule:
                Picker("Repeat", selection: $form.scheduleKind) {
                    ForEach(LoopScheduleKind.allCases, id: \.self) { kind in
                        Text(kind.title).tag(kind)
                    }
                }
                if form.scheduleKind == .weekly {
                    weekdayPicker
                    if validationErrors.contains(.emptyWeekdays) {
                        Text(LoopFormError.emptyWeekdays.errorDescription ?? "")
                            .font(.caption)
                            .foregroundStyle(.red)
                    }
                } else if form.scheduleKind == .monthly {
                    Picker("Day of month", selection: $form.dayOfMonth) {
                        ForEach(1...31, id: \.self) { day in
                            Text("Day \(day)").tag(day)
                        }
                    }
                }
                DatePicker("Time", selection: timeBinding, displayedComponents: .hourAndMinute)
            case .event:
                let displaySlug = mode.existingLoop?.slug ?? form.slugPreview
                LabeledContent("Slug") {
                    HStack(spacing: 6) {
                        Text(displaySlug.isEmpty ? "—" : displaySlug)
                            .font(.body.monospaced())
                            .foregroundStyle(.secondary)
                        if !displaySlug.isEmpty {
                            CopyButton(text: displaySlug, compact: true, name: "slug")
                        }
                    }
                }
                LabeledContent("Placeholders") {
                    if form.placeholders.isEmpty {
                        Text("None")
                            .foregroundStyle(.secondary)
                    } else {
                        Text(form.placeholders.map { "{{\($0)}}" }.joined(separator: ", "))
                            .font(.callout.monospaced())
                            .foregroundStyle(.secondary)
                    }
                }
            }
        } header: {
            Text("Trigger")
        } footer: {
            switch form.trigger {
            case .schedule:
                if form.scheduleKind == .monthly {
                    Text("Months with fewer days use their last day. Times use the server's time zone.")
                } else {
                    Text("Times use the server's time zone.")
                }
            case .event:
                Text("Event senders post to /api/loops/\(mode.existingLoop?.slug ?? (form.slugPreview.isEmpty ? "<slug>" : form.slugPreview))/events. Use {{name}} in the prompt for event variables.")
            }
        }
    }

    private var weekdayPicker: some View {
        let labels = [(0, "Sun"), (1, "Mon"), (2, "Tue"), (3, "Wed"), (4, "Thu"), (5, "Fri"), (6, "Sat")]
        return HStack(spacing: 6) {
            ForEach(labels, id: \.0) { day, title in
                let selected = form.weekdays.contains(day)
                Button {
                    if selected {
                        form.weekdays.remove(day)
                    } else {
                        form.weekdays.insert(day)
                    }
                } label: {
                    Text(title)
                        .font(.caption.weight(.medium))
                        .frame(maxWidth: .infinity)
                        .padding(.vertical, 6)
                        .background(selected ? Color.accentColor : Color.secondary.opacity(0.14), in: RoundedRectangle(cornerRadius: 6))
                        .foregroundStyle(selected ? .white : .primary)
                }
                .buttonStyle(.plain)
            }
        }
        .padding(.vertical, 2)
    }

    private var promptSection: some View {
        Section("Action prompt") {
            TextEditor(text: $form.prompt)
                .frame(minHeight: 160, maxHeight: 320)
                .accessibilityLabel("Action prompt")
                .dictation($form.prompt, isRecording: $dictatingPrompt)
        }
    }

    private var runSection: some View {
        Section {
            LabeledContent("App") {
                AppDropdown(
                    apps: LoopFormValidation.selectableApps(appFolders),
                    selected: form.app.isEmpty ? nil : form.app,
                    offersAutomatic: false,
                    isOpen: $appDropdownOpen
                ) { picked in
                    if let picked { form.app = picked }
                }
                .buttonStyle(.borderless)
            }
            modelField("Model", text: $form.model)
            errorRow(.invalidModel)
            modelField("Model of created tasks", text: $form.taskModel)
            errorRow(.invalidTaskModel)
        } header: {
            Text("Run")
        } footer: {
            Text("Leave a model on Default to keep today's agent and model settings. Setting a model always runs on Claude.")
        }
    }

    @ViewBuilder
    private func errorRow(_ error: LoopFormError) -> some View {
        if validationErrors.contains(error) {
            Text(error.errorDescription ?? "")
                .font(.caption)
                .foregroundStyle(.red)
        }
    }

    @ViewBuilder
    private func modelField(_ label: String, text: Binding<String>) -> some View {
        let claudeModels = available?.claude ?? []
        let claudeLabels = available?.claudeLabels ?? [:]
        if claudeModels.isEmpty {
            LabeledContent(label) {
                TextField("Default", text: text)
                    .multilineTextAlignment(.trailing)
                    .autocorrectionDisabled()
                    #if os(iOS)
                    .textInputAutocapitalization(.never)
                    #endif
            }
        } else {
            let options = ModelPicker.modelOptions(available: claudeModels, labels: claudeLabels, current: text.wrappedValue)
            Picker(label, selection: text) {
                ForEach(options) { option in
                    Text(option.value.isEmpty ? "Default" : option.label).tag(option.value)
                }
            }
        }
    }

    private var timeBinding: Binding<Date> {
        Binding(
            get: {
                var comps = Calendar.current.dateComponents([.year, .month, .day], from: .now)
                comps.hour = form.hour
                comps.minute = form.minute
                return Calendar.current.date(from: comps) ?? .now
            },
            set: { newDate in
                let comps = Calendar.current.dateComponents([.hour, .minute], from: newDate)
                form.hour = comps.hour ?? 9
                form.minute = comps.minute ?? 0
            }
        )
    }

    private func save() async {
        guard canSave else { return }
        saving = true
        saveError = nil
        defer { saving = false }
        do {
            let saved: ClaudioLoop
            if let existing = mode.existingLoop {
                saved = try await store.updateLoop(slug: existing.slug, form.updateRequest())
            } else {
                saved = try await store.createLoop(form.createRequest())
            }
            onSaved(saved)
            dismiss()
        } catch {
            saveError = error.localizedDescription
        }
    }

    private func performDelete(_ existing: ClaudioLoop) async {
        deleting = true
        saveError = nil
        defer { deleting = false }
        do {
            try await store.deleteLoop(slug: existing.slug)
            onDeleted()
            dismiss()
        } catch {
            saveError = error.localizedDescription
        }
    }
}
