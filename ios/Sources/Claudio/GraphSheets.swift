import SwiftUI
import ClaudioCore

private func graphNodeLabel(for node: GraphNode?, kind: String, id: Int64) -> String {
    if let task = node?.task {
        let title = task.title.trimmingCharacters(in: .whitespacesAndNewlines)
        return title.isEmpty ? "Task #\(task.id)" : "#\(task.id) \(title)"
    }
    if let question = node?.question {
        let header = question.header.trimmingCharacters(in: .whitespacesAndNewlines)
        if !header.isEmpty {
            return "Q#\(question.id) \(header)"
        }
        let snippet = question.question.trimmingCharacters(in: .whitespacesAndNewlines)
        return snippet.isEmpty ? "Question #\(question.id)" : "Q#\(question.id) \(snippet)"
    }
    switch kind {
    case "task": return "Task #\(id)"
    case "question": return "Question #\(id)"
    default: return "\(kind) #\(id)"
    }
}

private struct ErrorSection: View {
    var message: String?

    var body: some View {
        if let message {
            Section {
                Label(message, systemImage: "exclamationmark.triangle.fill")
                    .font(.callout)
                    .foregroundStyle(.red)
            }
        }
    }
}

struct TaskInspectorSheet: View {
    @Environment(InboxStore.self) private var store
    @Environment(\.dismiss) private var dismiss

    var app: String
    var taskID: Int64
    var onStartConnect: @MainActor (Int64) -> Void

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

    private var graph: AppGraph? {
        store.graphs[app]
    }

    private var task: ClaudioTask? {
        graph?.nodes.first(where: { $0.kind == "task" && $0.id == taskID })?.task
    }

    private var nodesByKey: [String: GraphNode] {
        Dictionary(
            (graph?.nodes ?? []).map { ($0.nodeKey, $0) },
            uniquingKeysWith: { _, latest in latest }
        )
    }

    private var incomingEdges: [GraphEdge] {
        (graph?.edges ?? []).filter {
            $0.toKind == "task" && $0.toId == taskID && !$0.isAskedBy
        }
    }

    var body: some View {
        NavigationStack {
            Group {
                if let task {
                    taskForm(for: task)
                } else {
                    ContentUnavailableView("Task not found", systemImage: "exclamationmark.triangle")
                }
            }
            .navigationTitle("Task #\(taskID)")
            #if os(iOS)
            .navigationBarTitleDisplayMode(.inline)
            #endif
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("Done") { dismiss() }
                }
            }
        }
        .onAppear { syncFields() }
        .onChange(of: task) { syncFields() }
    }

    @ViewBuilder
    private func taskForm(for task: ClaudioTask) -> some View {
        let isEditable = task.status == "draft" || task.status == "queued"
        let trimmedTitle = title.trimmingCharacters(in: .whitespacesAndNewlines)
        let trimmedPrompt = prompt.trimmingCharacters(in: .whitespacesAndNewlines)
        let hasChanges = trimmedTitle != task.title || trimmedPrompt != task.prompt
        let canSave = hasChanges && !trimmedPrompt.isEmpty

        Form {
            ErrorSection(message: errorMessage)

            Section("Status") {
                LabeledContent("State") {
                    StatusPill(text: taskStatusLabel(task.displayStatus), color: taskStatusColor(task.displayStatus))
                }
                LabeledContent("App", value: task.app)
                if let orchErr = task.orchestratorError, !orchErr.isEmpty {
                    Label(orchErr, systemImage: "exclamationmark.triangle")
                        .font(.caption)
                        .foregroundStyle(.orange)
                }
            }

            if isEditable {
                Section("Details") {
                    TextField("Title", text: $title)
                        .dictation($title)
                    TextField("Prompt", text: $prompt, axis: .vertical)
                        .lineLimit(3...10)
                        .dictation($prompt)
                    Button(saving ? "Saving…" : "Save") {
                        Task { await saveEdits(for: task) }
                    }
                    .disabled(busy || !canSave)
                }
            } else {
                Section("Details") {
                    if !task.title.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                        Text(task.title)
                            .font(.headline)
                            .textSelection(.enabled)
                    }
                    Text(task.prompt)
                        .font(.body)
                        .textSelection(.enabled)
                }
            }

            statusSections(for: task)
            dependenciesSection(for: task)
            deleteSection(for: task)
        }
    }

    /// Deleting a task whose agent is live also stops it: the runner kills its tmux session.
    private func deleteSection(for task: ClaudioTask) -> some View {
        let hasSession = !(task.tmuxSession ?? "").isEmpty && task.status != "done"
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
                            try await store.deleteTask(task.id, app: app)
                            dismiss()
                        }
                    }
                }
            } message: {
                Text(hasSession
                    ? "This stops the agent and kills its tmux session. Its worktree and branch are kept."
                    : "This removes the task and its dependency links.")
            }
        } footer: {
            if hasSession {
                Text("Stops the agent and kills its tmux session.")
            }
        }
    }

    @ViewBuilder
    private func statusSections(for task: ClaudioTask) -> some View {
        switch task.status {
        case "draft":
            Section("Actions") {
                Button("Approve (Queue)") {
                    Task { await runAction { try await store.updateTask(task.id, app: app, status: "queued") } }
                }
                .disabled(busy)

                Button("Cancel", role: .destructive) {
                    Task { await runAction { try await store.updateTask(task.id, app: app, status: "cancelled") } }
                }
                .disabled(busy)
            }

        case "queued":
            Section("Actions") {
                Button("Move to Draft") {
                    Task { await runAction { try await store.updateTask(task.id, app: app, status: "draft") } }
                }
                .disabled(busy)

                Button("Cancel", role: .destructive) {
                    Task { await runAction { try await store.updateTask(task.id, app: app, status: "cancelled") } }
                }
                .disabled(busy)
            }

        case "running":
            Section("Complete Task") {
                TextField("Summary (optional)", text: $completionSummary, axis: .vertical)
                    .lineLimit(2...5)
                    .dictation($completionSummary)
                Button("Mark Done") {
                    let trimmed = completionSummary.trimmingCharacters(in: .whitespacesAndNewlines)
                    Task {
                        await runAction {
                            try await store.completeTask(task.id, app: app, summary: trimmed.isEmpty ? nil : trimmed)
                        }
                    }
                }
                .disabled(busy)
            }
            metadataSection(for: task)

        case "needs_review":
            Section("Review Details") {
                if let err = task.error, !err.isEmpty {
                    Label(err, systemImage: "xmark.octagon.fill")
                        .font(.callout)
                        .foregroundStyle(.red)
                        .textSelection(.enabled)
                }
                if let branch = task.branch, !branch.isEmpty {
                    LabeledContent("Branch", value: branch)
                }
                if let worktree = task.worktreePath, !worktree.isEmpty {
                    LabeledContent("Worktree", value: worktree)
                }
                if let tmux = task.tmuxSession, !tmux.isEmpty {
                    LabeledContent("tmux", value: tmux)
                }
                OpenInVVTermButton(task: task)
            }
            Section("Actions") {
                Button("Retry Merge (Mark Done)") {
                    Task {
                        await runAction {
                            try await store.completeTask(task.id, app: app, summary: nil)
                        }
                    }
                }
                .disabled(busy)

                Button("Mark Resolved") {
                    Task {
                        await runAction {
                            try await store.updateTask(task.id, app: app, status: "done")
                        }
                    }
                }
                .disabled(busy)
            }

        case "done":
            if let summary = task.summary, !summary.isEmpty {
                Section("Summary") {
                    Text(summary)
                        .textSelection(.enabled)
                }
            }
            metadataSection(for: task)

        default:
            metadataSection(for: task)
        }
    }

    @ViewBuilder
    private func metadataSection(for task: ClaudioTask) -> some View {
        let hasMetadata = !(task.runnerMachine ?? "").isEmpty
            || !(task.branch ?? "").isEmpty
            || !(task.worktreePath ?? "").isEmpty
            || !(task.tmuxSession ?? "").isEmpty
            || !(task.error ?? "").isEmpty

        if hasMetadata {
            Section("Runtime") {
                if let err = task.error, !err.isEmpty {
                    Label(err, systemImage: "exclamationmark.triangle.fill")
                        .font(.caption)
                        .foregroundStyle(.red)
                }
                if let runner = task.runnerMachine, !runner.isEmpty {
                    LabeledContent("Runner", value: runner)
                }
                if let branch = task.branch, !branch.isEmpty {
                    LabeledContent("Branch", value: branch)
                }
                if let worktree = task.worktreePath, !worktree.isEmpty {
                    LabeledContent("Worktree", value: worktree)
                }
                if let tmux = task.tmuxSession, !tmux.isEmpty {
                    LabeledContent("tmux", value: tmux)
                }
                OpenInVVTermButton(task: task)
            }
        }
    }

    private func dependenciesSection(for task: ClaudioTask) -> some View {
        Section("Dependencies") {
            if incomingEdges.isEmpty {
                Text("No dependencies")
                    .foregroundStyle(.secondary)
            } else {
                ForEach(incomingEdges, id: \.edgeKey) { edge in
                    HStack(alignment: .top, spacing: 8) {
                        VStack(alignment: .leading, spacing: 4) {
                            Text(graphNodeLabel(for: nodesByKey[edge.fromKey], kind: edge.fromKind, id: edge.fromId))
                                .font(.subheadline.weight(.medium))

                            HStack(spacing: 6) {
                                StatusPill(
                                    text: edge.source,
                                    color: edge.isOrchestrator ? .purple : .blue
                                )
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
                                    await runAction {
                                        try await store.deleteDependency(edgeID, app: app)
                                    }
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
            try await store.updateTask(
                task.id,
                app: app,
                title: trimmedTitle,
                prompt: trimmedPrompt
            )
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

struct AddTaskSheet: View {
    @Environment(InboxStore.self) private var store
    @Environment(\.dismiss) private var dismiss

    var initialApp: String?

    @State private var app: String
    @State private var title = ""
    @State private var prompt = ""
    @State private var submitting = false
    @State private var errorMessage: String?

    init(initialApp: String? = nil) {
        let trimmed = initialApp?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        self.initialApp = trimmed.isEmpty ? nil : trimmed
        _app = State(initialValue: trimmed)
    }

    private var canSubmit: Bool {
        !app.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
            && !prompt.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
    }

    var body: some View {
        NavigationStack {
            Form {
                ErrorSection(message: errorMessage)

                Section("App") {
                    if let initialApp {
                        LabeledContent("App", value: initialApp)
                    } else {
                        TextField("App name", text: $app)
                            .autocorrectionDisabled()
                            #if os(iOS)
                            .textInputAutocapitalization(.never)
                            #endif
                    }
                }

                Section("Title (optional)") {
                    TextField("Short title", text: $title)
                        .dictation($title)
                }

                Section("Prompt") {
                    TextField("Describe the task", text: $prompt, axis: .vertical)
                        .lineLimit(4...12)
                        .dictation($prompt)
                }
            }
            .navigationTitle("New Task")
            #if os(iOS)
            .navigationBarTitleDisplayMode(.inline)
            #endif
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("Cancel") { dismiss() }
                }
                ToolbarItem(placement: .confirmationAction) {
                    Button(submitting ? "Adding…" : "Add") {
                        Task { await submit() }
                    }
                    .disabled(!canSubmit || submitting)
                }
            }
        }
    }

    private func submit() async {
        let trimmedApp = app.trimmingCharacters(in: .whitespacesAndNewlines)
        let trimmedTitle = title.trimmingCharacters(in: .whitespacesAndNewlines)
        let trimmedPrompt = prompt.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmedApp.isEmpty, !trimmedPrompt.isEmpty else { return }

        submitting = true
        errorMessage = nil
        defer { submitting = false }
        do {
            _ = try await store.createTask(
                app: trimmedApp,
                title: trimmedTitle.isEmpty ? nil : trimmedTitle,
                prompt: trimmedPrompt
            )
            dismiss()
        } catch {
            errorMessage = error.localizedDescription
        }
    }
}

struct EdgeDetailSheet: View {
    @Environment(InboxStore.self) private var store
    @Environment(\.dismiss) private var dismiss

    var app: String
    var positionedEdge: PositionedEdge
    var graph: AppGraph

    @State private var removing = false
    @State private var errorMessage: String?

    private var liveGraph: AppGraph {
        store.graphs[app] ?? graph
    }

    private var nodesByKey: [String: GraphNode] {
        Dictionary(
            liveGraph.nodes.map { ($0.nodeKey, $0) },
            uniquingKeysWith: { _, latest in latest }
        )
    }

    private var edge: GraphEdge {
        positionedEdge.edge
    }

    private var isSatisfied: Bool {
        GraphLayout.isSatisfied(edge: edge, nodesByKey: nodesByKey)
    }

    var body: some View {
        NavigationStack {
            Form {
                ErrorSection(message: errorMessage)

                Section("Dependency") {
                    LabeledContent(
                        "From",
                        value: graphNodeLabel(for: nodesByKey[edge.fromKey], kind: edge.fromKind, id: edge.fromId)
                    )
                    LabeledContent(
                        "To",
                        value: graphNodeLabel(for: nodesByKey[edge.toKey], kind: edge.toKind, id: edge.toId)
                    )
                    LabeledContent("State") {
                        StatusPill(
                            text: isSatisfied ? "Satisfied" : "Blocking",
                            color: isSatisfied ? .green : .orange
                        )
                    }
                    LabeledContent("Source") {
                        StatusPill(
                            text: edge.source,
                            color: edge.isOrchestrator ? .purple : .blue
                        )
                    }
                }

                if let reason = edge.reason, !reason.isEmpty {
                    Section("Reason") {
                        Text(reason)
                    }
                }

                if let edgeID = edge.id {
                    Section {
                        Button(removing ? "Removing…" : "Remove Dependency", role: .destructive) {
                            Task { await remove(edgeID) }
                        }
                        .disabled(removing)
                    }
                }
            }
            .navigationTitle("Dependency")
            #if os(iOS)
            .navigationBarTitleDisplayMode(.inline)
            #endif
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("Done") { dismiss() }
                }
            }
        }
    }

    private func remove(_ edgeID: Int64) async {
        removing = true
        errorMessage = nil
        defer { removing = false }
        do {
            try await store.deleteDependency(edgeID, app: app)
            dismiss()
        } catch {
            errorMessage = error.localizedDescription
        }
    }
}
