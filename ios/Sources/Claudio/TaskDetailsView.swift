import SwiftUI
import ClaudioCore
import os

private let holdLog = Logger(subsystem: "Claudio", category: "TaskHold")

/// The one screen for a single task, wherever it is opened: a sheet over the app graph
/// (TaskDetailsSheet), or pushed in the Inbox (a draft, a task with open questions) and the
/// Completed tab (a done task, a task push). What it shows comes from TaskDetailsLayout,
/// so the context only hides what makes no sense there.
struct TaskDetailsView: View {
    @Environment(InboxStore.self) private var store
    @Environment(\.dismiss) private var dismiss
    @Environment(\.scenePhase) private var scenePhase

    var taskID: Int64
    var context: TaskDetailsContext
    /// The task's app when the presenter knows it (the graph), so the task is found in that
    /// graph before the task list has it.
    var app: String? = nil
    /// "Show in app graph": opens the task's app graph with its node in view.
    var onShowInGraph: (GraphFocusTarget) -> Void = { _ in }
    /// Gets the follow-up or fix task created from this one, once its New Task sheet has closed.
    var onFollowUpCreated: (ClaudioTask) -> Void = { _ in }
    /// Called after the task was deleted and this screen dismissed itself.
    var onDelete: (Int64) -> Void = { _ in }
    /// "Depends on…": starts connect mode on the graph for this task (graph context only).
    var onStartConnect: (Int64) -> Void = { _ in }

    @State private var title = ""
    @State private var prompt = ""
    @State private var lastSyncedTitle = ""
    @State private var lastSyncedPrompt = ""
    @State private var completionSummary = ""
    @State private var loadedTaskID: Int64?
    @State private var busy = false
    @State private var saving = false
    @State private var errorMessage: String?
    @State private var confirmingDelete = false
    /// Which editable field has the keyboard; focusing one starts an edit session.
    @FocusState private var focusedField: EditField?
    /// True from the first focus on the title or prompt until Save, Cancel, leaving the screen
    /// or the app going to the background. The task is held on the server meanwhile.
    @State private var editing = false
    /// Repeats the hold every TaskHold.heartbeatInterval while editing.
    @State private var heartbeat: Task<Void, Never>?
    /// The hold was refused with 409: the task started, so its fields turn read-only.
    @State private var startedWhileOpen = false

    private enum EditField: Hashable {
        case title, prompt
    }

    private var task: ClaudioTask? {
        TaskDetails.task(
            id: taskID,
            tasks: store.tasks,
            graph: app.flatMap { store.graphs[$0] },
            completed: store.completed.tasks
        )
    }

    private var graph: AppGraph? {
        (task?.app ?? app).flatMap { store.graphs[$0] }
    }

    private var questions: [Question] {
        TaskDetails.openQuestions(forTask: taskID, in: store.open)
    }

    var body: some View {
        Group {
            if let task {
                form(for: task)
            } else if !questions.isEmpty {
                // The task list has not caught up yet; its questions can still be answered.
                Form { questionsSection }
            } else {
                ContentUnavailableView("Task not found", systemImage: "exclamationmark.triangle")
            }
        }
        .navigationTitle(TaskDetails.navigationTitle(for: task, id: taskID, projectTitle: task.flatMap(store.projectTitle(for:))))
        #if os(iOS)
        .navigationBarTitleDisplayMode(.inline)
        #endif
        .onAppear { syncFields() }
        .onChange(of: task) { syncFields() }
        .onChange(of: task?.status, initial: true) {
            // A push can open this before the task loads, so mark once it shows as done.
            if let status = task?.status, SeenTasks.shouldMark(status: status) { store.markSeen(taskID) }
        }
        .onChange(of: focusedField) {
            if focusedField != nil { beginEditing() }
        }
        .onChange(of: scenePhase) {
            if scenePhase == .background { endEditing(release: true) }
        }
        .onDisappear { endEditing(release: true) }
        .task(id: task?.app) {
            // Outside the graph its app's graph may not be loaded yet; dependencies come from it.
            guard context == .list, let app = task?.app else { return }
            await store.loadGraphInBackground(app: app)
        }
    }

    @ViewBuilder
    private func form(for task: ClaudioTask) -> some View {
        let layout = TaskDetailsLayout(task: task, context: context)
        Form {
            ErrorSection(message: errorMessage)
            statusSection(for: task)
            if !questions.isEmpty {
                questionsSection
            }
            detailsSection(for: task, editable: layout.isEditable && !startedWhileOpen)
            if layout.showsSummary, let summary = task.summary {
                Section("Summary") {
                    MarkdownTextView(source: summary)
                        .textSelection(.enabled)
                        .copyOnTap(CopyOnTap.text(for: summary, field: .summary, editable: false), linkAware: true)
                }
            }
            if layout.showsRuntime {
                runtimeSection(for: task, layout: layout)
            }
            FixProblemButton(task: task, onCreated: onFollowUpCreated)
            actionsSection(for: task, actions: layout.actions)
            dependenciesSection(for: task, showsDependsOn: layout.showsDependsOn)
            if layout.showsShowInGraph, let target = GraphFocusTarget(task: task) {
                Section {
                    Button {
                        DevLog.event("showInGraph.button", [
                            "task": String(task.id), "app": target.app, "context": String(describing: context),
                            "graph": DevLog.graphState(store, app: target.app),
                        ])
                        onShowInGraph(target)
                    } label: {
                        Label("Show in app graph", systemImage: "point.3.connected.trianglepath.dotted")
                    }
                }
            }
            FollowUpButton(task: task, onCreated: onFollowUpCreated)
            if layout.showsDelete {
                deleteSection(for: task)
            }
        }
    }

    // MARK: Sections

    private func statusSection(for task: ClaudioTask) -> some View {
        Section("Status") {
            let statusText = TaskStatusText.detailsPill(task.displayStatus)
            LabeledContent("State") {
                StatusPill(text: statusText, color: taskStatusColor(task.displayStatus))
            }
            .copyOnTap(CopyOnTap.text(for: statusText, field: .status, editable: false))
            LabeledContent("App") {
                HStack(spacing: 6) {
                    AwaitingOrchestratorTag(task: task)
                    Text(task.app)
                }
            }
                .copyOnTap(CopyOnTap.text(for: task.app, field: .app, editable: false))
            LabeledContent("Kind", value: task.taskKind.rawValue)
                .copyOnTap(CopyOnTap.text(for: task.taskKind.rawValue, field: .kind, editable: false))
            ForEach(TaskDetails.times(for: task), id: \.label) { time in
                LabeledContent(time.label) {
                    Text(time.date, format: .relative(presentation: .named))
                }
                .copyOnTap(CopyOnTap.text(for: time.date))
            }
            if let orchErr = task.orchestratorError, !orchErr.isEmpty {
                Label(orchErr, systemImage: "exclamationmark.triangle")
                    .font(.caption)
                    .foregroundStyle(.orange)
                    .copyOnTap(CopyOnTap.text(for: orchErr, field: .orchestratorError, editable: false))
            }
        }
    }

    private var questionsSection: some View {
        Section("Open questions") {
            ForEach(questions) { q in
                NavigationLink {
                    QuestionDetailView(question: q)
                } label: {
                    QuestionRow(question: q)
                }
            }
        }
    }

    @ViewBuilder
    private func detailsSection(for task: ClaudioTask, editable: Bool) -> some View {
        if editable {
            let trimmedTitle = title.trimmingCharacters(in: .whitespacesAndNewlines)
            let trimmedPrompt = prompt.trimmingCharacters(in: .whitespacesAndNewlines)
            let hasChanges = trimmedTitle != task.title || trimmedPrompt != task.prompt
            Section("Details") {
                TextField("Title", text: $title)
                    .focused($focusedField, equals: .title)
                    .dictation($title)
                TextField("Prompt", text: $prompt, axis: .vertical)
                    .lineLimit(3...10)
                    .focused($focusedField, equals: .prompt)
                    .dictation($prompt)
                HStack {
                    Button(saving ? "Saving…" : "Save") {
                        Task { await saveEdits(for: task) }
                    }
                    .disabled(busy || !hasChanges || trimmedPrompt.isEmpty)
                    if editing {
                        Spacer()
                        Button("Cancel", role: .cancel) { cancelEdits(for: task) }
                            .disabled(busy)
                    }
                }
                .buttonStyle(.borderless)
            }
        } else {
            Section("Details") {
                if startedWhileOpen {
                    Label(TaskHold.alreadyStartedNotice, systemImage: "lock.fill")
                        .font(.callout)
                        .foregroundStyle(.orange)
                }
                let trimmedTitle = task.title.trimmingCharacters(in: .whitespacesAndNewlines)
                if !trimmedTitle.isEmpty {
                    Text(trimmedTitle)
                        .font(.headline)
                        .textSelection(.enabled)
                        .copyOnTap(CopyOnTap.text(for: trimmedTitle, field: .title, editable: editable))
                }
                if !task.prompt.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                    MarkdownTextView(source: task.prompt, font: .body)
                        .textSelection(.enabled)
                        .copyOnTap(CopyOnTap.text(for: task.prompt, field: .prompt, editable: editable), linkAware: true)
                }
            }
        }
    }

    private func runtimeSection(for task: ClaudioTask, layout: TaskDetailsLayout) -> some View {
        Section(layout.runtimeTitle) {
            if let err = task.error, !err.isEmpty {
                Label(err, systemImage: "xmark.octagon.fill")
                    .font(.callout)
                    .foregroundStyle(.red)
                    .textSelection(.enabled)
                    .copyOnTap(CopyOnTap.text(for: err, field: .error, editable: false))
            }
            ForEach(TaskDetails.runtimeRows(for: task), id: \.field) { row in
                if row.field == .tmux {
                    LabeledContent(row.label) {
                        HStack(spacing: 6) {
                            Text(row.value)
                                .font(.callout.monospaced())
                                .textSelection(.enabled)
                                .copyOnTap(CopyOnTap.text(for: row.value, field: .tmux, editable: false))
                            Button {
                                copySessionName(row.value)
                            } label: {
                                Image(systemName: "doc.on.doc")
                            }
                            .buttonStyle(.borderless)
                            .accessibilityLabel("Copy session name")
                        }
                    }
                } else {
                    LabeledContent(row.label, value: row.value)
                        .copyOnTap(CopyOnTap.text(for: row.value, field: CopyOnTap.field(for: row.field), editable: false))
                }
            }
            if layout.showsOpenInVVTerm {
                OpenInVVTermButton(task: task)
            }
        }
    }

    @ViewBuilder
    private func actionsSection(for task: ClaudioTask, actions: [TaskDetailsAction]) -> some View {
        if actions.contains(.markDone) {
            Section("Complete Task") {
                TextField("Summary (optional)", text: $completionSummary, axis: .vertical)
                    .lineLimit(2...5)
                    .dictation($completionSummary)
                Button("Mark Done") {
                    let trimmed = completionSummary.trimmingCharacters(in: .whitespacesAndNewlines)
                    Task {
                        await runAction {
                            try await store.completeTask(task.id, app: task.app, summary: trimmed.isEmpty ? nil : trimmed)
                        }
                    }
                }
                .disabled(busy)
            }
        }
        let buttons = actions.filter { $0 != .markDone }
        if !buttons.isEmpty {
            Section("Actions") {
                ForEach(buttons, id: \.self) { action in
                    actionButton(action, for: task)
                }
            }
        }
    }

    private func actionButton(_ action: TaskDetailsAction, for task: ClaudioTask) -> some View {
        let (label, role): (String, ButtonRole?) = switch action {
        case .approve: ("Approve (Queue)", nil)
        case .moveToDraft: ("Move to Draft", nil)
        case .cancel: ("Cancel", .destructive)
        case .markDone: ("Mark Done", nil)
        case .retryMerge: ("Retry Merge (Mark Done)", nil)
        case .markResolved: ("Mark Resolved", nil)
        }
        return Button(label, role: role) {
            Task {
                await runAction {
                    switch action {
                    case .approve: try await store.updateTask(task.id, app: task.app, status: "queued")
                    case .moveToDraft: try await store.updateTask(task.id, app: task.app, status: "draft")
                    case .cancel: try await store.updateTask(task.id, app: task.app, status: "cancelled")
                    case .markDone, .retryMerge: try await store.completeTask(task.id, app: task.app, summary: nil)
                    case .markResolved: try await store.updateTask(task.id, app: task.app, status: "done")
                    }
                    // The status change ended the hold on the server; stop refreshing it.
                    endEditing(release: false)
                }
            }
        }
        .disabled(busy)
    }

    private func dependenciesSection(for task: ClaudioTask, showsDependsOn: Bool) -> some View {
        let edges = TaskDetails.dependencies(ofTask: task.id, in: graph)
        let nodesByKey = Dictionary(
            (graph?.nodes ?? []).map { ($0.nodeKey, $0) },
            uniquingKeysWith: { _, latest in latest }
        )
        return Section("Dependencies") {
            if edges.isEmpty {
                Text(graph == nil ? "Loading…" : "No dependencies")
                    .foregroundStyle(.secondary)
            } else {
                ForEach(edges, id: \.edgeKey) { edge in
                    if let dependencyID = TaskDetails.dependencyTaskID(for: edge) {
                        // The same screen pushed on whichever stack shows this one (Inbox,
                        // Completed or the graph sheet), so Back returns to this task.
                        NavigationLink {
                            TaskDetailsView(
                                taskID: dependencyID,
                                context: context,
                                app: task.app,
                                onShowInGraph: onShowInGraph,
                                onFollowUpCreated: onFollowUpCreated,
                                onDelete: onDelete,
                                onStartConnect: onStartConnect
                            )
                        } label: {
                            dependencyRow(edge, nodesByKey: nodesByKey, app: task.app)
                        }
                    } else {
                        dependencyRow(edge, nodesByKey: nodesByKey, app: task.app)
                    }
                }
            }
            if showsDependsOn {
                Button {
                    let id = task.id
                    dismiss()
                    onStartConnect(id)
                } label: {
                    Label("Depends on…", systemImage: "link.badge.plus")
                        .font(.body.weight(.semibold))
                }
                .disabled(busy)
            }
        }
    }

    /// A dependency's label, source and reason, with Remove as its own borderless button so a
    /// tap on it never opens the row's task.
    private func dependencyRow(_ edge: GraphEdge, nodesByKey: [String: GraphNode], app: String) -> some View {
        HStack(alignment: .top, spacing: 8) {
            VStack(alignment: .leading, spacing: 4) {
                Text(graphNodeLabel(for: nodesByKey[edge.fromKey], kind: edge.fromKind, id: edge.fromId))
                    .font(.subheadline.weight(.medium))
                HStack(spacing: 6) {
                    StatusPill(text: edge.source, color: edge.isOrchestrator ? .purple : .blue)
                    if let reason = edge.reason, !reason.isEmpty {
                        Text(reason)
                            .font(.caption)
                            .foregroundStyle(.secondary)
                    }
                }
            }
            Spacer(minLength: 4)
            if let edgeID = edge.id {
                Button("Remove", role: .destructive) {
                    Task {
                        await runAction { try await store.deleteDependency(edgeID, app: app) }
                    }
                }
                .buttonStyle(.borderless)
                .font(.caption.weight(.medium))
                .disabled(busy)
            }
        }
        .padding(.vertical, 2)
    }

    private func deleteSection(for task: ClaudioTask) -> some View {
        let stopsAgent = TaskDetails.deleteStopsAgent(task)
        return Section {
            Button("Delete Task", role: .destructive) {
                confirmingDelete = true
            }
            .disabled(busy)
            .confirmationDialog(
                "Delete task #\(task.id)?",
                isPresented: $confirmingDelete,
                titleVisibility: .visible
            ) {
                Button("Delete", role: .destructive) {
                    Task {
                        await runAction {
                            try await store.deleteTask(task.id, app: task.app)
                            endEditing(release: false)
                            dismiss()
                            onDelete(task.id)
                        }
                    }
                }
            } message: {
                Text(stopsAgent
                    ? "This stops the agent and kills its tmux session. Its worktree and branch are kept."
                    : "This removes the task and its dependency links.")
            }
        } footer: {
            if stopsAgent {
                Text("Stops the agent and kills its tmux session.")
            }
        }
    }

    // MARK: Editing

    private func syncFields() {
        guard let task else { return }
        if loadedTaskID != task.id {
            title = task.title
            prompt = task.prompt
            lastSyncedTitle = task.title
            lastSyncedPrompt = task.prompt
            completionSummary = ""
            errorMessage = nil
            if loadedTaskID != nil { endEditing(release: true) }
            startedWhileOpen = false
            loadedTaskID = task.id
            return
        }
        // Sync external updates only when the user has not edited locally.
        if title == lastSyncedTitle && prompt == lastSyncedPrompt {
            title = task.title
            prompt = task.prompt
            lastSyncedTitle = task.title
            lastSyncedPrompt = task.prompt
        }
    }

    private func saveEdits(for task: ClaudioTask) async {
        let trimmedTitle = title.trimmingCharacters(in: .whitespacesAndNewlines)
        let trimmedPrompt = prompt.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmedPrompt.isEmpty else { return }
        saving = true
        defer { saving = false }
        await runAction {
            try await store.updateTask(task.id, app: task.app, title: trimmedTitle, prompt: trimmedPrompt)
            title = trimmedTitle
            prompt = trimmedPrompt
            lastSyncedTitle = trimmedTitle
            lastSyncedPrompt = trimmedPrompt
            endEditing(release: true)
        }
    }

    /// Cancel: drops the local edits and ends the edit session.
    private func cancelEdits(for task: ClaudioTask) {
        title = task.title
        prompt = task.prompt
        lastSyncedTitle = task.title
        lastSyncedPrompt = task.prompt
        endEditing(release: true)
    }

    // MARK: Hold while editing

    /// Starts an edit session on the first focus: holds the task on the server so the
    /// orchestrator and runner leave it alone, and refreshes the hold until editing ends.
    /// Hold failures never block editing; they are only logged.
    private func beginEditing() {
        guard !editing, !startedWhileOpen, let task, TaskHold.canHold(status: task.status) else { return }
        editing = true
        let id = task.id
        heartbeat?.cancel()
        heartbeat = Task {
            while !Task.isCancelled {
                guard await hold(id) else { return }
                try? await Task.sleep(for: .seconds(TaskHold.heartbeatInterval))
            }
        }
    }

    /// One hold call. Returns false when the task already started (409), which ends the
    /// session and turns the fields read-only.
    private func hold(_ id: Int64) async -> Bool {
        do {
            try await store.holdTask(id)
            return true
        } catch let error as APIError where TaskHold.isAlreadyStarted(httpStatus: error.statusCode) {
            guard !Task.isCancelled else { return false }
            holdLog.info("task \(id) already started; editing locked")
            startedWhileOpen = true
            endEditing(release: false)
            return false
        } catch {
            if !(error is CancellationError) {
                holdLog.error("hold task \(id) failed: \(error.localizedDescription)")
            }
            return true
        }
    }

    /// Ends the edit session: stops the heartbeat and, when `release`, lets the task go back
    /// to its previous status. A failed release is only logged; the lease lapses by itself.
    private func endEditing(release: Bool) {
        heartbeat?.cancel()
        heartbeat = nil
        guard editing else { return }
        editing = false
        focusedField = nil
        guard release, let id = loadedTaskID else { return }
        Task {
            do {
                try await store.releaseTask(id)
            } catch {
                holdLog.error("release task \(id) failed: \(error.localizedDescription)")
            }
        }
    }

    private func runAction(_ operation: () async throws -> Void) async {
        busy = true
        errorMessage = nil
        defer { busy = false }
        do {
            try await operation()
        } catch {
            errorMessage = error.localizedDescription
        }
    }
}

/// TaskDetailsView as a sheet over the app graph: its own navigation stack and a Done button.
struct TaskDetailsSheet: View {
    @Environment(\.dismiss) private var dismiss

    var app: String
    var taskID: Int64
    var onFollowUpCreated: (ClaudioTask) -> Void
    var onDelete: (Int64) -> Void
    var onStartConnect: (Int64) -> Void

    var body: some View {
        NavigationStack {
            TaskDetailsView(
                taskID: taskID,
                context: .appGraph,
                app: app,
                onFollowUpCreated: onFollowUpCreated,
                onDelete: onDelete,
                onStartConnect: onStartConnect
            )
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("Done") { dismiss() }
                }
            }
        }
    }
}
