import ClaudioCore
import SwiftUI

/// One loop's settings, action prompt, Run now control, and run history (newest first). No usage numbers here.
struct LoopDetailView: View {
    var slug: String
    var onOpenTask: (Int64) -> Void
    var onDeleted: () -> Void

    @Environment(InboxStore.self) private var store
    @State private var detail: LoopDetail?
    @State private var loadError: String?
    @State private var showingEdit = false
    @State private var editingPromptLoop: ClaudioLoop?
    @State private var promptExpanded = false
    @State private var showingRunSheet = false
    @State private var runningNow = false
    @State private var togglingEnabled = false
    @State private var startingRunIDs: Set<Int64> = []
    @State private var creatingAnywayIDs: Set<Int64> = []
    /// Bumped when a task shown here changes status.
    @State private var taskChanges = 0
    /// `onDeleted` was called; it is called once.
    @State private var closed = false
    @State private var visible = false

    private struct ReloadKey: Equatable {
        var slug: String
        var updates: Int
        var taskChanges: Int
        var connected: Bool
        var server: URL
    }

    private var loop: ClaudioLoop? {
        store.loop(slug: slug) ?? detail?.loop
    }

    private var claudeLabels: [String: String] {
        store.savedAvailableModels.value?.claudeLabels ?? [:]
    }

    var body: some View {
        Group {
            if let loop {
                list(for: loop)
            } else if let loadError {
                ContentUnavailableView {
                    Label("Couldn't load loop", systemImage: "exclamationmark.triangle")
                } description: {
                    Text(loadError)
                } actions: {
                    Button("Retry") { Task { await reload() } }
                }
            } else {
                ProgressView()
            }
        }
        .navigationTitle(loop?.name ?? slug)
        #if os(iOS)
        .statusToolbar {
            if loop != nil {
                Button("Edit") { showingEdit = true }
            }
        }
        #else
        .toolbar {
            if loop != nil {
                ToolbarItem(placement: .primaryAction) {
                    Button("Edit") { showingEdit = true }
                }
            }
        }
        #endif
        .task(id: ReloadKey(
            slug: slug,
            updates: store.loopUpdates[slug, default: 0],
            taskChanges: taskChanges,
            connected: store.connected,
            server: store.serverURL
        )) {
            await reload()
        }
        // Apart from the runs, which must not wait for the model names.
        .task(id: store.serverURL) {
            if store.savedAvailableModels.value == nil {
                _ = try? await store.availableModels()
            }
        }
        .onAppear { visible = true }
        .onDisappear { visible = false }
        .onChange(of: slug) { promptExpanded = false }
        // By id: a deleted loop's slug can be taken by a new one.
        .onChange(of: store.loop(slug: slug)?.id) { old, new in
            if let old, old != new { close() }
        }
        .onChange(of: LoopTaskWatch.statuses(of: detail?.runs ?? [], in: store.tasks)) { old, new in
            if LoopTaskWatch.changed(from: old, to: new) { taskChanges += 1 }
        }
        .sheet(isPresented: $showingEdit) {
            if let loop {
                LoopEditView(
                    mode: .edit(loop),
                    onDeleted: { close() }
                )
                .environment(store)
            }
        }
        .sheet(item: $editingPromptLoop) { target in
            LoopPromptEditView(loop: target) { saved in
                detail?.loop = saved
            }
            .environment(store)
        }
        .sheet(isPresented: $showingRunSheet) {
            if let loop {
                RunLoopNowSheet(loop: loop) { req in
                    try await performRunNow(loop: loop, request: req)
                }
                .environment(store)
            }
        }
    }

    private func list(for loop: ClaudioLoop) -> some View {
        List {
            settingsSection(for: loop)
            promptSection(for: loop)
            runNowSection(for: loop)
            runsSection(for: loop)
        }
        .refreshable { await reload() }
    }

    private func promptSection(for loop: ClaudioLoop) -> some View {
        let isLong = LoopPromptDisplay.shouldCollapse(loop.prompt)
        let isBlank = loop.prompt.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
        return Section {
            if isBlank {
                Text("No prompt")
                    .foregroundStyle(.secondary)
            } else if isLong && !promptExpanded {
                Text(LoopPromptDisplay.collapsedPreview(for: loop.prompt))
                    .font(.body)
                    .lineLimit(LoopPromptDisplay.collapsedLineLimit)
                    .textSelection(.enabled)
            } else {
                SelectableMarkdownView(source: loop.prompt)
            }

            if isLong {
                Button {
                    withAnimation {
                        promptExpanded.toggle()
                    }
                } label: {
                    Label(
                        promptExpanded ? "Show less" : "Show full prompt",
                        systemImage: promptExpanded ? "chevron.up" : "chevron.down"
                    )
                    .font(.subheadline)
                }
            }

            Button {
                editingPromptLoop = loop
            } label: {
                Label("Edit prompt", systemImage: "pencil")
            }
        } header: {
            CopyableSectionHeader("Prompt", copyText: loop.prompt, name: "prompt")
        }
    }

    private func settingsSection(for loop: ClaudioLoop) -> some View {
        Section {
            Toggle("On", isOn: enabledBinding(for: loop))
                .disabled(togglingEnabled)
            LabeledContent("Trigger", value: LoopDisplay.triggerSummary(for: loop))
            if loop.trigger == .event {
                LabeledContent("Slug") {
                    HStack(spacing: 6) {
                        Text(loop.slug)
                            .font(.body.monospaced())
                            .foregroundStyle(.secondary)
                        CopyButton(text: loop.slug, compact: true, name: "slug")
                    }
                }
                if !loop.placeholders.isEmpty {
                    LabeledContent("Placeholders", value: loop.placeholders.map { "{{\($0)}}" }.joined(separator: ", "))
                }
            }
            LabeledContent("Runs in", value: loop.app)
            LabeledContent("Model", value: LoopDisplay.modelLabel(loop.model, availableLabels: claudeLabels))
            if !loop.taskModel.isEmpty {
                LabeledContent("Model of created tasks", value: LoopDisplay.modelLabel(loop.taskModel, availableLabels: claudeLabels))
            }
            if loop.trigger == .schedule {
                LabeledContent("Next run", value: LoopDisplay.nextRunDetailLabel(for: loop))
            }
        }
    }

    private func runNowSection(for loop: ClaudioLoop) -> some View {
        Section {
            let openRun = loop.openRun
            Button {
                if RunNowForm.placeholders(for: loop).isEmpty {
                    Task {
                        do {
                            try await performRunNow(loop: loop, request: RunLoopRequest())
                        } catch {
                            store.notice = error.localizedDescription
                        }
                    }
                } else {
                    showingRunSheet = true
                }
            } label: {
                HStack {
                    Spacer()
                    if runningNow {
                        ProgressView().controlSize(.small)
                    } else {
                        Text("Run now").fontWeight(.semibold)
                    }
                    Spacer()
                }
                .padding(.vertical, 4)
            }
            .buttonStyle(.borderedProminent)
            .disabled(openRun != nil || runningNow)
            .listRowInsets(EdgeInsets(top: 6, leading: 16, bottom: 6, trailing: 16))
            .listRowBackground(Color.clear)

            if let openRun, let openTaskID = openRun.taskId {
                Button {
                    onOpenTask(openTaskID)
                } label: {
                    HStack {
                        Label("A run is open now — open task #\(openTaskID)", systemImage: "arrow.up.right.square")
                            .font(.subheadline)
                        Spacer()
                        Image(systemName: "chevron.right")
                            .font(.caption)
                            .foregroundStyle(.secondary)
                    }
                }
            }
        }
    }

    private func runsSection(for loop: ClaudioLoop) -> some View {
        let runs = detail?.runs ?? []
        return Section("Runs") {
            // Also above runs already shown, which a failed refresh leaves out of date.
            if let loadError {
                Text(loadError)
                    .foregroundStyle(.red)
                Button("Retry") { Task { await reload() } }
            }
            if detail == nil {
                if loadError == nil {
                    Text("Loading runs…")
                        .foregroundStyle(.secondary)
                }
            } else if runs.isEmpty {
                Text("No runs yet")
                    .foregroundStyle(.secondary)
            } else {
                ForEach(runs) { run in
                    runRow(run, loop: loop)
                }
            }
        }
    }

    private func runRow(_ run: LoopRun, loop: ClaudioLoop) -> some View {
        let statusPill = LoopDisplay.runStatusPill(run)
        return VStack(alignment: .leading, spacing: 6) {
            // Tapping the run header/summary opens the run's own task when one exists.
            Group {
                if let taskID = run.taskId {
                    Button {
                        onOpenTask(taskID)
                    } label: {
                        runHeaderContent(run, showsChevron: true)
                    }
                    .buttonStyle(.plain)
                } else {
                    runHeaderContent(run, showsChevron: false)
                }
            }

            if !run.tasks.isEmpty || statusPill != nil {
                PillFlowLayout(spacing: 6) {
                    ForEach(run.tasks) { runTask in
                        Button {
                            onOpenTask(runTask.taskId)
                        } label: {
                            LoopBadgeView(badge: LoopDisplay.taskPill(runTask))
                        }
                        .buttonStyle(.plain)
                    }
                    if let statusPill {
                        LoopBadgeView(badge: statusPill)
                    }
                }
            }

            if !run.skippedTasks.isEmpty {
                ForEach(run.skippedTasks) { skipped in
                    skippedTaskRow(skipped)
                }
            }

            if LoopDisplay.canStartPausedRun(run), loop.openRun == nil {
                Button {
                    Task { await startPausedRun(run, loop: loop) }
                } label: {
                    if startingRunIDs.contains(run.id) {
                        ProgressView().controlSize(.small)
                    } else {
                        Label("Start run", systemImage: "play.fill")
                            .font(.caption.weight(.medium))
                    }
                }
                .buttonStyle(.bordered)
                .controlSize(.small)
                .disabled(startingRunIDs.contains(run.id) || runningNow)
            }
        }
        .padding(.vertical, 3)
    }

    private func runHeaderContent(_ run: LoopRun, showsChevron: Bool) -> some View {
        VStack(alignment: .leading, spacing: 3) {
            HStack {
                Text(LoopDisplay.runTitle(run))
                    .font(.body.weight(.medium))
                    .foregroundStyle(.primary)
                Spacer(minLength: 8)
                if showsChevron {
                    Image(systemName: "chevron.right")
                        .font(.caption.weight(.semibold))
                        .foregroundStyle(.tertiary)
                }
            }
            if let subtitle = LoopDisplay.runSubtitle(run) {
                Text(subtitle)
                    .font(.subheadline)
                    .foregroundStyle(.secondary)
                    .lineLimit(2)
            }
        }
        .contentShape(Rectangle())
    }

    private func skippedTaskRow(_ skipped: LoopSkippedTask) -> some View {
        let busy = creatingAnywayIDs.contains(skipped.id)
        return HStack(alignment: .center, spacing: 8) {
            VStack(alignment: .leading, spacing: 2) {
                Text(skipped.title.isEmpty ? skipped.subject : skipped.title)
                    .font(.caption.weight(.medium))
                HStack(spacing: 4) {
                    Text("Already tried")
                        .font(.caption2)
                        .foregroundStyle(.secondary)
                    if let prior = skipped.priorTaskId {
                        Button("#\(prior)") { onOpenTask(prior) }
                            .font(.caption2)
                            .buttonStyle(.plain)
                            .foregroundStyle(.blue)
                    }
                }
            }
            Spacer(minLength: 8)
            Button {
                Task { await createAnyway(skipped) }
            } label: {
                if busy {
                    ProgressView().controlSize(.small)
                } else {
                    Text("Create anyway")
                        .font(.caption.weight(.medium))
                }
            }
            .buttonStyle(.bordered)
            .controlSize(.small)
            .disabled(busy)
        }
        .padding(8)
        .background(.secondary.opacity(0.08), in: RoundedRectangle(cornerRadius: 8))
    }

    private func enabledBinding(for loop: ClaudioLoop) -> Binding<Bool> {
        Binding(
            get: { loop.enabled },
            set: { newValue in
                guard newValue != loop.enabled, !togglingEnabled else { return }
                togglingEnabled = true
                Task {
                    defer { togglingEnabled = false }
                    do {
                        try await store.toggleLoopEnabled(loop, enabled: newValue)
                    } catch {
                        store.notice = "Couldn't update \(loop.name): \(error.localizedDescription)"
                    }
                }
            }
        )
    }

    private func reload() async {
        do {
            detail = try await store.loadLoopDetail(slug: slug)
            loadError = nil
        } catch let error as APIError where error.statusCode == 404 {
            close()
        } catch is CancellationError {
            return
        } catch let urlError as URLError where urlError.code == .cancelled {
            return
        } catch {
            loadError = error.localizedDescription
        }
    }

    private func close() {
        guard !closed else { return }
        closed = true
        onDeleted()
    }

    private func performRunNow(loop: ClaudioLoop, request: RunLoopRequest) async throws {
        runningNow = true
        defer { runningNow = false }
        switch try await store.runLoopNow(slug: loop.slug, request: request) {
        case .started:
            break
        case .alreadyOpen(let conflict):
            if let taskID = conflict.openTaskId {
                store.notice = "A run is already open (task #\(taskID))."
            } else {
                store.notice = conflict.error
            }
        }
    }

    private func startPausedRun(_ run: LoopRun, loop: ClaudioLoop) async {
        guard startingRunIDs.insert(run.id).inserted else { return }
        defer { startingRunIDs.remove(run.id) }
        let request = RunLoopRequest(
            vars: run.vars.isEmpty ? nil : run.vars,
            subject: run.subject.isEmpty ? nil : run.subject
        )
        do {
            try await performRunNow(loop: loop, request: request)
        } catch {
            store.notice = error.localizedDescription
        }
    }

    private func createAnyway(_ skipped: LoopSkippedTask) async {
        guard creatingAnywayIDs.insert(skipped.id).inserted else { return }
        defer { creatingAnywayIDs.remove(skipped.id) }
        do {
            let response = try await store.createLoopTaskAnyway(slug: slug, skippedID: skipped.id)
            // The user may have left while the request ran.
            if visible, let taskID = response.taskId {
                onOpenTask(taskID)
            }
        } catch {
            store.notice = error.localizedDescription
        }
    }
}
