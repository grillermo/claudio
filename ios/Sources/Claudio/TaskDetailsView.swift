import SwiftUI
import ClaudioCore

/// The one screen for a single task, wherever it is opened: a sheet over the app graph
/// (TaskDetailsSheet), or pushed in the Inbox (a draft, a task with open questions) and the
/// Completed tab (a done task, a task push). What it shows comes from TaskDetailsLayout,
/// so the context only hides what makes no sense there.
struct TaskDetailsView: View {
    @Environment(InboxStore.self) private var store
    @Environment(\.dismiss) private var dismiss

    var taskID: Int64
    var context: TaskDetailsContext
    /// The task's app when the presenter knows it (the graph), so the task is found in that
    /// graph before the task list has it.
    var app: String? = nil
    /// "Show in app graph": opens the task's app graph with its node in view.
    var onShowInGraph: (GraphFocusTarget) -> Void = { _ in }
    /// Gets the follow-up task created from a done task, once the follow-up sheet has closed.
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
        .navigationTitle(TaskDetails.navigationTitle(for: task, id: taskID))
        #if os(iOS)
        .navigationBarTitleDisplayMode(.inline)
        #endif
        .onAppear { syncFields() }
        .onChange(of: task) { syncFields() }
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
            detailsSection(for: task, editable: layout.isEditable)
            if layout.showsSummary, let summary = task.summary {
                Section("Summary") {
                    Text(summary)
                        .textSelection(.enabled)
                }
            }
            if layout.showsRuntime {
                runtimeSection(for: task, layout: layout)
            }
            actionsSection(for: task, actions: layout.actions)
            dependenciesSection(for: task, showsDependsOn: layout.showsDependsOn)
            if layout.showsShowInGraph, let target = GraphFocusTarget(task: task) {
                Section {
                    Button {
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
            LabeledContent("State") {
                StatusPill(text: taskStatusLabel(task.displayStatus), color: taskStatusColor(task.displayStatus))
            }
            LabeledContent("App", value: task.app)
            LabeledContent("Kind", value: task.taskKind.rawValue)
            ForEach(TaskDetails.times(for: task), id: \.label) { time in
                LabeledContent(time.label) {
                    Text(time.date, format: .relative(presentation: .named))
                }
            }
            if let orchErr = task.orchestratorError, !orchErr.isEmpty {
                Label(orchErr, systemImage: "exclamationmark.triangle")
                    .font(.caption)
                    .foregroundStyle(.orange)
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
                    .dictation($title)
                TextField("Prompt", text: $prompt, axis: .vertical)
                    .lineLimit(3...10)
                    .dictation($prompt)
                Button(saving ? "Saving…" : "Save") {
                    Task { await saveEdits(for: task) }
                }
                .disabled(busy || !hasChanges || trimmedPrompt.isEmpty)
            }
        } else {
            Section("Details") {
                let trimmedTitle = task.title.trimmingCharacters(in: .whitespacesAndNewlines)
                if !trimmedTitle.isEmpty {
                    Text(trimmedTitle)
                        .font(.headline)
                        .textSelection(.enabled)
                }
                if !task.prompt.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                    Text(task.prompt)
                        .font(.body)
                        .textSelection(.enabled)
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
            }
            ForEach(TaskDetails.runtimeRows(for: task), id: \.field) { row in
                if row.field == .tmux {
                    LabeledContent(row.label) {
                        HStack(spacing: 6) {
                            Text(row.value)
                                .font(.callout.monospaced())
                                .textSelection(.enabled)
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
                                    await runAction { try await store.deleteDependency(edgeID, app: task.app) }
                                }
                            }
                            .buttonStyle(.borderless)
                            .font(.caption.weight(.medium))
                            .disabled(busy)
                        }
                    }
                    .padding(.vertical, 2)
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
