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
    /// "Show in Graph": opens the app graph on this task's own graph, its node in view.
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
    @State private var loadedTaskID: Int64?
    @State private var busy = false
    @State private var saving = false
    @State private var errorMessage: String?
    /// The task as it was when Delete was asked for, until the user answers.
    @State private var deletingTask: ClaudioTask?
    /// The action waiting for the user's confirmation.
    @State private var confirming: PendingAction?
    @State private var showingFollowUp = false
    /// Names this editor's hold on the server.
    @State private var holder = UUID().uuidString
    /// Which editable field has the keyboard; focusing one starts an edit session.
    @FocusState private var focusedField: EditField?
    /// A field's mic is recording into it; the field gives up its focus meanwhile.
    @State private var dictatingTitle = false
    @State private var dictatingPrompt = false
    /// The floating action bar's height with its padding, reserved below the last row.
    @State private var floatingBarHeight: CGFloat = 66
    /// True from the first focus on the title or prompt until Save, Cancel, leaving the screen
    /// or the app going to the background. The task is held on the server meanwhile.
    @State private var editing = false
    /// Repeats the hold every TaskHold.heartbeatInterval while editing.
    @State private var heartbeat: Task<Void, Never>?
    /// The hold was refused with 409: the task started, so its fields turn read-only.
    @State private var startedWhileOpen = false
    /// The server's message when it refused the hold.
    @State private var lockedMessage: String?

    /// An action and the task as it was when the user picked it, so that the server refuses
    /// the answer when the task changed while the dialog was open.
    private struct PendingAction {
        var action: TaskAction
        var task: ClaudioTask
    }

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

    private var graphApp: String? { task?.app ?? app }

    private var graph: AppGraph? {
        graphApp.flatMap { store.graphs[$0] }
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
        .statusToolbar()
        .unsentInput(busy || title != lastSyncedTitle || prompt != lastSyncedPrompt)
        .onAppear { syncFields() }
        .onChange(of: task) { syncFields() }
        .onChange(of: task?.actions) {
            // Kept, the question would reopen by itself once the action is offered again.
            if let pending = confirming, task?.actions.contains(pending.action) != true { confirming = nil }
        }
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
        #if os(macOS)
        .focusedSceneValue(\.focusedTask, menuActions)
        #endif
        .task(id: graphApp) {
            // Outside the graph its app's graph may not be loaded yet; dependencies come from it.
            guard context == .list, let app = graphApp else { return }
            await store.loadGraphInBackground(app: app)
        }
        .watchesGraph(of: context == .list ? graphApp : nil, in: store)
    }

    @ViewBuilder
    private func form(for task: ClaudioTask) -> some View {
        let layout = TaskDetailsLayout(task: task, context: context)
        let graphTarget = layout.showsShowInGraph ? GraphFocusTarget(task: task) : nil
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
                    CopyChips(source: summary, all: summary)
                }
            }
            if layout.showsRuntime {
                runtimeSection(for: task, layout: layout)
            }
            FixProblemButton(task: task, onCreated: onFollowUpCreated)
            actionsSection(for: task, actions: layout.actions)
            dependenciesSection(for: task, showsDependsOn: layout.showsDependsOn)
            dependentsSection(for: task)
            if layout.showsDelete {
                deleteSection(for: task)
            }
            if layout.showsFloatingBar {
                // Room to scroll the last row clear of the floating buttons. A row, because a
                // safeAreaInset can leak into pushed screens and contentMargins into the
                // Markdown views' own scroll views.
                Section {
                    Color.clear
                        .frame(height: floatingBarHeight)
                        .listRowInsets(EdgeInsets())
                        .listRowBackground(Color.clear)
                        .accessibilityHidden(true)
                }
            }
        }
        .overlay(alignment: .bottom) {
            // Hidden while typing or dictating: it would ride up on the keyboard and cover the field.
            if layout.showsFloatingBar, focusedField == nil, !dictatingTitle, !dictatingPrompt {
                floatingActionBar(for: task, layout: layout, graphTarget: graphTarget)
            }
        }
        .followUpSheet(task: task, isPresented: $showingFollowUp, onCreated: onFollowUpCreated)
    }

    /// "Show in Graph" and "Add follow-up", floating above the tab bar however far the form is scrolled.
    private func floatingActionBar(for task: ClaudioTask, layout: TaskDetailsLayout, graphTarget: GraphFocusTarget?) -> some View {
        HStack(spacing: 8) {
            if let graphTarget {
                showInGraphButton(for: task, target: graphTarget)
            }
            if layout.showsFollowUp {
                FollowUpButton(showingFollowUp: $showingFollowUp)
            }
        }
        .padding(.horizontal, 12)
        .padding(.vertical, 8)
        .onGeometryChange(for: CGFloat.self, of: { $0.size.height }) { floatingBarHeight = $0 }
    }

    private func showInGraphButton(for task: ClaudioTask, target: GraphFocusTarget) -> some View {
        Button {
            DevLog.event("showInGraph.button", [
                "task": String(task.id), "app": target.app, "context": String(describing: context),
                "graph": DevLog.graphState(store, app: target.app),
            ])
            onShowInGraph(target)
        } label: {
            Label("Show in Graph", systemImage: "point.3.connected.trianglepath.dotted")
        }
        .floatingActionStyle()
    }

    // MARK: Sections

    private func statusSection(for task: ClaudioTask) -> some View {
        Section("Status") {
            let statusText = TaskStatusText.detailsPill(task.status == TaskHold.onHoldStatus ? TaskHold.onHoldStatus : task.badgeStatus)
            LabeledContent("State") {
                StatusPill(text: statusText, color: taskStatusColor(task.badgeStatus))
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
                CopyChips(source: orchErr, includesCode: true, all: orchErr)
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
                    .dictation($title, isRecording: $dictatingTitle)
                TextField("Prompt", text: $prompt, axis: .vertical)
                    .lineLimit(3...10)
                    .focused($focusedField, equals: .prompt)
                    .dictation($prompt, isRecording: $dictatingPrompt)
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
                    Label(lockedMessage ?? "This task can no longer be edited.", systemImage: "lock.fill")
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
                    CopyChips(source: task.prompt, all: task.prompt)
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
                CopyChips(source: err, includesCode: true, all: err)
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
    private func actionsSection(for task: ClaudioTask, actions: [TaskAction]) -> some View {
        if !actions.isEmpty {
            Section("Actions") {
                ForEach(actions) { action in
                    // "Cancel" beside the dialog's own Cancel would read as two of the same.
                    let cancelsTask = action.trigger == "cancel"
                    Button(TaskStatusText.label(action.trigger), role: action.isDestructive ? .destructive : nil) {
                        if action.confirm == nil {
                            fire(action.trigger, on: task)
                        } else {
                            confirming = PendingAction(action: action, task: task)
                        }
                    }
                    .disabled(busy)
                    .confirmationDialog(
                        "\(TaskStatusText.label(action.trigger)) task #\(task.id)?",
                        isPresented: Binding(get: { confirming?.action == action }, set: { if !$0 { confirming = nil } }),
                        titleVisibility: .visible,
                        presenting: confirming
                    ) { pending in
                        Button(
                            cancelsTask ? "Cancel task" : TaskStatusText.label(action.trigger),
                            role: action.isDestructive ? .destructive : nil
                        ) {
                            fire(pending.action.trigger, on: pending.task)
                        }
                        if cancelsTask {
                            Button("Keep it", role: .cancel) {}
                        }
                    } message: { pending in
                        Text(pending.action.confirm ?? "")
                    }
                }
            }
        }
    }

    private func fire(_ trigger: String, on task: ClaudioTask) {
        Task {
            await runAction {
                try await store.fire(trigger, on: task, holder: holder)
                // The transition ended any hold on the server; stop refreshing it.
                endEditing(release: false)
            }
        }
    }

    #if os(macOS)
    /// What the Mac Task menu can do to the task on screen: only what this screen offers.
    private var menuActions: FocusedTaskActions? {
        guard let task else { return nil }
        let layout = TaskDetailsLayout(task: task, context: context)
        let target = layout.showsShowInGraph ? GraphFocusTarget(task: task) : nil
        let approvable = layout.actions.contains { $0.trigger == TaskDisplay.approveTrigger }
        return FocusedTaskActions(
            task: task,
            showInGraph: target.map { t in { onShowInGraph(t) } },
            addFollowUp: FollowUpContext.offersFollowUp(for: task) ? { showingFollowUp = true } : nil,
            approve: approvable && !busy ? { fire(TaskDisplay.approveTrigger, on: task) } : nil,
            delete: layout.showsDelete && !busy ? { deletingTask = self.task } : nil
        )
    }
    #endif

    /// The tasks and questions this task waits on, and "Depends on…" to add one.
    private func dependenciesSection(for task: ClaudioTask, showsDependsOn: Bool) -> some View {
        Section("Depends on") {
            edgeRows(TaskDetails.dependencies(ofTask: task.id, in: graph), side: .dependency, of: task)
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

    /// The tasks that wait directly on this one.
    private func dependentsSection(for task: ClaudioTask) -> some View {
        Section("Required by") {
            edgeRows(TaskDetails.dependents(ofTask: task.id, in: graph), side: .dependent, of: task)
        }
    }

    /// Which end of an edge a row shows: the one that is not this screen's task.
    private enum EdgeSide {
        case dependency, dependent

        var emptyText: String {
            switch self {
            case .dependency: "No dependencies"
            case .dependent: "No tasks depend on this one"
            }
        }

        func taskID(for edge: GraphEdge) -> Int64? {
            switch self {
            case .dependency: TaskDetails.dependencyTaskID(for: edge)
            case .dependent: TaskDetails.dependentTaskID(for: edge)
            }
        }

        func label(for edge: GraphEdge, in graph: AppGraph?) -> String {
            let (key, kind, id) = switch self {
            case .dependency: (edge.fromKey, edge.fromKind, edge.fromId)
            case .dependent: (edge.toKey, edge.toKind, edge.toId)
            }
            return graphNodeLabel(for: graph?.nodes.first { $0.nodeKey == key }, kind: kind, id: id)
        }
    }

    @ViewBuilder
    private func edgeRows(_ edges: [GraphEdge], side: EdgeSide, of task: ClaudioTask) -> some View {
        if edges.isEmpty {
            Text(graph == nil ? "Loading…" : side.emptyText)
                .foregroundStyle(.secondary)
        } else {
            ForEach(edges, id: \.edgeKey) { edge in
                let label = side.label(for: edge, in: graph)
                if let otherID = side.taskID(for: edge) {
                    // The same screen pushed on whichever stack shows this one (Inbox,
                    // Completed or the graph sheet), so Back returns to this task.
                    NavigationLink {
                        TaskDetailsView(
                            taskID: otherID,
                            context: context,
                            app: task.app,
                            onShowInGraph: onShowInGraph,
                            onFollowUpCreated: onFollowUpCreated,
                            onDelete: onDelete,
                            onStartConnect: onStartConnect
                        )
                    } label: {
                        edgeRow(edge, label: label, app: task.app)
                    }
                } else {
                    edgeRow(edge, label: label, app: task.app)
                }
            }
        }
    }

    /// The other task's label, the edge's source and reason, with Remove as its own borderless
    /// button so a tap on it never opens the row's task.
    private func edgeRow(_ edge: GraphEdge, label: String, app: String) -> some View {
        HStack(alignment: .top, spacing: 8) {
            VStack(alignment: .leading, spacing: 4) {
                Text(label)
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
                deletingTask = task
            }
            .disabled(busy)
            .confirmationDialog(
                "Delete task #\(task.id)?",
                isPresented: Binding(get: { deletingTask != nil }, set: { if !$0 { deletingTask = nil } }),
                titleVisibility: .visible,
                presenting: deletingTask
            ) { asked in
                Button("Delete", role: .destructive) {
                    Task {
                        await runAction {
                            try await store.deleteTask(asked)
                            endEditing(release: false)
                            dismiss()
                            onDelete(asked.id)
                        }
                    }
                }
            } message: { asked in
                Text(TaskDetails.deleteMessage(for: asked, in: graph))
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
            errorMessage = nil
            if loadedTaskID != nil { endEditing(release: true) }
            startedWhileOpen = false
            lockedMessage = nil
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
            try await store.updateTask(task.id, app: task.app, UpdateTaskRequest(title: trimmedTitle, prompt: trimmedPrompt))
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
        guard !editing, !startedWhileOpen, let task, task.holdable else { return }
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
            try await store.fireHold("hold", id, app: app ?? task?.app ?? "", holder: holder)
            return true
        } catch let error as APIError where error.statusCode == 409 {
            guard !Task.isCancelled else { return false }
            holdLog.info("task \(id) refused hold; editing locked")
            lockedMessage = error.message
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
                try await store.fireHold("release", id, app: app ?? task?.app ?? "", holder: holder)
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
        .sheetScreens()
    }
}
